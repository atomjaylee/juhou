package main

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
	"github.com/atomjaylee/juhou/internal/tmdb"
)

type card struct {
	catalog.Item
	Platforms     []platformEntry
	TMDBURL       string
	EpisodeRange  string
	UpdateState   string
	PremiereTimes []platformEntry
	Digital       bool
	Rescheduled   []platformEntry
	EpisodeSource string
}

func (c *card) useArtwork(a tmdb.Artwork) {
	if c.TMDBURL != "" {
		return
	}
	if poster := a.URL(); poster != "" {
		if c.Poster != "" {
			c.Fallback = c.Poster
		}
		c.Poster = poster
		c.TMDBURL = "https://www.themoviedb.org/movie/" + strconv.FormatInt(a.ID, 10)
	}
}

type platformEntry struct {
	ID, Name, Logo, Page, Date string
}

type dateGroup struct {
	Label string
	Day   time.Time
	Cards []card
}

type datedCard struct {
	card
	day    time.Time
	label  string
	minute int
}

type sourceStatus struct {
	Name, Logo, URL, Status, Updated string
}

type pageView struct {
	Movies, Theater  bool
	Dated            []dateGroup
	Waiting, Showing []card
	Sources          []sourceStatus
	Calendar         *dramaCalendar
	MovieCalendar    *dramaCalendar
	ScheduleStatus   string
	DigitalStatus    string
}

type listing struct {
	catalog.Item
	platform platformEntry
	checked  time.Time
}

// The official listings for 四渡 identify the same film by plot and official trailers.
var confirmedMatches = map[string]string{
	"iqiyi/4879274042147200":           "四渡",
	"youku-movie/ceda4323c0f44a5f883f": "四渡",
	"mango/823515":                     "四渡",
}

func sameWork(a, b listing) bool {
	if a.platform.ID == b.platform.ID || a.Movie != b.Movie || a.Title != b.Title {
		return false
	}
	if match := confirmedMatches[a.platform.ID+"/"+a.ID]; match != "" && match == confirmedMatches[b.platform.ID+"/"+b.ID] {
		return true
	}
	shared := map[string]bool{}
	for _, actor := range a.Cast {
		if actor != "" && slices.Contains(b.Cast, actor) {
			shared[actor] = true
		}
	}
	return len(shared) >= 2
}

func mergeListings(rows []listing) [][]listing {
	type platformTitle struct{ platform, title string }
	counts := map[platformTitle]int{}
	for _, row := range rows {
		counts[platformTitle{row.platform.ID, row.Title}]++
	}
	var groups [][]listing
	for _, row := range rows {
		if counts[platformTitle{row.platform.ID, row.Title}] != 1 {
			groups = append(groups, []listing{row})
			continue
		}
		match := -1
		for i, group := range groups {
			if slices.ContainsFunc(group, func(member listing) bool {
				return counts[platformTitle{member.platform.ID, member.Title}] != 1 || !sameWork(member, row)
			}) {
				continue
			}
			if match != -1 { // Multiple candidates: leave this one separate.
				match = -1
				break
			}
			match = i
		}
		if match == -1 {
			groups = append(groups, []listing{row})
		} else {
			groups[match] = append(groups[match], row)
		}
	}
	return groups
}

func buildView(snapshots []snapshot, movies bool, now time.Time) pageView {
	v := pageView{Movies: movies}
	var rows []listing
	for i, snap := range snapshots {
		src := sources[i]
		if (movies && !src.movies) || (!movies && !src.drama) {
			continue
		}
		logo := "/logos/" + strings.TrimSuffix(src.id, "-movie") + ".png"
		status := sourceStatus{Name: src.name, Logo: logo, URL: src.url, Status: snap.Status}
		reference := now
		if snap.LastSuccess != nil {
			reference = *snap.LastSuccess
			status.Updated = reference.In(catalog.Beijing).Format("01月02日 15:04")
		}
		v.Sources = append(v.Sources, status)
		for _, item := range snap.Items {
			if item.Movie != movies || (movies && item.Date == "") {
				continue
			}
			rows = append(rows, listing{Item: item, platform: platformEntry{src.id, src.name, logo, item.Page, item.Date}, checked: reference})
		}
	}
	var dated []datedCard
	for _, group := range mergeListings(rows) {
		c := datedCard{card: card{Item: group[0].Item}}
		for _, row := range group {
			if row.MovieRescheduled {
				adjusted := row.platform
				adjusted.Date = row.ReplacementDate
				c.Rescheduled = append(c.Rescheduled, adjusted)
			} else {
				c.Platforms = append(c.Platforms, row.platform)
			}
			if c.Poster == "" && row.Poster != "" {
				c.Poster, c.Fallback = row.Poster, row.Fallback
			} else if c.TMDBURL != "" && c.Fallback == "" {
				c.Fallback = row.Poster
			}
			c.useArtwork(tmdb.ForItem(row.platform.ID, row.Item))
			day, label, minute := catalog.TimelineDate(row.Date, row.checked)
			if !day.IsZero() && (c.day.IsZero() || day.Before(c.day) || (day.Equal(c.day) && minute < c.minute)) {
				c.day, c.label, c.minute = day, label, minute
			}
		}
		if c.day.IsZero() {
			v.Waiting = append(v.Waiting, c.card)
		} else {
			dated = append(dated, c)
		}
	}
	slices.SortStableFunc(dated, func(a, b datedCard) int {
		if order := a.day.Compare(b.day); order != 0 {
			return order
		}
		return cmp.Compare(a.minute, b.minute)
	})
	var previous time.Time
	for _, c := range dated {
		if !c.day.Equal(previous) {
			v.Dated = append(v.Dated, dateGroup{Label: c.label, Day: c.day})
			previous = c.day
		}
		group := &v.Dated[len(v.Dated)-1]
		if len(c.label) > len(group.Label) && c.label == c.day.Format("2006年1月2日") {
			group.Label = c.label
		}
		group.Cards = append(group.Cards, c.card)
	}
	return v
}

type dramaCalendar struct {
	Days                                      []calendarDay
	Selected                                  calendarDay
	WeekLabel, PreviousURL, NextURL, TodayURL string
	Spotlight                                 *card
	Remaining                                 []card
}

type calendarDay struct {
	URL, Label, Weekday, Number string
	Current, Today              bool
	Cards                       []card
}

func calendarFor(groups []dateGroup, now time.Time, requested string) *dramaCalendar {
	calendar := calendarByDate(groups, now, requested, 7, "/?date=")
	calendar.Spotlight, calendar.Remaining = spotlightFor(calendar.Selected.Cards)
	return calendar
}

func calendarByDate(groups []dateGroup, now time.Time, requested string, lookback int, linkBase string) *dramaCalendar {
	local := now.In(catalog.Beijing)
	today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, catalog.Beijing)
	weekStart := func(day time.Time) time.Time { return day.AddDate(0, 0, -(int(day.Weekday())+6)%7) }
	start, end := weekStart(today.AddDate(0, 0, -lookback)), weekStart(today.AddDate(0, 0, 7)).AddDate(0, 0, 6)
	byDay := map[string][]card{}
	for _, group := range groups {
		key := group.Day.Format(time.DateOnly)
		byDay[key] = append(byDay[key], group.Cards...)
		if group.Day.Before(start) {
			start = weekStart(group.Day)
		}
		if group.Day.After(end) {
			end = weekStart(group.Day).AddDate(0, 0, 6)
		}
	}
	selected := today
	if day, err := time.ParseInLocation(time.DateOnly, requested, catalog.Beijing); err == nil && !day.Before(start) && !day.After(end) {
		selected = day
	}
	link := func(day time.Time) string { return linkBase + day.Format(time.DateOnly) }
	shownStart := weekStart(selected)
	shownEnd := shownStart.AddDate(0, 0, 6)
	weekdays := [...]string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"}
	startLabel := shownStart.Format("01/02")
	if shownEnd.Year() != shownStart.Year() {
		startLabel = shownStart.Format("2006/01/02")
	}
	calendar := &dramaCalendar{WeekLabel: startLabel + " – " + shownEnd.Format("01/02"), TodayURL: link(today)}
	for day := shownStart; !day.After(shownEnd); day = day.AddDate(0, 0, 1) {
		d := calendarDay{URL: link(day), Label: day.Format("1月2日"), Number: day.Format("2"), Weekday: weekdays[day.Weekday()], Current: day.Equal(selected), Today: day.Equal(today), Cards: byDay[day.Format(time.DateOnly)]}
		calendar.Days = append(calendar.Days, d)
		if d.Current {
			calendar.Selected = d
		}
	}
	if shownStart.After(start) {
		calendar.PreviousURL = link(shownStart.AddDate(0, 0, -7))
	}
	if shownEnd.Before(end) {
		calendar.NextURL = link(shownStart.AddDate(0, 0, 7))
	}
	return calendar
}

func spotlightFor(cards []card) (*card, []card) {
	index := -1
	for i, c := range cards {
		if c.Page == "" || (c.Poster == "" && c.Backdrop == "") {
			continue
		}
		if index == -1 || (cards[index].UpdateState == "" && c.UpdateState != "") {
			index = i
		}
	}
	if index == -1 {
		return nil, cards
	}
	spotlight := cards[index]
	return &spotlight, slices.Delete(slices.Clone(cards), index, index+1)
}

func buildTheater(snap snapshot, now time.Time) pageView {
	const logo = "/logos/maoyan.png"
	status := sourceStatus{Name: theaterSource.name, Logo: logo, URL: "https://m.maoyan.com/", Status: snap.Status}
	if snap.LastSuccess != nil {
		status.Updated = snap.LastSuccess.In(catalog.Beijing).Format("01月02日 15:04")
	}
	v := pageView{Movies: true, Theater: true, Sources: []sourceStatus{status}}
	day := now.In(catalog.Beijing).Format(time.DateOnly)
	for _, item := range snap.Items {
		if item.ScreeningDay == day {
			c := card{Item: item, Platforms: []platformEntry{{theaterSource.id, theaterSource.name, logo, item.Page, item.Date}}}
			c.useArtwork(tmdb.ForItem(theaterSource.id, item))
			v.Showing = append(v.Showing, c)
		}
	}
	return v
}
