package main

import (
	"context"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
)

func TestCalendarRecordsNewFullEpisodesAndRetainsHistory(t *testing.T) {
	db, err := openDB(filepath.Join(t.TempDir(), "episodes.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Date(2026, 11, 19, 19, 50, 0, 0, catalog.Beijing)
	clock := func() time.Time { return now }
	write := func(episodes ...catalog.Episode) {
		t.Helper()
		if err := refresh(context.Background(), db, updateSource, func(context.Context) ([]catalog.Item, error) {
			return []catalog.Item{{ID: "mzc002006266llu", Title: "多喜一家人", Episodes: episodes}}, nil
		}, clock); err != nil {
			t.Fatal(err)
		}
	}
	page := func(date string) string {
		w := httptest.NewRecorder()
		handler(db, clock).ServeHTTP(w, httptest.NewRequest("GET", "/?date="+date, nil))
		if w.Code != 200 {
			t.Fatalf("HTTP %d", w.Code)
		}
		return w.Body.String()
	}
	write(catalog.Episode{Number: 7}, catalog.Episode{Number: 8})
	baseline := page("2026-11-19")
	if !strings.Contains(baseline, "第 9–10 集") || !strings.Contains(baseline, "排期参考 · 未核实正片") || strings.Contains(baseline, "第 7–8 集") {
		t.Fatal("existing episodes must be a baseline; planned episodes must be clearly labeled")
	}
	now = now.Add(10 * time.Minute)
	write(catalog.Episode{Number: 6}, catalog.Episode{Number: 7}, catalog.Episode{Number: 8}, catalog.Episode{Number: 9, Access: "会员"}, catalog.Episode{Number: 10, Access: "SVIP"}, catalog.Episode{Number: 12, Day: "2026-11-23"})
	now = now.Add(24 * time.Hour)
	write(catalog.Episode{Number: 10, Access: "会员"}, catalog.Episode{Number: 11})
	history := page("2026-11-19")
	if !strings.Contains(history, "会员 · 第 9 集") || !strings.Contains(history, "SVIP · 第 10 集") || !strings.Contains(history, "已核实正片") || strings.Contains(history, "查看排期参考 ↗") || strings.Contains(history, "第 6 集") || strings.Contains(history, "第 12 集") {
		t.Fatal("confirmed episodes or original membership tiers not retained")
	}
	if strings.Contains(page("2026-11-20"), "第 11 集") {
		t.Fatal("a gap in checks must not create a fake release day")
	}
}
