package main

import (
	"slices"
	"strings"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
	"github.com/atomjaylee/juhou/internal/rules"
)

// Add only officially dated episodes that TMDB does not date at all. An
// observed change, an undated episode, or a conflicting date does not qualify.
func addOfficialEpisodeGaps(groups map[time.Time][]card, snapshots []snapshot, schedule snapshot, now time.Time) {
	type episodeKey struct {
		show   int64
		number int
	}
	known := map[episodeKey]bool{}
	for _, item := range schedule.Items {
		if item.Season == 1 {
			for _, ep := range item.Episodes {
				known[episodeKey{item.TMDBID, ep.Number}] = ep.Day != ""
			}
		}
	}
	oldest := now.In(catalog.Beijing).AddDate(0, 0, -14).Format(time.DateOnly)
	for i, snap := range snapshots {
		if (snap.Status != "ok" && snap.Status != "partial") || (episodeSources[i].id != iqiyiUpdateSource.id && episodeSources[i].id != "youku-episodes") {
			continue
		}
		src := episodeSources[i]
		platform := strings.TrimSuffix(src.id, "-episodes")
		for _, item := range snap.Items {
			id := rules.EpisodeID(src.id + "/" + item.ID)
			if id == 0 || item.EvidenceStale || item.Page == "" {
				continue
			}
			byDay := map[time.Time][]int{}
			for _, ep := range item.Episodes {
				if ep.Number <= 0 || ep.Archived || ep.Observed || ep.Day < oldest || known[episodeKey{id, ep.Number}] {
					continue
				}
				day, err := time.ParseInLocation(time.DateOnly, ep.Day, catalog.Beijing)
				if err == nil && !day.After(now) {
					byDay[day] = append(byDay[day], ep.Number)
					known[episodeKey{id, ep.Number}] = true
				}
			}
			for day, numbers := range byDay {
				groups[day] = append(groups[day], card{Item: catalog.Item{ID: item.ID, Title: item.Title, Page: item.Page, Poster: item.Poster, Season: 1, TMDBID: id},
					Platforms:    []platformEntry{{ID: platform, Name: src.name, Logo: "/logos/" + platform + ".png", Page: item.Page}},
					EpisodeRange: episodeRange(numbers), EpisodeSource: src.name + "正片日期"})
			}
		}
	}
	for day, cards := range groups {
		slices.SortStableFunc(cards, func(a, b card) int {
			if (a.EpisodeSource == "") == (b.EpisodeSource == "") {
				return 0
			}
			if a.EpisodeSource == "" {
				return -1
			}
			return 1
		})
		groups[day] = cards
	}
}
