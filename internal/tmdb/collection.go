package tmdb

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

type CollectionRef struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	PosterPath   string `json:"poster_path,omitempty"`
	BackdropPath string `json:"backdrop_path,omitempty"`
}

type CollectionPart struct {
	ID            int64   `json:"id"`
	Title         string  `json:"title"`
	OriginalTitle string  `json:"original_title,omitempty"`
	ReleaseDate   string  `json:"release_date,omitempty"`
	PosterPath    string  `json:"poster_path,omitempty"`
	BackdropPath  string  `json:"backdrop_path,omitempty"`
	Overview      string  `json:"overview,omitempty"`
	VoteAverage   float64 `json:"vote_average,omitempty"`
	Popularity    float64 `json:"popularity,omitempty"`
}

type CollectionDetail struct {
	ID           int64            `json:"id"`
	Name         string           `json:"name"`
	Overview     string           `json:"overview,omitempty"`
	PosterPath   string           `json:"poster_path,omitempty"`
	BackdropPath string           `json:"backdrop_path,omitempty"`
	Parts        []CollectionPart `json:"parts"`
}

type CollectionSearchHit struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	Overview     string `json:"overview,omitempty"`
	PosterPath   string `json:"poster_path,omitempty"`
	BackdropPath string `json:"backdrop_path,omitempty"`
}

type cachedCollection struct {
	detail CollectionDetail
	until  time.Time
}

type cachedMovieColRef struct {
	ref   *CollectionRef
	until time.Time
}

type cachedColSearch struct {
	hits  []CollectionSearchHit
	until time.Time
}

var (
	colCacheMu     sync.Mutex
	colCache       = map[int64]cachedCollection{}
	movieColCache  = map[int64]cachedMovieColRef{}
	colSearchCache = map[string]cachedColSearch{}
	topRatedCache  = map[int]cachedMulti{}
)

// Collection fetches a TMDB movie collection with its ordered parts.
func (c *Client) Collection(ctx context.Context, id int64) (CollectionDetail, error) {
	if c == nil || !c.HasToken() {
		return CollectionDetail{}, errors.New("tmdb token missing")
	}
	if id < 1 {
		return CollectionDetail{}, errors.New("invalid collection id")
	}
	now := time.Now()
	colCacheMu.Lock()
	if entry, ok := colCache[id]; ok && now.Before(entry.until) {
		detail := entry.detail
		detail.Parts = append([]CollectionPart(nil), entry.detail.Parts...)
		colCacheMu.Unlock()
		return detail, nil
	}
	colCacheMu.Unlock()

	var payload struct {
		ID           int64  `json:"id"`
		Name         string `json:"name"`
		Overview     string `json:"overview"`
		PosterPath   string `json:"poster_path"`
		BackdropPath string `json:"backdrop_path"`
		Parts        []struct {
			ID            int64   `json:"id"`
			Title         string  `json:"title"`
			OriginalTitle string  `json:"original_title"`
			ReleaseDate   string  `json:"release_date"`
			PosterPath    string  `json:"poster_path"`
			BackdropPath  string  `json:"backdrop_path"`
			Overview      string  `json:"overview"`
			VoteAverage   float64 `json:"vote_average"`
			Popularity    float64 `json:"popularity"`
			Adult         bool    `json:"adult"`
		} `json:"parts"`
	}
	if !c.get(ctx, "collection/"+strconv.FormatInt(id, 10)+"?language=zh-CN", &payload) || payload.ID < 1 {
		return CollectionDetail{}, fmt.Errorf("TMDB collection %d unavailable", id)
	}
	parts := make([]CollectionPart, 0, len(payload.Parts))
	for _, p := range payload.Parts {
		if p.ID < 1 || p.Adult {
			continue
		}
		title := strings.TrimSpace(p.Title)
		if title == "" {
			title = strings.TrimSpace(p.OriginalTitle)
		}
		if title == "" {
			continue
		}
		parts = append(parts, CollectionPart{
			ID:            p.ID,
			Title:         title,
			OriginalTitle: strings.TrimSpace(p.OriginalTitle),
			ReleaseDate:   strings.TrimSpace(p.ReleaseDate),
			PosterPath:    strings.TrimSpace(p.PosterPath),
			BackdropPath:  strings.TrimSpace(p.BackdropPath),
			Overview:      strings.TrimSpace(p.Overview),
			VoteAverage:   p.VoteAverage,
			Popularity:    p.Popularity,
		})
	}
	slices.SortStableFunc(parts, func(a, b CollectionPart) int {
		if a.ReleaseDate == "" && b.ReleaseDate == "" {
			return cmp.Compare(b.Popularity, a.Popularity)
		}
		if a.ReleaseDate == "" {
			return 1
		}
		if b.ReleaseDate == "" {
			return -1
		}
		return cmp.Compare(a.ReleaseDate, b.ReleaseDate)
	})
	detail := CollectionDetail{
		ID:           payload.ID,
		Name:         strings.TrimSpace(payload.Name),
		Overview:     strings.TrimSpace(payload.Overview),
		PosterPath:   strings.TrimSpace(payload.PosterPath),
		BackdropPath: strings.TrimSpace(payload.BackdropPath),
		Parts:        parts,
	}
	colCacheMu.Lock()
	colCache[id] = cachedCollection{detail: detail, until: now.Add(24 * time.Hour)}
	colCacheMu.Unlock()
	return detail, nil
}

// CachedMovieCollectionRef returns a cached collection reference without making a network request.
func (c *Client) CachedMovieCollectionRef(movieID int64) (*CollectionRef, bool) {
	if movieID < 1 {
		return nil, false
	}
	now := time.Now()
	colCacheMu.Lock()
	defer colCacheMu.Unlock()
	entry, ok := movieColCache[movieID]
	if !ok || !now.Before(entry.until) {
		return nil, false
	}
	if entry.ref == nil {
		return nil, true
	}
	cp := *entry.ref
	return &cp, true
}

// MovieCollectionRef checks whether a TMDB movie belongs to a collection.
func (c *Client) MovieCollectionRef(ctx context.Context, movieID int64) (*CollectionRef, error) {
	if c == nil || !c.HasToken() || movieID < 1 {
		return nil, nil
	}
	now := time.Now()
	colCacheMu.Lock()
	if entry, ok := movieColCache[movieID]; ok && now.Before(entry.until) {
		var cp *CollectionRef
		if entry.ref != nil {
			v := *entry.ref
			cp = &v
		}
		colCacheMu.Unlock()
		return cp, nil
	}
	colCacheMu.Unlock()

	var payload struct {
		ID                  int64          `json:"id"`
		BelongsToCollection *CollectionRef `json:"belongs_to_collection"`
	}
	if !c.get(ctx, "movie/"+strconv.FormatInt(movieID, 10)+"?language=zh-CN", &payload) || payload.ID < 1 {
		return nil, fmt.Errorf("TMDB movie %d unavailable", movieID)
	}
	var ref *CollectionRef
	if payload.BelongsToCollection != nil && payload.BelongsToCollection.ID > 0 {
		r := *payload.BelongsToCollection
		r.Name = strings.TrimSpace(r.Name)
		r.PosterPath = strings.TrimSpace(r.PosterPath)
		r.BackdropPath = strings.TrimSpace(r.BackdropPath)
		ref = &r
	}
	colCacheMu.Lock()
	movieColCache[movieID] = cachedMovieColRef{ref: ref, until: now.Add(24 * time.Hour)}
	colCacheMu.Unlock()
	if ref == nil {
		return nil, nil
	}
	cp := *ref
	return &cp, nil
}

// SearchCollections searches TMDB /3/search/collection.
func (c *Client) SearchCollections(ctx context.Context, query string) ([]CollectionSearchHit, error) {
	if c == nil || !c.HasToken() {
		return nil, nil
	}
	q := strings.TrimSpace(query)
	if q == "" {
		return nil, nil
	}
	key := strings.ToLower(q)
	now := time.Now()
	colCacheMu.Lock()
	if entry, ok := colSearchCache[key]; ok && now.Before(entry.until) {
		hits := append([]CollectionSearchHit(nil), entry.hits...)
		colCacheMu.Unlock()
		return hits, nil
	}
	colCacheMu.Unlock()

	var payload struct {
		Results []struct {
			ID           int64  `json:"id"`
			Name         string `json:"name"`
			Overview     string `json:"overview"`
			PosterPath   string `json:"poster_path"`
			BackdropPath string `json:"backdrop_path"`
			Adult        bool   `json:"adult"`
		} `json:"results"`
	}
	params := url.Values{"query": {q}, "language": {"zh-CN"}, "include_adult": {"false"}, "page": {"1"}}
	if !c.get(ctx, "search/collection?"+params.Encode(), &payload) {
		return nil, errors.New("tmdb search collection failed")
	}
	out := make([]CollectionSearchHit, 0, len(payload.Results))
	for _, r := range payload.Results {
		if r.ID < 1 || r.Adult || strings.TrimSpace(r.Name) == "" {
			continue
		}
		out = append(out, CollectionSearchHit{
			ID:           r.ID,
			Name:         strings.TrimSpace(r.Name),
			Overview:     strings.TrimSpace(r.Overview),
			PosterPath:   strings.TrimSpace(r.PosterPath),
			BackdropPath: strings.TrimSpace(r.BackdropPath),
		})
		if len(out) >= 16 {
			break
		}
	}
	colCacheMu.Lock()
	colSearchCache[key] = cachedColSearch{hits: out, until: now.Add(10 * time.Minute)}
	colCacheMu.Unlock()
	return out, nil
}

// TopRatedMovies fetches up to pages*20 top-rated movies from TMDB.
func (c *Client) TopRatedMovies(ctx context.Context, pages int) ([]MultiResult, error) {
	if c == nil || !c.HasToken() {
		return nil, errors.New("tmdb token missing")
	}
	if pages < 1 {
		pages = 1
	}
	if pages > 5 {
		pages = 5
	}
	now := time.Now()
	colCacheMu.Lock()
	if entry, ok := topRatedCache[pages]; ok && now.Before(entry.until) {
		res := append([]MultiResult(nil), entry.results...)
		colCacheMu.Unlock()
		return res, nil
	}
	colCacheMu.Unlock()

	seen := map[int64]bool{}
	out := make([]MultiResult, 0, pages*20)
	for page := 1; page <= pages; page++ {
		var payload struct {
			Results []struct {
				ID            int64   `json:"id"`
				Title         string  `json:"title"`
				OriginalTitle string  `json:"original_title"`
				ReleaseDate   string  `json:"release_date"`
				PosterPath    string  `json:"poster_path"`
				Overview      string  `json:"overview"`
				VoteAverage   float64 `json:"vote_average"`
				Popularity    float64 `json:"popularity"`
				Adult         bool    `json:"adult"`
			} `json:"results"`
		}
		params := url.Values{"language": {"zh-CN"}, "page": {strconv.Itoa(page)}}
		if !c.get(ctx, "movie/top_rated?"+params.Encode(), &payload) {
			if len(out) > 0 {
				break
			}
			return nil, errors.New("tmdb top rated failed")
		}
		for _, row := range payload.Results {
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
			out = append(out, MultiResult{
				ID:            row.ID,
				MediaType:     "movie",
				Title:         title,
				OriginalTitle: strings.TrimSpace(row.OriginalTitle),
				ReleaseDate:   strings.TrimSpace(row.ReleaseDate),
				PosterPath:    strings.TrimSpace(row.PosterPath),
				Overview:      strings.TrimSpace(row.Overview),
				VoteAverage:   row.VoteAverage,
				Popularity:    row.Popularity,
			})
		}
	}
	colCacheMu.Lock()
	topRatedCache[pages] = cachedMulti{results: out, until: now.Add(6 * time.Hour)}
	colCacheMu.Unlock()
	return out, nil
}

// SearchMovieByTitleYear finds the best matching TMDB movie for a Chinese title + release year.
func (c *Client) SearchMovieByTitleYear(ctx context.Context, title, year string) (MultiResult, bool) {
	if c == nil || !c.HasToken() {
		return MultiResult{}, false
	}
	q := strings.TrimSpace(title)
	if q == "" {
		return MultiResult{}, false
	}
	wantYear, _ := strconv.Atoi(strings.TrimSpace(year))

	searchOnce := func(withYear bool) []MultiResult {
		var payload struct {
			Results []struct {
				ID            int64   `json:"id"`
				Title         string  `json:"title"`
				OriginalTitle string  `json:"original_title"`
				ReleaseDate   string  `json:"release_date"`
				PosterPath    string  `json:"poster_path"`
				Overview      string  `json:"overview"`
				VoteAverage   float64 `json:"vote_average"`
				Popularity    float64 `json:"popularity"`
				Adult         bool    `json:"adult"`
			} `json:"results"`
		}
		params := url.Values{"query": {q}, "language": {"zh-CN"}, "include_adult": {"false"}, "page": {"1"}}
		if withYear && wantYear >= 1900 {
			params.Set("year", strconv.Itoa(wantYear))
		}
		if !c.get(ctx, "search/movie?"+params.Encode(), &payload) {
			return nil
		}
		out := make([]MultiResult, 0, len(payload.Results))
		for _, r := range payload.Results {
			if r.ID < 1 || r.Adult {
				continue
			}
			out = append(out, MultiResult{
				ID:            r.ID,
				MediaType:     "movie",
				Title:         strings.TrimSpace(r.Title),
				OriginalTitle: strings.TrimSpace(r.OriginalTitle),
				ReleaseDate:   strings.TrimSpace(r.ReleaseDate),
				PosterPath:    strings.TrimSpace(r.PosterPath),
				Overview:      strings.TrimSpace(r.Overview),
				VoteAverage:   r.VoteAverage,
				Popularity:    r.Popularity,
			})
		}
		return out
	}

	candidates := searchOnce(wantYear >= 1900)
	if len(candidates) == 0 && wantYear >= 1900 {
		candidates = searchOnce(false)
	}
	if len(candidates) == 0 {
		return MultiResult{}, false
	}

	norm := func(s string) string {
		s = strings.ToLower(strings.TrimSpace(s))
		for _, ch := range []string{" ", "　", "·", "：", ":", "!", "！", "?", "？", "-", "—", "《", "》", "（", "）", "(", ")"} {
			s = strings.ReplaceAll(s, ch, "")
		}
		return s
	}
	wantNorm := norm(q)
	bestIdx := -1
	bestScore := -1
	for i, cand := range candidates {
		candYear := 0
		if len(cand.ReleaseDate) >= 4 {
			candYear, _ = strconv.Atoi(cand.ReleaseDate[:4])
		}
		// Reject candidates whose year is clearly off when we know the release year
		if wantYear >= 1900 && candYear >= 1900 {
			diff := candYear - wantYear
			if diff < 0 {
				diff = -diff
			}
			if diff > 2 {
				continue
			}
		}
		score := 0
		if norm(cand.Title) == wantNorm || norm(cand.OriginalTitle) == wantNorm {
			score += 100
		} else if strings.Contains(norm(cand.Title), wantNorm) || strings.Contains(wantNorm, norm(cand.Title)) {
			score += 40
		}
		if wantYear >= 1900 && candYear == wantYear {
			score += 60
		} else if wantYear >= 1900 && candYear >= 1900 {
			score += 25
		}
		if cand.PosterPath != "" {
			score += 10
		}
		if bestIdx < 0 || score > bestScore || (score == bestScore && cand.Popularity > candidates[bestIdx].Popularity) {
			bestIdx = i
			bestScore = score
		}
	}
	if bestIdx < 0 {
		return MultiResult{}, false
	}
	return candidates[bestIdx], true
}
