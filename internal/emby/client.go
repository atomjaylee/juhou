package emby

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
	"time"
)

const (
	defaultTimeout   = 30 * time.Second
	libraryPageSize  = 1000
	libraryPageDelay = 150 * time.Millisecond
)

// Config defines connection settings for an Emby server.
type Config struct {
	BaseURL string
	APIKey  string
	HTTP    *http.Client
}

// Configured reports whether a valid Emby URL and API key are provided.
func (c Config) Configured() bool {
	if _, err := NormalizeURL(c.BaseURL); err != nil {
		return false
	}
	return strings.TrimSpace(c.APIKey) != ""
}

// NormalizeURL validates and trims an Emby server URL.
func NormalizeURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("Emby 地址不能为空")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("Emby 地址格式无效: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "http" && scheme != "https") || u.Host == "" {
		return "", errors.New("Emby 地址需以 http:// 或 https:// 开头")
	}
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawQuery = ""
	u.Fragment = ""
	return strings.TrimRight(u.String(), "/"), nil
}

// SystemInfo models Emby /System/Info response fields.
type SystemInfo struct {
	ServerName string `json:"ServerName"`
	Version    string `json:"Version"`
	ID         string `json:"Id"`
}

// MediaItem models an Emby Series or Movie item.
type MediaItem struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Type          string `json:"type"`
	TMDBID        int64  `json:"tmdb_id,omitempty"`
	IMDBID        string `json:"imdb_id,omitempty"`
	Year          int    `json:"year,omitempty"`
	Path          string `json:"path,omitempty"`
	Resolution    string `json:"resolution,omitempty"`
	HasChineseSub bool   `json:"has_chinese_sub,omitempty"`
}

// EpisodeInfo models a single Emby Episode inside a Series.
type EpisodeInfo struct {
	ID            string `json:"id"`
	SeriesID      string `json:"series_id"`
	Season        int    `json:"season"`
	Episode       int    `json:"episode"`
	Name          string `json:"name,omitempty"`
	Resolution    string `json:"resolution,omitempty"`
	HasChineseSub bool   `json:"has_chinese_sub,omitempty"`
	Codec         string `json:"codec,omitempty"`
}

// TestResult summarizes connectivity, server info, and library counts.
type TestResult struct {
	ServerName  string `json:"server_name"`
	Version     string `json:"version"`
	SeriesCount int    `json:"series_count"`
	MovieCount  int    `json:"movie_count"`
}

// Client interacts with an Emby Server over its REST API.
type Client struct {
	baseURL string
	apiKey  string
	http    *http.Client
}

// NewClient validates cfg and returns an Emby API client.
func NewClient(cfg Config) (*Client, error) {
	baseURL, err := NormalizeURL(cfg.BaseURL)
	if err != nil {
		return nil, err
	}
	apiKey := strings.TrimSpace(cfg.APIKey)
	if apiKey == "" {
		return nil, errors.New("Emby API Key 不能为空")
	}
	hc := cfg.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: defaultTimeout}
	}
	return &Client{
		baseURL: baseURL,
		apiKey:  apiKey,
		http:    hc,
	}, nil
}

func (c *Client) doOnce(ctx context.Context, method, path string) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, nil)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Emby-Token", c.apiKey)
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	return resp.StatusCode, data, nil
}

// getJSON queries path (expected to begin with /emby/) and falls back to stripping /emby on 404.
func (c *Client) getJSON(ctx context.Context, embyPath string) ([]byte, error) {
	status, data, err := c.doOnce(ctx, http.MethodGet, embyPath)
	if err != nil {
		return nil, err
	}
	if status == http.StatusNotFound && strings.HasPrefix(embyPath, "/emby/") {
		altPath := strings.TrimPrefix(embyPath, "/emby")
		status2, data2, err2 := c.doOnce(ctx, http.MethodGet, altPath)
		if err2 != nil {
			return nil, err2
		}
		status, data = status2, data2
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return nil, fmt.Errorf("Emby 鉴权失败 (%d)，请检查 API Key", status)
	}
	if status < 200 || status >= 300 {
		msg := strings.TrimSpace(string(data))
		if len(msg) > 200 {
			msg = msg[:200]
		}
		if msg == "" {
			msg = http.StatusText(status)
		}
		return nil, fmt.Errorf("Emby 请求失败 (%d): %s", status, msg)
	}
	return data, nil
}

// RefreshLibrary triggers a scan/refresh for a specific item or the whole Emby library.
func (c *Client) RefreshLibrary(ctx context.Context, itemID string) error {
	itemID = strings.TrimSpace(itemID)
	embyPath := "/emby/Library/Refresh"
	if itemID != "" {
		embyPath = "/emby/Items/" + url.PathEscape(itemID) + "/Refresh?Recursive=true&MetadataRefreshMode=Default&ImageRefreshMode=Default"
	}
	status, data, err := c.doOnce(ctx, http.MethodPost, embyPath)
	if err != nil {
		return err
	}
	if status == http.StatusNotFound && strings.HasPrefix(embyPath, "/emby/") {
		altPath := strings.TrimPrefix(embyPath, "/emby")
		status2, data2, err2 := c.doOnce(ctx, http.MethodPost, altPath)
		if err2 != nil {
			return err2
		}
		status, data = status2, data2
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return fmt.Errorf("Emby 鉴权失败 (%d)，请检查 API Key", status)
	}
	if status < 200 || status >= 300 {
		msg := strings.TrimSpace(string(data))
		if len(msg) > 200 {
			msg = msg[:200]
		}
		if msg == "" {
			msg = http.StatusText(status)
		}
		return fmt.Errorf("触发 Emby 刷新失败 (%d): %s", status, msg)
	}
	return nil
}

type rawMediaStream struct {
	Type         string `json:"Type"`
	Width        int    `json:"Width"`
	Height       int    `json:"Height"`
	Codec        string `json:"Codec"`
	Language     string `json:"Language"`
	DisplayTitle string `json:"DisplayTitle"`
	Title        string `json:"Title"`
}

type rawMediaSource struct {
	MediaStreams []rawMediaStream `json:"MediaStreams"`
}

type rawEmbyItem struct {
	ID                string            `json:"Id"`
	Name              string            `json:"Name"`
	Type              string            `json:"Type"`
	SeriesID          string            `json:"SeriesId"`
	ProductionYear    int               `json:"ProductionYear"`
	Path              string            `json:"Path"`
	ParentIndexNumber *int              `json:"ParentIndexNumber"`
	IndexNumber       *int              `json:"IndexNumber"`
	ProviderIDs       map[string]string `json:"ProviderIds"`
	MediaStreams      []rawMediaStream  `json:"MediaStreams"`
	MediaSources      []rawMediaSource  `json:"MediaSources"`
}

func providerID(ids map[string]string, target string) string {
	for k, v := range ids {
		if strings.EqualFold(k, target) {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func isChineseLabel(s string) bool {
	lower := strings.ToLower(strings.TrimSpace(s))
	if lower == "" {
		return false
	}
	for _, token := range []string{"chi", "zho", "zh", "chs", "cht", "zh-cn", "zh-tw", "zh-hk", "中文", "简体", "繁体", "中字", "国语", "简中", "繁中"} {
		if strings.Contains(lower, token) {
			return true
		}
	}
	return false
}

func inspectStreams(streams []rawMediaStream, sources []rawMediaSource) (resolution, codec string, hasZhSub bool) {
	all := streams
	if len(all) == 0 && len(sources) > 0 {
		all = sources[0].MediaStreams
	}
	for _, st := range all {
		switch strings.ToLower(strings.TrimSpace(st.Type)) {
		case "video":
			if resolution == "" && (st.Width > 0 || st.Height > 0) {
				switch {
				case st.Width >= 3000 || st.Height >= 2000:
					resolution = "4K"
				case st.Width >= 1800 || st.Height >= 1000:
					resolution = "1080p"
				case st.Width >= 1200 || st.Height >= 700:
					resolution = "720p"
				default:
					resolution = "SD"
				}
			}
			if codec == "" && st.Codec != "" {
				codec = strings.ToUpper(strings.TrimSpace(st.Codec))
			}
		case "subtitle":
			if isChineseLabel(st.Language) || isChineseLabel(st.DisplayTitle) || isChineseLabel(st.Title) {
				hasZhSub = true
			}
		}
	}
	return resolution, codec, hasZhSub
}

// SystemInfo fetches server name, version, and ID.
func (c *Client) SystemInfo(ctx context.Context) (SystemInfo, error) {
	data, err := c.getJSON(ctx, "/emby/System/Info")
	if err != nil {
		return SystemInfo{}, err
	}
	var info SystemInfo
	if err := json.Unmarshal(data, &info); err != nil {
		return SystemInfo{}, fmt.Errorf("解析 Emby 系统信息失败: %w", err)
	}
	return info, nil
}

// ItemCounts models Emby /Items/Counts response fields.
type ItemCounts struct {
	MovieCount   int `json:"MovieCount"`
	SeriesCount  int `json:"SeriesCount"`
	EpisodeCount int `json:"EpisodeCount"`
}

// ItemCounts fetches total library counts without downloading full item payloads.
func (c *Client) ItemCounts(ctx context.Context) (ItemCounts, error) {
	data, err := c.getJSON(ctx, "/emby/Items/Counts")
	if err != nil {
		return ItemCounts{}, err
	}
	var counts ItemCounts
	if err := json.Unmarshal(data, &counts); err != nil {
		return ItemCounts{}, fmt.Errorf("解析 Emby 媒体库统计失败: %w", err)
	}
	return counts, nil
}

// ListRecentItems fetches the most recently added Movies and Series in Emby
// using a single lightweight request (no full-library scan).
func (c *Client) ListRecentItems(ctx context.Context, limit int) ([]MediaItem, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	path := fmt.Sprintf("/emby/Items?Recursive=true&IncludeItemTypes=Series,Movie&SortBy=DateCreated&SortOrder=Descending&Fields=ProviderIds,ProductionYear&EnableImages=false&EnableUserData=false&Limit=%d", limit)
	data, err := c.getJSON(ctx, path)
	if err != nil {
		return nil, err
	}
	var wrap struct {
		Items []rawEmbyItem `json:"Items"`
	}
	if err := json.Unmarshal(data, &wrap); err != nil {
		return nil, fmt.Errorf("解析 Emby 最新入库失败: %w", err)
	}
	out := make([]MediaItem, 0, len(wrap.Items))
	for _, raw := range wrap.Items {
		var tmdbID int64
		if tStr := providerID(raw.ProviderIDs, "Tmdb"); tStr != "" {
			tmdbID, _ = strconv.ParseInt(tStr, 10, 64)
		}
		out = append(out, MediaItem{
			ID:     raw.ID,
			Name:   strings.TrimSpace(raw.Name),
			Type:   strings.TrimSpace(raw.Type),
			TMDBID: tmdbID,
			IMDBID: providerID(raw.ProviderIDs, "Imdb"),
			Year:   raw.ProductionYear,
		})
	}
	return out, nil
}

// FindByTMDBID looks up a single Series or Movie in Emby by TMDB ID without
// scanning the full library.
func (c *Client) FindByTMDBID(ctx context.Context, tmdbID int64, isMovie bool) (MediaItem, bool, error) {
	if tmdbID <= 0 {
		return MediaItem{}, false, nil
	}
	itemType := "Series"
	if isMovie {
		itemType = "Movie"
	}
	path := fmt.Sprintf("/emby/Items?Recursive=true&IncludeItemTypes=%s&AnyProviderIdEquals=tmdb.%d&Fields=ProviderIds,ProductionYear&EnableImages=false&EnableUserData=false&Limit=5", itemType, tmdbID)
	data, err := c.getJSON(ctx, path)
	if err != nil {
		return MediaItem{}, false, err
	}
	var wrap struct {
		Items []rawEmbyItem `json:"Items"`
	}
	if err := json.Unmarshal(data, &wrap); err != nil {
		return MediaItem{}, false, fmt.Errorf("解析 Emby 单项查询失败: %w", err)
	}
	for _, raw := range wrap.Items {
		var parsedTMDB int64
		if tStr := providerID(raw.ProviderIDs, "Tmdb"); tStr != "" {
			parsedTMDB, _ = strconv.ParseInt(tStr, 10, 64)
		}
		if parsedTMDB == 0 {
			parsedTMDB = tmdbID
		}
		return MediaItem{
			ID:     raw.ID,
			Name:   strings.TrimSpace(raw.Name),
			Type:   strings.TrimSpace(raw.Type),
			TMDBID: parsedTMDB,
			IMDBID: providerID(raw.ProviderIDs, "Imdb"),
			Year:   raw.ProductionYear,
		}, true, nil
	}
	return MediaItem{}, false, nil
}

// ListLibrary fetches all Series and Movie items in Emby using lightweight fields
// and paced pagination so large libraries impose minimal CPU/DB load on Emby.
func (c *Client) ListLibrary(ctx context.Context) ([]MediaItem, error) {
	var out []MediaItem
	for startIndex := 0; ; {
		if startIndex > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(libraryPageDelay):
			}
		}
		path := fmt.Sprintf("/emby/Items?Recursive=true&IncludeItemTypes=Series,Movie&Fields=ProviderIds,ProductionYear&EnableImages=false&EnableUserData=false&StartIndex=%d&Limit=%d", startIndex, libraryPageSize)
		data, err := c.getJSON(ctx, path)
		if err != nil {
			return nil, err
		}
		var wrap struct {
			Items            []rawEmbyItem `json:"Items"`
			TotalRecordCount int           `json:"TotalRecordCount"`
		}
		if err := json.Unmarshal(data, &wrap); err != nil {
			return nil, fmt.Errorf("解析 Emby 媒体库失败: %w", err)
		}
		if len(wrap.Items) == 0 {
			break
		}
		for _, raw := range wrap.Items {
			var tmdbID int64
			if tStr := providerID(raw.ProviderIDs, "Tmdb"); tStr != "" {
				tmdbID, _ = strconv.ParseInt(tStr, 10, 64)
			}
			out = append(out, MediaItem{
				ID:     raw.ID,
				Name:   strings.TrimSpace(raw.Name),
				Type:   strings.TrimSpace(raw.Type),
				TMDBID: tmdbID,
				IMDBID: providerID(raw.ProviderIDs, "Imdb"),
				Year:   raw.ProductionYear,
			})
		}
		startIndex += len(wrap.Items)
		if len(wrap.Items) < libraryPageSize {
			break
		}
		if wrap.TotalRecordCount > 0 && startIndex >= wrap.TotalRecordCount {
			break
		}
	}
	return out, nil
}

// ListSeriesEpisodes fetches episodes for an Emby Series item ID.
func (c *Client) ListSeriesEpisodes(ctx context.Context, seriesID string) ([]EpisodeInfo, error) {
	seriesID = strings.TrimSpace(seriesID)
	if seriesID == "" {
		return nil, errors.New("Emby 剧集 ID 不能为空")
	}
	primaryPath := "/emby/Shows/" + url.PathEscape(seriesID) + "/Episodes?Fields=MediaStreams"
	data, err := c.getJSON(ctx, primaryPath)
	if err != nil {
		fallbackPath := "/emby/Items?ParentId=" + url.QueryEscape(seriesID) + "&Recursive=true&IncludeItemTypes=Episode&Fields=MediaStreams"
		var err2 error
		data, err2 = c.getJSON(ctx, fallbackPath)
		if err2 != nil {
			return nil, err
		}
	}
	var wrap struct {
		Items []rawEmbyItem `json:"Items"`
	}
	if err := json.Unmarshal(data, &wrap); err != nil {
		return nil, fmt.Errorf("解析 Emby 分集失败: %w", err)
	}
	out := make([]EpisodeInfo, 0, len(wrap.Items))
	for _, raw := range wrap.Items {
		season := 1
		if raw.ParentIndexNumber != nil {
			season = *raw.ParentIndexNumber
		}
		epNum := 0
		if raw.IndexNumber != nil {
			epNum = *raw.IndexNumber
		}
		res, codec, hasZh := inspectStreams(raw.MediaStreams, raw.MediaSources)
		sid := raw.SeriesID
		if sid == "" {
			sid = seriesID
		}
		out = append(out, EpisodeInfo{
			ID:            raw.ID,
			SeriesID:      sid,
			Season:        season,
			Episode:       epNum,
			Name:          strings.TrimSpace(raw.Name),
			Resolution:    res,
			HasChineseSub: hasZh,
			Codec:         codec,
		})
	}
	return out, nil
}

// Test checks Emby server connectivity, auth, and counts Series/Movie items.
func (c *Client) Test(ctx context.Context) (TestResult, error) {
	info, err := c.SystemInfo(ctx)
	if err != nil {
		return TestResult{}, err
	}
	if counts, err := c.ItemCounts(ctx); err == nil {
		return TestResult{
			ServerName:  info.ServerName,
			Version:     info.Version,
			SeriesCount: counts.SeriesCount,
			MovieCount:  counts.MovieCount,
		}, nil
	}
	items, err := c.ListLibrary(ctx)
	if err != nil {
		return TestResult{ServerName: info.ServerName, Version: info.Version}, err
	}
	seriesCount, movieCount := 0, 0
	for _, it := range items {
		switch strings.ToLower(it.Type) {
		case "series":
			seriesCount++
		case "movie":
			movieCount++
		}
	}
	return TestResult{
		ServerName:  info.ServerName,
		Version:     info.Version,
		SeriesCount: seriesCount,
		MovieCount:  movieCount,
	}, nil
}
