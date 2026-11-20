package main

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
	"github.com/atomjaylee/juhou/internal/iqiyi"
	"github.com/atomjaylee/juhou/internal/mango"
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
	return fetchTracked(ctx, client, tencent.Episodes, []trackedDrama{
		{"mzc002006266llu", "x41025f9wo7", "多喜一家人", tencentEpisodesURL, "https://pic5.iqiyipic.com/image/20260716/7b/12/a_101217618_m_601_260_360.webp"},
		{"mzc002007ircemz", "h4102rct868", "玫瑰战争", "https://v.qq.com/x/cover/mzc002007ircemz/h4102rct868.html", "https://pic2.iqiyipic.com/image/20261109/db/b1/a_101784155_m_601_260_360.webp"},
		{"mzc00200zsqz54y", "v4102cvlyfo", "走马上任", "https://v.qq.com/x/cover/mzc00200zsqz54y/v4102cvlyfo.html", "https://pic8.iqiyipic.com/image/20260530/57/6b/a_100844902_m_601_260_360.webp"},
	})
}

func fetchIqiyiEpisodes(ctx context.Context, client *http.Client, _ time.Time) ([]catalog.Item, error) {
	return iqiyi.DramaEpisodes(ctx, client, "5033289882239001", "折月亮")
}

func fetchMangoEpisodes(ctx context.Context, client *http.Client, _ time.Time) ([]catalog.Item, error) {
	return fetchTracked(ctx, client, mango.Episodes, []trackedDrama{
		{"860383", "24797483", "宝珠", mangoEpisodesURL, "https://0img.hitv.com/preview/sp_images/2026/11/16/202611160905200594784.jpg"},
		{"817372", "24769759", "今天是太阳雨", "https://www.mgtv.com/h/817372.html", "https://2img.hitv.com/preview/sp_images/2025/12/09/202512091024118835026.jpg"},
	})
}

func fetchYoukuEpisodes(ctx context.Context, client *http.Client, _ time.Time) ([]catalog.Item, error) {
	return youku.DramaEpisodes(ctx, client, "aedc393daa324207acea", "谷雨", youkuEpisodesURL, "https://pic1.iqiyipic.com/image/20260517/66/b3/a_100826406_m_601_260_360.webp")
}

type trackedDrama struct{ id, video, title, page, poster string }

func fetchTracked(ctx context.Context, client *http.Client, fetch func(context.Context, *http.Client, string, string) ([]catalog.Episode, error), tracks []trackedDrama) ([]catalog.Item, error) {
	var items []catalog.Item
	var failures []string
	var firstError error
	for _, t := range tracks {
		episodes, err := fetch(ctx, client, t.id, t.video)
		if err != nil {
			failures = append(failures, t.id)
			if firstError == nil {
				firstError = fmt.Errorf("%s: %w", t.title, err)
			}
			continue
		}
		items = append(items, catalog.Item{ID: t.id, Title: t.title, Page: t.page, Poster: t.poster, Episodes: episodes})
	}
	if len(failures) != 0 {
		return items, &catalog.PartialError{FailedKeys: failures, Err: firstError}
	}
	return items, nil
}

// Preserve known days. Only infer a day for newly observed episodes if the
// previous successful check was recent and on the same Beijing calendar day.
func recordEpisodeDays(current []catalog.Item, prior snapshot, now time.Time) {
	today := now.In(catalog.Beijing).Format(time.DateOnly)
	recent := prior.LastSuccess != nil && prior.LastSuccess.In(catalog.Beijing).Format(time.DateOnly) == today && now.Sub(*prior.LastSuccess) >= 0 && now.Sub(*prior.LastSuccess) <= 3*refreshInterval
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
			item.Episodes[j] = ep
			delete(old, ep.Number)
		}
		// Older episodes can leave the current shelf; don't mistake a later
		// return to the shelf for a new episode or erase their calendar record.
		for _, ep := range old {
			ep.Archived = true
			item.Episodes = append(item.Episodes, ep)
		}
	}
}

// Verified show identities for linking the tracked official lists to TMDB season 1.
var episodeTMDBID = map[string]int64{
	"tencent-episodes/mzc002006266llu":    294498,
	"tencent-episodes/mzc002007ircemz":    299276,
	"tencent-episodes/mzc00200zsqz54y":    275297,
	"iqiyi-episodes/5033289882239001":     270431,
	"mango-episodes/860383":               318349,
	"mango-episodes/817372":               307853,
	"youku-episodes/aedc393daa324207acea": 279155,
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

var verifiedPremiereIDs = map[string]int64{
	"iqiyi/3190714930072901":     203483, // 两京十五日
	"youku/cecdae482cad4e049926": 270429, // 无声的回响
	"mango/860383":               318349, // 宝珠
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
		verified := verifiedPremiereIDs[src.id+"/"+item.ID]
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

func buildUpdates(snapshots []snapshot, schedule snapshot, official map[string]snapshot, now time.Time, requested string) pageView {
	firstEpisodes := map[int64]map[string]string{}
	for i, snap := range snapshots {
		if snap.Status != "ok" && snap.Status != "partial" {
			continue
		}
		src := episodeSources[i]
		for _, item := range snap.Items {
			id := episodeTMDBID[src.id+"/"+item.ID]
			if id > 0 && !item.EvidenceStale && item.Page != "" && slices.ContainsFunc(item.Episodes, func(ep catalog.Episode) bool { return ep.Number == 1 && !ep.Archived }) {
				if firstEpisodes[id] == nil {
					firstEpisodes[id] = map[string]string{}
				}
				firstEpisodes[id][strings.TrimSuffix(src.id, "-episodes")] = item.Page
			}
		}
	}
	groups := map[time.Time][]card{}
	today := now.In(catalog.Beijing).Format(time.DateOnly)
	for _, item := range schedule.Items {
		byDay := map[string][]int{}
		for _, ep := range item.Episodes {
			byDay[ep.Day] = append(byDay[ep.Day], ep.Number)
		}
		for day, numbers := range byDay {
			d, err := time.ParseInLocation(time.DateOnly, day, catalog.Beijing)
			if err != nil {
				continue
			}
			c := card{Item: item, EpisodeRange: episodeRange(numbers)}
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
	var dates []dateGroup
	for day, cards := range groups {
		dates = append(dates, dateGroup{Day: day, Cards: cards})
	}
	slices.SortFunc(dates, func(a, b dateGroup) int { return a.Day.Compare(b.Day) })
	return pageView{Calendar: calendarFor(dates, now, requested), ScheduleStatus: schedule.Status}
}
