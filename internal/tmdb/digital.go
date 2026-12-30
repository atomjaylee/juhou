package tmdb

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
	"github.com/atomjaylee/juhou/internal/jobs"
)

const DigitalSource = "https://www.themoviedb.org/movie"

const maxOverseasDigitalPages = 4

var usStreamingProviders = map[int]string{
	8:    "Netflix",
	1796: "Netflix",
	350:  "Apple TV+",
	337:  "Disney+",
	9:    "Prime Video",
	119:  "Prime Video",
	1899: "Max",
	15:   "Hulu",
	531:  "Paramount+",
	386:  "Peacock",
}

func trimText(raw string, maxRunes int) string {
	s := strings.Join(strings.Fields(strings.TrimSpace(raw)), " ")
	runes := []rune(s)
	if maxRunes > 1 && len(runes) > maxRunes {
		return string(runes[:maxRunes-1]) + "…"
	}
	return s
}

func trimOverview(raw string) string {
	return trimText(raw, 280)
}

func trimEpisodeOverview(raw string) string {
	return trimText(raw, 96)
}

func roundRating(v float64) float64 {
	if v <= 0 {
		return 0
	}
	return math.Round(v*10) / 10
}

func parseYearPrefix(date string) int {
	if len(date) < 4 {
		return 0
	}
	y, err := strconv.Atoi(date[:4])
	if err != nil || y < 1900 || y > 2100 {
		return 0
	}
	return y
}

var genreCN = map[string]string{
	"Action & Adventure": "动作冒险",
	"Sci-Fi & Fantasy":   "科幻奇幻",
	"War & Politics":     "战争政治",
	"Action":             "动作",
	"Adventure":          "冒险",
	"Animation":          "动画",
	"Comedy":             "喜剧",
	"Crime":              "犯罪",
	"Documentary":        "纪录",
	"Drama":              "剧情",
	"Family":             "家庭",
	"Fantasy":            "奇幻",
	"History":            "历史",
	"Horror":             "恐怖",
	"Kids":               "少儿",
	"Music":              "音乐",
	"Mystery":            "悬疑",
	"Romance":            "爱情",
	"Science Fiction":    "科幻",
	"Thriller":           "惊悚",
	"War":                "战争",
	"Western":            "西部",
}

func localizeGenre(raw string) string {
	s := strings.TrimSpace(raw)
	if zh, ok := genreCN[s]; ok {
		return zh
	}
	return s
}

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
		ID          int64
		Title       string
		Adult       bool
		Overview    string
		VoteAverage float64 `json:"vote_average"`
		ReleaseDate string  `json:"release_date"`
		Genres      []struct{ Name string }
		Poster      string `json:"poster_path"`
		Backdrop    string `json:"backdrop_path"`
		Credits     struct {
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
	var genres []string
	for _, g := range detail.Genres {
		if name := localizeGenre(g.Name); name != "" && !slices.Contains(genres, name) {
			genres = append(genres, name)
		}
	}
	item := catalog.Item{
		ID:          number,
		TMDBID:      id,
		Title:       detail.Title,
		Movie:       true,
		Page:        "https://www.themoviedb.org/movie/" + number,
		Poster:      (Artwork{id, detail.Poster}).URL(),
		Overview:    trimOverview(detail.Overview),
		VoteAverage: roundRating(detail.VoteAverage),
		Year:        parseYearPrefix(detail.ReleaseDate),
		Genres:      genres,
	}
	if posterPath.MatchString(detail.Backdrop) {
		item.Backdrop = "https://image.tmdb.org/t/p/w1280" + detail.Backdrop
	}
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

// OverseasDigitalMovies discovers mainstream US/global digital & streaming film
// releases (TMDB release_type=4) within [-14, +14] days around now.
func (c *Client) OverseasDigitalMovies(ctx context.Context, now time.Time) ([]catalog.Item, error) {
	local := now.In(catalog.Beijing)
	start := local.AddDate(0, 0, -14).Format(time.DateOnly)
	end := local.AddDate(0, 0, 14).Format(time.DateOnly)
	q := url.Values{
		"language":          {"zh-CN"},
		"region":            {"US"},
		"with_release_type": {"4"},
		"release_date.gte":  {start},
		"release_date.lte":  {end},
		"include_adult":     {"false"},
		"sort_by":           {"popularity.desc"},
	}
	seen := map[int64]bool{}
	var ids []int64
	pages := 1
	for page := 1; page <= pages; page++ {
		q.Set("page", strconv.Itoa(page))
		var list struct {
			Page       int
			TotalPages int `json:"total_pages"`
			Results    []struct {
				ID         int64
				Popularity float64
			}
		}
		if !c.get(ctx, "discover/movie?"+q.Encode(), &list) || list.Page != page || list.TotalPages < 0 || list.Results == nil {
			return nil, fmt.Errorf("TMDB overseas digital discovery incomplete on page %d", page)
		}
		pages = min(list.TotalPages, maxOverseasDigitalPages)
		for _, row := range list.Results {
			if row.ID < 1 || seen[row.ID] || row.Popularity < 5 {
				continue
			}
			seen[row.ID] = true
			ids = append(ids, row.ID)
		}
	}
	var items []catalog.Item
	var mu sync.Mutex
	queue := make(chan int64)
	var firstError error
	completed := map[int64]bool{}
	var failed []int64
	var workers sync.WaitGroup
	for range 8 {
		workers.Go(func() {
			for id := range queue {
				found, err := jobs.Call("tmdb overseasDigitalMovie", func() ([]catalog.Item, error) { return c.overseasDigitalMovie(ctx, id, start, end) })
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
		if order := cmp.Compare(b.Popularity, a.Popularity); order != 0 {
			return order
		}
		return cmp.Compare(a.TMDBID, b.TMDBID)
	})
	if len(failed) > 0 {
		return items, &catalog.PartialError{FailedIDs: failed, Err: firstError}
	}
	return items, nil
}

func (c *Client) overseasDigitalMovie(ctx context.Context, id int64, start, end string) ([]catalog.Item, error) {
	number := strconv.FormatInt(id, 10)
	type provider struct {
		ID   int    `json:"provider_id"`
		Name string `json:"provider_name"`
	}
	var detail struct {
		ID          int64
		Title       string
		Adult       bool
		Popularity  float64
		Overview    string
		VoteAverage float64 `json:"vote_average"`
		ReleaseDate string  `json:"release_date"`
		Genres      []struct{ Name string }
		Poster      string `json:"poster_path"`
		Backdrop    string `json:"backdrop_path"`
		Dates       struct {
			Results []struct {
				Region  string `json:"iso_3166_1"`
				Entries []struct {
					Date string `json:"release_date"`
					Note string
					Type int
				} `json:"release_dates"`
			}
		} `json:"release_dates"`
		Watch struct {
			Results struct {
				US struct {
					Flatrate []provider
					Rent     []provider
					Buy      []provider
				}
			}
		} `json:"watch/providers"`
	}
	if !c.get(ctx, "movie/"+number+"?language=zh-CN&append_to_response=release_dates,watch/providers", &detail) || detail.ID != id || detail.Dates.Results == nil {
		return nil, fmt.Errorf("TMDB overseas digital movie %d unavailable", id)
	}
	if detail.Adult || detail.Title == "" {
		return nil, nil
	}
	var genres []string
	for _, g := range detail.Genres {
		if name := localizeGenre(g.Name); name != "" && !slices.Contains(genres, name) {
			genres = append(genres, name)
		}
	}
	var platforms []string
	for _, p := range detail.Watch.Results.US.Flatrate {
		if name := usStreamingProviders[p.ID]; name != "" && !slices.Contains(platforms, name) {
			platforms = append(platforms, name)
		}
	}
	hasVOD := len(detail.Watch.Results.US.Rent) > 0 || len(detail.Watch.Results.US.Buy) > 0

	var result []catalog.Item
	seen := map[string]bool{}
	for _, region := range detail.Dates.Results {
		if region.Region != "US" {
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
			plats := slices.Clone(platforms)
			if note := normalizeDigitalNote(release.Note); note != "" && !slices.Contains(plats, note) {
				plats = append(plats, note)
			}
			access := "海外数字发行"
			if len(plats) > 0 {
				access = "海外流媒体 · " + strings.Join(plats, " / ")
			} else if hasVOD {
				plats = []string{"数字租售"}
				access = "海外数字发行 · 租售"
			}
			item := catalog.Item{
				ID:          "overseas-digital-" + number,
				TMDBID:      id,
				Title:       detail.Title,
				Movie:       true,
				Region:      "OVERSEAS",
				Date:        d.Format("2006年1月2日"),
				Page:        "https://www.themoviedb.org/movie/" + number + "?language=zh-CN",
				Poster:      (Artwork{id, detail.Poster}).URL(),
				Platforms:   plats,
				FilmAccess:  access,
				Popularity:  detail.Popularity,
				Overview:    trimOverview(detail.Overview),
				VoteAverage: roundRating(detail.VoteAverage),
				Year:        parseYearPrefix(detail.ReleaseDate),
				Genres:      genres,
			}
			if posterPath.MatchString(detail.Backdrop) {
				item.Backdrop = "https://image.tmdb.org/t/p/w1280" + detail.Backdrop
			}
			result = append(result, item)
		}
	}
	return result, nil
}

func normalizeDigitalNote(raw string) string {
	lower := strings.ToLower(strings.TrimSpace(raw))
	switch {
	case strings.Contains(lower, "netflix"):
		return "Netflix"
	case strings.Contains(lower, "apple tv"):
		return "Apple TV+"
	case strings.Contains(lower, "disney"):
		return "Disney+"
	case strings.Contains(lower, "prime video") || strings.Contains(lower, "amazon"):
		return "Prime Video"
	case strings.Contains(lower, "max") || strings.Contains(lower, "hbo"):
		return "Max"
	case strings.Contains(lower, "hulu"):
		return "Hulu"
	case strings.Contains(lower, "paramount"):
		return "Paramount+"
	case strings.Contains(lower, "peacock"):
		return "Peacock"
	default:
		return ""
	}
}

// TrendingMovies fetches the top 2 pages (~40 movies) of TMDB's weekly global
// trending movies chart with Chinese localized titles and metadata.
func (c *Client) TrendingMovies(ctx context.Context) ([]catalog.Item, error) {
	if !c.HasToken() {
		return nil, nil
	}
	seen := map[int64]bool{}
	var out []catalog.Item
	for page := 1; page <= 2; page++ {
		q := url.Values{
			"language": {"zh-CN"},
			"page":     {strconv.Itoa(page)},
		}
		var resp struct {
			Results []struct {
				ID            int64   `json:"id"`
				Title         string  `json:"title"`
				OriginalTitle string  `json:"original_title"`
				OriginalLang  string  `json:"original_language"`
				Overview      string  `json:"overview"`
				PosterPath    string  `json:"poster_path"`
				BackdropPath  string  `json:"backdrop_path"`
				ReleaseDate   string  `json:"release_date"`
				VoteAverage   float64 `json:"vote_average"`
				Popularity    float64 `json:"popularity"`
				Adult         bool    `json:"adult"`
			} `json:"results"`
		}
		if !c.get(ctx, "trending/movie/week?"+q.Encode(), &resp) {
			if page == 1 {
				return nil, fmt.Errorf("TMDB weekly trending movies unavailable on page %d", page)
			}
			break
		}
		for _, row := range resp.Results {
			if row.ID < 1 || row.Adult || seen[row.ID] {
				continue
			}
			seen[row.ID] = true
			title := strings.TrimSpace(row.Title)
			if title == "" {
				title = strings.TrimSpace(row.OriginalTitle)
			}
			if title == "" {
				continue
			}
			num := strconv.FormatInt(row.ID, 10)
			region := "OVERSEAS"
			if row.OriginalLang == "zh" || row.OriginalLang == "cn" {
				region = "CN"
			}
			dateLabel := ""
			if len(row.ReleaseDate) >= 10 {
				if d, err := time.Parse(time.DateOnly, row.ReleaseDate[:10]); err == nil {
					dateLabel = d.Format("2006年1月2日")
				}
			}
			item := catalog.Item{
				ID:          "trending-movie-" + num,
				TMDBID:      row.ID,
				Title:       title,
				Movie:       true,
				Region:      region,
				Date:        dateLabel,
				Page:        "https://www.themoviedb.org/movie/" + num + "?language=zh-CN",
				Poster:      (Artwork{row.ID, row.PosterPath}).URL(),
				FilmAccess:  "TMDB 本周热门",
				Popularity:  row.Popularity,
				Overview:    trimOverview(row.Overview),
				VoteAverage: roundRating(row.VoteAverage),
				Year:        parseYearPrefix(row.ReleaseDate),
			}
			if posterPath.MatchString(row.BackdropPath) {
				item.Backdrop = "https://image.tmdb.org/t/p/w1280" + row.BackdropPath
			}
			out = append(out, item)
		}
	}
	return out, nil
}
