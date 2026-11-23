package tmdb

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestNetflixEpisodesRequiresUSNetflixProvider(t *testing.T) {
	for _, tc := range []struct {
		name      string
		providers string
		wantMatch bool
	}{
		{"US Netflix", `"US":{"flatrate":[{"provider_id":8}]}`, true},
		{"US Netflix with ads", `"US":{"ads":[{"provider_id":1796}]}`, true},
		{"Hong Kong Netflix only", `"HK":{"flatrate":[{"provider_id":8}]},"US":{"flatrate":[{"provider_id":9}]}`, false},
		{"no provider data", ``, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := Client{Token: "test-token", HTTP: &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
				if r.URL.Query().Get("language") != "en-US" {
					t.Fatalf("expected US English, got %s", r.URL)
				}
				var body string
				switch r.URL.Path {
				case "/3/search/tv":
					body = `{"total_pages":1,"results":[{"id":42,"name":"Example","first_air_date":"2026-11-20"}]}`
				case "/3/tv/42":
					if r.URL.Query().Get("append_to_response") != "watch/providers" {
						t.Fatalf("expected regional watch providers, got %s", r.URL)
					}
					body = `{"id":42,"name":"Example","seasons":[{"season_number":1,"air_date":"2026-11-20","episode_count":2}],"watch/providers":{"results":{` + tc.providers + `}}}`
				case "/3/tv/42/season/1":
					if !tc.wantMatch {
						t.Fatal("looked up episodes without a US Netflix provider")
					}
					body = `{"season_number":1,"episodes":[{"season_number":1,"episode_number":1,"air_date":"2026-11-20"},{"season_number":1,"episode_number":2,"air_date":"2026-11-27"}]}`
				default:
					t.Fatalf("unexpected request %s", r.URL)
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}}
			items, err := c.NetflixEpisodes(context.Background(), "Example", 2026, "2026-11-20")
			if err != nil {
				t.Fatal(err)
			}
			if !tc.wantMatch && len(items) != 0 {
				t.Fatalf("unexpected match: %+v", items)
			}
			if tc.wantMatch && (len(items) != 1 || len(items[0].Episodes) != 1 || items[0].Episodes[0].Number != 1) {
				t.Fatalf("expected only the same-day episode, got %+v", items)
			}
		})
	}
}
