package tmdb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
	"github.com/atomjaylee/juhou/internal/rules"
)

type Artwork struct {
	ID   int64
	Path string
}

var posterPath = regexp.MustCompile(`^/[A-Za-z0-9_-]+\.(jpg|png|webp)$`)

func (a Artwork) URL() string {
	if a.ID < 1 || !posterPath.MatchString(a.Path) {
		return ""
	}
	return "https://image.tmdb.org/t/p/w780" + a.Path
}

func ForItem(source string, item catalog.Item) Artwork {
	if !item.Movie {
		return Artwork{}
	}
	if a, ok := rules.Poster(source + "/" + item.ID); ok {
		return Artwork{a.ID, a.Path}
	}
	return Artwork{item.TMDBID, item.TMDBPosterPath}
}

type Client struct {
	Token       string
	HTTP        *http.Client
	mu          sync.Mutex
	cache       map[string]cached
	searchCache map[string]cachedMulti
}

type cached struct {
	artwork Artwork
	until   time.Time
}

type MultiResult struct {
	ID                 int64
	MediaType          string
	Title              string
	OriginalTitle      string
	ReleaseDate        string
	PosterPath         string
	Overview           string
	VoteAverage        float64
	Popularity         float64
	OriginCountry      []string
	KnownForDepartment string
	KnownFor           []string
}

type cachedMulti struct {
	results []MultiResult
	until   time.Time
}

type result struct {
	ID            int64
	Title         string
	OriginalTitle string `json:"original_title"`
	Release       string `json:"release_date"`
	Poster        string `json:"poster_path"`
}

// SetToken updates the TMDB Read Access Token at runtime and clears any cached
// artwork results so subsequent lookups use the new credential.
func (c *Client) SetToken(token string) {
	c.mu.Lock()
	c.Token = strings.TrimSpace(token)
	c.cache = nil
	c.searchCache = nil
	c.mu.Unlock()
}

// HasToken reports whether a non-empty TMDB Read Access Token is configured.
func (c *Client) HasToken() bool {
	return c.token() != ""
}

func (c *Client) token() string {
	c.mu.Lock()
	tok := strings.TrimSpace(c.Token)
	c.mu.Unlock()
	return tok
}

// ValidateToken verifies a TMDB Read Access Token against /3/authentication.
func (c *Client) ValidateToken(ctx context.Context, token string) error {
	tok := strings.TrimSpace(token)
	if tok == "" {
		return errors.New("请填写 TMDB Read Access Token")
	}
	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: 8 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.themoviedb.org/3/authentication", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("无法连接 TMDB API：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return errors.New("TMDB 令牌无效或已过期（请确认使用的是 API Read Access Token）")
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("TMDB API 返回异常状态 %d", resp.StatusCode)
	}
	var payload struct {
		Success       bool   `json:"success"`
		StatusMessage string `json:"status_message"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&payload); err != nil {
		return errors.New("无法解析 TMDB 鉴权响应")
	}
	if !payload.Success {
		if payload.StatusMessage != "" {
			return errors.New(payload.StatusMessage)
		}
		return errors.New("TMDB 鉴权未通过")
	}
	return nil
}

// Enrich new listings independently from platform data. A TMDB outage never
// changes a schedule or blocks saving the platform snapshot.
func (c *Client) Enrich(ctx context.Context, source string, items []catalog.Item, now time.Time) {
	if !c.HasToken() {
		return
	}
	for i := range items {
		if ctx.Err() != nil {
			return
		}
		item := &items[i]
		if !item.Movie || ForItem(source, *item).URL() != "" || (item.ScreeningDay == "" && item.Date == "") || len(item.Cast) < 2 {
			continue
		}
		a := c.lookup(ctx, source+"/"+item.ID, *item, now)
		item.TMDBID, item.TMDBPosterPath = a.ID, a.Path
	}
}

func (c *Client) lookup(ctx context.Context, key string, item catalog.Item, now time.Time) Artwork {
	c.mu.Lock()
	entry := c.cache[key]
	c.mu.Unlock()
	if now.Before(entry.until) {
		return entry.artwork
	}
	a, ok := c.search(ctx, item)
	if ok {
		c.mu.Lock()
		if c.cache == nil || len(c.cache) >= 512 {
			c.cache = make(map[string]cached)
		}
		c.cache[key] = cached{a, now.Add(24 * time.Hour)}
		c.mu.Unlock()
	}
	return a
}

func (c *Client) search(ctx context.Context, item catalog.Item) (Artwork, bool) {
	var found struct {
		Results    []result
		TotalPages int `json:"total_pages"`
	}
	q := url.Values{"query": {item.Title}, "language": {"zh-CN"}, "include_adult": {"false"}}
	if !c.get(ctx, "search/movie?"+q.Encode(), &found) {
		return Artwork{}, false
	}
	if found.TotalPages > 1 {
		return Artwork{}, true
	}
	var chosen Artwork
	for _, row := range found.Results {
		if row.ID < 1 || row.Release == "" || (row.Title != item.Title && row.OriginalTitle != item.Title) {
			continue
		}
		var credits struct {
			Cast []struct {
				Name     string
				Original string `json:"original_name"`
			}
		}
		if !c.get(ctx, "movie/"+strconv.FormatInt(row.ID, 10)+"/credits?language=zh-CN", &credits) {
			return Artwork{}, false
		}
		shared := map[string]bool{}
		for _, cast := range credits.Cast {
			for _, actor := range item.Cast {
				if name := strings.TrimSpace(actor); name != "" && (name == cast.Name || name == cast.Original) {
					shared[name] = true
				}
			}
		}
		if len(shared) < 2 {
			continue
		}
		if chosen.ID != 0 {
			return Artwork{}, true
		}
		chosen = Artwork{row.ID, row.Poster}
	}
	return chosen, true
}

// SearchMulti queries TMDB /3/search/multi for movies and TV shows matching query.
func (c *Client) SearchMulti(ctx context.Context, query string) ([]MultiResult, error) {
	if c == nil || !c.HasToken() {
		return nil, nil
	}
	q := strings.TrimSpace(query)
	if q == "" {
		return nil, nil
	}
	cacheKey := strings.ToLower(q)
	now := time.Now()
	c.mu.Lock()
	if entry, ok := c.searchCache[cacheKey]; ok && now.Before(entry.until) {
		res := append([]MultiResult(nil), entry.results...)
		c.mu.Unlock()
		return res, nil
	}
	c.mu.Unlock()

	var payload struct {
		Results []struct {
			ID                 int64    `json:"id"`
			MediaType          string   `json:"media_type"`
			Title              string   `json:"title"`
			Name               string   `json:"name"`
			OriginalTitle      string   `json:"original_title"`
			OriginalName       string   `json:"original_name"`
			ReleaseDate        string   `json:"release_date"`
			FirstAirDate       string   `json:"first_air_date"`
			PosterPath         string   `json:"poster_path"`
			ProfilePath        string   `json:"profile_path"`
			Overview           string   `json:"overview"`
			VoteAverage        float64  `json:"vote_average"`
			Popularity         float64  `json:"popularity"`
			OriginCountry      []string `json:"origin_country"`
			KnownForDepartment string   `json:"known_for_department"`
			KnownFor           []struct {
				Title        string `json:"title"`
				Name         string `json:"name"`
				OriginalName string `json:"original_name"`
			} `json:"known_for"`
		} `json:"results"`
	}
	params := url.Values{"query": {q}, "language": {"zh-CN"}, "include_adult": {"false"}, "page": {"1"}}
	if !c.get(ctx, "search/multi?"+params.Encode(), &payload) {
		return nil, errors.New("tmdb search failed")
	}
	out := make([]MultiResult, 0, len(payload.Results))
	for _, row := range payload.Results {
		if row.ID < 1 || (row.MediaType != "movie" && row.MediaType != "tv" && row.MediaType != "person") {
			continue
		}
		title := strings.TrimSpace(row.Title)
		if title == "" {
			title = strings.TrimSpace(row.Name)
		}
		orig := strings.TrimSpace(row.OriginalTitle)
		if orig == "" {
			orig = strings.TrimSpace(row.OriginalName)
		}
		if title == "" {
			title = orig
		}
		if title == "" {
			continue
		}
		rel := strings.TrimSpace(row.ReleaseDate)
		if rel == "" {
			rel = strings.TrimSpace(row.FirstAirDate)
		}
		posterPath := strings.TrimSpace(row.PosterPath)
		if row.MediaType == "person" && posterPath == "" {
			posterPath = strings.TrimSpace(row.ProfilePath)
		}
		var knownFor []string
		if row.MediaType == "person" {
			for _, kf := range row.KnownFor {
				kt := strings.TrimSpace(kf.Title)
				if kt == "" {
					kt = strings.TrimSpace(kf.Name)
				}
				if kt == "" {
					kt = strings.TrimSpace(kf.OriginalName)
				}
				if kt != "" {
					knownFor = append(knownFor, kt)
					if len(knownFor) >= 3 {
						break
					}
				}
			}
		}
		out = append(out, MultiResult{
			ID:                 row.ID,
			MediaType:          row.MediaType,
			Title:              title,
			OriginalTitle:      orig,
			ReleaseDate:        rel,
			PosterPath:         posterPath,
			Overview:           strings.TrimSpace(row.Overview),
			VoteAverage:        row.VoteAverage,
			Popularity:         row.Popularity,
			OriginCountry:      row.OriginCountry,
			KnownForDepartment: strings.TrimSpace(row.KnownForDepartment),
			KnownFor:           knownFor,
		})
		if len(out) >= 12 {
			break
		}
	}
	c.mu.Lock()
	if c.searchCache == nil || len(c.searchCache) >= 128 {
		c.searchCache = make(map[string]cachedMulti)
	}
	c.searchCache[cacheKey] = cachedMulti{results: out, until: now.Add(5 * time.Minute)}
	c.mu.Unlock()
	return append([]MultiResult(nil), out...), nil
}

// GetByID fetches a single movie or tv item by its TMDB ID.
func (c *Client) GetByID(ctx context.Context, mediaType string, id int64) (*MultiResult, error) {
	if c == nil || !c.HasToken() || id < 1 {
		return nil, nil
	}
	if mediaType != "movie" && mediaType != "tv" {
		return nil, nil
	}
	cacheKey := "id:" + mediaType + ":" + strconv.FormatInt(id, 10)
	now := time.Now()
	c.mu.Lock()
	if entry, ok := c.searchCache[cacheKey]; ok && now.Before(entry.until) {
		c.mu.Unlock()
		if len(entry.results) == 0 {
			return nil, nil
		}
		res := entry.results[0]
		return &res, nil
	}
	c.mu.Unlock()

	var row struct {
		ID            int64    `json:"id"`
		Title         string   `json:"title"`
		Name          string   `json:"name"`
		OriginalTitle string   `json:"original_title"`
		OriginalName  string   `json:"original_name"`
		ReleaseDate   string   `json:"release_date"`
		FirstAirDate  string   `json:"first_air_date"`
		PosterPath    string   `json:"poster_path"`
		Overview      string   `json:"overview"`
		VoteAverage   float64  `json:"vote_average"`
		Popularity    float64  `json:"popularity"`
		OriginCountry []string `json:"origin_country"`
	}
	path := mediaType + "/" + strconv.FormatInt(id, 10) + "?language=zh-CN"
	if !c.get(ctx, path, &row) || row.ID < 1 {
		return nil, errors.New("tmdb item not found")
	}
	title := strings.TrimSpace(row.Title)
	if title == "" {
		title = strings.TrimSpace(row.Name)
	}
	orig := strings.TrimSpace(row.OriginalTitle)
	if orig == "" {
		orig = strings.TrimSpace(row.OriginalName)
	}
	if title == "" {
		title = orig
	}
	rel := strings.TrimSpace(row.ReleaseDate)
	if rel == "" {
		rel = strings.TrimSpace(row.FirstAirDate)
	}
	res := MultiResult{
		ID:            row.ID,
		MediaType:     mediaType,
		Title:         title,
		OriginalTitle: orig,
		ReleaseDate:   rel,
		PosterPath:    strings.TrimSpace(row.PosterPath),
		Overview:      strings.TrimSpace(row.Overview),
		VoteAverage:   row.VoteAverage,
		Popularity:    row.Popularity,
		OriginCountry: row.OriginCountry,
	}
	c.mu.Lock()
	if c.searchCache == nil || len(c.searchCache) >= 128 {
		c.searchCache = make(map[string]cachedMulti)
	}
	c.searchCache[cacheKey] = cachedMulti{results: []MultiResult{res}, until: now.Add(10 * time.Minute)}
	c.mu.Unlock()
	return &res, nil
}

func (c *Client) MovieCast(ctx context.Context, id int64) ([]catalog.CastMember, error) {
	var credits castCredits
	if id < 1 || !c.get(ctx, "movie/"+strconv.FormatInt(id, 10)+"/credits?language=zh-CN", &credits) {
		return nil, fmt.Errorf("TMDB movie %d credits unavailable", id)
	}
	return credits.castDetails(), nil
}

func (c *Client) get(ctx context.Context, path string, target any) bool {
	tok := c.token()
	if tok == "" {
		return false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.themoviedb.org/3/"+path, nil)
	if err != nil {
		return false
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Accept", "application/json")
	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusOK && json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(target) == nil
}
