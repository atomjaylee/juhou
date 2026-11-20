package tmdb

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
)

const DigitalSource = "https://www.themoviedb.org/movie"

// Mainland digital release entries are leads, not proof of current playback.
func (c *Client) DigitalMovies(ctx context.Context, now time.Time) ([]catalog.Item, error) {
	local := now.In(catalog.Beijing)
	start := local.AddDate(0, 0, -7).Format(time.DateOnly)
	end := local.AddDate(0, 0, 7).Format(time.DateOnly)
	q := url.Values{"language": {"zh-CN"}, "region": {"CN"}, "with_release_type": {"4"}, "release_date.gte": {start}, "release_date.lte": {end}, "include_adult": {"false"}}
	var items []catalog.Item
	seen := map[int64]bool{}
	pages := 1
	for page := 1; page <= pages; page++ {
		q.Set("page", strconv.Itoa(page))
		var list struct {
			Page       int
			TotalPages int `json:"total_pages"`
			Results    []struct{ ID int64 }
		}
		if !c.get(ctx, "discover/movie?"+q.Encode(), &list) || list.Page != page || list.TotalPages < 0 || list.TotalPages > 10 || list.Results == nil {
			return nil, fmt.Errorf("TMDB mainland digital discovery incomplete on page %d", page)
		}
		pages = list.TotalPages
		for _, candidate := range list.Results {
			if candidate.ID < 1 || seen[candidate.ID] {
				continue
			}
			seen[candidate.ID] = true
			found, err := c.digitalMovie(ctx, candidate.ID, start, end)
			if err != nil {
				return nil, err
			}
			items = append(items, found...)
		}
	}
	return items, nil
}

func (c *Client) digitalMovie(ctx context.Context, id int64, start, end string) ([]catalog.Item, error) {
	number := strconv.FormatInt(id, 10)
	var detail struct {
		ID      int64
		Title   string
		Adult   bool
		Poster  string `json:"poster_path"`
		Credits struct {
			Crew []struct {
				Job, Name string
				Original  string `json:"original_name"`
			}
		}
		Dates struct {
			Results []struct {
				Region  string `json:"iso_3166_1"`
				Entries []struct {
					Date string `json:"release_date"`
					Type int
				} `json:"release_dates"`
			}
		} `json:"release_dates"`
	}
	if !c.get(ctx, "movie/"+number+"?language=zh-CN&append_to_response=release_dates,credits", &detail) || detail.ID != id || detail.Dates.Results == nil {
		return nil, fmt.Errorf("TMDB digital release details unavailable for %d", id)
	}
	if detail.Adult || detail.Title == "" {
		return nil, nil
	}
	item := catalog.Item{ID: number, TMDBID: id, Title: detail.Title, Movie: true, Page: "https://www.themoviedb.org/movie/" + number, Poster: (Artwork{id, detail.Poster}).URL()}
	for _, actor := range detail.Credits.Crew {
		if actor.Job == "Director" {
			item.Directors = append(item.Directors, actor.Name, actor.Original)
		}
	}
	var result []catalog.Item
	seen := map[string]bool{}
	for _, region := range detail.Dates.Results {
		if region.Region != "CN" {
			continue
		}
		for _, release := range region.Entries {
			if release.Type != 4 || len(release.Date) < 10 {
				continue
			}
			day := release.Date[:10]
			d, err := time.Parse(time.DateOnly, day)
			if err != nil || day < start || day > end || seen[day] {
				continue
			}
			seen[day] = true
			item.Date = d.Format("2006年1月2日")
			result = append(result, item)
		}
	}
	return result, nil
}
