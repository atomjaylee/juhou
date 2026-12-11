package main

import (
	"cmp"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
	"github.com/atomjaylee/juhou/internal/emby"
	"github.com/atomjaylee/juhou/internal/moviepilot"
	"github.com/atomjaylee/juhou/internal/rules"
	"github.com/atomjaylee/juhou/internal/tmdb"
)

type card struct {
	catalog.Item
	Platforms        []platformEntry
	TMDBURL          string
	PanSearchHref    string
	EpisodeRange     string
	UpdateState      string
	PremiereTimes    []platformEntry
	Digital          bool
	Rescheduled      []platformEntry
	EpisodeSource    string
	Overseas         bool
	RegionLabel      string
	NetworkLabel     string
	WorkKey          string
	Followed         bool
	Returning        bool
	ReleaseNote      string
	RatingText       string
	GenresText       string
	ScheduleData     string
	SeasonDetailJSON string
	WatchedEp        int
	UnwatchedCount   int
	NextAirLabel     string
	NextAirDay       string
	ReleaseStage     string
	ReleaseDay       string
	AiredMaxEp       int
	MPSubscribed     bool
	MPSubID          int
	MPState          string
	MPStartEp        int
	MPTotalEp        int
	MPLackEp         int
	MPDownloadedEp   int
	MPAiredLack      int
	MPBestVersion    bool
	MPQuality        string
	DoubanTotalEp    int
	EmbyConfigured   bool
	EmbyInLibrary    bool
	EmbyItemID       string
	EmbyEpCount      int
	EmbyAiredLack    int
	EmbyRemaining    int
	EmbyResolution   string
	EmbyHasZhSub     bool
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

func (c card) detailCast() []catalog.CastMember {
	members := c.CastDetails
	if len(members) == 0 {
		for _, name := range c.CastNames() {
			members = append(members, catalog.CastMember{Name: name})
		}
	}
	return castWithLocalAvatars(members)
}

func castWithLocalAvatars(members []catalog.CastMember) []catalog.CastMember {
	cast := slices.Clone(members)
	for i := range cast {
		cast[i].Avatar = posterProxyURL(cast[i].Avatar, false)
	}
	return cast
}

type platformEntry struct {
	ID, Name, Logo, Page, Date string
}

type dateGroup struct {
	Label      string
	DayNum     string
	MonthShort string
	Weekday    string
	Relative   string
	Day        time.Time
	Today      bool
	Cards      []card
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
	Movies, Theater       bool
	MovieRadar            bool
	MovieTrending         bool
	MovieLists            bool
	MovieRadarCards       []card
	Premieres             bool
	Following             bool
	Settings              bool
	ConfigPath            string
	TMDBConfigured        bool
	TMDBSource            string
	TMDBTokenMask         string
	MPSource              string
	MPUsername            string
	EmbySource            string
	AuthEnabled           bool
	AuthSource            string
	Dated                 []dateGroup
	UpcomingPremieres     []dateGroup
	RecentPremieres       []dateGroup
	PremiereTotal         int
	FollowingMissing      []card
	FollowingToday        []card
	FollowingUpcoming     []card
	FollowingRecent       []card
	FollowingOther        []card
	FollowingTotal        int
	MPConfigured          bool
	MPStatus              string
	MPURL                 string
	MPLastSync            string
	MPLastError           string
	MPSubCount            int
	MPLackTotal           int
	MPDownloads           []moviepilot.DownloadTask
	EmbyConfigured        bool
	EmbyStatus            string
	EmbyURL               string
	EmbyServerName        string
	EmbyServerID          string
	EmbyLastSync          string
	EmbyLastError         string
	EmbySeriesCount       int
	EmbyMovieCount        int
	Waiting, Showing      []card
	Sources               []sourceStatus
	Calendar              *dramaCalendar
	MovieCalendar         *dramaCalendar
	ScheduleStatus        string
	OverseasStatus        string
	DigitalStatus         string
	OverseasDigitalStatus string
	DramaScope            string
	DramaScopeDomesticURL string
	DramaScopeOverseasURL string
	Excluded              []rules.Exclusion
	HiddenWorks           []hiddenWork
	NearestDateURL        string
	NearestDateLabel      string
	NearestDateCount      int
}

type listing struct {
	catalog.Item
	platform platformEntry
	checked  time.Time
}

func sameWork(a, b listing) bool {
	if a.platform.ID == b.platform.ID || a.Movie != b.Movie || a.Title != b.Title {
		return false
	}
	if match := rules.Match(a.platform.ID + "/" + a.ID); match != "" && match == rules.Match(b.platform.ID+"/"+b.ID) {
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

func statusFor(src source, snap snapshot) sourceStatus {
	status := sourceStatus{Name: src.name, Logo: "/logos/" + strings.TrimSuffix(src.id, "-movie") + ".png", URL: src.url, Status: snap.Status}
	if snap.LastSuccess != nil {
		status.Updated = snap.LastSuccess.In(catalog.Beijing).Format("01月02日 15:04")
	}
	return status
}

func buildView(snapshots []snapshot, movies bool, now time.Time) pageView {
	v := pageView{Movies: movies}
	var rows []listing
	for i, snap := range snapshots {
		src := sources[i]
		if (movies && !src.movies) || (!movies && !src.drama) {
			continue
		}
		status := statusFor(src, snap)
		logo := status.Logo
		reference := now
		if snap.LastSuccess != nil {
			reference = *snap.LastSuccess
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
	Current, Today, HasFollow   bool
	Cards                       []card
}

func calendarFor(groups []dateGroup, now time.Time, requested string) *dramaCalendar {
	return calendarForScope(groups, now, requested, "all")
}

func calendarForScope(groups []dateGroup, now time.Time, requested, scope string) *dramaCalendar {
	linkBase := "/?date="
	if scope == "domestic" || scope == "overseas" {
		linkBase = "/?scope=" + scope + "&date="
	}
	calendar := calendarByDate(groups, now, requested, 7, linkBase)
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
			c := card{
				Item:         item,
				ReleaseStage: "theater",
				Platforms:    []platformEntry{{theaterSource.id, theaterSource.name, logo, item.Page, item.Date}},
			}
			c.useArtwork(tmdb.ForItem(theaterSource.id, item))
			enrichCardMeta(&c)
			v.Showing = append(v.Showing, c)
		}
	}
	return v
}

func mergeMovieRadarCard(dst *card, src card) {
	// Merge platforms (deduplicated by ID, keeping order).
	havePlat := map[string]bool{}
	for _, p := range dst.Platforms {
		havePlat[p.ID] = true
	}
	for _, p := range src.Platforms {
		if !havePlat[p.ID] {
			havePlat[p.ID] = true
			dst.Platforms = append(dst.Platforms, p)
		}
	}
	// Merge rescheduled entries.
	haveRes := map[string]bool{}
	for _, p := range dst.Rescheduled {
		haveRes[p.ID] = true
	}
	for _, p := range src.Rescheduled {
		if !haveRes[p.ID] {
			haveRes[p.ID] = true
			dst.Rescheduled = append(dst.Rescheduled, p)
		}
	}
	// Prefer HD over upcoming.
	if dst.ReleaseStage == "upcoming" && src.ReleaseStage == "hd" {
		dst.ReleaseStage = "hd"
		dst.ReleaseDay = src.ReleaseDay
		dst.NextAirLabel = ""
		if src.Date != "" {
			dst.Date = src.Date
		}
	} else if dst.ReleaseStage == src.ReleaseStage && src.ReleaseDay != "" && (dst.ReleaseDay == "" || src.ReleaseDay < dst.ReleaseDay) {
		dst.ReleaseDay = src.ReleaseDay
	}
	if dst.Date == "" || (len(src.Date) > len(dst.Date) && strings.Contains(src.Date, ":")) {
		dst.Date = src.Date
	}
	// Fill richer metadata.
	if dst.TMDBID == 0 && src.TMDBID > 0 {
		dst.TMDBID = src.TMDBID
		dst.TMDBURL = src.TMDBURL
		dst.WorkKey = workKeyForItem(dst.Item)
	}
	if dst.TMDBURL == "" && src.TMDBURL != "" {
		dst.TMDBURL = src.TMDBURL
	}
	if dst.Poster == "" && src.Poster != "" {
		dst.Poster = src.Poster
	} else if dst.Fallback == "" && src.Poster != "" && src.Poster != dst.Poster {
		dst.Fallback = src.Poster
	}
	if dst.Backdrop == "" && src.Backdrop != "" {
		dst.Backdrop = src.Backdrop
	}
	if dst.Overview == "" && src.Overview != "" {
		dst.Overview = src.Overview
	}
	if dst.VoteAverage == 0 && src.VoteAverage > 0 {
		dst.VoteAverage = src.VoteAverage
		dst.RatingText = src.RatingText
	}
	if len(dst.Genres) == 0 && len(src.Genres) > 0 {
		dst.Genres = src.Genres
		dst.GenresText = src.GenresText
	}
	if dst.Year == 0 && src.Year > 0 {
		dst.Year = src.Year
	}
	if dst.VerifiedPage == "" && src.VerifiedPage != "" {
		dst.VerifiedPage = src.VerifiedPage
		dst.FilmAccess = src.FilmAccess
	}
	if dst.Page == "" && src.Page != "" {
		dst.Page = src.Page
	}
	if dst.FilmAccess == "" && src.FilmAccess != "" {
		dst.FilmAccess = src.FilmAccess
	}
}

func buildMovieRadar(snapshots []snapshot, digital, overseasDigital snapshot, now time.Time, extras ...snapshot) pageView {
	base := buildStreamingWithOverseas(snapshots, digital, overseasDigital, now, "", extras...)
	local := now.In(catalog.Beijing)
	today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, catalog.Beijing)
	cutoff := today.AddDate(0, 0, -30)

	byTMDB := map[int64]int{}
	byTitle := map[string]int{}
	byWorkKey := map[string]int{}
	var cards []card

	for _, g := range base.Dated {
		if g.Day.Before(cutoff) {
			continue
		}
		dayStr := g.Day.Format(time.DateOnly)
		isUpcoming := g.Day.After(today)
		for _, c := range g.Cards {
			enrichCardMeta(&c)
			c.ReleaseDay = dayStr
			if isUpcoming {
				c.ReleaseStage = "upcoming"
				c.NextAirLabel = daysLabel(g.Day, today)
			} else {
				c.ReleaseStage = "hd"
			}
			if c.RegionLabel == "" {
				if c.Region == "OVERSEAS" || c.Region == "US" {
					c.RegionLabel = "海外"
				} else {
					c.RegionLabel = "华语"
				}
			}
			if c.Date == "" || !strings.Contains(c.Date, ":") {
				for _, p := range c.Platforms {
					if p.Date != "" && (c.Date == "" || (strings.Contains(p.Date, ":") && !strings.Contains(c.Date, ":"))) {
						c.Date = p.Date
					}
				}
				if c.Date == "" {
					c.Date = g.Day.Format("1月2日")
				}
			}

			normTitle := normalizeMPTitle(c.Title)
			mergeIdx := -1
			if c.TMDBID > 0 {
				if idx, ok := byTMDB[c.TMDBID]; ok {
					mergeIdx = idx
				}
			}
			if mergeIdx == -1 && c.WorkKey != "" {
				if idx, ok := byWorkKey[c.WorkKey]; ok {
					mergeIdx = idx
				}
			}
			if mergeIdx == -1 && normTitle != "" {
				if idx, ok := byTitle[normTitle]; ok {
					existing := cards[idx]
					if c.TMDBID == 0 || existing.TMDBID == 0 || c.TMDBID == existing.TMDBID {
						mergeIdx = idx
					}
				}
			}

			if mergeIdx >= 0 {
				mergeMovieRadarCard(&cards[mergeIdx], c)
				if cards[mergeIdx].TMDBID > 0 {
					byTMDB[cards[mergeIdx].TMDBID] = mergeIdx
				}
				if cards[mergeIdx].WorkKey != "" {
					byWorkKey[cards[mergeIdx].WorkKey] = mergeIdx
				}
				continue
			}

			idx := len(cards)
			cards = append(cards, c)
			if c.TMDBID > 0 {
				byTMDB[c.TMDBID] = idx
			}
			if c.WorkKey != "" {
				byWorkKey[c.WorkKey] = idx
			}
			if normTitle != "" {
				byTitle[normTitle] = idx
			}
		}
	}

	slices.SortStableFunc(cards, func(a, b card) int {
		aUp := a.ReleaseStage == "upcoming"
		bUp := b.ReleaseStage == "upcoming"
		if aUp != bUp {
			if aUp {
				return 1
			}
			return -1
		}
		if aUp {
			if c := cmp.Compare(a.ReleaseDay, b.ReleaseDay); c != 0 {
				return c
			}
		} else {
			if c := cmp.Compare(b.ReleaseDay, a.ReleaseDay); c != 0 {
				return c
			}
		}
		if c := cmp.Compare(b.VoteAverage, a.VoteAverage); c != 0 {
			return c
		}
		return strings.Compare(a.Title, b.Title)
	})

	base.MovieRadar = true
	base.MovieRadarCards = cards
	base.MovieCalendar = nil
	return base
}

func buildTrendingMovies(snap snapshot, now time.Time) pageView {
	v := pageView{
		Movies:                true,
		MovieTrending:         true,
		OverseasDigitalStatus: snap.Status,
	}
	seen := map[int64]bool{}
	for _, item := range snap.Items {
		if item.TMDBID > 0 && seen[item.TMDBID] {
			continue
		}
		if item.TMDBID > 0 {
			seen[item.TMDBID] = true
		}
		regionLabel := "海外"
		if item.Region == "CN" {
			regionLabel = "华语"
		}
		c := card{
			Item:         item,
			TMDBURL:      item.Page,
			RegionLabel:  regionLabel,
			ReleaseStage: "trending",
		}
		enrichCardMeta(&c)
		v.MovieRadarCards = append(v.MovieRadarCards, c)
	}
	return v
}

func enrichCardMeta(c *card) {
	if c.WorkKey == "" {
		c.WorkKey = workKeyForItem(c.Item)
	}
	if c.VoteAverage > 0 && c.RatingText == "" {
		c.RatingText = strconv.FormatFloat(c.VoteAverage, 'f', 1, 64)
	}
	if len(c.Genres) > 0 && c.GenresText == "" {
		c.GenresText = strings.Join(c.Genres[:min(3, len(c.Genres))], " / ")
	}
}

func releaseNoteFor(numbers []int, total int) string {
	if total <= 1 || len(numbers) == 0 {
		return ""
	}
	if len(numbers) >= 3 && len(numbers) == total {
		return "全季放出"
	}
	if slices.Contains(numbers, total) && len(numbers) < total {
		return "季终"
	}
	return ""
}

func formatPanSearchURL(tpl, title string, year int, tmdbID int64) string {
	title = strings.TrimSpace(title)
	if title == "" && tmdbID <= 0 {
		return ""
	}
	trimmed := strings.TrimSpace(tpl)
	// When using the default re0.me config, jump straight to /movie/{tmdbid}
	// whenever TMDBID is known, and fall back to search when TMDBID is missing.
	if trimmed == "" || trimmed == defaultMoviePanSearchURL {
		if tmdbID > 0 {
			trimmed = defaultMoviePanDetailURL
		} else {
			trimmed = defaultMoviePanSearchURL
		}
	}
	if strings.Contains(trimmed, "{tmdbid}") && tmdbID <= 0 {
		trimmed = defaultMoviePanSearchURL
	}
	yearStr := ""
	if year > 0 {
		yearStr = strconv.Itoa(year)
	}
	tmdbStr := ""
	if tmdbID > 0 {
		tmdbStr = strconv.FormatInt(tmdbID, 10)
	}
	r := strings.NewReplacer(
		"{tmdbid}", url.PathEscape(tmdbStr),
		"{title}", url.QueryEscape(title),
		"{year}", url.QueryEscape(yearStr),
	)
	return r.Replace(trimmed)
}

func applyPanSearchURL(v *pageView, tpl string) {
	if v == nil {
		return
	}
	fill := func(cards []card) {
		for i := range cards {
			if cards[i].Movie {
				cards[i].PanSearchHref = formatPanSearchURL(tpl, cards[i].Title, cards[i].Year, cards[i].TMDBID)
			} else {
				cards[i].PanSearchHref = buildSearchPanHref(false, cards[i].TMDBID, cards[i].Title)
			}
		}
	}
	fill(v.Showing)
	fill(v.MovieRadarCards)
	fill(v.FollowingMissing)
	fill(v.FollowingToday)
	fill(v.FollowingUpcoming)
	fill(v.FollowingRecent)
	fill(v.FollowingOther)
	if v.Calendar != nil {
		fill(v.Calendar.Selected.Cards)
	}
	if v.MovieCalendar != nil {
		fill(v.MovieCalendar.Selected.Cards)
	}
	for i := range v.UpcomingPremieres {
		fill(v.UpcomingPremieres[i].Cards)
	}
	for i := range v.RecentPremieres {
		fill(v.RecentPremieres[i].Cards)
	}
}

func applyUserPrefs(v *pageView, prefs userPrefs) {
	v.HiddenWorks = prefs.hiddenList()
	filterCards := func(cards []card) ([]card, bool) {
		out := make([]card, 0, len(cards))
		hasFollow := false
		for _, c := range cards {
			enrichCardMeta(&c)
			if _, hidden := prefs.Hidden[c.WorkKey]; hidden {
				continue
			}
			if prefs.Follows[c.WorkKey] {
				c.Followed = true
				hasFollow = true
			}
			if w := prefs.Watched[c.WorkKey]; w > 0 {
				c.WatchedEp = w
				if c.Followed && c.AiredMaxEp > w {
					c.UnwatchedCount = c.AiredMaxEp - w
				}
			}
			out = append(out, c)
		}
		if hasFollow {
			slices.SortStableFunc(out, func(a, b card) int {
				if a.Followed == b.Followed {
					return 0
				}
				if a.Followed {
					return -1
				}
				return 1
			})
		}
		return out, hasFollow
	}
	if len(v.Showing) > 0 {
		v.Showing, _ = filterCards(v.Showing)
	}
	if len(v.MovieRadarCards) > 0 {
		v.MovieRadarCards, _ = filterCards(v.MovieRadarCards)
	}
	for _, cal := range []*dramaCalendar{v.Calendar, v.MovieCalendar} {
		if cal == nil {
			continue
		}
		for i := range cal.Days {
			cal.Days[i].Cards, cal.Days[i].HasFollow = filterCards(cal.Days[i].Cards)
			if cal.Days[i].Current {
				cal.Selected = cal.Days[i]
			}
		}
		cal.Spotlight, cal.Remaining = spotlightFor(cal.Selected.Cards)
	}
	filterGroups := func(groups []dateGroup) ([]dateGroup, int) {
		var out []dateGroup
		total := 0
		for _, g := range groups {
			cards, _ := filterCards(g.Cards)
			if len(cards) == 0 {
				continue
			}
			g.Cards = cards
			total += len(cards)
			out = append(out, g)
		}
		return out, total
	}
	if v.Premieres {
		var n1, n2 int
		v.UpcomingPremieres, n1 = filterGroups(v.UpcomingPremieres)
		v.RecentPremieres, n2 = filterGroups(v.RecentPremieres)
		v.PremiereTotal = n1 + n2
	}
}

func (c card) EffectiveTotalEp() int {
	return max(c.TotalEpisodes, c.MPTotalEp, c.DoubanTotalEp)
}

func (c card) HasReliableTotal() bool {
	return c.EffectiveTotalEp() > 1
}

func (c card) ProgressCurrentEp() int {
	if c.EmbyConfigured {
		return c.EmbyEpCount
	}
	return c.MPDownloadedEp
}

func (c card) EffectiveAiredLack() int {
	if c.EmbyConfigured {
		return max(c.EmbyAiredLack, c.MPAiredLack)
	}
	return c.MPAiredLack
}

func (c card) MPBadgeTone() string {
	if c.Movie {
		if c.EmbyConfigured {
			if c.EmbyInLibrary {
				return "ok"
			}
			return "sub"
		}
		if c.MPLackEp == 0 {
			return "ok"
		}
		return "sub"
	}
	if c.EffectiveAiredLack() > 0 {
		return "alert"
	}
	if c.HasReliableTotal() && c.ProgressCurrentEp() >= c.EffectiveTotalEp() {
		return "ok"
	}
	return "sub"
}

func (c card) MPBadgeText() string {
	if c.Movie {
		if c.EmbyConfigured {
			if c.EmbyInLibrary {
				return "Emby 已入库"
			}
			return "订阅中"
		}
		if c.MPLackEp == 0 {
			return "MP 已入库"
		}
		return "订阅中"
	}
	if lack := c.EffectiveAiredLack(); lack > 0 {
		return fmt.Sprintf("缺 %d 集", lack)
	}
	curr := c.ProgressCurrentEp()
	total := c.EffectiveTotalEp()
	if total > 1 {
		if curr > total {
			curr = total
		}
		return fmt.Sprintf("%d / %d", curr, total)
	}
	if curr > 0 {
		if c.EmbyConfigured {
			return fmt.Sprintf("已入库 %d 集", curr)
		}
		return fmt.Sprintf("已下 %d 集", curr)
	}
	return "待更"
}

// countPastAiredEpisodes counts episodes with air date strictly before todayKey.
// Episodes scheduled for today are still pending and are not treated as missing.
func countPastAiredEpisodes(seasonEps []catalog.Episode, startEp int, todayKey string) int {
	if startEp <= 0 {
		startEp = 1
	}
	if todayKey == "" {
		return 0
	}
	seen := map[int]bool{}
	for _, ep := range seasonEps {
		if ep.Number >= startEp && ep.Day != "" && ep.Day < todayKey {
			seen[ep.Number] = true
		}
	}
	return len(seen)
}

func countMissingAiredEpisodes(seasonEps []catalog.Episode, startEp int, have map[int]bool, todayKey string) int {
	return len(missingAiredEpisodeNumbers(seasonEps, startEp, have, todayKey))
}

// missingAiredEpisodeNumbers identifies genuinely missing episodes:
//  1. Episodes whose air date is strictly before todayKey (already aired) and missing.
//  2. Mid-season gaps before the highest already-acquired episode (e.g. acquired up to
//     E12, missing E10), even when TMDB air dates are unavailable.
func missingAiredEpisodeNumbers(seasonEps []catalog.Episode, startEp int, have map[int]bool, todayKey string) []int {
	if startEp <= 0 {
		startEp = 1
	}
	maxHave := 0
	for n := range have {
		if n >= startEp && n > maxHave {
			maxHave = n
		}
	}
	pastAiredMax := 0
	pastAiredSet := map[int]bool{}
	for _, ep := range seasonEps {
		if ep.Number < startEp {
			continue
		}
		if ep.Day != "" && todayKey != "" && ep.Day < todayKey {
			pastAiredSet[ep.Number] = true
			if ep.Number > pastAiredMax {
				pastAiredMax = ep.Number
			}
		}
	}
	upper := max(pastAiredMax, maxHave)
	var missing []int
	for n := startEp; n <= upper; n++ {
		if have[n] {
			continue
		}
		if n < maxHave || pastAiredSet[n] {
			missing = append(missing, n)
		}
	}
	return missing
}

func annotateCardWithMP(c *card, sub moviepilot.Subscription, todayKey string) {
	c.MPSubscribed = true
	c.MPSubID = sub.ID
	c.MPState = sub.StateLabel()
	c.MPStartEp = sub.StartEpisode
	c.MPTotalEp = sub.TotalEpisode
	c.MPLackEp = sub.LackEpisode
	c.MPDownloadedEp = sub.DownloadedEpisodes()
	c.MPBestVersion = sub.BestVersion
	c.MPQuality = formatMPQuality(sub)
	c.Followed = true
	if c.Movie {
		return
	}
	if todayKey == "" {
		todayKey = time.Now().In(catalog.Beijing).Format(time.DateOnly)
	}
	startEp := sub.StartEpisode
	if startEp <= 0 {
		startEp = 1
	}
	if len(sub.Note) > 0 {
		have := make(map[int]bool, len(sub.Note))
		minNote := 0
		for _, n := range sub.Note {
			if n >= startEp {
				have[n] = true
				if minNote == 0 || n < minNote {
					minNote = n
				}
			}
		}
		// In MoviePilot, if a user subscribed mid-series without setting start_episode,
		// sub.Note only records episodes MP downloaded (e.g. 90..169) while earlier
		// episodes (1..89) were already in the library and counted in MPDownloadedEp.
		if sub.StartEpisode <= 0 && minNote > startEp && c.MPDownloadedEp > len(have) {
			for n := startEp; n < minNote; n++ {
				have[n] = true
			}
		}
		missing := countMissingAiredEpisodes(c.SeasonEpisodes, startEp, have, todayKey)
		if c.MPLackEp > 0 && missing > c.MPLackEp {
			missing = c.MPLackEp
		}
		c.MPAiredLack = missing
		return
	}
	if c.MPTotalEp > 0 {
		pastCount := countPastAiredEpisodes(c.SeasonEpisodes, startEp, todayKey)
		if missing := pastCount - c.MPDownloadedEp; missing > 0 {
			if c.MPLackEp > 0 && missing > c.MPLackEp {
				missing = c.MPLackEp
			}
			c.MPAiredLack = missing
		}
	}
}

func applyMoviePilotStatus(v *pageView, mp mpViewState, todayKey string) {
	v.MPConfigured = mp.Configured
	v.MPStatus = mp.Status
	v.MPURL = mp.BaseURL
	v.MPLastError = mp.LastError
	v.MPSubCount = len(mp.Subs)
	v.MPDownloads = mp.Downloads
	if !mp.LastSync.IsZero() {
		v.MPLastSync = mp.LastSync.In(catalog.Beijing).Format("01月02日 15:04")
	}
	lackTotal := 0
	for _, s := range mp.Subs {
		if s.LackEpisode > 0 {
			lackTotal++
		}
	}
	v.MPLackTotal = lackTotal
	if !mp.Configured || len(mp.Subs) == 0 {
		return
	}
	if todayKey == "" {
		todayKey = time.Now().In(catalog.Beijing).Format(time.DateOnly)
	}
	idx := buildMPSubIndex(mp.Subs)
	annotateSlice := func(cards []card) {
		for i := range cards {
			if sub, ok := idx.matchCard(cards[i].TMDBID, cards[i].Title, cards[i].Season, cards[i].Movie); ok {
				annotateCardWithMP(&cards[i], sub, todayKey)
				if mp.DoubanTotals != nil && mp.DoubanTotals[sub.ID] > 0 {
					cards[i].DoubanTotalEp = mp.DoubanTotals[sub.ID]
				}
			}
		}
	}
	annotateSlice(v.Showing)
	annotateSlice(v.MovieRadarCards)
	for _, cal := range []*dramaCalendar{v.Calendar, v.MovieCalendar} {
		if cal == nil {
			continue
		}
		for i := range cal.Days {
			annotateSlice(cal.Days[i].Cards)
		}
	}
	for i := range v.UpcomingPremieres {
		annotateSlice(v.UpcomingPremieres[i].Cards)
	}
	for i := range v.RecentPremieres {
		annotateSlice(v.RecentPremieres[i].Cards)
	}
}

func bestResolutionRank(res string) int {
	switch res {
	case "4K":
		return 4
	case "1080p":
		return 3
	case "720p":
		return 2
	case "SD":
		return 1
	default:
		return 0
	}
}

func annotateCardWithEmby(c *card, idx embyIndex, configured bool, todayKey string) {
	c.EmbyConfigured = configured
	if !configured {
		return
	}
	it, eps, ok := idx.match(c.TMDBID, c.Title, c.Movie)
	if !ok {
		return
	}
	c.EmbyInLibrary = true
	c.EmbyItemID = it.ID
	if c.Movie {
		c.EmbyResolution = it.Resolution
		c.EmbyHasZhSub = it.HasChineseSub
		c.EmbyRemaining = 0
		return
	}
	targetSeason := c.Season
	if targetSeason <= 0 {
		targetSeason = 1
	}
	epSet := map[int]bool{}
	bestRes := it.Resolution
	hasZhSub := it.HasChineseSub
	for _, ep := range eps {
		if ep.Episode <= 0 {
			continue
		}
		if ep.Season == targetSeason || (c.Season == 0 && ep.Season == 1) {
			epSet[ep.Episode] = true
			if bestResolutionRank(ep.Resolution) > bestResolutionRank(bestRes) {
				bestRes = ep.Resolution
			}
			if ep.HasChineseSub {
				hasZhSub = true
			}
		}
	}
	c.EmbyEpCount = len(epSet)
	c.EmbyResolution = bestRes
	c.EmbyHasZhSub = hasZhSub

	total := max(c.TotalEpisodes, c.MPTotalEp, c.DoubanTotalEp)
	if total > c.EmbyEpCount {
		c.EmbyRemaining = total - c.EmbyEpCount
	}
	startEp := c.MPStartEp
	if startEp <= 0 {
		startEp = 1
	}
	if len(epSet) > 0 {
		c.EmbyAiredLack = countMissingAiredEpisodes(c.SeasonEpisodes, startEp, epSet, todayKey)
	} else if c.MPSubscribed {
		c.EmbyAiredLack = countPastAiredEpisodes(c.SeasonEpisodes, startEp, todayKey)
	}
}

func applyEmbyStatus(v *pageView, es embyViewState, todayKey string) {
	v.EmbyConfigured = es.Configured
	v.EmbyStatus = es.Status
	v.EmbyURL = es.BaseURL
	v.EmbyServerName = es.ServerName
	v.EmbyServerID = es.ServerID
	v.EmbyLastError = es.LastError
	v.EmbySeriesCount = es.SeriesCount
	v.EmbyMovieCount = es.MovieCount
	if !es.LastSync.IsZero() {
		v.EmbyLastSync = es.LastSync.In(catalog.Beijing).Format("01月02日 15:04")
	}
	if !es.Configured {
		return
	}
	if todayKey == "" {
		todayKey = time.Now().In(catalog.Beijing).Format(time.DateOnly)
	}
	idx := buildEmbyIndex(es)
	annotateSlice := func(cards []card) {
		for i := range cards {
			annotateCardWithEmby(&cards[i], idx, true, todayKey)
		}
	}
	annotateSlice(v.Showing)
	annotateSlice(v.MovieRadarCards)
	for _, cal := range []*dramaCalendar{v.Calendar, v.MovieCalendar} {
		if cal == nil {
			continue
		}
		for i := range cal.Days {
			annotateSlice(cal.Days[i].Cards)
		}
	}
	for i := range v.UpcomingPremieres {
		annotateSlice(v.UpcomingPremieres[i].Cards)
	}
	for i := range v.RecentPremieres {
		annotateSlice(v.RecentPremieres[i].Cards)
	}
	annotateSlice(v.FollowingMissing)
	annotateSlice(v.FollowingToday)
	annotateSlice(v.FollowingUpcoming)
	annotateSlice(v.FollowingRecent)
	annotateSlice(v.FollowingOther)
}

var _ = emby.MediaItem{}
