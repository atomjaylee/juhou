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
	for _, t := range tracks {
		episodes, err := fetch(ctx, client, t.id, t.video)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", t.title, err)
		}
		items = append(items, catalog.Item{ID: t.id, Title: t.title, Page: t.page, Poster: t.poster, Episodes: episodes})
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
					ep.Day = previous.Day
				}
				if ep.Day != "" && ep.Day == previous.Day {
					ep.AccessOnDay = previous.AccessOnDay
					if ep.AccessOnDay == nil {
						ep.AccessOnDay = &previous.Access
					}
				}
			} else if ep.Day == "" && recent && maxPrevious > 0 && ep.Number > maxPrevious {
				ep.Day = today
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

func episodeLabel(numbers []int) string {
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
	return "第 " + strings.Join(labels, "、") + " 集"
}

func buildUpdates(snapshots []snapshot, schedule snapshot, now time.Time, requested string) pageView {
	var statuses []sourceStatus
	groups := map[string][]card{}
	var latest []card
	type episodeRef struct {
		show           int64
		season, number int
	}
	official := map[episodeRef]map[string]catalog.Episode{}
	planned := map[episodeRef]bool{}
	for _, item := range schedule.Items {
		for _, episode := range item.Episodes {
			planned[episodeRef{item.TMDBID, item.Season, episode.Number}] = true
		}
	}
	for i, snap := range snapshots {
		src := episodeSources[i]
		logo := "/logos/" + strings.TrimSuffix(src.id, "-episodes") + ".png"
		status := sourceStatus{Name: src.name, Logo: logo, URL: src.url, Status: snap.Status}
		if snap.LastSuccess != nil {
			status.Updated = snap.LastSuccess.In(catalog.Beijing).Format("01月02日 15:04")
		}
		statuses = append(statuses, status)
		for _, item := range snap.Items {
			base := card{Item: item, Platforms: []platformEntry{{ID: src.id, Name: src.name, Logo: logo, Page: item.Page}}}
			progress := base
			for _, access := range []string{"", "会员", "SVIP", "付费条件见平台"} {
				n := 0
				for _, ep := range item.Episodes {
					if !ep.Archived && ep.Access == access {
						n = max(n, ep.Number)
					}
				}
				if n > 0 {
					label := "已到第 " + strconv.Itoa(n) + " 集"
					if access != "" {
						label = access + " · " + label
					}
					progress.UpdateLabels = append(progress.UpdateLabels, label)
				}
			}
			if len(progress.UpdateLabels) > 0 {
				if snap.Status == "stale" {
					progress.UpdateState = "上次核对"
				}
				latest = append(latest, progress)
			}
			byDay := map[string][]catalog.Episode{}
			for _, ep := range item.Episodes {
				ref := episodeRef{episodeTMDBID[src.id+"/"+item.ID], 1, ep.Number}
				if ref.show > 0 && !ep.Archived && snap.Status == "ok" {
					if official[ref] == nil {
						official[ref] = map[string]catalog.Episode{}
					}
					official[ref][strings.TrimSuffix(src.id, "-episodes")] = ep
				}
				if ep.Day != "" && (!planned[ref] || schedule.Status != "ok") {
					if ep.AccessOnDay != nil {
						ep.Access = *ep.AccessOnDay
					}
					byDay[ep.Day] = append(byDay[ep.Day], ep)
				}
			}
			for day, episodes := range byDay {
				state := "已核实正片"
				if src.id == iqiyiUpdateSource.id || src.id == "youku-episodes" {
					state = "平台标注发布日期"
				}
				c := base
				c.UpdateState = state
				for _, access := range []string{"", "会员", "SVIP", "付费条件见平台"} {
					var nums []int
					for _, ep := range episodes {
						if ep.Access == access {
							nums = append(nums, ep.Number)
						}
					}
					if len(nums) > 0 {
						label := episodeLabel(nums)
						if access != "" {
							label = access + " · " + label
						}
						c.UpdateLabels = append(c.UpdateLabels, label)
					}
				}
				groups[day] = append(groups[day], c)
			}
		}
	}
	if schedule.Status == "ok" {
		for _, item := range schedule.Items {
			byDay := map[string][]int{}
			for _, ep := range item.Episodes {
				byDay[ep.Day] = append(byDay[ep.Day], ep.Number)
			}
			for day, numbers := range byDay {
				c := card{Item: item, TMDBURL: item.Page, UpdateState: "TMDB 排期", UpdateLabels: []string{"第 " + strconv.Itoa(item.Season) + " 季 · " + episodeLabel(numbers)}}
				for _, platform := range item.Platforms {
					for _, src := range sources {
						if src.id == platform {
							c.Platforms = append(c.Platforms, platformEntry{ID: platform, Name: src.name, Logo: "/logos/" + platform + ".png"})
							break
						}
					}
					var confirmed []int
					for _, n := range numbers {
						if ep, ok := official[episodeRef{item.TMDBID, item.Season, n}][platform]; ok {
							if day <= now.In(catalog.Beijing).Format(time.DateOnly) && (ep.Day == "" || ep.Day == day) {
								confirmed = append(confirmed, n)
							}
						}
					}
					if len(confirmed) > 0 {
						c.UpdateLabels = append(c.UpdateLabels, "平台正片可见 · "+episodeLabel(confirmed))
					}
				}
				groups[day] = append(groups[day], c)
			}
		}
	}
	var dates []dateGroup
	for day, cards := range groups {
		if d, err := time.ParseInLocation(time.DateOnly, day, catalog.Beijing); err == nil {
			dates = append(dates, dateGroup{Day: d, Cards: cards})
		}
	}
	slices.SortFunc(dates, func(a, b dateGroup) int { return a.Day.Compare(b.Day) })
	calendar := calendarFor(dates, now, requested)
	view := pageView{Calendar: calendar, Sources: statuses, ScheduleStatus: schedule.Status}
	if calendar.Selected.Today {
		view.LatestEpisodes = latest
	}
	return view
}
