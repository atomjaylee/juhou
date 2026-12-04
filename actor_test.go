package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/atomjaylee/juhou/internal/emby"
	"github.com/atomjaylee/juhou/internal/tmdb"
)

func TestActorPageRendersTimelineAndReturnsToWork(t *testing.T) {
	db, err := openDB(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	client := &tmdb.Client{Token: "test", HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/3/person/42" || r.URL.Query().Get("append_to_response") != "combined_credits,external_ids,translations" {
			t.Fatalf("unexpected actor request: %s", r.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{
			"id": 42, "name": "演员甲", "profile_path": "/face.jpg",
			"external_ids": {"instagram_id": "actor.42"},
			"translations": {"translations": [{"iso_639_1":"en","data":{"biography":"English fallback."}},{"iso_639_1":"zh","data":{"biography":"中文简介。"}}]},
			"combined_credits":{"cast":[
				{"id":10,"media_type":"movie","title":"早期电影","release_date":"2022-02-03","vote_average":8.1,"vote_count":9,"poster_path":"/earlier.jpg"},
				{"id":12,"media_type":"tv","name":"待定剧集"},
				{"id":10,"media_type":"tv","name":"近期剧集","first_air_date":"2026-12-01","character":"角色甲","poster_path":"/current.jpg"},
				{"id":10,"media_type":"tv","name":"近期剧集","first_air_date":"2026-12-01","character":"角色乙"},
				{"id":13,"media_type":"movie","title":"已排除片目","adult":true}
			]}
		}`))}, nil
	})}}
	em := newEmbyManager(db, time.Now)
	if err := em.SaveConfig(context.Background(), embyConfigPatch{URL: "http://127.0.0.1:8096", APIKey: "test"}); err != nil {
		t.Fatal(err)
	}
	em.index = buildEmbyIndexFromParts([]emby.MediaItem{
		{Type: "Movie", TMDBID: 10, Name: "早期电影"},
		{Type: "Series", TMDBID: 12, Name: "库内另一个译名"},
		{Type: "Series", Name: "近期剧集"},
	}, nil)
	em.httpClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		t.Fatalf("actor page unexpectedly requested Emby: %s", r.URL.Path)
		return nil, nil
	})}
	h := handlerWithSettings(db, time.Now, nil, nil, "", nil, em, &settingsService{tmdb: client})
	path := "/actors/42?from=" + url.QueryEscape("/?work=tv%3A10&scope=domestic")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	body := w.Body.String()
	if w.Code != http.StatusOK {
		t.Fatalf("actor page returned %d: %s", w.Code, body)
	}
	for _, want := range []string{
		"<h1>演员甲</h1>", "中文简介。", "3 部参演作品",
		`<aside class="actor-backdrop" aria-hidden="true">`, `class="actor-wall-track"`,
		posterProxyURL("https://image.tmdb.org/t/p/original/current.jpg", false),
		posterProxyURL("https://image.tmdb.org/t/p/w780/current.jpg", false),
		posterProxyURL("https://image.tmdb.org/t/p/w780/current.jpg", true),
		`class="actor-work-preview" aria-labelledby="actor-preview-title" hidden`,
		`href="/?work=tv%3A10&amp;scope=domestic"`, `href="/?work=movie%3A10&amp;tab=movies"`,
		`href="https://re0.me/tmdb/tv/10"`, `href="https://re0.me/tmdb/movie/10"`,
		`aria-label="搜网盘《近期剧集》"`,
		`type="checkbox" role="switch" data-actor-library`, "只看不在库",
		`data-work-kind="电影" data-work-library="in"`, `data-work-kind="剧集" data-work-library="out"`,
		"https://www.instagram.com/actor.42/", "角色甲 / 角色乙", "8.1", "待定",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("actor page missing %q", want)
		}
	}
	if strings.Contains(body, "已排除片目") || strings.Count(body, ">近期剧集</h3>") != 1 {
		t.Fatal("actor page contains an excluded or duplicate work")
	}
	const badge = `class="actor-work-in-library"`
	if got := strings.Count(body, badge); got != 2 {
		t.Errorf("actor page shows %d library badges, want 2", got)
	}
	for _, card := range strings.Split(body, "<li data-work-kind=")[1:] {
		if strings.Contains(card, ">近期剧集</h3>") && strings.Contains(card, badge) {
			t.Error("actor page marked a series in library based only on a shared title or movie ID")
		}
	}
	first, second, third := strings.Index(body, ">近期剧集</h3>"), strings.Index(body, ">早期电影</h3>"), strings.Index(body, ">待定剧集</h3>")
	if first < 0 || second <= first || third <= second {
		t.Fatal("actor page did not sort dated and undated works")
	}
	if got := actorReturnURL("//example.org/"); got != "/" {
		t.Errorf("external return URL accepted: %q", got)
	}
}

func TestActorMissingEpisodesUsesSeasonAndAiredDates(t *testing.T) {
	db, err := openDB(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := func() time.Time { return time.Date(2026, 12, 4, 1, 0, 0, 0, time.UTC) }
	em := newEmbyManager(db, now)
	if err := em.SaveConfig(context.Background(), embyConfigPatch{URL: "http://127.0.0.1:8096", APIKey: "test"}); err != nil {
		t.Fatal(err)
	}
	em.index = buildEmbyIndexFromParts([]emby.MediaItem{{ID: "series-10", Type: "Series", TMDBID: 10}}, nil)
	embyRequests := 0
	failEmby := false
	em.httpClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		embyRequests++
		if failEmby {
			return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: io.NopCloser(strings.NewReader(""))}, nil
		}
		if r.URL.Path != "/emby/Shows/series-10/Episodes" {
			t.Fatalf("unexpected Emby request: %s", r.URL.Path)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"Items":[
			{"Id":"s1e1","ParentIndexNumber":1,"IndexNumber":1},
			{"Id":"s2e1","ParentIndexNumber":2,"IndexNumber":1},
			{"Id":"s2e5","ParentIndexNumber":2,"IndexNumber":5}
		]}`))}, nil
	})}
	tmdbClient := &tmdb.Client{Token: "test", HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		var payload string
		switch r.URL.Path {
		case "/3/tv/10":
			payload = `{"id":10,"seasons":[{"season_number":0},{"season_number":1},{"season_number":2},{"season_number":3}],"last_episode_to_air":{"season_number":2}}`
		case "/3/tv/10/season/1":
			payload = `{"season_number":1,"episodes":[{"season_number":1,"episode_number":1,"air_date":"2025-12-03"}]}`
		case "/3/tv/10/season/2":
			payload = `{"season_number":2,"episodes":[
				{"season_number":2,"episode_number":1,"air_date":"2026-11-30"},
				{"season_number":2,"episode_number":2,"air_date":"2026-12-02"},
				{"season_number":2,"episode_number":3},
				{"season_number":2,"episode_number":4,"air_date":"2026-12-08"},
				{"season_number":2,"episode_number":5,"air_date":"2026-12-03"},
				{"season_number":2,"episode_number":6,"air_date":"2026-12-04"},
				{"season_number":2,"episode_number":7}
			]}`
		default:
			t.Fatalf("unexpected TMDB request: %s", r.URL.Path)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(payload))}, nil
	})}}
	h := handlerWithSettings(db, now, nil, nil, "", nil, em, &settingsService{tmdb: tmdbClient})
	for _, tc := range []struct {
		path, summary, missing string
		code, season           int
	}{
		{"/api/tv/10/missing-episodes", "缺 2 集", "2–3", http.StatusOK, 2},
		{"/api/tv/10/missing-episodes?season=1", "未发现缺集", "", http.StatusOK, 1},
		{"/api/tv/10/missing-episodes?season=4", "没有该季", "", http.StatusBadRequest, 0},
		{"/api/tv/11/missing-episodes", "未在 Emby", "", http.StatusOK, 0},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, tc.path, nil))
		var result struct {
			Summary        string `json:"summary"`
			Missing        string `json:"missing"`
			MissingNumbers []int  `json:"missing_numbers"`
			EmbyItemID     string `json:"emby_item_id"`
			Season         int    `json:"season"`
			Seasons        []int  `json:"seasons"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || w.Code != tc.code ||
			result.Season != tc.season || result.Missing != tc.missing || !strings.Contains(result.Summary, tc.summary) {
			t.Errorf("%s: got %d %s", tc.path, w.Code, w.Body.String())
		}
		if tc.season == 2 && len(result.Seasons) != 3 {
			t.Errorf("regular season options: %v", result.Seasons)
		}
		if tc.season == 2 && (!slices.Equal(result.MissingNumbers, []int{2, 3}) || result.EmbyItemID != "series-10") {
			t.Errorf("episode search targets: %v, item %q", result.MissingNumbers, result.EmbyItemID)
		}
	}
	if embyRequests != 2 {
		t.Errorf("got %d Emby requests, want only 2 checks for a known series and season", embyRequests)
	}
	failEmby = true
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/tv/10/missing-episodes", nil))
	if w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), "无法读取 Emby 分集") {
		t.Errorf("unavailable library episode data: got %d %s", w.Code, w.Body.String())
	}
}
