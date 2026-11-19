package main

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
	"github.com/atomjaylee/juhou/internal/tencent"
)

const tencentEpisodesURL = "https://v.qq.com/x/cover/mzc002006266llu/x41025f9wo7.html"
const updatePlanURL = "https://m.163.com/dy/article/LC27AEN60531OTWG.html"

var updateSource = source{"tencent-episodes", "腾讯视频", tencentEpisodesURL, false, false, fetchEpisodes}

func fetchEpisodes(ctx context.Context, client *http.Client, _ time.Time) ([]catalog.Item, error) {
	const cid = "mzc002006266llu"
	episodes, err := tencent.Episodes(ctx, client, cid, "x41025f9wo7")
	if err != nil {
		return nil, err
	}
	return []catalog.Item{{ID: cid, Title: "多喜一家人", Page: tencentEpisodesURL,
		Poster: "https://pic5.iqiyipic.com/image/20260716/7b/12/a_101217618_m_601_260_360.webp", Episodes: episodes}}, nil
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
					ep.Access = previous.Access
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
			item.Episodes = append(item.Episodes, ep)
		}
	}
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

func buildUpdates(snap snapshot, now time.Time, requested string) pageView {
	const logo = "/logos/tencent.png"
	status := sourceStatus{Name: "腾讯视频", Logo: logo, URL: tencentEpisodesURL, Status: snap.Status}
	if snap.LastSuccess != nil {
		status.Updated = snap.LastSuccess.In(catalog.Beijing).Format("01月02日 15:04")
	}
	groups := map[string][]card{}
	for _, item := range snap.Items {
		byDay := map[string][]catalog.Episode{}
		for _, ep := range item.Episodes {
			if ep.Day != "" {
				byDay[ep.Day] = append(byDay[ep.Day], ep)
			}
		}
		for day, episodes := range byDay {
			c := card{Item: item, Platforms: []platformEntry{{ID: updateSource.id, Name: "腾讯视频", Logo: logo, Page: item.Page}}, UpdateState: "已核实正片"}
			for _, access := range []string{"", "会员", "SVIP"} {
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
	const planDay = "2026-11-19"
	// A dated third-party plan is visible as a reference, never as a confirmation.
	plan := []int{9, 10}
	for _, item := range snap.Items {
		if item.ID != "mzc002006266llu" {
			continue
		}
		plan = slices.DeleteFunc(plan, func(n int) bool {
			return slices.ContainsFunc(item.Episodes, func(ep catalog.Episode) bool { return ep.Number == n && ep.Day == planDay })
		})
	}
	if len(plan) > 0 {
		planState := "排期参考 · 未核实正片"
		if now.In(catalog.Beijing).Format(time.DateOnly) > planDay {
			planState = "历史排期参考 · 未核实正片"
		}
		if len(groups[planDay]) > 0 {
			c := &groups[planDay][0]
			c.UpdateLabels = append(c.UpdateLabels, "待核实 · "+episodeLabel(plan))
			c.UpdateState, c.UpdateSource = "部分集数已核实", updatePlanURL
		} else {
			groups[planDay] = append(groups[planDay], card{Item: catalog.Item{Title: "多喜一家人", Page: tencentEpisodesURL,
				Poster: "https://pic5.iqiyipic.com/image/20260716/7b/12/a_101217618_m_601_260_360.webp"},
				Platforms:    []platformEntry{{ID: updateSource.id, Name: "腾讯视频", Logo: logo, Page: tencentEpisodesURL}},
				UpdateLabels: []string{episodeLabel(plan)}, UpdateState: planState, UpdateSource: updatePlanURL})
		}
	}
	var dates []dateGroup
	for day, cards := range groups {
		if d, err := time.ParseInLocation(time.DateOnly, day, catalog.Beijing); err == nil {
			dates = append(dates, dateGroup{Day: d, Cards: cards})
		}
	}
	slices.SortFunc(dates, func(a, b dateGroup) int { return a.Day.Compare(b.Day) })
	return pageView{Calendar: calendarFor(dates, now, requested), Sources: []sourceStatus{status}}
}
