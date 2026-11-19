package maoyan

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
)

const Source = "https://m.maoyan.com/ajax/movieOnInfoList?ci=1" // Beijing

var todayShows = regexp.MustCompile(`^今天[1-9]\d*家影院放映[1-9]\d*场$`)

func Fetch(ctx context.Context, client *http.Client, now time.Time) ([]catalog.Item, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, Source, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Referer", "https://m.maoyan.com/")
	req.Header.Set("User-Agent", "Mozilla/5.0")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Maoyan HTTP %d", resp.StatusCode)
	}
	date, err := http.ParseTime(resp.Header.Get("Date"))
	if err != nil || date.After(now.Add(2*time.Minute)) || date.In(catalog.Beijing).Format(time.DateOnly) != now.In(catalog.Beijing).Format(time.DateOnly) {
		return nil, fmt.Errorf("Maoyan response date does not establish today's listings")
	}
	return Parse(resp.Body, date)
}

func Parse(r io.Reader, date time.Time) ([]catalog.Item, error) {
	var feed struct {
		MovieList []struct {
			ID             int64
			Title          string `json:"nm"`
			Poster         string `json:"img"`
			Release        string `json:"rt"`
			ShowInfo       string
			Star           string
			GlobalReleased bool
			PreShow        bool
			ShowState      int `json:"showst"`
			Button         struct {
				Content     string
				OnlyPreShow bool
			} `json:"showStateButton"`
		}
	}
	if err := json.NewDecoder(io.LimitReader(r, 2<<20)).Decode(&feed); err != nil {
		return nil, err
	}
	if len(feed.MovieList) == 0 {
		return nil, fmt.Errorf("Maoyan screening list missing or empty")
	}
	day := date.In(catalog.Beijing).Format(time.DateOnly)
	items := make([]catalog.Item, 0, len(feed.MovieList))
	seen := map[int64]bool{}
	for _, row := range feed.MovieList {
		if !row.GlobalReleased || row.PreShow || row.ShowState != 3 || row.Button.OnlyPreShow || row.Button.Content != "购票" || !todayShows.MatchString(row.ShowInfo) {
			continue
		}
		release, err := time.Parse(time.DateOnly, row.Release)
		if err != nil || row.Release > day || row.ID < 1 || strings.TrimSpace(row.Title) == "" || seen[row.ID] {
			continue
		}
		seen[row.ID] = true
		id := strconv.FormatInt(row.ID, 10)
		items = append(items, catalog.Item{ID: id, Title: strings.TrimSpace(row.Title), Movie: true,
			Date: release.Format("2006年1月2日"), RawDate: row.Release, ShowInfo: row.ShowInfo, ScreeningDay: day, Cast: strings.Split(row.Star, ","),
			Page: "https://m.maoyan.com/movie/" + id, Poster: catalog.TrustedURL(row.Poster, "pipi.cn")})
	}
	return items, nil
}
