package main

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
	"github.com/atomjaylee/juhou/internal/moviepilot"
)

func dramaDaysFromItem(item catalog.Item) map[string][]int {
	eps := item.SeasonEpisodes
	if len(eps) == 0 {
		eps = item.Episodes
	}
	byDay := map[string][]int{}
	for _, ep := range eps {
		if ep.Number <= 0 || ep.Day == "" {
			continue
		}
		if _, err := time.ParseInLocation(time.DateOnly, ep.Day, catalog.Beijing); err != nil {
			continue
		}
		byDay[ep.Day] = append(byDay[ep.Day], ep.Number)
	}
	return byDay
}

func daysLabel(day, today time.Time) string {
	diff := int(day.Sub(today) / (24 * time.Hour))
	switch diff {
	case 0:
		return "今天"
	case 1:
		return "明天"
	case 2:
		return "后天"
	default:
		if diff > 2 && diff <= 14 {
			return strconv.Itoa(diff) + " 天后"
		}
		return day.Format("1月2日")
	}
}

func buildDramaCardSummary(item catalog.Item, overseas bool, today time.Time) (card, string, time.Time) {
	todayKey := today.Format(time.DateOnly)
	byDay := dramaDaysFromItem(item)
	days := make([]string, 0, len(byDay))
	for day := range byDay {
		days = append(days, day)
	}
	slices.Sort(days)

	bucket := "recent"
	currDay := todayKey
	nextLabel := ""
	var targetNumbers []int
	var targetDay time.Time

	if nums, ok := byDay[todayKey]; ok {
		bucket = "today"
		targetDay = today
		targetNumbers = nums
	} else {
		for _, day := range days {
			if day > todayKey {
				bucket = "upcoming"
				currDay = day
				targetDay, _ = time.ParseInLocation(time.DateOnly, day, catalog.Beijing)
				nextLabel = daysLabel(targetDay, today)
				targetNumbers = byDay[day]
				break
			}
		}
		if bucket == "recent" && len(days) > 0 {
			last := days[len(days)-1]
			currDay = last
			targetDay, _ = time.ParseInLocation(time.DateOnly, last, catalog.Beijing)
			targetNumbers = byDay[last]
			lastMax := slices.Max(targetNumbers)
			if item.TotalEpisodes > 0 && lastMax >= item.TotalEpisodes {
				nextLabel = "本季已完结"
			} else {
				nextLabel = "已播至第 " + strconv.Itoa(lastMax) + " 集"
			}
		}
	}

	schedData, detailJSON, airedMax := seasonDetailJSON(item, currDay, todayKey)
	c := card{
		Item:             item,
		EpisodeRange:     episodeRange(targetNumbers),
		ReleaseNote:      releaseNoteFor(targetNumbers, item.TotalEpisodes),
		ScheduleData:     schedData,
		SeasonDetailJSON: detailJSON,
		AiredMaxEp:       airedMax,
		NextAirLabel:     nextLabel,
		NextAirDay:       currDay,
		Overseas:         overseas,
	}
	if overseas {
		c.RegionLabel = regionLabel(item.Region)
		c.NetworkLabel = strings.Join(item.Platforms, " / ")
		addOverseasPlatforms(&c, item.Platforms)
	} else {
		for _, platform := range item.Platforms {
			for _, src := range sources {
				if src.id == platform {
					c.Platforms = append(c.Platforms, platformEntry{ID: platform, Name: src.name, Logo: "/logos/" + platform + ".png"})
					break
				}
			}
		}
	}
	enrichCardMeta(&c)
	if len(byDay[todayKey]) > 0 && item.Season == 1 && slices.Contains(byDay[todayKey], 1) {
		c.UpdateState = "新剧首播排期"
	} else if len(targetNumbers) > 0 && item.Season > 1 && slices.Contains(targetNumbers, 1) && bucket != "recent" {
		c.Returning = true
		c.UpdateState = "第 " + strconv.Itoa(item.Season) + " 季回归"
	}
	return c, bucket, targetDay
}

func collectUniqueDramaCards(schedule, overseas snapshot, today time.Time) []struct {
	card   card
	bucket string
	day    time.Time
} {
	seen := map[string]bool{}
	var out []struct {
		card   card
		bucket string
		day    time.Time
	}
	addItems := func(items []catalog.Item, isOverseas bool) {
		for _, item := range items {
			if item.Movie {
				continue
			}
			key := workKeyForItem(item)
			if seen[key] {
				continue
			}
			seen[key] = true
			c, bucket, day := buildDramaCardSummary(item, isOverseas, today)
			out = append(out, struct {
				card   card
				bucket string
				day    time.Time
			}{card: c, bucket: bucket, day: day})
		}
	}
	addItems(schedule.Items, false)
	addItems(overseas.Items, true)
	return out
}

func buildCardFromMPSub(sub moviepilot.Subscription) card {
	isMovie := sub.IsMovie()
	yearNum, _ := strconv.Atoi(strings.TrimSpace(sub.Year))
	var tmdbURL string
	if sub.TMDBID > 0 {
		kind := "tv"
		if isMovie {
			kind = "movie"
		}
		tmdbURL = "https://www.themoviedb.org/" + kind + "/" + strconv.FormatInt(sub.TMDBID, 10)
	}
	showInfo := "MoviePilot 订阅"
	if sub.StateLabel() != "" {
		showInfo += " · " + sub.StateLabel()
	}
	c := card{
		Item: catalog.Item{
			ID:            strconv.Itoa(sub.ID),
			Title:         sub.Name,
			Movie:         isMovie,
			TMDBID:        sub.TMDBID,
			Season:        sub.Season,
			TotalEpisodes: sub.TotalEpisode,
			Poster:        sub.Poster,
			Backdrop:      sub.Backdrop,
			Overview:      sub.Description,
			VoteAverage:   sub.Vote,
			Year:          yearNum,
			Date:          sub.Date,
			ShowInfo:      showInfo,
		},
		TMDBURL:      tmdbURL,
		WorkKey:      sub.WorkKey(),
		NetworkLabel: sub.StateLabel(),
		NextAirLabel: sub.StateLabel(),
	}
	if c.Page == "" && tmdbURL != "" {
		c.Page = tmdbURL
	}
	if !isMovie && sub.Season == 0 {
		c.Season = 1
	}
	enrichCardMeta(&c)
	annotateCardWithMP(&c, sub, "")
	return c
}

func buildFollowingView(calendar, overseas, theater snapshot, movieSnaps []snapshot, digital, overseasDigital snapshot, prefs userPrefs, now time.Time, mp mpViewState, es embyViewState) pageView {
	local := now.In(catalog.Beijing)
	today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, catalog.Beijing)
	todayKey := today.Format(time.DateOnly)
	emIdx := buildEmbyIndex(es)

	dramaEntries := collectUniqueDramaCards(calendar, overseas, today)
	theaterView := buildTheater(theater, now)
	streamingView := buildStreamingWithOverseas(movieSnaps, digital, overseasDigital, now, "")

	if mp.Configured {
		type matchedCard struct {
			card   card
			bucket string
		}
		dramaBySeason := map[mpSeasonKey]matchedCard{}
		dramaByTMDB := map[int64]matchedCard{}
		dramaByTitleSeason := map[mpTitleKey]matchedCard{}
		dramaByTitle := map[mpTitleAnyKey]matchedCard{}
		for _, entry := range dramaEntries {
			mc := matchedCard{card: entry.card, bucket: entry.bucket}
			if entry.card.TMDBID > 0 {
				sk := mpSeasonKey{tmdbID: entry.card.TMDBID, isMovie: false, season: entry.card.Season}
				if _, ok := dramaBySeason[sk]; !ok {
					dramaBySeason[sk] = mc
				}
				if _, ok := dramaByTMDB[entry.card.TMDBID]; !ok {
					dramaByTMDB[entry.card.TMDBID] = mc
				}
			}
			if title := normalizeMPTitle(entry.card.Title); title != "" {
				tk := mpTitleKey{title: title, isMovie: false, season: entry.card.Season}
				if _, ok := dramaByTitleSeason[tk]; !ok {
					dramaByTitleSeason[tk] = mc
				}
				ak := mpTitleAnyKey{title: title, isMovie: false}
				if _, ok := dramaByTitle[ak]; !ok {
					dramaByTitle[ak] = mc
				}
			}
		}

		movieByTMDB := map[int64]matchedCard{}
		movieByTitle := map[string]matchedCard{}
		for _, c := range theaterView.Showing {
			enrichCardMeta(&c)
			mc := matchedCard{card: c, bucket: "today"}
			if c.TMDBID > 0 {
				movieByTMDB[c.TMDBID] = mc
			}
			if title := normalizeMPTitle(c.Title); title != "" {
				if _, ok := movieByTitle[title]; !ok {
					movieByTitle[title] = mc
				}
			}
		}
		for _, g := range streamingView.Dated {
			bucket := "recent"
			switch {
			case g.Day.Equal(today):
				bucket = "today"
			case g.Day.After(today):
				bucket = "upcoming"
			}
			for _, c := range g.Cards {
				enrichCardMeta(&c)
				c.NextAirDay = g.Day.Format(time.DateOnly)
				if bucket == "upcoming" {
					c.NextAirLabel = daysLabel(g.Day, today)
				} else if bucket == "recent" {
					c.NextAirLabel = g.Day.Format("1月2日") + "已上线"
				}
				mc := matchedCard{card: c, bucket: bucket}
				if c.TMDBID > 0 {
					if _, exists := movieByTMDB[c.TMDBID]; !exists {
						movieByTMDB[c.TMDBID] = mc
					}
				}
				if title := normalizeMPTitle(c.Title); title != "" {
					if _, exists := movieByTitle[title]; !exists {
						movieByTitle[title] = mc
					}
				}
			}
		}

		var missingCards, todayCards, upcomingCards, otherCards []card
		for _, sub := range mp.Subs {
			isMovie := sub.IsMovie()
			var mc matchedCard
			var found bool
			if sub.TMDBID > 0 {
				if isMovie {
					mc, found = movieByTMDB[sub.TMDBID]
				} else {
					if sub.Season > 0 {
						mc, found = dramaBySeason[mpSeasonKey{tmdbID: sub.TMDBID, isMovie: false, season: sub.Season}]
					}
					if !found && sub.Season == 0 {
						mc, found = dramaByTMDB[sub.TMDBID]
					}
				}
			}
			if !found {
				if norm := normalizeMPTitle(sub.Name); norm != "" {
					if isMovie {
						if cand, ok := movieByTitle[norm]; ok && (sub.TMDBID <= 0 || cand.card.TMDBID <= 0 || cand.card.TMDBID == sub.TMDBID) {
							mc, found = cand, true
						}
					} else {
						if sub.Season > 0 {
							if cand, ok := dramaByTitleSeason[mpTitleKey{title: norm, isMovie: false, season: sub.Season}]; ok && (sub.TMDBID <= 0 || cand.card.TMDBID <= 0 || cand.card.TMDBID == sub.TMDBID) {
								mc, found = cand, true
							}
						}
						if !found {
							if cand, ok := dramaByTitle[mpTitleAnyKey{title: norm, isMovie: false}]; ok && (sub.TMDBID <= 0 || cand.card.TMDBID <= 0 || cand.card.TMDBID == sub.TMDBID) && (sub.Season == 0 || cand.card.Season == 0 || sub.Season == cand.card.Season) {
								mc, found = cand, true
							}
						}
					}
				}
			}

			var c card
			var bucket string
			if found {
				c = mc.card
				bucket = mc.bucket
				annotateCardWithMP(&c, sub, todayKey)
			} else {
				c = buildCardFromMPSub(sub)
			}
			if mp.DoubanTotals != nil && mp.DoubanTotals[sub.ID] > 0 {
				c.DoubanTotalEp = mp.DoubanTotals[sub.ID]
			}
			annotateCardWithEmby(&c, emIdx, es.Configured, todayKey)

			isMissing := !c.Movie && (c.MPAiredLack > 0 || (es.Configured && c.EmbyAiredLack > 0))
			switch {
			case isMissing:
				missingCards = append(missingCards, c)
			case found && bucket == "today":
				todayCards = append(todayCards, c)
			case found && bucket == "upcoming":
				upcomingCards = append(upcomingCards, c)
			default:
				otherCards = append(otherCards, c)
			}
		}

		slices.SortStableFunc(missingCards, func(a, b card) int {
			aLack := max(a.EmbyAiredLack, a.MPAiredLack)
			bLack := max(b.EmbyAiredLack, b.MPAiredLack)
			if c := cmp.Compare(bLack, aLack); c != 0 {
				return c
			}
			return strings.Compare(a.Title, b.Title)
		})
		slices.SortStableFunc(upcomingCards, func(a, b card) int {
			if c := cmp.Compare(a.NextAirDay, b.NextAirDay); c != 0 {
				return c
			}
			return cmp.Compare(b.Popularity, a.Popularity)
		})
		slices.SortStableFunc(otherCards, func(a, b card) int {
			aHasLack := a.MPLackEp > 0
			bHasLack := b.MPLackEp > 0
			if aHasLack != bHasLack {
				if aHasLack {
					return -1
				}
				return 1
			}
			if c := cmp.Compare(b.MPLackEp, a.MPLackEp); c != 0 {
				return c
			}
			return cmp.Compare(b.MPSubID, a.MPSubID)
		})

		view := pageView{
			Following:             true,
			FollowingMissing:      missingCards,
			FollowingToday:        todayCards,
			FollowingUpcoming:     upcomingCards,
			FollowingOther:        otherCards,
			FollowingTotal:        len(missingCards) + len(todayCards) + len(upcomingCards) + len(otherCards),
			ScheduleStatus:        calendar.Status,
			OverseasStatus:        overseas.Status,
			OverseasDigitalStatus: overseasDigital.Status,
			HiddenWorks:           prefs.hiddenList(),
		}
		applyMoviePilotStatus(&view, mp, todayKey)
		applyEmbyStatus(&view, es, todayKey)
		return view
	}

	var todayCards, upcomingCards, recentCards []card
	applyProgress := func(c *card) {
		c.Followed = true
		if w := prefs.Watched[c.WorkKey]; w > 0 {
			c.WatchedEp = w
			if c.AiredMaxEp > w {
				c.UnwatchedCount = c.AiredMaxEp - w
			}
		}
	}

	seenMovies := map[string]bool{}
	for _, entry := range dramaEntries {
		c := entry.card
		if !prefs.Follows[c.WorkKey] {
			continue
		}
		if _, hidden := prefs.Hidden[c.WorkKey]; hidden {
			continue
		}
		applyProgress(&c)
		switch entry.bucket {
		case "today":
			todayCards = append(todayCards, c)
		case "upcoming":
			upcomingCards = append(upcomingCards, c)
		default:
			recentCards = append(recentCards, c)
		}
	}

	for _, c := range theaterView.Showing {
		if !prefs.Follows[c.WorkKey] || seenMovies[c.WorkKey] {
			continue
		}
		if _, hidden := prefs.Hidden[c.WorkKey]; hidden {
			continue
		}
		seenMovies[c.WorkKey] = true
		c.Followed = true
		todayCards = append(todayCards, c)
	}

	for _, g := range streamingView.Dated {
		for _, c := range g.Cards {
			enrichCardMeta(&c)
			if !prefs.Follows[c.WorkKey] || seenMovies[c.WorkKey] {
				continue
			}
			if _, hidden := prefs.Hidden[c.WorkKey]; hidden {
				continue
			}
			seenMovies[c.WorkKey] = true
			c.Followed = true
			c.NextAirDay = g.Day.Format(time.DateOnly)
			switch {
			case g.Day.Equal(today):
				todayCards = append(todayCards, c)
			case g.Day.After(today):
				c.NextAirLabel = daysLabel(g.Day, today)
				upcomingCards = append(upcomingCards, c)
			default:
				c.NextAirLabel = g.Day.Format("1月2日") + "已上线"
				recentCards = append(recentCards, c)
			}
		}
	}

	slices.SortStableFunc(upcomingCards, func(a, b card) int {
		if c := cmp.Compare(a.NextAirDay, b.NextAirDay); c != 0 {
			return c
		}
		return cmp.Compare(b.Popularity, a.Popularity)
	})
	slices.SortStableFunc(recentCards, func(a, b card) int {
		if c := cmp.Compare(b.NextAirDay, a.NextAirDay); c != 0 {
			return c
		}
		return cmp.Compare(b.Popularity, a.Popularity)
	})

	view := pageView{
		Following:             true,
		FollowingToday:        todayCards,
		FollowingUpcoming:     upcomingCards,
		FollowingRecent:       recentCards,
		FollowingTotal:        len(todayCards) + len(upcomingCards) + len(recentCards),
		ScheduleStatus:        calendar.Status,
		OverseasStatus:        overseas.Status,
		OverseasDigitalStatus: overseasDigital.Status,
		HiddenWorks:           prefs.hiddenList(),
	}
	applyMoviePilotStatus(&view, mp, todayKey)
	applyEmbyStatus(&view, es, todayKey)
	return view
}
