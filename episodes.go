package main

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
	"github.com/atomjaylee/juhou/internal/iqiyi"
	"github.com/atomjaylee/juhou/internal/tencent"
)

const tencentEpisodesURL = "https://v.qq.com/x/cover/mzc002006266llu/x41025f9wo7.html"
const iqiyiEpisodesURL = "https://www.iqiyi.com/v_1nj820ys5vg.html"

var updateSource = source{"tencent-episodes", "腾讯视频", tencentEpisodesURL, false, false, fetchEpisodes}
var iqiyiUpdateSource = source{"iqiyi-episodes", "爱奇艺", iqiyiEpisodesURL, false, false, fetchIqiyiEpisodes}
var episodeSources = []source{updateSource, iqiyiUpdateSource}

func fetchEpisodes(ctx context.Context, client *http.Client, _ time.Time) ([]catalog.Item, error) {
	const cid = "mzc002006266llu"
	episodes, err := tencent.Episodes(ctx, client, cid, "x41025f9wo7")
	if err != nil {
		return nil, err
	}
	return []catalog.Item{{ID: cid, Title: "多喜一家人", Page: tencentEpisodesURL,
		Poster: "https://pic5.iqiyipic.com/image/20260716/7b/12/a_101217618_m_601_260_360.webp", Episodes: episodes}}, nil
}

func fetchIqiyiEpisodes(ctx context.Context, client *http.Client, _ time.Time) ([]catalog.Item, error) {
	return iqiyi.DramaEpisodes(ctx, client, "5033289882239001", "折月亮")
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

func buildUpdates(snapshots []snapshot, now time.Time, requested string) pageView {
	var statuses []sourceStatus
	groups := map[string][]card{}
	for i, snap := range snapshots {
		src := episodeSources[i]
		logo := "/logos/" + strings.TrimSuffix(src.id, "-episodes") + ".png"
		status := sourceStatus{Name: src.name, Logo: logo, URL: src.url, Status: snap.Status}
		if snap.LastSuccess != nil {
			status.Updated = snap.LastSuccess.In(catalog.Beijing).Format("01月02日 15:04")
		}
		statuses = append(statuses, status)
		for _, item := range snap.Items {
			byDay := map[string][]catalog.Episode{}
			for _, ep := range item.Episodes {
				if ep.Day != "" {
					byDay[ep.Day] = append(byDay[ep.Day], ep)
				}
			}
			for day, episodes := range byDay {
				state := "已核实正片"
				if src.id == iqiyiUpdateSource.id {
					state = "平台标注发布日期"
				}
				c := card{Item: item, Platforms: []platformEntry{{ID: src.id, Name: src.name, Logo: logo, Page: item.Page}}, UpdateState: state}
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
	var dates []dateGroup
	for day, cards := range groups {
		if d, err := time.ParseInLocation(time.DateOnly, day, catalog.Beijing); err == nil {
			dates = append(dates, dateGroup{Day: d, Cards: cards})
		}
	}
	slices.SortFunc(dates, func(a, b dateGroup) int { return a.Day.Compare(b.Day) })
	return pageView{Calendar: calendarFor(dates, now, requested), Sources: statuses}
}
