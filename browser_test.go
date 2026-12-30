//go:build browser

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
)

// Render the real templates without starting background jobs or opening a user database.
func TestBrowser(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 30, 0, 0, 0, 0, catalog.Beijing)
	var cards []card
	for i := 0; i < 50; i++ {
		platform := []string{"爱奇艺", "芒果TV", "腾讯视频", "优酷", "哔哩哔哩"}[i%5]
		title := fmt.Sprintf("示例作品%d", i)
		c := card{
			Item:    catalog.Item{Title: title, Season: 1, Date: "2026年12月30日", Page: "https://example.org", Poster: "https://example.org/poster.svg"},
			WorkKey: title, PanSearchHref: "https://example.org", EpisodeRange: "1-2", EmbyConfigured: true, EmbyInLibrary: i < 8,
			RegionLabel: "中国大陆", RatingText: "8.2", Followed: i%4 == 0, ReleaseStage: "hd",
			Platforms: []platformEntry{{ID: fmt.Sprint(i % 5), Name: platform, Logo: "/drama-mark.svg"}},
		}
		cards = append(cards, c)
	}
	cal := calendarForScope([]dateGroup{{Day: now, Cards: cards}}, now, "", "domestic")
	films := append([]card(nil), cards...)
	for i := range films {
		films[i].Movie = true
	}
	films[1].Date = "2027年1月2日"
	groups := []dateGroup{
		{MonthShort: "12月", DayNum: "30", Weekday: "周三", Relative: "今天", Today: true, Cards: cards[:1]},
		{MonthShort: "12月", DayNum: "31", Weekday: "周四", Relative: "明天", Cards: cards[1:2]},
		{MonthShort: "1月", DayNum: "01", Weekday: "周五", Cards: cards[2:7]},
	}
	for k, v := range map[string]pageView{
		"main":      {Calendar: cal},
		"simple":    {Calendar: cal},
		"alert":     {Calendar: cal},
		"movies":    {Movies: true, MovieRadar: true, MovieRadarCards: films},
		"premieres": {Premieres: true, UpcomingPremieres: groups, PremiereTotal: 7},
		"following": {Following: true, FollowingToday: cards[:6], FollowingTotal: 6}, "settings": {Settings: true},
	} {
		v.DramaScope = "domestic"
		v.DramaScopeDomesticURL = "/"
		v.DramaScopeOverseasURL = "/?scope=overseas"
		v.EmbyConfigured = k != "simple"
		v.MPConfigured = k != "simple"
		v.MPStatus = "ok"
		v.EmbyStatus = "ok"
		if k == "alert" {
			v.EmbyStatus = "error"
		}
		out, err := os.Create(filepath.Join(dir, k+".html"))
		if err != nil {
			t.Fatal(err)
		}
		if err = home.Execute(out, v); err != nil {
			t.Fatal(err)
		}
		if err = out.Close(); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("node", "--test", "tests/browser/pages.test.cjs")
	cmd.Env = append(os.Environ(), "PAGE_FIXTURES="+dir)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
}
