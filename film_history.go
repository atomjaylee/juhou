package main

import (
	"slices"
	"strings"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
	"github.com/atomjaylee/juhou/internal/rules"
)

const movieLookback = 14

// Carry forward the most recent known schedule for films that dropped out of
// the upcoming feed. A vanished future listing is not evidence of a release.
func rememberMovieSchedules(current []catalog.Item, previous snapshot, now time.Time) []catalog.Item {
	if previous.LastSuccess == nil {
		return current
	}
	today := now.In(catalog.Beijing).Format(time.DateOnly)
	oldest := now.In(catalog.Beijing).AddDate(0, 0, -movieLookback).Format(time.DateOnly)
	live := map[string]string{}
	for _, item := range current {
		if item.Movie && !item.MovieHistory {
			live[item.ID], _, _ = preciseFilmDate(item.Date, now)
		}
	}
	type identity struct{ id, date string }
	seen := map[identity]bool{}
	for _, item := range previous.Items {
		if !item.Movie {
			continue
		}
		date, day, timed := preciseFilmDate(item.Date, *previous.LastSuccess)
		key, next := day.Format(time.DateOnly), live[item.ID]
		id := identity{item.ID, date}
		if date == "" || key < oldest || next == date || seen[id] {
			continue
		}
		if next != "" && !item.MovieHistory {
			_, nextTime, nextTimed := preciseFilmDate(next, now)
			if key == nextTime.Format(time.DateOnly) && (!timed || !nextTimed) {
				// Adding or removing only clock precision is not a confirmed date change.
				continue
			}
		}
		if next != "" {
			item.MovieRescheduled, item.ReplacementDate = true, next
		} else if !item.MovieRescheduled && (key > today || (timed && now.Before(day))) {
			continue
		}
		item.Date, item.MovieHistory = date, true
		current = append(current, item)
		seen[id] = true
	}
	return current
}

func preciseFilmDate(label string, reference time.Time) (string, time.Time, bool) {
	day, _, minute := catalog.TimelineDate(label, reference)
	if day.IsZero() {
		return "", day, false
	}
	if minute == 24*60 {
		return day.Format("2006年1月2日"), day, false
	}
	day = day.Add(time.Duration(minute) * time.Minute)
	return day.Format("2006年1月2日 15:04"), day, true
}

func buildStreaming(snapshots []snapshot, digital snapshot, now time.Time, requested string, netflix ...snapshot) pageView {
	byDay := map[time.Time][]snapshot{}
	local := now.In(catalog.Beijing)
	oldest := local.AddDate(0, 0, -movieLookback).Format(time.DateOnly)
	for i, snap := range snapshots {
		if !sources[i].movies {
			continue
		}
		items := snap.Items
		if seed, ok := rules.MovieHistory(sources[i].id); ok && !slices.ContainsFunc(items, func(item catalog.Item) bool { return item.ID == seed.ID && item.Date != "" }) {
			day, _, minute := catalog.TimelineDate(seed.Date, now)
			if day.Format(time.DateOnly) >= oldest && !day.After(now) && (minute == 24*60 || !now.Before(day.Add(time.Duration(minute)*time.Minute))) {
				items = append(slices.Clone(items), seed)
			}
		}
		ref := now
		if snap.LastSuccess != nil {
			ref = *snap.LastSuccess
		}
		for _, item := range items {
			if !item.Movie {
				continue
			}
			day, _, _ := catalog.TimelineDate(item.Date, ref)
			if day.IsZero() || day.Format(time.DateOnly) < oldest {
				continue
			}
			if byDay[day] == nil {
				byDay[day] = slices.Clone(snapshots)
				for j := range byDay[day] {
					byDay[day][j].Items = nil
				}
			}
			byDay[day][i].Items = append(byDay[day][i].Items, item)
		}
	}
	var dates []dateGroup
	for _, daily := range byDay {
		dates = append(dates, buildView(daily, true, now).Dated...)
	}
	dates = mergeDigitalCalendar(dates, digital, now)
	v := pageView{Movies: true, DigitalStatus: digital.Status}
	for _, snap := range netflix {
		v.Sources = append(v.Sources, netflixStatus(snap))
		for _, item := range snap.Items {
			if !item.Movie {
				continue
			}
			day, c, ok := netflixCard(item, now, snap.Status == "stale")
			if !ok {
				continue
			}
			i := slices.IndexFunc(dates, func(group dateGroup) bool { return group.Day.Equal(day) })
			if i < 0 {
				dates = append(dates, dateGroup{Day: day, Label: day.Format("1月2日")})
				i = len(dates) - 1
			}
			dates[i].Cards = append(dates[i].Cards, c)
		}
	}
	for i, snap := range snapshots {
		if sources[i].movies {
			v.Sources = append(v.Sources, statusFor(sources[i], snap))
		}
	}
	v.MovieCalendar = calendarByDate(dates, now, strings.TrimSpace(requested), movieLookback, "/?tab=movies&section=streaming&date=")
	return v
}
