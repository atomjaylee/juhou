package tvmaze

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
)

const Source = "https://www.tvmaze.com/api#web-schedule"
const Window = 7

type episode struct {
	ID       int    `json:"id"`
	URL      string `json:"url"`
	Type     string `json:"type"`
	Season   int    `json:"season"`
	Number   int    `json:"number"`
	Airdate  string `json:"airdate"`
	Airtime  string `json:"airtime"`
	Airstamp string `json:"airstamp"`
	Embedded struct {
		Show struct {
			ID         int    `json:"id"`
			Name       string `json:"name"`
			Type       string `json:"type"`
			WebChannel struct {
				Name    string `json:"name"`
				Country struct {
					Code string `json:"code"`
				} `json:"country"`
			} `json:"webChannel"`
			Image struct {
				Original string `json:"original"`
				Medium   string `json:"medium"`
			} `json:"image"`
		} `json:"show"`
	} `json:"_embedded"`
}

func Fetch(ctx context.Context, client *http.Client, now time.Time) ([]catalog.Item, error) {
	today := now.In(catalog.Beijing)
	var entries []episode
	// Feed dates are local to the listed outlet; the adjacent days cover
	// entries that cross midnight when converted to Beijing time.
	for offset := -1; offset <= Window; offset++ {
		day := today.AddDate(0, 0, offset).Format(catalog.DayLayout)
		rows, err := fetchDay(ctx, client, day)
		if err != nil {
			return nil, fmt.Errorf("web schedule %s: %w", day, err)
		}
		entries = append(entries, rows...)
	}
	items := collect(entries, today.Format(catalog.DayLayout), today.AddDate(0, 0, Window).Format(catalog.DayLayout))
	if len(items) == 0 {
		return nil, fmt.Errorf("no usable web schedule entries")
	}
	return items, nil
}

func fetchDay(ctx context.Context, client *http.Client, day string) ([]episode, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.tvmaze.com/schedule/web?date="+day, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("TVmaze HTTP status %d", resp.StatusCode)
	}
	const maxSize = 2 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxSize+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxSize {
		return nil, fmt.Errorf("TVmaze response too large")
	}
	var rows []episode
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, err
	}
	if rows == nil {
		return nil, fmt.Errorf("TVmaze response is not a schedule list")
	}
	return rows, nil
}

func collect(rows []episode, from, until string) []catalog.Item {
	var items []catalog.Item
	groups := map[string]int{}
	seen := map[int]bool{}
	slices.SortFunc(rows, func(a, b episode) int {
		if a.Season != b.Season {
			return a.Season - b.Season
		}
		return a.Number - b.Number
	})
	for _, row := range rows {
		show := row.Embedded.Show
		kind := "drama"
		if show.Type == "Animation" {
			kind = "animation"
		} else if show.Type != "Scripted" {
			continue
		}
		if row.ID < 1 || seen[row.ID] || show.ID < 1 || show.Name == "" || row.Season < 1 || row.Number < 1 || row.Type != "regular" {
			continue
		}
		day, timeLabel := row.Airdate, "原地区日期 · 时间未公布"
		if _, err := time.Parse(catalog.DayLayout, day); err != nil {
			continue
		}
		if row.Airtime != "" {
			if stamp, err := time.Parse(time.RFC3339, row.Airstamp); err == nil {
				local := stamp.In(catalog.Beijing)
				day, timeLabel = local.Format(catalog.DayLayout), local.Format("15:04")
			}
		}
		if day < from || day >= until {
			continue
		}
		seen[row.ID] = true
		code := fmt.Sprintf("S%02dE%02d", row.Season, row.Number)
		key := fmt.Sprintf("%d/%s/%s", show.ID, day, timeLabel)
		if i, ok := groups[key]; ok {
			items[i].Episode += " · " + code
			continue
		}
		channel := strings.TrimSpace(show.WebChannel.Name)
		region := show.WebChannel.Country.Code
		groups[key] = len(items)
		items = append(items, catalog.Item{ID: key, Title: show.Name, Date: timeLabel, ScheduledOn: day, Kind: kind, Channel: channel, Region: region, Episode: code,
			Page: catalog.TrustedURL(row.URL, "tvmaze.com"), Poster: catalog.TrustedURL(show.Image.Original, "tvmaze.com"), Fallback: catalog.TrustedURL(show.Image.Medium, "tvmaze.com")})
	}
	return items
}
