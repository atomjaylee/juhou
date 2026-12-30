package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
	"github.com/atomjaylee/juhou/internal/iqiyi"
	"github.com/atomjaylee/juhou/internal/jobs"
	"github.com/atomjaylee/juhou/internal/mango"
	"github.com/atomjaylee/juhou/internal/maoyan"
	"github.com/atomjaylee/juhou/internal/rules"
	"github.com/atomjaylee/juhou/internal/tencent"
	"github.com/atomjaylee/juhou/internal/tmdb"
	"github.com/atomjaylee/juhou/internal/youku"
	_ "modernc.org/sqlite"
)

//go:embed web
var assets embed.FS

var embedAssetHashes = computeEmbedAssetHashes()
var embedBundleHash = computeEmbedBundleHash(embedAssetHashes)

func computeEmbedBundleHash(hashes map[string]string) string {
	keys := make([]string, 0, len(hashes))
	for k := range hashes {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	h := sha256.New()
	for _, k := range keys {
		_, _ = io.WriteString(h, k+"="+hashes[k]+"\n")
	}
	return hex.EncodeToString(h.Sum(nil)[:6])
}

func computeEmbedAssetHashes() map[string]string {
	hashes := map[string]string{}
	_ = fs.WalkDir(assets, "web", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		data, rerr := assets.ReadFile(p)
		if rerr != nil {
			return nil
		}
		sum := sha256.Sum256(data)
		rel := "/" + strings.TrimPrefix(p, "web/")
		hashes[rel] = hex.EncodeToString(sum[:4])
		return nil
	})
	return hashes
}

func versionedAssetURL(webDir, assetPath string) string {
	if assetPath == "" {
		return ""
	}
	if webDir != "" {
		rel := strings.TrimPrefix(assetPath, "/")
		if info, err := os.Stat(filepath.Join(webDir, filepath.FromSlash(rel))); err == nil {
			return assetPath + "?v=" + strconv.FormatInt(info.ModTime().UnixNano(), 36)
		}
		return assetPath
	}
	if h := embedAssetHashes[assetPath]; h != "" {
		return assetPath + "?v=" + h
	}
	return assetPath
}

func makeHomeFuncs(webDir string) template.FuncMap {
	return template.FuncMap{
		"thumb": func(raw string) string { return posterProxyURL(raw, true) },
		"img":   func(raw string) string { return posterProxyURL(raw, false) },
		"asset": func(p string) string { return versionedAssetURL(webDir, p) },
		"castJSON": func(c card) (string, error) {
			data, err := json.Marshal(c.detailCast())
			return string(data), err
		},
	}
}

var homeFuncs = makeHomeFuncs("")
var home = template.Must(template.New("index.html").Funcs(homeFuncs).ParseFS(assets, "web/index.html"))

const (
	refreshInterval         = 30 * time.Minute
	tmdbRefreshInterval     = 2 * time.Hour
	trendingRefreshInterval = 6 * time.Hour
)

func feedRefreshInterval(srcID string) time.Duration {
	switch srcID {
	case trendingMovieSource.id:
		return trendingRefreshInterval
	case calendarSource.id, overseasCalendarSource.id, digitalSource.id, overseasDigitalSource.id, netflixSource.id:
		return tmdbRefreshInterval
	default:
		return refreshInterval
	}
}

type source struct {
	id, name, url string
	drama, movies bool
	fetch         func(context.Context, *http.Client, time.Time) ([]catalog.Item, error)
}

var digitalSource = source{id: "tmdb-digital", name: "TMDB 数字发行", url: tmdb.DigitalSource}

var overseasDigitalSource = source{id: "tmdb-digital-overseas", name: "TMDB 海外数字发行", url: tmdb.DigitalSource}

var trendingMovieSource = source{id: "tmdb-trending-movies", name: "TMDB 本周热门电影", url: tmdb.DigitalSource}

var calendarSource = source{id: "tmdb-calendar", name: "TMDB 排期", url: tmdb.CalendarSource}

var overseasCalendarSource = source{id: "tmdb-overseas", name: "TMDB 海外剧排期", url: tmdb.CalendarSource}

var theaterSource = source{"maoyan", "猫眼", maoyan.Source, false, false, maoyan.Fetch}

var sources = []source{
	{"iqiyi", "爱奇艺", iqiyi.Source, true, true, func(ctx context.Context, c *http.Client, _ time.Time) ([]catalog.Item, error) {
		return iqiyi.Fetch(ctx, c)
	}},
	{"youku", "优酷", youku.Source, true, false, func(ctx context.Context, c *http.Client, now time.Time) ([]catalog.Item, error) {
		return youku.Fetch(ctx, c, youku.Source, now)
	}},
	{"tencent", "腾讯视频", tencent.Source, true, false, func(ctx context.Context, c *http.Client, _ time.Time) ([]catalog.Item, error) {
		return tencent.Fetch(ctx, c)
	}},
	{"mango", "芒果TV", mango.Source, true, true, func(ctx context.Context, c *http.Client, _ time.Time) ([]catalog.Item, error) {
		return mango.Fetch(ctx, c)
	}},
	{"youku-movie", "优酷", youku.MovieSource, false, true, func(ctx context.Context, c *http.Client, now time.Time) ([]catalog.Item, error) {
		return youku.Fetch(ctx, c, youku.MovieSource, now)
	}},
}

type snapshot struct {
	Source      string         `json:"source"`
	LastSuccess *time.Time     `json:"last_success,omitempty"`
	Status      string         `json:"status"`
	Items       []catalog.Item `json:"items"`
}

func openDB(path string) (*sql.DB, error) {
	dsn := path
	if path != ":memory:" {
		absolute, err := filepath.Abs(path)
		if err != nil {
			return nil, err
		}
		u := url.URL{Scheme: "file", Path: absolute, RawQuery: "_pragma=busy_timeout%285000%29"}
		dsn = u.String()
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if path != ":memory:" {
		var mode string
		if err := db.QueryRow(`PRAGMA journal_mode=WAL`).Scan(&mode); err != nil || !strings.EqualFold(mode, "wal") {
			db.Close()
			return nil, fmt.Errorf("enable SQLite WAL (mode %q): %v", mode, err)
		}
		_, _ = db.Exec(`PRAGMA synchronous=NORMAL`)
		db.SetMaxOpenConns(4)
	}
	if err := setupDB(db); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func setupDB(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS source_snapshot (
		id TEXT PRIMARY KEY NOT NULL, last_success TEXT,
		payload TEXT NOT NULL DEFAULT '[]', failed INTEGER NOT NULL DEFAULT 0
	)`); err != nil {
		return err
	}
	if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS user_pref (
		work_key TEXT PRIMARY KEY NOT NULL,
		state TEXT NOT NULL,
		title TEXT NOT NULL DEFAULT '',
		watched_ep INTEGER NOT NULL DEFAULT 0,
		updated_at TEXT NOT NULL
	)`); err != nil {
		return err
	}
	hasWatchedEp, err := hasColumn(tx, "user_pref", "watched_ep")
	if err != nil {
		return err
	}
	if !hasWatchedEp {
		if _, err := tx.Exec(`ALTER TABLE user_pref ADD COLUMN watched_ep INTEGER NOT NULL DEFAULT 0`); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS app_setting (
		key TEXT PRIMARY KEY NOT NULL,
		value TEXT NOT NULL,
		updated_at TEXT NOT NULL
	)`); err != nil {
		return err
	}
	if _, err := tx.Exec(`DROP TABLE IF EXISTS lists_kv_cache`); err != nil {
		return err
	}
	var legacy bool
	if err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'iqiyi_snapshot')`).Scan(&legacy); err != nil {
		return err
	}
	if legacy {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO source_snapshot (id, last_success, payload, failed)
			SELECT 'iqiyi', last_success, payload, failed FROM iqiyi_snapshot WHERE id = 1`); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func hasColumn(tx *sql.Tx, table, column string) (bool, error) {
	rows, err := tx.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, colType string
		var notNull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err != nil {
			return false, err
		}
		if name == column {
			return true, nil
		}
	}
	return false, rows.Err()
}

func isOptionalFeed(id string) bool {
	for _, s := range episodeSources {
		if s.id == id {
			return true
		}
	}
	for _, s := range sources {
		if s.id == id {
			return true
		}
	}
	return false
}

func refresh(ctx context.Context, db *sql.DB, src source, fetch func(context.Context) ([]catalog.Item, error), now func() time.Time) error {
	items, err := jobs.Call(src.id, func() ([]catalog.Item, error) { return fetch(ctx) })
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err == nil && len(items) == 0 && src.id != theaterSource.id && src.id != calendarSource.id && src.id != overseasCalendarSource.id && src.id != digitalSource.id && src.id != overseasDigitalSource.id && src.id != trendingMovieSource.id && src.id != netflixSource.id {
		err = errors.New("empty source snapshot")
	}
	var partial *catalog.PartialError
	isPartial := errors.As(err, &partial)
	if err != nil && (!isPartial || len(items) == 0) {
		_, saveErr := db.ExecContext(ctx, `INSERT INTO source_snapshot (id, failed) VALUES (?, 1)
			ON CONFLICT(id) DO UPDATE SET failed = 1`, src.id)
		invalidateSnapshotCache(db, src.id)
		return errors.Join(err, saveErr)
	}
	checked := now()
	if (src.id == calendarSource.id || src.id == overseasCalendarSource.id || src.id == overseasDigitalSource.id) && isPartial {
		previous, readErr := readSnapshot(ctx, db, src, checked)
		if readErr != nil {
			return readErr
		}
		for _, item := range previous.Items {
			if slices.Contains(partial.FailedIDs, item.TMDBID) {
				items = append(items, item)
			}
		}
	}
	if src.id == netflixSource.id {
		previous, readErr := readSnapshot(ctx, db, src, checked)
		if readErr != nil {
			return readErr
		}
		var failed []string
		if isPartial {
			failed = partial.FailedKeys
		}
		items = rememberNetflixMonth(items, previous, checked, failed)
	}
	if src.id == digitalSource.id {
		previous, readErr := readSnapshot(ctx, db, src, checked)
		if readErr != nil {
			return readErr
		}
		items = retainVerifiedMovies(items, previous, checked)
	}
	if strings.HasSuffix(src.id, "-episodes") {
		prior, err := readSnapshot(ctx, db, src, checked)
		if err != nil {
			return err
		}
		recordEpisodeDays(items, prior, checked)
		if isPartial {
			for _, item := range prior.Items {
				if slices.Contains(partial.FailedKeys, item.ID) {
					item.EvidenceStale = true
					items = append(items, item)
				}
			}
		}
	}
	if src.movies {
		previous, err := readSnapshot(ctx, db, src, checked)
		if err != nil {
			return err
		}
		items = rememberMovieSchedules(items, previous, checked)
	}
	if items == nil {
		items = []catalog.Item{}
	}
	payload, marshalErr := json.Marshal(items)
	if marshalErr != nil {
		return marshalErr
	}
	state := 0
	if isPartial {
		state = 2
	}
	_, saveErr := db.ExecContext(ctx, `INSERT INTO source_snapshot (id, last_success, payload, failed) VALUES (?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET last_success = excluded.last_success, payload = excluded.payload, failed = excluded.failed`, src.id, checked.UTC().Format(time.RFC3339), string(payload), state)
	invalidateSnapshotCache(db, src.id)
	return errors.Join(err, saveErr)
}

type snapshotCacheKey struct {
	db *sql.DB
	id string
}

type cachedSnapshotEntry struct {
	hasLast     bool
	lastSuccess time.Time
	failed      int
	items       []catalog.Item
}

var (
	snapCacheMu  sync.RWMutex
	snapRevision uint64
	snapCache    = map[snapshotCacheKey]cachedSnapshotEntry{}
)

func invalidateSnapshotCache(db *sql.DB, id string) {
	if db == nil {
		return
	}
	snapCacheMu.Lock()
	snapRevision++
	delete(snapCache, snapshotCacheKey{db: db, id: id})
	snapCacheMu.Unlock()
}

func buildSnapshotFromEntry(src source, entry cachedSnapshotEntry, now time.Time) snapshot {
	s := snapshot{Source: src.url, Status: "pending"}
	if entry.hasLast {
		t := entry.lastSuccess
		s.LastSuccess = &t
		s.Status = "ok"
		if now.Sub(t) > 2*feedRefreshInterval(src.id) {
			s.Status = "stale"
		}
	}
	if entry.failed == 1 {
		s.Status = "stale"
	} else if entry.failed == 2 && s.Status == "ok" {
		s.Status = "partial"
	}
	items := make([]catalog.Item, 0, len(entry.items))
	for _, item := range entry.items {
		if item.Movie || (!item.ExcludedDrama && !rules.Excluded(src.id+"/"+item.ID)) {
			items = append(items, item)
		}
	}
	s.Items = items
	return s
}

func readSnapshot(ctx context.Context, db *sql.DB, src source, now time.Time) (snapshot, error) {
	key := snapshotCacheKey{db: db, id: src.id}
	snapCacheMu.RLock()
	cached, ok := snapCache[key]
	revision := snapRevision
	snapCacheMu.RUnlock()
	if ok {
		return buildSnapshotFromEntry(src, cached, now), nil
	}

	s := snapshot{Source: src.url, Status: "pending", Items: []catalog.Item{}}
	var last sql.NullString
	var payload string
	var failed int
	err := db.QueryRowContext(ctx, `SELECT last_success, payload, failed FROM source_snapshot WHERE id = ?`, src.id).Scan(&last, &payload, &failed)
	if errors.Is(err, sql.ErrNoRows) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	entry := cachedSnapshotEntry{failed: failed}
	if last.Valid {
		t, err := time.Parse(time.RFC3339, last.String)
		if err != nil {
			return s, err
		}
		entry.hasLast = true
		entry.lastSuccess = t
	}
	if err := json.Unmarshal([]byte(payload), &entry.items); err != nil {
		return s, err
	}
	cacheSnapshot(key, entry, revision)
	return buildSnapshotFromEntry(src, entry, now), nil
}

// A refresh may invalidate the cache while a reader is decoding a database row.
func cacheSnapshot(key snapshotCacheKey, entry cachedSnapshotEntry, revision uint64) {
	snapCacheMu.Lock()
	defer snapCacheMu.Unlock()
	if revision != snapRevision {
		return
	}
	if len(snapCache) > 256 {
		clear(snapCache)
	}
	snapCache[key] = entry
}

func handler(db *sql.DB, now func() time.Time, tasks refreshTasks) http.Handler {
	return handlerWithPosters(db, now, tasks, newPosterCache("", nil))
}

func handlerWithPosters(db *sql.DB, now func() time.Time, tasks refreshTasks, posters *posterCache) http.Handler {
	return handlerWithOptions(db, now, tasks, posters, "")
}

func handlerWithOptions(db *sql.DB, now func() time.Time, tasks refreshTasks, posters *posterCache, webDir string) http.Handler {
	return handlerWithAll(db, now, tasks, posters, webDir, newMPManager(db, now))
}

func handlerWithAll(db *sql.DB, now func() time.Time, tasks refreshTasks, posters *posterCache, webDir string, mp *mpManager) http.Handler {
	return handlerWithServices(db, now, tasks, posters, webDir, mp, newEmbyManager(db, now))
}

func handlerWithServices(db *sql.DB, now func() time.Time, tasks refreshTasks, posters *posterCache, webDir string, mp *mpManager, em *embyManager) http.Handler {
	return handlerWithSettings(db, now, tasks, posters, webDir, mp, em, nil)
}

func movieCastHandler(client *tmdb.Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 32)
		if err != nil || id < 1 {
			http.Error(w, "invalid movie ID", http.StatusBadRequest)
			return
		}
		if client == nil || !client.HasToken() {
			writeJSONResponse(w, http.StatusOK, []catalog.CastMember{})
			return
		}
		cast, err := client.MovieCast(r.Context(), id)
		if err != nil {
			http.Error(w, "movie cast unavailable", http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "private, max-age=900")
		_ = json.NewEncoder(w).Encode(castWithLocalAvatars(cast))
	}
}

func tvSeasonDetailsHandler(client *tmdb.Client, now func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, idErr := strconv.ParseInt(r.PathValue("id"), 10, 64)
		season, seasonErr := strconv.Atoi(r.PathValue("season"))
		if idErr != nil || seasonErr != nil || id < 1 || season < 1 {
			http.Error(w, "invalid TV season", http.StatusBadRequest)
			return
		}
		if client == nil || !client.HasToken() {
			writeJSONResponse(w, http.StatusOK, map[string]any{})
			return
		}
		item, err := client.TVSeasonDetails(r.Context(), id, season)
		if err != nil {
			http.Error(w, "TV season unavailable", http.StatusBadGateway)
			return
		}
		local := now().In(catalog.Beijing)
		today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, catalog.Beijing)
		work, _, _ := buildDramaCardSummary(item, false, today)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "private, max-age=900")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"cast": work.detailCast(), "schedule": work.ScheduleData,
			"season_detail": work.SeasonDetailJSON, "total_ep": work.TotalEpisodes,
		})
	}
}

func handlerWithSettings(db *sql.DB, now func() time.Time, tasks refreshTasks, posters *posterCache, webDir string, mp *mpManager, em *embyManager, settings *settingsService) http.Handler {
	mux := http.NewServeMux()
	if mp == nil {
		mp = newMPManager(db, now)
	}
	if em == nil {
		em = newEmbyManager(db, now)
	}
	if settings == nil {
		settings = &settingsService{tasks: tasks, mp: mp, em: em}
	}
	var static fs.FS
	if webDir != "" {
		static = os.DirFS(webDir)
	} else {
		static, _ = fs.Sub(assets, "web")
	}
	fileServer := http.FileServer(http.FS(static))
	for _, path := range []string{
		"/style.css", "/showtime.css", "/actor.css", "/drama-mark.svg", "/apple-touch-icon.png", "/favicon.ico", "/manifest.webmanifest",
		"/posters.js", "/refresh.js", "/app.js", "/actor.js",
		"/fonts/source-serif-4-latin.woff2", "/fonts/plus-jakarta-sans-latin.woff2",
		"/fonts/zpix.woff2", "/fonts/smiley-sans.woff2",
		"/logos/iqiyi.png", "/logos/youku.png", "/logos/tencent.png", "/logos/mango.png", "/logos/maoyan.png", "/logos/netflix.png",
		"/logos/apple-tv-plus.png", "/logos/disney-plus.png", "/logos/prime-video.png", "/logos/max.png",
		"/logos/hulu.png", "/logos/paramount-plus.png", "/logos/peacock.png",
		"/logos/emby.png", "/logos/re0.png", "/logos/tmdb.png", "/logos/douban.png", "/logos/moviepilot.png",
	} {
		if webDir != "" {
			mux.Handle("GET "+path, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Cache-Control", "no-store")
				fileServer.ServeHTTP(w, r)
			}))
		} else {
			mux.Handle("GET "+path, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("v") != "" {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				fileServer.ServeHTTP(w, r)
			}))
		}
	}
	mux.Handle("GET /sw.js", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, err := fs.ReadFile(static, "sw.js")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		version := embedBundleHash
		if webDir != "" {
			version = "dev"
		}
		body := bytes.ReplaceAll(data, []byte("__JUHOU_SW_VERSION__"), []byte(version))
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Service-Worker-Allowed", "/")
		_, _ = w.Write(body)
	}))
	mux.Handle("GET /js/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, ".js") {
			http.NotFound(w, r)
			return
		}
		if webDir != "" {
			w.Header().Set("Cache-Control", "no-store")
		} else if r.URL.Query().Get("v") != "" {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		fileServer.ServeHTTP(w, r)
	}))
	if posters != nil {
		mux.Handle("GET /img", posters)
	}
	mux.Handle("GET /prefs", prefsHandler(db, now))
	mux.Handle("POST /prefs", prefsHandler(db, now))
	registerMoviePilotRoutes(mux, mp, em)
	registerMPAuditRoutes(mux, db, now, mp, em)
	registerEmbyRoutes(mux, em, mp)
	registerEmbyBannerRoutes(mux, db, em)
	registerEmbyRibbonRoutes(mux, db, em)
	registerSettingsRoutes(mux, settings)
	registerAuthRoutes(mux, settings.config)
	mux.HandleFunc("GET /settings", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/?view=settings", http.StatusFound)
	})
	mux.HandleFunc("GET /search", searchHandler(db, now, mp, em, settings.tmdb))
	mux.HandleFunc("GET /api/movie/{id}/cast", movieCastHandler(settings.tmdb))
	mux.HandleFunc("GET /api/tv/{id}/season/{season}/details", tvSeasonDetailsHandler(settings.tmdb, now))
	mux.HandleFunc("GET /actors/{id}", actorPageHandler(settings.tmdb, webDir, em))
	mux.HandleFunc("GET /api/tv/{id}/missing-episodes", actorEpisodeCheckHandler(settings.tmdb, em, now))
	mux.Handle("GET /refresh", refreshHandler(tasks, now))
	mux.Handle("POST /refresh", refreshHandler(tasks, now))
	mux.HandleFunc("GET /readyz", readiness(db, tasks, now))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := db.QueryRowContext(r.Context(), `SELECT count(*) FROM source_snapshot`).Scan(new(int)); err != nil {
			http.Error(w, "database unavailable", http.StatusServiceUnavailable)
			return
		}
		fmt.Fprintln(w, "ok")
	})
	load := func(w http.ResponseWriter, r *http.Request, src source, instant time.Time) (snapshot, bool) {
		w.Header().Set("Cache-Control", "no-store")
		s, err := readSnapshot(r.Context(), db, src, instant)
		if err != nil {
			log.Printf("read snapshot: %v", err)
			http.Error(w, "database unavailable", http.StatusServiceUnavailable)
		}
		return s, err == nil
	}
	mux.HandleFunc("GET /upcoming", func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Query().Get("source")
		if id == "" {
			id = "iqiyi"
		}
		movies := r.URL.Query().Get("kind") == "movie"
		if movies && id == "youku" {
			id = "youku-movie"
		}
		for _, src := range sources {
			if id == src.id && ((movies && src.movies) || (!movies && src.drama)) {
				if s, ok := load(w, r, src, now()); ok {
					items := s.Items[:0]
					for _, item := range s.Items {
						if item.Movie == movies && !item.MovieHistory {
							items = append(items, item)
						}
					}
					s.Items = items
					w.Header().Set("Content-Type", "application/json; charset=utf-8")
					_ = json.NewEncoder(w).Encode(s)
				}
				return
			}
		}
		http.NotFound(w, r)
	})
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		instant := now()
		prefs, _ := readPrefs(r.Context(), db)
		var view pageView
		movies := r.URL.Query().Get("tab") == "movies"
		viewParam := r.URL.Query().Get("view")
		if viewParam == "settings" {
			view = buildSettingsView(r.Context(), settings, mp.State(r.Context()), em.State(r.Context()))
		} else if viewParam == "following" {
			calendar, ok := load(w, r, calendarSource, instant)
			if !ok {
				return
			}
			overseas, ok := load(w, r, overseasCalendarSource, instant)
			if !ok {
				return
			}
			theater, ok := load(w, r, theaterSource, instant)
			if !ok {
				return
			}
			var movieSnaps []snapshot
			for _, src := range sources {
				s, ok := load(w, r, src, instant)
				if !ok {
					return
				}
				movieSnaps = append(movieSnaps, s)
			}
			digital, ok := load(w, r, digitalSource, instant)
			if !ok {
				return
			}
			overseasDigital, ok := load(w, r, overseasDigitalSource, instant)
			if !ok {
				return
			}
			view = buildFollowingView(calendar, overseas, theater, movieSnaps, digital, overseasDigital, prefs, instant, mp.State(r.Context()), em.State(r.Context()))
		} else if !movies {
			var snapshots []snapshot
			for _, src := range episodeSources {
				s, ok := load(w, r, src, instant)
				if !ok {
					return
				}
				snapshots = append(snapshots, s)
			}
			calendar, ok := load(w, r, calendarSource, instant)
			if !ok {
				return
			}
			live := map[string]snapshot{}
			for _, src := range sources {
				if !src.drama {
					continue
				}
				s, ok := load(w, r, src, instant)
				if !ok {
					return
				}
				live[src.id] = s
			}
			overseas, ok := load(w, r, overseasCalendarSource, instant)
			if !ok {
				return
			}
			if tasks != nil && (tasks[calendarSource.id] == nil || tasks[calendarSource.id].isDisabled()) {
				calendar.Status = "disabled"
			}
			if tasks != nil && (tasks[overseasCalendarSource.id] == nil || tasks[overseasCalendarSource.id].isDisabled()) {
				overseas.Status = "disabled"
			}
			scope := normalizeDramaScope(r.URL.Query().Get("scope"))
			if scope == "all" {
				scope = "domestic"
			}
			if viewParam == "premieres" {
				view = buildPremieresView(snapshots, calendar, overseas, live, instant, scope)
			} else {
				view = buildDramaUpdates(snapshots, calendar, overseas, live, instant, r.URL.Query().Get("date"), scope)
			}
		} else if r.URL.Query().Get("section") == "theater" {
			s, ok := load(w, r, theaterSource, instant)
			if !ok {
				return
			}
			view = buildTheater(s, instant)
		} else if r.URL.Query().Get("section") == "trending" {
			s, ok := load(w, r, trendingMovieSource, instant)
			if !ok {
				return
			}
			if tasks != nil && (tasks[trendingMovieSource.id] == nil || tasks[trendingMovieSource.id].isDisabled()) {
				s.Status = "disabled"
			}
			view = buildTrendingMovies(s, instant)
		} else {
			var snapshots []snapshot
			for _, src := range sources {
				s, ok := load(w, r, src, instant)
				if !ok {
					return
				}
				snapshots = append(snapshots, s)
			}
			digital, ok := load(w, r, digitalSource, instant)
			if !ok {
				return
			}
			if tasks != nil && (tasks[digitalSource.id] == nil || tasks[digitalSource.id].isDisabled()) {
				digital.Status = "disabled"
			}
			overseasDigital, ok := load(w, r, overseasDigitalSource, instant)
			if !ok {
				return
			}
			if tasks != nil && (tasks[overseasDigitalSource.id] == nil || tasks[overseasDigitalSource.id].isDisabled()) {
				overseasDigital.Status = "disabled"
			}
			var netflixSnaps []snapshot
			if tasks == nil || (tasks[netflixSource.id] != nil && !tasks[netflixSource.id].isDisabled()) {
				netflix, ok := load(w, r, netflixSource, instant)
				if !ok {
					return
				}
				netflixSnaps = append(netflixSnaps, netflix)
			}
			if r.URL.Query().Get("section") == "streaming" {
				view = buildStreamingWithOverseas(snapshots, digital, overseasDigital, instant, r.URL.Query().Get("date"), netflixSnaps...)
			} else {
				view = buildMovieRadar(snapshots, digital, overseasDigital, instant, netflixSnaps...)
			}
		}
		if !view.Following && !view.Settings {
			todayKey := instant.In(catalog.Beijing).Format(time.DateOnly)
			applyMoviePilotStatus(&view, mp.State(r.Context()), todayKey)
			applyEmbyStatus(&view, em.State(r.Context()), todayKey)
		}
		if !view.Settings {
			applyUserPrefs(&view, prefs)
		}
		applyPanSearchURL(&view, "")
		tmpl := home
		if webDir != "" {
			parsed, err := template.New("index.html").Funcs(makeHomeFuncs(webDir)).ParseFiles(filepath.Join(webDir, "index.html"))
			if err != nil {
				log.Printf("parse dev template: %v", err)
				http.Error(w, "template error", http.StatusInternalServerError)
				return
			}
			tmpl = parsed
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if err := tmpl.Execute(w, view); err != nil {
			log.Printf("render homepage: %v", err)
		}
	})
	return gzipMiddleware(authMiddleware(settings.config, serviceDeadlines(mux)))
}

// Leave time to send a result after upstream calls, including post-mutation sync.
func serviceDeadlines(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var budget time.Duration
		switch {
		case r.URL.Path == "/api/emby/ribbons/apply":
			budget = 120 * time.Second
		case strings.HasPrefix(r.URL.Path, "/api/emby/"), strings.HasPrefix(r.URL.Path, "/api/mp/audit"):
			budget = 30 * time.Second
		case strings.HasPrefix(r.URL.Path, "/api/mp/"):
			budget = 75 * time.Second
		}
		if budget > 0 {
			_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(budget + 5*time.Second))
		}
		next.ServeHTTP(w, r)
	})
}

var gzipWriterPool = sync.Pool{
	New: func() any {
		w, _ := gzip.NewWriterLevel(io.Discard, gzip.DefaultCompression)
		return w
	},
}

type gzipResponseWriter struct {
	http.ResponseWriter
	gz          *gzip.Writer
	wroteHeader bool
	compress    bool
}

func (g *gzipResponseWriter) Unwrap() http.ResponseWriter {
	return g.ResponseWriter
}

func shouldCompressContentType(ct string) bool {
	ct = strings.ToLower(ct)
	for _, prefix := range []string{"text/html", "text/css", "application/javascript", "text/javascript", "application/json", "image/svg+xml"} {
		if strings.HasPrefix(ct, prefix) {
			return true
		}
	}
	return false
}

func (g *gzipResponseWriter) WriteHeader(code int) {
	if g.wroteHeader {
		return
	}
	g.wroteHeader = true
	if code != http.StatusNoContent && code != http.StatusNotModified && g.Header().Get("Content-Encoding") == "" && shouldCompressContentType(g.Header().Get("Content-Type")) {
		g.compress = true
		g.Header().Del("Content-Length")
		g.Header().Set("Content-Encoding", "gzip")
		g.Header().Add("Vary", "Accept-Encoding")
		gz := gzipWriterPool.Get().(*gzip.Writer)
		gz.Reset(g.ResponseWriter)
		g.gz = gz
	}
	g.ResponseWriter.WriteHeader(code)
}

func (g *gzipResponseWriter) Write(p []byte) (int, error) {
	if !g.wroteHeader {
		if g.Header().Get("Content-Type") == "" {
			g.Header().Set("Content-Type", http.DetectContentType(p))
		}
		g.WriteHeader(http.StatusOK)
	}
	if g.compress && g.gz != nil {
		return g.gz.Write(p)
	}
	return g.ResponseWriter.Write(p)
}

func (g *gzipResponseWriter) Close() {
	if g.gz != nil {
		_ = g.gz.Close()
		g.gz.Reset(io.Discard)
		gzipWriterPool.Put(g.gz)
		g.gz = nil
	}
}

func gzipMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead || r.URL.Path == "/img" || !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			next.ServeHTTP(w, r)
			return
		}
		gw := &gzipResponseWriter{ResponseWriter: w}
		defer gw.Close()
		next.ServeHTTP(gw, r)
	})
}

func main() {
	addr := flag.String("addr", "127.0.0.1:18081", "HTTP listen address")
	path := flag.String("db", "juhou.db", "SQLite database path")
	configPath := flag.String("config", os.Getenv("JUHOU_CONFIG"), "JSON configuration file path")
	rulePath := flag.String("rules", os.Getenv("JUHOU_RULES"), "optional verified rules JSON")
	dev := flag.Bool("dev", os.Getenv("JUHOU_DEV") == "1", "serve web/ templates and static files directly from disk")
	probe := flag.Bool("healthcheck", false, "check the container HTTP service and exit")
	flag.Parse()
	if *probe {
		if err := checkHealth("http://127.0.0.1:8080/healthz"); err != nil {
			log.Fatal(err)
		}
		return
	}

	if strings.TrimSpace(*configPath) == "" && *path != ":memory:" {
		*configPath = filepath.Join(filepath.Dir(*path), "config.json")
	}
	cfgStore, err := loadConfigStore(*configPath)
	if err != nil {
		log.Fatalf("load config %s: %v", *configPath, err)
	}
	if err := rules.Load(*rulePath); err != nil {
		log.Fatalf("load verified rules: %v", err)
	}
	host, _, _ := net.SplitHostPort(*addr)
	if host != "localhost" && !net.ParseIP(host).IsLoopback() {
		log.Printf("WARNING: %s is not loopback; enable password protection or keep Docker port publishing bound to 127.0.0.1.", *addr)
	}
	db, err := openDB(*path)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	client := &http.Client{Timeout: 15 * time.Second}
	initialToken, _ := cfgStore.EffectiveTMDBToken()
	artwork := tmdb.Client{Token: initialToken, HTTP: &http.Client{Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	feeds := append(append(slices.Clone(sources), theaterSource), episodeSources...)
	us := netflixSource
	us.fetch = func(ctx context.Context, c *http.Client, now time.Time) ([]catalog.Item, error) {
		return fetchNetflix(ctx, c, &artwork, now)
	}
	feeds = append(feeds, us)

	calSrc := calendarSource
	calSrc.fetch = func(ctx context.Context, _ *http.Client, now time.Time) ([]catalog.Item, error) {
		return artwork.Calendar(ctx, now)
	}
	feeds = append(feeds, calSrc)

	overseasSrc := overseasCalendarSource
	overseasSrc.fetch = func(ctx context.Context, _ *http.Client, now time.Time) ([]catalog.Item, error) {
		return artwork.OverseasCalendar(ctx, now)
	}
	feeds = append(feeds, overseasSrc)

	digitalSrc := digitalSource
	digitalSrc.fetch = func(ctx context.Context, c *http.Client, now time.Time) ([]catalog.Item, error) {
		items, err := artwork.DigitalMovies(ctx, now)
		if err != nil {
			return nil, err
		}
		return verifyDigitalMovies(ctx, c, items, now)
	}
	feeds = append(feeds, digitalSrc)

	overseasDigitalSrc := overseasDigitalSource
	overseasDigitalSrc.fetch = func(ctx context.Context, _ *http.Client, now time.Time) ([]catalog.Item, error) {
		return artwork.OverseasDigitalMovies(ctx, now)
	}
	feeds = append(feeds, overseasDigitalSrc)

	trendingMovieSrc := trendingMovieSource
	trendingMovieSrc.fetch = func(ctx context.Context, _ *http.Client, _ time.Time) ([]catalog.Item, error) {
		return artwork.TrendingMovies(ctx)
	}
	feeds = append(feeds, trendingMovieSrc)

	background := jobs.New(ctx)
	active := make(chan struct{}, 2)
	tasks := make(refreshTasks, len(feeds))
	for _, src := range feeds {
		task := newRefreshTask(time.Now())
		task.name = src.name
		task.optional = isOptionalFeed(src.id)
		task.interval = feedRefreshInterval(src.id)
		switch src.id {
		case calendarSource.id, overseasCalendarSource.id, digitalSource.id, overseasDigitalSource.id, trendingMovieSource.id:
			task.enabled = artwork.HasToken
		case netflixSource.id:
			task.enabled = func() bool {
				return os.Getenv("ENABLE_NETFLIX_TUDUM") == "1"
			}
		}
		tasks[src.id] = task
		background.Go(src.id, func(ctx context.Context) {
			task.run(ctx, func(ctx context.Context) error {
				err := refresh(ctx, db, src, func(ctx context.Context) ([]catalog.Item, error) {
					select {
					case active <- struct{}{}:
						defer func() { <-active }()
					case <-ctx.Done():
						return nil, ctx.Err()
					}
					limit := 35 * time.Second
					if src.id == calendarSource.id || src.id == overseasCalendarSource.id || src.id == digitalSource.id || src.id == overseasDigitalSource.id || src.id == netflixSource.id {
						limit = 2 * time.Minute
					}
					fetchCtx, cancel := context.WithTimeout(ctx, limit)
					defer cancel()
					instant := time.Now()
					var items []catalog.Item
					var err error
					switch src.id {
					case "iqiyi-episodes", "youku-episodes":
						var previous snapshot
						previous, err = readSnapshot(fetchCtx, db, src, instant)
						if err == nil {
							items, err = fetchCachedEpisodes(fetchCtx, client, strings.TrimSuffix(src.id, "-episodes"), previous.Items, instant)
						}
					default:
						items, err = src.fetch(fetchCtx, client, instant)
					}
					cancel()
					if err == nil && (src.movies || src.id == theaterSource.id) {
						artCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
						defer cancel()
						artwork.Enrich(artCtx, src.id, items, time.Now())
					}
					return items, err
				}, time.Now)
				if err != nil && ctx.Err() == nil {
					log.Printf("refresh %s: %v", src.id, err)
				}
				return err
			})
		})
	}

	mp := newMPManager(db, time.Now)
	mp.SetConfigStore(cfgStore)
	em := newEmbyManager(db, time.Now)
	em.SetConfigStore(cfgStore)
	em.background = background

	settings := &settingsService{
		config: cfgStore,
		tmdb:   &artwork,
		tasks:  tasks,
		mp:     mp,
		em:     em,
	}

	cacheDir := filepath.Join(filepath.Dir(*path), "poster-cache")
	if *path == ":memory:" {
		cacheDir = ""
	}
	webDir := ""
	if *dev {
		webDir = "web"
		log.Printf("dev mode enabled: serving templates and assets directly from %s/", webDir)
	}
	posters := newPosterCache(cacheDir, nil)
	posters.background = background
	app := handlerWithSettings(db, time.Now, tasks, posters, webDir, mp, em, settings)
	background.Go("moviepilot", mp.Start)
	background.Go("emby", func(ctx context.Context) { em.Start(ctx, mp) })
	background.Go("poster cleanup", posters.StartCleanup)
	srv := &http.Server{Addr: *addr, BaseContext: func(net.Listener) context.Context { return ctx }, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !background.Enter() {
			http.Error(w, "shutting down", http.StatusServiceUnavailable)
			return
		}
		defer background.Leave()
		app.ServeHTTP(w, r)
	}), ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 30 * time.Second}
	serveErr := make(chan error, 1)
	background.Go("http", func(context.Context) { serveErr <- jobs.Run("http", srv.ListenAndServe) })
	log.Printf("listening on %s", *addr)
	select {
	case <-ctx.Done():
	case err := <-serveErr:
		log.Printf("HTTP server: %v", err)
		stop()
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdown); err != nil {
		log.Printf("shutdown: %v", err)
		_ = srv.Close()
	}
	background.Wait()
}
