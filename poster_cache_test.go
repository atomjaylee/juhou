package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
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
