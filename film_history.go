package main

import (
	"slices"
	"strings"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
	"github.com/atomjaylee/juhou/internal/rules"
)

const movieLookback = 14

var overseasMoviePlatformLogos = map[string]string{
	"Netflix":     "/logos/netflix.png",
	"Apple TV+":   "/logos/apple-tv-plus.png",
	"Disney+":     "/logos/disney-plus.png",
	"Prime Video": "/logos/prime-video.png",
	"Max":         "/logos/max.png",
	"Hulu":        "/logos/hulu.png",
	"Paramount+":  "/logos/paramount-plus.png",
	"Peacock":     "/logos/peacock.png",
}

type moviePlatformLogo struct {
	Name string `json:"name"`
	Logo string `json:"logo"`
}

func (c card) MoviePlatformLogos() []moviePlatformLogo {
	if !c.Movie || (c.Region != "OVERSEAS" && c.Region != "US") {
		return nil
	}
	var logos []moviePlatformLogo
	for _, p := range c.Platforms {
		if p.Logo != "" {
			logos = append(logos, moviePlatformLogo{Name: p.Name, Logo: p.Logo})
		}
	}
	return logos
}

func (c card) FilmAccessLabel() string {
	if c.Region == "US" {
		if c.FilmAccess != "" {
			return "美区 · " + c.FilmAccess
		}
		return "美区 · 官方排期"
	}
	const streaming = "海外流媒体"
	if !strings.HasPrefix(c.FilmAccess, streaming+" · ") || len(c.Platforms) == 0 {
		return c.FilmAccess
	}
	var unmarked []string
	for _, p := range c.Platforms {
		if p.Logo == "" {
			unmarked = append(unmarked, p.Name)
		}
	}
	if len(unmarked) == 0 {
		return streaming
	}
	return streaming + " · " + strings.Join(unmarked, " / ")
}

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
	return buildStreamingWithOverseas(snapshots, digital, snapshot{}, now, requested, netflix...)
}

func buildStreamingWithOverseas(snapshots []snapshot, digital, overseasDigital snapshot, now time.Time, requested string, netflix ...snapshot) pageView {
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
	seenTMDB := map[int64]bool{}
	for _, g := range dates {
		for _, c := range g.Cards {
			if c.TMDBID > 0 {
				seenTMDB[c.TMDBID] = true
			}
		}
	}
	for _, item := range overseasDigital.Items {
		if !item.Movie || (item.TMDBID > 0 && seenTMDB[item.TMDBID]) {
			continue
		}
		day, label, _ := catalog.TimelineDate(item.Date, now)
		if day.IsZero() || day.Format(time.DateOnly) < oldest {
			continue
		}
		platforms := item.Platforms
		if len(platforms) == 0 {
			if names, ok := strings.CutPrefix(item.FilmAccess, "海外流媒体 · "); ok {
				platforms = strings.Split(names, " / ")
			}
		}
		c := card{
			Item:         item,
			TMDBURL:      item.Page,
			Digital:      true,
			Overseas:     true,
			RegionLabel:  "海外数字发行",
			NetworkLabel: strings.Join(platforms, " / "),
		}
		for _, p := range platforms {
			c.Platforms = append(c.Platforms, platformEntry{ID: strings.ToLower(p), Name: p, Logo: overseasMoviePlatformLogos[p], Date: item.Date})
		}
		enrichCardMeta(&c)
		idx := slices.IndexFunc(dates, func(g dateGroup) bool { return g.Day.Equal(day) })
		if idx < 0 {
			dates = append(dates, dateGroup{Day: day, Label: label})
			idx = len(dates) - 1
		}
		dates[idx].Cards = append(dates[idx].Cards, c)
	}
	v := pageView{Movies: true, DigitalStatus: digital.Status, OverseasDigitalStatus: overseasDigital.Status}
	for _, snap := range netflix {
		v.Sources = append(v.Sources, netflixStatus(snap))
		for _, item := range snap.Items {
			if !item.Movie || (item.TMDBID > 0 && seenTMDB[item.TMDBID]) {
				continue
			}
			day, c, ok := netflixCard(item, now, snap.Status == "stale")
			if !ok {
				continue
			}
			enrichCardMeta(&c)
			i := slices.IndexFunc(dates, func(group dateGroup) bool { return group.Day.Equal(day) })
			if i < 0 {
				dates = append(dates, dateGroup{Day: day, Label: day.Format("1月2日")})
				i = len(dates) - 1
			}
			dates[i].Cards = append(dates[i].Cards, c)
		}
	}
	for i := range dates {
		for j := range dates[i].Cards {
			enrichCardMeta(&dates[i].Cards[j])
		}
	}
	slices.SortFunc(dates, func(a, b dateGroup) int { return a.Day.Compare(b.Day) })
	for i, snap := range snapshots {
		if sources[i].movies {
			v.Sources = append(v.Sources, statusFor(sources[i], snap))
		}
	}
	cal := calendarByDate(dates, now, strings.TrimSpace(requested), movieLookback, "/?tab=movies&section=streaming&date=")
	v.Dated = dates
	v.MovieCalendar = cal
	if len(cal.Selected.Cards) == 0 && len(dates) > 0 {
		selectedDay, _ := time.ParseInLocation(time.DateOnly, strings.TrimPrefix(cal.Selected.URL, "/?tab=movies&section=streaming&date="), catalog.Beijing)
		var best *dateGroup
		var bestDist time.Duration
		for i := range dates {
			if len(dates[i].Cards) == 0 {
				continue
			}
			dist := dates[i].Day.Sub(selectedDay).Abs()
			if best == nil || dist < bestDist {
				best, bestDist = &dates[i], dist
			}
		}
		if best != nil {
			v.NearestDateURL = "/?tab=movies&section=streaming&date=" + best.Day.Format(time.DateOnly)
			v.NearestDateLabel = best.Day.Format("1月2日")
			v.NearestDateCount = len(best.Cards)
		}
	}
	return v
}
