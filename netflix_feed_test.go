package main

import (
	"strings"
	"testing"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
)

func TestNetflixCalendarKeepsMarketsAndMediaKindsApart(t *testing.T) {
	now := time.Date(2026, 11, 20, 11, 0, 0, 0, catalog.Beijing)
	const day = "2026年11月20日"
	us := snapshot{Status: "ok", Items: []catalog.Item{
		{ID: "101", Title: "美区电影", Movie: true, Region: "US", Date: day, Page: "https://www.netflix.com/title/101"},
		{ID: "102", Title: "美区剧集", Region: "US", Date: day, Page: "https://www.netflix.com/title/102", Season: 1, Episodes: []catalog.Episode{{Number: 1, Day: "2026-11-20"}, {Number: 2, Day: "2026-11-20"}}},
		{ID: "103", Title: "非美区样本", Movie: true, Region: "HK", Date: day, Page: "https://www.netflix.com/title/103"},
	}}
	films := buildStreaming(nil, snapshot{}, now, "2026-11-20", us).MovieCalendar.Selected.Cards
	if len(films) != 1 || films[0].Title != "美区电影" || films[0].FilmAccess != "" || films[0].Platforms[0].Name != "Netflix 美区" {
		t.Fatalf("unreliable US movie projection: %+v", films)
	}
	shows := buildUpdates(nil, snapshot{}, nil, now, "2026-11-20", us).Calendar.Selected.Cards
	if len(shows) != 1 || shows[0].Title != "美区剧集" || shows[0].EpisodeRange != "1–2" {
		t.Fatalf("unreliable US episode projection: %+v", shows)
	}
}

func TestNetflixMonthKeepsLastMonthWithoutClaimingItIsStillPlayable(t *testing.T) {
	now := time.Date(2026, 12, 2, 11, 0, 0, 0, catalog.Beijing)
	last := now.AddDate(0, 0, -2)
	prior := snapshot{LastSuccess: &last, Items: []catalog.Item{{ID: "123", Region: "US", Date: "2026年11月28日", FilmAccess: "官方目录显示可看"}, {ID: "124", Region: "US", Date: "2026年11月1日"}}}
	items := rememberNetflixMonth([]catalog.Item{{ID: "125", Region: "US", Date: "2026年12月2日"}}, prior, now, nil)
	if len(items) != 2 || items[1].ID != "123" || !strings.HasPrefix(items[1].FilmAccess, "上次核实") {
		t.Fatalf("monthly history invalid: %+v", items)
	}
}
