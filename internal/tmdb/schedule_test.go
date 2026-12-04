package tmdb

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
)

func TestCalendarIncludesShortAndUnknownRuntimeButExcludesAIGenerated(t *testing.T) {
	c := Client{Token: "test", HTTP: &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		q := r.URL.Query()
		var body string
		switch r.URL.Path {
		case "/3/discover/tv":
			if q.Get("air_date.gte") != "2026-11-05" || q.Get("air_date.lte") != "2026-12-03" {
				t.Fatalf("wrong date window: %v", q)
			}
			if q.Get("with_origin_country") != "CN" {
				body = `{"page":1,"total_pages":0,"results":[]}`
			} else if q.Get("page") == "1" {
				body = `{"page":1,"total_pages":2,"results":[{"id":1,"genre_ids":[16]}]}`
			} else {
				body = `{"page":2,"total_pages":2,"results":[{"id":2,"genre_ids":[18]},{"id":3,"genre_ids":[18]},{"id":4,"genre_ids":[18]},{"id":331441,"genre_ids":[]},{"id":342148,"genre_ids":[]}]}`
			}
		case "/3/tv/2", "/3/tv/3":
			if q.Get("append_to_response") != "keywords,credits" {
				t.Error("AI-production metadata not requested")
			}
			body = fmt.Sprintf(`{"id":%s,"name":"样本剧","type":"Scripted","backdrop_path":"/real-background.jpg","networks":[{"id":1631}],"seasons":[{"season_number":1,"air_date":"2026-10-10"},{"season_number":2,"air_date":"2026-12-05"}]}`, strings.TrimPrefix(r.URL.Path, "/3/tv/"))
		case "/3/tv/2/season/1":
			if q.Get("append_to_response") != "credits" {
				t.Error("season credits not requested")
			}
			body = `{"season_number":1,"episodes":[{"season_number":1,"episode_number":3,"air_date":"2026-11-19","runtime":null},{"season_number":1,"episode_number":4,"air_date":null},{"season_number":2,"episode_number":1,"air_date":"2026-11-19"}],"credits":{"cast":[{"name":"演员甲","character":"角色甲","profile_path":"/actor.jpg"},{"original_name":"Actor Two","profile_path":"/bad/path.jpg"}]}}`
		case "/3/tv/3/season/1":
			body = `{"season_number":1,"episodes":[{"season_number":1,"episode_number":2,"air_date":"2026-11-19","runtime":5}]}`
		case "/3/tv/4":
			body = `{"id":4,"name":"生成样本","type":"Scripted","keywords":{"results":[{"id":374887}]},"networks":[{"id":1631}],"seasons":[{"season_number":1,"air_date":"2026-11-19"}]}`
		default:
			t.Fatalf("unexpected request: %s", r.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}}
	now := time.Date(2026, 11, 19, 19, 0, 0, 0, catalog.Beijing)
	items, err := c.Calendar(context.Background(), now)
	if err != nil || len(items) != 2 || items[0].TMDBID != 2 || items[1].TMDBID != 3 || items[0].Season != 1 || len(items[0].Episodes) != 1 || items[0].Episodes[0].Number != 3 || len(items[1].Episodes) != 1 || items[1].Episodes[0].Number != 2 || items[0].Backdrop != "https://image.tmdb.org/t/p/w1280/real-background.jpg" {
		t.Fatalf("unexpected results: %+v, %v", items, err)
	}
	if cast := items[0].CastDetails; len(cast) != 2 || cast[0] != (catalog.CastMember{Name: "演员甲", Role: "角色甲", Avatar: "https://image.tmdb.org/t/p/w185/actor.jpg"}) || cast[1] != (catalog.CastMember{Name: "Actor Two"}) {
		t.Errorf("unexpected season cast details: %+v", cast)
	}
}
