package fanart

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const movieEndpoint = "https://webservice.fanart.tv/v3.2/movies/"

type Keys struct {
	Project  string
	Personal string
}

func (k Keys) Configured() bool {
	return k.Project != "" || k.Personal != ""
}

type movieKey struct {
	keys Keys
	id   int64
}

type posterEntry struct {
	url   string
	until time.Time
}

type flight struct {
	done chan struct{}
	url  string
}

type Client struct {
	http    *http.Client
	slots   chan struct{}
	mu      sync.Mutex
	posters map[movieKey]posterEntry
	active  map[movieKey]*flight
	retryAt map[Keys]time.Time
}

func NewClient(httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 5 * time.Second}
	}
	client := *httpClient
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Client{
		http: &client, slots: make(chan struct{}, 4),
		posters: make(map[movieKey]posterEntry), active: make(map[movieKey]*flight),
		retryAt: make(map[Keys]time.Time),
	}
}

func (c *Client) request(ctx context.Context, id int64, keys Keys) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, movieEndpoint+strconv.FormatInt(id, 10)+"?source=tmdb", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if keys.Project != "" {
		req.Header.Set("api-key", keys.Project)
	}
	if keys.Personal != "" {
		req.Header.Set("client-key", keys.Personal)
	}
	return c.http.Do(req)
}

func (c *Client) Validate(ctx context.Context, keys Keys) error {
	if !keys.Configured() {
		return errors.New("请填写 Fanart.tv API Key")
	}
	resp, err := c.request(ctx, 550, keys)
	if err != nil {
		return errors.New("暂时无法连接 Fanart.tv")
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		return nil
	case http.StatusUnauthorized, http.StatusForbidden:
		return errors.New("Fanart.tv API Key 无效或已失效")
	case http.StatusTooManyRequests:
		return errors.New("Fanart.tv 请求受限，请稍后重试")
	default:
		return fmt.Errorf("Fanart.tv 返回 HTTP %d", resp.StatusCode)
	}
}

// MoviePoster reuses successful lookups and shares a pending lookup for the same movie.
func (c *Client) MoviePoster(ctx context.Context, id int64, keys Keys) string {
	if c == nil || id < 1 || !keys.Configured() {
		return ""
	}
	key := movieKey{keys: keys, id: id}
	now := time.Now()
	c.mu.Lock()
	if entry, ok := c.posters[key]; ok && now.Before(entry.until) {
		c.mu.Unlock()
		return entry.url
	}
	if now.Before(c.retryAt[keys]) {
		c.mu.Unlock()
		return ""
	}
	if pending, ok := c.active[key]; ok {
		c.mu.Unlock()
		select {
		case <-pending.done:
			return pending.url
		case <-ctx.Done():
			return ""
		}
	}
	pending := &flight{done: make(chan struct{})}
	c.active[key] = pending
	c.mu.Unlock()

	poster, ttl := c.lookup(ctx, id, keys)
	c.mu.Lock()
	if ttl > 0 {
		if len(c.posters) >= 2048 {
			clear(c.posters)
		}
		c.posters[key] = posterEntry{url: poster, until: time.Now().Add(ttl)}
	}
	pending.url = poster
	close(pending.done)
	delete(c.active, key)
	c.mu.Unlock()
	return poster
}

func (c *Client) lookup(ctx context.Context, id int64, keys Keys) (string, time.Duration) {
	select {
	case c.slots <- struct{}{}:
		defer func() { <-c.slots }()
	case <-ctx.Done():
		return "", 0
	}
	c.mu.Lock()
	blocked := time.Now().Before(c.retryAt[keys])
	c.mu.Unlock()
	if blocked || ctx.Err() != nil {
		return "", 0
	}
	resp, err := c.request(ctx, id, keys)
	if err != nil {
		if ctx.Err() != nil {
			return "", 0
		}
		return "", 30 * time.Second
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNotFound:
		return "", 6 * time.Hour
	case http.StatusTooManyRequests, http.StatusUnauthorized, http.StatusForbidden:
		until := time.Now().Add(5 * time.Minute)
		if resp.StatusCode == http.StatusTooManyRequests {
			until = retryAfter(resp.Header.Get("Retry-After"))
		}
		c.mu.Lock()
		if until.After(c.retryAt[keys]) {
			c.retryAt[keys] = until
		}
		c.mu.Unlock()
		return "", 0
	case http.StatusOK:
		var result struct {
			MoviePoster []image `json:"movieposter"`
		}
		if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&result); err != nil {
			return "", 30 * time.Second
		}
		if poster := choosePoster(result.MoviePoster); poster != "" {
			return poster, 24 * time.Hour
		}
		return "", 6 * time.Hour
	default:
		return "", 30 * time.Second
	}
}

func retryAfter(raw string) time.Time {
	now := time.Now()
	if seconds, err := strconv.ParseInt(raw, 10, 32); err == nil && seconds > 0 {
		return now.Add(time.Duration(seconds) * time.Second)
	}
	if date, err := http.ParseTime(raw); err == nil && date.After(now) {
		return date
	}
	return now.Add(time.Minute)
}

type image struct {
	URL   string      `json:"url"`
	Lang  string      `json:"lang"`
	Likes json.Number `json:"likes"`
}

func choosePoster(images []image) string {
	best, bestRank, bestLikes := "", 4, int64(-1)
	for _, img := range images {
		src := PosterURL(img.URL)
		if src == "" {
			continue
		}
		lang := strings.ToLower(strings.TrimSpace(img.Lang))
		rank := 3
		switch {
		case lang == "zh" || strings.HasPrefix(lang, "zh-"):
			rank = 0
		case lang == "en" || strings.HasPrefix(lang, "en-"):
			rank = 1
		case lang == "" || lang == "00":
			rank = 2
		}
		likes, _ := img.Likes.Int64()
		if rank < bestRank || rank == bestRank && likes > bestLikes {
			best, bestRank, bestLikes = src, rank, likes
		}
	}
	return best
}

// PosterURL accepts the movie-poster image paths returned by Fanart.tv.
func PosterURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.Port() != "" ||
		!strings.EqualFold(u.Hostname(), "assets.fanart.tv") ||
		!strings.HasPrefix(u.Path, "/fanart/movies/") || !strings.Contains(u.Path, "/movieposter/") {
		return ""
	}
	u.Scheme = "https"
	return u.String()
}
