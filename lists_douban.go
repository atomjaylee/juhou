package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

type doubanTopItem struct {
	Rank     int    `json:"rank"`
	DoubanID string `json:"douban_id"`
	Title    string `json:"title"`
	Year     string `json:"year,omitempty"`
	Rating   string `json:"rating,omitempty"`
	Quote    string `json:"quote,omitempty"`
	CoverURL string `json:"cover_url,omitempty"`
}

var reDoubanYear = regexp.MustCompile(`\b(19\d{2}|20\d{2})\b`)

func fetchDoubanTop250(ctx context.Context, client *http.Client) ([]doubanTopItem, error) {
	if client == nil {
		client = &http.Client{Timeout: 8 * time.Second}
	}
	out := make([]doubanTopItem, 0, 250)
	seen := map[string]bool{}

	for start := 0; start < 250; start += 50 {
		endpoint := fmt.Sprintf("https://m.douban.com/rexxar/api/v2/subject_collection/movie_top250/items?start=%d&count=50", start)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Referer", "https://m.douban.com/subject_collection/movie_top250")
		req.Header.Set("User-Agent", "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Mobile/15E148 Safari/604.1")
		req.Header.Set("Accept", "application/json, text/plain, */*")

		resp, err := client.Do(req)
		if err != nil {
			if len(out) > 0 {
				break
			}
			return nil, err
		}
		data, rerr := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		if rerr != nil || resp.StatusCode != http.StatusOK {
			if len(out) > 0 {
				break
			}
			return nil, fmt.Errorf("douban top250 status %d", resp.StatusCode)
		}

		var payload struct {
			Items []struct {
				ID           string `json:"id"`
				Rank         int    `json:"rank"`
				Title        string `json:"title"`
				Year         string `json:"year"`
				Description  string `json:"description"`
				CardSubtitle string `json:"card_subtitle"`
				CoverURL     string `json:"cover_url"`
				Pic          struct {
					Normal string `json:"normal"`
					Large  string `json:"large"`
				} `json:"pic"`
				Rating struct {
					Value float64 `json:"value"`
				} `json:"rating"`
			} `json:"subject_collection_items"`
		}
		if err := json.Unmarshal(data, &payload); err != nil {
			if len(out) > 0 {
				break
			}
			return nil, err
		}
		if len(payload.Items) == 0 {
			break
		}
		for i, row := range payload.Items {
			id := strings.TrimSpace(row.ID)
			title := strings.TrimSpace(row.Title)
			if id == "" || title == "" || seen[id] {
				continue
			}
			seen[id] = true
			rank := row.Rank
			if rank < 1 {
				rank = start + i + 1
			}
			year := strings.TrimSpace(row.Year)
			if year == "" {
				if m := reDoubanYear.FindString(row.CardSubtitle); m != "" {
					year = m
				}
			}
			rating := ""
			if row.Rating.Value > 0 {
				rating = fmt.Sprintf("%.1f", row.Rating.Value)
			}
			cover := strings.TrimSpace(row.CoverURL)
			if cover == "" {
				cover = strings.TrimSpace(row.Pic.Large)
			}
			if cover == "" {
				cover = strings.TrimSpace(row.Pic.Normal)
			}
			out = append(out, doubanTopItem{
				Rank:     rank,
				DoubanID: id,
				Title:    title,
				Year:     year,
				Rating:   rating,
				Quote:    strings.TrimSpace(row.Description),
				CoverURL: cover,
			})
		}
	}
	if len(out) == 0 {
		return nil, errors.New("douban top250 empty")
	}
	return out, nil
}
