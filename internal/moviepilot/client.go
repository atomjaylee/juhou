package moviepilot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

const defaultTimeout = 15 * time.Second

// Config defines connection credentials for a MoviePilot v3 instance.
type Config struct {
	BaseURL  string
	APIKey   string
	Username string
	Password string
	HTTP     *http.Client
}

// Configured reports whether a valid base URL and at least one credential set are present.
func (c Config) Configured() bool {
	if _, err := normalizeBaseURL(c.BaseURL); err != nil {
		return false
	}
	if strings.TrimSpace(c.APIKey) != "" {
		return true
	}
	return strings.TrimSpace(c.Username) != "" && strings.TrimSpace(c.Password) != ""
}

func normalizeBaseURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("MoviePilot 地址不能为空")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("MoviePilot 地址格式无效: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "http" && scheme != "https") || u.Host == "" {
		return "", errors.New("MoviePilot 地址需以 http:// 或 https:// 开头")
	}
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawQuery = ""
	u.Fragment = ""
	return strings.TrimRight(u.String(), "/"), nil
}

type flexInt64 int64

func (f *flexInt64) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*f = 0
		return nil
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		s = strings.TrimSpace(s)
		if s == "" {
			*f = 0
			return nil
		}
		v, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			if fv, ferr := strconv.ParseFloat(s, 64); ferr == nil {
				*f = flexInt64(int64(fv))
				return nil
			}
			return err
		}
		*f = flexInt64(v)
		return nil
	}
	var v int64
	if err := json.Unmarshal(trimmed, &v); err == nil {
		*f = flexInt64(v)
		return nil
	}
	var fv float64
	if err := json.Unmarshal(trimmed, &fv); err != nil {
		return err
	}
	*f = flexInt64(int64(fv))
	return nil
}

type flexInt int

func (f *flexInt) UnmarshalJSON(data []byte) error {
	var v flexInt64
	if err := v.UnmarshalJSON(data); err != nil {
		return err
	}
	*f = flexInt(int(v))
	return nil
}

type flexFloat64 float64

func (f *flexFloat64) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*f = 0
		return nil
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		s = strings.TrimSpace(strings.TrimSuffix(s, "%"))
		if s == "" {
			*f = 0
			return nil
		}
		v, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return err
		}
		*f = flexFloat64(v)
		return nil
	}
	var v float64
	if err := json.Unmarshal(trimmed, &v); err != nil {
		return err
	}
	*f = flexFloat64(v)
	return nil
}

type flexString string

func (f *flexString) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*f = ""
		return nil
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		*f = flexString(strings.TrimSpace(s))
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(trimmed, &n); err == nil {
		*f = flexString(n.String())
		return nil
	}
	return nil
}

type flexBool bool

func (f *flexBool) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*f = false
		return nil
	}
	switch {
	case bytes.Equal(trimmed, []byte("true")):
		*f = true
		return nil
	case bytes.Equal(trimmed, []byte("false")):
		*f = false
		return nil
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		s = strings.TrimSpace(strings.ToLower(s))
		*f = s == "true" || s == "1" || s == "yes" || s == "y"
		return nil
	}
	var n int64
	if err := json.Unmarshal(trimmed, &n); err == nil {
		*f = n != 0
		return nil
	}
	return fmt.Errorf("invalid flexBool value: %s", string(trimmed))
}

type flexIntSlice []int

func (f *flexIntSlice) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*f = nil
		return nil
	}
	if trimmed[0] == '[' {
		var raw []flexInt
		if err := json.Unmarshal(trimmed, &raw); err == nil {
			out := make([]int, 0, len(raw))
			for _, v := range raw {
				if v > 0 {
					out = append(out, int(v))
				}
			}
			*f = out
			return nil
		}
		var nested []json.RawMessage
		if err := json.Unmarshal(trimmed, &nested); err == nil {
			*f = nil
			return nil
		}
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		s = strings.TrimSpace(s)
		if s == "" {
			*f = nil
			return nil
		}
		if strings.HasPrefix(s, "[") {
			var nested []flexInt
			if err := json.Unmarshal([]byte(s), &nested); err == nil {
				out := make([]int, 0, len(nested))
				for _, v := range nested {
					if v > 0 {
						out = append(out, int(v))
					}
				}
				*f = out
				return nil
			}
		}
		var out []int
		for _, part := range strings.Split(s, ",") {
			part = strings.TrimSpace(part)
			if v, err := strconv.Atoi(part); err == nil && v > 0 {
				out = append(out, v)
			}
		}
		*f = out
		return nil
	}
	*f = nil
	return nil
}

type flexStringSlice []string

func (f *flexStringSlice) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*f = nil
		return nil
	}
	if trimmed[0] == '[' {
		var raw []flexString
		if err := json.Unmarshal(trimmed, &raw); err == nil {
			out := make([]string, 0, len(raw))
			for _, v := range raw {
				if s := strings.TrimSpace(string(v)); s != "" {
					out = append(out, s)
				}
			}
			*f = out
			return nil
		}
		var nested []json.RawMessage
		if err := json.Unmarshal(trimmed, &nested); err == nil {
			*f = nil
			return nil
		}
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		s = strings.TrimSpace(s)
		if s == "" {
			*f = nil
			return nil
		}
		if strings.HasPrefix(s, "[") {
			var nested []flexString
			if err := json.Unmarshal([]byte(s), &nested); err == nil {
				out := make([]string, 0, len(nested))
				for _, v := range nested {
					if sv := strings.TrimSpace(string(v)); sv != "" {
						out = append(out, sv)
					}
				}
				*f = out
				return nil
			}
		}
		var out []string
		for _, part := range strings.Split(s, ",") {
			if p := strings.TrimSpace(part); p != "" {
				out = append(out, p)
			}
		}
		*f = out
		return nil
	}
	*f = nil
	return nil
}

// Subscription models a MoviePilot v3 subscription item.
type Subscription struct {
	ID            int      `json:"id"`
	Name          string   `json:"name"`
	Year          string   `json:"year,omitempty"`
	Type          string   `json:"type"`
	TMDBID        int64    `json:"tmdbid"`
	IMDBID        string   `json:"imdbid,omitempty"`
	MediaID       string   `json:"mediaid,omitempty"`
	MediaSource   string   `json:"media_source,omitempty"`
	DoubanID      string   `json:"doubanid,omitempty"`
	Season        int      `json:"season,omitempty"`
	Poster        string   `json:"poster,omitempty"`
	Backdrop      string   `json:"backdrop,omitempty"`
	Vote          float64  `json:"vote,omitempty"`
	Description   string   `json:"description,omitempty"`
	Filter        string   `json:"filter,omitempty"`
	Include       string   `json:"include,omitempty"`
	Exclude       string   `json:"exclude,omitempty"`
	SavePath      string   `json:"save_path,omitempty"`
	Downloader    string   `json:"downloader,omitempty"`
	MediaCategory string   `json:"media_category,omitempty"`
	EpisodeGroup  string   `json:"episode_group,omitempty"`
	Sites         []string `json:"sites,omitempty"`
	FilterGroups  []string `json:"filter_groups,omitempty"`
	TotalEpisode  int      `json:"total_episode,omitempty"`
	StartEpisode  int      `json:"start_episode,omitempty"`
	LackEpisode   int      `json:"lack_episode,omitempty"`
	CompletedEp   int      `json:"completed_episode,omitempty"`
	State         string   `json:"state,omitempty"`
	BestVersion   bool     `json:"best_version,omitempty"`
	Quality       string   `json:"quality,omitempty"`
	Resolution    string   `json:"resolution,omitempty"`
	Effect        string   `json:"effect,omitempty"`
	Username      string   `json:"username,omitempty"`
	Date          string   `json:"date,omitempty"`
	LastUpdate    string   `json:"last_update,omitempty"`
	LastSearch    string   `json:"last_search,omitempty"`
	Note          []int    `json:"note,omitempty"`
}

type rawSubscription struct {
	ID            flexInt         `json:"id"`
	Name          flexString      `json:"name"`
	Year          flexString      `json:"year"`
	Type          flexString      `json:"type"`
	TMDBID        flexInt64       `json:"tmdbid"`
	TMDBIDAlt     flexInt64       `json:"tmdb_id"`
	IMDBID        flexString      `json:"imdbid"`
	MediaID       flexString      `json:"mediaid"`
	MediaIDAlt    flexString      `json:"media_id"`
	MediaSource   flexString      `json:"media_source"`
	DoubanID      flexString      `json:"doubanid"`
	Season        flexInt         `json:"season"`
	Poster        flexString      `json:"poster"`
	Backdrop      flexString      `json:"backdrop"`
	Vote          flexFloat64     `json:"vote"`
	Description   flexString      `json:"description"`
	Filter        flexString      `json:"filter"`
	Include       flexString      `json:"include"`
	Exclude       flexString      `json:"exclude"`
	SavePath      flexString      `json:"save_path"`
	Downloader    flexString      `json:"downloader"`
	MediaCategory flexString      `json:"media_category"`
	EpisodeGroup  flexString      `json:"episode_group"`
	Sites         flexStringSlice `json:"sites"`
	FilterGroups  flexStringSlice `json:"filter_groups"`
	TotalEpisode  flexInt         `json:"total_episode"`
	StartEpisode  flexInt         `json:"start_episode"`
	LackEpisode   flexInt         `json:"lack_episode"`
	CompletedEp   flexInt         `json:"completed_episode"`
	State         flexString      `json:"state"`
	BestVersion   flexBool        `json:"best_version"`
	Quality       flexString      `json:"quality"`
	Resolution    flexString      `json:"resolution"`
	Effect        flexString      `json:"effect"`
	Username      flexString      `json:"username"`
	Date          flexString      `json:"date"`
	LastUpdate    flexString      `json:"last_update"`
	LastSearch    flexString      `json:"last_search"`
	Note          flexIntSlice    `json:"note"`
}

func (r rawSubscription) normalize() Subscription {
	tmdbID := int64(r.TMDBID)
	if tmdbID <= 0 && int64(r.TMDBIDAlt) > 0 {
		tmdbID = int64(r.TMDBIDAlt)
	}
	mediaID := strings.TrimSpace(string(r.MediaID))
	if mediaID == "" {
		mediaID = strings.TrimSpace(string(r.MediaIDAlt))
	}
	mediaSource := strings.ToLower(strings.TrimSpace(string(r.MediaSource)))
	if tmdbID <= 0 && strings.HasPrefix(strings.ToLower(mediaID), "tmdb:") {
		if parsed, err := strconv.ParseInt(strings.TrimSpace(mediaID[5:]), 10, 64); err == nil && parsed > 0 {
			tmdbID = parsed
		}
	}
	if tmdbID <= 0 && (mediaSource == "themoviedb" || mediaSource == "tmdb") && mediaID != "" {
		if parsed, err := strconv.ParseInt(mediaID, 10, 64); err == nil && parsed > 0 {
			tmdbID = parsed
		}
	}
	return Subscription{
		ID:            int(r.ID),
		Name:          string(r.Name),
		Year:          string(r.Year),
		Type:          string(r.Type),
		TMDBID:        tmdbID,
		IMDBID:        string(r.IMDBID),
		MediaID:       mediaID,
		MediaSource:   string(r.MediaSource),
		DoubanID:      string(r.DoubanID),
		Season:        int(r.Season),
		Poster:        normalizeTMDBImageURL(string(r.Poster)),
		Backdrop:      normalizeTMDBImageURL(string(r.Backdrop)),
		Vote:          float64(r.Vote),
		Description:   string(r.Description),
		Filter:        string(r.Filter),
		Include:       string(r.Include),
		Exclude:       string(r.Exclude),
		SavePath:      string(r.SavePath),
		Downloader:    string(r.Downloader),
		MediaCategory: string(r.MediaCategory),
		EpisodeGroup:  string(r.EpisodeGroup),
		Sites:         []string(r.Sites),
		FilterGroups:  []string(r.FilterGroups),
		TotalEpisode:  int(r.TotalEpisode),
		StartEpisode:  int(r.StartEpisode),
		LackEpisode:   int(r.LackEpisode),
		CompletedEp:   int(r.CompletedEp),
		State:         strings.ToUpper(string(r.State)),
		BestVersion:   bool(r.BestVersion),
		Quality:       string(r.Quality),
		Resolution:    string(r.Resolution),
		Effect:        string(r.Effect),
		Username:      string(r.Username),
		Date:          string(r.Date),
		LastUpdate:    string(r.LastUpdate),
		LastSearch:    string(r.LastSearch),
		Note:          []int(r.Note),
	}
}

func normalizeTMDBImageURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "/") && !strings.HasPrefix(s, "//") {
		return "https://image.tmdb.org/t/p/w780" + s
	}
	if strings.HasPrefix(s, "http://image.tmdb.org/") {
		return "https://" + strings.TrimPrefix(s, "http://")
	}
	return s
}

// IsMovie reports whether this subscription represents a movie.
func (s Subscription) IsMovie() bool {
	t := strings.TrimSpace(strings.ToLower(s.Type))
	return t == "电影" || t == "movie" || t == "movies"
}

// DownloadedEpisodes estimates the count of already downloaded episodes.
func (s Subscription) DownloadedEpisodes() int {
	if s.CompletedEp > 0 {
		return s.CompletedEp
	}
	if s.TotalEpisode > 0 {
		downloaded := s.TotalEpisode - s.LackEpisode
		if downloaded < 0 {
			return 0
		}
		return downloaded
	}
	return len(s.Note)
}

// WorkKey returns the canonical Juhou work key for matching against catalog cards.
func (s Subscription) WorkKey() string {
	if s.TMDBID > 0 {
		if s.IsMovie() {
			return "tmdb-movie:" + strconv.FormatInt(s.TMDBID, 10)
		}
		return "tmdb-tv:" + strconv.FormatInt(s.TMDBID, 10)
	}
	return "mp:" + strconv.Itoa(s.ID)
}

// StateLabel maps MoviePilot state codes to concise Chinese labels.
func (s Subscription) StateLabel() string {
	switch strings.ToUpper(strings.TrimSpace(s.State)) {
	case "R":
		return "订阅中"
	case "N":
		return "新建"
	case "P":
		return "待定"
	case "S":
		return "已暂停"
	default:
		return strings.TrimSpace(s.State)
	}
}

// DownloadTask models an active MoviePilot downloader task.
type DownloadTask struct {
	Hash          string  `json:"hash"`
	Title         string  `json:"title"`
	Name          string  `json:"name"`
	SeasonEpisode string  `json:"season_episode,omitempty"`
	Progress      float64 `json:"progress"`
	State         string  `json:"state,omitempty"`
	Dlspeed       string  `json:"dlspeed,omitempty"`
	LeftTime      string  `json:"left_time,omitempty"`
	Size          string  `json:"size,omitempty"`
	Downloader    string  `json:"downloader,omitempty"`
}

type rawDownloadTask struct {
	Hash          flexString  `json:"hash"`
	Title         flexString  `json:"title"`
	Name          flexString  `json:"name"`
	SeasonEpisode flexString  `json:"season_episode"`
	Progress      flexFloat64 `json:"progress"`
	State         flexString  `json:"state"`
	Dlspeed       flexString  `json:"dlspeed"`
	LeftTime      flexString  `json:"left_time"`
	Size          flexString  `json:"size"`
	Downloader    flexString  `json:"downloader"`
	Media         *struct {
		Title   flexString `json:"title"`
		Episode flexString `json:"episode"`
	} `json:"media"`
}

func (r rawDownloadTask) normalize() DownloadTask {
	name := string(r.Name)
	if name == "" && r.Media != nil {
		name = string(r.Media.Title)
	}
	se := string(r.SeasonEpisode)
	if se == "" && r.Media != nil {
		se = string(r.Media.Episode)
	}
	return DownloadTask{
		Hash:          string(r.Hash),
		Title:         string(r.Title),
		Name:          name,
		SeasonEpisode: se,
		Progress:      float64(r.Progress),
		State:         string(r.State),
		Dlspeed:       string(r.Dlspeed),
		LeftTime:      string(r.LeftTime),
		Size:          string(r.Size),
		Downloader:    string(r.Downloader),
	}
}

// AddRequest represents payload fields accepted by MoviePilot POST /api/v1/subscribe/.
type AddRequest struct {
	Name        string  `json:"name"`
	Year        string  `json:"year,omitempty"`
	Type        string  `json:"type"`
	TMDBID      int64   `json:"tmdbid"`
	Season      *int    `json:"season,omitempty"`
	BestVersion *int    `json:"best_version,omitempty"`
	Resolution  string  `json:"resolution,omitempty"`
	Quality     string  `json:"quality,omitempty"`
	Effect      string  `json:"effect,omitempty"`
	Include     string  `json:"include,omitempty"`
	Exclude     string  `json:"exclude,omitempty"`
	SavePath    string  `json:"save_path,omitempty"`
}

// TestResult reports MoviePilot connectivity and auth verification details.
type TestResult struct {
	Version           string `json:"version,omitempty"`
	SubscriptionCount int    `json:"sub_count"`
	AuthMode          string `json:"auth_mode"`
}

type apiEnvelope struct {
	Success bool            `json:"success"`
	Message string          `json:"message"`
	Detail  string          `json:"detail"`
	Data    json.RawMessage `json:"data"`
	Items   json.RawMessage `json:"items"`
}

// Client communicates with a MoviePilot v3 instance over REST API.
type Client struct {
	cfg     Config
	baseURL string
	http    *http.Client

	mu    sync.Mutex
	token string
}

// NewClient validates cfg and returns a configured MoviePilot v3 API client.
func NewClient(cfg Config) (*Client, error) {
	baseURL, err := normalizeBaseURL(cfg.BaseURL)
	if err != nil {
		return nil, err
	}
	cfg.APIKey = strings.TrimSpace(cfg.APIKey)
	cfg.Username = strings.TrimSpace(cfg.Username)
	if cfg.APIKey == "" && (cfg.Username == "" || cfg.Password == "") {
		return nil, errors.New("请提供 API Key 或用户名密码")
	}
	hc := cfg.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: defaultTimeout}
	}
	return &Client{
		cfg:     cfg,
		baseURL: baseURL,
		http:    hc,
	}, nil
}

func (c *Client) login(ctx context.Context) (string, error) {
	form := url.Values{}
	form.Set("username", c.cfg.Username)
	form.Set("password", c.cfg.Password)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/v1/login/access-token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("登录 MoviePilot 失败: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("登录失败 (%d): %s", resp.StatusCode, extractErrorMessage(body, resp.Status))
	}
	var payload struct {
		AccessToken string `json:"access_token"`
		Data        struct {
			AccessToken string `json:"access_token"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return "", fmt.Errorf("解析登录响应失败: %w", err)
	}
	token := strings.TrimSpace(payload.AccessToken)
	if token == "" {
		token = strings.TrimSpace(payload.Data.AccessToken)
	}
	if token == "" {
		return "", errors.New("MoviePilot 未返回 access_token")
	}
	c.mu.Lock()
	c.token = token
	c.mu.Unlock()
	return token, nil
}

func (c *Client) getToken(ctx context.Context, forceRefresh bool) (string, error) {
	c.mu.Lock()
	token := c.token
	c.mu.Unlock()
	if token != "" && !forceRefresh {
		return token, nil
	}
	return c.login(ctx)
}

func extractErrorMessage(body []byte, fallback string) string {
	var env apiEnvelope
	if json.Unmarshal(body, &env) == nil {
		if msg := strings.TrimSpace(env.Message); msg != "" {
			return msg
		}
		if detail := strings.TrimSpace(env.Detail); detail != "" {
			return detail
		}
	}
	text := strings.TrimSpace(string(body))
	if text != "" && len(text) <= 240 {
		return text
	}
	return fallback
}

func (c *Client) doOnce(ctx context.Context, method, path string, reqBody []byte, headerName, headerValue string) (int, []byte, error) {
	var bodyReader io.Reader
	if reqBody != nil {
		bodyReader = bytes.NewReader(reqBody)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bodyReader)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Accept", "application/json")
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if headerName != "" && headerValue != "" {
		req.Header.Set(headerName, headerValue)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	return resp.StatusCode, data, nil
}

func (c *Client) doJSON(ctx context.Context, method, path string, reqPayload any) (int, []byte, string, error) {
	var encoded []byte
	if reqPayload != nil {
		var err error
		encoded, err = json.Marshal(reqPayload)
		if err != nil {
			return 0, nil, "", err
		}
	}

	if c.cfg.APIKey != "" {
		status, data, err := c.doOnce(ctx, method, path, encoded, "X-API-KEY", c.cfg.APIKey)
		if err != nil {
			return status, nil, "api_key", err
		}
		if status == http.StatusUnauthorized || status == http.StatusForbidden {
			status2, data2, err2 := c.doOnce(ctx, method, path, encoded, "Authorization", "Bearer "+c.cfg.APIKey)
			if err2 == nil && status2 != http.StatusUnauthorized && status2 != http.StatusForbidden {
				return status2, data2, "bearer_key", nil
			}
		}
		return status, data, "api_key", nil
	}

	token, err := c.getToken(ctx, false)
	if err != nil {
		return 0, nil, "password", err
	}
	status, data, err := c.doOnce(ctx, method, path, encoded, "Authorization", "Bearer "+token)
	if err != nil {
		return status, nil, "password", err
	}
	if status == http.StatusUnauthorized {
		token, err = c.getToken(ctx, true)
		if err != nil {
			return status, nil, "password", err
		}
		status, data, err = c.doOnce(ctx, method, path, encoded, "Authorization", "Bearer "+token)
		if err != nil {
			return status, nil, "password", err
		}
	}
	return status, data, "password", nil
}

func decodeListPayload(data []byte) (json.RawMessage, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return []byte("[]"), nil
	}
	if trimmed[0] == '[' {
		return trimmed, nil
	}
	var env apiEnvelope
	if err := json.Unmarshal(trimmed, &env); err != nil {
		return nil, err
	}
	if len(env.Data) > 0 && !bytes.Equal(bytes.TrimSpace(env.Data), []byte("null")) {
		return env.Data, nil
	}
	if len(env.Items) > 0 && !bytes.Equal(bytes.TrimSpace(env.Items), []byte("null")) {
		return env.Items, nil
	}
	return []byte("[]"), nil
}

// ListSubscriptions reads all active subscriptions from MoviePilot v3.
func (c *Client) ListSubscriptions(ctx context.Context) ([]Subscription, string, error) {
	status, data, authMode, err := c.doJSON(ctx, http.MethodGet, "/api/v1/subscribe/", nil)
	if err != nil {
		return nil, authMode, err
	}
	if status < 200 || status >= 300 {
		return nil, authMode, fmt.Errorf("读取订阅失败 (%d): %s", status, extractErrorMessage(data, http.StatusText(status)))
	}
	listRaw, err := decodeListPayload(data)
	if err != nil {
		return nil, authMode, fmt.Errorf("解析订阅响应失败: %w", err)
	}
	var rawSubs []rawSubscription
	if err := json.Unmarshal(listRaw, &rawSubs); err != nil {
		return nil, authMode, fmt.Errorf("解析订阅列表失败: %w", err)
	}
	subs := make([]Subscription, 0, len(rawSubs))
	for _, r := range rawSubs {
		subs = append(subs, r.normalize())
	}
	return subs, authMode, nil
}

// AddSubscription adds a movie or TV season subscription in MoviePilot v3.
func (c *Client) AddSubscription(ctx context.Context, req AddRequest) (*Subscription, string, error) {
	if req.TMDBID <= 0 || strings.TrimSpace(req.Name) == "" {
		return nil, "", errors.New("缺少片名或 TMDB ID")
	}
	status, data, _, err := c.doJSON(ctx, http.MethodPost, "/api/v1/subscribe/", req)
	if err != nil {
		return nil, "", err
	}
	if status < 200 || status >= 300 {
		return nil, "", fmt.Errorf("添加订阅失败 (%d): %s", status, extractErrorMessage(data, http.StatusText(status)))
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, "已添加订阅", nil
	}
	var env struct {
		Success *bool           `json:"success"`
		Message string          `json:"message"`
		Detail  string          `json:"detail"`
		Data    json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(trimmed, &env); err != nil {
		return nil, "已添加订阅", nil
	}
	if env.Success != nil && !*env.Success {
		msg := strings.TrimSpace(env.Message)
		if msg == "" {
			msg = strings.TrimSpace(env.Detail)
		}
		if msg == "" {
			msg = "MoviePilot 拒绝了该订阅请求"
		}
		return nil, "", errors.New(msg)
	}
	var sub *Subscription
	dataBytes := bytes.TrimSpace(env.Data)
	if len(dataBytes) > 0 && dataBytes[0] == '{' {
		var rs rawSubscription
		if json.Unmarshal(dataBytes, &rs) == nil && rs.ID > 0 {
			norm := rs.normalize()
			sub = &norm
		} else {
			var wrap struct {
				ID flexInt `json:"id"`
			}
			if json.Unmarshal(dataBytes, &wrap) == nil && wrap.ID > 0 {
				sub = &Subscription{ID: int(wrap.ID), Name: req.Name, TMDBID: req.TMDBID, Type: req.Type}
				if req.Season != nil {
					sub.Season = *req.Season
				}
			}
		}
	}
	msg := strings.TrimSpace(env.Message)
	if msg == "" {
		msg = "已加入 MoviePilot 订阅"
	}
	return sub, msg, nil
}

// DeleteSubscription removes a subscription by MoviePilot subscription ID.
func (c *Client) DeleteSubscription(ctx context.Context, id int) error {
	if id <= 0 {
		return errors.New("无效的订阅 ID")
	}
	path := "/api/v1/subscribe/" + strconv.Itoa(id)
	status, data, _, err := c.doJSON(ctx, http.MethodDelete, path, nil)
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		return fmt.Errorf("取消订阅失败 (%d): %s", status, extractErrorMessage(data, http.StatusText(status)))
	}
	var env struct {
		Success *bool  `json:"success"`
		Message string `json:"message"`
	}
	if json.Unmarshal(bytes.TrimSpace(data), &env) == nil && env.Success != nil && !*env.Success {
		if msg := strings.TrimSpace(env.Message); msg != "" {
			return errors.New(msg)
		}
		return errors.New("取消订阅失败")
	}
	return nil
}

// SearchSubscription triggers an immediate search for one MoviePilot subscription.
func (c *Client) SearchSubscription(ctx context.Context, id int) (string, error) {
	if id <= 0 {
		return "", errors.New("无效的订阅 ID")
	}
	path := "/api/v1/subscribe/search/" + strconv.Itoa(id)
	status, data, _, err := c.doJSON(ctx, http.MethodPost, path, nil)
	if err == nil && status == http.StatusMethodNotAllowed {
		status, data, _, err = c.doJSON(ctx, http.MethodGet, path, nil)
	}
	if err != nil {
		return "", err
	}
	if status < 200 || status >= 300 {
		return "", fmt.Errorf("触发搜索失败 (%d): %s", status, extractErrorMessage(data, http.StatusText(status)))
	}
	var env struct {
		Success *bool  `json:"success"`
		Message string `json:"message"`
	}
	if json.Unmarshal(bytes.TrimSpace(data), &env) == nil {
		if env.Success != nil && !*env.Success {
			if msg := strings.TrimSpace(env.Message); msg != "" {
				return "", errors.New(msg)
			}
			return "", errors.New("触发搜索失败")
		}
		if msg := strings.TrimSpace(env.Message); msg != "" {
			return msg, nil
		}
	}
	return "已触发 MoviePilot 立即搜索", nil
}

// ListDownloads fetches active download tasks from MoviePilot.
func (c *Client) ListDownloads(ctx context.Context) ([]DownloadTask, error) {
	status, data, _, err := c.doJSON(ctx, http.MethodGet, "/api/v1/download/", nil)
	if err != nil {
		return nil, err
	}
	if status == http.StatusNotFound {
		return []DownloadTask{}, nil
	}
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("读取下载队列失败 (%d): %s", status, extractErrorMessage(data, http.StatusText(status)))
	}
	listRaw, err := decodeListPayload(data)
	if err != nil {
		return nil, fmt.Errorf("解析下载队列失败: %w", err)
	}
	var rawTasks []rawDownloadTask
	if err := json.Unmarshal(listRaw, &rawTasks); err != nil {
		return nil, fmt.Errorf("解析下载任务失败: %w", err)
	}
	out := make([]DownloadTask, 0, len(rawTasks))
	for _, r := range rawTasks {
		out = append(out, r.normalize())
	}
	return out, nil
}

// SubscribeFile models a media library file associated with a MoviePilot subscription.
type SubscribeFile struct {
	Title   string `json:"title"`
	Path    string `json:"path,omitempty"`
	Size    int64  `json:"size,omitempty"`
	Date    string `json:"date,omitempty"`
	Episode string `json:"episode,omitempty"`
	Type    string `json:"type,omitempty"`
}

// SubscribeHistory models a download/transfer history entry for a subscription.
type SubscribeHistory struct {
	ID          int    `json:"id,omitempty"`
	Title       string `json:"title"`
	TorrentName string `json:"torrent_name,omitempty"`
	DownDate    string `json:"down_date,omitempty"`
	Status      string `json:"status,omitempty"`
	Type        string `json:"type,omitempty"`
}

// SubscribeFilesResult aggregates library files and transfer history for one subscription.
type SubscribeFilesResult struct {
	Files   []SubscribeFile    `json:"files"`
	History []SubscribeHistory `json:"history"`
}

type rawSubscribeFile struct {
	Title    flexString `json:"title"`
	Name     flexString `json:"name"`
	FileName flexString `json:"file_name"`
	Path     flexString `json:"path"`
	FilePath flexString `json:"file_path"`
	Size     flexInt64  `json:"size"`
	FileSize flexInt64  `json:"file_size"`
	Date     flexString `json:"date"`
	ModTime  flexString `json:"modify_time"`
	Episode  flexString `json:"episode"`
	Type     flexString `json:"type"`
}

func (r rawSubscribeFile) normalize() SubscribeFile {
	title := string(r.Title)
	if title == "" {
		title = string(r.Name)
	}
	if title == "" {
		title = string(r.FileName)
	}
	path := string(r.Path)
	if path == "" {
		path = string(r.FilePath)
	}
	size := int64(r.Size)
	if size <= 0 {
		size = int64(r.FileSize)
	}
	date := string(r.Date)
	if date == "" {
		date = string(r.ModTime)
	}
	return SubscribeFile{
		Title:   title,
		Path:    path,
		Size:    size,
		Date:    date,
		Episode: string(r.Episode),
		Type:    string(r.Type),
	}
}

type rawSubscribeHistory struct {
	ID          flexInt    `json:"id"`
	Title       flexString `json:"title"`
	TorrentName flexString `json:"torrent_name"`
	DownDate    flexString `json:"down_date"`
	Date        flexString `json:"date"`
	Status      flexString `json:"status"`
	Type        flexString `json:"type"`
}

func (r rawSubscribeHistory) normalize() SubscribeHistory {
	date := string(r.DownDate)
	if date == "" {
		date = string(r.Date)
	}
	return SubscribeHistory{
		ID:          int(r.ID),
		Title:       string(r.Title),
		TorrentName: string(r.TorrentName),
		DownDate:    date,
		Status:      string(r.Status),
		Type:        string(r.Type),
	}
}

// UpdateRequest specifies mutable subscription fields for PUT /api/v1/subscribe/.
type UpdateRequest struct {
	ID           int     `json:"id"`
	BestVersion  *int    `json:"best_version,omitempty"`
	Resolution   *string `json:"resolution,omitempty"`
	Quality      *string `json:"quality,omitempty"`
	Effect       *string `json:"effect,omitempty"`
	Include      *string `json:"include,omitempty"`
	Exclude      *string `json:"exclude,omitempty"`
	SavePath     *string `json:"save_path,omitempty"`
	Sites        *[]int  `json:"sites,omitempty"`
	TotalEpisode *int    `json:"total_episode,omitempty"`
	StartEpisode *int    `json:"start_episode,omitempty"`
	State        *string `json:"state,omitempty"`
}

// GetSubscriptionFiles queries files and history associated with a subscription.
func (c *Client) GetSubscriptionFiles(ctx context.Context, id int) (SubscribeFilesResult, error) {
	if id <= 0 {
		return SubscribeFilesResult{}, errors.New("无效的订阅 ID")
	}
	endpoint := "/api/v1/subscribe/files/" + strconv.Itoa(id)
	status, data, _, err := c.doJSON(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return SubscribeFilesResult{}, err
	}
	if status == http.StatusNotFound {
		return SubscribeFilesResult{}, nil
	}
	if status < 200 || status >= 300 {
		return SubscribeFilesResult{}, fmt.Errorf("读取入库文件失败 (%d): %s", status, extractErrorMessage(data, http.StatusText(status)))
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return SubscribeFilesResult{}, nil
	}
	if trimmed[0] == '[' {
		var rawFiles []rawSubscribeFile
		if err := json.Unmarshal(trimmed, &rawFiles); err != nil {
			return SubscribeFilesResult{}, fmt.Errorf("解析入库文件列表失败: %w", err)
		}
		res := SubscribeFilesResult{Files: make([]SubscribeFile, 0, len(rawFiles))}
		for _, rf := range rawFiles {
			res.Files = append(res.Files, rf.normalize())
		}
		return res, nil
	}
	var env apiEnvelope
	if err := json.Unmarshal(trimmed, &env); err != nil {
		return SubscribeFilesResult{}, fmt.Errorf("解析入库文件响应失败: %w", err)
	}
	payload := bytes.TrimSpace(env.Data)
	if len(payload) == 0 || bytes.Equal(payload, []byte("null")) {
		payload = trimmed
	}
	if len(payload) > 0 && payload[0] == '[' {
		var rawFiles []rawSubscribeFile
		if err := json.Unmarshal(payload, &rawFiles); err != nil {
			return SubscribeFilesResult{}, fmt.Errorf("解析入库文件数组失败: %w", err)
		}
		res := SubscribeFilesResult{Files: make([]SubscribeFile, 0, len(rawFiles))}
		for _, rf := range rawFiles {
			res.Files = append(res.Files, rf.normalize())
		}
		return res, nil
	}
	var wrap struct {
		Files    []rawSubscribeFile    `json:"files"`
		Library  []rawSubscribeFile    `json:"library"`
		History  []rawSubscribeHistory `json:"history"`
		Download []rawSubscribeHistory `json:"download"`
		Episodes map[string]struct {
			Title    flexString `json:"title"`
			Download []struct {
				TorrentTitle flexString `json:"torrent_title"`
				SiteName     flexString `json:"site_name"`
				Downloader   flexString `json:"downloader"`
				Hash         flexString `json:"hash"`
				FilePath     flexString `json:"file_path"`
			} `json:"download"`
			Library []struct {
				Storage    flexString `json:"storage"`
				FilePath   flexString `json:"file_path"`
				Server     flexString `json:"server"`
				ServerType flexString `json:"server_type"`
				ItemID     flexString `json:"itemid"`
			} `json:"library"`
		} `json:"episodes"`
	}
	if err := json.Unmarshal(payload, &wrap); err != nil {
		return SubscribeFilesResult{}, fmt.Errorf("解析入库文件详情失败: %w", err)
	}
	rawFiles := wrap.Files
	if len(rawFiles) == 0 {
		rawFiles = wrap.Library
	}
	rawHist := wrap.History
	if len(rawHist) == 0 {
		rawHist = wrap.Download
	}
	res := SubscribeFilesResult{
		Files:   make([]SubscribeFile, 0, len(rawFiles)),
		History: make([]SubscribeHistory, 0, len(rawHist)),
	}
	for _, rf := range rawFiles {
		res.Files = append(res.Files, rf.normalize())
	}
	for _, rh := range rawHist {
		res.History = append(res.History, rh.normalize())
	}

	if len(wrap.Episodes) > 0 {
		type epEntry struct {
			num int
			key string
		}
		var keys []epEntry
		for k := range wrap.Episodes {
			n, _ := strconv.Atoi(k)
			keys = append(keys, epEntry{num: n, key: k})
		}
		sort.Slice(keys, func(i, j int) bool {
			if keys[i].num != keys[j].num {
				return keys[i].num < keys[j].num
			}
			return keys[i].key < keys[j].key
		})

		seenDL := map[string]bool{}
		for _, k := range keys {
			epData := wrap.Episodes[k.key]
			epTag := ""
			if k.num > 0 {
				epTag = fmt.Sprintf("E%02d", k.num)
			} else if k.key != "" {
				epTag = k.key
			}

			var embyServer string
			var localFiles []SubscribeFile
			for _, lib := range epData.Library {
				fp := string(lib.FilePath)
				storage := strings.ToLower(string(lib.Storage))
				srvType := strings.ToLower(string(lib.ServerType))
				if srvType == "emby" || srvType == "jellyfin" || srvType == "plex" || storage == "emby" || storage == "jellyfin" || storage == "plex" {
					srvName := string(lib.Server)
					if srvName != "" {
						embyServer = strings.ToUpper(srvType[:1]) + srvType[1:] + " · " + srvName
					} else if srvType != "" {
						embyServer = srvType
					}
					continue
				}
				if fp == "" {
					continue
				}
				base := path.Base(fp)
				localFiles = append(localFiles, SubscribeFile{
					Title:   base,
					Path:    fp,
					Episode: epTag,
					Type:    string(lib.Storage),
				})
			}
			if len(localFiles) > 0 {
				for i := range localFiles {
					if embyServer != "" {
						localFiles[i].Date = embyServer
					}
					res.Files = append(res.Files, localFiles[i])
				}
			} else if embyServer != "" {
				res.Files = append(res.Files, SubscribeFile{
					Title:   string(epData.Title),
					Episode: epTag,
					Date:    embyServer,
				})
			}

			for _, dl := range epData.Download {
				tt := string(dl.TorrentTitle)
				fp := string(dl.FilePath)
				dedupKey := tt
				if dedupKey == "" {
					dedupKey = fp
				}
				if dedupKey == "" || seenDL[dedupKey] {
					continue
				}
				seenDL[dedupKey] = true
				var statusParts []string
				if s := string(dl.SiteName); s != "" {
					statusParts = append(statusParts, s)
				}
				if d := string(dl.Downloader); d != "" {
					statusParts = append(statusParts, d)
				}
				res.History = append(res.History, SubscribeHistory{
					Title:       tt,
					TorrentName: tt,
					DownDate:    strings.Join(statusParts, " · "),
					Status:      epTag,
				})
			}
		}
	}
	return res, nil
}

// UpdateSubscriptionStatus toggles a subscription status (e.g. R running / S paused).
func (c *Client) UpdateSubscriptionStatus(ctx context.Context, id int, state string) (string, error) {
	if id <= 0 {
		return "", errors.New("无效的订阅 ID")
	}
	cleanState := strings.ToUpper(strings.TrimSpace(state))
	if cleanState == "" {
		return "", errors.New("缺少目标状态")
	}
	path := "/api/v1/subscribe/status/" + strconv.Itoa(id) + "?state=" + url.QueryEscape(cleanState)
	status, data, _, err := c.doJSON(ctx, http.MethodPut, path, nil)
	if err != nil {
		return "", err
	}
	if status < 200 || status >= 300 {
		return "", fmt.Errorf("更新订阅状态失败 (%d): %s", status, extractErrorMessage(data, http.StatusText(status)))
	}
	var env struct {
		Success *bool  `json:"success"`
		Message string `json:"message"`
	}
	if json.Unmarshal(bytes.TrimSpace(data), &env) == nil {
		if env.Success != nil && !*env.Success {
			if msg := strings.TrimSpace(env.Message); msg != "" {
				return "", errors.New(msg)
			}
			return "", errors.New("更新订阅状态失败")
		}
		if msg := strings.TrimSpace(env.Message); msg != "" {
			return msg, nil
		}
	}
	if cleanState == "S" {
		return "已暂停订阅", nil
	}
	return "已恢复订阅", nil
}

// UpdateSubscription performs a partial update on an existing MoviePilot subscription.
func (c *Client) UpdateSubscription(ctx context.Context, req UpdateRequest) (string, error) {
	if req.ID <= 0 {
		return "", errors.New("无效的订阅 ID")
	}
	status, data, _, err := c.doJSON(ctx, http.MethodPut, "/api/v1/subscribe/", req)
	if err != nil {
		return "", err
	}
	if status < 200 || status >= 300 {
		return "", fmt.Errorf("更新订阅规则失败 (%d): %s", status, extractErrorMessage(data, http.StatusText(status)))
	}
	var env struct {
		Success *bool  `json:"success"`
		Message string `json:"message"`
	}
	if json.Unmarshal(bytes.TrimSpace(data), &env) == nil {
		if env.Success != nil && !*env.Success {
			if msg := strings.TrimSpace(env.Message); msg != "" {
				return "", errors.New(msg)
			}
			return "", errors.New("更新订阅规则失败")
		}
		if msg := strings.TrimSpace(env.Message); msg != "" {
			return msg, nil
		}
	}
	return "已保存订阅规则", nil
}

// Test verifies connectivity and authentication against MoviePilot v3.
func (c *Client) Test(ctx context.Context) (TestResult, error) {
	subs, authMode, err := c.ListSubscriptions(ctx)
	if err != nil {
		return TestResult{AuthMode: authMode}, err
	}
	res := TestResult{
		SubscriptionCount: len(subs),
		AuthMode:          authMode,
	}
	if status, data, _, err := c.doJSON(ctx, http.MethodGet, "/api/v1/system/version", nil); err == nil && status >= 200 && status < 300 {
		var ver struct {
			Version string `json:"version"`
			Data    struct {
				Version string `json:"version"`
			} `json:"data"`
		}
		if json.Unmarshal(bytes.TrimSpace(data), &ver) == nil {
			res.Version = strings.TrimSpace(ver.Version)
			if res.Version == "" {
				res.Version = strings.TrimSpace(ver.Data.Version)
			}
		}
	}
	return res, nil
}

// TorrentSearchHit models a sanitized candidate torrent from MoviePilot search.
type TorrentSearchHit struct {
	SiteName       string          `json:"site_name"`
	Title          string          `json:"title"`
	Description    string          `json:"description,omitempty"`
	SeasonEpisode  string          `json:"season_episode,omitempty"`
	Resolution     string          `json:"resolution,omitempty"`
	Edition        string          `json:"edition,omitempty"`
	ResourceType   string          `json:"resource_type,omitempty"`
	ResourceEffect string          `json:"resource_effect,omitempty"`
	VideoEncode    string          `json:"video_encode,omitempty"`
	Team           string          `json:"team,omitempty"`
	SizeBytes      int64           `json:"size_bytes,omitempty"`
	Seeders        int             `json:"seeders"`
	Peers          int             `json:"peers"`
	VolumeFactor   string          `json:"volume_factor,omitempty"`
	Free           bool            `json:"free,omitempty"`
	PageURL        string          `json:"page_url,omitempty"`
	PubDate        string          `json:"pubdate,omitempty"`
	ExactEpisode   bool            `json:"exact_episode"`
	Notes          []string        `json:"notes,omitempty"`
	Episodes       []int           `json:"episodes,omitempty"`
	RawMediaInfo   json.RawMessage `json:"-"`
	RawTorrentInfo json.RawMessage `json:"-"`
}

// SearchEpisodeTorrents searches MoviePilot v3 site indexers for a specific TV episode.
func (c *Client) SearchEpisodeTorrents(ctx context.Context, mediaSource, mediaID string, season, episode int, siteIDs []int) ([]TorrentSearchHit, error) {
	if strings.TrimSpace(mediaID) == "" {
		return nil, errors.New("缺少媒体 ID，无法检索单集资源")
	}
	if episode <= 0 {
		return nil, errors.New("缺少有效集数")
	}
	return c.searchTorrents(ctx, mediaSource, mediaID, "电视剧", season, episode, siteIDs)
}

// SearchMediaTorrents searches the selected indexers without restricting episodes.
// MoviePilot confirms each match, but pauses for seconds between title variants.
func (c *Client) SearchMediaTorrents(ctx context.Context, mediaSource, mediaID string, movie bool, season int, siteIDs []int) ([]TorrentSearchHit, error) {
	mediaType := "电视剧"
	if movie {
		mediaType, season = "电影", 0
	}
	return c.searchTorrents(ctx, mediaSource, mediaID, mediaType, season, 0, siteIDs)
}

// TitleQuery describes the work a title search is meant to find.
type TitleQuery struct {
	Title  string
	Movie  bool
	Season int
	Year   int
}

// SearchTitleTorrents searches one site by title. MoviePilot does not confirm these
// matches: definite mismatches are dropped, doubtful ones carry a note. When only
// the second page fails, the first page is returned with partial set.
func (c *Client) SearchTitleTorrents(ctx context.Context, query TitleQuery, siteID int) (hits []TorrentSearchHit, partial bool, err error) {
	mediaType := "电视剧"
	if query.Movie {
		mediaType, query.Season = "电影", 0
	}
	seen := make(map[string]bool)
	for page := range 2 {
		q := url.Values{
			"keyword": {query.Title},
			"mtype":   {mediaType},
			"page":    {strconv.Itoa(page)},
			"sites":   {strconv.Itoa(siteID)},
		}
		items, err := c.fetchPreviewTorrents(ctx, "/api/v1/search/title?"+q.Encode())
		if err != nil {
			if page == 0 {
				return nil, false, err
			}
			partial = true
			break
		}
		for _, hit := range buildTorrentHits(items, 0, query.check) {
			// Some sites repeat the last page when asked for one past the end.
			if hit.PageURL != "" {
				if seen[hit.PageURL] {
					continue
				}
				seen[hit.PageURL] = true
			}
			hits = append(hits, hit)
		}
		// Sites list 50 or 100 rows per page; any other count is the last page.
		if len(items) == 0 || len(items)%50 != 0 {
			break
		}
	}
	sortTorrentHits(hits)
	return hits, partial, nil
}

// check reports whether an unconfirmed result may belong to the work, and what is doubtful about it.
func (q TitleQuery) check(item *rawTorrentItem) (notes []string, keep bool) {
	var torrent struct {
		Title       flexString `json:"title"`
		Description flexString `json:"description"`
		Category    flexString `json:"category"`
	}
	if err := json.Unmarshal(item.TorrentInfo, &torrent); err != nil {
		return nil, false
	}
	meta := &item.MetaInfo
	if q.Movie {
		if meta.Type == "电视剧" || meta.BeginSeason > 0 || meta.BeginEpisode > 0 {
			return nil, false
		}
	} else {
		if meta.Type != "电视剧" && torrent.Category == "电影" {
			return nil, false
		}
		if !coversSeason(meta, q.Season) {
			return nil, false
		}
		if q.Season > 0 && meta.BeginSeason == 0 {
			notes = append(notes, "季数待核对")
		}
	}
	if year, _ := strconv.Atoi(strings.TrimSpace(string(meta.Year))); q.Year > 0 {
		gap := max(year-q.Year, q.Year-year)
		switch {
		case q.Movie && year > 0 && gap > 1:
			return nil, false
		case q.Movie && gap != 0:
			notes = append(notes, "年份待核对")
		case !q.Movie && q.Season <= 1 && year > 0 && gap > 1:
			// A season can run for years, so for TV this is only a hint.
			notes = append(notes, "年份待核对")
		}
	}
	text := strings.Join([]string{string(torrent.Title), string(torrent.Description), string(meta.Title), string(meta.Subtitle)}, " ")
	if !strings.Contains(foldTitle(text), foldTitle(q.Title)) {
		notes = append(notes, "片名待核对")
	}
	return notes, true
}

// foldTitle ignores case, spacing and punctuation, which vary between release names.
func foldTitle(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, s)
}

// coversSeason accepts an unmarked season; MoviePilot leaves end_season empty for a single season.
func coversSeason(meta *torrentMeta, season int) bool {
	begin, end := int(meta.BeginSeason), int(meta.EndSeason)
	return season <= 0 || begin <= 0 || (begin <= season && season <= max(begin, end))
}

// fetchPreviewTorrents separates a confirmed empty search from a reported failure.
func (c *Client) fetchPreviewTorrents(ctx context.Context, endpoint string) ([]rawTorrentItem, error) {
	status, data, _, err := c.doJSON(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("检索参考资源失败 (%d): %s", status, extractErrorMessage(data, http.StatusText(status)))
	}
	var env struct {
		Success *bool  `json:"success"`
		Message string `json:"message"`
	}
	if json.Unmarshal(data, &env) == nil && env.Success != nil && !*env.Success {
		msg := strings.TrimSpace(env.Message)
		if msg == "未搜索到任何资源" {
			return nil, nil
		}
		return nil, fmt.Errorf("检索参考资源失败: %s", msg)
	}
	return decodeTorrentItems(data)
}

type torrentMeta struct {
	OrgString      flexString   `json:"org_string"`
	Title          flexString   `json:"title"`
	Subtitle       flexString   `json:"subtitle"`
	Type           flexString   `json:"type"`
	Year           flexString   `json:"year"`
	BeginSeason    flexInt      `json:"begin_season"`
	EndSeason      flexInt      `json:"end_season"`
	BeginEpisode   flexInt      `json:"begin_episode"`
	EndEpisode     flexInt      `json:"end_episode"`
	SeasonEpisode  flexString   `json:"season_episode"`
	EpisodeList    flexIntSlice `json:"episode_list"`
	ResourcePix    flexString   `json:"resource_pix"`
	ResourceType   flexString   `json:"resource_type"`
	ResourceEffect flexString   `json:"resource_effect"`
	VideoEncode    flexString   `json:"video_encode"`
	ResourceTeam   flexString   `json:"resource_team"`
	Edition        flexString   `json:"edition"`
}

type rawTorrentItem struct {
	MetaInfo    torrentMeta     `json:"meta_info"`
	MediaInfo   json.RawMessage `json:"media_info"`
	TorrentInfo json.RawMessage `json:"torrent_info"`
}

func decodeTorrentItems(data []byte) ([]rawTorrentItem, error) {
	listRaw, err := decodeListPayload(data)
	if err != nil {
		return nil, fmt.Errorf("解析检索响应失败: %w", err)
	}
	var items []rawTorrentItem
	if err := json.Unmarshal(listRaw, &items); err != nil {
		return nil, fmt.Errorf("解析种子列表失败: %w", err)
	}
	return items, nil
}

func (c *Client) searchTorrents(ctx context.Context, mediaSource, mediaID, mediaType string, season, episode int, siteIDs []int) ([]TorrentSearchHit, error) {
	mediaID = strings.TrimSpace(mediaID)
	if mediaID == "" {
		return nil, errors.New("缺少媒体 ID，无法检索资源")
	}
	mediaSource = strings.TrimSpace(mediaSource)
	if mediaSource == "" {
		mediaSource = "themoviedb"
	}

	q := url.Values{}
	q.Set("media_source", mediaSource)
	q.Set("mtype", mediaType)
	if season > 0 {
		q.Set("season", strconv.Itoa(season))
	}
	if episode > 0 {
		q.Set("episode", strconv.Itoa(episode))
	}
	if len(siteIDs) > 0 {
		parts := make([]string, 0, len(siteIDs))
		for _, id := range siteIDs {
			if id > 0 {
				parts = append(parts, strconv.Itoa(id))
			}
		}
		if len(parts) > 0 {
			q.Set("sites", strings.Join(parts, ","))
		}
	}
	endpoint := "/api/v1/search/media/" + url.PathEscape(mediaID) + "?" + q.Encode()

	if episode <= 0 {
		items, err := c.fetchPreviewTorrents(ctx, endpoint)
		if err != nil {
			return nil, err
		}
		hits := buildTorrentHits(items, 0, func(item *rawTorrentItem) ([]string, bool) {
			return nil, coversSeason(&item.MetaInfo, season)
		})
		sortTorrentHits(hits)
		return hits, nil
	}

	status, data, _, err := c.doJSON(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("检索单集资源失败 (%d): %s", status, extractErrorMessage(data, http.StatusText(status)))
	}

	items, err := decodeTorrentItems(data)
	if err != nil {
		return nil, err
	}
	hits := buildTorrentHits(items, episode, func(item *rawTorrentItem) ([]string, bool) {
		beginS, endS := int(item.MetaInfo.BeginSeason), int(item.MetaInfo.EndSeason)
		return nil, season <= 0 || beginS <= 0 || beginS == season || endS >= season
	})
	sortTorrentHits(hits)
	if len(hits) > 60 {
		hits = hits[:60]
	}
	return hits, nil
}

// buildTorrentHits converts the results accepted by check, keeping only the wanted episode if one is given.
func buildTorrentHits(rawItems []rawTorrentItem, episode int, check func(*rawTorrentItem) ([]string, bool)) []TorrentSearchHit {
	hits := make([]TorrentSearchHit, 0, len(rawItems))
	for i := range rawItems {
		item := &rawItems[i]
		rawTI := bytes.TrimSpace(item.TorrentInfo)
		if len(rawTI) == 0 || bytes.Equal(rawTI, []byte("null")) {
			continue
		}

		notes, keep := check(item)
		if !keep {
			continue
		}

		epList := []int(item.MetaInfo.EpisodeList)
		beginEp := int(item.MetaInfo.BeginEpisode)
		endEp := int(item.MetaInfo.EndEpisode)
		if episode > 0 {
			coversEpisode := slices.Contains(epList, episode) ||
				(beginEp > 0 && endEp > 0 && episode >= beginEp && episode <= endEp) ||
				(beginEp == episode && endEp == 0)
			if !coversEpisode {
				continue
			}
		}

		var ti struct {
			SiteName             flexString   `json:"site_name"`
			Title                flexString   `json:"title"`
			Description          flexString   `json:"description"`
			Size                 flexInt64    `json:"size"`
			Seeders              flexInt      `json:"seeders"`
			Peers                flexInt      `json:"peers"`
			PubDate              flexString   `json:"pubdate"`
			PageURL              flexString   `json:"page_url"`
			VolumeFactor         flexString   `json:"volume_factor"`
			DownloadVolumeFactor *flexFloat64 `json:"downloadvolumefactor"`
		}
		if err := json.Unmarshal(rawTI, &ti); err != nil {
			continue
		}

		title := strings.TrimSpace(string(ti.Title))
		if title == "" {
			title = strings.TrimSpace(string(item.MetaInfo.OrgString))
		}
		if title == "" {
			title = strings.TrimSpace(string(item.MetaInfo.Title))
		}
		desc := strings.TrimSpace(string(ti.Description))
		if desc == "" {
			desc = strings.TrimSpace(string(item.MetaInfo.Subtitle))
		}
		vf := strings.TrimSpace(string(ti.VolumeFactor))
		isFree := (ti.DownloadVolumeFactor != nil && float64(*ti.DownloadVolumeFactor) == 0) ||
			strings.Contains(vf, "免费") ||
			strings.EqualFold(vf, "free")

		exact := episode > 0 && ((len(epList) == 1 && epList[0] == episode) ||
			(beginEp == episode && (endEp == 0 || endEp == episode)))

		var epsCopy []int
		if len(epList) > 0 {
			epsCopy = append([]int(nil), epList...)
		}

		rawMI := bytes.TrimSpace(item.MediaInfo)
		if bytes.Equal(rawMI, []byte("null")) {
			rawMI = nil
		}

		hits = append(hits, TorrentSearchHit{
			SiteName:       strings.TrimSpace(string(ti.SiteName)),
			Title:          title,
			Description:    desc,
			SeasonEpisode:  strings.TrimSpace(string(item.MetaInfo.SeasonEpisode)),
			Resolution:     strings.TrimSpace(string(item.MetaInfo.ResourcePix)),
			Edition:        strings.TrimSpace(string(item.MetaInfo.Edition)),
			ResourceType:   strings.TrimSpace(string(item.MetaInfo.ResourceType)),
			ResourceEffect: strings.TrimSpace(string(item.MetaInfo.ResourceEffect)),
			VideoEncode:    strings.TrimSpace(string(item.MetaInfo.VideoEncode)),
			Team:           strings.TrimSpace(string(item.MetaInfo.ResourceTeam)),
			SizeBytes:      int64(ti.Size),
			Seeders:        int(ti.Seeders),
			Peers:          int(ti.Peers),
			VolumeFactor:   vf,
			Free:           isFree,
			PageURL:        strings.TrimSpace(string(ti.PageURL)),
			PubDate:        strings.TrimSpace(string(ti.PubDate)),
			ExactEpisode:   exact,
			Notes:          notes,
			Episodes:       epsCopy,
			RawMediaInfo:   append(json.RawMessage(nil), rawMI...),
			RawTorrentInfo: append(json.RawMessage(nil), rawTI...),
		})
	}

	return hits
}

func sortTorrentHits(hits []TorrentSearchHit) {
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].ExactEpisode != hits[j].ExactEpisode {
			return hits[i].ExactEpisode
		}
		if hits[i].Seeders != hits[j].Seeders {
			return hits[i].Seeders > hits[j].Seeders
		}
		if hits[i].Free != hits[j].Free {
			return hits[i].Free
		}
		return hits[i].SizeBytes > hits[j].SizeBytes
	})
}

// AddTorrentDownload submits a previously searched torrent back to MoviePilot v3 for downloading.
func (c *Client) AddTorrentDownload(ctx context.Context, mediaInfo, torrentInfo json.RawMessage, mediaSource, mediaID, savePath string) (string, error) {
	rawTI := bytes.TrimSpace(torrentInfo)
	if len(rawTI) == 0 || bytes.Equal(rawTI, []byte("null")) {
		return "", errors.New("缺少种子信息")
	}

	var savePtr *string
	if sp := strings.TrimSpace(savePath); sp != "" {
		savePtr = &sp
	}

	parseDownloadResp := func(data []byte) (string, error) {
		var env struct {
			Success *bool  `json:"success"`
			Message string `json:"message"`
			Detail  string `json:"detail"`
		}
		if json.Unmarshal(bytes.TrimSpace(data), &env) == nil {
			if env.Success != nil && !*env.Success {
				msg := strings.TrimSpace(env.Message)
				if msg == "" {
					msg = strings.TrimSpace(env.Detail)
				}
				if msg == "" {
					msg = "MoviePilot 拒绝了该下载请求"
				}
				return "", errors.New(msg)
			}
			if msg := strings.TrimSpace(env.Message); msg != "" {
				return msg, nil
			}
		}
		return "已推送下载到 MoviePilot", nil
	}

	rawMI := bytes.TrimSpace(mediaInfo)
	if len(rawMI) > 0 && rawMI[0] == '{' {
		reqBody := struct {
			MediaIn   json.RawMessage `json:"media_in"`
			TorrentIn json.RawMessage `json:"torrent_in"`
			SavePath  *string         `json:"save_path,omitempty"`
		}{
			MediaIn:   rawMI,
			TorrentIn: rawTI,
			SavePath:  savePtr,
		}
		status, data, _, err := c.doJSON(ctx, http.MethodPost, "/api/v1/download/", reqBody)
		if err != nil {
			return "", err
		}
		if status >= 200 && status < 300 {
			return parseDownloadResp(data)
		}
		if status != http.StatusNotFound && status != http.StatusMethodNotAllowed && status != http.StatusUnprocessableEntity {
			return "", fmt.Errorf("推送下载失败 (%d): %s", status, extractErrorMessage(data, http.StatusText(status)))
		}
	}

	var srcPtr, idPtr *string
	if ms := strings.TrimSpace(mediaSource); ms != "" {
		srcPtr = &ms
	}
	if mid := strings.TrimSpace(mediaID); mid != "" {
		idPtr = &mid
	}
	addBody := struct {
		TorrentIn   json.RawMessage `json:"torrent_in"`
		MediaSource *string         `json:"media_source,omitempty"`
		MediaID     *string         `json:"media_id,omitempty"`
		SavePath    *string         `json:"save_path,omitempty"`
	}{
		TorrentIn:   rawTI,
		MediaSource: srcPtr,
		MediaID:     idPtr,
		SavePath:    savePtr,
	}
	status, data, _, err := c.doJSON(ctx, http.MethodPost, "/api/v1/download/add", addBody)
	if err != nil {
		return "", err
	}
	if status < 200 || status >= 300 {
		return "", fmt.Errorf("推送下载失败 (%d): %s", status, extractErrorMessage(data, http.StatusText(status)))
	}
	return parseDownloadResp(data)
}

// SiteInfo describes a configured PT/BT indexer site in MoviePilot v3.
type SiteInfo struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	Domain   string `json:"domain,omitempty"`
	IsActive bool   `json:"is_active"`
	Pri      int    `json:"pri"`
}

// ListSites returns configured indexer sites from MoviePilot v3.
func (c *Client) ListSites(ctx context.Context) ([]SiteInfo, error) {
	status, data, _, err := c.doJSON(ctx, http.MethodGet, "/api/v1/site/", nil)
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("读取站点列表失败 (%d): %s", status, extractErrorMessage(data, http.StatusText(status)))
	}
	listRaw, err := decodeListPayload(data)
	if err != nil {
		return nil, fmt.Errorf("解析站点列表失败: %w", err)
	}
	var rawSites []struct {
		ID       flexInt    `json:"id"`
		Name     flexString `json:"name"`
		Domain   flexString `json:"domain"`
		IsActive *flexBool  `json:"is_active"`
		Pri      flexInt    `json:"pri"`
	}
	if err := json.Unmarshal(listRaw, &rawSites); err != nil {
		return nil, fmt.Errorf("解析站点数据失败: %w", err)
	}
	active := make([]SiteInfo, 0, len(rawSites))
	all := make([]SiteInfo, 0, len(rawSites))
	for _, r := range rawSites {
		if r.ID <= 0 || strings.TrimSpace(string(r.Name)) == "" {
			continue
		}
		isAct := true
		if r.IsActive != nil {
			isAct = bool(*r.IsActive)
		}
		item := SiteInfo{
			ID:       int(r.ID),
			Name:     strings.TrimSpace(string(r.Name)),
			Domain:   strings.TrimSpace(string(r.Domain)),
			IsActive: isAct,
			Pri:      int(r.Pri),
		}
		all = append(all, item)
		if isAct {
			active = append(active, item)
		}
	}
	out := active
	if len(out) == 0 {
		out = all
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Pri != out[j].Pri {
			return out[i].Pri < out[j].Pri
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// TransferHistoryItem models a MoviePilot transfer/organization history entry.
type TransferHistoryItem struct {
	ID          int             `json:"id"`
	Title       string          `json:"title"`
	Seasons     string          `json:"seasons,omitempty"`
	Episodes    string          `json:"episodes,omitempty"`
	Status      bool            `json:"status"`
	Src         string          `json:"src,omitempty"`
	Dest        string          `json:"dest,omitempty"`
	Mode        string          `json:"mode,omitempty"`
	Date        string          `json:"date,omitempty"`
	MediaSource string          `json:"media_source,omitempty"`
	MediaID     string          `json:"media_id,omitempty"`
	Raw         json.RawMessage `json:"-"`
}

func parseEpisodeRangeSpec(spec string) []int {
	s := strings.ToUpper(strings.TrimSpace(spec))
	if s == "" {
		return nil
	}
	seen := map[int]bool{}
	var out []int
	addNum := func(n int) {
		if n > 0 && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	parseNum := func(tok string) int {
		tok = strings.TrimSpace(tok)
		tok = strings.TrimPrefix(tok, "EP")
		tok = strings.TrimPrefix(tok, "E")
		n, err := strconv.Atoi(tok)
		if err != nil {
			return 0
		}
		return n
	}
	s = strings.NewReplacer("、", ",", " ", ",", "，", ",", ";", ",").Replace(s)
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if a, b, ok := strings.Cut(part, "-"); ok {
			start, end := parseNum(a), parseNum(b)
			if start > 0 && end >= start && end-start <= 500 {
				for n := start; n <= end; n++ {
					addNum(n)
				}
				continue
			}
		}
		addNum(parseNum(part))
	}
	return out
}

func parseSeasonSpecNum(spec string) int {
	s := strings.ToUpper(strings.TrimSpace(spec))
	s = strings.TrimPrefix(s, "S")
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	return n
}

func normalizeMediaIDStr(s string) string {
	s = strings.TrimSpace(s)
	if idx := strings.Index(s, ":"); idx > 0 {
		s = s[idx+1:]
	}
	return strings.TrimSpace(s)
}

// ListEpisodeTransferHistory finds MoviePilot transfer history records covering a given episode.
func (c *Client) ListEpisodeTransferHistory(ctx context.Context, mediaSource, mediaID, title string, season, episode int) ([]TransferHistoryItem, error) {
	if episode <= 0 {
		return nil, errors.New("缺少有效集数")
	}
	history, err := c.ListTransferHistory(ctx, title)
	if err != nil {
		return nil, err
	}
	if records := history.ByEpisode(mediaID, title, season)[episode]; len(records) > 0 {
		return records, nil
	}
	return []TransferHistoryItem{}, nil
}

type TransferHistory []TransferHistoryItem

// ListTransferHistory requests the title once, regardless of the number of missing episodes.
func (c *Client) ListTransferHistory(ctx context.Context, title string) (TransferHistory, error) {
	q := url.Values{}
	q.Set("page", "1")
	q.Set("count", "100")
	if t := strings.TrimSpace(title); t != "" {
		q.Set("title", t)
	}
	endpoint := "/api/v1/history/transfer?" + q.Encode()
	status, data, _, err := c.doJSON(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("读取整理记录失败 (%d): %s", status, extractErrorMessage(data, http.StatusText(status)))
	}

	var listBytes json.RawMessage
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, errors.New("整理记录响应不完整")
	}
	if trimmed[0] == '[' {
		listBytes = trimmed
	} else {
		var env struct {
			Success *bool           `json:"success"`
			Data    json.RawMessage `json:"data"`
			Items   json.RawMessage `json:"items"`
		}
		if err := json.Unmarshal(trimmed, &env); err != nil {
			return nil, fmt.Errorf("解析整理记录失败: %w", err)
		}
		if env.Success != nil && !*env.Success {
			return nil, errors.New("查询整理记录失败")
		}
		d := bytes.TrimSpace(env.Data)
		if len(d) > 0 && d[0] == '[' {
			listBytes = d
		} else if len(d) > 0 && d[0] == '{' {
			var box struct {
				List  json.RawMessage `json:"list"`
				Items json.RawMessage `json:"items"`
			}
			if json.Unmarshal(d, &box) == nil {
				if lb := bytes.TrimSpace(box.List); len(lb) > 0 && lb[0] == '[' {
					listBytes = lb
				} else if ib := bytes.TrimSpace(box.Items); len(ib) > 0 && ib[0] == '[' {
					listBytes = ib
				}
			}
		} else if len(env.Items) > 0 {
			listBytes = env.Items
		}
	}
	if len(listBytes) == 0 {
		return nil, errors.New("整理记录响应不完整")
	}

	var rawRecords []json.RawMessage
	if err := json.Unmarshal(listBytes, &rawRecords); err != nil {
		return nil, fmt.Errorf("解析整理记录数组失败: %w", err)
	}

	out := make([]TransferHistoryItem, 0, len(rawRecords))
	for _, rawRec := range rawRecords {
		rawRec = bytes.TrimSpace(rawRec)
		if len(rawRec) == 0 || rawRec[0] != '{' {
			continue
		}
		var r struct {
			ID          flexInt    `json:"id"`
			Title       flexString `json:"title"`
			Seasons     flexString `json:"seasons"`
			Episodes    flexString `json:"episodes"`
			Status      *flexBool  `json:"status"`
			Src         flexString `json:"src"`
			Dest        flexString `json:"dest"`
			Mode        flexString `json:"mode"`
			Date        flexString `json:"date"`
			MediaSource flexString `json:"media_source"`
			MediaID     flexString `json:"media_id"`
			TMDBID      flexInt64  `json:"tmdbid"`
		}
		if json.Unmarshal(rawRec, &r) != nil || int(r.ID) <= 0 {
			continue
		}
		recMediaID := normalizeMediaIDStr(string(r.MediaID))
		if recMediaID == "" && int64(r.TMDBID) > 0 {
			recMediaID = strconv.FormatInt(int64(r.TMDBID), 10)
		}
		st := true
		if r.Status != nil {
			st = bool(*r.Status)
		}
		out = append(out, TransferHistoryItem{
			ID:          int(r.ID),
			Title:       strings.TrimSpace(string(r.Title)),
			Seasons:     strings.TrimSpace(string(r.Seasons)),
			Episodes:    strings.TrimSpace(string(r.Episodes)),
			Status:      st,
			Src:         strings.TrimSpace(string(r.Src)),
			Dest:        strings.TrimSpace(string(r.Dest)),
			Mode:        strings.TrimSpace(string(r.Mode)),
			Date:        strings.TrimSpace(string(r.Date)),
			MediaSource: strings.TrimSpace(string(r.MediaSource)),
			MediaID:     recMediaID,
			Raw:         append(json.RawMessage(nil), rawRec...),
		})
	}
	return out, nil
}

func (history TransferHistory) ByEpisode(mediaID, title string, season int) map[int][]TransferHistoryItem {
	wantID := normalizeMediaIDStr(mediaID)
	wantTitle := strings.ToLower(strings.TrimSpace(title))
	byEpisode := make(map[int][]TransferHistoryItem)
	for _, record := range history {
		if wantID != "" && record.MediaID != "" {
			if wantID != record.MediaID {
				continue
			}
		} else if wantTitle != "" && record.Title != "" && wantTitle != strings.ToLower(record.Title) {
			continue
		}
		if n := parseSeasonSpecNum(record.Seasons); season > 0 && n > 0 && n != season {
			continue
		}
		for _, ep := range parseEpisodeRangeSpec(record.Episodes) {
			byEpisode[ep] = append(byEpisode[ep], record)
		}
	}
	return byEpisode
}

// DeleteTransferHistory deletes one MoviePilot transfer history record while NEVER deleting source files.
func (c *Client) DeleteTransferHistory(ctx context.Context, item TransferHistoryItem, deleteDest bool) error {
	if item.ID <= 0 {
		return errors.New("无效的整理记录 ID")
	}
	var payload any = struct {
		ID int `json:"id"`
	}{ID: item.ID}
	if len(bytes.TrimSpace(item.Raw)) > 0 && bytes.TrimSpace(item.Raw)[0] == '{' {
		payload = item.Raw
	}
	endpoint := fmt.Sprintf("/api/v1/history/transfer?deletesrc=false&deletedest=%t", deleteDest)
	status, data, _, err := c.doJSON(ctx, http.MethodDelete, endpoint, payload)
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		return fmt.Errorf("清除整理记录失败 (%d): %s", status, extractErrorMessage(data, http.StatusText(status)))
	}
	var env struct {
		Success *bool  `json:"success"`
		Message string `json:"message"`
		Detail  string `json:"detail"`
	}
	if json.Unmarshal(bytes.TrimSpace(data), &env) == nil && env.Success != nil && !*env.Success {
		msg := strings.TrimSpace(env.Message)
		if msg == "" {
			msg = strings.TrimSpace(env.Detail)
		}
		if msg == "" {
			msg = "MoviePilot 拒绝清除整理记录"
		}
		return errors.New(msg)
	}
	return nil
}

func normalizeDoubanMatchTitle(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	return strings.NewReplacer(" ", "", "　", "", "：", "", ":", "", "·", "", "-", "", "—", "", "，", "", ",", "", "。", "").Replace(s)
}

// LookupDoubanTotalEpisodes queries MoviePilot v3's Douban media metadata to determine a TV season's total episode count.
func (c *Client) LookupDoubanTotalEpisodes(ctx context.Context, doubanID, title, year string, season int) (int, string, error) {
	doubanID = strings.TrimSpace(doubanID)
	title = strings.TrimSpace(title)
	year = strings.TrimSpace(year)
	if doubanID == "" && title == "" {
		return 0, "", errors.New("缺少豆瓣 ID 或剧名")
	}
	if season <= 0 {
		season = 1
	}

	if doubanID == "" {
		q := url.Values{}
		q.Set("title", title)
		q.Set("media_source", "douban")
		status, data, _, err := c.doJSON(ctx, http.MethodGet, "/api/v1/media/search?"+q.Encode(), nil)
		if err != nil {
			return 0, "", err
		}
		if status < 200 || status >= 300 {
			return 0, "", fmt.Errorf("查询豆瓣剧集失败 (%d): %s", status, extractErrorMessage(data, http.StatusText(status)))
		}
		listRaw, err := decodeListPayload(data)
		if err != nil {
			return 0, "", fmt.Errorf("解析豆瓣搜索结果失败: %w", err)
		}
		var candidates []struct {
			MediaID  flexString `json:"media_id"`
			DoubanID flexString `json:"douban_id"`
			Title    flexString `json:"title"`
			Year     flexString `json:"year"`
			Type     flexString `json:"type"`
		}
		if err := json.Unmarshal(listRaw, &candidates); err != nil {
			return 0, "", fmt.Errorf("解析豆瓣候选失败: %w", err)
		}

		wantTitle := normalizeDoubanMatchTitle(title)
		bestScore := -1
		bestID := ""
		for _, cand := range candidates {
			id := strings.TrimSpace(string(cand.DoubanID))
			if id == "" {
				id = strings.TrimSpace(string(cand.MediaID))
			}
			if id == "" {
				continue
			}
			typ := strings.TrimSpace(string(cand.Type))
			if strings.Contains(typ, "电影") || strings.EqualFold(typ, "movie") {
				continue
			}
			score := 1
			if strings.Contains(typ, "电视") || strings.EqualFold(typ, "tv") {
				score += 10
			}
			candTitle := normalizeDoubanMatchTitle(string(cand.Title))
			if wantTitle != "" && candTitle != "" {
				if candTitle == wantTitle {
					score += 20
				} else if strings.Contains(candTitle, wantTitle) || strings.Contains(wantTitle, candTitle) {
					score += 8
				}
			}
			if year != "" && strings.TrimSpace(string(cand.Year)) == year {
				score += 5
			}
			if score > bestScore {
				bestScore = score
				bestID = id
			}
		}
		if bestID == "" {
			return 0, "", nil
		}
		doubanID = bestID
	}

	status, data, _, err := c.doJSON(ctx, http.MethodGet, "/api/v1/douban/"+url.PathEscape(doubanID), nil)
	if err == nil && (status == http.StatusNotFound || status == http.StatusMethodNotAllowed) {
		q := url.Values{}
		q.Set("media_source", "douban")
		q.Set("type_name", "电视剧")
		status, data, _, err = c.doJSON(ctx, http.MethodGet, "/api/v1/media/"+url.PathEscape(doubanID)+"?"+q.Encode(), nil)
	}
	if err != nil {
		return 0, doubanID, err
	}
	if status < 200 || status >= 300 {
		return 0, doubanID, fmt.Errorf("读取豆瓣详情失败 (%d): %s", status, extractErrorMessage(data, http.StatusText(status)))
	}

	var env apiEnvelope
	payload := bytes.TrimSpace(data)
	if json.Unmarshal(payload, &env) == nil && len(bytes.TrimSpace(env.Data)) > 0 && !bytes.Equal(bytes.TrimSpace(env.Data), []byte("null")) {
		payload = bytes.TrimSpace(env.Data)
	}
	var detail struct {
		Type             flexString              `json:"type"`
		NumberOfEpisodes flexInt                 `json:"number_of_episodes"`
		EpisodesCount    flexInt                 `json:"episodes_count"`
		Seasons          map[string]flexIntSlice `json:"seasons"`
	}
	if err := json.Unmarshal(payload, &detail); err != nil {
		return 0, doubanID, fmt.Errorf("解析豆瓣详情失败: %w", err)
	}
	if strings.Contains(string(detail.Type), "电影") || strings.EqualFold(string(detail.Type), "movie") {
		return 0, doubanID, nil
	}

	bestCount := 0
	for k, eps := range detail.Seasons {
		sKey, err := strconv.Atoi(strings.TrimSpace(k))
		if err != nil {
			continue
		}
		if sKey == season || (season <= 1 && len(detail.Seasons) == 1 && sKey > 0) {
			if len(eps) > bestCount {
				bestCount = len(eps)
			}
			for _, epNum := range eps {
				if epNum > bestCount {
					bestCount = epNum
				}
			}
		}
	}
	if bestCount == 0 && int(detail.NumberOfEpisodes) > 0 {
		bestCount = int(detail.NumberOfEpisodes)
	}
	if bestCount == 0 && int(detail.EpisodesCount) > 0 {
		bestCount = int(detail.EpisodesCount)
	}
	return bestCount, doubanID, nil
}
