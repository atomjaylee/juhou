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

func buildUpdates(snapshots []snapshot, schedule snapshot, official map[string]snapshot, now time.Time, requested string, netflix ...snapshot) pageView {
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
	var status []sourceStatus
	for _, snap := range netflix {
		status = append(status, netflixStatus(snap))
		for _, item := range snap.Items {
			if !item.Movie {
				if day, c, ok := netflixCard(item, now, snap.Status == "stale"); ok {
					groups[day] = append(groups[day], c)
				}
			}
		}
	}
	var dates []dateGroup
	for day, cards := range groups {
		dates = append(dates, dateGroup{Day: day, Cards: cards})
	}
	slices.SortFunc(dates, func(a, b dateGroup) int { return a.Day.Compare(b.Day) })
	var exclusions []rules.Exclusion
	for _, e := range rules.Exclusions() {
		exclusions = append(exclusions, e)
	}
	slices.SortFunc(exclusions, func(a, b rules.Exclusion) int { return strings.Compare(a.Title, b.Title) })
	return pageView{Calendar: calendarFor(dates, now, requested), ScheduleStatus: schedule.Status, Excluded: exclusions, Sources: status}
}
