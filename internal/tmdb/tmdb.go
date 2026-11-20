package tmdb

import (
	"context"
	"encoding/json"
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
	Token string
	HTTP  *http.Client
	mu    sync.Mutex
	cache map[string]cached
}

type cached struct {
	artwork Artwork
	until   time.Time
}

type result struct {
	ID            int64
	Title         string
	OriginalTitle string `json:"original_title"`
	Release       string `json:"release_date"`
	Poster        string `json:"poster_path"`
}

// Enrich new listings independently from platform data. A TMDB outage never
// changes a schedule or blocks saving the platform snapshot.
func (c *Client) Enrich(ctx context.Context, source string, items []catalog.Item, now time.Time) {
	if c.Token == "" {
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

func (c *Client) get(ctx context.Context, path string, target any) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.themoviedb.org/3/"+path, nil)
	if err != nil {
		return false
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Accept", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusOK && json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(target) == nil
}
