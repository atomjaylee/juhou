package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
	"github.com/atomjaylee/juhou/internal/emby"
	"github.com/atomjaylee/juhou/internal/moviepilot"
)

func TestMPAuditAndFixWorkflow(t *testing.T) {
	db, err := openDB(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	deletedHistoryIDs := []string{}
	searchedSubIDs := []string{}

	mpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/history/transfer":
			// Return a fake transfer history record for E02 of "三体" (tmdb 1001) -> triggers mp_mismatch
			title := r.URL.Query().Get("title")
			if strings.Contains(title, "三体") {
				_, _ = w.Write([]byte(`{"data":{"list":[{"id":77,"tmdbid":1001,"title":"三体","seasons":"S01","episodes":"E02","dest":"/media/tv/三体/S01E02.mkv","date":"2026-12-08 20:00:00"}]}}`))
				return
			}
			_, _ = w.Write([]byte(`{"data":{"list":[]}}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/history/transfer":
			if r.URL.Query().Get("deletesrc") != "false" || r.URL.Query().Get("deletedest") != "false" {
				t.Errorf("unexpected delete flags: %s", r.URL.RawQuery)
			}
			deletedHistoryIDs = append(deletedHistoryIDs, "77")
			_, _ = w.Write([]byte(`{"success":true}`))
		case (r.Method == http.MethodPost || r.Method == http.MethodGet) && strings.HasPrefix(r.URL.Path, "/api/v1/subscribe/search/"):
			searchedSubIDs = append(searchedSubIDs, strings.TrimPrefix(r.URL.Path, "/api/v1/subscribe/search/"))
			_, _ = w.Write([]byte(`{"success":true,"message":"已触发补搜"}`))
		default:
			_, _ = w.Write([]byte(`{"success":true}`))
		}
	}))
	defer mpSrv.Close()

	clock := func() time.Time { return time.Date(2026, 12, 9, 12, 0, 0, 0, catalog.Beijing) }

	// Seed calendar snapshot:
	// - "三体" S1 has E01, E02, E03 aired (E02 has MP transfer history -> mp_mismatch; E03 has none -> aired_missing)
	// - "三体" S2 is also airing -> triggers new_season since MP only subscribes to S1!
	items := []catalog.Item{
		{
			ID:     "tmdb-1001-s1",
			Title:  "三体",
			TMDBID: 1001,
			Season: 1,
			SeasonEpisodes: []catalog.Episode{
				{Number: 1, Day: "2026-12-07"},
				{Number: 2, Day: "2026-12-08"},
				{Number: 3, Day: "2026-12-09"},
			},
		},
		{
			ID:     "tmdb-1001-s2",
			Title:  "三体",
			TMDBID: 1001,
			Season: 2,
			SeasonEpisodes: []catalog.Episode{
				{Number: 1, Day: "2026-12-09"},
			},
		},
	}
	payloadBytes, _ := json.Marshal(items)
	_, err = db.Exec(`INSERT INTO source_snapshot (id, last_success, payload, failed) VALUES (?, ?, ?, 0)`,
		calendarSource.id, clock().UTC().Format(time.RFC3339), string(payloadBytes))
	if err != nil {
		t.Fatal(err)
	}

	mp := newMPManager(db, clock)
	if err := mp.SaveConfig(context.Background(), mpConfigPatch{URL: mpSrv.URL, APIKey: "mp-key"}); err != nil {
		t.Fatal(err)
	}
	mp.mu.Lock()
	mp.subs = []moviepilot.Subscription{
		{ID: 10, Name: "三体", Type: "电视剧", TMDBID: 1001, Season: 1, TotalEpisode: 3, LackEpisode: 1, State: "R"},
	}
	mp.status = "ok"
	mp.mu.Unlock()

	em := newEmbyManager(db, clock)
	if err := em.SaveConfig(context.Background(), embyConfigPatch{URL: "http://127.0.0.1:8096", APIKey: "em-key"}); err != nil {
		t.Fatal(err)
	}
	em.mu.Lock()
	em.items = []emby.MediaItem{
		{ID: "series-1", Name: "三体", Type: "Series", TMDBID: 1001},
	}
	em.episodesBySeries = map[string][]emby.EpisodeInfo{
		"series-1": {
			{ID: "ep-1", SeriesID: "series-1", Season: 1, Episode: 1},
		},
	}
	em.index = buildEmbyIndexFromParts(em.items, em.episodesBySeries)
	em.status = "ok"
	em.mu.Unlock()

	h := handlerWithSettings(db, clock, refreshTasks{}, nil, "", mp, em, nil)

	// 1. Audit should detect both mp_mismatch (S1 E02) and new_season (S2)
	wAudit := httptest.NewRecorder()
	h.ServeHTTP(wAudit, httptest.NewRequest(http.MethodGet, "/api/mp/audit", nil))
	if wAudit.Code != http.StatusOK {
		t.Fatalf("audit failed: %d %s", wAudit.Code, wAudit.Body.String())
	}
	var auditResp struct {
		OK      bool           `json:"ok"`
		Summary map[string]int `json:"summary"`
		Items   []mpAuditItem  `json:"items"`
	}
	if err := json.Unmarshal(wAudit.Body.Bytes(), &auditResp); err != nil {
		t.Fatal(err)
	}
	if !auditResp.OK || auditResp.Summary["mismatch"] != 1 || auditResp.Summary["new_season"] != 1 {
		t.Fatalf("unexpected audit summary: %+v items=%+v", auditResp.Summary, auditResp.Items)
	}
	if auditResp.Items[0].Kind != "mp_mismatch" || auditResp.Items[0].MismatchCount != 1 || auditResp.Items[0].MissingCount != 1 {
		t.Fatalf("unexpected first audit item: %+v", auditResp.Items[0])
	}

	// 2. One-click clear_and_search clears history safely and triggers MP search
	reqFix := httptest.NewRequest(http.MethodPost, "/api/mp/audit/fix", strings.NewReader(`{"action":"clear_and_search","sub_id":10,"tmdbid":1001,"title":"三体","season":1,"episodes":[2]}`))
	reqFix.Header.Set("Content-Type", "application/json")
	reqFix.Header.Set("X-Juhou-Action", "1")
	wFix := httptest.NewRecorder()
	h.ServeHTTP(wFix, reqFix)
	if wFix.Code != http.StatusOK || !strings.Contains(wFix.Body.String(), `"cleared":1`) {
		t.Fatalf("audit fix failed: %d %s", wFix.Code, wFix.Body.String())
	}
	if len(deletedHistoryIDs) != 1 || len(searchedSubIDs) != 1 || searchedSubIDs[0] != "10" {
		t.Fatalf("expected history cleared and search triggered, got del=%v search=%v", deletedHistoryIDs, searchedSubIDs)
	}
}

func TestEmbyRibbonAutoConfig(t *testing.T) {
	db, err := openDB(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	clock := func() time.Time { return time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC) }
	em := newEmbyManager(db, clock)
	h := handlerWithSettings(db, clock, refreshTasks{}, nil, "", nil, em, nil)

	// Default is false
	w1 := httptest.NewRecorder()
	h.ServeHTTP(w1, httptest.NewRequest(http.MethodGet, "/api/emby/ribbons/config", nil))
	if w1.Code != http.StatusOK || !strings.Contains(w1.Body.String(), `"auto_stamp":false`) {
		t.Fatalf("expected default auto_stamp=false, got %d %s", w1.Code, w1.Body.String())
	}

	// Enable auto_stamp
	req := httptest.NewRequest(http.MethodPost, "/api/emby/ribbons/config", strings.NewReader(`{"auto_stamp":true}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Juhou-Action", "1")
	w2 := httptest.NewRecorder()
	h.ServeHTTP(w2, req)
	if w2.Code != http.StatusOK || !strings.Contains(w2.Body.String(), `"auto_stamp":true`) {
		t.Fatalf("enable auto_stamp failed: %d %s", w2.Code, w2.Body.String())
	}

	// Persisted on GET
	w3 := httptest.NewRecorder()
	h.ServeHTTP(w3, httptest.NewRequest(http.MethodGet, "/api/emby/ribbons/config", nil))
	if w3.Code != http.StatusOK || !strings.Contains(w3.Body.String(), `"auto_stamp":true`) {
		t.Fatalf("expected persisted auto_stamp=true, got %d %s", w3.Code, w3.Body.String())
	}
}
