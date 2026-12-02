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
	"strings"
	"sync"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
	"github.com/atomjaylee/juhou/internal/emby"
	"github.com/atomjaylee/juhou/internal/moviepilot"
)

const (
	embySyncInterval = 5 * time.Minute
	embySnapshotID   = "emby-library"
)

type embyViewState struct {
	Configured       bool
	BaseURL          string
	ServerName       string
	Version          string
	Status           string
	LastSync         time.Time
	LastError        string
	Items            []emby.MediaItem
	EpisodesBySeries map[string][]emby.EpisodeInfo
	SeriesCount      int
	MovieCount       int
}

type embyCachedPayload struct {
	ServerName       string                        `json:"server_name,omitempty"`
	Version          string                        `json:"version,omitempty"`
	Items            []emby.MediaItem              `json:"items"`
	EpisodesBySeries map[string][]emby.EpisodeInfo `json:"episodes_by_series,omitempty"`
}

type embyManager struct {
	db         *sql.DB
	httpClient *http.Client
	now        func() time.Time

	mu               sync.RWMutex
	serverName       string
	version          string
	items            []emby.MediaItem
	episodesBySeries map[string][]emby.EpisodeInfo
	seriesCount      int
	movieCount       int
	lastSync         time.Time
	lastErr          string
	status           string
}

func newEmbyManager(db *sql.DB, now func() time.Time) *embyManager {
	if now == nil {
		now = time.Now
	}
	m := &embyManager{
		db:               db,
		httpClient:       &http.Client{Timeout: 15 * time.Second},
		now:              now,
		episodesBySeries: map[string][]emby.EpisodeInfo{},
		status:           "unconfigured",
	}
	m.loadCachedSnapshot(context.Background())
	return m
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
	m.version = cached.Version
	m.items = cached.Items
	if cached.EpisodesBySeries != nil {
		m.episodesBySeries = cached.EpisodesBySeries
	}
	m.seriesCount, m.movieCount = sc, mc
	if last.Valid {
		if t, perr := time.Parse(time.RFC3339, last.String); perr == nil {
			m.lastSync = t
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

	pick := func(dbKey, envKey string) string {
		if v := strings.TrimSpace(stored[dbKey]); v != "" {
			return v
		}
		return strings.TrimSpace(os.Getenv(envKey))
	}

	cfg := emby.Config{
		BaseURL: pick("emby_url", "EMBY_URL"),
		APIKey:  pick("emby_api_key", "EMBY_API_KEY"),
		HTTP:    m.httpClient,
	}
	source := ""
	if cfg.Configured() {
		if fromDB {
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
		m.mu.Lock()
		m.serverName = ""
		m.version = ""
		m.items = nil
		m.episodesBySeries = map[string][]emby.EpisodeInfo{}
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
	return tx.Commit()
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

func (m *embyManager) SyncNow(ctx context.Context, mpSubs []moviepilot.Subscription) error {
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
		m.seriesCount = 0
		m.movieCount = 0
		m.lastSync = time.Time{}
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

	syncCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()

	sysInfo, sysErr := client.SystemInfo(syncCtx)
	items, err := client.ListLibrary(syncCtx)
	if err != nil {
		m.mu.Lock()
		m.lastErr = err.Error()
		m.status = "error"
		m.mu.Unlock()
		if m.db != nil {
			_, _ = m.db.ExecContext(ctx, `INSERT INTO source_snapshot (id, failed) VALUES (?, 1)
				ON CONFLICT(id) DO UPDATE SET failed = 1`, embySnapshotID)
		}
		return err
	}

	mpIdx := buildMPSubIndex(mpSubs)
	m.mu.RLock()
	nextEpisodes := make(map[string][]emby.EpisodeInfo, len(m.episodesBySeries))
	for k, v := range m.episodesBySeries {
		nextEpisodes[k] = v
	}
	m.mu.RUnlock()

	liveIDs := map[string]bool{}
	for _, it := range items {
		liveIDs[it.ID] = true
		if !strings.EqualFold(it.Type, "series") {
			continue
		}
		if _, matched := mpIdx.matchCard(it.TMDBID, it.Name, 0, false); matched {
			eps, eerr := client.ListSeriesEpisodes(syncCtx, it.ID)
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
	checked := m.now()

	serverName := sysInfo.ServerName
	version := sysInfo.Version
	if sysErr != nil {
		m.mu.RLock()
		serverName = m.serverName
		version = m.version
		m.mu.RUnlock()
	}

	if m.db != nil {
		cached := embyCachedPayload{
			ServerName:       serverName,
			Version:          version,
			Items:            items,
			EpisodesBySeries: nextEpisodes,
		}
		if payload, merr := json.Marshal(cached); merr == nil {
			_, _ = m.db.ExecContext(ctx, `INSERT INTO source_snapshot (id, last_success, payload, failed) VALUES (?, ?, ?, 0)
				ON CONFLICT(id) DO UPDATE SET last_success = excluded.last_success, payload = excluded.payload, failed = 0`,
				embySnapshotID, checked.UTC().Format(time.RFC3339), string(payload))
		}
	}

	m.mu.Lock()
	m.serverName = serverName
	m.version = version
	m.items = items
	m.episodesBySeries = nextEpisodes
	m.seriesCount = sc
	m.movieCount = mc
	m.lastSync = checked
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
	if m.episodesBySeries == nil {
		m.episodesBySeries = map[string][]emby.EpisodeInfo{}
	}
	m.episodesBySeries[seriesID] = fetched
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
	if m.episodesBySeries == nil {
		m.episodesBySeries = map[string][]emby.EpisodeInfo{}
	}
	m.episodesBySeries[seriesID] = fetched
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
		if err := m.SyncNow(ctx, mpSubs()); err != nil && ctx.Err() == nil {
			log.Printf("emby initial sync: %v", err)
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
	items := make([]emby.MediaItem, len(m.items))
	copy(items, m.items)
	epCopy := make(map[string][]emby.EpisodeInfo, len(m.episodesBySeries))
	for k, v := range m.episodesBySeries {
		epCopy[k] = v
	}
	status := m.status
	if status == "" || status == "unconfigured" {
		status = "pending"
	}
	return embyViewState{
		Configured:       true,
		BaseURL:          strings.TrimRight(cfg.BaseURL, "/"),
		ServerName:       m.serverName,
		Version:          m.version,
		Status:           status,
		LastSync:         m.lastSync,
		LastError:        m.lastErr,
		Items:            items,
		EpisodesBySeries: epCopy,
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

func buildEmbyIndex(state embyViewState) embyIndex {
	idx := embyIndex{
		byTMDB:           make(map[embyItemKey]emby.MediaItem, len(state.Items)),
		byTitle:          make(map[embyTitleKey]emby.MediaItem, len(state.Items)),
		episodesBySeries: state.EpisodesBySeries,
	}
	for _, it := range state.Items {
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
			_ = em.SyncNow(r.Context(), mpSubs(r.Context()))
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
		err := em.SyncNow(r.Context(), mpSubs(r.Context()))
		p := em.publicPayload(r.Context())
		if err != nil {
			writeJSONResponse(w, http.StatusOK, map[string]any{
				"ok":           false,
				"series_count": p.SeriesCount,
				"movie_count":  p.MovieCount,
				"last_sync":    p.LastSync,
				"error":        err.Error(),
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
		_ = em.SyncNow(r.Context(), mpSubs(r.Context()))
		if strings.TrimSpace(reqBody.ItemID) != "" {
			_ = em.RefreshSeriesEpisodes(r.Context(), reqBody.ItemID)
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":      true,
			"message": "已通知 Emby 扫描媒体库并刷新缓存",
		})
	})))
}
