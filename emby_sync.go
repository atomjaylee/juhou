package main

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/atomjaylee/juhou/internal/emby"
	"github.com/atomjaylee/juhou/internal/moviepilot"
)

func mergeEmbyItems(existing []emby.MediaItem, incoming []emby.MediaItem) ([]emby.MediaItem, bool) {
	if len(incoming) == 0 {
		return existing, false
	}
	byID := make(map[string]int, len(existing))
	for i, it := range existing {
		if it.ID != "" {
			byID[it.ID] = i
		}
	}
	var out []emby.MediaItem
	changed := false
	ensureCopy := func() {
		if out == nil {
			out = make([]emby.MediaItem, len(existing), len(existing)+len(incoming))
			copy(out, existing)
		}
	}
	for _, it := range incoming {
		if it.ID == "" {
			continue
		}
		if pos, ok := byID[it.ID]; ok {
			cur := existing[pos]
			if out != nil {
				cur = out[pos]
			}
			if cur != it {
				ensureCopy()
				out[pos] = it
				changed = true
			}
			continue
		}
		ensureCopy()
		byID[it.ID] = len(out)
		out = append(out, it)
		changed = true
	}
	if !changed {
		return existing, false
	}
	return out, true
}

func (m *embyManager) recordSyncFailure(ctx context.Context, err error) {
	if err == nil {
		return
	}
	m.mu.Lock()
	m.lastErr = err.Error()
	m.status = "error"
	m.mu.Unlock()
	if m.db != nil {
		_, _ = m.db.ExecContext(ctx, `UPDATE source_snapshot SET failed=1 WHERE id=?`, embySnapshotID)
	}
}

func (m *embyManager) saveSnapshot(ctx context.Context, checked time.Time, cached embyCachedPayload) error {
	if m.db == nil {
		return nil
	}
	payload, err := json.Marshal(cached)
	if err != nil {
		return err
	}
	_, err = m.db.ExecContext(ctx, `INSERT INTO source_snapshot (id, last_success, payload, failed) VALUES (?, ?, ?, 0)
        ON CONFLICT(id) DO UPDATE SET last_success = excluded.last_success, payload = excluded.payload, failed = 0`,
		embySnapshotID, checked.UTC().Format(time.RFC3339), string(payload))
	return err
}

func (m *embyManager) SyncNow(ctx context.Context, mpSubs []moviepilot.Subscription) error {
	return m.syncLibrary(ctx, mpSubs, false)
}

// SyncFollowing performs a fast, targeted Emby refresh solely for the user's
// followed/subscribed MoviePilot works:
//   - Never scans the full Emby library once an initial snapshot exists.
//   - Looks up any unmatched subscribed work by TMDB ID (single lightweight query).
//   - Refreshes episodes only for subscribed series whose episode counts changed,
//     differ from MP downloaded counts, or are not yet cached.
func (m *embyManager) SyncFollowing(ctx context.Context, mpSubs []moviepilot.Subscription) (err error) {
	m.mu.RLock()
	hasLibrary := len(m.items) > 0
	m.mu.RUnlock()
	if !hasLibrary {
		return m.syncLibrary(ctx, mpSubs, false)
	}

	m.syncMu.Lock()
	defer m.syncMu.Unlock()
	defer func() { m.recordSyncFailure(ctx, err) }()

	cfg, _, err := m.LoadConfig(ctx)
	if err != nil {
		return err
	}
	if !cfg.Configured() {
		return nil
	}
	client, err := emby.NewClient(cfg)
	if err != nil {
		return err
	}

	syncCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()

	m.mu.RLock()
	items := m.items
	recovering := m.status == "error"
	cachedEpisodes := m.episodeCount
	serverName := m.serverName
	serverID := m.serverID
	version := m.version
	idx := m.index
	nextEpisodes := make(map[string][]emby.EpisodeInfo, len(m.episodesBySeries))
	for k, v := range m.episodesBySeries {
		nextEpisodes[k] = v
	}
	m.mu.RUnlock()

	if idx == nil {
		idx = buildEmbyIndexFromParts(items, nextEpisodes)
	}

	counts, countsErr := client.ItemCounts(syncCtx)
	if countsErr != nil {
		return countsErr
	}
	episodesChanged := counts.EpisodeCount != cachedEpisodes || cachedEpisodes == 0

	itemsCopied := false
	changed := false
	if serverID == "" {
		if sysInfo, sysErr := client.SystemInfo(syncCtx); sysErr == nil && sysInfo.ID != "" {
			serverID = sysInfo.ID
			if sysInfo.ServerName != "" {
				serverName = sysInfo.ServerName
			}
			if sysInfo.Version != "" {
				version = sysInfo.Version
			}
			changed = true
		}
	}
	if recent, rerr := client.ListRecentItems(syncCtx, 50); rerr != nil {
		return rerr
	} else if len(recent) > 0 {
		if merged, added := mergeEmbyItems(items, recent); added {
			items = merged
			itemsCopied = true
			changed = true
			idx = buildEmbyIndexFromParts(items, nextEpisodes)
		}
	}
	reqCount := 0
	pace := func() bool {
		if reqCount == 0 {
			reqCount++
			return true
		}
		reqCount++
		select {
		case <-syncCtx.Done():
			return false
		case <-time.After(embyEpisodePaceDelay):
			return true
		}
	}

	refreshedSeries := map[string]bool{}
	for _, sub := range mpSubs {
		if syncCtx.Err() != nil {
			break
		}
		isMovie := sub.IsMovie()
		it, eps, matched := idx.match(sub.TMDBID, sub.Name, isMovie)
		if !matched && sub.TMDBID > 0 {
			if !pace() {
				break
			}
			found, ok, ferr := client.FindByTMDBID(syncCtx, sub.TMDBID, isMovie)
			if ferr != nil {
				return ferr
			}
			if ok && found.ID != "" {
				if !itemsCopied {
					cp := make([]emby.MediaItem, len(items), len(items)+4)
					copy(cp, items)
					items = cp
					itemsCopied = true
				}
				items = append(items, found)
				it = found
				matched = true
				changed = true
			}
		}
		if !matched || isMovie || refreshedSeries[it.ID] {
			continue
		}

		// Count cached Emby episodes for this subscription's season.
		targetSeason := sub.Season
		if targetSeason <= 0 {
			targetSeason = 1
		}
		cachedSeasonCount := 0
		seenEp := map[int]bool{}
		for _, ep := range eps {
			if ep.Episode > 0 && (ep.Season == targetSeason || (sub.Season == 0 && ep.Season == 1)) && !seenEp[ep.Episode] {
				seenEp[ep.Episode] = true
				cachedSeasonCount++
			}
		}
		_, hasCache := nextEpisodes[it.ID]
		needEpRefresh := !hasCache || episodesChanged || cachedSeasonCount != sub.DownloadedEpisodes()
		if !needEpRefresh {
			continue
		}
		if !pace() {
			break
		}
		fetched, eerr := client.ListSeriesEpisodes(syncCtx, it.ID)
		refreshedSeries[it.ID] = true
		if eerr != nil {
			return eerr
		}
		nextEpisodes[it.ID] = fetched
		changed = true
	}

	if err := syncCtx.Err(); err != nil {
		return err
	}
	checked := m.now()
	epCount := counts.EpisodeCount
	sc, mc := countEmbyItems(items)
	nextIndex := idx
	if changed || recovering {
		nextIndex = buildEmbyIndexFromParts(items, nextEpisodes)
		if m.db != nil {
			cached := embyCachedPayload{
				ServerName:       serverName,
				ServerID:         serverID,
				Version:          version,
				EpisodeCount:     epCount,
				Items:            items,
				EpisodesBySeries: nextEpisodes,
			}
			if err := m.saveSnapshot(syncCtx, checked, cached); err != nil {
				return err
			}
		}
	}

	m.mu.Lock()
	if changed {
		m.serverName = serverName
		m.serverID = serverID
		m.version = version
		m.items = items
		m.episodesBySeries = nextEpisodes
		m.index = nextIndex
		m.seriesCount = sc
		m.movieCount = mc
	}
	m.episodeCount = epCount
	m.lastSync = checked
	m.lastErr = ""
	m.status = "ok"
	m.mu.Unlock()
	m.fireOnSync()
	return nil
}

func (m *embyManager) syncLibrary(ctx context.Context, mpSubs []moviepilot.Subscription, forceFull bool) (err error) {
	m.syncMu.Lock()
	defer m.syncMu.Unlock()
	defer func() { m.recordSyncFailure(ctx, err) }()

	cfg, _, err := m.LoadConfig(ctx)
	if err != nil {
		return err
	}
	if !cfg.Configured() {
		m.mu.Lock()
		m.serverName = ""
		m.version = ""
		m.items = nil
		m.episodesBySeries = map[string][]emby.EpisodeInfo{}
		m.index = nil
		m.seriesCount = 0
		m.movieCount = 0
		m.episodeCount = 0
		m.lastSync = time.Time{}
		m.lastFullSync = time.Time{}
		m.lastErr = ""
		m.status = "unconfigured"
		m.mu.Unlock()
		return nil
	}

	client, err := emby.NewClient(cfg)
	if err != nil {
		return err
	}

	syncCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()

	m.mu.RLock()
	cachedItems := m.items
	cachedSeries := m.seriesCount
	cachedMovies := m.movieCount
	recovering := m.status == "error"
	cachedEpisodes := m.episodeCount
	cachedFullSync := m.lastFullSync
	cachedServer := m.serverName
	cachedVersion := m.version
	serverID := m.serverID
	m.mu.RUnlock()

	// Pre-check lightweight /emby/Items/Counts (<1KB) so unchanged large libraries
	// avoid periodic full-library pagination scans.
	counts, countsErr := client.ItemCounts(syncCtx)
	checked := m.now()

	needFullList := forceFull || len(cachedItems) == 0 || cachedFullSync.IsZero() || checked.Sub(cachedFullSync) >= embyFullSyncMaxAge
	needRecentOnly := false
	if !needFullList && countsErr == nil {
		if counts.SeriesCount < cachedSeries || counts.MovieCount < cachedMovies {
			// Items were removed; do a full refresh to prune deleted IDs.
			needFullList = true
		} else if counts.SeriesCount > cachedSeries || counts.MovieCount > cachedMovies {
			// Only additions detected; fetch the latest 50 items incrementally instead of scanning the full library.
			needRecentOnly = true
		}
	}

	var items []emby.MediaItem
	serverName := cachedServer
	missingServerID := serverID == ""
	version := cachedVersion
	if serverName == "" || serverID == "" || version == "" {
		if sysInfo, sysErr := client.SystemInfo(syncCtx); sysErr == nil {
			if sysInfo.ServerName != "" {
				serverName = sysInfo.ServerName
			}
			if sysInfo.ID != "" {
				serverID = sysInfo.ID
			}
			if sysInfo.Version != "" {
				version = sysInfo.Version
			}
			needFullList = needFullList || (missingServerID && serverID != "")
		}
	}
	if needFullList && (forceFull || len(cachedItems) == 0 || cachedFullSync.IsZero() || checked.Sub(cachedFullSync) >= embyFullSyncMaxAge || (countsErr == nil && (counts.SeriesCount < cachedSeries || counts.MovieCount < cachedMovies))) {
		var listErr error
		items, listErr = client.ListLibrary(syncCtx)
		if listErr != nil {
			return listErr
		}
		cachedFullSync = checked
	} else {
		if countsErr != nil {
			return countsErr
		}
		items = cachedItems
		if needRecentOnly {
			if recent, rerr := client.ListRecentItems(syncCtx, 50); rerr != nil {
				return rerr
			} else if len(recent) > 0 {
				if merged, added := mergeEmbyItems(items, recent); added {
					items = merged
					needFullList = true // persist updated cache
				}
			}
		}
	}

	// Only refresh episode lists for MP-subscribed series when full sync ran,
	// episode counts changed, or a subscribed series isn't cached yet.
	episodesChanged := forceFull || countsErr != nil || counts.EpisodeCount != cachedEpisodes || cachedEpisodes == 0
	mpIdx := buildMPSubIndex(mpSubs)
	m.mu.RLock()
	nextEpisodes := make(map[string][]emby.EpisodeInfo, len(m.episodesBySeries))
	for k, v := range m.episodesBySeries {
		nextEpisodes[k] = v
	}
	m.mu.RUnlock()

	liveIDs := map[string]bool{}
	fetchedAnyEp := false
	for _, it := range items {
		liveIDs[it.ID] = true
		if !strings.EqualFold(it.Type, "series") {
			continue
		}
		if _, matched := mpIdx.matchCard(it.TMDBID, it.Name, 0, false); matched {
			_, alreadyCached := nextEpisodes[it.ID]
			if !episodesChanged && alreadyCached {
				continue
			}
			if fetchedAnyEp {
				select {
				case <-syncCtx.Done():
					return syncCtx.Err()
				case <-time.After(embyEpisodePaceDelay):
				}
			}
			eps, eerr := client.ListSeriesEpisodes(syncCtx, it.ID)
			fetchedAnyEp = true
			if eerr != nil {
				return eerr
			}
			nextEpisodes[it.ID] = eps
		}
	}
	for id := range nextEpisodes {
		if !liveIDs[id] {
			delete(nextEpisodes, id)
		}
	}

	sc, mc := countEmbyItems(items)
	epCount := cachedEpisodes
	if countsErr == nil {
		epCount = counts.EpisodeCount
	}

	if err := syncCtx.Err(); err != nil {
		return err
	}
	if m.db != nil && (needFullList || fetchedAnyEp || recovering) {
		cached := embyCachedPayload{
			ServerName:       serverName,
			ServerID:         serverID,
			Version:          version,
			EpisodeCount:     epCount,
			Items:            items,
			EpisodesBySeries: nextEpisodes,
		}
		if err := m.saveSnapshot(syncCtx, checked, cached); err != nil {
			return err
		}
	}

	nextIndex := buildEmbyIndexFromParts(items, nextEpisodes)

	m.mu.Lock()
	m.serverName = serverName
	m.serverID = serverID
	m.version = version
	m.items = items
	m.episodesBySeries = nextEpisodes
	m.index = nextIndex
	m.seriesCount = sc
	m.movieCount = mc
	m.episodeCount = epCount
	m.lastSync = checked
	m.lastFullSync = cachedFullSync
	m.lastErr = ""
	m.status = "ok"
	m.mu.Unlock()
	m.fireOnSync()
	return nil
}
