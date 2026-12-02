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

func TestStreamingCalendarKeepsExpiredScheduleAfterFeedDropsIt(t *testing.T) {
	db, err := openDB(filepath.Join(t.TempDir(), "streaming.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	now := time.Date(2026, 10, 31, 10, 0, 0, 0, catalog.Beijing)
	clock := func() time.Time { return now }
	write := func(items ...catalog.Item) {
		t.Helper()
		if err := refresh(ctx, db, sources[0], func(context.Context) ([]catalog.Item, error) { return items, nil }, clock); err != nil {
			t.Fatal(err)
		}
	}
	write(catalog.Item{ID: "1", Title: "历史排期样本", Date: "10月31日 19:00", Movie: true},
		catalog.Item{ID: "2", Title: "消失的未来排期", Date: "11月2日 12:00", Movie: true})
	now = now.AddDate(0, 0, 1)
	write(catalog.Item{ID: "3", Title: "其他待播", Movie: true})
	h := handler(db, clock, nil)
	html := func(path string) string {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 200 {
			t.Fatalf("%s returned HTTP %d", path, w.Code)
		}
		return w.Body.String()
	}
	const calendar = "/?tab=movies&section=streaming"
	yesterday := html(calendar + "&date=2026-10-31")
	if !strings.Contains(yesterday, "历史排期样本") || !strings.Contains(yesterday, "19:00") || !strings.Contains(yesterday, "不代表正片已上线") || !strings.Contains(yesterday, "回到今天") {
		t.Fatal("confirmed scheduling record was not viewable after the date")
	}
	if strings.Contains(html(calendar), "历史排期样本") || strings.Contains(html(calendar+"&date=2026-11-02"), "消失的未来排期") || strings.Contains(html("/upcoming?kind=movie"), "历史排期样本") {
		t.Fatal("archive leaked into the wrong day or the current feed")
	}
	now = now.AddDate(0, 0, movieLookback)
	write(catalog.Item{ID: "3", Title: "其他待播", Movie: true})
	snap, err := readSnapshot(ctx, db, sources[0], now)
	if err != nil || len(snap.Items) != 1 {
		t.Fatalf("expired records not pruned: %+v (%v)", snap.Items, err)
	}
}

func TestStreamingCalendarMergesOverseasDigitalAndNearestDate(t *testing.T) {
	now := time.Date(2026, 12, 1, 14, 0, 0, 0, catalog.Beijing)
	overseas := snapshot{Status: "ok", Items: []catalog.Item{
		{ID: "overseas-digital-101", TMDBID: 101, Title: "街头霸王", Movie: true, Region: "OVERSEAS", Date: "2026年12月2日", FilmAccess: "海外数字发行 · 租售", VoteAverage: 6.4, Page: "https://www.themoviedb.org/movie/101?language=zh-CN"},
	}}
	emptyDay := buildStreamingWithOverseas(nil, snapshot{}, overseas, now, "2026-12-01")
	if len(emptyDay.MovieCalendar.Selected.Cards) != 0 || emptyDay.NearestDateURL != "/?tab=movies&section=streaming&date=2026-12-02" || emptyDay.NearestDateCount != 1 {
		t.Fatalf("expected nearest date suggestion on empty day: %+v", emptyDay)
	}
	nextDay := buildStreamingWithOverseas(nil, snapshot{}, overseas, now, "2026-12-02")
	if len(nextDay.MovieCalendar.Selected.Cards) != 1 || nextDay.MovieCalendar.Selected.Cards[0].Title != "街头霸王" || nextDay.MovieCalendar.Selected.Cards[0].RatingText != "6.4" {
		t.Fatalf("expected overseas digital movie on 2026-12-02: %+v", nextDay.MovieCalendar.Selected.Cards)
	}
}
