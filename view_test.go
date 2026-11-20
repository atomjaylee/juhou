package main

import (
	"testing"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
)

func TestCrossPlatformCards(t *testing.T) {
	now := time.Date(2025, 11, 19, 12, 0, 0, 0, catalog.Beijing)
	snaps := make([]snapshot, len(sources))
	snaps[0].Items = []catalog.Item{{ID: "a", Title: "同一部剧", Date: "11月25日", Cast: []string{"演员甲", "演员乙"}}, {ID: "b", Title: "同名剧"}}
	snaps[2].Items = []catalog.Item{{ID: "c", Title: "同一部剧", Date: "11月23日", Cast: []string{"演员乙", "演员甲"}}, {ID: "d", Title: "同名剧"}}
	v := buildView(snaps, false, now)
	if len(v.Dated) != 1 || v.Dated[0].Label != "11月23日" || len(v.Dated[0].Cards) != 1 || len(v.Waiting) != 2 {
		t.Fatalf("unexpected merged timeline: %+v", v)
	}
	platforms := v.Dated[0].Cards[0].Platforms
	if len(platforms) != 2 || platforms[0].Date != "11月25日" || platforms[1].Date != "11月23日" || platforms[1].Logo != "/logos/tencent.png" {
		t.Fatalf("platform dates not preserved: %+v", platforms)
	}
}

func TestTimelineGroupsAndSeparatesMovies(t *testing.T) {
	now := time.Date(2025, 12, 31, 12, 0, 0, 0, catalog.Beijing)
	snaps := []snapshot{{Items: []catalog.Item{
		{Title: "跨年新剧", Date: "1月1日"},
		{Title: "未定剧集"},
		{Title: "电影样本", Movie: true, Date: "12月31日"},
		{Title: "未定电影", Movie: true},
		{Title: "已经到点的电影", Movie: true, Date: "12月31日 09:00"},
		{Title: "过期电影", Movie: true, Date: "12月30日"},
		{Title: "晚场", Date: "12月31日 20:00"},
	}}, {Items: []catalog.Item{
		{Title: "同日早场", Date: "2025年12月31日 9:00"},
		{Title: "同日没时分", Date: "12月31日"},
	}}}
	dramas := buildView(snaps, false, now)
	if len(dramas.Dated) != 2 || len(dramas.Waiting) != 1 || dramas.Waiting[0].Title != "未定剧集" {
		t.Fatalf("unexpected drama groups: %+v", dramas)
	}
	first := dramas.Dated[0]
	if first.Label != "2025年12月31日" || len(first.Cards) != 3 || first.Cards[0].Title != "同日早场" || first.Cards[1].Title != "晚场" || dramas.Dated[1].Label != "1月1日" {
		t.Fatalf("wrong order across the year boundary: %+v", dramas.Dated)
	}
	movies := buildView(snaps, true, now)
	if len(movies.Dated) != 2 || len(movies.Dated[0].Cards) != 1 || movies.Dated[0].Cards[0].Title != "过期电影" || len(movies.Dated[1].Cards) != 2 || len(movies.Waiting) != 0 || len(movies.Sources) != 1 {
		t.Fatalf("unexpected movie groups: %+v", movies)
	}
}

func TestDramaCalendarKeepsEmptyDaysAndLaterPremieres(t *testing.T) {
	now := time.Date(2026, 12, 31, 15, 0, 0, 0, time.UTC) // 23:00 in Beijing
	date := func(month time.Month, day int) time.Time {
		return time.Date(2027, month, day, 0, 0, 0, 0, catalog.Beijing)
	}
	groups := []dateGroup{
		{Day: date(time.January, 1), Cards: []card{{Item: catalog.Item{Title: "跨年更新"}, UpdateState: "已核实正片"}}},
		{Day: date(time.January, 14), Cards: []card{{Item: catalog.Item{Title: "两周后更新"}, UpdateState: "已核实正片"}}},
	}
	first := calendarFor(groups, now, "")
	if len(first.Days) != 7 || first.Days[0].URL != "/?date=2026-12-28" || first.Days[6].URL != "/?date=2027-01-03" || !first.Selected.Today || len(first.Selected.Cards) != 0 || first.PreviousURL != "/?date=2026-12-21" || first.NextURL != "/?date=2027-01-04" || first.Days[4].URL != "/?date=2027-01-01" || len(first.Days[4].Cards) != 1 {
		t.Fatalf("unexpected default date strip: %+v", first)
	}
	for _, key := range []string{"2027-01-01", "2027-01-14"} {
		if got := calendarFor(groups, now, key).Selected; len(got.Cards) != 1 || got.Cards[0].UpdateState == "" || got.URL != "/?date="+key {
			t.Fatalf("date %s not selectable: %+v", key, got)
		}
	}
	if got := calendarFor(groups, now, "2026-12-20").Selected; !got.Today {
		t.Fatalf("date outside lookback was selected: %+v", got)
	}
}

func TestSpotlightPrefersNewDramaWithArtwork(t *testing.T) {
	cards := []card{
		{Item: catalog.Item{Title: "普通更新", Page: "https://example.com/1", Poster: "poster.jpg"}},
		{Item: catalog.Item{Title: "无海报", Page: "https://example.com/2"}, UpdateState: "新剧"},
		{Item: catalog.Item{Title: "新剧", Page: "https://example.com/3", Backdrop: "backdrop.jpg"}, UpdateState: "新剧"},
	}
	spotlight, rest := spotlightFor(cards)
	if spotlight == nil || spotlight.Title != "新剧" || len(rest) != 2 || rest[0].Title != "普通更新" || cards[2].Title != "新剧" {
		t.Fatalf("unexpected spotlight: %+v, remainder: %+v", spotlight, rest)
	}
	if missing, list := spotlightFor(cards[1:2]); missing != nil || len(list) != 1 {
		t.Fatal("no-artwork drama must remain in the grid")
	}
}

func TestTheaterDoesNotShowYesterday(t *testing.T) {
	now := time.Date(2026, 11, 19, 19, 0, 0, 0, catalog.Beijing)
	v := buildTheater(snapshot{Items: []catalog.Item{
		{Title: "昨天热映", ScreeningDay: "2026-11-18"},
		{Title: "今天热映", ScreeningDay: "2026-11-19"},
	}}, now)
	if !v.Theater || len(v.Showing) != 1 || v.Showing[0].Title != "今天热映" {
		t.Fatalf("wrong screenings: %+v", v)
	}
}
