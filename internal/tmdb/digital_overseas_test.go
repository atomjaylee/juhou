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

func TestOverseasDigitalMoviesExtractsStreamingAndVODMetadata(t *testing.T) {
	c := Client{Token: "test", HTTP: &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		var body string
		switch r.URL.Path {
		case "/3/discover/movie":
			body = `{"page":1,"total_pages":1,"results":[
				{"id":101,"popularity":120.5},
				{"id":102,"popularity":95.0},
				{"id":103,"popularity":2.0}
			]}`
		case "/3/movie/101":
			body = `{"id":101,"title":"蚊子杯：最后一役","popularity":120.5,"overview":"一部热血励志片。","vote_average":7.54,"release_date":"2026-11-25","genres":[{"name":"剧情"},{"name":"历史"}],"poster_path":"/p1.jpg","backdrop_path":"/b1.jpg","release_dates":{"results":[{"iso_3166_1":"US","release_dates":[{"type":4,"release_date":"2026-11-25T00:00:00.000Z","note":"Netflix"}]}]},"watch/providers":{"results":{"US":{"flatrate":[{"provider_id":8,"provider_name":"Netflix"}]}}}}`
		case "/3/movie/102":
			body = `{"id":102,"title":"奥德赛","popularity":95.0,"overview":"史诗冒险。","vote_average":8.02,"release_date":"2026-07-17","genres":[{"name":"冒险"}],"poster_path":"/p2.jpg","release_dates":{"results":[{"iso_3166_1":"US","release_dates":[{"type":4,"release_date":"2026-12-01T00:00:00.000Z","note":""}]}]},"watch/providers":{"results":{"US":{"buy":[{"provider_id":2,"provider_name":"Apple TV Store"}]}}}}`
		default:
			t.Fatalf("unexpected request: %s", r.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}}

	now := time.Date(2026, 12, 1, 14, 0, 0, 0, catalog.Beijing)
	items, err := c.OverseasDigitalMovies(context.Background(), now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("expected 2 popular overseas digital movies, got %+v", items)
	}
	if items[0].TMDBID != 101 || items[0].FilmAccess != "海外流媒体 · Netflix" || items[0].VoteAverage != 7.5 || items[0].Year != 2026 || items[0].Overview != "一部热血励志片。" {
		t.Fatalf("unexpected streaming movie: %+v", items[0])
	}
	if items[1].TMDBID != 102 || items[1].FilmAccess != "海外数字发行 · 租售" || items[1].Date != "2026年12月1日" || items[1].VoteAverage != 8.0 {
		t.Fatalf("unexpected VOD movie: %+v", items[1])
	}
}
