package moviepilot

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestClientAPIKeyAndBearerFallback(t *testing.T) {
	t.Run("X-API-KEY array response with flexible types", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/v1/subscribe/" {
				if r.URL.Path == "/api/v1/system/version" {
					_, _ = w.Write([]byte(`{"version":"v3.0.1"}`))
					return
				}
				http.NotFound(w, r)
				return
			}
			if got := r.Header.Get("X-API-KEY"); got != "secret-key" {
				http.Error(w, `{"detail":"Not authenticated"}`, http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`[
				{
					"id": 12,
					"name": "测试剧集",
					"year": 2026,
					"type": "电视剧",
					"tmdbid": "274660",
					"season": 2,
					"poster": "/abc123.jpg",
					"total_episode": 24,
					"lack_episode": 3,
					"state": "r",
					"best_version": 1,
					"note": "[1, 2, 3]"
				}
			]`))
		}))
		defer srv.Close()

		c, err := NewClient(Config{BaseURL: srv.URL, APIKey: "secret-key", HTTP: srv.Client()})
		if err != nil {
			t.Fatalf("NewClient error: %v", err)
		}
		res, err := c.Test(context.Background())
		if err != nil {
			t.Fatalf("Test error: %v", err)
		}
		if res.Version != "v3.0.1" || res.SubscriptionCount != 1 || res.AuthMode != "api_key" {
			t.Fatalf("unexpected TestResult: %+v", res)
		}
		subs, _, err := c.ListSubscriptions(context.Background())
		if err != nil {
			t.Fatalf("ListSubscriptions error: %v", err)
		}
		if len(subs) != 1 {
			t.Fatalf("want 1 sub, got %d", len(subs))
		}
		s := subs[0]
		if s.TMDBID != 274660 || s.Season != 2 || !s.BestVersion || s.State != "R" {
			t.Fatalf("unexpected sub fields: %+v", s)
		}
		if s.Poster != "https://image.tmdb.org/t/p/w780/abc123.jpg" {
			t.Fatalf("unexpected poster URL: %s", s.Poster)
		}
		if s.DownloadedEpisodes() != 21 || s.WorkKey() != "tmdb-tv:274660" || s.StateLabel() != "订阅中" {
			t.Fatalf("unexpected helper outputs: downloaded=%d key=%s label=%s", s.DownloadedEpisodes(), s.WorkKey(), s.StateLabel())
		}
	})

	t.Run("401 retries with Authorization Bearer token", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") == "Bearer jwt-pasted" {
				_, _ = w.Write([]byte(`{"data":[{"id":5,"name":"电影甲","type":"电影","tmdbid":9988,"best_version":"true"}]}`))
				return
			}
			http.Error(w, `{"detail":"Not authenticated"}`, http.StatusUnauthorized)
		}))
		defer srv.Close()

		c, err := NewClient(Config{BaseURL: srv.URL + "/", APIKey: "jwt-pasted", HTTP: srv.Client()})
		if err != nil {
			t.Fatalf("NewClient error: %v", err)
		}
		subs, mode, err := c.ListSubscriptions(context.Background())
		if err != nil {
			t.Fatalf("ListSubscriptions error: %v", err)
		}
		if mode != "bearer_key" || len(subs) != 1 || !subs[0].IsMovie() || subs[0].WorkKey() != "tmdb-movie:9988" {
			t.Fatalf("unexpected bearer fallback result: mode=%s subs=%+v", mode, subs)
		}
	})
}

func TestClientPasswordAuthAndReauth(t *testing.T) {
	var loginCount atomic.Int32
	var listCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/login/access-token":
			if err := r.ParseForm(); err != nil {
				http.Error(w, "bad form", http.StatusBadRequest)
				return
			}
			if r.Form.Get("username") != "admin" || r.Form.Get("password") != "pass" {
				http.Error(w, "wrong creds", http.StatusUnauthorized)
				return
			}
			n := loginCount.Add(1)
			tok := "tok-1"
			if n > 1 {
				tok = "tok-2"
			}
			_, _ = w.Write([]byte(`{"access_token":"` + tok + `"}`))
		case "/api/v1/subscribe/":
			c := listCalls.Add(1)
			auth := r.Header.Get("Authorization")
			if c == 2 && auth == "Bearer tok-1" {
				// Simulate expired token on second request
				http.Error(w, "expired", http.StatusUnauthorized)
				return
			}
			if auth != "Bearer tok-1" && auth != "Bearer tok-2" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`[]`))
		}
	}))
	defer srv.Close()

	c, err := NewClient(Config{BaseURL: srv.URL, Username: "admin", Password: "pass", HTTP: srv.Client()})
	if err != nil {
		t.Fatalf("NewClient error: %v", err)
	}
	if _, _, err := c.ListSubscriptions(context.Background()); err != nil {
		t.Fatalf("first ListSubscriptions error: %v", err)
	}
	if _, _, err := c.ListSubscriptions(context.Background()); err != nil {
		t.Fatalf("second ListSubscriptions after reauth error: %v", err)
	}
	if loginCount.Load() != 2 {
		t.Fatalf("expected 2 logins after 401 reauth, got %d", loginCount.Load())
	}
}

func TestClientMutationsAndDownloads(t *testing.T) {
	var searchMethod string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/subscribe/":
			if r.Method != http.MethodPost {
				http.Error(w, "method", http.StatusMethodNotAllowed)
				return
			}
			var req AddRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if req.TMDBID == 999 {
				_, _ = w.Write([]byte(`{"success":false,"message":"已存在相同订阅"}`))
				return
			}
			_, _ = w.Write([]byte(`{"success":true,"message":"添加成功","data":{"id":77}}`))
		case "/api/v1/subscribe/search/77":
			if r.Method == http.MethodPost {
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			searchMethod = r.Method
			_, _ = w.Write([]byte(`{"success":true,"message":"已开始搜索"}`))
		case "/api/v1/subscribe/77":
			if r.Method != http.MethodDelete {
				http.Error(w, "method", http.StatusMethodNotAllowed)
				return
			}
			_, _ = w.Write([]byte(`{"success":true}`))
		case "/api/v1/download/":
			_, _ = w.Write([]byte(`{"items":[{"hash":"abc","title":"Show S01E01","name":"测试剧集","season_episode":"S01E01","progress":"42.5%","state":"downloading","dlspeed":"12.4 MB/s"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c, err := NewClient(Config{BaseURL: srv.URL, APIKey: "k", HTTP: srv.Client()})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	season := 1
	sub, msg, err := c.AddSubscription(context.Background(), AddRequest{Name: "剧集A", Type: "电视剧", TMDBID: 123, Season: &season})
	if err != nil || sub == nil || sub.ID != 77 || msg != "添加成功" {
		t.Fatalf("AddSubscription unexpected: sub=%+v msg=%q err=%v", sub, msg, err)
	}
	if _, _, err := c.AddSubscription(context.Background(), AddRequest{Name: "重复", Type: "电影", TMDBID: 999}); err == nil {
		t.Fatal("expected error for success=false response")
	}

	sMsg, err := c.SearchSubscription(context.Background(), 77)
	if err != nil || searchMethod != http.MethodGet || sMsg != "已开始搜索" {
		t.Fatalf("SearchSubscription unexpected: method=%s msg=%q err=%v", searchMethod, sMsg, err)
	}

	if err := c.DeleteSubscription(context.Background(), 77); err != nil {
		t.Fatalf("DeleteSubscription error: %v", err)
	}

	tasks, err := c.ListDownloads(context.Background())
	if err != nil || len(tasks) != 1 || tasks[0].Progress != 42.5 || tasks[0].Dlspeed != "12.4 MB/s" {
		t.Fatalf("ListDownloads unexpected: tasks=%+v err=%v", tasks, err)
	}
}

func TestClientRichFieldsFilesStatusAndUpdate(t *testing.T) {
	var gotStatusPath string
	var gotUpdate UpdateRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/subscribe/" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`[{
				"id": 9,
				"name": "规则测试剧",
				"type": "电视剧",
				"tmdb_id": 5566,
				"mediaid": "tmdb:5566",
				"imdbid": "tt1234567",
				"include": "HQ|HDR",
				"exclude": "TC",
				"save_path": "/media/tv",
				"sites": [1, 2],
				"filter_groups": ["首选4K"],
				"total_episode": 10,
				"start_episode": 1,
				"lack_episode": 2,
				"state": "R"
			}]`))
		case r.URL.Path == "/api/v1/subscribe/" && r.Method == http.MethodPut:
			if err := json.NewDecoder(r.Body).Decode(&gotUpdate); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{"success":true,"message":"规则已更新"}`))
		case r.URL.Path == "/api/v1/subscribe/files/9" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"success":true,"data":{"files":[{"title":"E01.mkv","path":"/media/tv/S01E01.mkv","size":2147483648,"episode":"S01E01","date":"2026-12-01"}],"history":[{"id":4,"title":"规则测试剧","torrent_name":"Show.S01E01.2160p","down_date":"2026-12-01","status":"downloaded"}]}}`))
		case r.URL.Path == "/api/v1/subscribe/status/9" && r.Method == http.MethodPut:
			gotStatusPath = r.URL.RequestURI()
			_, _ = w.Write([]byte(`{"success":true,"message":"已暂停"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c, err := NewClient(Config{BaseURL: srv.URL, APIKey: "k", HTTP: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	subs, _, err := c.ListSubscriptions(context.Background())
	if err != nil || len(subs) != 1 {
		t.Fatalf("ListSubscriptions: %+v %v", subs, err)
	}
	s := subs[0]
	if s.TMDBID != 5566 || s.IMDBID != "tt1234567" || s.Include != "HQ|HDR" || s.Exclude != "TC" || s.SavePath != "/media/tv" || len(s.Sites) != 2 || len(s.FilterGroups) != 1 {
		t.Fatalf("rich fields mismatch: %+v", s)
	}

	filesRes, err := c.GetSubscriptionFiles(context.Background(), 9)
	if err != nil || len(filesRes.Files) != 1 || len(filesRes.History) != 1 || filesRes.Files[0].Size != 2147483648 {
		t.Fatalf("GetSubscriptionFiles unexpected: %+v err=%v", filesRes, err)
	}

	// Test real MP v3 episodes-map shape + media_source/media_id extraction
	srvV3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/subscribe/":
			_, _ = w.Write([]byte(`{"success":true,"data":[{"id":1,"name":"不为人知的故事","type":"电视剧","media_source":"themoviedb","media_id":"292044","season":1,"completed_episode":12,"total_episode":21,"lack_episode":9,"state":"R"}]}`))
		case "/api/v1/subscribe/files/1":
			_, _ = w.Write([]byte(`{"success":true,"data":{"episodes":{"1":{"title":"雨夜初遇","download":[{"torrent_title":"Story.S01E01-E08.2160p","site_name":"天空","downloader":"下载器1"}],"library":[{"storage":"local","file_path":"/mnt/hdd/media/S01E01.mkv"},{"storage":"emby","server":"Lensung","server_type":"emby"}]},"2":{"title":"暗生情愫","download":[{"torrent_title":"Story.S01E01-E08.2160p","site_name":"天空","downloader":"下载器1"}],"library":[{"storage":"local","file_path":"/mnt/hdd/media/S01E02.mkv"}]}}}}`))
		}
	}))
	defer srvV3.Close()
	c3, _ := NewClient(Config{BaseURL: srvV3.URL, APIKey: "k", HTTP: srvV3.Client()})
	subs3, _, err := c3.ListSubscriptions(context.Background())
	if err != nil || len(subs3) != 1 || subs3[0].TMDBID != 292044 || subs3[0].DownloadedEpisodes() != 12 {
		t.Fatalf("v3 media_source/media_id unexpected: %+v err=%v", subs3, err)
	}
	f3, err := c3.GetSubscriptionFiles(context.Background(), 1)
	if err != nil || len(f3.Files) != 2 || len(f3.History) != 1 || f3.Files[0].Episode != "E01" || f3.Files[0].Date != "Emby · Lensung" {
		t.Fatalf("v3 episodes-map files unexpected: %+v err=%v", f3, err)
	}

	msg, err := c.UpdateSubscriptionStatus(context.Background(), 9, "S")
	if err != nil || gotStatusPath != "/api/v1/subscribe/status/9?state=S" || msg != "已暂停" {
		t.Fatalf("UpdateSubscriptionStatus unexpected: path=%s msg=%s err=%v", gotStatusPath, msg, err)
	}

	best := 1
	resStr := "4K"
	uMsg, err := c.UpdateSubscription(context.Background(), UpdateRequest{ID: 9, BestVersion: &best, Resolution: &resStr})
	if err != nil || gotUpdate.ID != 9 || gotUpdate.Resolution == nil || *gotUpdate.Resolution != "4K" || uMsg != "规则已更新" {
		t.Fatalf("UpdateSubscription unexpected: req=%+v msg=%s err=%v", gotUpdate, uMsg, err)
	}
}

func TestSearchEpisodeTorrentsFiltersAndRanks(t *testing.T) {
	var gotPath, gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotQuery = r.URL.RawQuery
		_, _ = w.Write([]byte(`{
			"success": true,
			"data": [
				{
					"meta_info": {"org_string": "Show S01 E01-E04 2160p", "begin_season": 1, "begin_episode": 1, "end_episode": 4, "season_episode": "S01 E01-E04", "episode_list": [1,2,3,4], "resource_pix": "2160p"},
					"media_info": {"media_source": "themoviedb", "media_id": "292044"},
					"torrent_info": {"site_name": "SiteA", "site_cookie": "secret-cookie", "title": "Show.S01E01-E04.2160p", "size": 9000000000, "seeders": 50}
				},
				{
					"meta_info": {"org_string": "Show S01 E01-E12 2160p", "begin_season": 1, "begin_episode": 1, "end_episode": 12, "season_episode": "S01 E01-E12", "episode_list": [1,2,3,4,5,6,7,8,9,10,11,12], "resource_pix": "2160p"},
					"media_info": {"media_source": "themoviedb", "media_id": "292044"},
					"torrent_info": {"site_name": "SiteB", "site_cookie": "secret-cookie", "title": "Show.S01E01-E12.2160p", "size": 12000000000, "seeders": 40, "downloadvolumefactor": 1}
				},
				{
					"meta_info": {"org_string": "Show S01 E12 2160p", "subtitle": "第12集 4K", "begin_season": 1, "begin_episode": 12, "season_episode": "S01 E12", "episode_list": [12], "resource_pix": "2160p", "resource_type": "WEB-DL", "resource_effect": "HDR", "video_encode": "H265", "edition": "WEB-DL"},
					"media_info": {"media_source": "themoviedb", "media_id": "292044"},
					"torrent_info": {"site_name": "SiteC", "site_cookie": "secret-cookie", "title": "Show.S01E12.2160p.WEB-DL", "size": 4200000000, "seeders": 8, "downloadvolumefactor": 0, "volume_factor": "免费"}
				}
			]
		}`))
	}))
	defer srv.Close()

	c, err := NewClient(Config{BaseURL: srv.URL, APIKey: "k", HTTP: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	hits, err := c.SearchEpisodeTorrents(context.Background(), "themoviedb", "292044", 1, 12, []int{3})
	if err != nil {
		t.Fatalf("SearchEpisodeTorrents error: %v", err)
	}
	if gotPath != "/api/v1/search/media/292044" || !strings.Contains(gotQuery, "episode=12") || !strings.Contains(gotQuery, "season=1") || !strings.Contains(gotQuery, "sites=3") {
		t.Fatalf("unexpected request: path=%s query=%s", gotPath, gotQuery)
	}
	if len(hits) != 2 {
		t.Fatalf("expected 2 matching hits (filtering out E01-E04), got %d: %+v", len(hits), hits)
	}
	if !hits[0].ExactEpisode || hits[0].SiteName != "SiteC" || !hits[0].Free || hits[0].ResourceType != "WEB-DL" || hits[0].ResourceEffect != "HDR" || hits[0].VideoEncode != "H265" {
		t.Fatalf("expected exact E12 free hit with quality metadata first, got %+v", hits[0])
	}
	if hits[1].ExactEpisode || hits[1].Free {
		t.Fatalf("expected pack hit second with Free=false, got %+v", hits[1])
	}
	encoded, err := json.Marshal(hits)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "secret-cookie") {
		t.Fatalf("sanitized JSON leaked raw torrent secret: %s", string(encoded))
	}
}

func TestAddTorrentDownload(t *testing.T) {
	var primaryCalled, fallbackCalled bool
	var gotBody map[string]json.RawMessage

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/download/":
			primaryCalled = true
			_ = json.NewDecoder(r.Body).Decode(&gotBody)
			_, _ = w.Write([]byte(`{"success":true,"message":"已添加下载"}`))
		case "/api/v1/download/add":
			fallbackCalled = true
			_, _ = w.Write([]byte(`{"success":true,"message":"已通过add添加"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c, _ := NewClient(Config{BaseURL: srv.URL, APIKey: "k", HTTP: srv.Client()})
	msg, err := c.AddTorrentDownload(
		context.Background(),
		json.RawMessage(`{"media_source":"themoviedb","media_id":"292044"}`),
		json.RawMessage(`{"title":"Show.S01E12.2160p"}`),
		"themoviedb",
		"292044",
		"/media/tv",
	)
	if err != nil || !primaryCalled || fallbackCalled || msg != "已添加下载" {
		t.Fatalf("primary download unexpected: msg=%s primary=%v fallback=%v err=%v", msg, primaryCalled, fallbackCalled, err)
	}
	if string(gotBody["save_path"]) != `"/media/tv"` {
		t.Fatalf("expected save_path in body, got %s", string(gotBody["save_path"]))
	}

	primaryCalled = false
	msg2, err := c.AddTorrentDownload(
		context.Background(),
		nil,
		json.RawMessage(`{"title":"Show.S01E12.2160p"}`),
		"themoviedb",
		"292044",
		"",
	)
	if err != nil || primaryCalled || !fallbackCalled || msg2 != "已通过add添加" {
		t.Fatalf("fallback download unexpected: msg=%s primary=%v fallback=%v err=%v", msg2, primaryCalled, fallbackCalled, err)
	}
}

func TestListSitesAndTransferHistory(t *testing.T) {
	var gotDeleteQuery string
	var gotDeleteBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/site/" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"success":true,"data":[{"id":3,"name":"天空","domain":"hdsky.me","is_active":true,"pri":2},{"id":1,"name":"憨憨","domain":"hhanclub.net","is_active":true,"pri":1},{"id":9,"name":"停用站","is_active":false,"pri":0}]}`))
		case r.URL.Path == "/api/v1/history/transfer" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"success":true,"data":{"total":3,"list":[
				{"id":12,"title":"不为人知的故事","seasons":"S01","episodes":"E12","status":true,"dest":"/media/E12.mkv","src":"/dl/E12.mkv","mode":"link","media_id":"292044","media_source":"themoviedb"},
				{"id":10,"title":"不为人知的故事","seasons":"S01","episodes":"E01-E08","status":true,"dest":"/media/E01.mkv","src":"/dl/E01.mkv","mode":"link","media_id":"292044","media_source":"themoviedb"},
				{"id":15,"title":"另一部剧","seasons":"S01","episodes":"E12","status":true,"dest":"/media/other.mkv","media_id":"999999"}
			]}}`))
		case r.URL.Path == "/api/v1/history/transfer" && r.Method == http.MethodDelete:
			gotDeleteQuery = r.URL.RawQuery
			_ = json.NewDecoder(r.Body).Decode(&gotDeleteBody)
			_, _ = w.Write([]byte(`{"success":true,"message":"删除成功"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c, _ := NewClient(Config{BaseURL: srv.URL, APIKey: "k", HTTP: srv.Client()})
	sites, err := c.ListSites(context.Background())
	if err != nil || len(sites) != 2 || sites[0].Name != "憨憨" || sites[1].Name != "天空" {
		t.Fatalf("ListSites unexpected: %+v err=%v", sites, err)
	}

	recs, err := c.ListEpisodeTransferHistory(context.Background(), "themoviedb", "292044", "不为人知的故事", 1, 12)
	if err != nil || len(recs) != 1 || recs[0].ID != 12 {
		t.Fatalf("ListEpisodeTransferHistory unexpected: %+v err=%v", recs, err)
	}

	if err := c.DeleteTransferHistory(context.Background(), recs[0], true); err != nil {
		t.Fatalf("DeleteTransferHistory error: %v", err)
	}
	if !strings.Contains(gotDeleteQuery, "deletesrc=false") || !strings.Contains(gotDeleteQuery, "deletedest=true") {
		t.Fatalf("unexpected delete query (must enforce deletesrc=false): %s", gotDeleteQuery)
	}
	if int(gotDeleteBody["id"].(float64)) != 12 {
		t.Fatalf("expected history id in delete body, got %+v", gotDeleteBody)
	}
}

func TestLookupDoubanTotalEpisodes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/media/search":
			_, _ = w.Write([]byte(`{"success":true,"data":[
				{"media_source":"douban","type":"电影","title":"不为人知的故事","year":"2024","douban_id":"111111"},
				{"media_source":"douban","type":"电视剧","title":"不为人知的故事","year":"2026","douban_id":"27296651"}
			]}`))
		case r.URL.Path == "/api/v1/douban/27296651":
			_, _ = w.Write([]byte(`{"success":true,"data":{"title":"不为人知的故事","type":"电视剧","douban_id":"27296651","seasons":{"1":[1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16,17,18,19,20,21]}}}`))
		case r.URL.Path == "/api/v1/douban/36666666":
			http.NotFound(w, r)
		case r.URL.Path == "/api/v1/media/36666666":
			_, _ = w.Write([]byte(`{"success":true,"data":{"title":"新国产剧","type":"电视剧","douban_id":"36666666","number_of_episodes":40}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c, _ := NewClient(Config{BaseURL: srv.URL, APIKey: "k", HTTP: srv.Client()})
	total, did, err := c.LookupDoubanTotalEpisodes(context.Background(), "", "不为人知的故事", "2026", 1)
	if err != nil || total != 21 || did != "27296651" {
		t.Fatalf("search+detail failed: total=%d did=%s err=%v", total, did, err)
	}

	total2, did2, err := c.LookupDoubanTotalEpisodes(context.Background(), "36666666", "新国产剧", "2026", 1)
	if err != nil || total2 != 40 || did2 != "36666666" {
		t.Fatalf("direct fallback failed: total=%d did=%s err=%v", total2, did2, err)
	}
}
