package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
	"github.com/atomjaylee/juhou/internal/iqiyi"
	"github.com/atomjaylee/juhou/internal/mango"
	"github.com/atomjaylee/juhou/internal/rules"
	"github.com/atomjaylee/juhou/internal/tencent"
	"github.com/atomjaylee/juhou/internal/youku"
)

const tencentEpisodesURL = "https://v.qq.com/x/cover/mzc002006266llu/x41025f9wo7.html"
const iqiyiEpisodesURL = "https://www.iqiyi.com/v_1nj820ys5vg.html"

var updateSource = source{"tencent-episodes", "腾讯视频", tencentEpisodesURL, false, false, fetchEpisodes}
var iqiyiUpdateSource = source{"iqiyi-episodes", "爱奇艺", iqiyiEpisodesURL, false, false, fetchIqiyiEpisodes}

const mangoEpisodesURL = "https://www.mgtv.com/b/860383/24797483.html"
const youkuEpisodesURL = "https://v.youku.com/v_show/id_XNjU4NDA0NjMwNA==.html"

var episodeSources = []source{
	updateSource, iqiyiUpdateSource,
	{"mango-episodes", "芒果TV", mangoEpisodesURL, false, false, fetchMangoEpisodes},
	{"youku-episodes", "优酷", youkuEpisodesURL, false, false, fetchYoukuEpisodes},
}

func fetchEpisodes(ctx context.Context, client *http.Client, _ time.Time) ([]catalog.Item, error) {
	return fetchPlatformEpisodes(ctx, client, "tencent", tencent.Episodes)
}

func fetchIqiyiEpisodes(ctx context.Context, client *http.Client, now time.Time) ([]catalog.Item, error) {
	return fetchCachedEpisodes(ctx, client, "iqiyi", nil, now)
}

func fetchMangoEpisodes(ctx context.Context, client *http.Client, _ time.Time) ([]catalog.Item, error) {
	return fetchPlatformEpisodes(ctx, client, "mango", mango.Episodes)
}

func fetchYoukuEpisodes(ctx context.Context, client *http.Client, now time.Time) ([]catalog.Item, error) {
	return fetchCachedEpisodes(ctx, client, "youku", nil, now)
}

func fetchPlatformEpisodes(ctx context.Context, client *http.Client, platform string, fetch func(context.Context, *http.Client, string, string) ([]catalog.Episode, error)) ([]catalog.Item, error) {
	return fetchTracks(rules.Tracks(platform), func(t rules.Track) (catalog.Item, error) {
		ep, err := fetch(ctx, client, t.ID, t.Video)
		return catalog.Item{ID: t.ID, Title: t.Title, Page: t.Page, Poster: t.Poster, Episodes: ep}, err
	})
}

func fetchCachedEpisodes(ctx context.Context, client *http.Client, platform string, previous []catalog.Item, now time.Time) ([]catalog.Item, error) {
	return fetchTracks(rules.Tracks(platform), func(t rules.Track) (catalog.Item, error) {
		var cached []catalog.Episode
		if i := slices.IndexFunc(previous, func(p catalog.Item) bool { return p.ID == t.ID && !p.EvidenceStale }); i >= 0 {
			cached = previous[i].Episodes
		}
		var items []catalog.Item
		var err error
		if platform == "iqiyi" {
			items, err = iqiyi.DramaEpisodes(ctx, client, t.ID, t.Title, cached, now)
		} else {
			items, err = youku.DramaEpisodes(ctx, client, t.ID, t.Title, t.Page, t.Poster, cached, now)
		}
		if err != nil {
			return catalog.Item{}, err
		}
		return items[0], nil
	})
}

func fetchTracks(tracks []rules.Track, fetch func(rules.Track) (catalog.Item, error)) ([]catalog.Item, error) {
	var items []catalog.Item
	var failures []string
	var firstError error
	for _, t := range tracks {
		item, err := fetch(t)
		if err != nil {
			failures = append(failures, t.ID)
			if firstError == nil {
				firstError = fmt.Errorf("%s: %w", t.Title, err)
			}
			continue
		}
		items = append(items, item)
	}
	if len(failures) != 0 {
		if len(items) == 0 {
			return nil, firstError
		}
		return items, &catalog.PartialError{FailedKeys: failures, Err: firstError}
	}
	return items, nil
}

// Preserve known days. Only infer a day for newly observed episodes if the
// previous successful check was recent and on the same Beijing calendar day.
func recordEpisodeDays(current []catalog.Item, prior snapshot, now time.Time) {
	today := now.In(catalog.Beijing).Format(time.DateOnly)
	recent := prior.LastSuccess != nil && prior.LastSuccess.In(catalog.Beijing).Format(time.DateOnly) == today && now.Sub(*prior.LastSuccess) >= 0 && now.Sub(*prior.LastSuccess) <= 3*refreshInterval
	const archiveAge = 30 * 24 * time.Hour
	cutoff := now.Add(-archiveAge).Unix()
	for i := range current {
		item := &current[i]
		index := slices.IndexFunc(prior.Items, func(p catalog.Item) bool { return p.ID == item.ID })
		old := map[int]catalog.Episode{}
		maxPrevious := 0
		if index >= 0 {
			for _, ep := range prior.Items[index].Episodes {
				old[ep.Number] = ep
				maxPrevious = max(maxPrevious, ep.Number)
			}
		}
		item.Episodes = slices.DeleteFunc(item.Episodes, func(ep catalog.Episode) bool { return ep.Day > today })
		for j, ep := range item.Episodes {
			if previous, exists := old[ep.Number]; exists {
				if ep.Day == "" {
					ep.Day, ep.Observed = previous.Day, previous.Observed
				}
				if ep.Day != "" && ep.Day == previous.Day {
					ep.AccessOnDay = previous.AccessOnDay
					if ep.AccessOnDay == nil {
						ep.AccessOnDay = &previous.Access
					}
				}
			} else if ep.Day == "" && recent && maxPrevious > 0 && ep.Number > maxPrevious {
				ep.Day, ep.Observed = today, true
			}
			ep.LastSeen = now.Unix()
			item.Episodes[j] = ep
			delete(old, ep.Number)
		}
		// Older episodes can leave the current shelf; don't mistake a later
		// return to the shelf for a new episode or erase their calendar record.
		for _, ep := range old {
			if ep.LastSeen == 0 {
				if d, err := time.ParseInLocation(time.DateOnly, ep.Day, catalog.Beijing); err == nil {
					ep.LastSeen = d.Unix()
				} else if prior.LastSuccess != nil {
					ep.LastSeen = prior.LastSuccess.Unix()
				}
			}
			if ep.LastSeen >= cutoff {
				ep.Archived = true
				item.Episodes = append(item.Episodes, ep)
			}
		}
	}
}

func episodeRange(numbers []int) string {
	slices.Sort(numbers)
	var labels []string
	for i := 0; i < len(numbers); {
		j := i + 1
		for j < len(numbers) && numbers[j] == numbers[j-1]+1 {
			j++
		}
		label := strconv.Itoa(numbers[i])
		if j > i+1 {
			label += "–" + strconv.Itoa(numbers[j-1])
		}
		labels = append(labels, label)
		i = j
	}
	return strings.Join(labels, "、")
}

func premiereTime(show catalog.Item, src source, snap snapshot, day time.Time) (platformEntry, bool) {
	if snap.Status != "ok" || snap.LastSuccess == nil || !slices.Contains(show.Platforms, src.id) {
		return platformEntry{}, false
	}
	var result platformEntry
	for _, item := range snap.Items {
		if item.Movie || item.Title != show.Title || item.Page == "" {
			continue
		}
		verified := rules.PremiereID(src.id + "/" + item.ID)
		if verified != show.TMDBID {
			if verified != 0 || !sameWork(listing{Item: show, platform: platformEntry{ID: "tmdb"}}, listing{Item: item, platform: platformEntry{ID: src.id}}) {
				continue
			}
		}
		planned, _, minute := catalog.TimelineDate(item.Date, *snap.LastSuccess)
		if !planned.Equal(day) || minute == 24*60 {
			continue
		}
		value := planned.Add(time.Duration(minute) * time.Minute).Format("15:04")
		if result.Date != "" && result.Date != value {
			return platformEntry{}, false
		}
		result = platformEntry{ID: src.id, Name: src.name, Logo: "/logos/" + src.id + ".png", Page: item.Page, Date: value}
	}
	return result, result.Date != ""
}

func normalizeDramaScope(raw string) string {
	switch strings.TrimSpace(raw) {
	case "domestic", "overseas":
		return strings.TrimSpace(raw)
	default:
		return "all"
	}
}

func regionLabel(code string) string {
	switch strings.ToUpper(strings.TrimSpace(code)) {
	case "US":
		return "美剧"
	case "GB":
		return "英剧"
	case "KR":
		return "韩剧"
	case "JP":
		return "日剧"
	case "DE":
		return "德剧"
	case "FR":
		return "法剧"
	case "ES":
		return "西剧"
	case "CA":
		return "加剧"
	case "AU":
		return "澳剧"
	case "TH":
		return "泰剧"
	case "IN":
		return "印剧"
	case "IT":
		return "意剧"
	case "SE", "DK", "NO", "FI", "IS":
		return "北欧剧"
	default:
		return "海外剧"
	}
}

func dramaScopeURL(scope, date string) string {
	if scope == "domestic" || scope == "overseas" {
		if date != "" {
			return "/?scope=" + scope + "&date=" + date
		}
		return "/?scope=" + scope
	}
	if date != "" {
		return "/?date=" + date
	}
	return "/"
}

type seasonEpisodeBrief struct {
	Number   int    `json:"n"`
	Name     string `json:"t,omitempty"`
	Runtime  int    `json:"r,omitempty"`
	Overview string `json:"o,omitempty"`
}

type seasonDetailPayload struct {
	Days       map[string][]seasonEpisodeBrief `json:"d"`
	TBA        []int                           `json:"tba,omitempty"`
	Curr       string                          `json:"curr,omitempty"`
	FullSeason bool                            `json:"full,omitempty"`
}

func seasonDetailJSON(item catalog.Item, currentDay, todayKey string) (scheduleStr, detailJSON string, airedMax int) {
	eps := item.SeasonEpisodes
	fullSeason := len(eps) > 0
	if !fullSeason {
		eps = item.Episodes
	}
	if len(eps) == 0 {
		return "", "", 0
	}
	byDay := map[string][]int{}
	dayBriefs := map[string][]seasonEpisodeBrief{}
	var tba []int
	for _, ep := range eps {
		if ep.Number <= 0 {
			continue
		}
		if ep.Day == "" {
			if fullSeason {
				tba = append(tba, ep.Number)
			}
			continue
		}
		if _, err := time.ParseInLocation(time.DateOnly, ep.Day, catalog.Beijing); err != nil {
			continue
		}
		byDay[ep.Day] = append(byDay[ep.Day], ep.Number)
		dayBriefs[ep.Day] = append(dayBriefs[ep.Day], seasonEpisodeBrief{
			Number:   ep.Number,
			Name:     ep.Name,
			Runtime:  ep.Runtime,
			Overview: ep.Overview,
		})
		if todayKey != "" && ep.Day <= todayKey && ep.Number > airedMax {
			airedMax = ep.Number
		}
	}
	if len(dayBriefs) == 0 {
		return "", "", airedMax
	}
	for day := range dayBriefs {
		slices.SortFunc(dayBriefs[day], func(a, b seasonEpisodeBrief) int { return a.Number - b.Number })
	}
	slices.Sort(tba)
	scheduleStr = formatSeasonSchedule(byDay, currentDay)
	// Emit detail JSON whenever we have full-season metadata or multiple airing days.
	if fullSeason || len(dayBriefs) >= 2 {
		raw, err := json.Marshal(seasonDetailPayload{
			Days:       dayBriefs,
			TBA:        tba,
			Curr:       currentDay,
			FullSeason: fullSeason,
		})
		if err == nil {
			detailJSON = string(raw)
		}
	}
	return scheduleStr, detailJSON, airedMax
}

func addOverseasPlatforms(c *card, platforms []string) {
	for _, platform := range platforms {
		logo := ""
		if platform == "Netflix" {
			logo = "/logos/netflix.png"
		}
		c.Platforms = append(c.Platforms, platformEntry{ID: strings.ToLower(platform), Name: platform, Logo: logo})
	}
}

func formatSeasonSchedule(byDay map[string][]int, currentDay string) string {
	if len(byDay) < 2 {
		return ""
	}
	days := make([]string, 0, len(byDay))
	for day := range byDay {
		days = append(days, day)
	}
	slices.Sort(days)
	parts := make([]string, 0, len(days))
	for _, day := range days {
		if _, err := time.ParseInLocation(time.DateOnly, day, catalog.Beijing); err != nil {
			continue
		}
		mark := ""
		if day == currentDay {
			mark = "1"
		}
		parts = append(parts, day+"|第"+episodeRange(byDay[day])+"集|"+mark)
	}
	return strings.Join(parts, ";")
}

func premiereDayLabel(day, today time.Time) string {
	weekdays := [...]string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"}
	switch {
	case day.Equal(today):
		return "今天 · " + day.Format("1月2日")
	case day.Equal(today.AddDate(0, 0, 1)):
		return "明天 · " + day.Format("1月2日")
	case day.Equal(today.AddDate(0, 0, -1)):
		return "昨天 · " + day.Format("1月2日")
	default:
		return day.Format("1月2日") + " · " + weekdays[day.Weekday()]
	}
}

func buildPremiereDateGroup(day, today time.Time, cards []card) dateGroup {
	weekdays := [...]string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"}
	diff := int(day.Sub(today) / (24 * time.Hour))
	rel := ""
	switch {
	case diff == 0:
		rel = "今天"
	case diff == 1:
		rel = "明天"
	case diff == 2:
		rel = "后天"
	case diff > 2:
		rel = fmt.Sprintf("%d 天后", diff)
	case diff == -1:
		rel = "昨天"
	case diff == -2:
		rel = "前天"
	case diff < -2:
		rel = fmt.Sprintf("%d 天前", -diff)
	}
	return dateGroup{
		Label:      premiereDayLabel(day, today),
		DayNum:     day.Format("02"),
		MonthShort: fmt.Sprintf("%d月", int(day.Month())),
		Weekday:    weekdays[day.Weekday()],
		Relative:   rel,
		Day:        day,
		Today:      day.Equal(today),
		Cards:      cards,
	}
}

func premieresScopeURL(scope string) string {
	if scope == "domestic" || scope == "overseas" {
		return "/?view=premieres&scope=" + scope
	}
	return "/?view=premieres"
}

func buildPremieresView(snapshots []snapshot, schedule, overseas snapshot, official map[string]snapshot, now time.Time, scope string) pageView {
	scope = normalizeDramaScope(scope)
	includeDomestic := scope != "overseas"
	includeOverseas := scope != "domestic"

	local := now.In(catalog.Beijing)
	today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, catalog.Beijing)
	todayKey := today.Format(time.DateOnly)

	groups := map[time.Time][]card{}
	domesticIDs := map[int64]bool{}

	if includeDomestic {
		firstEpisodes := map[int64]map[string]string{}
		for i, snap := range snapshots {
			if snap.Status != "ok" && snap.Status != "partial" {
				continue
			}
			src := episodeSources[i]
			for _, item := range snap.Items {
				id := rules.EpisodeID(src.id + "/" + item.ID)
				if id > 0 && !item.EvidenceStale && item.Page != "" && slices.ContainsFunc(item.Episodes, func(ep catalog.Episode) bool { return ep.Number == 1 && !ep.Archived }) {
					if firstEpisodes[id] == nil {
						firstEpisodes[id] = map[string]string{}
					}
					firstEpisodes[id][strings.TrimSuffix(src.id, "-episodes")] = item.Page
				}
			}
		}
		for _, item := range schedule.Items {
			if item.TMDBID > 0 {
				domesticIDs[item.TMDBID] = true
			}
			byDay := map[string][]int{}
			for _, ep := range item.Episodes {
				byDay[ep.Day] = append(byDay[ep.Day], ep.Number)
			}
			for day, numbers := range byDay {
				if !slices.Contains(numbers, 1) {
					continue
				}
				d, err := time.ParseInLocation(time.DateOnly, day, catalog.Beijing)
				if err != nil {
					continue
				}
				schedData, detailJSON, airedMax := seasonDetailJSON(item, day, todayKey)
				c := card{
					Item:             item,
					EpisodeRange:     episodeRange(numbers),
					ReleaseNote:      releaseNoteFor(numbers, item.TotalEpisodes),
					ScheduleData:     schedData,
					SeasonDetailJSON: detailJSON,
					AiredMaxEp:       airedMax,
				}
				enrichCardMeta(&c)
				if item.Season == 1 {
					c.UpdateState = "新剧首播排期"
					for _, src := range sources {
						if opening, ok := premiereTime(item, src, official[src.id], d); ok {
							c.PremiereTimes = append(c.PremiereTimes, opening)
						}
					}
				} else {
					c.Returning = true
					c.UpdateState = "第 " + strconv.Itoa(item.Season) + " 季回归"
				}
				for _, platform := range item.Platforms {
					page := ""
					if item.Season == 1 && day <= todayKey {
						page = firstEpisodes[item.TMDBID][platform]
						if page != "" {
							c.UpdateState = "新剧 · 首集正片可见"
						}
					}
					for _, src := range sources {
						if src.id == platform {
							c.Platforms = append(c.Platforms, platformEntry{ID: platform, Name: src.name, Logo: "/logos/" + platform + ".png", Page: page})
							break
						}
					}
				}
				groups[d] = append(groups[d], c)
			}
		}
	}

	if includeOverseas {
		for _, item := range overseas.Items {
			if item.Movie || (item.TMDBID > 0 && domesticIDs[item.TMDBID]) {
				continue
			}
			byDay := map[string][]int{}
			for _, ep := range item.Episodes {
				byDay[ep.Day] = append(byDay[ep.Day], ep.Number)
			}
			for day, numbers := range byDay {
				if !slices.Contains(numbers, 1) {
					continue
				}
				d, err := time.ParseInLocation(time.DateOnly, day, catalog.Beijing)
				if err != nil {
					continue
				}
				schedData, detailJSON, airedMax := seasonDetailJSON(item, day, todayKey)
				c := card{
					Item:             item,
					EpisodeRange:     episodeRange(numbers),
					ReleaseNote:      releaseNoteFor(numbers, item.TotalEpisodes),
					ScheduleData:     schedData,
					SeasonDetailJSON: detailJSON,
					AiredMaxEp:       airedMax,
					Overseas:         true,
					RegionLabel:      regionLabel(item.Region),
					NetworkLabel:     strings.Join(item.Platforms, " / "),
				}
				enrichCardMeta(&c)
				if item.Season == 1 {
					c.UpdateState = "新剧首播排期"
				} else {
					c.Returning = true
					c.UpdateState = "第 " + strconv.Itoa(item.Season) + " 季回归"
				}
				addOverseasPlatforms(&c, item.Platforms)
				groups[d] = append(groups[d], c)
			}
		}
	}

	var upcoming, recent []dateGroup
	total := 0
	for day, cards := range groups {
		slices.SortStableFunc(cards, func(a, b card) int {
			if a.Returning == b.Returning {
				return 0
			}
			if !a.Returning {
				return -1
			}
			return 1
		})
		g := buildPremiereDateGroup(day, today, cards)
		total += len(cards)
		if !day.Before(today) {
			upcoming = append(upcoming, g)
		} else {
			recent = append(recent, g)
		}
	}
	slices.SortFunc(upcoming, func(a, b dateGroup) int { return a.Day.Compare(b.Day) })
	slices.SortFunc(recent, func(a, b dateGroup) int { return b.Day.Compare(a.Day) })

	var exclusions []rules.Exclusion
	for _, e := range rules.Exclusions() {
		exclusions = append(exclusions, e)
	}
	slices.SortFunc(exclusions, func(a, b rules.Exclusion) int { return strings.Compare(a.Title, b.Title) })

	return pageView{
		Premieres:             true,
		UpcomingPremieres:     upcoming,
		RecentPremieres:       recent,
		PremiereTotal:         total,
		ScheduleStatus:        schedule.Status,
		OverseasStatus:        overseas.Status,
		DramaScope:            scope,
		DramaScopeAllURL:      premieresScopeURL("all"),
		DramaScopeDomesticURL: premieresScopeURL("domestic"),
		DramaScopeOverseasURL: premieresScopeURL("overseas"),
		Excluded:              exclusions,
	}
}

func buildUpdates(snapshots []snapshot, schedule snapshot, official map[string]snapshot, now time.Time, requested string, overseas ...snapshot) pageView {
	var ext snapshot
	if len(overseas) > 0 {
		ext = overseas[0]
	}
	return buildDramaUpdates(snapshots, schedule, ext, official, now, requested, "all")
}

func buildDramaUpdates(snapshots []snapshot, schedule, overseas snapshot, official map[string]snapshot, now time.Time, requested, scope string) pageView {
	scope = normalizeDramaScope(scope)
	includeDomestic := scope != "overseas"
	includeOverseas := scope != "domestic"

	groups := map[time.Time][]card{}
	domesticIDs := map[int64]bool{}
	if includeDomestic {
		firstEpisodes := map[int64]map[string]string{}
		for i, snap := range snapshots {
			if snap.Status != "ok" && snap.Status != "partial" {
				continue
			}
			src := episodeSources[i]
			for _, item := range snap.Items {
				id := rules.EpisodeID(src.id + "/" + item.ID)
				if id > 0 && !item.EvidenceStale && item.Page != "" && slices.ContainsFunc(item.Episodes, func(ep catalog.Episode) bool { return ep.Number == 1 && !ep.Archived }) {
					if firstEpisodes[id] == nil {
						firstEpisodes[id] = map[string]string{}
					}
					firstEpisodes[id][strings.TrimSuffix(src.id, "-episodes")] = item.Page
				}
			}
		}
		today := now.In(catalog.Beijing).Format(time.DateOnly)
		for _, item := range schedule.Items {
			if item.TMDBID > 0 {
				domesticIDs[item.TMDBID] = true
			}
			byDay := map[string][]int{}
			for _, ep := range item.Episodes {
				byDay[ep.Day] = append(byDay[ep.Day], ep.Number)
			}
			for day, numbers := range byDay {
				d, err := time.ParseInLocation(time.DateOnly, day, catalog.Beijing)
				if err != nil {
					continue
				}
				schedData, detailJSON, airedMax := seasonDetailJSON(item, day, today)
				c := card{
					Item:             item,
					EpisodeRange:     episodeRange(numbers),
					ReleaseNote:      releaseNoteFor(numbers, item.TotalEpisodes),
					ScheduleData:     schedData,
					SeasonDetailJSON: detailJSON,
					AiredMaxEp:       airedMax,
				}
				enrichCardMeta(&c)
				premiere := item.Season == 1 && slices.Contains(numbers, 1)
				if premiere {
					c.UpdateState = "新剧首播排期"
					for _, src := range sources {
						if opening, ok := premiereTime(item, src, official[src.id], d); ok {
							c.PremiereTimes = append(c.PremiereTimes, opening)
						}
					}
				}
				for _, platform := range item.Platforms {
					page := ""
					if premiere && day <= today {
						page = firstEpisodes[item.TMDBID][platform]
						if page != "" {
							c.UpdateState = "新剧 · 首集正片可见"
						}
					}
					for _, src := range sources {
						if src.id == platform {
							c.Platforms = append(c.Platforms, platformEntry{ID: platform, Name: src.name, Logo: "/logos/" + platform + ".png", Page: page})
							break
						}
					}
				}
				groups[d] = append(groups[d], c)
			}
		}
		addOfficialEpisodeGaps(groups, snapshots, schedule, now)
	}
	if includeOverseas {
		today := now.In(catalog.Beijing).Format(time.DateOnly)
		for _, item := range overseas.Items {
			if item.Movie || (item.TMDBID > 0 && domesticIDs[item.TMDBID]) {
				continue
			}
			byDay := map[string][]int{}
			for _, ep := range item.Episodes {
				byDay[ep.Day] = append(byDay[ep.Day], ep.Number)
			}
			for day, numbers := range byDay {
				d, err := time.ParseInLocation(time.DateOnly, day, catalog.Beijing)
				if err != nil {
					continue
				}
				schedData, detailJSON, airedMax := seasonDetailJSON(item, day, today)
				c := card{
					Item:             item,
					EpisodeRange:     episodeRange(numbers),
					ReleaseNote:      releaseNoteFor(numbers, item.TotalEpisodes),
					ScheduleData:     schedData,
					SeasonDetailJSON: detailJSON,
					AiredMaxEp:       airedMax,
					Overseas:         true,
					RegionLabel:      regionLabel(item.Region),
					NetworkLabel:     strings.Join(item.Platforms, " / "),
				}
				enrichCardMeta(&c)
				if item.Season == 1 && slices.Contains(numbers, 1) {
					c.UpdateState = "新剧首播排期"
				}
				addOverseasPlatforms(&c, item.Platforms)
				groups[d] = append(groups[d], c)
			}
		}
	}
	var dates []dateGroup
	for day, cards := range groups {
		slices.SortStableFunc(cards, func(a, b card) int {
			aNew, bNew := a.UpdateState != "", b.UpdateState != ""
			if aNew == bNew {
				return 0
			}
			if aNew {
				return -1
			}
			return 1
		})
		dates = append(dates, dateGroup{Day: day, Cards: cards})
	}
	slices.SortFunc(dates, func(a, b dateGroup) int { return a.Day.Compare(b.Day) })
	cal := calendarForScope(dates, now, requested, scope)
	selectedDate := ""
	if strings.TrimSpace(requested) != "" {
		if _, after, ok := strings.Cut(cal.Selected.URL, "date="); ok {
			selectedDate = after
		}
	}
	var exclusions []rules.Exclusion
	for _, e := range rules.Exclusions() {
		exclusions = append(exclusions, e)
	}
	slices.SortFunc(exclusions, func(a, b rules.Exclusion) int { return strings.Compare(a.Title, b.Title) })
	return pageView{
		Calendar:              cal,
		ScheduleStatus:        schedule.Status,
		OverseasStatus:        overseas.Status,
		DramaScope:            scope,
		DramaScopeAllURL:      dramaScopeURL("all", selectedDate),
		DramaScopeDomesticURL: dramaScopeURL("domestic", selectedDate),
		DramaScopeOverseasURL: dramaScopeURL("overseas", selectedDate),
		Excluded:              exclusions,
	}
}
