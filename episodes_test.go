package main

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
)

func TestCalendarUsesOnlyTMDBDatesAndChecksFirstEpisodeSeparately(t *testing.T) {
	now := time.Date(2026, 11, 19, 19, 0, 0, 0, catalog.Beijing)
	snapshots := make([]snapshot, len(episodeSources))
	snapshots[2] = snapshot{Status: "ok", Items: []catalog.Item{{ID: "860383", Title: "宝珠", Page: mangoEpisodesURL, Episodes: []catalog.Episode{{Number: 1}, {Number: 5}, {Number: 6}, {Number: 7, Day: "2026-11-19"}}}}}
	schedule := snapshot{Status: "ok", Items: []catalog.Item{
		{Title: "宝珠", TMDBID: 318349, Season: 1, Platforms: []string{"mango"}, Episodes: []catalog.Episode{{Number: 1, Day: "2026-11-18"}, {Number: 5, Day: "2026-11-19"}, {Number: 6, Day: "2026-11-19"}, {Number: 7, Day: "2026-11-20"}}},
		{Title: "即将开播样本", TMDBID: 1, Season: 1, Episodes: []catalog.Episode{{Number: 1, Day: "2026-11-21"}}},
		{Title: "续季样本", TMDBID: 2, Season: 2, Episodes: []catalog.Episode{{Number: 1, Day: "2026-11-22"}}},
	}}
	today := buildUpdates(snapshots, schedule, nil, now, "2026-11-19").Calendar.Selected.Cards
	if len(today) != 1 || today[0].Season != 1 || today[0].EpisodeRange != "5–6" || today[0].UpdateState != "" {
		t.Fatalf("unexpected today's records: %+v", today)
	}
	tomorrow := buildUpdates(snapshots, schedule, nil, now, "2026-11-20").Calendar.Selected.Cards
	if len(tomorrow) != 1 || tomorrow[0].EpisodeRange != "7" || tomorrow[0].UpdateState != "" {
		t.Fatalf("tomorrow should only be scheduled: %+v", tomorrow)
	}
	for date, want := range map[string]string{"2026-11-18": "新剧 · 首集正片可见", "2026-11-21": "新剧首播排期", "2026-11-22": ""} {
		cards := buildUpdates(snapshots, schedule, nil, now, date).Calendar.Selected.Cards
		if len(cards) != 1 || cards[0].UpdateState != want {
			t.Fatalf("wrong premiere status on %s: %+v", date, cards)
		}
	}
}

func TestPremiereTimeRequiresMatchingWorkDayAndPreciseTime(t *testing.T) {
	day := time.Date(2026, 11, 20, 0, 0, 0, 0, catalog.Beijing)
	now := day.Add(8 * time.Hour)
	show := catalog.Item{Title: "无声的回响", TMDBID: 270429, Season: 1, Platforms: []string{"youku"}, Episodes: []catalog.Episode{{Number: 1, Day: "2026-11-20"}, {Number: 2, Day: "2026-11-21"}}}
	q := snapshot{Status: "ok", LastSuccess: &now, Items: []catalog.Item{{Title: show.Title, ID: "cecdae482cad4e049926", Page: "https://www.youku.com/", Date: "2026年11月20日 12:00"}}}
	schedule := snapshot{Items: []catalog.Item{show}}
	load := func(date string) []platformEntry {
		return buildUpdates(nil, schedule, map[string]snapshot{"youku": q}, now, date).Calendar.Selected.Cards[0].PremiereTimes
	}
	if times := load("2026-11-20"); len(times) != 1 || times[0].Date != "12:00" || times[0].Name != "优酷" {
		t.Fatalf("official time missing: %+v", times)
	}
	if times := load("2026-11-21"); len(times) != 0 {
		t.Fatalf("premiere time leaked onto regular episode: %+v", times)
	}
	q.Items[0].Date = "2026年11月20日"
	if times := load("2026-11-20"); len(times) != 0 {
		t.Fatalf("invented a time for a date-only listing: %+v", times)
	}
	q.Items[0].Date, q.Items[0].ID = "2026年11月20日 12:00", "unverified"
	if times := load("2026-11-20"); len(times) != 0 {
		t.Fatalf("confused another show for the official listing: %+v", times)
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
	write(catalog.Episode{Number: 7}, catalog.Episode{Number: 8})
	now = now.Add(10 * time.Minute)
	write(catalog.Episode{Number: 6}, catalog.Episode{Number: 7}, catalog.Episode{Number: 8}, catalog.Episode{Number: 9, Access: "会员"}, catalog.Episode{Number: 10, Access: "SVIP"}, catalog.Episode{Number: 12, Day: "2026-11-23"})
	now = now.Add(24 * time.Hour)
	write(catalog.Episode{Number: 10, Access: "会员"}, catalog.Episode{Number: 11})
	snap, err := readSnapshot(context.Background(), db, updateSource, now)
	if err != nil || len(snap.Items) != 1 {
		t.Fatalf("official snapshot missing: %+v, %v", snap, err)
	}
	for _, ep := range snap.Items[0].Episodes {
		if ep.Number == 10 && (ep.Day != "2026-11-19" || ep.AccessOnDay == nil || *ep.AccessOnDay != "SVIP") {
			t.Fatalf("historical access data not retained: %+v", ep)
		}
		if (ep.Number == 6 || ep.Number == 11) && ep.Day != "" {
			t.Fatalf("unconfirmed date recorded: %+v", ep)
		}
	}
}
