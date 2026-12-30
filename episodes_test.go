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

func TestDramaScopeSeparatesDomesticAndOverseasSchedules(t *testing.T) {
	now := time.Date(2026, 12, 1, 14, 0, 0, 0, catalog.Beijing)
	domestic := snapshot{Status: "ok", Items: []catalog.Item{
		{ID: "tv/100/1", TMDBID: 100, Title: "国产样本", Season: 1, Platforms: []string{"iqiyi"}, Page: "https://www.themoviedb.org/tv/100/season/1?language=zh-CN", Episodes: []catalog.Episode{{Number: 3, Day: "2026-12-01"}}},
	}}
	overseas := snapshot{Status: "ok", Items: []catalog.Item{
		{ID: "tv/100/1", TMDBID: 100, Title: "重复样本", Season: 1, Region: "US", Platforms: []string{"Netflix"}, Episodes: []catalog.Episode{{Number: 3, Day: "2026-12-01"}}},
		{ID: "tv/200/4", TMDBID: 200, Title: "镀金时代", Season: 4, Region: "US", Platforms: []string{"HBO"}, Page: "https://www.themoviedb.org/tv/200/season/4?language=zh-CN", Episodes: []catalog.Episode{{Number: 5, Day: "2026-12-01"}}},
		{ID: "tv/201/1", TMDBID: 201, Title: "核潜密令", Season: 1, Region: "GB", Platforms: []string{"Netflix"}, Page: "https://www.themoviedb.org/tv/201/season/1?language=zh-CN", Episodes: []catalog.Episode{{Number: 1, Day: "2026-12-01"}, {Number: 2, Day: "2026-12-01"}}},
	}}

	allView := buildDramaUpdates(nil, domestic, overseas, nil, now, "2026-12-01", "all")
	if len(allView.Calendar.Selected.Cards) != 3 {
		t.Fatalf("all scope should deduplicate overlapping TMDB ID: %+v", allView.Calendar.Selected.Cards)
	}
	if allView.DramaScopeDomesticURL != "/?scope=domestic&date=2026-12-01" || allView.DramaScopeOverseasURL != "/?scope=overseas&date=2026-12-01" {
		t.Fatalf("scope URLs lost selected date: %+v", allView)
	}

	domView := buildDramaUpdates(nil, domestic, overseas, nil, now, "2026-12-01", "domestic")
	if len(domView.Calendar.Selected.Cards) != 1 || domView.Calendar.Selected.Cards[0].Title != "国产样本" || domView.Calendar.TodayURL != "/?scope=domestic&date=2026-12-01" {
		t.Fatalf("domestic scope leaked overseas items or lost scope link: %+v", domView.Calendar)
	}

	overView := buildDramaUpdates(nil, domestic, overseas, nil, now, "2026-12-01", "overseas")
	if len(overView.Calendar.Selected.Cards) != 3 || overView.Calendar.TodayURL != "/?scope=overseas&date=2026-12-01" {
		t.Fatalf("overseas scope invalid: %+v", overView.Calendar)
	}
	var hbo, nf *card
	for i := range overView.Calendar.Selected.Cards {
		c := &overView.Calendar.Selected.Cards[i]
		if c.TMDBID == 200 {
			hbo = c
		}
		if c.TMDBID == 201 {
			nf = c
		}
	}
	if hbo == nil || !hbo.Overseas || hbo.RegionLabel != "美剧" || hbo.NetworkLabel != "HBO" || hbo.EpisodeRange != "5" {
		t.Fatalf("wrong HBO card: %+v", hbo)
	}
	if nf == nil || nf.RegionLabel != "英剧" || nf.EpisodeRange != "1–2" || nf.UpdateState != "新剧首播排期" || len(nf.Platforms) != 1 || nf.Platforms[0].Logo != "/logos/netflix.png" {
		t.Fatalf("wrong Netflix overseas premiere card: %+v", nf)
	}
}

func TestFormatSeasonScheduleAndPremieresView(t *testing.T) {
	got := formatSeasonSchedule(map[string][]int{
		"2026-12-08": {6},
		"2026-11-24": {4},
		"2026-12-01": {5},
	}, "2026-12-01")
	want := "2026-11-24|第4集|;2026-12-01|第5集|1;2026-12-08|第6集|"
	if got != want {
		t.Fatalf("formatSeasonSchedule = %q, want %q", got, want)
	}
	if single := formatSeasonSchedule(map[string][]int{"2026-12-01": {1}}, "2026-12-01"); single != "" {
		t.Fatalf("single-day schedule should be empty, got %q", single)
	}

	now := time.Date(2026, 12, 1, 14, 0, 0, 0, catalog.Beijing)
	domestic := snapshot{
		Status: "ok",
		Items: []catalog.Item{
			{
				ID: "tv/10/1", TMDBID: 10, Title: "国产全新剧", Season: 1, Platforms: []string{"iqiyi"},
				Episodes: []catalog.Episode{{Number: 1, Day: "2026-12-03"}, {Number: 2, Day: "2026-12-04"}},
			},
			{
				ID: "tv/11/2", TMDBID: 11, Title: "国产续季剧", Season: 2, Platforms: []string{"tencent"},
				Episodes: []catalog.Episode{{Number: 1, Day: "2026-11-28"}},
			},
			{
				ID: "tv/12/1", TMDBID: 12, Title: "非首播连载剧", Season: 1, Platforms: []string{"youku"},
				Episodes: []catalog.Episode{{Number: 5, Day: "2026-12-01"}},
			},
		},
	}
	overseas := snapshot{
		Status: "ok",
		Items: []catalog.Item{
			{
				ID: "tv/20/3", TMDBID: 20, Title: "海外回归剧", Season: 3, Region: "US", Platforms: []string{"HBO"},
				Episodes: []catalog.Episode{{Number: 1, Day: "2026-12-01"}, {Number: 2, Day: "2026-12-08"}},
			},
			{
				ID: "tv/21/1", TMDBID: 21, Title: "海外已播新剧", Season: 1, Region: "GB", Platforms: []string{"Netflix"},
				Episodes: []catalog.Episode{{Number: 1, Day: "2026-11-20"}},
			},
		},
	}

	view := buildPremieresView(nil, domestic, overseas, nil, now, "all")
	if !view.Premieres || view.PremiereTotal != 4 {
		t.Fatalf("unexpected premieres summary: %+v", view)
	}
	// Upcoming should be ascending: 12-01 (today) before 12-03
	if len(view.UpcomingPremieres) != 2 || !view.UpcomingPremieres[0].Today || view.UpcomingPremieres[0].Cards[0].Title != "海外回归剧" || !view.UpcomingPremieres[0].Cards[0].Returning {
		t.Fatalf("unexpected upcoming order/returning flag: %+v", view.UpcomingPremieres)
	}
	if view.UpcomingPremieres[0].Cards[0].ScheduleData != "2026-12-01|第1集|1;2026-12-08|第2集|" {
		t.Fatalf("missing schedule data on premiere card: %q", view.UpcomingPremieres[0].Cards[0].ScheduleData)
	}
	if view.UpcomingPremieres[1].Today || view.UpcomingPremieres[1].Cards[0].Title != "国产全新剧" || view.UpcomingPremieres[1].Cards[0].Returning {
		t.Fatalf("unexpected second upcoming group: %+v", view.UpcomingPremieres[1])
	}
	// Recent should be descending: 11-28 before 11-20
	if len(view.RecentPremieres) != 2 || view.RecentPremieres[0].Cards[0].Title != "国产续季剧" || view.RecentPremieres[1].Cards[0].Title != "海外已播新剧" {
		t.Fatalf("unexpected recent order: %+v", view.RecentPremieres)
	}
}

func TestRecoveredEpisodesDoNotInferTodayFromPartialSnapshot(t *testing.T) {
	now := time.Now()
	prior := snapshot{LastSuccess: &now, Items: []catalog.Item{{ID: "860383", EvidenceStale: true, Episodes: []catalog.Episode{{Number: 22}}}}}
	current := []catalog.Item{{ID: "860383", Episodes: []catalog.Episode{{Number: 23}}}}
	recordEpisodeDays(current, prior, now)
	if current[0].Episodes[0].Day != "" {
		t.Fatal("stale evidence must not assign today's date")
	}
}
