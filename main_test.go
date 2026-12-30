package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
	"github.com/atomjaylee/juhou/internal/iqiyi"
	"github.com/atomjaylee/juhou/internal/store"
	"github.com/atomjaylee/juhou/internal/tmdb"
)

func TestRE0UserscriptInstallURL(t *testing.T) {
	db, err := openDB(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	h := handler(db, time.Now, nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/js/re0-emby.user.js", nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Header().Get("Content-Type"), "javascript") ||
		!strings.HasPrefix(w.Body.String(), "// ==UserScript==\n") {
		t.Fatalf("userscript install URL returned %d (%s)", w.Code, w.Header().Get("Content-Type"))
	}
}

func TestMovieCastRouteProvidesCachedPortraitURLs(t *testing.T) {
	db, err := openDB(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	requests := 0
	client := &tmdb.Client{Token: "test", HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		requests++
		if r.URL.Path != "/3/movie/123/credits" || r.URL.Query().Get("language") != "zh-CN" {
			t.Fatalf("unexpected credits request: %s", r.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"cast":[{"id":42,"name":"演员甲","profile_path":"/actor.jpg"},{"name":"演员乙"}]}`))}, nil
	})}}
	h := handlerWithSettings(db, time.Now, nil, nil, "", nil, nil, &settingsService{tmdb: client})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/movie/123/cast", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("cast route returned %d", w.Code)
	}
	var cast []catalog.CastMember
	if err := json.NewDecoder(w.Body).Decode(&cast); err != nil {
		t.Fatal(err)
	}
	if len(cast) != 2 || cast[0].PersonID != 42 || cast[0].Name != "演员甲" || cast[0].Avatar != posterProxyURL("https://image.tmdb.org/t/p/w185/actor.jpg", false) || cast[1].Name != "演员乙" || cast[1].Avatar != "" {
		t.Fatalf("unexpected movie cast: %+v", cast)
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/movie/no-id/cast", nil))
	if w.Code != http.StatusBadRequest || requests != 1 {
		t.Fatalf("invalid ID returned %d after %d upstream requests", w.Code, requests)
	}
}

func TestTVSeasonDetailsRouteProvidesCastAndVerifiedSchedule(t *testing.T) {
	db, err := openDB(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := func() time.Time { return time.Date(2026, 12, 4, 1, 0, 0, 0, time.UTC) }
	client := &tmdb.Client{Token: "test", HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/3/tv/123/season/2" || r.URL.Query().Get("append_to_response") != "credits" {
			t.Fatalf("unexpected season request: %s", r.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{
			"season_number":2,
			"credits":{"cast":[{"id":42,"name":"演员甲","profile_path":"/actor.jpg"}]},
			"episodes":[
				{"season_number":2,"episode_number":1,"air_date":"2026-12-03","name":"首集"},
				{"season_number":2,"episode_number":2,"air_date":"2026-12-05"},
				{"season_number":2,"episode_number":3}
			]
		}`))}, nil
	})}}
	h := handlerWithSettings(db, now, nil, nil, "", nil, nil, &settingsService{tmdb: client})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/tv/123/season/2/details", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("TV season details returned %d: %s", w.Code, w.Body)
	}
	var data struct {
		Cast         []catalog.CastMember `json:"cast"`
		SeasonDetail string               `json:"season_detail"`
		Total        int                  `json:"total_ep"`
	}
	if err := json.NewDecoder(w.Body).Decode(&data); err != nil {
		t.Fatal(err)
	}
	if len(data.Cast) != 1 || data.Cast[0].PersonID != 42 ||
		data.Cast[0].Avatar != posterProxyURL("https://image.tmdb.org/t/p/w185/actor.jpg", false) {
		t.Fatalf("unexpected season cast: %+v", data.Cast)
	}
	var schedule seasonDetailPayload
	if err := json.Unmarshal([]byte(data.SeasonDetail), &schedule); err != nil {
		t.Fatal(err)
	}
	if data.Total != 3 || !schedule.FullSeason || schedule.Curr != "2026-12-05" ||
		len(schedule.Days) != 2 || len(schedule.TBA) != 1 || schedule.TBA[0] != 3 {
		t.Fatalf("unexpected season schedule: %+v", schedule)
	}
}

func TestFilmPagesKeepScreeningsAndPlatformDates(t *testing.T) {
	db, err := openDB(filepath.Join(t.TempDir(), "movies.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	clock := func() time.Time { return time.Date(2026, 11, 19, 7, 0, 0, 0, time.UTC) }
	for _, entry := range []struct {
		src  source
		item iqiyi.Item
	}{
		{theaterSource, iqiyi.Item{ID: "1", Title: "院线样本", Movie: true, ScreeningDay: "2026-11-19", ShowInfo: "今天2家影院放映5场", Date: "2026年11月19日"}},
		{sources[0], iqiyi.Item{ID: "4879274042147200", Title: "四渡", Movie: true, Date: "11月20日", Page: "https://www.iqiyi.com/"}},
		{sources[3], iqiyi.Item{ID: "823515", Title: "四渡", Movie: true, Date: "2026年11月20日 10:00", Page: "https://www.mgtv.com/"}},
	} {
		if err := refresh(context.Background(), db, entry.src, func(context.Context) ([]iqiyi.Item, error) { return []iqiyi.Item{entry.item}, nil }, clock); err != nil {
			t.Fatal(err)
		}
	}
	h := handler(db, clock, nil)
	for path, wants := range map[string][]string{
		"/?tab=movies&section=theater": {`data-refresh-scope="theater"`, "院线热映", "今天2家影院放映5场"},
		"/?tab=movies":                 {`data-refresh-scope="streaming"`, "高清上新", "四渡", "11月20日", "10:00", `/logos/iqiyi.png`, `/logos/mango.png`},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		body := w.Body.String()
		if w.Code != 200 || strings.Count(body, `class="card film-card"`) != 1 || !strings.Contains(body, `/showtime.css`) {
			t.Fatalf("wrong movie layout for %s", path)
		}
		for _, want := range wants {
			if !strings.Contains(body, want) {
				t.Errorf("%s missing %q", path, want)
			}
		}
	}
}

func TestSnapshotSurvivesFailureAndRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	db, err := openDB(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	clock := func() time.Time { return time.Date(2026, 11, 19, 7, 0, 0, 0, time.UTC) }
	items := []iqiyi.Item{{ID: "1", Title: "档期样本", Date: "11月20日"}, {ID: "2", Title: "<script>待播</script>"}}
	if err := refresh(ctx, db, sources[0], func(context.Context) ([]iqiyi.Item, error) { return items, nil }, clock); err != nil {
		t.Fatal(err)
	}
	latest, err := readSnapshot(ctx, db, sources[0], clock().Add(3*refreshInterval))
	if err != nil || latest.Status != "stale" {
		t.Fatalf("expired snapshot not marked stale: %+v, %v", latest, err)
	}
	if err := refresh(ctx, db, sources[0], func(context.Context) ([]iqiyi.Item, error) { return nil, errors.New("offline") }, clock); err == nil {
		t.Fatal("expected refresh to fail")
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = openDB(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	h := handler(db, clock, nil)
	request := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		return w
	}
	api := request("/upcoming")
	var data snapshot
	if err := json.Unmarshal(api.Body.Bytes(), &data); err != nil || api.Code != 200 || data.Status != "stale" || len(data.Items) != 2 || data.LastSuccess == nil || !data.LastSuccess.Equal(clock()) {
		t.Fatalf("snapshot lost or changed: %d %s (%v)", api.Code, api.Body, err)
	}
	page := request("/?date=2026-11-20")
	if page.Code != 200 || strings.Contains(page.Body.String(), "档期样本") || strings.Contains(page.Body.String(), "新剧首播") {
		t.Fatal("premiere feed leaked into episode calendar")
	}
	if w := request("/healthz"); w.Code != 200 {
		t.Fatalf("health check failed: %d", w.Code)
	}
}

func TestHideShortAndAnimatedDramaFromSavedLineup(t *testing.T) {
	db, err := openDB(filepath.Join(t.TempDir(), "filter.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	items := []iqiyi.Item{
		{ID: "5695878872450501", Title: "超能足球", Date: "11月20日"},
		{ID: "2688559109420501", Title: "类型待核实样本"},
		{ID: "short", Title: "明确标记的短剧", ExcludedDrama: true},
		{ID: "long", Title: "真人长剧样本", Date: "2026年11月20日"},
		{ID: "movie", Title: "电影照常显示", Movie: true, Date: "2026年11月19日"},
	}
	clock := func() time.Time { return time.Date(2026, 11, 19, 7, 0, 0, 0, time.UTC) }
	if err := refresh(context.Background(), db, sources[0], func(context.Context) ([]iqiyi.Item, error) { return items, nil }, clock); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{"/upcoming": "真人长剧样本", "/?tab=movies&section=streaming": "电影照常显示"} {
		w := httptest.NewRecorder()
		handler(db, clock, nil).ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		body := w.Body.String()
		if w.Code != 200 || !strings.Contains(body, want) || strings.Contains(body, "超能足球") || strings.Contains(body, "类型待核实样本") || strings.Contains(body, "明确标记的短剧") {
			t.Fatalf("unexpected filtered lineup for %s (status %d)", path, w.Code)
		}
	}
}

func TestLegacySnapshotAndIndependentSources(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	legacy, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = legacy.Exec(`CREATE TABLE iqiyi_snapshot (id INTEGER PRIMARY KEY, last_success TEXT, payload TEXT, failed INTEGER);
		INSERT INTO iqiyi_snapshot VALUES (1, '2026-11-19T07:00:00Z', '[{"id":"legacy","title":"旧剧单"}]', 0);`)
	legacy.Close()
	if err != nil {
		t.Fatal(err)
	}
	db, err := openDB(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	clock := func() time.Time { return time.Date(2026, 11, 19, 7, 0, 0, 0, time.UTC) }
	if err := refresh(ctx, db, sources[1], func(context.Context) ([]iqiyi.Item, error) { return nil, errors.New("Youku offline") }, clock); err == nil {
		t.Fatal("expected Youku refresh failure")
	}
	for i, want := range []string{"ok", "stale"} {
		snap, err := readSnapshot(ctx, db, sources[i], clock())
		if err != nil || snap.Status != want || (i == 0 && (len(snap.Items) != 1 || snap.Items[0].ID != "legacy")) {
			t.Fatalf("%s: %+v (%v), want %s", sources[i].id, snap, err, want)
		}
	}
	h := handler(db, clock, nil)
	removed := httptest.NewRecorder()
	h.ServeHTTP(removed, httptest.NewRequest("GET", "/upcoming?source=tvmaze", nil))
	if removed.Code != http.StatusNotFound {
		t.Fatalf("retired source is still exposed: %d", removed.Code)
	}
}

func TestDramaPageScopeSwitcherRendersOverseasAndDomestic(t *testing.T) {
	db, err := openDB(filepath.Join(t.TempDir(), "drama.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	clock := func() time.Time { return time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC) }
	ctx := context.Background()
	if err := refresh(ctx, db, calendarSource, func(context.Context) ([]catalog.Item, error) {
		return []catalog.Item{{ID: "tv/1/1", TMDBID: 1, Title: "国产剧样本", Season: 1, Platforms: []string{"iqiyi"}, Page: "https://www.themoviedb.org/tv/1/season/1?language=zh-CN", Episodes: []catalog.Episode{{Number: 2, Day: "2026-12-01"}}}}, nil
	}, clock); err != nil {
		t.Fatal(err)
	}
	if err := refresh(ctx, db, overseasCalendarSource, func(context.Context) ([]catalog.Item, error) {
		return []catalog.Item{{ID: "tv/2/4", TMDBID: 2, Title: "镀金时代", Season: 4, Region: "US", Platforms: []string{"HBO"}, Page: "https://www.themoviedb.org/tv/2/season/4?language=zh-CN", Episodes: []catalog.Episode{{Number: 5, Day: "2026-12-01"}}}}, nil
	}, clock); err != nil {
		t.Fatal(err)
	}
	h := handler(db, clock, refreshTasks{calendarSource.id: newRefreshTask(clock()), overseasCalendarSource.id: newRefreshTask(clock())})
	for path, check := range map[string]struct{ want, forbid []string }{
		"/": {
			want:   []string{"国产剧样本", `href="/?scope=domestic" aria-current="page"`, `href="/?scope=overseas"`},
			forbid: []string{"镀金时代"},
		},
		"/?date=2026-12-01&scope=all": {
			want:   []string{"国产剧样本", `href="/?scope=domestic&amp;date=2026-12-01" aria-current="page"`, `href="/?scope=overseas&amp;date=2026-12-01"`},
			forbid: []string{"镀金时代"},
		},
		"/?scope=domestic": {
			want:   []string{"国产剧样本", `href="/?scope=domestic" aria-current="page"`},
			forbid: []string{"镀金时代"},
		},
		"/?scope=overseas": {
			want:   []string{"镀金时代", "美剧 · HBO", `href="/?scope=overseas" aria-current="page"`},
			forbid: []string{"国产剧样本"},
		},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		body := w.Body.String()
		if w.Code != http.StatusOK {
			t.Fatalf("%s returned %d", path, w.Code)
		}
		_, afterScope, hasScope := strings.Cut(body, `<nav class="seg-tabs" aria-label="剧集范围">`)
		scopeLinks, _, _ := strings.Cut(afterScope, "</nav>")
		if !hasScope || strings.Count(scopeLinks, "<a ") != 2 || strings.Contains(scopeLinks, ">全部</a>") {
			t.Errorf("%s did not render exactly two drama scope choices: %s", path, scopeLinks)
		}
		for _, want := range check.want {
			if !strings.Contains(body, want) {
				t.Errorf("%s missing %q", path, want)
			}
		}
		for _, forbid := range check.forbid {
			if strings.Contains(body, forbid) {
				t.Errorf("%s unexpectedly contained %q", path, forbid)
			}
		}
	}
}

func TestPremieresPageRouteRendersUpcomingAndReturning(t *testing.T) {
	db, err := openDB(filepath.Join(t.TempDir(), "premieres.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	clock := func() time.Time { return time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC) }
	ctx := context.Background()
	if err := refresh(ctx, db, calendarSource, func(context.Context) ([]catalog.Item, error) {
		return []catalog.Item{{ID: "tv/1/1", TMDBID: 1, Title: "全新国产剧", Season: 1, Platforms: []string{"iqiyi"}, Page: "https://www.themoviedb.org/tv/1/season/1", Episodes: []catalog.Episode{{Number: 1, Day: "2026-12-02"}, {Number: 2, Day: "2026-12-03"}}}}, nil
	}, clock); err != nil {
		t.Fatal(err)
	}
	if err := refresh(ctx, db, overseasCalendarSource, func(context.Context) ([]catalog.Item, error) {
		return []catalog.Item{{ID: "tv/2/3", TMDBID: 2, Title: "重磅回归美剧", Season: 3, Region: "US", Platforms: []string{"HBO"}, Page: "https://www.themoviedb.org/tv/2/season/3", Episodes: []catalog.Episode{{Number: 1, Day: "2026-11-29"}, {Number: 2, Day: "2026-12-06"}}}}, nil
	}, clock); err != nil {
		t.Fatal(err)
	}
	h := handler(db, clock, refreshTasks{calendarSource.id: newRefreshTask(clock()), overseasCalendarSource.id: newRefreshTask(clock())})
	for path, check := range map[string]struct{ want, forbid []string }{
		"/?view=premieres": {
			want:   []string{"近期新剧与回归", "今日与即将开播", "全新国产剧", "timeline-rail", `href="/?view=premieres&amp;scope=domestic" aria-current="page"`},
			forbid: []string{"重磅回归美剧"},
		},
		"/?view=premieres&scope=overseas": {
			want:   []string{"近期新剧与回归", "近两周已开播", "重磅回归美剧", `class="return-band"`, `data-schedule="2026-11-29|第1集|1;2026-12-06|第2集|"`, `href="/?view=premieres&amp;scope=overseas" aria-current="page"`},
			forbid: []string{"全新国产剧"},
		},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		body := w.Body.String()
		if w.Code != http.StatusOK {
			t.Fatalf("%s returned %d", path, w.Code)
		}
		for _, want := range check.want {
			if !strings.Contains(body, want) {
				t.Errorf("%s missing %q", path, want)
			}
		}
		for _, forbid := range check.forbid {
			if strings.Contains(body, forbid) {
				t.Errorf("%s unexpectedly contained %q", path, forbid)
			}
		}
	}
}

func TestFollowingViewSearchAndManifestAndOptionalTasks(t *testing.T) {
	db, err := openDB(filepath.Join(t.TempDir(), "features.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	clock := func() time.Time { return time.Date(2026, 12, 2, 6, 0, 0, 0, time.UTC) }
	ctx := context.Background()

	if err := refresh(ctx, db, calendarSource, func(context.Context) ([]catalog.Item, error) {
		return []catalog.Item{
			{
				ID: "tv/1/1", TMDBID: 1, Title: "跨月在追剧", Season: 1, TotalEpisodes: 6, Platforms: []string{"iqiyi"},
				Page: "https://www.themoviedb.org/tv/1/season/1",
				Episodes: []catalog.Episode{
					{Number: 1, Day: "2026-12-01", Name: "序章"},
					{Number: 2, Day: "2026-12-02", Name: "第二幕"},
					{Number: 3, Day: "2026-12-05"},
				},
				SeasonEpisodes: []catalog.Episode{
					{Number: 1, Day: "2026-11-30", Name: "先导"},
					{Number: 2, Day: "2026-12-02", Name: "第二幕", Runtime: 45, Overview: "单集剧情摘要"},
					{Number: 3, Day: "2026-12-05"},
					{Number: 4, Day: ""},
				},
			},
			{
				ID: "tv/2/1", TMDBID: 2, Title: "即将更新剧", Season: 1, Platforms: []string{"tencent"},
				Episodes: []catalog.Episode{{Number: 1, Day: "2026-12-04"}},
			},
		}, nil
	}, clock); err != nil {
		t.Fatal(err)
	}

	// Follow and mark watched_ep = 1 on tv/1; follow tv/2.
	if _, err := db.Exec(`INSERT INTO user_pref (work_key, state, title, watched_ep, updated_at) VALUES
		('tmdb-tv:1', 'follow', '跨月在追剧', 1, '2026-12-02T00:00:00Z'),
		('tmdb-tv:2', 'follow', '即将更新剧', 0, '2026-12-02T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}

	optTask := newRefreshTask(clock())
	optTask.optional = true
	optTask.failed = true
	reqTask := newRefreshTask(clock())
	if st := scheduledStatus([]*refreshTask{optTask, reqTask}, clock); st.Failed {
		t.Fatalf("optional failed task should not mark header status Failed: %+v", st)
	}

	h := handler(db, clock, refreshTasks{calendarSource.id: reqTask, "mango-episodes": optTask})

	// 1. Test /?view=following
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/?view=following", nil))
	body := w.Body.String()
	if w.Code != http.StatusOK {
		t.Fatalf("/?view=following returned %d", w.Code)
	}
	for _, want := range []string{"我的在追", "今日更新", "即将更新", "跨月在追剧", "即将更新剧", "待看 1 集", "后天"} {
		if !strings.Contains(body, want) {
			t.Errorf("/?view=following missing %q", want)
		}
	}

	// 2. Test GET /search?q=即将
	sw := httptest.NewRecorder()
	h.ServeHTTP(sw, httptest.NewRequest(http.MethodGet, "/search?q=%E5%8D%B3%E5%B0%86", nil))
	if sw.Code != http.StatusOK || !strings.Contains(sw.Body.String(), "即将更新剧") || strings.Contains(sw.Body.String(), "跨月在追剧") {
		t.Fatalf("unexpected /search output: %d %s", sw.Code, sw.Body.String())
	}

	// 3. Test GET /manifest.webmanifest
	mw := httptest.NewRecorder()
	h.ServeHTTP(mw, httptest.NewRequest(http.MethodGet, "/manifest.webmanifest", nil))
	if mw.Code != http.StatusOK || !strings.Contains(mw.Body.String(), `"short_name": "追光"`) {
		t.Fatalf("unexpected manifest output: %d %s", mw.Code, mw.Body.String())
	}
}

func TestPWAServiceWorkerAndJSModules(t *testing.T) {
	db, err := openDB(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	clock := func() time.Time { return time.Date(2026, 4, 15, 10, 0, 0, 0, time.FixedZone("CST", 8*3600)) }
	h := handler(db, clock, refreshTasks{})

	// 1. Service Worker route & version injection
	sw := httptest.NewRecorder()
	h.ServeHTTP(sw, httptest.NewRequest(http.MethodGet, "/sw.js", nil))
	if sw.Code != http.StatusOK {
		t.Fatalf("/sw.js returned %d", sw.Code)
	}
	if ct := sw.Header().Get("Content-Type"); !strings.Contains(ct, "javascript") {
		t.Fatalf("/sw.js unexpected content-type: %q", ct)
	}
	if cc := sw.Header().Get("Cache-Control"); cc != "no-cache" {
		t.Fatalf("/sw.js unexpected cache-control: %q", cc)
	}
	if scope := sw.Header().Get("Service-Worker-Allowed"); scope != "/" {
		t.Fatalf("/sw.js unexpected Service-Worker-Allowed: %q", scope)
	}
	if strings.Contains(sw.Body.String(), "__JUHOU_SW_VERSION__") {
		t.Fatal("/sw.js did not inject bundle version hash")
	}
	if !isPublicAuthPath("/sw.js") {
		t.Fatal("/sw.js should be public in auth allowlist")
	}

	// 2. ES modules under /js/
	jsReq := httptest.NewRecorder()
	h.ServeHTTP(jsReq, httptest.NewRequest(http.MethodGet, "/js/utils.js?v=test", nil))
	if jsReq.Code != http.StatusOK || !strings.Contains(jsReq.Body.String(), "export function showToast") {
		t.Fatalf("/js/utils.js unexpected response: code=%d", jsReq.Code)
	}
	if cc := jsReq.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Fatalf("/js/utils.js?v=test expected immutable cache header, got %q", cc)
	}

	// Non-JS paths under /js/ should 404
	badReq := httptest.NewRecorder()
	h.ServeHTTP(badReq, httptest.NewRequest(http.MethodGet, "/js/", nil))
	if badReq.Code != http.StatusNotFound {
		t.Fatalf("/js/ directory listing should return 404, got %d", badReq.Code)
	}

	// 3. Home HTML renders importmap and type="module" app.js
	homeReq := httptest.NewRecorder()
	h.ServeHTTP(homeReq, httptest.NewRequest(http.MethodGet, "/", nil))
	homeBody := homeReq.Body.String()
	for _, want := range []string{`<script type="importmap">`, `"/js/pwa.js": "/js/pwa.js?v=`, `<script type="module" src="/app.js?v=`} {
		if !strings.Contains(homeBody, want) {
			t.Errorf("home HTML missing %q", want)
		}
	}
}

func TestRetiredMovieLists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "retired.db")
	legacy, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = legacy.Exec("CREATE TABLE lists_kv_cache(key TEXT)")
	legacy.Close()
	if err != nil {
		t.Fatal(err)
	}
	db, err := openDB(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	h := handler(db, time.Now, nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/?tab=movies&section=lists", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "高清上新") || strings.Contains(w.Body.String(), "榜单与系列") || strings.Contains(w.Body.String(), "lists.js") {
		t.Fatal("old link should fall back to movie radar")
	}
	for _, p := range []string{"/api/lists/collections", "/api/lists/chart", "/js/lists.js"} {
		w = httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", p, nil))
		if w.Code != 404 {
			t.Errorf("%s returned %d", p, w.Code)
		}
	}
	var n int
	if err = db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name='lists_kv_cache'").Scan(&n); err != nil || n != 0 {
		t.Fatal("retired cache still present", err)
	}
}

type deadlineRecorder struct {
	*httptest.ResponseRecorder
	deadline time.Time
}

func (w *deadlineRecorder) SetWriteDeadline(d time.Time) error { w.deadline = d; return nil }

func TestServiceWriteDeadlines(t *testing.T) {
	db, err := openDB(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	h := handler(db, time.Now, nil)
	for path, budget := range map[string]int{"/api/emby/ribbons/apply": 120, "/api/emby/ribbons/restore": 20, "/api/mp/audit/fix": 30, "/api/mp/episode/download": 25, "/api/mp/sync": 60, "/healthz": 0} {
		w := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
		r := httptest.NewRequest("POST", path, nil)
		r.Header.Set("Accept-Encoding", "gzip")
		h.ServeHTTP(w, r)
		if budget == 0 && !w.deadline.IsZero() || budget > 0 && time.Until(w.deadline) <= time.Duration(budget)*time.Second {
			t.Errorf("%s deadline=%v", path, w.deadline)
		}
	}
}

func TestSnapshotLoadCannotRepopulateInvalidatedCache(t *testing.T) {
	db, err := openDB(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	key := snapshotCacheKey{db: db, id: calendarSource.id}
	snapCacheMu.RLock()
	before := snapRevision
	snapCacheMu.RUnlock()
	ctx := context.Background()
	if err := refresh(ctx, db, calendarSource, func(context.Context) ([]catalog.Item, error) {
		return []catalog.Item{{ID: "new"}}, nil
	}, time.Now); err != nil {
		t.Fatal(err)
	}
	// A slow reader finishes decoding the old database row after refresh committed.
	cacheSnapshot(key, cachedSnapshotEntry{items: []catalog.Item{{ID: "old"}}}, before)
	got, err := readSnapshot(ctx, db, calendarSource, time.Now())
	if err != nil || len(got.Items) != 1 || got.Items[0].ID != "new" {
		t.Fatalf("stale cache after refresh: %+v %v", got, err)
	}
}

func openDB(path string) (*sql.DB, error) { return store.Open(path) }
