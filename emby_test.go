package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
	"github.com/atomjaylee/juhou/internal/emby"
	"github.com/atomjaylee/juhou/internal/moviepilot"
)

func TestEmbyLookupUsesConfiguredLibraryAndSession(t *testing.T) {
	db, err := openDB(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	cfg := &configStore{cfg: appConfig{
		Auth: authFileConfig{Password: "lookup-test-password"},
		Emby: embyFileConfig{URL: "https://emby.example.test", APIKey: "private-emby-key"},
	}}
	em := newEmbyManager(db, time.Now)
	em.SetConfigStore(cfg)
	h := handlerWithSettings(db, time.Now, nil, nil, "", nil, em, &settingsService{config: cfg})

	lookup := func(query string, authenticated, action bool, status int, expected string) {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "/api/emby/lookup?"+query, nil)
		if authenticated {
			r.AddCookie(&http.Cookie{Name: authCookieName, Value: authSessionToken(cfg.cfg.Auth.Password)})
		}
		if action {
			r.Header.Set("X-Juhou-Action", "1")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		body := w.Body.String()
		if w.Code != status || !strings.Contains(body, expected) || strings.Contains(body, "private-emby-key") ||
			strings.Contains(body, "emby.example.test") || w.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Fatalf("lookup %q returned %d: %s", query, w.Code, body)
		}
	}

	lookup("type=movie&tmdb_id=286995", false, true, http.StatusUnauthorized, "请先登录")
	lookup("type=movie&tmdb_id=286995", true, false, http.StatusForbidden, "action header required")
	lookup("type=movie&tmdb_id=286995", true, true, http.StatusServiceUnavailable, "pending")

	em.items = []emby.MediaItem{
		{ID: "emby-1", Type: "Movie", TMDBID: 286995, Name: "整容日記", Year: 2014},
		{ID: "emby-2", Type: "Series", Name: "同名作品", Year: 2003},
		{ID: "emby-3", Type: "Series", Name: "同名作品", Year: 2026},
	}
	em.index = buildEmbyIndexFromParts(em.items, nil)
	em.lastSync = time.Now()
	em.status = "ok"

	lookup("type=movie&tmdb_id=286995", true, true, http.StatusOK, `"found":true`)
	lookup("type=tv&tmdb_id=286995", true, true, http.StatusOK, `"found":false`)
	lookup("type=tv&title=同名作品&year=2026", true, true, http.StatusOK, `"found":true`)
	lookup("type=tv&title=同名作品&year=2025", true, true, http.StatusOK, `"found":false`)
	lookup("type=movie&tmdb_id=12345&title=整容日記&year=2014", true, true, http.StatusOK, `"found":false`)
	lookup("type=collection&tmdb_id=286995", true, true, http.StatusBadRequest, "invalid")
	em.status = "error"
	lookup("type=movie&tmdb_id=286995", true, true, http.StatusServiceUnavailable, "sync_failed")
}

func TestEmbyConfigMaskingAndThreeWayReconciliation(t *testing.T) {
	db, err := openDB(filepath.Join(t.TempDir(), "emby.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	clock := func() time.Time { return time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC) }

	// Seed TMDB snapshot where episodes 1..12 have already aired by 2026-12-02
	items := []catalog.Item{
		{
			ID:            "292044",
			TMDBID:        292044,
			Title:         "不为人知的故事",
			Season:        1,
			TotalEpisodes: 21,
			Platforms:     []string{"youku"},
			SeasonEpisodes: []catalog.Episode{
				{Number: 1, Day: "2026-11-26"},
				{Number: 2, Day: "2026-11-26"},
				{Number: 3, Day: "2026-11-26"},
				{Number: 4, Day: "2026-11-26"},
				{Number: 5, Day: "2026-11-27"},
				{Number: 6, Day: "2026-11-27"},
				{Number: 7, Day: "2026-11-28"},
				{Number: 8, Day: "2026-11-28"},
				{Number: 9, Day: "2026-11-29"},
				{Number: 10, Day: "2026-11-30"},
				{Number: 11, Day: "2026-12-01"},
				{Number: 12, Day: "2026-12-02"},
				{Number: 13, Day: "2026-12-03"},
			},
			Episodes: []catalog.Episode{
				{Number: 12, Day: "2026-12-02"},
			},
		},
	}
	if err := refresh(context.Background(), db, calendarSource, func(context.Context) ([]catalog.Item, error) { return items, nil }, clock); err != nil {
		t.Fatal(err)
	}

	// MP thinks 12 episodes are completed
	mpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/subscribe/":
			_, _ = w.Write([]byte(`[{
				"id": 1,
				"name": "不为人知的故事",
				"type": "电视剧",
				"media_source": "themoviedb",
				"media_id": "292044",
				"season": 1,
				"total_episode": 21,
				"lack_episode": 9,
				"completed_episode": 12,
				"state": "R",
				"note": [1,2,3,4,5,6,7,8,9,10,11,12]
			}]`))
		case "/api/v1/download/":
			_, _ = w.Write([]byte(`[]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mpSrv.Close()

	// Emby only actually has E01..E10 (missing E11 & E12!)
	embySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Emby-Token") != "emby-secret-key" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/emby/System/Info":
			_, _ = w.Write([]byte(`{"ServerName":"Lensung","Version":"4.8.10.0","Id":"e1"}`))
		case "/emby/Items":
			_, _ = w.Write([]byte(`{"Items":[{"Id":"series1","Name":"不为人知的故事","Type":"Series","ProviderIds":{"Tmdb":"292044"}}]}`))
		case "/emby/Items/series1/Refresh":
			w.WriteHeader(http.StatusNoContent)
		case "/emby/Shows/series1/Episodes":
			_, _ = w.Write([]byte(`{"Items":[
				{"Id":"ep1","SeriesId":"series1","ParentIndexNumber":1,"IndexNumber":1,"MediaStreams":[{"Type":"Video","Width":3840,"Height":2160},{"Type":"Subtitle","Language":"chi"}]},
				{"Id":"ep2","SeriesId":"series1","ParentIndexNumber":1,"IndexNumber":2},
				{"Id":"ep3","SeriesId":"series1","ParentIndexNumber":1,"IndexNumber":3},
				{"Id":"ep4","SeriesId":"series1","ParentIndexNumber":1,"IndexNumber":4},
				{"Id":"ep5","SeriesId":"series1","ParentIndexNumber":1,"IndexNumber":5},
				{"Id":"ep6","SeriesId":"series1","ParentIndexNumber":1,"IndexNumber":6},
				{"Id":"ep7","SeriesId":"series1","ParentIndexNumber":1,"IndexNumber":7},
				{"Id":"ep8","SeriesId":"series1","ParentIndexNumber":1,"IndexNumber":8},
				{"Id":"ep9","SeriesId":"series1","ParentIndexNumber":1,"IndexNumber":9},
				{"Id":"ep10","SeriesId":"series1","ParentIndexNumber":1,"IndexNumber":10}
			]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer embySrv.Close()

	mp := newMPManager(db, clock)
	if err := mp.SaveConfig(context.Background(), mpConfigPatch{URL: mpSrv.URL, APIKey: "mp-key"}); err != nil {
		t.Fatal(err)
	}
	if err := mp.SyncNow(context.Background()); err != nil {
		t.Fatal(err)
	}

	em := newEmbyManager(db, clock)
	h := handlerWithServices(db, clock, nil, newPosterCache("", nil), "", mp, em)

	// CSRF required on /api/emby/config
	reqNoHdr := httptest.NewRequest(http.MethodPost, "/api/emby/config", strings.NewReader(`{"url":"`+embySrv.URL+`","api_key":"emby-secret-key"}`))
	wNoHdr := httptest.NewRecorder()
	h.ServeHTTP(wNoHdr, reqNoHdr)
	if wNoHdr.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without header, got %d", wNoHdr.Code)
	}

	// Test unsaved Emby credentials
	reqTest := httptest.NewRequest(http.MethodPost, "/api/emby/test", strings.NewReader(`{"url":"`+embySrv.URL+`","api_key":"emby-secret-key"}`))
	reqTest.Header.Set("X-Juhou-Action", "1")
	wTest := httptest.NewRecorder()
	h.ServeHTTP(wTest, reqTest)
	if wTest.Code != 200 || !strings.Contains(wTest.Body.String(), `"server_name":"Lensung"`) {
		t.Fatalf("unexpected /api/emby/test: %d %s", wTest.Code, wTest.Body.String())
	}

	// Save config & verify secret masking
	reqSave := httptest.NewRequest(http.MethodPost, "/api/emby/config", strings.NewReader(`{"url":"`+embySrv.URL+`","api_key":"emby-secret-key"}`))
	reqSave.Header.Set("X-Juhou-Action", "1")
	wSave := httptest.NewRecorder()
	h.ServeHTTP(wSave, reqSave)
	if wSave.Code != 200 || strings.Contains(wSave.Body.String(), "emby-secret-key") || !strings.Contains(wSave.Body.String(), `"configured":true`) {
		t.Fatalf("save leaked secret or failed: %d %s", wSave.Code, wSave.Body.String())
	}

	// Verify GET /api/mp/subscribe/detail?id=1 shows Emby real progress (10 episodes, 2 aired missing E11-E12)
	wDet := httptest.NewRecorder()
	h.ServeHTTP(wDet, httptest.NewRequest(http.MethodGet, "/api/mp/subscribe/detail?id=1", nil))
	if wDet.Code != 200 {
		t.Fatalf("detail failed: %d %s", wDet.Code, wDet.Body.String())
	}
	var det struct {
		OK             bool              `json:"ok"`
		EmbyConfigured bool              `json:"emby_configured"`
		EmbyInLibrary  bool              `json:"emby_in_library"`
		EmbyEpCount    int               `json:"emby_ep_count"`
		EmbyAiredLack  int               `json:"emby_aired_lack"`
		EmbyRes        string            `json:"emby_resolution"`
		EmbyZhSub      bool              `json:"emby_zh_sub"`
		Episodes       []mpDetailEpisode `json:"episodes"`
	}
	if err := json.Unmarshal(wDet.Body.Bytes(), &det); err != nil {
		t.Fatal(err)
	}
	if !det.EmbyConfigured || !det.EmbyInLibrary || det.EmbyEpCount != 10 || det.EmbyAiredLack != 2 || det.EmbyRes != "4K" || !det.EmbyZhSub {
		t.Fatalf("unexpected 3-way detail: %+v", det)
	}
	if !det.Episodes[0].Emby || det.Episodes[10].Emby || !det.Episodes[10].Downloaded {
		t.Fatalf("expected E01 in Emby, E11 MP-only not in Emby; E01=%+v E11=%+v", det.Episodes[0], det.Episodes[10])
	}

	// Verify POST /api/emby/refresh works with CSRF header
	reqRef := httptest.NewRequest(http.MethodPost, "/api/emby/refresh", strings.NewReader(`{"item_id":"series1"}`))
	reqRef.Header.Set("X-Juhou-Action", "1")
	wRef := httptest.NewRecorder()
	h.ServeHTTP(wRef, reqRef)
	if wRef.Code != 200 || !strings.Contains(wRef.Body.String(), `"ok":true`) {
		t.Fatalf("emby refresh failed: %d %s", wRef.Code, wRef.Body.String())
	}

	// Disconnect clears DB & state
	reqDisc := httptest.NewRequest(http.MethodPost, "/api/emby/config", strings.NewReader(`{"disconnect":true}`))
	reqDisc.Header.Set("X-Juhou-Action", "1")
	wDisc := httptest.NewRecorder()
	h.ServeHTTP(wDisc, reqDisc)
	if wDisc.Code != 200 || !strings.Contains(wDisc.Body.String(), `"configured":false`) {
		t.Fatalf("disconnect failed: %d %s", wDisc.Code, wDisc.Body.String())
	}
}

func TestEmbySyncSkipsFullScanWhenCountsUnchanged(t *testing.T) {
	itemsCalls := 0
	countsCalls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/emby/System/Info":
			_, _ = w.Write([]byte(`{"ServerName":"Ora","Version":"4.8.10.0","Id":"srv1"}`))
		case "/emby/Items/Counts":
			countsCalls++
			_, _ = w.Write([]byte(`{"SeriesCount":1,"MovieCount":1,"EpisodeCount":12}`))
		case "/emby/Items":
			itemsCalls++
			_, _ = w.Write([]byte(`{"TotalRecordCount":2,"Items":[
				{"Id":"s1","Name":"测试剧集","Type":"Series","ProductionYear":2026,"ProviderIds":{"Tmdb":"1001"}},
				{"Id":"m1","Name":"测试电影","Type":"Movie","ProductionYear":2026,"ProviderIds":{"Tmdb":"2002"}}
			]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	db, err := openDB(":memory:")
	if err != nil {
		t.Fatalf("openDB: %v", err)
	}
	defer db.Close()

	cur := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	em := newEmbyManager(db, func() time.Time { return cur })
	em.httpClient = srv.Client()
	if err := em.SaveConfig(context.Background(), embyConfigPatch{URL: srv.URL, APIKey: "tok"}); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	// First sync fetches full library once.
	if err := em.SyncNow(context.Background(), nil); err != nil {
		t.Fatalf("first SyncNow: %v", err)
	}
	if itemsCalls != 1 || countsCalls != 1 {
		t.Fatalf("after first sync: itemsCalls=%d countsCalls=%d", itemsCalls, countsCalls)
	}

	// Second sync 30 minutes later with unchanged counts skips /emby/Items completely.
	cur = cur.Add(30 * time.Minute)
	if err := em.SyncNow(context.Background(), nil); err != nil {
		t.Fatalf("second SyncNow: %v", err)
	}
	if itemsCalls != 1 || countsCalls != 2 {
		t.Fatalf("expected second sync to skip full library scan: itemsCalls=%d countsCalls=%d", itemsCalls, countsCalls)
	}
}

func TestEmbySyncFollowingTargetedRefresh(t *testing.T) {
	fullItemsCalls := 0
	recentCalls := 0
	tmdbLookupCalls := 0
	epCalls := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/emby/System/Info":
			_, _ = w.Write([]byte(`{"ServerName":"Ora","Version":"4.8.10.0","Id":"srv1"}`))
		case "/emby/Items/Counts":
			_, _ = w.Write([]byte(`{"SeriesCount":2,"MovieCount":999,"EpisodeCount":20}`))
		case "/emby/Items":
			if q := r.URL.Query().Get("AnyProviderIdEquals"); q == "tmdb.3003" {
				tmdbLookupCalls++
				_, _ = w.Write([]byte(`{"Items":[{"Id":"s2","Name":"新追剧","Type":"Series","ProductionYear":2026,"ProviderIds":{"Tmdb":"3003"}}]}`))
				return
			}
			if r.URL.Query().Get("SortBy") == "DateCreated" {
				recentCalls++
				_, _ = w.Write([]byte(`{"Items":[{"Id":"m9","Name":"刚入库新片","Type":"Movie","ProductionYear":2026,"ProviderIds":{"Tmdb":"9009"}}]}`))
				return
			}
			fullItemsCalls++
			_, _ = w.Write([]byte(`{"TotalRecordCount":1,"Items":[
				{"Id":"s1","Name":"老剧","Type":"Series","ProductionYear":2026,"ProviderIds":{"Tmdb":"1001"}}
			]}`))
		case "/emby/Shows/s1/Episodes":
			epCalls["s1"]++
			_, _ = w.Write([]byte(`{"Items":[
				{"Id":"e1","SeriesId":"s1","ParentIndexNumber":1,"IndexNumber":1},
				{"Id":"e2","SeriesId":"s1","ParentIndexNumber":1,"IndexNumber":2}
			]}`))
		case "/emby/Shows/s2/Episodes":
			epCalls["s2"]++
			_, _ = w.Write([]byte(`{"Items":[
				{"Id":"e3","SeriesId":"s2","ParentIndexNumber":1,"IndexNumber":1}
			]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	db, err := openDB(":memory:")
	if err != nil {
		t.Fatalf("openDB: %v", err)
	}
	defer db.Close()

	cur := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	em := newEmbyManager(db, func() time.Time { return cur })
	em.httpClient = srv.Client()
	if err := em.SaveConfig(context.Background(), embyConfigPatch{URL: srv.URL, APIKey: "tok"}); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	// Initial full sync seeds s1.
	subs := []moviepilot.Subscription{
		{ID: 1, Name: "老剧", Type: "电视剧", TMDBID: 1001, Season: 1, TotalEpisode: 10, LackEpisode: 8, CompletedEp: 2},
	}
	if err := em.SyncNow(context.Background(), subs); err != nil {
		t.Fatalf("initial SyncNow: %v", err)
	}
	if fullItemsCalls != 1 || epCalls["s1"] != 1 {
		t.Fatalf("initial sync unexpected: full=%d ep=%v", fullItemsCalls, epCalls)
	}

	// Now user adds a new subscription (TMDB 3003); SyncFollowing discovers s2 via TMDB lookup
	// and fetches s2 episodes WITHOUT triggering another full /emby/Items scan or re-fetching synced s1.
	subs = append(subs, moviepilot.Subscription{
		ID: 2, Name: "新追剧", Type: "电视剧", TMDBID: 3003, Season: 1, TotalEpisode: 12, LackEpisode: 11, CompletedEp: 1,
	})
	if err := em.SyncFollowing(context.Background(), subs); err != nil {
		t.Fatalf("SyncFollowing: %v", err)
	}
	if fullItemsCalls != 1 {
		t.Fatalf("expected SyncFollowing to skip full library scan, got fullItemsCalls=%d", fullItemsCalls)
	}
	if recentCalls != 1 || tmdbLookupCalls != 1 || epCalls["s2"] != 1 || epCalls["s1"] != 1 {
		t.Fatalf("unexpected targeted calls: recent=%d tmdbLookup=%d epCalls=%v", recentCalls, tmdbLookupCalls, epCalls)
	}
	st := em.State(context.Background())
	if len(st.EpisodesBySeries["s2"]) != 1 || st.MovieCount != 1 {
		t.Fatalf("expected s2 episodes and newly imported movie cached, got movies=%d eps=%+v", st.MovieCount, st.EpisodesBySeries)
	}
}
