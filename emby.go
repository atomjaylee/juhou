package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/atomjaylee/juhou/internal/emby"
	"github.com/atomjaylee/juhou/internal/jobs"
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
	background *jobs.Group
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
	onSync           func(context.Context)
}

func (m *embyManager) SetOnSync(fn func(context.Context)) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.onSync = fn
	m.mu.Unlock()
}

func (m *embyManager) fireOnSync() {
	if m == nil {
		return
	}
	m.mu.RLock()
	fn := m.onSync
	m.mu.RUnlock()
	if fn != nil {
		m.background.Go("emby auto stamp", fn)
	}
}

func newEmbyManager(db *sql.DB, now func() time.Time) *embyManager {
	if now == nil {
		now = time.Now
	}
	m := &embyManager{
		background:       jobs.New(context.Background()),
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
	jobs.Periodic(ctx, "emby sync", embySyncInterval, func(initial bool) error {
		cfg, _, err := m.LoadConfig(ctx)
		if err != nil || !cfg.Configured() {
			return err
		}
		if initial {
			m.mu.RLock()
			age := m.now().Sub(m.lastSync)
			fresh := len(m.items) > 0 && m.status != "error" && age >= 0 && age < embySyncInterval
			missingServerID := m.serverID == ""
			m.mu.RUnlock()
			if fresh {
				if missingServerID {
					return m.SyncFollowing(ctx, mpSubs())
				}
				return nil
			}
		}
		return m.SyncNow(ctx, mpSubs())
	})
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

type embyIndex struct {
	byTMDB           map[embyItemKey]emby.MediaItem
	byTitle          map[embyTitleKey]emby.MediaItem
	episodesBySeries map[string][]emby.EpisodeInfo
}

func buildEmbyIndexFromParts(items []emby.MediaItem, episodesBySeries map[string][]emby.EpisodeInfo) *embyIndex {
	idx := &embyIndex{
		byTMDB:           make(map[embyItemKey]emby.MediaItem, len(items)),
		byTitle:          make(map[embyTitleKey]emby.MediaItem, len(items)),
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
