package main

import (
	"context"
	"database/sql"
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
		"/?tab=movies":                   {`data-refresh-scope="theater"`, "北京今日排片", "今天2家影院放映5场"},
		"/?tab=movies&section=streaming": {`data-refresh-scope="streaming"`, "流媒体档期", "四渡", "11月20日", "10:00", `/logos/iqiyi.png`, `/logos/mango.png`},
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
		{ID: "movie", Title: "电影照常显示", Movie: true, Date: "2099年11月20日"},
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
