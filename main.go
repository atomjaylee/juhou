package main

import (
	"context"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/atomjaylee/juhou/internal/jobs"
	"github.com/atomjaylee/juhou/internal/rules"
	"github.com/atomjaylee/juhou/internal/store"
	"github.com/atomjaylee/juhou/internal/tmdb"
)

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
	db, err := store.Open(*path)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	initialToken, _ := cfgStore.EffectiveTMDBToken()
	artwork := tmdb.Client{Token: initialToken, HTTP: &http.Client{Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	background := jobs.New(ctx)
	if *path != ":memory:" {
		background.Go("database backup", func(ctx context.Context) {
			jobs.Periodic(ctx, "database backup", time.Hour, func(bool) error { return store.DailyBackup(ctx, db, *path, time.Now()) })
		})
	}
	tasks := startFeeds(ctx, background, db, &artwork)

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
