package tmdb

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/atomjaylee/juhou/internal/catalog"
)

// Netflix supplies the regional release date. TMDB only supplies the episode
// numbers when it agrees with that exact date and identifies a unique title.
func (c *Client) NetflixEpisodes(ctx context.Context, title string, year int, day string) ([]catalog.Item, error) {
	q := url.Values{"query": {title}, "language": {"en-US"}, "include_adult": {"false"}}
	var found struct {
		TotalPages int `json:"total_pages"`
		Results    []struct {
			ID       int64
			Name     string
			Original string `json:"original_name"`
			Date     string `json:"first_air_date"`
		}
	}
	if !c.get(ctx, "search/tv?"+q.Encode(), &found) || found.Results == nil {
		return nil, fmt.Errorf("TMDB search unavailable for Netflix title %q", title)
	}
	if found.TotalPages > 1 {
		return nil, nil
	}
	var id int64
	for _, row := range found.Results {
		if row.ID > 0 && (strings.EqualFold(row.Name, title) || strings.EqualFold(row.Original, title)) && strings.HasPrefix(row.Date, strconv.Itoa(year)+"-") {
			if id != 0 && id != row.ID {
				return nil, nil
			}
			id = row.ID
		}
	}
	if id == 0 {
		return nil, nil
	}
	root := "tv/" + strconv.FormatInt(id, 10)
	var show struct {
		ID       int64
		Name     string
		Poster   string `json:"poster_path"`
		Backdrop string `json:"backdrop_path"`
		Seasons  []seasonRef
	}
	if !c.get(ctx, root+"?language=zh-CN", &show) || show.ID != id {
		return nil, fmt.Errorf("TMDB Netflix series %d unavailable", id)
	}
	var out []catalog.Item
	for _, ref := range calendarSeasons(show.Seasons, day, day) {
		var season struct {
			Number   int `json:"season_number"`
			Episodes []struct {
				Season int    `json:"season_number"`
				Number int    `json:"episode_number"`
				Date   string `json:"air_date"`
			}
		}
		if !c.get(ctx, root+"/season/"+strconv.Itoa(ref.Number)+"?language=zh-CN", &season) || season.Number != ref.Number || season.Episodes == nil {
			return nil, fmt.Errorf("Netflix season %d/%d unavailable", id, ref.Number)
		}
		item := catalog.Item{TMDBID: id, Season: ref.Number, Title: show.Name, Poster: (Artwork{id, show.Poster}).URL()}
		if posterPath.MatchString(show.Backdrop) {
			item.Backdrop = "https://image.tmdb.org/t/p/w1280" + show.Backdrop
		}
		seen := map[int]bool{}
		for _, episode := range season.Episodes {
			if episode.Date == day && episode.Season == ref.Number && episode.Number > 0 && !seen[episode.Number] {
				item.Episodes = append(item.Episodes, catalog.Episode{Number: episode.Number, Day: day})
				seen[episode.Number] = true
			}
		}
		if len(item.Episodes) > 0 {
			out = append(out, item)
		}
	}
	return out, nil
}
