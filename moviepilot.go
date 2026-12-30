package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/atomjaylee/juhou/internal/jobs"
	"github.com/atomjaylee/juhou/internal/moviepilot"
)

const (
	mpSyncInterval        = 10 * time.Minute
	mpSubSearchCooldown   = 30 * time.Second
	mpSnapshotID          = "moviepilot-subscribes"
	mpMaxDetailEpisodes   = 5000
	maxEpisodeSearchSites = 5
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
	jobs.Periodic(ctx, "moviepilot sync", mpSyncInterval, func(initial bool) error {
		cfg, _, err := m.LoadConfig(ctx)
		if err != nil || !cfg.Configured() {
			return err
		}
		if initial {
			m.mu.RLock()
			age := m.now().Sub(m.lastSync)
			fresh := m.status != "error" && age >= 0 && age < mpSyncInterval
			m.mu.RUnlock()
			if fresh {
				return nil
			}
		}
		return m.SyncNow(ctx)
	})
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
