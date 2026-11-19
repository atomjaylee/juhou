package tmdb

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestOnlyConfirmedMovieArtwork(t *testing.T) {
	for _, tc := range []struct{ id, poster string }{
		{"4879274042147200", "https://image.tmdb.org/t/p/w780/7L9ymMPeBo4hSPlBGPvlzO6102T.jpg"},
		{"another-title-id", ""},
	} {
		item := catalog.Item{ID: tc.id, Title: "四渡", Movie: true}
		if got := ForItem("iqiyi", item).URL(); got != tc.poster {
			t.Fatalf("poster = %s, want %s", got, tc.poster)
		}
		item.Movie = false
		if ForItem("iqiyi", item).URL() != "" {
			t.Fatal("drama unexpectedly picked up movie artwork")
		}
	}
	if (Artwork{ID: 1, Path: "/../bad.jpg"}).URL() != "" {
		t.Fatal("accepted invalid poster path")
	}
}

func TestSearchRequiresUniqueCastMatchAndCaches(t *testing.T) {
	calls := 0
	ambiguous := false
	c := Client{Token: "test-token", HTTP: &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Host != "api.themoviedb.org" || r.Header.Get("Authorization") != "Bearer test-token" {
			t.Fatal("wrong TMDB request")
		}
		var body string
		switch r.URL.Path {
		case "/3/search/movie":
			body = `{"total_pages":1,"results":[{"id":1,"title":"同名电影","release_date":"2026-01-01","poster_path":"/wrong.jpg"},{"id":2,"title":"同名电影","release_date":"2026-01-01","poster_path":"/right.jpg"}]}`
		case "/3/movie/1/credits":
			body = `{"cast":[{"name":"演员甲"}]}`
			if ambiguous {
				body = `{"cast":[{"name":"演员甲"},{"original_name":"演员乙"}]}`
			}
		case "/3/movie/2/credits":
			body = `{"cast":[{"name":"演员甲"},{"original_name":"演员乙"}]}`
		default:
			t.Fatalf("unexpected request %s", r.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}}
	item := catalog.Item{ID: "one", Title: "同名电影", Movie: true, Date: "11月20日", Cast: []string{"演员甲", "演员乙"}}
	now := time.Now()
	items := []catalog.Item{item}
	c.Enrich(context.Background(), "test", items, now)
	if ForItem("test", items[0]).URL() != "https://image.tmdb.org/t/p/w780/right.jpg" || calls != 3 {
		t.Fatalf("poster not matched: %+v, calls=%d", items[0], calls)
	}
	items[0] = item
	c.Enrich(context.Background(), "test", items, now.Add(time.Hour))
	if items[0].TMDBID != 2 || calls != 3 {
		t.Fatalf("poster not cached: %+v, calls=%d", items[0], calls)
	}
	ambiguous = true
	item.ID = "two"
	items[0] = item
	c.Enrich(context.Background(), "test", items, now)
	if items[0].TMDBID != 0 {
		t.Fatalf("ambiguous poster picked: %+v", items[0])
	}
}
