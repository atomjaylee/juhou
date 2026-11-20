package main

import (
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
	"github.com/atomjaylee/juhou/internal/iqiyi"
)

func verifyDigitalMovies(ctx context.Context, client *http.Client, items []catalog.Item, now time.Time) []catalog.Item {
	var out []catalog.Item
	seen := map[int64]bool{}
	for _, item := range items {
		day, _, _ := catalog.TimelineDate(item.Date, now)
		if day.After(now) {
			out = append(out, item)
			continue
		}
		if seen[item.TMDBID] {
			continue
		}
		checked, ok := iqiyi.VerifyMainlandMovie(ctx, client, item, now)
		if !ok {
			out = append(out, item)
			continue
		}
		seen[item.TMDBID] = true
		out = append(out, checked)
	}
	return out
}

// TMDB-only entries remain visibly unconfirmed. If a platform also supplied
// a schedule for the same film, retain its time and the distinct playback link.
func mergeDigitalCalendar(dates []dateGroup, digital snapshot, now time.Time) []dateGroup {
	if digital.Status != "ok" {
		return dates
	}
	oldest := now.In(catalog.Beijing).AddDate(0, 0, -7).Format(time.DateOnly)
	for _, item := range digital.Items {
		day, label, _ := catalog.TimelineDate(item.Date, now)
		if day.IsZero() || day.Format(time.DateOnly) < oldest {
			continue
		}
		idx := slices.IndexFunc(dates, func(g dateGroup) bool { return g.Day.Equal(day) })
		if idx < 0 {
			dates = append(dates, dateGroup{Day: day, Label: label})
			idx = len(dates) - 1
		}
		group := &dates[idx]
		match := slices.IndexFunc(group.Cards, func(c card) bool {
			return item.TMDBID > 0 && c.TMDBURL == item.Page
		})
		if match < 0 {
			group.Cards = append(group.Cards, card{Item: item, TMDBURL: item.Page, Digital: true})
			continue
		}
		c := &group.Cards[match]
		c.VerifiedPage, c.FilmAccess, c.Digital = item.VerifiedPage, item.FilmAccess, true
	}
	slices.SortFunc(dates, func(a, b dateGroup) int { return a.Day.Compare(b.Day) })
	for i := range dates {
		slices.SortStableFunc(dates[i].Cards, func(a, b card) int {
			if (a.VerifiedPage != "") == (b.VerifiedPage != "") {
				return 0
			}
			if a.VerifiedPage != "" {
				return -1
			}
			return 1
		})
	}
	return dates
}
