package main

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
	"github.com/atomjaylee/juhou/internal/netflix"
	"github.com/atomjaylee/juhou/internal/tmdb"
)

var netflixSource = source{id: "netflix-us", name: "Netflix 美区", url: netflix.Source}

func fetchNetflix(ctx context.Context, client *http.Client, metadata *tmdb.Client, now time.Time) ([]catalog.Item, error) {
	entries, err := netflix.Fetch(ctx, client, now)
	if err != nil {
		return nil, err
	}
	start, end := now.In(catalog.Beijing).AddDate(0, 0, -14).Format(time.DateOnly), now.In(catalog.Beijing).AddDate(0, 0, 14).Format(time.DateOnly)
	var items []catalog.Item
	var failed []string
	var firstError error
	if metadata.Token == "" {
		metadata = nil
	}
	for _, entry := range entries {
		item := entry.Item
		day, _, _ := catalog.TimelineDate(item.Date, now)
		key := day.Format(time.DateOnly)
		if day.IsZero() || key < start || key > end {
			continue
		}
		if !item.Movie && metadata != nil {
			matched, err := metadata.NetflixEpisodes(ctx, item.Title, entry.Year, key)
			if err != nil {
				failed = append(failed, item.ID)
				if firstError == nil {
					firstError = err
				}
			} else if len(matched) > 0 {
				for _, season := range matched {
					copy := item
					copy.TMDBID, copy.Season, copy.Episodes = season.TMDBID, season.Season, season.Episodes
					if season.Title != "" {
						copy.Title = season.Title
					}
					if season.Poster != "" {
						copy.Fallback, copy.Poster = copy.Poster, season.Poster
					}
					copy.Backdrop = season.Backdrop
					items = append(items, copy)
				}
				continue
			}
		}
		items = append(items, item)
	}
	slices.SortFunc(items, func(a, b catalog.Item) int {
		if a.Date != b.Date {
			if a.Date < b.Date {
				return -1
			}
			return 1
		}
		if a.ID < b.ID {
			return -1
		}
		if a.ID > b.ID {
			return 1
		}
		return a.Season - b.Season
	})
	if len(failed) > 0 {
		return items, &catalog.PartialError{FailedKeys: failed, Err: firstError}
	}
	return items, nil
}

func netflixStatus(snap snapshot) sourceStatus {
	status := statusFor(netflixSource, snap)
	status.Logo = "/logos/netflix.png"
	return status
}

func netflixCard(item catalog.Item, now time.Time, stale bool) (time.Time, card, bool) {
	day, _, _ := catalog.TimelineDate(item.Date, now)
	if item.Region != "US" || day.IsZero() || day.Format(time.DateOnly) < now.In(catalog.Beijing).AddDate(0, 0, -14).Format(time.DateOnly) {
		return time.Time{}, card{}, false
	}
	const playable = "官方目录显示可看"
	if stale || item.FilmAccess != playable {
		item.Page = netflixSource.url
	}
	if item.ID == "81013505" {
		// The regional title page returns 404. This Tudum article covers the show.
		item.Page = "https://www.netflix.com/tudum/articles/what-to-watch-on-netflix-november-20-2026"
	}
	if stale && item.FilmAccess == playable {
		item.FilmAccess = "上次核实：" + playable
	}
	c := card{Item: item, Platforms: []platformEntry{{ID: "netflix", Name: netflixSource.name, Logo: "/logos/netflix.png", Page: item.Page}}}
	if item.TMDBID > 0 {
		c.TMDBURL = "https://www.themoviedb.org/tv/" + strconv.FormatInt(item.TMDBID, 10) + "/season/" + strconv.Itoa(item.Season)
	}
	if !item.Movie {
		if len(item.Episodes) > 0 {
			numbers := make([]int, 0, len(item.Episodes))
			for _, ep := range item.Episodes {
				if ep.Day == day.Format(time.DateOnly) {
					numbers = append(numbers, ep.Number)
				}
			}
			if len(numbers) > 0 {
				c.EpisodeRange = episodeRange(numbers)
			}
			if item.Season == 1 && slices.Contains(numbers, 1) {
				c.UpdateState = "Netflix 美区首播排期"
			}
		}
		if c.EpisodeRange == "" {
			c.EpisodeSource = "暂未核实集数"
		}
	}
	return day, c, true
}

// Keep the preceding month's entries when the monthly announcement rolls over.
func rememberNetflixMonth(current []catalog.Item, previous snapshot, now time.Time, failures []string) []catalog.Item {
	if len(current) == 0 || previous.LastSuccess == nil {
		return current
	}
	// Artwork and numbered episodes may be temporarily unavailable although the
	// official US announcement itself refreshed successfully.
	var restored []catalog.Item
	for _, item := range current {
		var kept bool
		if !item.Movie && slices.Contains(failures, item.ID) {
			for _, old := range previous.Items {
				if old.Region != "US" || old.ID != item.ID || old.Date != item.Date || len(old.Episodes) == 0 {
					continue
				}
				old.FilmAccess = item.FilmAccess
				restored = append(restored, old)
				kept = true
			}
		}
		if !kept {
			restored = append(restored, item)
		}
	}
	current = restored
	// A single Tudum issue contains one month. The first date in the filtered
	// issue identifies that month; a new issue must not erase the last weeks.
	first := current[0].Date
	for _, item := range current {
		if d, _, _ := catalog.TimelineDate(item.Date, now); !d.IsZero() {
			if f, _, _ := catalog.TimelineDate(first, now); d.Before(f) {
				first = item.Date
			}
		}
	}
	firstDay, _, _ := catalog.TimelineDate(first, now)
	issue := time.Date(firstDay.Year(), firstDay.Month(), 1, 0, 0, 0, 0, catalog.Beijing)
	cutoff := now.In(catalog.Beijing).AddDate(0, 0, -14).Format(time.DateOnly)
	for _, item := range previous.Items {
		d, _, _ := catalog.TimelineDate(item.Date, now)
		if item.Region == "US" && d.Before(issue) && d.Format(time.DateOnly) >= cutoff {
			if item.FilmAccess != "" && item.FilmAccess != "上次核实：官方目录显示可看" {
				item.FilmAccess = "上次核实：官方目录显示可看"
			}
			current = append(current, item)
		}
	}
	return current
}
