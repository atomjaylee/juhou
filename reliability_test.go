package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
)

func TestPartialRefreshRetainsVerifiedFilmAndSignalsUnready(t *testing.T) {
	db, err := openDB(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Date(2026, 11, 20, 10, 0, 0, 0, catalog.Beijing)
	clock := func() time.Time { return now }
	ctx := context.Background()
	read := func(src source) snapshot {
		t.Helper()
		s, err := readSnapshot(ctx, db, src, now)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	write := func(src source, items []catalog.Item, err error) {
		t.Helper()
		got := refresh(ctx, db, src, func(context.Context) ([]catalog.Item, error) { return items, err }, clock)
		if (got != nil) != (err != nil) {
			t.Fatalf("refresh: %v, want %v", got, err)
		}
	}
	movie := catalog.Item{ID: "42", TMDBID: 42, Title: "已核实样本", Movie: true, Date: "2026年11月19日", Page: "https://www.themoviedb.org/movie/42", VerifiedPage: "https://www.iqiyi.com/v_sample.html", FilmAccess: "会员"}
	write(digitalSource, []catalog.Item{movie}, nil)
	unverified := movie
	unverified.VerifiedPage, unverified.FilmAccess, unverified.Date, unverified.VerificationFailed = "", "", "2026年11月18日", true
	write(digitalSource, []catalog.Item{unverified}, &catalog.PartialError{FailedIDs: []int64{42}, Err: errors.New("verification timed out")})
	got := read(digitalSource)
	if got.Status != "partial" || len(got.Items) != 1 || got.Items[0].VerifiedPage != movie.VerifiedPage || got.Items[0].Date != movie.Date || !got.Items[0].VerificationFailed {
		t.Fatalf("partial run lost verified evidence: %+v", got)
	}
	write(digitalSource, nil, errors.New("upstream unavailable"))
	got = read(digitalSource)
	dates := mergeDigitalCalendar(nil, got, now)
	if got.Status != "stale" || len(dates) != 1 || !dates[0].Cards[0].VerificationFailed {
		t.Fatalf("stale data vanished or taken as fresh: %+v / %+v", got, dates)
	}
	write(calendarSource, []catalog.Item{{ID: "a", TMDBID: 1}, {ID: "obsolete", TMDBID: 9}}, nil)
	write(calendarSource, []catalog.Item{{ID: "b", TMDBID: 2}}, &catalog.PartialError{FailedIDs: []int64{1}, Err: errors.New("one show failed")})
	tv := read(calendarSource)
	if tv.Status != "partial" || len(tv.Items) != 2 || tv.Items[0].TMDBID != 2 || tv.Items[1].TMDBID != 1 {
		t.Fatalf("partial TV feed did not retain only failed work: %+v", tv)
	}
	h := handler(db, clock, refreshTasks{digitalSource.id: newRefreshTask(now), calendarSource.id: newRefreshTask(now)})
	live, ready := httptest.NewRecorder(), httptest.NewRecorder()
	h.ServeHTTP(live, httptest.NewRequest("GET", "/healthz", nil))
	h.ServeHTTP(ready, httptest.NewRequest("GET", "/readyz", nil))
	var state struct {
		Status string
		Pages  []pageHealth
	}
	if live.Code != 200 || ready.Code != 503 || json.Unmarshal(ready.Body.Bytes(), &state) != nil || state.Status != "not_ready" || len(state.Pages) != 3 || state.Pages[2].Sources[0].Status != "stale" {
		t.Fatalf("wrong health result: %d %d %s", live.Code, ready.Code, ready.Body)
	}
	page := httptest.NewRecorder()
	h.ServeHTTP(page, httptest.NewRequest("GET", "/?tab=movies&section=streaming&date=2026-11-19", nil))
	if !strings.Contains(page.Body.String(), "上次核实：爱奇艺正片") {
		t.Fatal("UI did not identify stale verification")
	}
}

func TestRescheduledFilmKeepsOldAndNewDates(t *testing.T) {
	now := time.Date(2026, 11, 20, 10, 0, 0, 0, catalog.Beijing)
	before := now.AddDate(0, 0, -1)
	old := catalog.Item{ID: "7", Title: "改档样本", Movie: true, Date: "11月19日 10:00"}
	current := old
	current.Date = "2026年11月23日 10:00"
	rows := rememberMovieSchedules([]catalog.Item{current}, snapshot{LastSuccess: &before, Items: []catalog.Item{old}}, now)
	if len(rows) != 2 || !rows[1].MovieRescheduled || rows[1].ReplacementDate != current.Date || rows[1].Date != "2026年11月19日 10:00" {
		t.Fatalf("schedule change lost: %+v", rows)
	}
	dateOnly := old
	dateOnly.Date = "11月23日"
	if precise := rememberMovieSchedules([]catalog.Item{current}, snapshot{LastSuccess: &now, Items: []catalog.Item{dateOnly}}, now); len(precise) != 1 {
		t.Fatalf("time precision mislabeled as rescheduling: %+v", precise)
	}
	rows = rememberMovieSchedules([]catalog.Item{current}, snapshot{LastSuccess: &now, Items: rows}, now)
	if len(rows) != 2 {
		t.Fatalf("repeated refresh duplicated history: %+v", rows)
	}
}

func TestOfficialEpisodeGapDoesNotInventAiringDate(t *testing.T) {
	now := time.Date(2026, 11, 20, 10, 0, 0, 0, catalog.Beijing)
	snapshots := make([]snapshot, len(episodeSources))
	snapshots[1] = snapshot{Status: "ok", Items: []catalog.Item{{ID: "5033289882239001", Title: "折月亮", Page: "https://www.iqiyi.com/v_example.html", Episodes: []catalog.Episode{
		{Number: 2, Day: "2026-11-19"}, {Number: 3, Day: "2026-11-19", Observed: true}, {Number: 4}, {Number: 5, Day: "2026-11-19"},
	}}}}
	schedule := snapshot{Status: "ok", Items: []catalog.Item{{TMDBID: 270431, Season: 1, Title: "折月亮", Episodes: []catalog.Episode{{Number: 5, Day: "2026-11-20"}}}}}
	cards := buildUpdates(snapshots, schedule, nil, now, "2026-11-19").Calendar.Selected.Cards
	if len(cards) != 1 || cards[0].EpisodeRange != "2" || cards[0].EpisodeSource != "爱奇艺正片日期" {
		t.Fatalf("official gap projection: %+v", cards)
	}
}
