package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atomjaylee/juhou/internal/iqiyi"
)

func TestSnapshotSurvivesFailureAndRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	db, err := openDB(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	clock := func() time.Time { return time.Date(2026, 11, 19, 7, 0, 0, 0, time.UTC) }
	items := []iqiyi.Item{{ID: "1", Title: "档期样本", Date: "11月20日"}, {ID: "2", Title: "<script>待播</script>"}}
	if err := refresh(ctx, db, func(context.Context) ([]iqiyi.Item, error) { return items, nil }, clock); err != nil {
		t.Fatal(err)
	}
	latest, err := readSnapshot(ctx, db, clock().Add(3*refreshInterval))
	if err != nil || latest.Status != "stale" {
		t.Fatalf("expired snapshot not marked stale: %+v, %v", latest, err)
	}
	if err := refresh(ctx, db, func(context.Context) ([]iqiyi.Item, error) { return nil, errors.New("offline") }, clock); err == nil {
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
	h := handler(db, clock)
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
	page := request("/")
	for _, want := range []string{"来源暂未更新", "档期样本", "&lt;script&gt;待播&lt;/script&gt;"} {
		if page.Code != 200 || !strings.Contains(page.Body.String(), want) {
			t.Fatalf("homepage missing %q, status %d", want, page.Code)
		}
	}
	if w := request("/healthz"); w.Code != 200 {
		t.Fatalf("health check failed: %d", w.Code)
	}
}
