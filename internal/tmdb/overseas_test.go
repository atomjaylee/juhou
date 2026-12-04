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

func TestOverseasCalendarFiltersNonScriptedAndSortsByPopularity(t *testing.T) {
	c := Client{Token: "test", HTTP: &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		q := r.URL.Query()
		var body string
		switch r.URL.Path {
		case "/3/discover/tv":
			if q.Get("language") != "zh-CN" || q.Get("with_type") != "2|4" || !strings.Contains(q.Get("without_genres"), "10766") || q.Get("with_networks") == "" {
				t.Fatalf("wrong overseas discovery query: %v", q)
			}
			body = `{"page":1,"total_pages":1,"results":[
				{"id":10,"genre_ids":[18],"origin_country":["US"]},
				{"id":11,"genre_ids":[80,18],"origin_country":["GB","US"]},
				{"id":12,"genre_ids":[18],"origin_country":["CN"]},
				{"id":13,"genre_ids":[],"origin_country":["US"]},
				{"id":14,"genre_ids":[10764],"origin_country":["US"]},
				{"id":15,"genre_ids":[18],"origin_country":["KR"]},
				{"id":16,"genre_ids":[18],"origin_country":["JP"]},
				{"id":17,"genre_ids":[18,10759],"origin_country":["US"]}
			]}`
		case "/3/tv/10":
			body = `{"id":10,"name":"低热度美剧","type":"Scripted","popularity":20.5,"origin_country":["US"],"genres":[{"id":18}],"networks":[{"id":2552}],"seasons":[{"season_number":1,"air_date":"2026-11-19"}]}`
		case "/3/tv/10/season/1":
			body = `{"season_number":1,"episodes":[{"season_number":1,"episode_number":1,"air_date":"2026-11-19"}]}`
		case "/3/tv/11":
			body = `{"id":11,"name":"高热度英剧","type":"Miniseries","popularity":240.0,"poster_path":"/poster.jpg","backdrop_path":"/backdrop.jpg","origin_country":["GB","US"],"genres":[{"id":80},{"id":18}],"networks":[{"id":4},{"id":213}],"seasons":[{"season_number":2,"air_date":"2026-10-01"}]}`
		case "/3/tv/11/season/2":
			if q.Get("append_to_response") != "credits" {
				t.Error("season credits not requested")
			}
			body = `{"season_number":2,"episodes":[{"season_number":2,"episode_number":1,"air_date":"2026-10-01","name":"开端","runtime":52},{"season_number":2,"episode_number":4,"air_date":"2026-11-19","name":"转折点","runtime":48,"overview":"关键线索浮出水面。"},{"season_number":2,"episode_number":5,"air_date":"2026-11-26"},{"season_number":2,"episode_number":6,"air_date":""}],"credits":{"cast":[{"name":"演员甲","original_name":"Actor One","character":"Character One","profile_path":"/avatar.jpg"}]}}`
		case "/3/tv/15":
			// Tagged as Reality on detail response despite genre_ids in discovery.
			body = `{"id":15,"name":"韩国真人秀","type":"Reality","popularity":99.0,"origin_country":["KR"],"genres":[{"id":18}],"networks":[{"id":866}],"seasons":[{"season_number":1,"air_date":"2026-11-19"}]}`
		case "/3/tv/16":
			// AI-generated keyword must be excluded.
			body = `{"id":16,"name":"AI 剧集","type":"Scripted","popularity":50.0,"origin_country":["JP"],"genres":[{"id":18}],"networks":[{"id":160}],"keywords":{"results":[{"id":374887}]},"seasons":[{"season_number":1,"air_date":"2026-11-19"}]}`
		case "/3/tv/17":
			// Pro wrestling / sports entertainment must be excluded.
			body = `{"id":17,"name":"摔角样本","type":"Scripted","popularity":80.0,"origin_country":["US"],"genres":[{"id":18},{"id":10759}],"networks":[{"id":174}],"keywords":{"results":[{"id":331674}]},"seasons":[{"season_number":1,"air_date":"2026-11-19"}]}`
		default:
			t.Fatalf("unexpected request: %s", r.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}}

	now := time.Date(2026, 11, 19, 19, 0, 0, 0, catalog.Beijing)
	items, err := c.OverseasCalendar(context.Background(), now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("expected 2 scripted overseas shows, got %+v", items)
	}
	if items[0].TMDBID != 11 || items[0].Title != "高热度英剧" || items[0].Region != "GB" || len(items[0].Platforms) != 2 || items[0].Platforms[0] != "BBC One" || items[0].Platforms[1] != "Netflix" || len(items[0].Episodes) != 2 {
		t.Fatalf("unexpected top overseas show: %+v", items[0])
	}
	if len(items[0].SeasonEpisodes) != 4 || items[0].SeasonEpisodes[0].Day != "2026-10-01" || items[0].SeasonEpisodes[1].Name != "转折点" || items[0].SeasonEpisodes[1].Runtime != 48 || items[0].SeasonEpisodes[3].Day != "" {
		t.Fatalf("unexpected full season episodes: %+v", items[0].SeasonEpisodes)
	}
	if names := items[0].CastNames(); len(names) != 1 || names[0] != "演员甲" {
		t.Errorf("unexpected season cast: %v", names)
	}
	if cast := items[0].CastDetails; len(cast) != 1 || cast[0] != (catalog.CastMember{Name: "演员甲", Role: "Character One", Avatar: "https://image.tmdb.org/t/p/w185/avatar.jpg"}) {
		t.Errorf("unexpected season cast details: %+v", cast)
	}
	if items[1].TMDBID != 10 || items[1].Title != "低热度美剧" || items[1].Region != "US" || len(items[1].Platforms) != 1 || items[1].Platforms[0] != "Apple TV+" {
		t.Fatalf("unexpected second overseas show: %+v", items[1])
	}
}

func TestLocalizeGenre(t *testing.T) {
	cases := map[string]string{
		"War & Politics":     "战争政治",
		"Sci-Fi & Fantasy":   "科幻奇幻",
		"Action & Adventure": "动作冒险",
		"Science Fiction":    "科幻",
		"剧情":                 "剧情",
		"  Drama  ":          "剧情",
	}
	for in, want := range cases {
		if got := localizeGenre(in); got != want {
			t.Errorf("localizeGenre(%q) = %q, want %q", in, got, want)
		}
	}
}
