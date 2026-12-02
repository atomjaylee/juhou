package main

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
	"github.com/atomjaylee/juhou/internal/iqiyi"
	"github.com/atomjaylee/juhou/internal/mango"
	"github.com/atomjaylee/juhou/internal/maoyan"
	"github.com/atomjaylee/juhou/internal/rules"
	"github.com/atomjaylee/juhou/internal/tencent"
	"github.com/atomjaylee/juhou/internal/tmdb"
	"github.com/atomjaylee/juhou/internal/youku"
	_ "modernc.org/sqlite"
)

var homeFuncs = template.FuncMap{
	"thumb": func(raw string) string { return posterProxyURL(raw, true) },
	"img":   func(raw string) string { return posterProxyURL(raw, false) },
}

//go:embed web
var assets embed.FS
var home = template.Must(template.New("index.html").Funcs(homeFuncs).ParseFS(assets, "web/index.html"))

const refreshInterval = 10 * time.Minute

type source struct {
	id, name, url string
	drama, movies bool
	fetch         func(context.Context, *http.Client, time.Time) ([]catalog.Item, error)
}

var digitalSource = source{id: "tmdb-digital", name: "TMDB 数字发行", url: tmdb.DigitalSource}

var overseasDigitalSource = source{id: "tmdb-digital-overseas", name: "TMDB 海外数字发行", url: tmdb.DigitalSource}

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
	items, err := fetch(ctx)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err == nil && len(items) == 0 && src.id != theaterSource.id && src.id != calendarSource.id && src.id != overseasCalendarSource.id && src.id != digitalSource.id && src.id != overseasDigitalSource.id && src.id != netflixSource.id {
		err = errors.New("empty source snapshot")
	}
	var partial *catalog.PartialError
	isPartial := errors.As(err, &partial)
	if err != nil && (!isPartial || len(items) == 0) {
		_, saveErr := db.ExecContext(ctx, `INSERT INTO source_snapshot (id, failed) VALUES (?, 1)
			ON CONFLICT(id) DO UPDATE SET failed = 1`, src.id)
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
	return errors.Join(err, saveErr)
}

func readSnapshot(ctx context.Context, db *sql.DB, src source, now time.Time) (snapshot, error) {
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
	if last.Valid {
		t, err := time.Parse(time.RFC3339, last.String)
		if err != nil {
			return s, err
		}
		s.LastSuccess = &t
		s.Status = "ok"
		if now.Sub(t) > 2*refreshInterval {
			s.Status = "stale"
		}
	}
	if failed == 1 {
		s.Status = "stale"
	} else if failed == 2 && s.Status == "ok" {
		s.Status = "partial"
	}
	if err := json.Unmarshal([]byte(payload), &s.Items); err != nil {
		return s, err
	}
	items := s.Items[:0]
	for _, item := range s.Items {
		if item.Movie || (!item.ExcludedDrama && !rules.Excluded(src.id+"/"+item.ID)) {
			items = append(items, item)
		}
	}
	s.Items = items
	return s, nil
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
	mux := http.NewServeMux()
	if mp == nil {
		mp = newMPManager(db, now)
	}
	if em == nil {
		em = newEmbyManager(db, now)
	}
	var static fs.FS
	if webDir != "" {
		static = os.DirFS(webDir)
	} else {
		static, _ = fs.Sub(assets, "web")
	}
	fileServer := http.FileServer(http.FS(static))
	for _, path := range []string{"/style.css", "/showtime.css", "/drama-mark.svg", "/manifest.webmanifest", "/posters.js", "/refresh.js", "/app.js", "/logos/iqiyi.png", "/logos/youku.png", "/logos/tencent.png", "/logos/mango.png", "/logos/maoyan.png", "/logos/netflix.png"} {
		if webDir != "" {
			mux.Handle("GET "+path, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Cache-Control", "no-store")
				fileServer.ServeHTTP(w, r)
			}))
		} else {
			mux.Handle("GET "+path, fileServer)
		}
	}
	if posters != nil {
		mux.Handle("GET /img", posters)
	}
	mux.Handle("GET /prefs", prefsHandler(db, now))
	mux.Handle("POST /prefs", prefsHandler(db, now))
	registerMoviePilotRoutes(mux, mp, em)
	registerEmbyRoutes(mux, em, mp)
	mux.HandleFunc("GET /search", searchHandler(db, now, mp, em))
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
		if viewParam == "following" {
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
			if tasks != nil && tasks[calendarSource.id] == nil {
				calendar.Status = "disabled"
			}
			if tasks != nil && tasks[overseasCalendarSource.id] == nil {
				overseas.Status = "disabled"
			}
			if viewParam == "premieres" {
				view = buildPremieresView(snapshots, calendar, overseas, live, instant, r.URL.Query().Get("scope"))
			} else {
				view = buildDramaUpdates(snapshots, calendar, overseas, live, instant, r.URL.Query().Get("date"), r.URL.Query().Get("scope"))
			}
		} else if r.URL.Query().Get("section") != "streaming" {
			s, ok := load(w, r, theaterSource, instant)
			if !ok {
				return
			}
			view = buildTheater(s, instant)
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
			if tasks != nil && tasks[digitalSource.id] == nil {
				digital.Status = "disabled"
			}
			overseasDigital, ok := load(w, r, overseasDigitalSource, instant)
			if !ok {
				return
			}
			if tasks != nil && tasks[overseasDigitalSource.id] == nil {
				overseasDigital.Status = "disabled"
			}
			var netflixSnaps []snapshot
			if tasks == nil || tasks[netflixSource.id] != nil {
				netflix, ok := load(w, r, netflixSource, instant)
				if !ok {
					return
				}
				netflixSnaps = append(netflixSnaps, netflix)
			}
			view = buildStreamingWithOverseas(snapshots, digital, overseasDigital, instant, r.URL.Query().Get("date"), netflixSnaps...)
		}
		if !view.Following {
			applyMoviePilotStatus(&view, mp.State(r.Context()))
			applyEmbyStatus(&view, em.State(r.Context()))
		}
		applyUserPrefs(&view, prefs)
		tmpl := home
		if webDir != "" {
			parsed, err := template.New("index.html").Funcs(homeFuncs).ParseFiles(filepath.Join(webDir, "index.html"))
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
	return mux
}

func main() {
	addr := flag.String("addr", "127.0.0.1:18081", "HTTP listen address")
	path := flag.String("db", "juhou.db", "SQLite database path")
	rulePath := flag.String("rules", os.Getenv("JUHOU_RULES"), "optional verified rules JSON")
	dev := flag.Bool("dev", os.Getenv("JUHOU_DEV") == "1", "serve web/ templates and static files directly from disk")
	flag.Parse()

	if err := rules.Load(*rulePath); err != nil {
		log.Fatalf("load verified rules: %v", err)
	}
	host, _, _ := net.SplitHostPort(*addr)
	if host != "localhost" && !net.ParseIP(host).IsLoopback() {
		log.Printf("WARNING: %s is not loopback; Juhou has no built-in authentication. Keep Docker port publishing bound to 127.0.0.1 or use an authenticated proxy.", *addr)
	}
	db, err := openDB(*path)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	client := &http.Client{Timeout: 15 * time.Second}
	artwork := tmdb.Client{Token: strings.TrimSpace(os.Getenv("TMDB_READ_TOKEN")), HTTP: &http.Client{Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	feeds := append(append(slices.Clone(sources), theaterSource), episodeSources...)
	if os.Getenv("ENABLE_NETFLIX_TUDUM") == "1" {
		us := netflixSource
		us.fetch = func(ctx context.Context, c *http.Client, now time.Time) ([]catalog.Item, error) {
			return fetchNetflix(ctx, c, &artwork, now)
		}
		feeds = append(feeds, us)
	}
	if artwork.Token != "" {
		src := calendarSource
		src.fetch = func(ctx context.Context, _ *http.Client, now time.Time) ([]catalog.Item, error) {
			return artwork.Calendar(ctx, now)
		}
		feeds = append(feeds, src)
		overseas := overseasCalendarSource
		overseas.fetch = func(ctx context.Context, _ *http.Client, now time.Time) ([]catalog.Item, error) {
			return artwork.OverseasCalendar(ctx, now)
		}
		feeds = append(feeds, overseas)
		digital := digitalSource
		digital.fetch = func(ctx context.Context, c *http.Client, now time.Time) ([]catalog.Item, error) {
			items, err := artwork.DigitalMovies(ctx, now)
			if err != nil {
				return nil, err
			}
			return verifyDigitalMovies(ctx, c, items, now)
		}
		feeds = append(feeds, digital)
		overseasDigital := overseasDigitalSource
		overseasDigital.fetch = func(ctx context.Context, _ *http.Client, now time.Time) ([]catalog.Item, error) {
			return artwork.OverseasDigitalMovies(ctx, now)
		}
		feeds = append(feeds, overseasDigital)
	}
	done := make(chan struct{}, len(feeds))
	active := make(chan struct{}, 2)
	tasks := make(refreshTasks, len(feeds))
	for _, src := range feeds {
		task := newRefreshTask(time.Now())
		task.name = src.name
		task.optional = isOptionalFeed(src.id)
		tasks[src.id] = task
		go func() {
			defer func() { done <- struct{}{} }()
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
						artwork.Enrich(artCtx, src.id, items, time.Now())
						cancel()
					}
					return items, err
				}, time.Now)
				if err != nil && ctx.Err() == nil {
					log.Printf("refresh %s: %v", src.id, err)
				}
				return err
			})
		}()
	}

	mp := newMPManager(db, time.Now)
	em := newEmbyManager(db, time.Now)
	go mp.Start(ctx)
	go em.Start(ctx, mp)

	cacheDir := filepath.Join(filepath.Dir(*path), "poster-cache")
	if *path == ":memory:" {
		cacheDir = ""
	}
	webDir := ""
	if *dev {
		webDir = "web"
		log.Printf("dev mode enabled: serving templates and assets directly from %s/", webDir)
	}
	srv := &http.Server{Addr: *addr, Handler: handlerWithServices(db, time.Now, tasks, newPosterCache(cacheDir, nil), webDir, mp, em), ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 30 * time.Second}
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.ListenAndServe() }()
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
	}
	for range feeds {
		<-done
	}
}
