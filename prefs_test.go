package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

func TestUserPrefsFollowHideClearAndCSRFHeader(t *testing.T) {
	db, err := openDB(filepath.Join(t.TempDir(), "prefs.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	clock := func() time.Time { return time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC) }
	h := prefsHandler(db, clock)

	// Missing X-Juhou-Action header must be rejected.
	noHdr := httptest.NewRecorder()
	h.ServeHTTP(noHdr, httptest.NewRequest(http.MethodPost, "/prefs", bytes.NewBufferString(`{"key":"tmdb-tv:1","state":"follow","title":"测试剧"}`)))
	if noHdr.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without action header, got %d", noHdr.Code)
	}

	post := func(payload string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/prefs", bytes.NewBufferString(payload))
		req.Header.Set("X-Juhou-Action", "1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}

	w := post(`{"key":"tmdb-tv:10","state":"follow","title":"镀金时代"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("follow failed: %d %s", w.Code, w.Body.String())
	}
	w = post(`{"key":"tmdb-tv:20","state":"hide","title":"日播剧"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("hide failed: %d %s", w.Code, w.Body.String())
	}

	var res struct {
		Follows []string     `json:"follows"`
		Hidden  []hiddenWork `json:"hidden"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || len(res.Follows) != 1 || res.Follows[0] != "tmdb-tv:10" || len(res.Hidden) != 1 || res.Hidden[0].Key != "tmdb-tv:20" {
		t.Fatalf("unexpected prefs response: %+v (%v)", res, err)
	}

	w = post(`{"key":"tmdb-tv:20","state":"clear"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("clear failed: %d", w.Code)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || len(res.Hidden) != 0 || len(res.Follows) != 1 {
		t.Fatalf("clear did not remove hidden item: %+v", res)
	}

	// Progress tracking auto-follows and persists watched_ep.
	w = post(`{"key":"tmdb-tv:30","state":"progress","title":"新剧进度","watched_ep":5}`)
	if w.Code != http.StatusOK {
		t.Fatalf("progress failed: %d %s", w.Code, w.Body.String())
	}
	var progRes struct {
		Follows []string       `json:"follows"`
		Watched map[string]int `json:"watched"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &progRes); err != nil || progRes.Watched["tmdb-tv:30"] != 5 || len(progRes.Follows) != 2 {
		t.Fatalf("unexpected progress payload: %+v (%v)", progRes, err)
	}
	// Re-affirming follow keeps existing watched_ep.
	w = post(`{"key":"tmdb-tv:30","state":"follow","title":"新剧进度"}`)
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &progRes) != nil || progRes.Watched["tmdb-tv:30"] != 5 {
		t.Fatalf("follow overwrote watched_ep: %+v", progRes)
	}
	if bad := post(`{"key":"tmdb-tv:30","state":"progress","watched_ep":-1}`); bad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for negative watched_ep, got %d", bad.Code)
	}
}
