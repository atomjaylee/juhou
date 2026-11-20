package main

import (
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
	"github.com/atomjaylee/juhou/internal/iqiyi"
)

func verifyDigitalMovies(ctx context.Context, client *http.Client, items []catalog.Item, now time.Time) ([]catalog.Item, error) {
	out := make([]catalog.Item, 0, len(items))
	seen := map[int64]bool{}
	var failures []int64
	var firstError error
	for _, item := range items {
		day, _, _ := catalog.TimelineDate(item.Date, now)
		if day.After(now) {
			out = append(out, item)
			continue
		}
		if seen[item.TMDBID] {
			continue
		}
		seen[item.TMDBID] = true
		checked, ok, err := iqiyi.VerifyMainlandMovie(ctx, client, item, now)
		if err != nil {
			item.VerificationFailed = true
			failures = append(failures, item.TMDBID)
			if firstError == nil {
				firstError = err
			}
		} else if ok {
			item = checked
		}
		out = append(out, item)
	}
	if len(failures) != 0 {
		return out, &catalog.PartialError{FailedIDs: failures, Err: firstError}
	}
	return out, nil
}

func retainVerifiedMovies(items []catalog.Item, previous snapshot, now time.Time) []catalog.Item {
	for i := range items {
		if !items[i].VerificationFailed {
			continue
		}
		idx := slices.IndexFunc(previous.Items, func(p catalog.Item) bool {
			return p.TMDBID == items[i].TMDBID && p.VerifiedPage != ""
		})
		if idx >= 0 {
			old := previous.Items[idx]
			items[i].VerifiedPage, items[i].FilmAccess = old.VerifiedPage, old.FilmAccess
			items[i].DigitalDate, items[i].Date = items[i].Date, old.Date
		}
	}
	oldest := now.In(catalog.Beijing).AddDate(0, 0, -movieLookback).Format(time.DateOnly)
	for _, item := range previous.Items {
		day, _, _ := catalog.TimelineDate(item.Date, now)
		if item.VerifiedPage == "" || day.IsZero() || day.After(now) || day.Format(time.DateOnly) < oldest {
			continue
		}
		if !slices.ContainsFunc(items, func(current catalog.Item) bool { return current.TMDBID == item.TMDBID && !current.VerificationFailed }) {
			if !slices.ContainsFunc(items, func(current catalog.Item) bool { return current.TMDBID == item.TMDBID && current.Date == item.Date }) {
				item.VerificationFailed = true
				items = append(items, item)
			}
		}
	}
	return items
}

// TMDB-only entries remain visibly unconfirmed. If a platform also supplied
// a schedule for the same film, retain its time and the distinct playback link.
func mergeDigitalCalendar(dates []dateGroup, digital snapshot, now time.Time) []dateGroup {
	oldest := now.In(catalog.Beijing).AddDate(0, 0, -movieLookback).Format(time.DateOnly)
	for _, item := range digital.Items {
		day, label, _ := catalog.TimelineDate(item.Date, now)
		if day.IsZero() || day.Format(time.DateOnly) < oldest {
			continue
		}
		if digital.Status == "stale" || digital.Status == "disabled" {
			item.VerificationFailed = true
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
		c.VerificationFailed = item.VerificationFailed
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
