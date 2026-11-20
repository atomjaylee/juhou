package main

import (
	"slices"
	"strings"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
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
	live := map[string]bool{}
	for _, item := range current {
		if item.Movie && item.Date != "" {
			live[item.ID] = true
		}
	}
	for _, item := range previous.Items {
		if !item.Movie || live[item.ID] {
			continue
		}
		day, _, minute := catalog.TimelineDate(item.Date, *previous.LastSuccess)
		key := day.Format(time.DateOnly)
		if day.IsZero() || key < oldest || key > today || (minute < 24*60 && now.Before(day.Add(time.Duration(minute)*time.Minute))) {
			continue
		}
		item.Date = day.Format("2006年1月2日")
		if minute < 24*60 {
			item.Date += " " + day.Add(time.Duration(minute)*time.Minute).Format("15:04")
		}
		item.MovieHistory = true
		current = append(current, item)
		live[item.ID] = true
	}
	return current
}

// The first archived release was verified against all three official listings
// before this history was added. These are scheduled dates, not playback proof.
var initialMovieHistory = map[string]catalog.Item{
	"iqiyi":       {ID: "4879274042147200", Title: "四渡", Movie: true, MovieHistory: true, Date: "2026年11月20日", Page: "https://www.iqiyi.com/v_1ut79augwv4.html"},
	"youku-movie": {ID: "ceda4323c0f44a5f883f", Title: "四渡", Movie: true, MovieHistory: true, Date: "2026年11月20日 10:00", Page: "https://v.youku.com/video?s=ceda4323c0f44a5f883f"},
	"mango":       {ID: "823515", Title: "四渡", Movie: true, MovieHistory: true, Date: "2026年11月20日 10:00", Page: "https://www.mgtv.com/b/823515"},
}

func buildStreaming(snapshots []snapshot, digital snapshot, now time.Time, requested string) pageView {
	byDay := map[time.Time][]snapshot{}
	local := now.In(catalog.Beijing)
	oldest := local.AddDate(0, 0, -movieLookback).Format(time.DateOnly)
	for i, snap := range snapshots {
		if !sources[i].movies {
			continue
		}
		items := snap.Items
		if seed, ok := initialMovieHistory[sources[i].id]; ok && !slices.ContainsFunc(items, func(item catalog.Item) bool { return item.ID == seed.ID && item.Date != "" }) {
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
	v := buildView(snapshots, true, now)
	v.DigitalStatus = digital.Status
	v.MovieCalendar = calendarByDate(dates, now, strings.TrimSpace(requested), movieLookback, "/?tab=movies&section=streaming&date=")
	return v
}
