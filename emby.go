package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
	"github.com/atomjaylee/juhou/internal/emby"
	"github.com/atomjaylee/juhou/internal/moviepilot"
)

const (
	embySyncInterval       = 30 * time.Minute
	embyFullSyncMaxAge     = 6 * time.Hour
	embyManualSyncCooldown = 10 * time.Second
	embyEpisodePaceDelay   = 100 * time.Millisecond
	embySnapshotID         = "emby-library"
)

type embyViewState struct {
	Configured       bool
	BaseURL          string
	ServerName       string
	ServerID         string
	Version          string
	Status           string
	LastSync         time.Time
	LastError        string
	Items            []emby.MediaItem
	EpisodesBySeries map[string][]emby.EpisodeInfo
	Index            *embyIndex
	SeriesCount      int
	MovieCount       int
}

type embyCachedPayload struct {
	ServerName       string                        `json:"server_name,omitempty"`
	ServerID         string                        `json:"server_id,omitempty"`
	Version          string                        `json:"version,omitempty"`
	EpisodeCount     int                           `json:"episode_count,omitempty"`
	Items            []emby.MediaItem              `json:"items"`
	EpisodesBySeries map[string][]emby.EpisodeInfo `json:"episodes_by_series,omitempty"`
}

type embyManager struct {
	db         *sql.DB
	config     *configStore
	httpClient *http.Client
	now        func() time.Time

	syncMu           sync.Mutex
	mu               sync.RWMutex
	serverName       string
	serverID         string
	version          string
	items            []emby.MediaItem
	episodesBySeries map[string][]emby.EpisodeInfo
	index            *embyIndex
	seriesCount      int
	movieCount       int
	episodeCount     int
	lastSync         time.Time
	lastFullSync     time.Time
	lastErr          string
	status           string
}

func newEmbyManager(db *sql.DB, now func() time.Time) *embyManager {
	if now == nil {
		now = time.Now
	}
	m := &embyManager{
		db:               db,
		httpClient:       &http.Client{Timeout: 30 * time.Second},
		now:              now,
		episodesBySeries: map[string][]emby.EpisodeInfo{},
		status:           "unconfigured",
	}
	m.loadCachedSnapshot(context.Background())
	return m
}

func (m *embyManager) SetConfigStore(store *configStore) {
	if m != nil {
		m.config = store
	}
}

func countEmbyItems(items []emby.MediaItem) (seriesCount, movieCount int) {
	for _, it := range items {
		switch strings.ToLower(it.Type) {
		case "series":
			seriesCount++
		case "movie":
			movieCount++
		}
	}
	return seriesCount, movieCount
}

func (m *embyManager) loadCachedSnapshot(ctx context.Context) {
	if m.db == nil {
		return
	}
	var last sql.NullString
	var payload string
	var failed int
	err := m.db.QueryRowContext(ctx, `SELECT last_success, payload, failed FROM source_snapshot WHERE id = ?`, embySnapshotID).Scan(&last, &payload, &failed)
	if err != nil {
		return
	}
	var cached embyCachedPayload
	if json.Unmarshal([]byte(payload), &cached) != nil {
		return
	}
	sc, mc := countEmbyItems(cached.Items)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.serverName = cached.ServerName
	m.serverID = cached.ServerID
	m.version = cached.Version
	m.items = cached.Items
	if cached.EpisodesBySeries != nil {
		m.episodesBySeries = cached.EpisodesBySeries
	}
	m.index = buildEmbyIndexFromParts(m.items, m.episodesBySeries)
	m.seriesCount, m.movieCount, m.episodeCount = sc, mc, cached.EpisodeCount
	if last.Valid {
		if t, perr := time.Parse(time.RFC3339, last.String); perr == nil {
			m.lastSync = t
			m.lastFullSync = t
		}
	}
	if cfg, _, _ := m.LoadConfig(ctx); cfg.Configured() {
		if failed != 0 {
			m.status = "error"
		} else {
			m.status = "ok"
		}
	}
}

func (m *embyManager) LoadConfig(ctx context.Context) (emby.Config, string, error) {
	stored := map[string]string{}
	fromDB := false
	if m.db != nil {
		rows, err := m.db.QueryContext(ctx, `SELECT key, value FROM app_setting WHERE key IN ('emby_url', 'emby_api_key')`)
		if err != nil {
			return emby.Config{}, "", err
		}
		defer rows.Close()
		for rows.Next() {
			var k, v string
			if err := rows.Scan(&k, &v); err != nil {
				return emby.Config{}, "", err
			}
			stored[k] = v
			if strings.TrimSpace(v) != "" {
				fromDB = true
			}
		}
		if err := rows.Err(); err != nil {
			return emby.Config{}, "", err
		}
	}

	var fileCfg embyFileConfig
	fromFile := false
	if m.config != nil {
		fileCfg = m.config.Snapshot().Emby
		if strings.TrimSpace(fileCfg.URL) != "" || strings.TrimSpace(fileCfg.APIKey) != "" {
			fromFile = true
		}
	}

	pick := func(fileVal, dbKey, envKey string) string {
		if v := strings.TrimSpace(fileVal); v != "" {
			return v
		}
		if v := strings.TrimSpace(stored[dbKey]); v != "" {
			return v
		}
		return strings.TrimSpace(os.Getenv(envKey))
	}

	cfg := emby.Config{
		BaseURL: pick(fileCfg.URL, "emby_url", "EMBY_URL"),
		APIKey:  pick(fileCfg.APIKey, "emby_api_key", "EMBY_API_KEY"),
		HTTP:    m.httpClient,
	}
	source := ""
	if cfg.Configured() {
		if fromFile {
			source = "file"
		} else if fromDB {
			source = "db"
		} else {
			source = "env"
		}
	}
	return cfg, source, nil
}

type embyConfigPatch struct {
	URL         string `json:"url"`
	APIKey      string `json:"api_key"`
	ClearSecret bool   `json:"clear_secret"`
	Disconnect  bool   `json:"disconnect"`
}

func (m *embyManager) SaveConfig(ctx context.Context, patch embyConfigPatch) error {
	if m.db == nil {
		return errors.New("database unavailable")
	}
	stamp := m.now().UTC().Format(time.RFC3339)

	if patch.Disconnect {
		tx, err := m.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if _, err := tx.ExecContext(ctx, `DELETE FROM app_setting WHERE key IN ('emby_url', 'emby_api_key')`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM source_snapshot WHERE id = ?`, embySnapshotID); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		if m.config != nil {
			if err := m.config.Update(func(c *appConfig) {
				c.Emby = embyFileConfig{}
			}); err != nil {
				return err
			}
		}
		m.mu.Lock()
		m.serverName = ""
		m.version = ""
		m.items = nil
		m.episodesBySeries = map[string][]emby.EpisodeInfo{}
		m.index = nil
		m.seriesCount = 0
		m.movieCount = 0
		m.lastSync = time.Time{}
		m.lastErr = ""
		m.status = "unconfigured"
		m.mu.Unlock()
		return nil
	}

	existing, _, err := m.LoadConfig(ctx)
	if err != nil {
		return err
	}

	nextURL := strings.TrimSpace(patch.URL)
	if nextURL == "" {
		nextURL = existing.BaseURL
	}
	normalizedURL, err := emby.NormalizeURL(nextURL)
	if err != nil {
		return err
	}

	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	upsert := func(k, v string) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO app_setting (key, value, updated_at) VALUES (?, ?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, k, v, stamp)
		return err
	}

	if err := upsert("emby_url", normalizedURL); err != nil {
		return err
	}
	if patch.ClearSecret {
		if _, err := tx.ExecContext(ctx, `DELETE FROM app_setting WHERE key = 'emby_api_key'`); err != nil {
			return err
		}
	}
	if key := strings.TrimSpace(patch.APIKey); key != "" {
		if err := upsert("emby_api_key", key); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if m.config != nil {
		nextAPIKey := existing.APIKey
		if patch.ClearSecret {
			nextAPIKey = ""
		}
		if key := strings.TrimSpace(patch.APIKey); key != "" {
			nextAPIKey = key
		}
		if err := m.config.Update(func(c *appConfig) {
			c.Emby = embyFileConfig{
				URL:    normalizedURL,
				APIKey: nextAPIKey,
			}
		}); err != nil {
			return err
		}
	}
	return nil
}

func (m *embyManager) clientFromConfig(ctx context.Context, override *embyConfigPatch) (*emby.Client, emby.Config, error) {
	saved, _, err := m.LoadConfig(ctx)
	if err != nil {
		return nil, emby.Config{}, err
	}
	cfg := saved
	if override != nil {
		if u := strings.TrimSpace(override.URL); u != "" {
			cfg.BaseURL = u
		}
		if k := strings.TrimSpace(override.APIKey); k != "" {
			cfg.APIKey = k
		} else if override.ClearSecret {
			cfg.APIKey = ""
		}
	}
	cfg.HTTP = m.httpClient
	client, err := emby.NewClient(cfg)
	return client, cfg, err
}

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

func (m *embyManager) SyncNow(ctx context.Context, mpSubs []moviepilot.Subscription) error {
	return m.syncLibrary(ctx, mpSubs, false)
}

// SyncFollowing performs a fast, targeted Emby refresh solely for the user's
// followed/subscribed MoviePilot works:
//   - Never scans the full Emby library once an initial snapshot exists.
//   - Looks up any unmatched subscribed work by TMDB ID (single lightweight query).
//   - Refreshes episodes only for subscribed series whose episode counts changed,
//     differ from MP downloaded counts, or are not yet cached.
func (m *embyManager) SyncFollowing(ctx context.Context, mpSubs []moviepilot.Subscription) error {
	m.mu.RLock()
	hasLibrary := len(m.items) > 0
	m.mu.RUnlock()
	if !hasLibrary {
		return m.syncLibrary(ctx, mpSubs, false)
	}

	m.syncMu.Lock()
	defer m.syncMu.Unlock()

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
	episodesChanged := countsErr != nil || counts.EpisodeCount != cachedEpisodes || cachedEpisodes == 0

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
	if recent, rerr := client.ListRecentItems(syncCtx, 50); rerr == nil && len(recent) > 0 {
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
			if ferr == nil && ok && found.ID != "" {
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
		if eerr == nil {
			nextEpisodes[it.ID] = fetched
			changed = true
		}
	}

	checked := m.now()
	epCount := cachedEpisodes
	if countsErr == nil {
		epCount = counts.EpisodeCount
	}
	sc, mc := countEmbyItems(items)
	nextIndex := idx
	if changed {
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
			if payload, merr := json.Marshal(cached); merr == nil {
				_, _ = m.db.ExecContext(ctx, `INSERT INTO source_snapshot (id, last_success, payload, failed) VALUES (?, ?, ?, 0)
					ON CONFLICT(id) DO UPDATE SET last_success = excluded.last_success, payload = excluded.payload, failed = 0`,
					embySnapshotID, checked.UTC().Format(time.RFC3339), string(payload))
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
	return nil
}

func (m *embyManager) syncLibrary(ctx context.Context, mpSubs []moviepilot.Subscription, forceFull bool) error {
	m.syncMu.Lock()
	defer m.syncMu.Unlock()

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
		m.mu.Lock()
		m.lastErr = err.Error()
		m.status = "error"
		m.mu.Unlock()
		return err
	}

	syncCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()

	m.mu.RLock()
	cachedItems := m.items
	cachedSeries := m.seriesCount
	cachedMovies := m.movieCount
	cachedEpisodes := m.episodeCount
	cachedFullSync := m.lastFullSync
	cachedServer := m.serverName
	cachedVersion := m.version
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
	serverID := m.serverID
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
			needFullList = needFullList || (m.serverID == "" && serverID != "")
		}
	}
	if needFullList && (forceFull || len(cachedItems) == 0 || cachedFullSync.IsZero() || checked.Sub(cachedFullSync) >= embyFullSyncMaxAge || (countsErr == nil && (counts.SeriesCount < cachedSeries || counts.MovieCount < cachedMovies))) {
		var listErr error
		items, listErr = client.ListLibrary(syncCtx)
		if listErr != nil {
			m.mu.Lock()
			m.lastErr = listErr.Error()
			m.status = "error"
			m.mu.Unlock()
			if m.db != nil {
				_, _ = m.db.ExecContext(ctx, `INSERT INTO source_snapshot (id, failed) VALUES (?, 1)
					ON CONFLICT(id) DO UPDATE SET failed = 1`, embySnapshotID)
			}
			return listErr
		}
		cachedFullSync = checked
	} else {
		items = cachedItems
		if needRecentOnly {
			if recent, rerr := client.ListRecentItems(syncCtx, 50); rerr == nil && len(recent) > 0 {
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
					break
				case <-time.After(embyEpisodePaceDelay):
				}
			}
			eps, eerr := client.ListSeriesEpisodes(syncCtx, it.ID)
			fetchedAnyEp = true
			if eerr == nil {
				nextEpisodes[it.ID] = eps
			}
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

	if m.db != nil && (needFullList || fetchedAnyEp) {
		cached := embyCachedPayload{
			ServerName:       serverName,
			ServerID:         serverID,
			Version:          version,
			EpisodeCount:     epCount,
			Items:            items,
			EpisodesBySeries: nextEpisodes,
		}
		if payload, merr := json.Marshal(cached); merr == nil {
			_, _ = m.db.ExecContext(ctx, `INSERT INTO source_snapshot (id, last_success, payload, failed) VALUES (?, ?, ?, 0)
				ON CONFLICT(id) DO UPDATE SET last_success = excluded.last_success, payload = excluded.payload, failed = 0`,
				embySnapshotID, checked.UTC().Format(time.RFC3339), string(payload))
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
	return nil
}

func (m *embyManager) EnsureSeriesEpisodes(ctx context.Context, seriesID string) []emby.EpisodeInfo {
	if m == nil || strings.TrimSpace(seriesID) == "" {
		return nil
	}
	m.mu.RLock()
	eps, ok := m.episodesBySeries[seriesID]
	m.mu.RUnlock()
	if ok {
		out := make([]emby.EpisodeInfo, len(eps))
		copy(out, eps)
		return out
	}

	client, _, err := m.clientFromConfig(ctx, nil)
	if err != nil {
		return nil
	}
	fCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	fetched, err := client.ListSeriesEpisodes(fCtx, seriesID)
	if err != nil {
		return nil
	}

	m.mu.Lock()
	nextEps := make(map[string][]emby.EpisodeInfo, len(m.episodesBySeries)+1)
	for k, v := range m.episodesBySeries {
		nextEps[k] = v
	}
	nextEps[seriesID] = fetched
	m.episodesBySeries = nextEps
	if m.index != nil {
		updated := *m.index
		updated.episodesBySeries = nextEps
		m.index = &updated
	}
	m.mu.Unlock()
	return fetched
}

func (m *embyManager) RefreshSeriesEpisodes(ctx context.Context, seriesID string) []emby.EpisodeInfo {
	if m == nil || strings.TrimSpace(seriesID) == "" {
		return nil
	}
	client, _, err := m.clientFromConfig(ctx, nil)
	if err != nil {
		return nil
	}
	fCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	fetched, err := client.ListSeriesEpisodes(fCtx, seriesID)
	if err != nil {
		return nil
	}
	m.mu.Lock()
	nextEps := make(map[string][]emby.EpisodeInfo, len(m.episodesBySeries)+1)
	for k, v := range m.episodesBySeries {
		nextEps[k] = v
	}
	nextEps[seriesID] = fetched
	m.episodesBySeries = nextEps
	if m.index != nil {
		updated := *m.index
		updated.episodesBySeries = nextEps
		m.index = &updated
	}
	m.mu.Unlock()
	return fetched
}

func (m *embyManager) Start(ctx context.Context, mp *mpManager) {
	mpSubs := func() []moviepilot.Subscription {
		if mp == nil {
			return nil
		}
		return mp.State(ctx).Subs
	}
	cfg, _, err := m.LoadConfig(ctx)
	if err == nil && cfg.Configured() {
		m.mu.RLock()
		fresh := len(m.items) > 0 && !m.lastSync.IsZero() && m.now().Sub(m.lastSync) < embySyncInterval
		missingServerID := m.serverID == ""
		m.mu.RUnlock()
		if !fresh {
			if err := m.SyncNow(ctx, mpSubs()); err != nil && ctx.Err() == nil {
				log.Printf("emby initial sync: %v", err)
			}
		} else if missingServerID {
			if err := m.SyncFollowing(ctx, mpSubs()); err != nil && ctx.Err() == nil {
				log.Printf("emby serverId backfill: %v", err)
			}
		}
	}
	ticker := time.NewTicker(embySyncInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			cfg, _, err := m.LoadConfig(ctx)
			if err == nil && cfg.Configured() {
				if err := m.SyncNow(ctx, mpSubs()); err != nil && ctx.Err() == nil {
					log.Printf("emby sync: %v", err)
				}
			}
		}
	}
}

func (m *embyManager) State(ctx context.Context) embyViewState {
	if m == nil {
		return embyViewState{Status: "unconfigured"}
	}
	cfg, _, _ := m.LoadConfig(ctx)
	configured := cfg.Configured()

	m.mu.RLock()
	defer m.mu.RUnlock()

	if !configured {
		return embyViewState{Status: "unconfigured"}
	}
	status := m.status
	if status == "" || status == "unconfigured" {
		status = "pending"
	}
	return embyViewState{
		Configured:       true,
		BaseURL:          strings.TrimRight(cfg.BaseURL, "/"),
		ServerName:       m.serverName,
		ServerID:         m.serverID,
		Version:          m.version,
		Status:           status,
		LastSync:         m.lastSync,
		LastError:        m.lastErr,
		Items:            m.items,
		EpisodesBySeries: m.episodesBySeries,
		Index:            m.index,
		SeriesCount:      m.seriesCount,
		MovieCount:       m.movieCount,
	}
}

type embyItemKey struct {
	tmdbID  int64
	isMovie bool
}

type embyTitleKey struct {
	title   string
	isMovie bool
}

type embyTitleYearKey struct {
	embyTitleKey
	year int
}

type embyIndex struct {
	byTMDB           map[embyItemKey]emby.MediaItem
	byTitle          map[embyTitleKey]emby.MediaItem
	byTitleYear      map[embyTitleYearKey][]int64
	episodesBySeries map[string][]emby.EpisodeInfo
}

func buildEmbyIndexFromParts(items []emby.MediaItem, episodesBySeries map[string][]emby.EpisodeInfo) *embyIndex {
	idx := &embyIndex{
		byTMDB:           make(map[embyItemKey]emby.MediaItem, len(items)),
		byTitle:          make(map[embyTitleKey]emby.MediaItem, len(items)),
		byTitleYear:      make(map[embyTitleYearKey][]int64, len(items)),
		episodesBySeries: episodesBySeries,
	}
	for _, it := range items {
		isMovie := strings.EqualFold(it.Type, "movie")
		if it.TMDBID > 0 {
			k := embyItemKey{tmdbID: it.TMDBID, isMovie: isMovie}
			if _, exists := idx.byTMDB[k]; !exists {
				idx.byTMDB[k] = it
			}
		}
		if norm := normalizeMPTitle(it.Name); norm != "" {
			tk := embyTitleKey{title: norm, isMovie: isMovie}
			if _, exists := idx.byTitle[tk]; !exists {
				idx.byTitle[tk] = it
			}
			if it.Year > 0 {
				yk := embyTitleYearKey{embyTitleKey: tk, year: it.Year}
				idx.byTitleYear[yk] = append(idx.byTitleYear[yk], it.TMDBID)
			}
		}
	}
	return idx
}

func buildEmbyIndex(state embyViewState) embyIndex {
	if state.Index != nil {
		return *state.Index
	}
	return *buildEmbyIndexFromParts(state.Items, state.EpisodesBySeries)
}

func (idx embyIndex) match(tmdbID int64, title string, isMovie bool) (emby.MediaItem, []emby.EpisodeInfo, bool) {
	if tmdbID > 0 {
		if it, ok := idx.byTMDB[embyItemKey{tmdbID: tmdbID, isMovie: isMovie}]; ok {
			return it, idx.episodesBySeries[it.ID], true
		}
	}
	if norm := normalizeMPTitle(title); norm != "" {
		if it, ok := idx.byTitle[embyTitleKey{title: norm, isMovie: isMovie}]; ok {
			if tmdbID <= 0 || it.TMDBID <= 0 || it.TMDBID == tmdbID {
				return it, idx.episodesBySeries[it.ID], true
			}
		}
	}
	return emby.MediaItem{}, nil, false
}

func (idx embyIndex) contains(tmdbID int64, title string, year int, isMovie bool) bool {
	if _, ok := idx.byTMDB[embyItemKey{tmdbID: tmdbID, isMovie: isMovie}]; ok {
		return true
	}
	key := embyTitleYearKey{embyTitleKey: embyTitleKey{title: normalizeMPTitle(title), isMovie: isMovie}, year: year}
	for _, id := range idx.byTitleYear[key] {
		if tmdbID == 0 || id == 0 || id == tmdbID {
			return true
		}
	}
	return false
}

func (m *embyManager) serveLookup(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	kind, title := q.Get("type"), strings.TrimSpace(q.Get("title"))
	rawID := q.Get("tmdb_id")
	tmdbID, idErr := strconv.ParseInt(rawID, 10, 64)
	year, _ := strconv.Atoi(q.Get("year"))
	if (kind != "movie" && kind != "tv") || len(title) > 512 ||
		(rawID != "" && (idErr != nil || tmdbID <= 0)) || (tmdbID == 0 && (title == "" || year <= 0)) {
		writeJSONResponse(w, http.StatusBadRequest, map[string]string{"status": "invalid", "error": "缺少有效的影视编号或片名和年份"})
		return
	}
	state := m.State(r.Context())
	switch {
	case !state.Configured:
		writeJSONResponse(w, http.StatusServiceUnavailable, map[string]string{"status": "unconfigured", "error": "请在剧候设置中连接 Emby"})
	case state.Status == "error":
		writeJSONResponse(w, http.StatusServiceUnavailable, map[string]string{"status": "sync_failed", "error": "请在剧候设置中查看 Emby 同步异常"})
	case state.LastSync.IsZero():
		writeJSONResponse(w, http.StatusServiceUnavailable, map[string]string{"status": "pending", "error": "剧候还没完成首次 Emby 同步"})
	default:
		idx := buildEmbyIndex(state)
		writeJSONResponse(w, http.StatusOK, map[string]bool{"found": idx.contains(tmdbID, title, year, kind == "movie")})
	}
}

type embyConfigPublicPayload struct {
	Configured  bool   `json:"configured"`
	URL         string `json:"url"`
	HasAPIKey   bool   `json:"has_api_key"`
	Source      string `json:"source"`
	Status      string `json:"status"`
	ServerName  string `json:"server_name,omitempty"`
	Version     string `json:"version,omitempty"`
	LastSync    string `json:"last_sync,omitempty"`
	LastError   string `json:"last_error,omitempty"`
	SeriesCount int    `json:"series_count"`
	MovieCount  int    `json:"movie_count"`
}

func (m *embyManager) publicPayload(ctx context.Context) embyConfigPublicPayload {
	cfg, source, _ := m.LoadConfig(ctx)
	state := m.State(ctx)
	lastSync := ""
	if !state.LastSync.IsZero() {
		lastSync = state.LastSync.In(catalog.Beijing).Format("01月02日 15:04")
	}
	return embyConfigPublicPayload{
		Configured:  state.Configured,
		URL:         cfg.BaseURL,
		HasAPIKey:   strings.TrimSpace(cfg.APIKey) != "",
		Source:      source,
		Status:      state.Status,
		ServerName:  state.ServerName,
		Version:     state.Version,
		LastSync:    lastSync,
		LastError:   state.LastError,
		SeriesCount: state.SeriesCount,
		MovieCount:  state.MovieCount,
	}
}

func registerEmbyRoutes(mux *http.ServeMux, em *embyManager, mp *mpManager) {
	csrf := http.NewCrossOriginProtection()
	requireAction := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Header.Get("X-Juhou-Action") != "1" {
			http.Error(w, "action header required", http.StatusForbidden)
			return false
		}
		return true
	}
	mpSubs := func(ctx context.Context) []moviepilot.Subscription {
		if mp == nil {
			return nil
		}
		return mp.State(ctx).Subs
	}

	mux.HandleFunc("GET /api/emby/lookup", func(w http.ResponseWriter, r *http.Request) {
		if requireAction(w, r) {
			em.serveLookup(w, r)
		}
	})

	mux.HandleFunc("GET /api/emby/config", func(w http.ResponseWriter, r *http.Request) {
		if em == nil {
			writeJSONResponse(w, http.StatusOK, embyConfigPublicPayload{Status: "unconfigured"})
			return
		}
		writeJSONResponse(w, http.StatusOK, em.publicPayload(r.Context()))
	})

	mux.Handle("POST /api/emby/config", csrf.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !requireAction(w, r) {
			return
		}
		if em == nil {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "Emby 服务未就绪"})
			return
		}
		var patch embyConfigPatch
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&patch); err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "无效的请求格式"})
			return
		}
		if err := em.SaveConfig(r.Context(), patch); err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		if !patch.Disconnect {
			subs := mpSubs(r.Context())
			done := make(chan struct{})
			go func() {
				defer close(done)
				_ = em.syncLibrary(context.Background(), subs, true)
			}()
			select {
			case <-done:
			case <-time.After(8 * time.Second):
			case <-r.Context().Done():
			}
		}
		p := em.publicPayload(r.Context())
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":           true,
			"configured":   p.Configured,
			"url":          p.URL,
			"has_api_key":  p.HasAPIKey,
			"source":       p.Source,
			"status":       p.Status,
			"server_name":  p.ServerName,
			"version":      p.Version,
			"last_sync":    p.LastSync,
			"last_error":   p.LastError,
			"series_count": p.SeriesCount,
			"movie_count":  p.MovieCount,
		})
	})))

	mux.Handle("POST /api/emby/test", csrf.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !requireAction(w, r) {
			return
		}
		if em == nil {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "Emby 服务未就绪"})
			return
		}
		var patch embyConfigPatch
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&patch); err != nil && !errors.Is(err, io.EOF) {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "无效的请求格式"})
			return
		}
		client, _, err := em.clientFromConfig(r.Context(), &patch)
		if err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		res, err := client.Test(ctx)
		if err != nil {
			writeJSONResponse(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":           true,
			"server_name":  res.ServerName,
			"version":      res.Version,
			"series_count": res.SeriesCount,
			"movie_count":  res.MovieCount,
		})
	})))

	mux.Handle("POST /api/emby/sync", csrf.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !requireAction(w, r) {
			return
		}
		if em == nil {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "Emby 服务未就绪"})
			return
		}
		em.mu.RLock()
		recentSync := !em.lastSync.IsZero() && em.now().Sub(em.lastSync) < embyManualSyncCooldown
		em.mu.RUnlock()
		var syncErr error
		if !recentSync {
			subs := mpSubs(r.Context())
			done := make(chan error, 1)
			go func() {
				done <- em.SyncFollowing(context.Background(), subs)
			}()
			select {
			case syncErr = <-done:
			case <-time.After(10 * time.Second):
			case <-r.Context().Done():
			}
		}
		p := em.publicPayload(r.Context())
		if syncErr != nil {
			writeJSONResponse(w, http.StatusOK, map[string]any{
				"ok":           false,
				"series_count": p.SeriesCount,
				"movie_count":  p.MovieCount,
				"last_sync":    p.LastSync,
				"error":        syncErr.Error(),
			})
			return
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":           true,
			"server_name":  p.ServerName,
			"series_count": p.SeriesCount,
			"movie_count":  p.MovieCount,
			"last_sync":    p.LastSync,
			"error":        "",
		})
	})))

	mux.Handle("POST /api/emby/refresh", csrf.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !requireAction(w, r) {
			return
		}
		if em == nil {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "Emby 服务未就绪"})
			return
		}
		var reqBody struct {
			ItemID string `json:"item_id"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&reqBody); err != nil && !errors.Is(err, io.EOF) {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "无效的请求格式"})
			return
		}
		client, _, err := em.clientFromConfig(r.Context(), nil)
		if err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		rCtx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
		defer cancel()
		if err := client.RefreshLibrary(rCtx, reqBody.ItemID); err != nil {
			writeJSONResponse(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		if strings.TrimSpace(reqBody.ItemID) != "" {
			_ = em.RefreshSeriesEpisodes(r.Context(), reqBody.ItemID)
		} else {
			subs := mpSubs(r.Context())
			go func() {
				_ = em.SyncNow(context.Background(), subs)
			}()
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":      true,
			"message": "已通知 Emby 扫描媒体库并刷新缓存",
		})
	})))
}
