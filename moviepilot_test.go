package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
	"github.com/atomjaylee/juhou/internal/moviepilot"
)

func TestMoviePilotConfigMaskingAndEnvFallback(t *testing.T) {
	db, err := openDB(filepath.Join(t.TempDir(), "mp.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	clock := func() time.Time { return time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC) }
	mpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/subscribe/":
			if r.Header.Get("X-API-KEY") != "mp-secret-token" {
				http.Error(w, `{"detail":"Not authenticated"}`, http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`[{"id":1,"name":"小城大事","type":"电视剧","tmdbid":1001,"season":1,"total_episode":12,"lack_episode":2,"state":"R"}]`))
		case "/api/v1/download/":
			_, _ = w.Write([]byte(`[]`))
		case "/api/v1/system/version":
			_, _ = w.Write([]byte(`{"version":"v3.1.0"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mpSrv.Close()

	mp := newMPManager(db, clock)
	h := handlerWithAll(db, clock, nil, newPosterCache("", nil), "", mp)

	// Unconfigured initially (unless env set)
	t.Setenv("MOVIEPILOT_URL", "")
	t.Setenv("MOVIEPILOT_API_KEY", "")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/mp/config", nil))
	if w.Code != 200 || strings.Contains(w.Body.String(), "mp-secret-token") {
		t.Fatalf("unexpected initial /api/mp/config: %d %s", w.Code, w.Body.String())
	}

	// CSRF header required on POST
	reqNoHdr := httptest.NewRequest(http.MethodPost, "/api/mp/config", strings.NewReader(`{"url":"`+mpSrv.URL+`","api_key":"mp-secret-token"}`))
	wNoHdr := httptest.NewRecorder()
	h.ServeHTTP(wNoHdr, reqNoHdr)
	if wNoHdr.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without X-Juhou-Action, got %d", wNoHdr.Code)
	}

	// Test unsaved credentials via /api/mp/test
	reqTest := httptest.NewRequest(http.MethodPost, "/api/mp/test", strings.NewReader(`{"url":"`+mpSrv.URL+`","api_key":"mp-secret-token"}`))
	reqTest.Header.Set("X-Juhou-Action", "1")
	wTest := httptest.NewRecorder()
	h.ServeHTTP(wTest, reqTest)
	if wTest.Code != 200 || !strings.Contains(wTest.Body.String(), `"ok":true`) || !strings.Contains(wTest.Body.String(), `"sub_count":1`) {
		t.Fatalf("unexpected /api/mp/test response: %d %s", wTest.Code, wTest.Body.String())
	}

	// Save config & verify sync populates subscriptions while secret stays masked
	reqSave := httptest.NewRequest(http.MethodPost, "/api/mp/config", strings.NewReader(`{"url":"`+mpSrv.URL+`","api_key":"mp-secret-token"}`))
	reqSave.Header.Set("X-Juhou-Action", "1")
	wSave := httptest.NewRecorder()
	h.ServeHTTP(wSave, reqSave)
	if wSave.Code != 200 || strings.Contains(wSave.Body.String(), "mp-secret-token") {
		t.Fatalf("save leaked secret or failed: %d %s", wSave.Code, wSave.Body.String())
	}
	var cfgResp mpConfigPublicPayload
	if err := json.Unmarshal(wSave.Body.Bytes(), &cfgResp); err != nil {
		t.Fatalf("decode save response: %v", err)
	}
	if !cfgResp.Configured || !cfgResp.HasAPIKey || cfgResp.SubCount != 1 || cfgResp.Status != "ok" {
		t.Fatalf("unexpected saved config payload: %+v", cfgResp)
	}

	// Update only URL (leave api_key blank) -> existing secret is preserved
	reqSaveURL := httptest.NewRequest(http.MethodPost, "/api/mp/config", strings.NewReader(`{"url":"`+mpSrv.URL+`"}`))
	reqSaveURL.Header.Set("X-Juhou-Action", "1")
	wSaveURL := httptest.NewRecorder()
	h.ServeHTTP(wSaveURL, reqSaveURL)
	if wSaveURL.Code != 200 || !strings.Contains(wSaveURL.Body.String(), `"has_api_key":true`) {
		t.Fatalf("secret should be preserved when omitted: %d %s", wSaveURL.Code, wSaveURL.Body.String())
	}

	// Following view shows MP subscription
	wPage := httptest.NewRecorder()
	h.ServeHTTP(wPage, httptest.NewRequest(http.MethodGet, "/?view=following", nil))
	if wPage.Code != 200 || !strings.Contains(wPage.Body.String(), "小城大事") || !strings.Contains(wPage.Body.String(), "MoviePilot 订阅") {
		t.Fatalf("expected MP subscription on /?view=following: %d", wPage.Code)
	}

	// Disconnect clears DB settings & falls back cleanly
	reqDisc := httptest.NewRequest(http.MethodPost, "/api/mp/config", strings.NewReader(`{"disconnect":true}`))
	reqDisc.Header.Set("X-Juhou-Action", "1")
	wDisc := httptest.NewRecorder()
	h.ServeHTTP(wDisc, reqDisc)
	if wDisc.Code != 200 || !strings.Contains(wDisc.Body.String(), `"configured":false`) {
		t.Fatalf("disconnect failed: %d %s", wDisc.Code, wDisc.Body.String())
	}

	// Env fallback works when DB is disconnected
	t.Setenv("MOVIEPILOT_URL", mpSrv.URL)
	t.Setenv("MOVIEPILOT_API_KEY", "mp-secret-token")
	if err := mp.SyncNow(context.Background()); err != nil {
		t.Fatalf("SyncNow with env fallback error: %v", err)
	}
	p := mp.publicPayload(context.Background())
	if !p.Configured || p.Source != "env" || p.SubCount != 1 {
		t.Fatalf("unexpected env fallback payload: %+v", p)
	}
}

func TestMPPreviewReturnsReadySitesWithoutFilteringEpisodes(t *testing.T) {
	db, err := openDB(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	release := make(chan struct{})
	releaseSite := sync.OnceFunc(func() { close(release) })
	mpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/search/media/304083" || r.URL.Query().Has("episode") ||
			r.URL.Query().Get("season") != "1" || r.URL.Query().Get("mtype") != "电视剧" {
			t.Errorf("unexpected preview search: %s", r.URL)
			http.Error(w, "unexpected query", http.StatusBadRequest)
			return
		}
		switch r.URL.Query().Get("sites") {
		case "1":
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
			_, _ = w.Write([]byte(`{"data":[]}`))
		case "2":
			_, _ = w.Write([]byte(`{"data":[{"meta_info":{"begin_season":1,"begin_episode":2},"torrent_info":{"title":"第二集","site_cookie":"secret-cookie"}}]}`))
		case "3":
			http.Error(w, "unavailable", http.StatusBadGateway)
		default:
			http.Error(w, "expected one site", http.StatusBadRequest)
		}
	}))
	defer mpSrv.Close()
	defer releaseSite()

	mp := newMPManager(db, time.Now)
	if err := mp.SaveConfig(context.Background(), mpConfigPatch{URL: mpSrv.URL, APIKey: "test"}); err != nil {
		t.Fatal(err)
	}
	app := httptest.NewServer(handlerWithAll(db, time.Now, nil, nil, "", mp))
	defer app.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, app.URL+"/api/mp/subscribe/preview-search",
		strings.NewReader(`{"tmdbid":304083,"season":1,"sites":[1,2,3,2]}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Juhou-Action", "1")
	resp, err := app.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/x-ndjson") {
		t.Fatalf("preview search returned %d %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	decoder := json.NewDecoder(resp.Body)
	var first struct {
		SiteID  int               `json:"site_id"`
		Results []json.RawMessage `json:"results"`
	}
	if err := decoder.Decode(&first); err != nil || first.SiteID != 2 || len(first.Results) != 1 ||
		!strings.Contains(string(first.Results[0]), "第二集") || strings.Contains(string(first.Results[0]), "secret-cookie") {
		t.Fatalf("fast site did not arrive before the slow site: %+v, %v", first, err)
	}
	var failure struct {
		SiteID int  `json:"site_id"`
		Failed bool `json:"failed"`
	}
	if err := decoder.Decode(&failure); err != nil || failure.SiteID != 3 || !failure.Failed {
		t.Fatalf("expected a partial failure without discarding results: %+v, %v", failure, err)
	}
	releaseSite()
	var slow struct {
		SiteID int `json:"site_id"`
	}
	if err := decoder.Decode(&slow); err != nil || slow.SiteID != 1 {
		t.Fatalf("expected slow site to arrive last: %+v, %v", slow, err)
	}
	if err := decoder.Decode(&slow); err != io.EOF {
		t.Fatalf("expected stream to finish: %v", err)
	}
}

func TestMPPreviewSearchesByTitleUnlessExact(t *testing.T) {
	db, err := openDB(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var calls []string
	var callsMu sync.Mutex
	mpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callsMu.Lock()
		calls = append(calls, r.URL.Path)
		callsMu.Unlock()
		switch r.URL.Path {
		case "/api/v1/search/title":
			switch r.URL.Query().Get("keyword") {
			case "疾风劲草":
				_, _ = w.Write([]byte(`{"success":false,"message":"未搜索到任何资源"}`))
			case "沙丘":
				_, _ = w.Write([]byte(`{"success":true,"data":[
					{"meta_info":{"type":"未知","year":"1984"},"torrent_info":{"title":"沙丘 1984"}},
					{"meta_info":{"type":"未知","year":"2021"},"torrent_info":{"title":"沙丘 2021"}}]}`))
			default:
				_, _ = w.Write([]byte(`{"success":false,"message":"站点暂不可用"}`))
			}
		case "/api/v1/search/media/300451":
			_, _ = w.Write([]byte(`{"data":[{"torrent_info":{"title":"精确搜索结果"}}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mpSrv.Close()
	mp := newMPManager(db, time.Now)
	if err := mp.SaveConfig(context.Background(), mpConfigPatch{URL: mpSrv.URL, APIKey: "test"}); err != nil {
		t.Fatal(err)
	}
	h := handlerWithAll(db, time.Now, nil, nil, "", mp)
	const titlePath, mediaPath = "/api/v1/search/title", "/api/v1/search/media/300451"
	for _, tc := range []struct {
		body, path, want string
		failed           bool
	}{
		{`{"tmdbid":300451,"season":1,"title":"疾风劲草","sites":[2]}`, titlePath, "", false},
		{`{"tmdbid":300451,"season":1,"title":"疾风劲草","sites":[2],"exact":true}`, mediaPath, "精确搜索结果", false},
		{`{"tmdbid":300451,"season":1,"title":"临时错误样本","sites":[2]}`, titlePath, "", true},
		{`{"tmdbid":300451,"season":1,"sites":[2]}`, mediaPath, "精确搜索结果", false},
		{`{"tmdbid":300451,"movie":true,"year":2021,"title":"沙丘","sites":[2]}`, titlePath, "沙丘 2021", false},
	} {
		callsMu.Lock()
		calls = nil
		callsMu.Unlock()
		req := httptest.NewRequest(http.MethodPost, "/api/mp/subscribe/preview-search", strings.NewReader(tc.body))
		req.Header.Set("X-Juhou-Action", "1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		var batch mpPreviewBatch
		callsMu.Lock()
		gotCalls := strings.Join(calls, ",")
		callsMu.Unlock()
		if err := json.Unmarshal(w.Body.Bytes(), &batch); err != nil || w.Code != http.StatusOK {
			t.Fatalf("%s: status %d, body %s, %v", tc.body, w.Code, w.Body.String(), err)
		}
		var titles []string
		for _, hit := range batch.Results {
			titles = append(titles, hit.Title)
		}
		if gotCalls != tc.path || strings.Join(titles, ",") != tc.want || batch.Failed != tc.failed || batch.TimedOut {
			t.Errorf("%s: calls %s, body %s", tc.body, gotCalls, w.Body.String())
		}
	}
}

func TestMPPreviewTitleSearchRunsAllSitesTogether(t *testing.T) {
	db, err := openDB(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var arrived sync.WaitGroup
	arrived.Add(maxEpisodeSearchSites)
	mpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		arrived.Done()
		all := make(chan struct{})
		go func() { arrived.Wait(); close(all) }()
		select {
		case <-all:
			_, _ = w.Write([]byte(`[]`))
		case <-time.After(3 * time.Second):
			http.Error(w, "sites were searched one after another", http.StatusGatewayTimeout)
		}
	}))
	defer mpSrv.Close()
	mp := newMPManager(db, time.Now)
	if err := mp.SaveConfig(context.Background(), mpConfigPatch{URL: mpSrv.URL, APIKey: "test"}); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/mp/subscribe/preview-search",
		strings.NewReader(`{"tmdbid":1,"season":1,"title":"示例","sites":[1,2,3,4,5]}`))
	req.Header.Set("X-Juhou-Action", "1")
	w := httptest.NewRecorder()
	handlerWithAll(db, time.Now, nil, nil, "", mp).ServeHTTP(w, req)
	if strings.Count(w.Body.String(), "site_id") != 5 || strings.Contains(w.Body.String(), "failed") {
		t.Fatalf("unexpected batches: %s", w.Body.String())
	}
}

func TestTitleFallbackDetailStatusAndUpdate(t *testing.T) {
	db, err := openDB(filepath.Join(t.TempDir(), "mp-detail.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	clock := func() time.Time { return time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC) }

	// Seed a Juhou drama snapshot with airing episodes
	items := []catalog.Item{
		{
			ID:            "274660",
			TMDBID:        274660,
			Title:         "不为人知的故事",
			Season:        1,
			TotalEpisodes: 21,
			Platforms:     []string{"tencent"},
			SeasonEpisodes: []catalog.Episode{
				{Number: 1, Name: "第一集", Day: "2026-11-30"},
				{Number: 2, Name: "第二集", Day: "2026-12-01"},
				{Number: 3, Name: "第三集", Day: "2026-12-02"},
				{Number: 4, Name: "第四集", Day: "2026-12-05"},
			},
			Episodes: []catalog.Episode{
				{Number: 3, Name: "第三集", Day: "2026-12-02"},
			},
		},
	}
	if err := refresh(context.Background(), db, calendarSource, func(context.Context) ([]catalog.Item, error) { return items, nil }, clock); err != nil {
		t.Fatal(err)
	}

	subState := "R"
	subRes := "4K"
	subSites := `[1]`
	var gotPutBody string
	mpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/subscribe/" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`[{
				"id": 1,
				"name": "不为人知的故事",
				"type": "电视剧",
				"tmdbid": 0,
				"season": 1,
				"total_episode": 21,
				"lack_episode": 19,
				"state": "` + subState + `",
				"resolution": "` + subRes + `",
				"sites": ` + subSites + `,
				"note": [1, 3]
			}]`))
		case r.URL.Path == "/api/v1/subscribe/" && r.Method == http.MethodPut:
			b, _ := io.ReadAll(r.Body)
			gotPutBody = string(b)
			var payload struct {
				Resolution *string `json:"resolution"`
				Sites      *[]int  `json:"sites"`
			}
			_ = json.Unmarshal(b, &payload)
			if payload.Resolution != nil {
				subRes = *payload.Resolution
			}
			if payload.Sites != nil {
				encoded, _ := json.Marshal(*payload.Sites)
				subSites = string(encoded)
			}
			_, _ = w.Write([]byte(`{"success":true,"message":"已保存规则"}`))
		case r.URL.Path == "/api/v1/subscribe/status/1" && r.Method == http.MethodPut:
			subState = r.URL.Query().Get("state")
			_, _ = w.Write([]byte(`{"success":true,"message":"状态已更新"}`))
		case r.URL.Path == "/api/v1/subscribe/files/1" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"success":true,"data":{"files":[{"title":"S01E01.mkv","path":"/tv/S01E01.mkv","size":1048576,"episode":"E01"}]}}`))
		case r.URL.Path == "/api/v1/download/":
			_, _ = w.Write([]byte(`[]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mpSrv.Close()

	mp := newMPManager(db, clock)
	if err := mp.SaveConfig(context.Background(), mpConfigPatch{URL: mpSrv.URL, APIKey: "secret"}); err != nil {
		t.Fatal(err)
	}
	if err := mp.SyncNow(context.Background()); err != nil {
		t.Fatal(err)
	}

	h := handlerWithAll(db, clock, nil, newPosterCache("", nil), "", mp)

	// Calendar / should reconcile tmdbid=0 subscription by title+season and show 缺 1 集 (E02 aired on 12-01, only [1,3] in note)
	wCal := httptest.NewRecorder()
	h.ServeHTTP(wCal, httptest.NewRequest(http.MethodGet, "/?date=2026-12-02", nil))
	if wCal.Code != 200 || !strings.Contains(wCal.Body.String(), "缺 1 集") {
		t.Fatalf("expected title+season fallback badge 缺 1 集 on /, got code=%d", wCal.Code)
	}

	// Detail API returns reconciled episodes + TMDB ID cleanly
	wDet := httptest.NewRecorder()
	h.ServeHTTP(wDet, httptest.NewRequest(http.MethodGet, "/api/mp/subscribe/detail?id=1", nil))
	if wDet.Code != 200 {
		t.Fatalf("detail failed: %d %s", wDet.Code, wDet.Body.String())
	}
	var det struct {
		OK        bool              `json:"ok"`
		TMDBID    int64             `json:"tmdb_id"`
		AiredLack int               `json:"aired_lack"`
		Episodes  []mpDetailEpisode `json:"episodes"`
	}
	if err := json.Unmarshal(wDet.Body.Bytes(), &det); err != nil {
		t.Fatalf("decode detail: %v", err)
	}
	if !det.OK || det.TMDBID != 274660 || det.AiredLack != 1 || len(det.Episodes) != 21 {
		t.Fatalf("unexpected detail payload: %+v", det)
	}
	if !det.Episodes[1].Aired || det.Episodes[1].Downloaded {
		t.Fatalf("expected E02 aired=true downloaded=false, got %+v", det.Episodes[1])
	}

	// Status toggle
	reqStatus := httptest.NewRequest(http.MethodPost, "/api/mp/subscribe/status", strings.NewReader(`{"id":1,"state":"S"}`))
	reqStatus.Header.Set("X-Juhou-Action", "1")
	wStatus := httptest.NewRecorder()
	h.ServeHTTP(wStatus, reqStatus)
	if wStatus.Code != 200 || !strings.Contains(wStatus.Body.String(), `"state_label":"已暂停"`) {
		t.Fatalf("status toggle failed: %d %s", wStatus.Code, wStatus.Body.String())
	}

	// Update rule (with sites)
	reqUpd := httptest.NewRequest(http.MethodPost, "/api/mp/subscribe/update", strings.NewReader(`{"id":1,"resolution":"1080p","sites":[1,3]}`))
	reqUpd.Header.Set("X-Juhou-Action", "1")
	wUpd := httptest.NewRecorder()
	h.ServeHTTP(wUpd, reqUpd)
	if wUpd.Code != 200 || !strings.Contains(wUpd.Body.String(), `"resolution":"1080p"`) || !strings.Contains(wUpd.Body.String(), `"sites":["1","3"]`) {
		t.Fatalf("update failed: %d %s", wUpd.Code, wUpd.Body.String())
	}
	if !strings.Contains(gotPutBody, `"sites":[1,3]`) {
		t.Fatalf("expected PUT body to include sites [1,3], got %s", gotPutBody)
	}

	// Clear sites back to system default
	reqClearSites := httptest.NewRequest(http.MethodPost, "/api/mp/subscribe/update", strings.NewReader(`{"id":1,"sites":[]}`))
	reqClearSites.Header.Set("X-Juhou-Action", "1")
	wClearSites := httptest.NewRecorder()
	h.ServeHTTP(wClearSites, reqClearSites)
	if wClearSites.Code != 200 || !strings.Contains(gotPutBody, `"sites":[]`) {
		t.Fatalf("clear sites failed: code=%d putBody=%s resp=%s", wClearSites.Code, gotPutBody, wClearSites.Body.String())
	}
}

func TestMPEpisodeSearchAndDownloadHandlers(t *testing.T) {
	db, err := openDB(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	var downloadCalled bool
	var deleteCalled bool
	var events []string
	var gotSearchQuery string
	var gotDeleteQuery string
	var gotDownloadBody map[string]json.RawMessage
	mpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/subscribe/":
			_, _ = w.Write([]byte(`{"success":true,"data":[{"id":1,"name":"不为人知的故事","type":"电视剧","media_source":"themoviedb","media_id":"292044","season":1,"save_path":"/media/tv","completed_episode":12,"total_episode":21,"lack_episode":9,"state":"R"}]}`))
		case r.URL.Path == "/api/v1/site/":
			_, _ = w.Write([]byte(`{"success":true,"data":[{"id":3,"name":"天空","is_active":true,"pri":1},{"id":1,"name":"憨憨","is_active":true,"pri":2}]}`))
		case r.URL.Path == "/api/v1/history/transfer" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"success":true,"data":{"total":1,"list":[{"id":88,"title":"不为人知的故事","seasons":"S01","episodes":"E12","status":true,"dest":"/media/E12.mkv","src":"/dl/E12.mkv","mode":"link","media_id":"292044","media_source":"themoviedb"}]}}`))
		case r.URL.Path == "/api/v1/history/transfer" && r.Method == http.MethodDelete:
			deleteCalled = true
			gotDeleteQuery = r.URL.RawQuery
			events = append(events, "delete")
			_, _ = w.Write([]byte(`{"success":true,"message":"已删除"}`))
		case r.URL.Path == "/api/v1/download/":
			downloadCalled = true
			events = append(events, "download")
			_ = json.NewDecoder(r.Body).Decode(&gotDownloadBody)
			_, _ = w.Write([]byte(`{"success":true,"message":"已添加单集下载"}`))
		case r.URL.Path == "/api/v1/search/media/292044":
			gotSearchQuery = r.URL.RawQuery
			_, _ = w.Write([]byte(`{"success":true,"data":[{"meta_info":{"org_string":"The Story Untold S01 E12 2160p","begin_season":1,"begin_episode":12,"season_episode":"S01 E12","episode_list":[12],"resource_pix":"2160p"},"media_info":{"media_source":"themoviedb","media_id":"292044","title":"不为人知的故事"},"torrent_info":{"site_name":"天空","site_cookie":"secret-cookie","title":"The.Story.Untold.S01E12.2160p","size":5315022029,"seeders":12,"downloadvolumefactor":0,"volume_factor":"免费"}}]}`))
		default:
			_, _ = w.Write([]byte(`{"success":true,"data":[]}`))
		}
	}))
	defer mpSrv.Close()

	clock := func() time.Time { return time.Date(2026, 12, 2, 14, 30, 0, 0, time.UTC) }
	mp := newMPManager(db, clock)
	if err := mp.SaveConfig(context.Background(), mpConfigPatch{URL: mpSrv.URL, APIKey: "k"}); err != nil {
		t.Fatal(err)
	}
	if err := mp.SyncNow(context.Background()); err != nil {
		t.Fatal(err)
	}
	h := handlerWithAll(db, clock, nil, newPosterCache("", nil), "", mp)

	// Sites list endpoint
	wSites := httptest.NewRecorder()
	h.ServeHTTP(wSites, httptest.NewRequest(http.MethodGet, "/api/mp/sites", nil))
	if wSites.Code != http.StatusOK || !strings.Contains(wSites.Body.String(), `"name":"天空"`) {
		t.Fatalf("sites failed: %d %s", wSites.Code, wSites.Body.String())
	}

	// Episode transfer history endpoint
	wHist := httptest.NewRecorder()
	h.ServeHTTP(wHist, httptest.NewRequest(http.MethodGet, "/api/mp/episode/history?sub_id=1&season=1&episode=12", nil))
	if wHist.Code != http.StatusOK || !strings.Contains(wHist.Body.String(), `"id":88`) {
		t.Fatalf("history failed: %d %s", wHist.Code, wHist.Body.String())
	}

	// Standalone clear-history endpoint (must keep deletesrc=false)
	reqClr := httptest.NewRequest(http.MethodPost, "/api/mp/episode/clear-history", strings.NewReader(`{"sub_id":1,"season":1,"episode":12,"delete_dest":false}`))
	reqClr.Header.Set("X-Juhou-Action", "1")
	wClr := httptest.NewRecorder()
	h.ServeHTTP(wClr, reqClr)
	if wClr.Code != http.StatusOK || !deleteCalled || !strings.Contains(gotDeleteQuery, "deletesrc=false") {
		t.Fatalf("clear-history failed: code=%d deleted=%v query=%s body=%s", wClr.Code, deleteCalled, gotDeleteQuery, wClr.Body.String())
	}
	deleteCalled = false
	events = nil

	// Requires X-Juhou-Action header
	wNoHdr := httptest.NewRecorder()
	h.ServeHTTP(wNoHdr, httptest.NewRequest(http.MethodPost, "/api/mp/episode/search", strings.NewReader(`{"sub_id":1,"episode":12}`)))
	if wNoHdr.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without action header, got %d", wNoHdr.Code)
	}

	reqSearch := httptest.NewRequest(http.MethodPost, "/api/mp/episode/search", strings.NewReader(`{"sub_id":1,"episode":12,"sites":[3]}`))
	reqSearch.Header.Set("X-Juhou-Action", "1")
	wSearch := httptest.NewRecorder()
	h.ServeHTTP(wSearch, reqSearch)
	if wSearch.Code != http.StatusOK || !strings.Contains(gotSearchQuery, "sites=3") {
		t.Fatalf("search failed: %d query=%s body=%s", wSearch.Code, gotSearchQuery, wSearch.Body.String())
	}
	if strings.Contains(wSearch.Body.String(), "secret-cookie") {
		t.Fatalf("episode search leaked secret-cookie: %s", wSearch.Body.String())
	}
	var searchResp struct {
		OK       bool                          `json:"ok"`
		Token    string                        `json:"token"`
		SavePath string                        `json:"save_path"`
		Total    int                           `json:"total"`
		Results  []moviepilot.TorrentSearchHit `json:"results"`
	}
	if err := json.Unmarshal(wSearch.Body.Bytes(), &searchResp); err != nil {
		t.Fatal(err)
	}
	if !searchResp.OK || searchResp.Token == "" || searchResp.Total != 1 || searchResp.SavePath != "/media/tv" {
		t.Fatalf("unexpected search response: %+v", searchResp)
	}

	// Reject invalid token
	reqBadDL := httptest.NewRequest(http.MethodPost, "/api/mp/episode/download", strings.NewReader(`{"token":"nope","index":0}`))
	reqBadDL.Header.Set("X-Juhou-Action", "1")
	wBadDL := httptest.NewRecorder()
	h.ServeHTTP(wBadDL, reqBadDL)
	if wBadDL.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for invalid token, got %d", wBadDL.Code)
	}

	// Valid download with clear_history=true deletes history BEFORE download while keeping deletesrc=false
	reqDL := httptest.NewRequest(http.MethodPost, "/api/mp/episode/download", strings.NewReader(`{"token":"`+searchResp.Token+`","index":0,"clear_history":true,"delete_dest":false}`))
	reqDL.Header.Set("X-Juhou-Action", "1")
	wDL := httptest.NewRecorder()
	h.ServeHTTP(wDL, reqDL)
	if wDL.Code != http.StatusOK || !downloadCalled || !deleteCalled || strings.Join(events, ",") != "delete,download" || !strings.Contains(wDL.Body.String(), `"cleared":1`) {
		t.Fatalf("episode download failed: code=%d dl=%v del=%v events=%v body=%s", wDL.Code, downloadCalled, deleteCalled, events, wDL.Body.String())
	}
	if !strings.Contains(gotDeleteQuery, "deletesrc=false") {
		t.Fatalf("expected deletesrc=false during download clear_history, got %s", gotDeleteQuery)
	}
	if !strings.Contains(string(gotDownloadBody["torrent_in"]), "secret-cookie") || !strings.Contains(string(gotDownloadBody["media_in"]), "292044") {
		t.Fatalf("expected cached raw torrent_in + media_in forwarded, got %+v", gotDownloadBody)
	}
}

func TestPosterBadgeMinimalistAndDoubanFallback(t *testing.T) {
	db, err := openDB(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	clock := func() time.Time { return time.Date(2026, 12, 2, 15, 0, 0, 0, time.UTC) }
	mpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/subscribe/":
			_, _ = w.Write([]byte(`{"success":true,"data":[
				{"id":10,"name":"豆瓣补全剧","type":"电视剧","media_source":"themoviedb","media_id":"80001","season":1,"completed_episode":1,"total_episode":1,"lack_episode":0,"state":"R"},
				{"id":11,"name":"未知总集新剧","type":"电视剧","media_source":"themoviedb","media_id":"80002","season":1,"completed_episode":1,"total_episode":1,"lack_episode":0,"state":"R"}
			]}`))
		case r.URL.Path == "/api/v1/media/search":
			qTitle := r.URL.Query().Get("title")
			if qTitle == "豆瓣补全剧" {
				_, _ = w.Write([]byte(`{"success":true,"data":[{"media_source":"douban","type":"电视剧","title":"豆瓣补全剧","douban_id":"55501"}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"success":true,"data":[]}`))
		case r.URL.Path == "/api/v1/douban/55501":
			_, _ = w.Write([]byte(`{"success":true,"data":{"title":"豆瓣补全剧","type":"电视剧","seasons":{"1":[1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16,17,18,19,20,21,22,23,24,25,26,27,28,29,30,31,32,33,34,35,36,37,38,39,40]}}}`))
		default:
			_, _ = w.Write([]byte(`{"success":true,"data":[]}`))
		}
	}))
	defer mpSrv.Close()

	mp := newMPManager(db, clock)
	if err := mp.SaveConfig(context.Background(), mpConfigPatch{URL: mpSrv.URL, APIKey: "k"}); err != nil {
		t.Fatal(err)
	}
	if err := mp.SyncNow(context.Background()); err != nil {
		t.Fatal(err)
	}
	h := handlerWithAll(db, clock, nil, newPosterCache("", nil), "", mp)

	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/?view=following", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("following view failed: %d", w.Code)
	}
	body := w.Body.String()
	if !strings.Contains(body, "1 / 40") {
		t.Fatalf("expected Douban-resolved badge 1 / 40 in body, got: %s", body)
	}
	if !strings.Contains(body, "已下 1 集") {
		t.Fatalf("expected fallback badge 已下 1 集 when total <= 1, got: %s", body)
	}
	if strings.Contains(body, "1 / 1") {
		t.Fatalf("must not render misleading 1 / 1 when total <= 1")
	}

	// Detail API should expose douban_total_ep=40 and effective_total_ep=40
	wDet := httptest.NewRecorder()
	h.ServeHTTP(wDet, httptest.NewRequest(http.MethodGet, "/api/mp/subscribe/detail?id=10", nil))
	if wDet.Code != http.StatusOK || !strings.Contains(wDet.Body.String(), `"douban_total_ep":40`) || !strings.Contains(wDet.Body.String(), `"effective_total_ep":40`) {
		t.Fatalf("expected douban_total_ep=40 in detail API, got %d %s", wDet.Code, wDet.Body.String())
	}
}

func TestBuildMPSubscriptionDetailLongRunningAnime(t *testing.T) {
	clock := func() time.Time { return time.Date(2026, 12, 2, 15, 0, 0, 0, time.UTC) }
	mp := newMPManager(nil, clock)
	em := newEmbyManager(nil, clock)

	notes := make([]int, 0, 1119)
	for ep := 1; ep <= 1120; ep++ {
		if ep == 1118 {
			continue
		}
		notes = append(notes, ep)
	}
	sub := moviepilot.Subscription{
		ID:           77,
		Name:         "海贼王",
		Type:         "电视剧",
		Season:       1,
		TotalEpisode: 1150,
		LackEpisode:  31,
		StartEpisode: 1,
		Note:         notes,
		State:        "R",
	}

	detail := buildMPSubscriptionDetail(context.Background(), mp, em, mpViewState{
		Configured: true,
		Status:     "ok",
		Subs:       []moviepilot.Subscription{sub},
	}, sub)

	eps, ok := detail["episodes"].([]mpDetailEpisode)
	if !ok {
		t.Fatalf("expected []mpDetailEpisode, got %T", detail["episodes"])
	}
	if len(eps) != 1150 {
		t.Fatalf("expected 1150 episodes, got %d", len(eps))
	}
	if eps[1117].Number != 1118 || eps[1117].Downloaded {
		t.Fatalf("expected ep 1118 not downloaded, got %+v", eps[1117])
	}
	if eps[1119].Number != 1120 || !eps[1119].Downloaded {
		t.Fatalf("expected ep 1120 downloaded, got %+v", eps[1119])
	}
}

func TestMissingEpisodeDetectionRules(t *testing.T) {
	todayKey := "2026-12-03"
	seasonEps := []catalog.Episode{
		{Number: 1, Day: "2026-11-28"},
		{Number: 2, Day: "2026-11-28"},
		{Number: 3, Day: "2026-11-29"},
		{Number: 4, Day: "2026-11-29"},
		{Number: 5, Day: "2026-11-30"},
		{Number: 6, Day: "2026-11-30"},
		{Number: 7, Day: "2026-12-01"},
		{Number: 8, Day: "2026-12-01"},
		{Number: 9, Day: "2026-12-02"},
		{Number: 10, Day: "2026-12-02"},
		{Number: 11, Day: "2026-12-03"}, // scheduled today, not yet missing
		{Number: 12, Day: "2026-12-03"}, // scheduled today, not yet missing
	}

	// 1. All episodes before today downloaded; today's E11-E12 pending -> NOT missing.
	c1 := card{Item: catalog.Item{Season: 1, SeasonEpisodes: seasonEps}, AiredMaxEp: 12}
	annotateCardWithMP(&c1, moviepilot.Subscription{
		ID: 1, TotalEpisode: 30, LackEpisode: 20, Note: []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10},
	}, todayKey)
	if c1.MPAiredLack != 0 {
		t.Fatalf("today's pending episodes must not be marked missing, got MPAiredLack=%d", c1.MPAiredLack)
	}

	// 2. Updated to E12, but E10 is missing (mid-season gap, even without TMDB dates) -> missing 1.
	c2 := card{Item: catalog.Item{Season: 1}}
	annotateCardWithMP(&c2, moviepilot.Subscription{
		ID: 2, TotalEpisode: 30, LackEpisode: 19, Note: []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 11, 12},
	}, todayKey)
	if c2.MPAiredLack != 1 {
		t.Fatalf("mid-season gap (E10 missing up to E12) should report 1, got %d", c2.MPAiredLack)
	}

	// 3. Yesterday's E09-E10 missed while today's E11-E12 pending -> missing 2 (not 4).
	c3 := card{Item: catalog.Item{Season: 1, SeasonEpisodes: seasonEps}, AiredMaxEp: 12}
	annotateCardWithMP(&c3, moviepilot.Subscription{
		ID: 3, TotalEpisode: 30, LackEpisode: 22, Note: []int{1, 2, 3, 4, 5, 6, 7, 8},
	}, todayKey)
	if c3.MPAiredLack != 2 {
		t.Fatalf("expected only yesterday's E09-E10 missing (2), got %d", c3.MPAiredLack)
	}

	// 4. Mid-series subscription where note only tracks 90..95 and earlier 1..89 were already completed -> NOT missing.
	c4 := card{Item: catalog.Item{Season: 1}}
	annotateCardWithMP(&c4, moviepilot.Subscription{
		ID: 4, TotalEpisode: 200, LackEpisode: 105, Note: []int{90, 91, 92, 93, 94, 95},
	}, todayKey)
	if c4.MPAiredLack != 0 {
		t.Fatalf("pre-existing episodes before note start must not be marked missing, got %d", c4.MPAiredLack)
	}
}
