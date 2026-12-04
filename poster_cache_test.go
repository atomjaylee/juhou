package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
	"github.com/atomjaylee/juhou/internal/fanart"
	"github.com/atomjaylee/juhou/internal/tmdb"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestPosterProxyURLAllowlistAndThumbRewrite(t *testing.T) {
	got := posterProxyURL("https://image.tmdb.org/t/p/w780/abc.jpg", true)
	if !strings.HasPrefix(got, "/img?u=") || !strings.Contains(got, url.QueryEscape("https://image.tmdb.org/t/p/w342/abc.jpg")) {
		t.Fatalf("expected w342 proxied TMDB thumb, got %q", got)
	}
	full := posterProxyURL("https://image.tmdb.org/t/p/w780/abc.jpg", false)
	if !strings.Contains(full, url.QueryEscape("https://image.tmdb.org/t/p/w780/abc.jpg")) {
		t.Fatalf("expected w780 proxied TMDB full image, got %q", full)
	}
	if other := posterProxyURL("https://evil.example.com/a.jpg", true); other != "https://evil.example.com/a.jpg" {
		t.Fatalf("untrusted domain should not be proxied: %q", other)
	}
}

func TestPosterCacheServesFromDiskAndBlocksUntrustedURLs(t *testing.T) {
	// Valid 1x1 PNG bytes.
	pngBytes := []byte{
		0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d,
		0x49, 0x48, 0x44, 0x52, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x02, 0x00, 0x00, 0x00, 0x90, 0x77, 0x53, 0xde, 0x00, 0x00, 0x00,
		0x0c, 0x49, 0x44, 0x41, 0x54, 0x08, 0xd7, 0x63, 0xf8, 0xff, 0xff, 0x3f,
		0x00, 0x05, 0xfe, 0x02, 0xfe, 0xdc, 0xcc, 0x59, 0xe7, 0x00, 0x00, 0x00,
		0x00, 0x49, 0x45, 0x4e, 0x44, 0xae, 0x42, 0x60, 0x82,
	}
	var hits atomic.Int32
	cache := newPosterCache(t.TempDir(), &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		hits.Add(1)
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"image/png"}},
			Body:       io.NopCloser(bytes.NewReader(pngBytes)),
		}, nil
	})})

	bad := httptest.NewRecorder()
	cache.ServeHTTP(bad, httptest.NewRequest(http.MethodGet, "/img?u=https://127.0.0.1/secret.png", nil))
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for untrusted host, got %d", bad.Code)
	}

	target := "/img?u=" + url.QueryEscape("https://image.tmdb.org/t/p/w342/sample.png")
	first := httptest.NewRecorder()
	cache.ServeHTTP(first, httptest.NewRequest(http.MethodGet, target, nil))
	if first.Code != http.StatusOK || first.Header().Get("Content-Type") != "image/png" || !bytes.Equal(first.Body.Bytes(), pngBytes) {
		t.Fatalf("first fetch failed: %d %q", first.Code, first.Header().Get("Content-Type"))
	}

	second := httptest.NewRecorder()
	cache.ServeHTTP(second, httptest.NewRequest(http.MethodGet, target, nil))
	if second.Code != http.StatusOK || hits.Load() != 1 {
		t.Fatalf("expected disk cache hit without second upstream call: code=%d hits=%d", second.Code, hits.Load())
	}
}

func TestPosterCachePruneTTLandMaxBytes(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)

	writeAged := func(name string, size int, age time.Duration) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, make([]byte, size), 0o644); err != nil {
			t.Fatal(err)
		}
		mt := now.Add(-age)
		if err := os.Chtimes(p, mt, mt); err != nil {
			t.Fatal(err)
		}
		return p
	}

	expired := writeAged("expired", 100, 15*24*time.Hour)
	oldest := writeAged("oldest", 600, 3*24*time.Hour)
	newest := writeAged("newest", 600, 1*time.Hour)

	pc := newPosterCache(dir, nil)
	removed := pc.Prune(now, 800)
	if removed != 2 {
		t.Fatalf("expected 2 files pruned (expired + oldest over cap), got %d", removed)
	}
	if _, err := os.Stat(expired); !os.IsNotExist(err) {
		t.Error("expected expired poster to be removed")
	}
	if _, err := os.Stat(oldest); !os.IsNotExist(err) {
		t.Error("expected oldest poster to be evicted under size cap")
	}
	if _, err := os.Stat(newest); err != nil {
		t.Errorf("expected newest poster to remain, got err=%v", err)
	}
}

func TestMoviePosterPrefersFanartAndFallsBackToTMDB(t *testing.T) {
	t.Setenv("FANART_API_KEY", "")
	t.Setenv("FANART_CLIENT_KEY", "")
	store, err := loadConfigStore(filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	db, err := openDB(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := func() time.Time { return time.Date(2026, 12, 4, 12, 0, 0, 0, catalog.Beijing) }
	if err := refresh(context.Background(), db, overseasDigitalSource, func(context.Context) ([]catalog.Item, error) {
		return []catalog.Item{{
			ID: "overseas-digital-101", TMDBID: 101, Title: "海报样本电影", Movie: true, Region: "OVERSEAS",
			Date: "2026年12月4日", Poster: "https://image.tmdb.org/t/p/w780/fallback.png",
		}}, nil
	}, now); err != nil {
		t.Fatal(err)
	}

	allCalls := []string{}
	art, err := assets.ReadFile("web/logos/emby.png")
	if err != nil {
		t.Fatal(err)
	}
	tmdbArt, err := assets.ReadFile("web/logos/tmdb.png")
	if err != nil {
		t.Fatal(err)
	}
	platformArt, err := assets.ReadFile("web/logos/iqiyi.png")
	if err != nil {
		t.Fatal(err)
	}
	client := fanart.NewClient(&http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		allCalls = append(allCalls, r.URL.Path)
		if r.URL.Query().Get("source") != "tmdb" || r.URL.Query().Has("client_key") || r.URL.Host != "webservice.fanart.tv" {
			t.Fatalf("unexpected Fanart.tv request URL: %s", r.URL)
		}
		code, body := http.StatusOK, `{}`
		switch r.Header.Get("client-key") {
		case "invalid-test-key":
			code = http.StatusUnauthorized
		case "valid-test-key":
			switch r.URL.Path {
			case "/v3.2/movies/101":
				body = `{"movieposter":[
					{"url":"https://assets.fanart.tv/fanart/movies/101/movieposter/english.jpg","lang":"en","likes":"22"},
					{"url":"http://assets.fanart.tv/fanart/movies/101/movieposter/chinese.jpg","lang":"zh","likes":"2"}
				]}`
			case "/v3.2/movies/102", "/v3.2/movies/104", "/v3.2/movies/105":
				code = http.StatusNotFound
			case "/v3.2/movies/103":
				body = `{"movieposter":[{"url":"https://assets.fanart.tv/fanart/movies/103/movieposter/unavailable.jpg","lang":"zh","likes":"2"}]}`
			case "/v3.2/movies/106":
				return &http.Response{StatusCode: http.StatusTooManyRequests, Header: http.Header{"Retry-After": {"30"}}, Body: io.NopCloser(strings.NewReader(""))}, nil
			case "/v3.2/movies/550":
			default:
				t.Fatalf("unexpected Fanart.tv metadata path: %s", r.URL.Path)
			}
		default:
			t.Fatal("expected Fanart.tv to receive the key in its header")
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body))}, nil
	})})
	metadata := &tmdb.Client{Token: "test", HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		allCalls = append(allCalls, r.URL.Path)
		body := `{"id":104,"title":"test","poster_path":"/metadata.png"}`
		if r.URL.Path == "/3/movie/105" {
			body = `{"id":105,"title":"test","poster_path":"/unavailable.png"}`
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}}
	cache := newPosterCache(t.TempDir(), &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		allCalls = append(allCalls, r.URL.Path)
		if strings.Contains(r.URL.Path, "unavailable") {
			return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader(""))}, nil
		}
		var data []byte
		switch r.URL.Host {
		case "assets.fanart.tv":
			if r.URL.Scheme != "https" || !strings.HasSuffix(r.URL.Path, "/chinese.jpg") {
				t.Fatalf("expected the localized Fanart.tv poster over HTTPS: %s", r.URL)
			}
			data = art
		case "image.tmdb.org":
			data = tmdbArt
		case "pic1.iqiyipic.com":
			data = platformArt
		default:
			t.Fatalf("unexpected poster host: %s", r.URL.Host)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(data))}, nil
	})})
	h := handlerWithSettings(db, now, nil, cache, "", nil, nil, &settingsService{
		config: store, tmdb: metadata, fanart: client,
	})
	configure := func(body string, code int) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/settings/fanart", strings.NewReader(body))
		req.Header.Set("X-Juhou-Action", "1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != code || strings.Contains(w.Body.String(), "test-key") {
			t.Fatalf("settings returned %d: %s", w.Code, w.Body.String())
		}
	}
	tmdbURL := posterProxyURL("https://image.tmdb.org/t/p/w780/fallback.png", true)
	platformURL := posterProxyURL("https://pic1.iqiyipic.com/platform.png", true)
	get := func(path string, want []byte) {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), want) {
			t.Errorf("%s returned the wrong poster with status %d", path, w.Code)
		}
	}
	hasFanartURL := func(path string, want bool) {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		body := w.Body.String()
		if w.Code != 200 || strings.Contains(body, "movie=101") != want || strings.Contains(body, "valid-test-key") {
			t.Errorf("%s did not apply the expected Fanart.tv setting", path)
		}
	}
	const calendar = "/?tab=movies&section=streaming&date=2026-12-04"
	hasFanartURL(calendar, false)
	configure(`{"client_key":"valid-test-key"}`, http.StatusOK)
	hasFanartURL(calendar, true)
	hasFanartURL("/search?q=%E6%B5%B7%E6%8A%A5%E6%A0%B7%E6%9C%AC%E7%94%B5%E5%BD%B1", true)
	configure(`{"client_key":"invalid-test-key"}`, http.StatusBadGateway)
	if store.EffectiveFanartKeys().Personal != "valid-test-key" {
		t.Fatal("failed validation should not replace the existing saved key")
	}
	get(fanartMovieURL(101, tmdbURL), art)
	callCount := len(allCalls)
	get(fanartMovieURL(101, tmdbURL), art)
	if len(allCalls) != callCount {
		t.Fatal("repeated poster load missed either the metadata cache or the image cache")
	}
	get(fanartMovieURL(102, tmdbURL), tmdbArt)
	get(fanartMovieURL(103, tmdbURL), tmdbArt)
	get(fanartMovieURL(104, platformURL), tmdbArt)
	get(fanartMovieURL(105, platformURL), platformArt)
	get(fanartMovieURL(106, tmdbURL), tmdbArt)
	callCount = len(allCalls)
	get(fanartMovieURL(107, tmdbURL), tmdbArt)
	if len(allCalls) != callCount {
		t.Fatal("retried Fanart.tv before its requested cooldown expired")
	}
	configure(`{"clear":true}`, http.StatusOK)
	hasFanartURL(calendar, false)
	get(fanartMovieURL(101, tmdbURL), tmdbArt)
}
