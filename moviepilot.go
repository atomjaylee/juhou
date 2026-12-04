package main

import (
	"cmp"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
	"github.com/atomjaylee/juhou/internal/emby"
	"github.com/atomjaylee/juhou/internal/moviepilot"
)

const (
	mpSyncInterval          = 10 * time.Minute
	mpSubSearchCooldown     = 30 * time.Second
	mpSnapshotID            = "moviepilot-subscribes"
	mpMaxDetailEpisodes     = 5000
	maxEpisodeSearchSites   = 5
)

type mpViewState struct {
	Configured   bool
	BaseURL      string
	Status       string
	LastSync     time.Time
	LastError    string
	Subs         []moviepilot.Subscription
	Downloads    []moviepilot.DownloadTask
	DoubanTotals map[int]int
}

type mpDoubanTotalEntry struct {
	TotalEp   int
	DoubanID  string
	CheckedAt time.Time
}

type mpCachedEpSearch struct {
	CreatedAt   time.Time
	SubID       int
	Title       string
	Season      int
	Episode     int
	MediaSource string
	MediaID     string
	SavePath    string
	Hits        []moviepilot.TorrentSearchHit
}

type mpManager struct {
	db         *sql.DB
	config     *configStore
	httpClient *http.Client
	now        func() time.Time

	mu        sync.RWMutex
	subs      []moviepilot.Subscription
	downloads []moviepilot.DownloadTask
	lastSync  time.Time
	lastErr   string
	status    string

	sitesMu sync.Mutex
	sites   []moviepilot.SiteInfo
	sitesAt time.Time

	doubanMu    sync.RWMutex
	doubanCache map[string]mpDoubanTotalEntry

	epSearchMu     sync.Mutex
	epSearchActive bool
	lastSubSearch  time.Time
	epSearches     map[string]mpCachedEpSearch
}

func newMPManager(db *sql.DB, now func() time.Time) *mpManager {
	if now == nil {
		now = time.Now
	}
	m := &mpManager{
		db:          db,
		httpClient:  &http.Client{Timeout: 15 * time.Second},
		now:         now,
		status:      "unconfigured",
		doubanCache: map[string]mpDoubanTotalEntry{},
		epSearches:  map[string]mpCachedEpSearch{},
	}
	m.loadCachedSnapshot(context.Background())
	return m
}

func (m *mpManager) SetConfigStore(store *configStore) {
	if m != nil {
		m.config = store
	}
}

func doubanSubCacheKey(sub moviepilot.Subscription) string {
	return strconv.Itoa(sub.ID) + ":" + strings.TrimSpace(sub.Name) + ":" + strconv.Itoa(sub.Season)
}

func (m *mpManager) lookupSubDoubanTotal(ctx context.Context, client *moviepilot.Client, sub moviepilot.Subscription) (int, string) {
	if m == nil || sub.IsMovie() {
		return 0, ""
	}
	key := doubanSubCacheKey(sub)
	now := m.now()

	m.doubanMu.RLock()
	if ent, ok := m.doubanCache[key]; ok && now.Sub(ent.CheckedAt) < 12*time.Hour {
		m.doubanMu.RUnlock()
		return ent.TotalEp, ent.DoubanID
	}
	m.doubanMu.RUnlock()

	if client == nil {
		return 0, ""
	}
	total, did, err := client.LookupDoubanTotalEpisodes(ctx, sub.DoubanID, sub.Name, sub.Year, sub.Season)
	if err != nil {
		return 0, ""
	}

	m.doubanMu.Lock()
	if m.doubanCache == nil {
		m.doubanCache = map[string]mpDoubanTotalEntry{}
	}
	m.doubanCache[key] = mpDoubanTotalEntry{
		TotalEp:   total,
		DoubanID:  did,
		CheckedAt: now,
	}
	m.doubanMu.Unlock()
	return total, did
}

func (m *mpManager) resolveEpisodeTarget(ctx context.Context, subID int, tmdbID int64, mediaSource, mediaID, title string, season int) (string, string, string, int, string) {
	ms := strings.TrimSpace(mediaSource)
	mid := strings.TrimSpace(mediaID)
	t := strings.TrimSpace(title)
	sNum := season
	savePath := ""

	if subID > 0 {
		for _, sub := range m.State(ctx).Subs {
			if sub.ID == subID {
				if ms == "" {
					ms = strings.TrimSpace(sub.MediaSource)
				}
				if mid == "" {
					if strings.TrimSpace(sub.MediaID) != "" {
						mid = strings.TrimSpace(sub.MediaID)
					} else if sub.TMDBID > 0 {
						mid = strconv.FormatInt(sub.TMDBID, 10)
					}
				}
				if t == "" {
					t = strings.TrimSpace(sub.Name)
				}
				if sNum <= 0 && sub.Season > 0 {
					sNum = sub.Season
				}
				savePath = strings.TrimSpace(sub.SavePath)
				break
			}
		}
	}
	if mid == "" && tmdbID > 0 {
		mid = strconv.FormatInt(tmdbID, 10)
	}
	if ms == "" {
		ms = "themoviedb"
	}
	if sNum <= 0 {
		sNum = 1
	}
	return ms, mid, t, sNum, savePath
}

func (m *mpManager) ListSitesCached(ctx context.Context) ([]moviepilot.SiteInfo, error) {
	now := m.now()
	m.sitesMu.Lock()
	if len(m.sites) > 0 && now.Sub(m.sitesAt) < 5*time.Minute {
		cached := make([]moviepilot.SiteInfo, len(m.sites))
		copy(cached, m.sites)
		m.sitesMu.Unlock()
		return cached, nil
	}
	m.sitesMu.Unlock()

	client, _, err := m.clientFromConfig(ctx, nil)
	if err != nil {
		return nil, err
	}
	sCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	sites, err := client.ListSites(sCtx)
	if err != nil {
		return nil, err
	}

	m.sitesMu.Lock()
	m.sites = make([]moviepilot.SiteInfo, len(sites))
	copy(m.sites, sites)
	m.sitesAt = now
	m.sitesMu.Unlock()
	return sites, nil
}

func (m *mpManager) storeEpisodeSearch(subID int, title string, season, episode int, mediaSource, mediaID, savePath string, hits []moviepilot.TorrentSearchHit) string {
	now := m.now()
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return strconv.FormatInt(now.UnixNano(), 16)
	}
	token := hex.EncodeToString(buf[:])

	m.epSearchMu.Lock()
	defer m.epSearchMu.Unlock()
	if m.epSearches == nil {
		m.epSearches = map[string]mpCachedEpSearch{}
	}
	for k, v := range m.epSearches {
		if now.Sub(v.CreatedAt) > 20*time.Minute {
			delete(m.epSearches, k)
		}
	}
	for len(m.epSearches) >= 32 {
		var oldestKey string
		var oldestTime time.Time
		for k, v := range m.epSearches {
			if oldestKey == "" || v.CreatedAt.Before(oldestTime) {
				oldestKey = k
				oldestTime = v.CreatedAt
			}
		}
		if oldestKey == "" {
			break
		}
		delete(m.epSearches, oldestKey)
	}
	m.epSearches[token] = mpCachedEpSearch{
		CreatedAt:   now,
		SubID:       subID,
		Title:       title,
		Season:      season,
		Episode:     episode,
		MediaSource: mediaSource,
		MediaID:     mediaID,
		SavePath:    savePath,
		Hits:        hits,
	}
	return token
}

func (m *mpManager) getEpisodeSearchHit(token string, idx int) (mpCachedEpSearch, moviepilot.TorrentSearchHit, bool) {
	key := strings.TrimSpace(token)
	if key == "" {
		return mpCachedEpSearch{}, moviepilot.TorrentSearchHit{}, false
	}
	now := m.now()
	m.epSearchMu.Lock()
	defer m.epSearchMu.Unlock()
	entry, ok := m.epSearches[key]
	if !ok {
		return mpCachedEpSearch{}, moviepilot.TorrentSearchHit{}, false
	}
	if now.Sub(entry.CreatedAt) > 20*time.Minute {
		delete(m.epSearches, key)
		return mpCachedEpSearch{}, moviepilot.TorrentSearchHit{}, false
	}
	if idx < 0 || idx >= len(entry.Hits) {
		return mpCachedEpSearch{}, moviepilot.TorrentSearchHit{}, false
	}
	return entry, entry.Hits[idx], true
}

func (m *mpManager) loadCachedSnapshot(ctx context.Context) {
	if m.db == nil {
		return
	}
	var last sql.NullString
	var payload string
	var failed int
	err := m.db.QueryRowContext(ctx, `SELECT last_success, payload, failed FROM source_snapshot WHERE id = ?`, mpSnapshotID).Scan(&last, &payload, &failed)
	if err != nil {
		return
	}
	var subs []moviepilot.Subscription
	if json.Unmarshal([]byte(payload), &subs) != nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.subs = subs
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

func (m *mpManager) LoadConfig(ctx context.Context) (moviepilot.Config, string, error) {
	stored := map[string]string{}
	fromDB := false
	if m.db != nil {
		rows, err := m.db.QueryContext(ctx, `SELECT key, value FROM app_setting WHERE key IN ('mp_url', 'mp_api_key', 'mp_username', 'mp_password')`)
		if err != nil {
			return moviepilot.Config{}, "", err
		}
		defer rows.Close()
		for rows.Next() {
			var k, v string
			if err := rows.Scan(&k, &v); err != nil {
				return moviepilot.Config{}, "", err
			}
			stored[k] = v
			if strings.TrimSpace(v) != "" {
				fromDB = true
			}
		}
		if err := rows.Err(); err != nil {
			return moviepilot.Config{}, "", err
		}
	}

	var fileCfg moviepilotFileConfig
	fromFile := false
	if m.config != nil {
		fileCfg = m.config.Snapshot().MoviePilot
		if strings.TrimSpace(fileCfg.URL) != "" || strings.TrimSpace(fileCfg.APIKey) != "" || strings.TrimSpace(fileCfg.Username) != "" || fileCfg.Password != "" {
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

	cfg := moviepilot.Config{
		BaseURL:  pick(fileCfg.URL, "mp_url", "MOVIEPILOT_URL"),
		APIKey:   pick(fileCfg.APIKey, "mp_api_key", "MOVIEPILOT_API_KEY"),
		Username: pick(fileCfg.Username, "mp_username", "MOVIEPILOT_USERNAME"),
		Password: fileCfg.Password,
		HTTP:     m.httpClient,
	}
	if cfg.Password == "" {
		cfg.Password = stored["mp_password"]
	}
	if cfg.Password == "" {
		cfg.Password = os.Getenv("MOVIEPILOT_PASSWORD")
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

type mpConfigPatch struct {
	URL         string `json:"url"`
	APIKey      string `json:"api_key"`
	Username    string `json:"username"`
	Password    string `json:"password"`
	ClearSecret bool   `json:"clear_secret"`
	Disconnect  bool   `json:"disconnect"`
}

func validateMPURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("MoviePilot 地址不能为空")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", errors.New("MoviePilot 地址格式无效")
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "http" && scheme != "https") || u.Host == "" {
		return "", errors.New("MoviePilot 地址需包含 http:// 或 https://")
	}
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawQuery = ""
	u.Fragment = ""
	return strings.TrimRight(u.String(), "/"), nil
}

func (m *mpManager) SaveConfig(ctx context.Context, patch mpConfigPatch) error {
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
		if _, err := tx.ExecContext(ctx, `DELETE FROM app_setting WHERE key IN ('mp_url', 'mp_api_key', 'mp_username', 'mp_password')`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM source_snapshot WHERE id = ?`, mpSnapshotID); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		if m.config != nil {
			if err := m.config.Update(func(c *appConfig) {
				c.MoviePilot = moviepilotFileConfig{}
			}); err != nil {
				return err
			}
		}
		m.mu.Lock()
		m.subs = nil
		m.downloads = nil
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
	normalizedURL, err := validateMPURL(nextURL)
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

	if err := upsert("mp_url", normalizedURL); err != nil {
		return err
	}
	if patch.ClearSecret {
		if _, err := tx.ExecContext(ctx, `DELETE FROM app_setting WHERE key IN ('mp_api_key', 'mp_password')`); err != nil {
			return err
		}
	}
	if key := strings.TrimSpace(patch.APIKey); key != "" {
		if err := upsert("mp_api_key", key); err != nil {
			return err
		}
	}
	if user := strings.TrimSpace(patch.Username); user != "" {
		if err := upsert("mp_username", user); err != nil {
			return err
		}
	}
	if patch.Password != "" {
		if err := upsert("mp_password", patch.Password); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if m.config != nil {
		nextAPIKey := existing.APIKey
		nextUser := existing.Username
		nextPass := existing.Password
		if patch.ClearSecret {
			nextAPIKey = ""
			nextPass = ""
		}
		if key := strings.TrimSpace(patch.APIKey); key != "" {
			nextAPIKey = key
		}
		if user := strings.TrimSpace(patch.Username); user != "" {
			nextUser = user
		}
		if patch.Password != "" {
			nextPass = patch.Password
		}
		if err := m.config.Update(func(c *appConfig) {
			c.MoviePilot = moviepilotFileConfig{
				URL:      normalizedURL,
				APIKey:   nextAPIKey,
				Username: nextUser,
				Password: nextPass,
			}
		}); err != nil {
			return err
		}
	}
	return nil
}

func (m *mpManager) clientFromConfig(ctx context.Context, override *mpConfigPatch) (*moviepilot.Client, moviepilot.Config, error) {
	saved, _, err := m.LoadConfig(ctx)
	if err != nil {
		return nil, moviepilot.Config{}, err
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
		if user := strings.TrimSpace(override.Username); user != "" {
			cfg.Username = user
		}
		if override.Password != "" {
			cfg.Password = override.Password
		} else if override.ClearSecret {
			cfg.Password = ""
		}
	}
	cfg.HTTP = m.httpClient
	client, err := moviepilot.NewClient(cfg)
	return client, cfg, err
}

func (m *mpManager) SyncNow(ctx context.Context) error {
	cfg, _, err := m.LoadConfig(ctx)
	if err != nil {
		return err
	}
	if !cfg.Configured() {
		m.mu.Lock()
		m.subs = nil
		m.downloads = nil
		m.lastSync = time.Time{}
		m.lastErr = ""
		m.status = "unconfigured"
		m.mu.Unlock()
		return nil
	}

	client, err := moviepilot.NewClient(cfg)
	if err != nil {
		m.mu.Lock()
		m.lastErr = err.Error()
		m.status = "error"
		m.mu.Unlock()
		return err
	}

	syncCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	subs, _, err := client.ListSubscriptions(syncCtx)
	if err != nil {
		m.mu.Lock()
		m.lastErr = err.Error()
		m.status = "error"
		m.mu.Unlock()
		if m.db != nil {
			_, _ = m.db.ExecContext(ctx, `INSERT INTO source_snapshot (id, failed) VALUES (?, 1)
				ON CONFLICT(id) DO UPDATE SET failed = 1`, mpSnapshotID)
		}
		return err
	}

	lookedUp := 0
	for _, sub := range subs {
		if sub.IsMovie() || sub.TotalEpisode > 1 {
			continue
		}
		if lookedUp >= 8 {
			break
		}
		lookedUp++
		dCtx, dCancel := context.WithTimeout(ctx, 5*time.Second)
		_, _ = m.lookupSubDoubanTotal(dCtx, client, sub)
		dCancel()
	}

	checked := m.now()
	if m.db != nil {
		if payload, merr := json.Marshal(subs); merr == nil {
			_, _ = m.db.ExecContext(ctx, `INSERT INTO source_snapshot (id, last_success, payload, failed) VALUES (?, ?, ?, 0)
				ON CONFLICT(id) DO UPDATE SET last_success = excluded.last_success, payload = excluded.payload, failed = 0`,
				mpSnapshotID, checked.UTC().Format(time.RFC3339), string(payload))
		}
	}

	m.mu.Lock()
	m.subs = subs
	m.downloads = nil
	m.lastSync = checked
	m.lastErr = ""
	m.status = "ok"
	m.mu.Unlock()
	return nil
}

func (m *mpManager) Start(ctx context.Context) {
	cfg, _, err := m.LoadConfig(ctx)
	if err == nil && cfg.Configured() {
		if err := m.SyncNow(ctx); err != nil && ctx.Err() == nil {
			log.Printf("moviepilot initial sync: %v", err)
		}
	}
	ticker := time.NewTicker(mpSyncInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			cfg, _, err := m.LoadConfig(ctx)
			if err == nil && cfg.Configured() {
				if err := m.SyncNow(ctx); err != nil && ctx.Err() == nil {
					log.Printf("moviepilot sync: %v", err)
				}
			}
		}
	}
}

func (m *mpManager) State(ctx context.Context) mpViewState {
	if m == nil {
		return mpViewState{Status: "unconfigured"}
	}
	cfg, _, _ := m.LoadConfig(ctx)
	configured := cfg.Configured()

	m.mu.RLock()
	subs := make([]moviepilot.Subscription, len(m.subs))
	copy(subs, m.subs)
	downloads := make([]moviepilot.DownloadTask, len(m.downloads))
	copy(downloads, m.downloads)
	status := m.status
	lastSync := m.lastSync
	lastErr := m.lastErr
	m.mu.RUnlock()

	if !configured {
		status = "unconfigured"
		subs = nil
		downloads = nil
	} else if status == "" || status == "unconfigured" {
		status = "pending"
	}

	var doubanTotals map[int]int
	if configured && len(subs) > 0 {
		m.doubanMu.RLock()
		for _, sub := range subs {
			if sub.IsMovie() {
				continue
			}
			if ent, ok := m.doubanCache[doubanSubCacheKey(sub)]; ok && ent.TotalEp > 0 {
				if doubanTotals == nil {
					doubanTotals = map[int]int{}
				}
				doubanTotals[sub.ID] = ent.TotalEp
			}
		}
		m.doubanMu.RUnlock()
	}

	return mpViewState{
		Configured:   configured,
		BaseURL:      strings.TrimRight(cfg.BaseURL, "/"),
		Status:       status,
		LastSync:     lastSync,
		LastError:    lastErr,
		Subs:         subs,
		Downloads:    downloads,
		DoubanTotals: doubanTotals,
	}
}

type mpSubIndex struct {
	bySeason      map[mpSeasonKey]moviepilot.Subscription
	byTMDB        map[mpTMDBKey]moviepilot.Subscription
	byTitleSeason map[mpTitleKey]moviepilot.Subscription
	byTitle       map[mpTitleAnyKey]moviepilot.Subscription
}

type mpSeasonKey struct {
	tmdbID  int64
	isMovie bool
	season  int
}

type mpTMDBKey struct {
	tmdbID  int64
	isMovie bool
}

type mpTitleKey struct {
	title   string
	isMovie bool
	season  int
}

type mpTitleAnyKey struct {
	title   string
	isMovie bool
}

func normalizeMPTitle(raw string) string {
	return strings.TrimSpace(strings.ToLower(raw))
}

func buildMPSubIndex(subs []moviepilot.Subscription) mpSubIndex {
	idx := mpSubIndex{
		bySeason:      make(map[mpSeasonKey]moviepilot.Subscription, len(subs)),
		byTMDB:        make(map[mpTMDBKey]moviepilot.Subscription, len(subs)),
		byTitleSeason: make(map[mpTitleKey]moviepilot.Subscription, len(subs)),
		byTitle:       make(map[mpTitleAnyKey]moviepilot.Subscription, len(subs)),
	}
	for _, s := range subs {
		isMovie := s.IsMovie()
		if s.TMDBID > 0 {
			sk := mpSeasonKey{tmdbID: s.TMDBID, isMovie: isMovie, season: s.Season}
			if _, exists := idx.bySeason[sk]; !exists {
				idx.bySeason[sk] = s
			}
			if isMovie || s.Season == 0 {
				tk := mpTMDBKey{tmdbID: s.TMDBID, isMovie: isMovie}
				if _, exists := idx.byTMDB[tk]; !exists {
					idx.byTMDB[tk] = s
				}
			}
		}
		if title := normalizeMPTitle(s.Name); title != "" {
			tk := mpTitleKey{title: title, isMovie: isMovie, season: s.Season}
			if _, exists := idx.byTitleSeason[tk]; !exists {
				idx.byTitleSeason[tk] = s
			}
			ak := mpTitleAnyKey{title: title, isMovie: isMovie}
			if _, exists := idx.byTitle[ak]; !exists {
				idx.byTitle[ak] = s
			}
		}
	}
	return idx
}

func (idx mpSubIndex) match(tmdbID int64, season int, isMovie bool) (moviepilot.Subscription, bool) {
	if tmdbID <= 0 {
		return moviepilot.Subscription{}, false
	}
	if isMovie {
		if s, ok := idx.byTMDB[mpTMDBKey{tmdbID: tmdbID, isMovie: true}]; ok {
			return s, true
		}
		return moviepilot.Subscription{}, false
	}
	if season > 0 {
		if s, ok := idx.bySeason[mpSeasonKey{tmdbID: tmdbID, isMovie: false, season: season}]; ok {
			return s, true
		}
		if s, ok := idx.bySeason[mpSeasonKey{tmdbID: tmdbID, isMovie: false, season: 0}]; ok {
			return s, true
		}
		return moviepilot.Subscription{}, false
	}
	// Season unknown on card: match season 1 or generic subscription if unique/present.
	if s, ok := idx.bySeason[mpSeasonKey{tmdbID: tmdbID, isMovie: false, season: 0}]; ok {
		return s, true
	}
	if s, ok := idx.bySeason[mpSeasonKey{tmdbID: tmdbID, isMovie: false, season: 1}]; ok {
		return s, true
	}
	for k, s := range idx.bySeason {
		if k.tmdbID == tmdbID && !k.isMovie {
			return s, true
		}
	}
	return moviepilot.Subscription{}, false
}

func (idx mpSubIndex) matchCard(tmdbID int64, title string, season int, isMovie bool) (moviepilot.Subscription, bool) {
	if s, ok := idx.match(tmdbID, season, isMovie); ok {
		return s, true
	}
	norm := normalizeMPTitle(title)
	if norm == "" {
		return moviepilot.Subscription{}, false
	}
	compatible := func(s moviepilot.Subscription) bool {
		return tmdbID <= 0 || s.TMDBID <= 0 || s.TMDBID == tmdbID
	}
	if isMovie {
		if s, ok := idx.byTitle[mpTitleAnyKey{title: norm, isMovie: true}]; ok && compatible(s) {
			return s, true
		}
		return moviepilot.Subscription{}, false
	}
	if season > 0 {
		if s, ok := idx.byTitleSeason[mpTitleKey{title: norm, isMovie: false, season: season}]; ok && compatible(s) {
			return s, true
		}
		if s, ok := idx.byTitleSeason[mpTitleKey{title: norm, isMovie: false, season: 0}]; ok && compatible(s) {
			return s, true
		}
		return moviepilot.Subscription{}, false
	}
	if s, ok := idx.byTitleSeason[mpTitleKey{title: norm, isMovie: false, season: 0}]; ok && compatible(s) {
		return s, true
	}
	if s, ok := idx.byTitleSeason[mpTitleKey{title: norm, isMovie: false, season: 1}]; ok && compatible(s) {
		return s, true
	}
	if s, ok := idx.byTitle[mpTitleAnyKey{title: norm, isMovie: false}]; ok && compatible(s) {
		return s, true
	}
	return moviepilot.Subscription{}, false
}

func formatMPQuality(s moviepilot.Subscription) string {
	var parts []string
	if res := strings.TrimSpace(s.Resolution); res != "" {
		parts = append(parts, res)
	} else if q := strings.TrimSpace(s.Quality); q != "" {
		parts = append(parts, q)
	}
	if eff := strings.TrimSpace(s.Effect); eff != "" {
		parts = append(parts, eff)
	}
	if s.BestVersion {
		parts = append(parts, "洗版")
	}
	return strings.Join(parts, " · ")
}

type mpConfigPublicPayload struct {
	Configured    bool   `json:"configured"`
	URL           string `json:"url"`
	HasAPIKey     bool   `json:"has_api_key"`
	Username      string `json:"username"`
	HasPassword   bool   `json:"has_password"`
	Source        string `json:"source"`
	Status        string `json:"status"`
	LastSync      string `json:"last_sync,omitempty"`
	LastError     string `json:"last_error,omitempty"`
	SubCount      int    `json:"sub_count"`
	DownloadCount int    `json:"download_count"`
}

func (m *mpManager) publicPayload(ctx context.Context) mpConfigPublicPayload {
	cfg, source, _ := m.LoadConfig(ctx)
	state := m.State(ctx)
	lastSync := ""
	if !state.LastSync.IsZero() {
		lastSync = state.LastSync.In(catalog.Beijing).Format("01月02日 15:04")
	}
	return mpConfigPublicPayload{
		Configured:    state.Configured,
		URL:           cfg.BaseURL,
		HasAPIKey:     strings.TrimSpace(cfg.APIKey) != "",
		Username:      cfg.Username,
		HasPassword:   cfg.Password != "",
		Source:        source,
		Status:        state.Status,
		LastSync:      lastSync,
		LastError:     state.LastError,
		SubCount:      len(state.Subs),
		DownloadCount: len(state.Downloads),
	}
}

func writeJSONResponse(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

const mpTorrentSearchTimeout = 60 * time.Second

func (m *mpManager) torrentSearchClient(ctx context.Context) (*moviepilot.Client, error) {
	_, cfg, err := m.clientFromConfig(ctx, nil)
	if err != nil {
		return nil, err
	}
	cfg.HTTP = &http.Client{Timeout: mpTorrentSearchTimeout}
	if m.httpClient != nil {
		cfg.HTTP.Transport = m.httpClient.Transport
	}
	return moviepilot.NewClient(cfg)
}

func registerMoviePilotRoutes(mux *http.ServeMux, mp *mpManager, em *embyManager) {
	csrf := http.NewCrossOriginProtection()
	requireAction := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Header.Get("X-Juhou-Action") != "1" {
			http.Error(w, "action header required", http.StatusForbidden)
			return false
		}
		return true
	}

	mux.HandleFunc("GET /api/mp/config", func(w http.ResponseWriter, r *http.Request) {
		if mp == nil {
			writeJSONResponse(w, http.StatusOK, mpConfigPublicPayload{Status: "unconfigured"})
			return
		}
		writeJSONResponse(w, http.StatusOK, mp.publicPayload(r.Context()))
	})

	mux.Handle("POST /api/mp/config", csrf.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !requireAction(w, r) {
			return
		}
		if mp == nil {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "MoviePilot 服务未就绪"})
			return
		}
		var patch mpConfigPatch
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&patch); err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "无效的请求格式"})
			return
		}
		if err := mp.SaveConfig(r.Context(), patch); err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		if !patch.Disconnect {
			_ = mp.SyncNow(r.Context())
		}
		payload := mp.publicPayload(r.Context())
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":            true,
			"configured":    payload.Configured,
			"url":           payload.URL,
			"has_api_key":   payload.HasAPIKey,
			"username":      payload.Username,
			"has_password":  payload.HasPassword,
			"source":        payload.Source,
			"status":        payload.Status,
			"last_sync":     payload.LastSync,
			"last_error":    payload.LastError,
			"sub_count":     payload.SubCount,
			"download_count": payload.DownloadCount,
		})
	})))

	mux.Handle("POST /api/mp/test", csrf.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !requireAction(w, r) {
			return
		}
		if mp == nil {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "MoviePilot 服务未就绪"})
			return
		}
		var patch mpConfigPatch
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&patch); err != nil && !errors.Is(err, io.EOF) {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "无效的请求格式"})
			return
		}
		client, _, err := mp.clientFromConfig(r.Context(), &patch)
		if err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		res, err := client.Test(ctx)
		if err != nil {
			writeJSONResponse(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error(), "auth_mode": res.AuthMode})
			return
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":        true,
			"version":   res.Version,
			"sub_count": res.SubscriptionCount,
			"auth_mode": res.AuthMode,
		})
	})))

	mux.Handle("POST /api/mp/sync", csrf.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !requireAction(w, r) {
			return
		}
		if mp == nil {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "MoviePilot 服务未就绪"})
			return
		}
		err := mp.SyncNow(r.Context())
		p := mp.publicPayload(r.Context())
		if err != nil {
			writeJSONResponse(w, http.StatusOK, map[string]any{
				"ok":             false,
				"sub_count":      p.SubCount,
				"download_count": p.DownloadCount,
				"last_sync":      p.LastSync,
				"error":          err.Error(),
			})
			return
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":             true,
			"sub_count":      p.SubCount,
			"download_count": p.DownloadCount,
			"last_sync":      p.LastSync,
			"error":          "",
		})
	})))

	mux.Handle("POST /api/mp/subscribe", csrf.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !requireAction(w, r) {
			return
		}
		if mp == nil {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "MoviePilot 服务未就绪"})
			return
		}
		var reqBody struct {
			TMDBID      int64  `json:"tmdbid"`
			Name        string `json:"name"`
			Year        string `json:"year"`
			Kind        string `json:"kind"`
			Season      int    `json:"season"`
			BestVersion bool   `json:"best_version"`
			Resolution  string `json:"resolution"`
			Quality     string `json:"quality"`
			Effect      string `json:"effect"`
			Include     string `json:"include"`
			Exclude     string `json:"exclude"`
			SavePath    string `json:"save_path"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&reqBody); err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "无效的请求格式"})
			return
		}
		client, _, err := mp.clientFromConfig(r.Context(), nil)
		if err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		mpType := "电视剧"
		var seasonPtr *int
		if strings.EqualFold(reqBody.Kind, "movie") || reqBody.Kind == "电影" {
			mpType = "电影"
		} else if reqBody.Season > 0 {
			s := reqBody.Season
			seasonPtr = &s
		}
		var bestPtr *int
		if reqBody.BestVersion {
			b := 1
			bestPtr = &b
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		sub, msg, err := client.AddSubscription(ctx, moviepilot.AddRequest{
			Name:        strings.TrimSpace(reqBody.Name),
			Year:        strings.TrimSpace(reqBody.Year),
			Type:        mpType,
			TMDBID:      reqBody.TMDBID,
			Season:      seasonPtr,
			Resolution:  strings.TrimSpace(reqBody.Resolution),
			Quality:     strings.TrimSpace(reqBody.Quality),
			Effect:      strings.TrimSpace(reqBody.Effect),
			Include:     strings.TrimSpace(reqBody.Include),
			Exclude:     strings.TrimSpace(reqBody.Exclude),
			SavePath:    strings.TrimSpace(reqBody.SavePath),
			BestVersion: bestPtr,
		})
		if err != nil {
			writeJSONResponse(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		_ = mp.SyncNow(r.Context())
		if sub == nil {
			idx := buildMPSubIndex(mp.State(r.Context()).Subs)
			if matched, ok := idx.match(reqBody.TMDBID, reqBody.Season, mpType == "电影"); ok {
				sub = &matched
			}
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":           true,
			"subscription": sub,
			"message":      msg,
		})
	})))

	mux.Handle("POST /api/mp/subscribe/search", csrf.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !requireAction(w, r) {
			return
		}
		if mp == nil {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "MoviePilot 服务未就绪"})
			return
		}
		var reqBody struct {
			ID int `json:"id"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&reqBody); err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "无效的请求格式"})
			return
		}
		nowInstant := mp.now()
		mp.epSearchMu.Lock()
		if mp.epSearchActive {
			mp.epSearchMu.Unlock()
			writeJSONResponse(w, http.StatusTooManyRequests, map[string]any{"ok": false, "error": "当前已有检索任务正在进行，请稍后再试"})
			return
		}
		if !mp.lastSubSearch.IsZero() && nowInstant.Sub(mp.lastSubSearch) < mpSubSearchCooldown {
			wait := int((mpSubSearchCooldown - nowInstant.Sub(mp.lastSubSearch) + time.Second - 1) / time.Second)
			mp.epSearchMu.Unlock()
			writeJSONResponse(w, http.StatusTooManyRequests, map[string]any{"ok": false, "error": "补搜请求过于频繁，请 " + strconv.Itoa(wait) + " 秒后再试（避免远程主机过载）"})
			return
		}
		mp.epSearchActive = true
		mp.lastSubSearch = nowInstant
		mp.epSearchMu.Unlock()
		defer func() {
			mp.epSearchMu.Lock()
			mp.epSearchActive = false
			mp.epSearchMu.Unlock()
		}()

		client, _, err := mp.clientFromConfig(r.Context(), nil)
		if err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		msg, err := client.SearchSubscription(ctx, reqBody.ID)
		if err != nil {
			writeJSONResponse(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true, "message": msg})
	})))

	mux.Handle("POST /api/mp/subscribe/delete", csrf.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !requireAction(w, r) {
			return
		}
		if mp == nil {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "MoviePilot 服务未就绪"})
			return
		}
		var reqBody struct {
			ID int `json:"id"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&reqBody); err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "无效的请求格式"})
			return
		}
		client, _, err := mp.clientFromConfig(r.Context(), nil)
		if err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		if err := client.DeleteSubscription(ctx, reqBody.ID); err != nil {
			writeJSONResponse(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		_ = mp.SyncNow(r.Context())
		writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true, "message": "已取消 MoviePilot 订阅"})
	})))

	mux.HandleFunc("GET /api/mp/subscribe/detail", func(w http.ResponseWriter, r *http.Request) {
		if mp == nil {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "MoviePilot 服务未就绪"})
			return
		}
		id, err := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("id")))
		if err != nil || id <= 0 {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "无效的订阅 ID"})
			return
		}
		state := mp.State(r.Context())
		var target *moviepilot.Subscription
		for i := range state.Subs {
			if state.Subs[i].ID == id {
				s := state.Subs[i]
				target = &s
				break
			}
		}
		if target == nil {
			writeJSONResponse(w, http.StatusNotFound, map[string]any{"ok": false, "error": "未找到对应的 MoviePilot 订阅"})
			return
		}

		detail := buildMPSubscriptionDetail(r.Context(), mp, em, state, *target)
		writeJSONResponse(w, http.StatusOK, detail)
	})

	mux.Handle("POST /api/mp/subscribe/status", csrf.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !requireAction(w, r) {
			return
		}
		if mp == nil {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "MoviePilot 服务未就绪"})
			return
		}
		var reqBody struct {
			ID    int    `json:"id"`
			State string `json:"state"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&reqBody); err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "无效的请求格式"})
			return
		}
		cleanState := strings.ToUpper(strings.TrimSpace(reqBody.State))
		if cleanState != "R" && cleanState != "S" {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "状态仅支持 R 或 S"})
			return
		}
		client, _, err := mp.clientFromConfig(r.Context(), nil)
		if err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		msg, err := client.UpdateSubscriptionStatus(ctx, reqBody.ID, cleanState)
		if err != nil {
			writeJSONResponse(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		_ = mp.SyncNow(r.Context())
		label := moviepilot.Subscription{State: cleanState}.StateLabel()
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":          true,
			"state":       cleanState,
			"state_label": label,
			"message":     msg,
		})
	})))

	mux.Handle("POST /api/mp/subscribe/update", csrf.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !requireAction(w, r) {
			return
		}
		if mp == nil {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "MoviePilot 服务未就绪"})
			return
		}
		var reqBody moviepilot.UpdateRequest
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&reqBody); err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "无效的请求格式"})
			return
		}
		client, _, err := mp.clientFromConfig(r.Context(), nil)
		if err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		msg, err := client.UpdateSubscription(ctx, reqBody)
		if err != nil {
			writeJSONResponse(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		_ = mp.SyncNow(r.Context())
		var updated *moviepilot.Subscription
		for _, s := range mp.State(r.Context()).Subs {
			if s.ID == reqBody.ID {
				copySub := s
				updated = &copySub
				break
			}
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":           true,
			"subscription": updated,
			"message":      msg,
		})
	})))

	mux.HandleFunc("GET /api/mp/sites", func(w http.ResponseWriter, r *http.Request) {
		if mp == nil {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "MoviePilot 服务未就绪"})
			return
		}
		sites, err := mp.ListSitesCached(r.Context())
		if err != nil {
			writeJSONResponse(w, http.StatusOK, map[string]any{"ok": false, "sites": []moviepilot.SiteInfo{}, "error": err.Error()})
			return
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":    true,
			"sites": sites,
		})
	})

	mux.HandleFunc("GET /api/mp/episode/history", func(w http.ResponseWriter, r *http.Request) {
		if mp == nil {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "MoviePilot 服务未就绪"})
			return
		}
		q := r.URL.Query()
		subID, _ := strconv.Atoi(strings.TrimSpace(q.Get("sub_id")))
		tmdbID, _ := strconv.ParseInt(strings.TrimSpace(q.Get("tmdbid")), 10, 64)
		season, _ := strconv.Atoi(strings.TrimSpace(q.Get("season")))
		epNum, _ := strconv.Atoi(strings.TrimSpace(q.Get("episode")))
		if epNum <= 0 {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "缺少有效集数"})
			return
		}
		ms, mid, title, season, _ := mp.resolveEpisodeTarget(r.Context(), subID, tmdbID, q.Get("media_source"), q.Get("media_id"), q.Get("title"), season)
		client, _, err := mp.clientFromConfig(r.Context(), nil)
		if err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		hCtx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		records, err := client.ListEpisodeTransferHistory(hCtx, ms, mid, title, season, epNum)
		if err != nil {
			writeJSONResponse(w, http.StatusOK, map[string]any{"ok": false, "records": []moviepilot.TransferHistoryItem{}, "error": err.Error()})
			return
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":      true,
			"records": records,
		})
	})

	mux.Handle("POST /api/mp/episode/clear-history", csrf.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !requireAction(w, r) {
			return
		}
		if mp == nil {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "MoviePilot 服务未就绪"})
			return
		}
		var reqBody struct {
			SubID       int    `json:"sub_id"`
			TMDBID      int64  `json:"tmdbid"`
			MediaSource string `json:"media_source"`
			MediaID     string `json:"media_id"`
			Title       string `json:"title"`
			Season      int    `json:"season"`
			Episode     int    `json:"episode"`
			HistoryIDs  []int  `json:"history_ids"`
			DeleteDest  bool   `json:"delete_dest"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&reqBody); err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "无效的请求格式"})
			return
		}
		if reqBody.Episode <= 0 {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "缺少有效集数"})
			return
		}
		ms, mid, title, season, _ := mp.resolveEpisodeTarget(r.Context(), reqBody.SubID, reqBody.TMDBID, reqBody.MediaSource, reqBody.MediaID, reqBody.Title, reqBody.Season)
		client, _, err := mp.clientFromConfig(r.Context(), nil)
		if err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		records, err := client.ListEpisodeTransferHistory(ctx, ms, mid, title, season, reqBody.Episode)
		if err != nil {
			writeJSONResponse(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		wantIDs := map[int]bool{}
		for _, id := range reqBody.HistoryIDs {
			if id > 0 {
				wantIDs[id] = true
			}
		}
		cleared := 0
		for _, rec := range records {
			if len(wantIDs) > 0 && !wantIDs[rec.ID] {
				continue
			}
			if err := client.DeleteTransferHistory(ctx, rec, reqBody.DeleteDest); err != nil {
				writeJSONResponse(w, http.StatusBadGateway, map[string]any{"ok": false, "cleared": cleared, "error": err.Error()})
				return
			}
			cleared++
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":      true,
			"cleared": cleared,
			"message": "已清除旧整理记录",
		})
	})))

	mux.Handle("POST /api/mp/subscribe/preview-search", csrf.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requireAction(w, r) {
			mp.previewSearch(w, r)
		}
	})))

	mux.Handle("POST /api/mp/episode/search", csrf.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !requireAction(w, r) {
			return
		}
		if mp == nil {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "MoviePilot 服务未就绪"})
			return
		}
		var reqBody struct {
			SubID       int    `json:"sub_id"`
			TMDBID      int64  `json:"tmdbid"`
			MediaSource string `json:"media_source"`
			MediaID     string `json:"media_id"`
			Title       string `json:"title"`
			Season      int    `json:"season"`
			Episode     int    `json:"episode"`
			Sites       []int  `json:"sites"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&reqBody); err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "无效的请求格式"})
			return
		}
		if reqBody.Episode <= 0 {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "缺少有效集数"})
			return
		}

		// Sanitize requested site IDs; never allow unbounded all-site searches that can OOM/freeze remote MoviePilot hosts.
		var sites []int
		seenSite := map[int]bool{}
		for _, id := range reqBody.Sites {
			if id > 0 && !seenSite[id] {
				seenSite[id] = true
				sites = append(sites, id)
			}
		}
		if len(sites) == 0 && reqBody.SubID > 0 {
			for _, s := range mp.State(r.Context()).Subs {
				if s.ID == reqBody.SubID && len(s.Sites) > 0 && len(s.Sites) <= maxEpisodeSearchSites {
					for _, raw := range s.Sites {
						if id, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && id > 0 && !seenSite[id] {
							seenSite[id] = true
							sites = append(sites, id)
						}
					}
					break
				}
			}
		}
		if len(sites) == 0 {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "为避免远程主机负载过高，请先勾选 1～5 个具体站点再检索（已禁用全站并发检索）"})
			return
		}
		if len(sites) > maxEpisodeSearchSites {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "为避免远程主机负载过高，单次最多同时检索 5 个站点，请减少所选站点后重试"})
			return
		}

		mp.epSearchMu.Lock()
		if mp.epSearchActive {
			mp.epSearchMu.Unlock()
			writeJSONResponse(w, http.StatusTooManyRequests, map[string]any{"ok": false, "error": "当前已有单集检索正在进行，请等待完成后再试"})
			return
		}
		mp.epSearchActive = true
		mp.epSearchMu.Unlock()
		defer func() {
			mp.epSearchMu.Lock()
			mp.epSearchActive = false
			mp.epSearchMu.Unlock()
		}()

		mediaSource, mediaID, title, season, savePath := mp.resolveEpisodeTarget(r.Context(), reqBody.SubID, reqBody.TMDBID, reqBody.MediaSource, reqBody.MediaID, reqBody.Title, reqBody.Season)

		searchClient, err := mp.torrentSearchClient(r.Context())
		if err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		rc := http.NewResponseController(w)
		_ = rc.SetWriteDeadline(time.Now().Add(65 * time.Second))
		ctx, cancel := context.WithTimeout(r.Context(), mpTorrentSearchTimeout)
		defer cancel()
		hits, err := searchClient.SearchEpisodeTorrents(ctx, mediaSource, mediaID, season, reqBody.Episode, sites)
		if err != nil {
			writeJSONResponse(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		token := mp.storeEpisodeSearch(reqBody.SubID, title, season, reqBody.Episode, mediaSource, mediaID, savePath, hits)
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":        true,
			"token":     token,
			"season":    season,
			"episode":   reqBody.Episode,
			"save_path": savePath,
			"total":     len(hits),
			"results":   hits,
		})
	})))

	mux.Handle("POST /api/mp/episode/download", csrf.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !requireAction(w, r) {
			return
		}
		if mp == nil {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "MoviePilot 服务未就绪"})
			return
		}
		var reqBody struct {
			Token        string `json:"token"`
			Index        int    `json:"index"`
			SavePath     string `json:"save_path"`
			ClearHistory bool   `json:"clear_history"`
			DeleteDest   bool   `json:"delete_dest"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&reqBody); err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "无效的请求格式"})
			return
		}
		entry, hit, ok := mp.getEpisodeSearchHit(reqBody.Token, reqBody.Index)
		if !ok {
			writeJSONResponse(w, http.StatusNotFound, map[string]any{"ok": false, "error": "检索结果已过期或不存在，请重新检索"})
			return
		}
		savePath := strings.TrimSpace(reqBody.SavePath)
		if savePath == "" {
			savePath = entry.SavePath
		}
		client, _, err := mp.clientFromConfig(r.Context(), nil)
		if err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
		defer cancel()

		cleared := 0
		if reqBody.ClearHistory && entry.Episode > 0 {
			records, herr := client.ListEpisodeTransferHistory(ctx, entry.MediaSource, entry.MediaID, entry.Title, entry.Season, entry.Episode)
			if herr != nil {
				writeJSONResponse(w, http.StatusBadGateway, map[string]any{"ok": false, "error": "清除旧整理记录前查询失败: " + herr.Error()})
				return
			}
			for _, rec := range records {
				if derr := client.DeleteTransferHistory(ctx, rec, reqBody.DeleteDest); derr != nil {
					writeJSONResponse(w, http.StatusBadGateway, map[string]any{"ok": false, "cleared": cleared, "error": derr.Error()})
					return
				}
				cleared++
			}
		}

		msg, err := client.AddTorrentDownload(ctx, hit.RawMediaInfo, hit.RawTorrentInfo, entry.MediaSource, entry.MediaID, savePath)
		if err != nil {
			writeJSONResponse(w, http.StatusBadGateway, map[string]any{"ok": false, "cleared": cleared, "error": err.Error()})
			return
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":      true,
			"cleared": cleared,
			"message": msg,
		})
	})))
}

type mpDetailEpisode struct {
	Number         int    `json:"number"`
	Name           string `json:"name,omitempty"`
	AirDate        string `json:"air_date,omitempty"`
	Runtime        int    `json:"runtime,omitempty"`
	Overview       string `json:"overview,omitempty"`
	Aired          bool   `json:"aired"`
	Downloaded     bool   `json:"downloaded"`
	Emby           bool   `json:"emby"`
	EmbyResolution string `json:"emby_resolution,omitempty"`
	EmbyZhSub      bool   `json:"emby_zh_sub,omitempty"`
}

func buildMPSubscriptionDetail(ctx context.Context, mp *mpManager, em *embyManager, state mpViewState, sub moviepilot.Subscription) map[string]any {
	instant := mp.now()
	local := instant.In(catalog.Beijing)
	today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, catalog.Beijing)
	todayKey := today.Format(time.DateOnly)

	var matchedCard *card
	if mp.db != nil {
		if sub.IsMovie() {
			theater, _ := readSnapshot(ctx, mp.db, theaterSource, instant)
			digital, _ := readSnapshot(ctx, mp.db, digitalSource, instant)
			overseasDigital, _ := readSnapshot(ctx, mp.db, overseasDigitalSource, instant)
			var movieSnaps []snapshot
			for _, src := range sources {
				s, _ := readSnapshot(ctx, mp.db, src, instant)
				movieSnaps = append(movieSnaps, s)
			}
			for _, c := range buildTheater(theater, instant).Showing {
				enrichCardMeta(&c)
				if matchSubToCard(sub, c) {
					cc := c
					matchedCard = &cc
					break
				}
			}
			if matchedCard == nil {
				for _, g := range buildStreamingWithOverseas(movieSnaps, digital, overseasDigital, instant, "").Dated {
					for _, c := range g.Cards {
						enrichCardMeta(&c)
						if matchSubToCard(sub, c) {
							cc := c
							cc.NextAirDay = g.Day.Format(time.DateOnly)
							if g.Day.Equal(today) {
								cc.NextAirLabel = "今天"
							} else if g.Day.After(today) {
								cc.NextAirLabel = daysLabel(g.Day, today)
							} else {
								cc.NextAirLabel = g.Day.Format("1月2日") + "已上线"
							}
							matchedCard = &cc
							break
						}
					}
					if matchedCard != nil {
						break
					}
				}
			}
		} else {
			calendar, _ := readSnapshot(ctx, mp.db, calendarSource, instant)
			overseas, _ := readSnapshot(ctx, mp.db, overseasCalendarSource, instant)
			for _, entry := range collectUniqueDramaCards(calendar, overseas, today) {
				if matchSubToCard(sub, entry.card) {
					cc := entry.card
					matchedCard = &cc
					break
				}
			}
		}
	}

	tmdbID := sub.TMDBID
	if tmdbID <= 0 && matchedCard != nil && matchedCard.TMDBID > 0 {
		tmdbID = matchedCard.TMDBID
	}
	tmdbURL := ""
	if tmdbID > 0 {
		if sub.IsMovie() {
			tmdbURL = "https://www.themoviedb.org/movie/" + strconv.FormatInt(tmdbID, 10)
		} else {
			tmdbURL = "https://www.themoviedb.org/tv/" + strconv.FormatInt(tmdbID, 10)
		}
	} else if matchedCard != nil && matchedCard.TMDBURL != "" {
		tmdbURL = matchedCard.TMDBURL
	}

	airedMax := 0
	airedLack := 0
	nextAirLabel := ""
	nextAirDay := ""
	region := ""
	platforms := ""
	genres := ""
	rating := ""
	var episodes []mpDetailEpisode

	if matchedCard != nil {
		annotateCardWithMP(matchedCard, sub, todayKey)
		airedMax = matchedCard.AiredMaxEp
		airedLack = matchedCard.MPAiredLack
		nextAirLabel = matchedCard.NextAirLabel
		nextAirDay = matchedCard.NextAirDay
		genres = matchedCard.GenresText
		rating = matchedCard.RatingText
		if matchedCard.Overseas {
			region = matchedCard.RegionLabel
			platforms = matchedCard.NetworkLabel
		} else {
			region = "国产剧"
			var names []string
			for _, p := range matchedCard.Platforms {
				if p.Name != "" {
					names = append(names, p.Name)
				}
			}
			platforms = strings.Join(names, " / ")
		}
	}

	emState := em.State(ctx)
	embyConfigured := emState.Configured
	embyInLibrary := false
	embyItemID := ""
	embyEpCount := 0
	embyAiredLack := 0
	embyRes := ""
	embyZhSub := false
	embyEpMap := map[int]emby.EpisodeInfo{}

	if embyConfigured {
		emIdx := buildEmbyIndex(emState)
		if it, eps, ok := emIdx.match(tmdbID, sub.Name, sub.IsMovie()); ok {
			embyInLibrary = true
			embyItemID = it.ID
			if sub.IsMovie() {
				embyRes = it.Resolution
				embyZhSub = it.HasChineseSub
			} else {
				if len(eps) == 0 && em != nil {
					eps = em.EnsureSeriesEpisodes(ctx, it.ID)
				}
				targetSeason := sub.Season
				if targetSeason <= 0 {
					targetSeason = 1
				}
				for _, eep := range eps {
					if eep.Episode > 0 && (eep.Season == targetSeason || (sub.Season == 0 && eep.Season == 1)) {
						embyEpMap[eep.Episode] = eep
						if bestResolutionRank(eep.Resolution) > bestResolutionRank(embyRes) {
							embyRes = eep.Resolution
						}
						if eep.HasChineseSub {
							embyZhSub = true
						}
					}
				}
				embyEpCount = len(embyEpMap)
			}
		}
	}

	doubanTotalEp := 0
	effectiveTotal := sub.TotalEpisode
	if state.DoubanTotals != nil && state.DoubanTotals[sub.ID] > 0 {
		doubanTotalEp = state.DoubanTotals[sub.ID]
	}

	if !sub.IsMovie() {
		epMeta := map[int]catalog.Episode{}
		maxMetaNum := 0
		if matchedCard != nil {
			srcEps := matchedCard.SeasonEpisodes
			if len(srcEps) == 0 {
				srcEps = matchedCard.Episodes
			}
			for _, ep := range srcEps {
				if ep.Number <= 0 {
					continue
				}
				epMeta[ep.Number] = ep
				if ep.Number > maxMetaNum {
					maxMetaNum = ep.Number
				}
			}
		}
		total := sub.TotalEpisode
		if matchedCard != nil && matchedCard.TotalEpisodes > total {
			total = matchedCard.TotalEpisodes
		}
		if maxMetaNum > total {
			total = maxMetaNum
		}
		if total <= 1 && doubanTotalEp <= 1 && mp != nil {
			if client, _, cerr := mp.clientFromConfig(ctx, nil); cerr == nil {
				dCtx, dCancel := context.WithTimeout(ctx, 5*time.Second)
				dTotal, _ := mp.lookupSubDoubanTotal(dCtx, client, sub)
				dCancel()
				if dTotal > doubanTotalEp {
					doubanTotalEp = dTotal
				}
			}
		}
		if doubanTotalEp > total {
			total = doubanTotalEp
		}
		for _, n := range sub.Note {
			if n > total {
				total = n
			}
		}
		for n := range embyEpMap {
			if n > total {
				total = n
			}
		}
		effectiveTotal = total
		startEp := sub.StartEpisode
		if startEp <= 0 {
			startEp = 1
		}
		downloadedSet := map[int]bool{}
		if len(sub.Note) > 0 {
			minNote := 0
			for _, n := range sub.Note {
				if n >= startEp {
					downloadedSet[n] = true
					if minNote == 0 || n < minNote {
						minNote = n
					}
				}
			}
			if sub.StartEpisode <= 0 && minNote > startEp && sub.DownloadedEpisodes() > len(downloadedSet) {
				for n := startEp; n < minNote; n++ {
					downloadedSet[n] = true
				}
			}
		} else if sub.TotalEpisode > 0 {
			dlCount := sub.DownloadedEpisodes()
			for n := startEp; n < startEp+dlCount && n <= total; n++ {
				downloadedSet[n] = true
			}
		}
		if total > 0 && total <= mpMaxDetailEpisodes && startEp <= total {
			maxHave := 0
			for n := range downloadedSet {
				if n >= startEp && n > maxHave {
					maxHave = n
				}
			}
			for n := range embyEpMap {
				if n >= startEp && n > maxHave {
					maxHave = n
				}
			}
			airedLack = 0
			embyAiredLack = 0
			for n := startEp; n <= total; n++ {
				meta := epMeta[n]
				pastAired := meta.Day != "" && meta.Day < todayKey
				gapBeforeAcquired := n < maxHave
				expected := pastAired || gapBeforeAcquired
				inMP := downloadedSet[n]
				eep, inEmby := embyEpMap[n]
				aired := expected || inMP || inEmby
				if expected && !inMP {
					airedLack++
				}
				if embyConfigured && (expected || inMP) && !inEmby {
					embyAiredLack++
				}
				episodes = append(episodes, mpDetailEpisode{
					Number:         n,
					Name:           meta.Name,
					AirDate:        meta.Day,
					Runtime:        meta.Runtime,
					Overview:       meta.Overview,
					Aired:          aired,
					Downloaded:     inMP,
					Emby:           inEmby,
					EmbyResolution: eep.Resolution,
					EmbyZhSub:      eep.HasChineseSub,
				})
			}
			if sub.LackEpisode > 0 && airedLack > sub.LackEpisode {
				airedLack = sub.LackEpisode
			}
			slices.SortFunc(episodes, func(a, b mpDetailEpisode) int {
				return cmp.Compare(a.Number, b.Number)
			})
		}
	}

	if episodes == nil {
		episodes = []mpDetailEpisode{}
	}

	return map[string]any{
		"ok":                 true,
		"subscription":       sub,
		"state_label":        sub.StateLabel(),
		"downloaded_ep":      sub.DownloadedEpisodes(),
		"douban_total_ep":    doubanTotalEp,
		"effective_total_ep": effectiveTotal,
		"quality_label":      formatMPQuality(sub),
		"aired_max":        airedMax,
		"aired_lack":       airedLack,
		"next_air_label":   nextAirLabel,
		"next_air_day":     nextAirDay,
		"tmdb_id":          tmdbID,
		"tmdb_url":         tmdbURL,
		"emby_configured":  embyConfigured,
		"emby_server_name": emState.ServerName,
		"emby_in_library":  embyInLibrary,
		"emby_item_id":     embyItemID,
		"emby_ep_count":    embyEpCount,
		"emby_aired_lack":  embyAiredLack,
		"emby_resolution":  embyRes,
		"emby_zh_sub":      embyZhSub,
		"card_meta": map[string]string{
			"region":    region,
			"platforms": platforms,
			"genres":    genres,
			"rating":    rating,
		},
		"episodes": episodes,
	}
}

func matchSubToCard(sub moviepilot.Subscription, c card) bool {
	if sub.IsMovie() != c.Movie {
		return false
	}
	if sub.TMDBID > 0 && c.TMDBID > 0 {
		if sub.TMDBID != c.TMDBID {
			return false
		}
		if c.Movie || sub.Season == 0 || c.Season == 0 || sub.Season == c.Season {
			return true
		}
		return false
	}
	if sub.TMDBID > 0 && c.TMDBID > 0 {
		return false
	}
	subTitle := normalizeMPTitle(sub.Name)
	cardTitle := normalizeMPTitle(c.Title)
	if subTitle == "" || subTitle != cardTitle {
		return false
	}
	if c.Movie || sub.Season == 0 || c.Season == 0 || sub.Season == c.Season {
		return true
	}
	return false
}
