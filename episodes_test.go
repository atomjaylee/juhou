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

func TestTMDBScheduleDoesNotClaimUnairedEpisodesAreAvailable(t *testing.T) {
	now := time.Date(2026, 11, 19, 19, 0, 0, 0, catalog.Beijing)
	snapshots := make([]snapshot, len(episodeSources))
	snapshots[2] = snapshot{Status: "ok", Items: []catalog.Item{{ID: "860383", Title: "宝珠", Episodes: []catalog.Episode{{Number: 5}, {Number: 6}, {Number: 7}}}}}
	schedule := snapshot{Status: "ok", Items: []catalog.Item{{Title: "宝珠", TMDBID: 318349, Season: 1, Platforms: []string{"mango"}, Episodes: []catalog.Episode{{Number: 5, Day: "2026-11-19"}, {Number: 6, Day: "2026-11-19"}, {Number: 7, Day: "2026-11-20"}}}}}
	today := buildUpdates(snapshots, schedule, now, "2026-11-19").Calendar.Selected.Cards
	if len(today) != 1 || strings.Join(today[0].UpdateLabels, " / ") != "第 1 季 · 第 5–6 集 / 平台正片可见 · 第 5–6 集" {
		t.Fatalf("unexpected today's records: %+v", today)
	}
	tomorrow := buildUpdates(snapshots, schedule, now, "2026-11-20").Calendar.Selected.Cards
	if len(tomorrow) != 1 || len(tomorrow[0].UpdateLabels) != 1 || tomorrow[0].UpdateState != "TMDB 排期" {
		t.Fatalf("tomorrow should only be scheduled: %+v", tomorrow)
	}
}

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
	if strings.Contains(baseline, "第 9–10 集") || strings.Contains(baseline, "第 7–8 集") || !strings.Contains(baseline, "暂没有查到可展示的分集") {
		t.Fatal("the initial baseline must not backfill a date or show media plans")
	}
	now = now.Add(10 * time.Minute)
	write(catalog.Episode{Number: 6}, catalog.Episode{Number: 7}, catalog.Episode{Number: 8}, catalog.Episode{Number: 9, Access: "会员"}, catalog.Episode{Number: 10, Access: "SVIP"}, catalog.Episode{Number: 12, Day: "2026-11-23"})
	now = now.Add(24 * time.Hour)
	write(catalog.Episode{Number: 10, Access: "会员"}, catalog.Episode{Number: 11})
	history := page("2026-11-19")
	if !strings.Contains(history, "会员 · 第 9 集") || !strings.Contains(history, "SVIP · 第 10 集") || !strings.Contains(history, "已核实正片") || strings.Contains(history, "163.com") || strings.Contains(history, "第 6 集") || strings.Contains(history, "第 12 集") {
		t.Fatal("confirmed episodes or original membership tiers not retained")
	}
	today := page("2026-11-20")
	beforeProgress, progress, ok := strings.Cut(today, "各剧最新正片")
	if !ok || strings.Contains(beforeProgress, "第 11 集") || !strings.Contains(progress, "已到第 11 集") {
		t.Fatal("undated episode should only appear in official progress")
	}
}
