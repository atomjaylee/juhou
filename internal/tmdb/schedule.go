package tmdb

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
	"github.com/atomjaylee/juhou/internal/jobs"
	"github.com/atomjaylee/juhou/internal/rules"
)

const CalendarSource = "https://www.themoviedb.org/tv/on-the-air?view=calendar"

// TMDB network IDs for the four streaming services in scope. Overseas editions
// are not treated as interchangeable with these networks.
var networks = map[int]string{1330: "iqiyi", 1419: "youku", 1631: "mango", 2007: "tencent"}
var excludedGenres = []int{16, 99, 10762, 10763, 10764, 10767}

// TMDB keywords for AI-generated media, not for stories about AI.
var generatedKeywords = []int{374887, 385701, 386289, 372737}

type seasonRef struct {
	Number int    `json:"season_number"`
	Date   string `json:"air_date"`
}

func (c *Client) TVSeasons(ctx context.Context, id int64) (numbers []int, lastAired int, err error) {
	var show struct {
		ID          int64
		Seasons     []seasonRef
		LastEpisode struct {
			Season int `json:"season_number"`
		} `json:"last_episode_to_air"`
	}
	path := "tv/" + strconv.FormatInt(id, 10) + "?language=zh-CN"
	if id < 1 || !c.get(ctx, path, &show) || show.ID != id {
		return nil, 0, fmt.Errorf("TMDB series %d unavailable", id)
	}
	for _, season := range show.Seasons {
		if season.Number > 0 {
			numbers = append(numbers, season.Number)
		}
	}
	slices.Sort(numbers)
	return slices.Compact(numbers), show.LastEpisode.Season, nil
}

type tvSeason struct {
	Number   int           `json:"season_number"`
	Episodes []tmdbEpisode `json:"episodes"`
	Credits  castCredits
}

func (c *Client) readTVSeason(ctx context.Context, id int64, number int, withCredits bool) (tvSeason, error) {
	var season tvSeason
	path := fmt.Sprintf("tv/%d/season/%d?language=zh-CN", id, number)
	if withCredits {
		path += "&append_to_response=credits"
	}
	if id < 1 || number < 1 || !c.get(ctx, path, &season) || season.Number != number || season.Episodes == nil {
		return tvSeason{}, fmt.Errorf("TMDB series %d season %d unavailable", id, number)
	}
	return season, nil
}

func (c *Client) TVSeasonEpisodes(ctx context.Context, id int64, number int) ([]catalog.Episode, error) {
	season, err := c.readTVSeason(ctx, id, number, false)
	if err != nil {
		return nil, err
	}
	_, episodes := collectSeasonEpisodes(season.Episodes, number, "", "")
	return episodes, nil
}

func (c *Client) TVSeasonDetails(ctx context.Context, id int64, number int) (catalog.Item, error) {
	season, err := c.readTVSeason(ctx, id, number, true)
	if err != nil {
		return catalog.Item{}, err
	}
	cast := season.Credits.castDetails()
	if len(cast) == 0 {
		var credits castCredits
		if c.get(ctx, fmt.Sprintf("tv/%d/credits?language=zh-CN", id), &credits) {
			cast = credits.castDetails()
		}
	}
	_, episodes := collectSeasonEpisodes(season.Episodes, number, "", "")
	return catalog.Item{TMDBID: id, Season: number, CastDetails: cast, SeasonEpisodes: episodes, TotalEpisodes: len(episodes)}, nil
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
	queue := make(chan int64)
	var firstError error
	completed := map[int64]bool{}
	var failed []int64
	var workers sync.WaitGroup
	for range 5 {
		workers.Go(func() {
			for id := range queue {
				found, err := jobs.Call("tmdb calendarTitle", func() ([]catalog.Item, error) { return c.calendarTitle(ctx, id, start, end) })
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
		case queue <- id:
		case <-ctx.Done():
			break submit
		}
	}
	close(queue)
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

type castCredits struct {
	Cast []struct {
		ID           int64
		Name         string
		OriginalName string `json:"original_name"`
		Character    string
		ProfilePath  string `json:"profile_path"`
	}
}

func (credits castCredits) castAliases() []string {
	var cast []string
	for _, actor := range credits.Cast[:min(12, len(credits.Cast))] {
		cast = append(cast, actor.Name, actor.OriginalName)
	}
	return cast
}

func (credits castCredits) castDetails() []catalog.CastMember {
	var cast []catalog.CastMember
	for _, actor := range credits.Cast[:min(12, len(credits.Cast))] {
		name := strings.TrimSpace(actor.Name)
		if name == "" {
			name = strings.TrimSpace(actor.OriginalName)
		}
		if name == "" {
			continue
		}
		member := catalog.CastMember{PersonID: actor.ID, Name: name, Role: strings.TrimSpace(actor.Character)}
		if posterPath.MatchString(actor.ProfilePath) {
			member.Avatar = "https://image.tmdb.org/t/p/w185" + actor.ProfilePath
		}
		cast = append(cast, member)
	}
	return cast
}

func (c *Client) calendarTitle(ctx context.Context, id int64, start, end string) ([]catalog.Item, error) {
	if rules.TMDBExcluded(id) {
		return nil, nil
	}
	root := "tv/" + strconv.FormatInt(id, 10)
	var show struct {
		ID          int64
		Name        string
		Type        string
		Adult       bool
		Overview    string
		VoteAverage float64 `json:"vote_average"`
		FirstAir    string  `json:"first_air_date"`
		Genres      []struct {
			ID   int
			Name string
		}
		Poster   string `json:"poster_path"`
		Backdrop string `json:"backdrop_path"`
		Networks []struct{ ID int }
		Keywords struct{ Results []struct{ ID int } }
		Credits  castCredits
		Seasons  []seasonRef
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
			Number   int           `json:"season_number"`
			Episodes []tmdbEpisode `json:"episodes"`
			Credits  castCredits
		}
		if !c.get(ctx, root+"/season/"+number+"?language=zh-CN&append_to_response=credits", &season) || season.Number != ref.Number || season.Episodes == nil {
			return nil, fmt.Errorf("TMDB series %d season %d unavailable", id, ref.Number)
		}
		page := "https://www.themoviedb.org/" + root + "/season/" + number + "?language=zh-CN"
		var genres []string
		for _, g := range show.Genres {
			if name := localizeGenre(g.Name); name != "" && !slices.Contains(genres, name) {
				genres = append(genres, name)
			}
		}
		windowEps, seasonEps := collectSeasonEpisodes(season.Episodes, ref.Number, start, end)
		item := catalog.Item{
			ID:             root + "/" + number,
			Title:          show.Name,
			Page:           page,
			Poster:         (Artwork{ID: id, Path: show.Poster}).URL(),
			TMDBID:         id,
			Season:         ref.Number,
			Platforms:      platforms,
			Overview:       trimOverview(show.Overview),
			VoteAverage:    roundRating(show.VoteAverage),
			Year:           parseYearPrefix(show.FirstAir),
			Genres:         genres,
			Cast:           show.Credits.castAliases(),
			CastDetails:    season.Credits.castDetails(),
			TotalEpisodes:  len(season.Episodes),
			Episodes:       windowEps,
			SeasonEpisodes: seasonEps,
		}
		if posterPath.MatchString(show.Backdrop) {
			item.Backdrop = "https://image.tmdb.org/t/p/w1280" + show.Backdrop
		}
		if len(item.Episodes) != 0 {
			items = append(items, item)
		}
	}
	return items, nil
}

type tmdbEpisode struct {
	Number   int    `json:"episode_number"`
	Season   int    `json:"season_number"`
	Date     string `json:"air_date"`
	Name     string `json:"name"`
	Overview string `json:"overview"`
	Runtime  int    `json:"runtime"`
}

// collectSeasonEpisodes preserves both the active calendar window episodes and
// the complete season episode list (including undated TBA episodes).
func collectSeasonEpisodes(raw []tmdbEpisode, seasonNum int, start, end string) (windowEps, fullEps []catalog.Episode) {
	seen := map[int]bool{}
	for _, ep := range raw {
		if ep.Number <= 0 || ep.Season != seasonNum || seen[ep.Number] {
			continue
		}
		seen[ep.Number] = true
		day := ""
		if _, err := time.Parse(time.DateOnly, ep.Date); err == nil {
			day = ep.Date
		}
		entry := catalog.Episode{
			Number:   ep.Number,
			Day:      day,
			Name:     strings.TrimSpace(ep.Name),
			Overview: trimEpisodeOverview(ep.Overview),
			Runtime:  max(0, ep.Runtime),
		}
		fullEps = append(fullEps, entry)
		if day != "" && day >= start && day <= end {
			windowEps = append(windowEps, entry)
		}
	}
	return windowEps, fullEps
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
