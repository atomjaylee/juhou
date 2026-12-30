package tmdb

import (
	"cmp"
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

const maxOverseasPages = 15

// Curated overseas streaming platforms and major US/UK/KR/JP broadcast networks.
var overseasNetworks = map[int]string{
	// Global streaming
	213:  "Netflix",
	49:   "HBO",
	3186: "Max",
	6783: "Max",
	2552: "Apple TV+",
	2739: "Disney+",
	1024: "Prime Video",
	453:  "Hulu",
	3353: "Peacock",
	4330: "Paramount+",
	6100: "Paramount+",
	// US cable & broadcast
	88:  "FX",
	174: "AMC",
	67:  "Showtime",
	318: "STARZ",
	2:   "ABC",
	6:   "NBC",
	16:  "CBS",
	19:  "FOX",
	// UK
	4:    "BBC One",
	332:  "BBC Two",
	9:    "ITV",
	26:   "Channel 4",
	1063: "Sky Atlantic",
	// Korea
	866:  "tvN",
	885:  "JTBC",
	156:  "SBS",
	342:  "KBS2",
	97:   "MBC",
	627:  "OCN",
	3897: "TVING",
	3357: "Wavve",
	// Japan
	1:    "Fuji TV",
	160:  "TBS",
	57:   "Nippon TV",
	103:  "TV Asahi",
	98:   "TV Tokyo",
	2334: "NHK",
	469:  "NHK",
	172:  "WOWOW",
}

// Excludes animation (16), documentary (99), kids (10762), news (10763),
// reality (10764), daily soap (10766), and talk (10767).
var overseasExcludedGenres = []int{16, 99, 10762, 10763, 10764, 10766, 10767}

// Excludes pro wrestling / sports entertainment often tagged as Scripted on TMDB.
var overseasExcludedKeywords = []int{5970, 191498, 206441, 331674}

var overseasNetworkFilter = func() string {
	ids := make([]int, 0, len(overseasNetworks))
	for id := range overseasNetworks {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.Itoa(id)
	}
	return strings.Join(parts, "|")
}()

func (c *Client) OverseasCalendar(ctx context.Context, now time.Time) ([]catalog.Item, error) {
	local := now.In(catalog.Beijing)
	start, end := local.AddDate(0, 0, -14).Format(time.DateOnly), local.AddDate(0, 0, 14).Format(time.DateOnly)
	ids, err := c.discoverOverseasCalendar(ctx, start, end)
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
	for range 8 {
		workers.Go(func() {
			for id := range queue {
				found, err := jobs.Call("tmdb overseasTitle", func() ([]catalog.Item, error) { return c.overseasTitle(ctx, id, start, end) })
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
		if order := cmp.Compare(a.TMDBID, b.TMDBID); order != 0 {
			return order
		}
		return cmp.Compare(a.Season, b.Season)
	})
	if len(failed) > 0 {
		return items, &catalog.PartialError{FailedIDs: failed, Err: firstError}
	}
	return items, nil
}

func (c *Client) discoverOverseasCalendar(ctx context.Context, start, end string) ([]int64, error) {
	q := url.Values{
		"language":       {"zh-CN"},
		"air_date.gte":   {start},
		"air_date.lte":   {end},
		"timezone":       {"Asia/Shanghai"},
		"include_adult":  {"false"},
		"without_genres": {"16,99,10762,10763,10764,10766,10767"},
		"with_type":      {"2|4"},
		"with_networks":  {overseasNetworkFilter},
		"sort_by":        {"popularity.desc"},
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
				ID      int64
				Genres  []int    `json:"genre_ids"`
				Origins []string `json:"origin_country"`
			}
		}
		if !c.get(ctx, "discover/tv?"+q.Encode(), &list) || list.Page != page || list.TotalPages < 0 || list.Results == nil {
			return nil, fmt.Errorf("TMDB overseas discovery page %d unavailable or incomplete", page)
		}
		pages = min(list.TotalPages, maxOverseasPages)
		for _, row := range list.Results {
			if row.ID <= 0 || seen[row.ID] || len(row.Genres) == 0 || primaryOverseasRegion(row.Origins) == "" {
				continue
			}
			if slices.ContainsFunc(row.Genres, func(g int) bool { return slices.Contains(overseasExcludedGenres, g) }) {
				continue
			}
			seen[row.ID] = true
			ids = append(ids, row.ID)
		}
	}
	return ids, nil
}

func (c *Client) overseasTitle(ctx context.Context, id int64, start, end string) ([]catalog.Item, error) {
	if rules.TMDBExcluded(id) {
		return nil, nil
	}
	root := "tv/" + strconv.FormatInt(id, 10)
	var show struct {
		ID          int64
		Name        string
		Type        string
		Adult       bool
		Popularity  float64
		Overview    string
		VoteAverage float64  `json:"vote_average"`
		FirstAir    string   `json:"first_air_date"`
		Poster      string   `json:"poster_path"`
		Backdrop    string   `json:"backdrop_path"`
		Origins     []string `json:"origin_country"`
		Genres      []struct {
			ID   int
			Name string
		}
		Networks []struct{ ID int }
		Keywords struct{ Results []struct{ ID int } }
		Seasons  []seasonRef
	}
	if !c.get(ctx, root+"?language=zh-CN&append_to_response=keywords", &show) || show.ID != id {
		return nil, fmt.Errorf("TMDB overseas series %d unavailable", id)
	}
	region := primaryOverseasRegion(show.Origins)
	if show.Adult || (show.Type != "Scripted" && show.Type != "Miniseries") || show.Name == "" || region == "" || len(show.Genres) == 0 {
		return nil, nil
	}
	for _, genre := range show.Genres {
		if slices.Contains(overseasExcludedGenres, genre.ID) {
			return nil, nil
		}
	}
	for _, keyword := range show.Keywords.Results {
		if slices.Contains(generatedKeywords, keyword.ID) || slices.Contains(overseasExcludedKeywords, keyword.ID) {
			return nil, nil
		}
	}
	var platforms []string
	for _, network := range show.Networks {
		if name := overseasNetworks[network.ID]; name != "" && !slices.Contains(platforms, name) {
			platforms = append(platforms, name)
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
			return nil, fmt.Errorf("TMDB overseas series %d season %d unavailable", id, ref.Number)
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
			Region:         region,
			Popularity:     show.Popularity,
			Overview:       trimOverview(show.Overview),
			VoteAverage:    roundRating(show.VoteAverage),
			Year:           parseYearPrefix(show.FirstAir),
			Genres:         genres,
			Cast:           season.Credits.castAliases(),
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

func primaryOverseasRegion(countries []string) string {
	for _, code := range countries {
		switch strings.ToUpper(strings.TrimSpace(code)) {
		case "", "CN", "HK", "TW":
			continue
		default:
			return strings.ToUpper(strings.TrimSpace(code))
		}
	}
	return ""
}
