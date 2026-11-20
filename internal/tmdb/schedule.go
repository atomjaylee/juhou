package tmdb

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
)

const CalendarSource = "https://www.themoviedb.org/tv/on-the-air?view=calendar"

// TMDB network IDs for the four streaming services in scope. Overseas editions
// are not treated as interchangeable with these networks.
var networks = map[int]string{1330: "iqiyi", 1419: "youku", 1631: "mango", 2007: "tencent"}
var excludedGenres = []int{16, 99, 10762, 10763, 10764, 10767}

// TMDB keywords for AI-generated media, not for stories about AI.
var generatedKeywords = []int{374887, 385701, 386289, 372737}

// These entries lack TMDB genre tags; their official iQiyi pages classify
// 大千小镇 as animation and 李哪吒上学记 as children's variety.
var nonDramaOverrides = []int64{331441, 342148}

type seasonRef struct {
	Number int    `json:"season_number"`
	Date   string `json:"air_date"`
}

func (c *Client) Calendar(ctx context.Context, now time.Time) ([]catalog.Item, error) {
	local := now.In(catalog.Beijing)
	start, end := local.AddDate(0, 0, -14).Format(time.DateOnly), local.AddDate(0, 0, 14).Format(time.DateOnly)
	ids, err := c.discoverCalendar(ctx, start, end)
	if err != nil {
		return nil, err
	}
	var items []catalog.Item
	var mu sync.Mutex
	jobs := make(chan int64)
	var firstError error
	completed := map[int64]bool{}
	var failed []int64
	var workers sync.WaitGroup
	for range 5 {
		workers.Go(func() {
			for id := range jobs {
				found, err := c.calendarTitle(ctx, id, start, end)
				mu.Lock()
				completed[id] = true
				if err != nil {
					if firstError == nil {
						firstError = err
					}
					failed = append(failed, id)
				} else {
					items = append(items, found...)
				}
				mu.Unlock()
			}
		})
	}
submit:
	for _, id := range ids {
		select {
		case jobs <- id:
		case <-ctx.Done():
			break submit
		}
	}
	close(jobs)
	workers.Wait()
	for _, id := range ids {
		if !completed[id] {
			failed = append(failed, id)
		}
	}
	if firstError == nil {
		firstError = ctx.Err()
	}
	slices.SortFunc(items, func(a, b catalog.Item) int {
		if a.TMDBID == b.TMDBID {
			return a.Season - b.Season
		}
		if a.TMDBID < b.TMDBID {
			return -1
		}
		return 1
	})
	if len(failed) > 0 {
		return items, &catalog.PartialError{FailedIDs: failed, Err: firstError}
	}
	return items, nil
}

func (c *Client) discoverCalendar(ctx context.Context, start, end string) ([]int64, error) {
	q := url.Values{"language": {"zh-CN"}, "air_date.gte": {start}, "air_date.lte": {end}, "timezone": {"Asia/Shanghai"}, "include_adult": {"false"}, "without_genres": {"16,99,10762,10763,10764,10767"}}
	set := map[int64]bool{}
	for _, region := range []string{"CN", "HK", "TW"} {
		q.Set("with_origin_country", region)
		pages := 1
		for page := 1; page <= pages; page++ {
			q.Set("page", strconv.Itoa(page))
			var list struct {
				Page       int
				TotalPages int `json:"total_pages"`
				Results    []struct {
					ID     int64
					Genres []int `json:"genre_ids"`
				}
			}
			if !c.get(ctx, "discover/tv?"+q.Encode(), &list) || list.Page != page || list.TotalPages < 0 || list.TotalPages > 25 || list.Results == nil {
				return nil, fmt.Errorf("TMDB discovery %s page %d unavailable or incomplete", region, page)
			}
			pages = list.TotalPages
			for _, row := range list.Results {
				if row.ID > 0 && !slices.ContainsFunc(row.Genres, func(g int) bool { return slices.Contains(excludedGenres, g) }) {
					set[row.ID] = true
				}
			}
		}
	}
	var ids []int64
	for id := range set {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids, nil
}

func (c *Client) calendarTitle(ctx context.Context, id int64, start, end string) ([]catalog.Item, error) {
	if slices.Contains(nonDramaOverrides, id) {
		return nil, nil
	}
	root := "tv/" + strconv.FormatInt(id, 10)
	var show struct {
		ID       int64
		Name     string
		Type     string
		Adult    bool
		Poster   string `json:"poster_path"`
		Backdrop string `json:"backdrop_path"`
		Networks []struct{ ID int }
		Keywords struct{ Results []struct{ ID int } }
		Credits  struct {
			Cast []struct {
				Name         string
				OriginalName string `json:"original_name"`
			}
		}
		Seasons []seasonRef
	}
	if !c.get(ctx, root+"?language=zh-CN&append_to_response=keywords,credits", &show) || show.ID != id {
		return nil, fmt.Errorf("TMDB series %d unavailable", id)
	}
	if show.Adult || (show.Type != "Scripted" && show.Type != "Miniseries") || show.Name == "" {
		return nil, nil
	}
	for _, keyword := range show.Keywords.Results {
		if slices.Contains(generatedKeywords, keyword.ID) {
			return nil, nil
		}
	}
	var platforms []string
	for _, network := range show.Networks {
		if platform := networks[network.ID]; platform != "" && !slices.Contains(platforms, platform) {
			platforms = append(platforms, platform)
		}
	}
	if len(platforms) == 0 {
		return nil, nil
	}
	var items []catalog.Item
	for _, ref := range calendarSeasons(show.Seasons, start, end) {
		number := strconv.Itoa(ref.Number)
		var season struct {
			Number   int `json:"season_number"`
			Episodes []struct {
				Number int    `json:"episode_number"`
				Season int    `json:"season_number"`
				Date   string `json:"air_date"`
			}
		}
		if !c.get(ctx, root+"/season/"+number+"?language=zh-CN", &season) || season.Number != ref.Number || season.Episodes == nil {
			return nil, fmt.Errorf("TMDB series %d season %d unavailable", id, ref.Number)
		}
		page := "https://www.themoviedb.org/" + root + "/season/" + number + "?language=zh-CN"
		item := catalog.Item{ID: root + "/" + number, Title: show.Name, Page: page, Poster: (Artwork{ID: id, Path: show.Poster}).URL(), TMDBID: id, Season: ref.Number, Platforms: platforms}
		for _, actor := range show.Credits.Cast[:min(12, len(show.Credits.Cast))] {
			item.Cast = append(item.Cast, actor.Name, actor.OriginalName)
		}
		if posterPath.MatchString(show.Backdrop) {
			item.Backdrop = "https://image.tmdb.org/t/p/w1280" + show.Backdrop
		}
		seen := map[int]bool{}
		for _, ep := range season.Episodes {
			if ep.Number <= 0 || ep.Season != ref.Number || ep.Date < start || ep.Date > end || seen[ep.Number] {
				continue
			}
			if _, err := time.Parse(time.DateOnly, ep.Date); err != nil {
				continue
			}
			seen[ep.Number] = true
			item.Episodes = append(item.Episodes, catalog.Episode{Number: ep.Number, Day: ep.Date})
		}
		if len(item.Episodes) != 0 {
			items = append(items, item)
		}
	}
	return items, nil
}

func calendarSeasons(refs []seasonRef, start, end string) []seasonRef {
	var out []seasonRef
	var previous seasonRef
	for _, ref := range refs {
		if ref.Number < 1 || ref.Date > end {
			continue
		}
		if ref.Date == "" || ref.Date >= start {
			out = append(out, ref)
		} else if ref.Date > previous.Date {
			previous = ref
		}
	}
	if previous.Number > 0 {
		out = append(out, previous)
	}
	return out
}
