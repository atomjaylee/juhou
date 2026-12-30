package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestEmbyBannerStudioRoutes(t *testing.T) {
	db, err := openDB(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	origImg := []byte("ORIGINAL_EMBY_COVER_BYTES_FOR_TEST_" + strings.Repeat("A", 120))
	newImg := []byte("NEW_CUSTOM_BANNER_PNG_BYTES_FOR_TEST_" + strings.Repeat("B", 120))
	var uploadedPayloads []string

	embySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/emby/System/Info":
			_, _ = w.Write([]byte(`{"ServerName":"TestEmby","Id":"srv1","Version":"4.8"}`))
		case r.URL.Path == "/emby/Items/Counts":
			_, _ = w.Write([]byte(`{"MovieCount":10,"SeriesCount":5}`))
		case r.URL.Path == "/emby/Library/MediaFolders":
			_, _ = w.Write([]byte(`{"Items":[{"Id":"lib1","Name":"电影","CollectionType":"movies","ImageTags":{"Primary":"tag1"}}]}`))
		case r.URL.Path == "/emby/Items" && r.URL.Query().Get("ParentId") == "lib1":
			_, _ = w.Write([]byte(`{"Items":[{"Id":"m1","Name":"沙丘","Type":"Movie","ProductionYear":2021,"ImageTags":{"Primary":"ptag1"}}]}`))
		case r.URL.Path == "/emby/Items/lib1/Images/Primary" && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(origImg)
		case r.URL.Path == "/emby/Items/lib1/Images/Primary" && r.Method == http.MethodPost:
			b, _ := io.ReadAll(r.Body)
			uploadedPayloads = append(uploadedPayloads, string(b))
			w.WriteHeader(http.StatusNoContent)
		default:
			_, _ = w.Write([]byte(`{"Items":[]}`))
		}
	}))
	defer embySrv.Close()

	clock := func() time.Time { return time.Date(2026, 4, 15, 10, 0, 0, 0, time.UTC) }
	em := newEmbyManager(db, clock)
	if err := em.SaveConfig(context.Background(), embyConfigPatch{URL: embySrv.URL, APIKey: "secret"}); err != nil {
		t.Fatal(err)
	}
	h := handlerWithSettings(db, clock, refreshTasks{}, nil, "", nil, em, nil)

	// 1. List libraries
	wLibs := httptest.NewRecorder()
	h.ServeHTTP(wLibs, httptest.NewRequest(http.MethodGet, "/api/emby/libraries", nil))
	if wLibs.Code != http.StatusOK || !strings.Contains(wLibs.Body.String(), `"电影"`) {
		t.Fatalf("libraries failed: %d %s", wLibs.Code, wLibs.Body.String())
	}

	// 2. List library posters
	wPosters := httptest.NewRecorder()
	h.ServeHTTP(wPosters, httptest.NewRequest(http.MethodGet, "/api/emby/libraries/lib1/posters", nil))
	if wPosters.Code != http.StatusOK || !strings.Contains(wPosters.Body.String(), `"沙丘"`) {
		t.Fatalf("posters failed: %d %s", wPosters.Code, wPosters.Body.String())
	}

	// 3. Proxy image
	wImg := httptest.NewRecorder()
	h.ServeHTTP(wImg, httptest.NewRequest(http.MethodGet, "/api/emby/image/lib1?type=Primary", nil))
	if wImg.Code != http.StatusOK || string(wImg.Body.Bytes()) != string(origImg) {
		t.Fatalf("image proxy failed: %d len=%d", wImg.Code, wImg.Body.Len())
	}

	// 4. Upload custom banner (should back up original cover first)
	payload, _ := json.Marshal(map[string]string{
		"image_base64": "data:image/png;base64," + base64.StdEncoding.EncodeToString(newImg),
		"content_type": "image/png",
	})
	reqUp := httptest.NewRequest(http.MethodPost, "/api/emby/libraries/lib1/banner", strings.NewReader(string(payload)))
	reqUp.Header.Set("X-Juhou-Action", "1")
	wUp := httptest.NewRecorder()
	h.ServeHTTP(wUp, reqUp)
	if wUp.Code != http.StatusOK || !strings.Contains(wUp.Body.String(), `"has_backup":true`) {
		t.Fatalf("upload banner failed: %d %s", wUp.Code, wUp.Body.String())
	}
	if len(uploadedPayloads) != 1 || uploadedPayloads[0] != base64.StdEncoding.EncodeToString(newImg) {
		t.Fatalf("unexpected uploaded payload count=%d", len(uploadedPayloads))
	}

	// 5. Restore original cover
	reqRest := httptest.NewRequest(http.MethodPost, "/api/emby/libraries/lib1/banner/restore", strings.NewReader(`{}`))
	reqRest.Header.Set("X-Juhou-Action", "1")
	wRest := httptest.NewRecorder()
	h.ServeHTTP(wRest, reqRest)
	if wRest.Code != http.StatusOK || len(uploadedPayloads) != 2 || uploadedPayloads[1] != base64.StdEncoding.EncodeToString(origImg) {
		t.Fatalf("restore banner failed: %d %s uploads=%d", wRest.Code, wRest.Body.String(), len(uploadedPayloads))
	}
}

func TestEmbyImageBackupRequired(t *testing.T) {
	db, err := openDB(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	raw, err := assets.ReadFile("web/apple-touch-icon.png")
	if err != nil {
		t.Fatal(err)
	}
	var uploads atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			uploads.Add(1)
			w.WriteHeader(204)
			return
		}
		if strings.Contains(r.URL.Path, "/unavailable/") {
			w.WriteHeader(503)
			return
		}
		if strings.Contains(r.URL.Path, "/blank/") {
			w.WriteHeader(404)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Write(raw)
	}))
	defer srv.Close()
	em := newEmbyManager(db, time.Now)
	if err := em.SaveConfig(context.Background(), embyConfigPatch{URL: srv.URL, APIKey: "mock"}); err != nil {
		t.Fatal(err)
	}
	h := handlerWithServices(db, time.Now, nil, nil, "", nil, em)
	post := func(path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", path, strings.NewReader(body))
		r.Header.Set("X-Juhou-Action", "1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	banner := `{"image_base64":"` + base64.StdEncoding.EncodeToString(raw) + `"}`
	if w := post("/api/emby/libraries/unavailable/banner", banner); w.Code == 200 || uploads.Load() != 0 {
		t.Fatal(w.Body.String())
	}
	if w := post("/api/emby/libraries/blank/banner", banner); w.Code != 200 || uploads.Load() != 1 {
		t.Fatal(w.Body.String())
	}
	if _, err = db.Exec("PRAGMA query_only=ON"); err != nil {
		t.Fatal(err)
	}
	if w := post("/api/emby/libraries/existing/banner", banner); w.Code == 200 || uploads.Load() != 1 {
		t.Fatal(w.Body.String())
	}
	if w := post("/api/emby/ribbons/apply", `{"items":[{"id":"existing","ribbon":"4k"}],"force":true}`); !strings.Contains(w.Body.String(), `"failed":1`) || uploads.Load() != 1 {
		t.Fatal(w.Body.String())
	}
}
