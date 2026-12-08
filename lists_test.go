package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/atomjaylee/juhou/internal/tmdb"
)

type listsRoundTrip func(*http.Request) (*http.Response, error)

func (f listsRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestListsViewAndCollectionAPIs(t *testing.T) {
	db, err := openDB(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	clock := func() time.Time { return time.Date(2026, 4, 15, 10, 0, 0, 0, time.FixedZone("CST", 8*3600)) }
	tmdbClient := &tmdb.Client{
		Token: "test-token",
		HTTP: &http.Client{Transport: listsRoundTrip(func(r *http.Request) (*http.Response, error) {
			switch {
			case r.URL.Path == "/3/movie/438631":
				return &http.Response{
					StatusCode: 200,
					Body:       io.NopCloser(strings.NewReader(`{"id":438631,"belongs_to_collection":{"id":726871,"name":"沙丘系列","poster_path":"/dune_col.jpg","backdrop_path":"/dune_bg.jpg"}}`)),
				}, nil
			case r.URL.Path == "/3/collection/726871":
				return &http.Response{
					StatusCode: 200,
					Body: io.NopCloser(strings.NewReader(`{
						"id": 726871,
						"name": "沙丘系列",
						"overview": "科幻史诗系列",
						"poster_path": "/dune_col.jpg",
						"backdrop_path": "/dune_bg.jpg",
						"parts": [
							{"id": 693134, "title": "沙丘2", "release_date": "2024-02-27", "poster_path": "/d2.jpg", "vote_average": 8.2},
							{"id": 438631, "title": "沙丘", "release_date": "2021-09-15", "poster_path": "/d1.jpg", "vote_average": 7.8}
						]
					}`)),
				}, nil
			case r.URL.Path == "/3/movie/top_rated":
				return &http.Response{
					StatusCode: 200,
					Body: io.NopCloser(strings.NewReader(`{
						"results": [
							{"id": 278, "title": "肖申克的救赎", "release_date": "1994-09-23", "poster_path": "/shaw.jpg", "vote_average": 8.7}
						]
					}`)),
				}, nil
			default:
				return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader(`{}`))}, nil
			}
		})},
	}

	mp := newMPManager(db, clock)
	em := newEmbyManager(db, clock)
	settings := &settingsService{tmdb: tmdbClient, mp: mp, em: em}
	h := handlerWithSettings(db, clock, refreshTasks{}, nil, "", mp, em, settings)

	// 1. HTML view /?tab=movies&section=lists
	wView := httptest.NewRecorder()
	h.ServeHTTP(wView, httptest.NewRequest(http.MethodGet, "/?tab=movies&section=lists", nil))
	if wView.Code != http.StatusOK {
		t.Fatalf("lists page returned %d", wView.Code)
	}
	for _, want := range []string{"榜单与系列", "data-lists-page", "id=\"collection-modal\"", `"/js/lists.js": "/js/lists.js?v=`} {
		if !strings.Contains(wView.Body.String(), want) {
			t.Errorf("lists page missing %q", want)
		}
	}

	// 2. Single collection detail (ordered chronologically: Dune 2021 before Dune 2 2024)
	wCol := httptest.NewRecorder()
	h.ServeHTTP(wCol, httptest.NewRequest(http.MethodGet, "/api/lists/collection/726871", nil))
	if wCol.Code != http.StatusOK {
		t.Fatalf("collection detail returned %d: %s", wCol.Code, wCol.Body.String())
	}
	var colResp listCollectionResponse
	if err := json.Unmarshal(wCol.Body.Bytes(), &colResp); err != nil {
		t.Fatalf("decode collection: %v", err)
	}
	if !colResp.OK || colResp.Name != "沙丘系列" || len(colResp.Parts) != 2 || colResp.Parts[0].TMDBID != 438631 || colResp.YearRange != "2021 – 2024" {
		t.Fatalf("unexpected collection response: %+v", colResp)
	}

	// 3. Movie -> Collection banner lookup
	wRef := httptest.NewRecorder()
	h.ServeHTTP(wRef, httptest.NewRequest(http.MethodGet, "/api/movie/438631/collection", nil))
	if wRef.Code != http.StatusOK || !strings.Contains(wRef.Body.String(), `"沙丘系列"`) {
		t.Fatalf("movie collection lookup failed: %d %s", wRef.Code, wRef.Body.String())
	}

	// 4. TMDB Top Rated chart
	wChart := httptest.NewRecorder()
	h.ServeHTTP(wChart, httptest.NewRequest(http.MethodGet, "/api/lists/chart?id=tmdb_top", nil))
	if wChart.Code != http.StatusOK || !strings.Contains(wChart.Body.String(), `"肖申克的救赎"`) {
		t.Fatalf("tmdb_top chart failed: %d %s", wChart.Code, wChart.Body.String())
	}

	// 5. Verify SQLite persistence across fresh store reload
	reloaded := newListsCacheStore(db)
	col, ok := reloaded.GetCollection(726871)
	if !ok || col.Name != "沙丘系列" || len(col.Parts) != 2 {
		t.Fatalf("expected persisted collection 726871, got ok=%v col=%+v", ok, col)
	}
	cid, ok := reloaded.GetMovieColRef(438631)
	if !ok || cid != 726871 {
		t.Fatalf("expected persisted movie ref 438631->726871, got ok=%v cid=%d", ok, cid)
	}
}
