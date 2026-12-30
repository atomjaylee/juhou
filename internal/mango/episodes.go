package mango

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/atomjaylee/juhou/internal/catalog"
)

func Episodes(ctx context.Context, client *http.Client, clip, video string) ([]catalog.Episode, error) {
	if !numericID.MatchString(clip) || !numericID.MatchString(video) {
		return nil, fmt.Errorf("invalid Mango series identity")
	}
	const base = "https://pcweb.api.mgtv.com/episode/list?_support=10000000&version=5.5.35&platform=4&src=mgtv&size=100&video_id="
	var rows []episodeRow
	pages := 1
	for page := 1; page <= pages; page++ {
		var feed struct {
			Page       int `json:"current_page"`
			TotalPages int `json:"total_page"`
			List       []episodeRow
		}
		if err := get(ctx, client, base+video+"&page="+strconv.Itoa(page), &feed); err != nil {
			return nil, err
		}
		if page == 1 {
			pages = feed.TotalPages
		}
		if pages < 1 || pages > 20 || feed.TotalPages != pages || (feed.Page != page && !(pages == 1 && feed.Page == 0)) || len(feed.List) == 0 {
			return nil, fmt.Errorf("incomplete Mango episode list at page %d of %d", page, pages)
		}
		rows = append(rows, feed.List...)
	}
	return readEpisodes(rows, clip)
}

type episodeRow struct {
	Number     string                  `json:"t1"`
	ClipID     string                  `json:"clip_id"`
	VideoID    string                  `json:"video_id"`
	Intact     string                  `json:"isIntact"`
	VIP        string                  `json:"isvip"`
	Type       string                  `json:"contentType"`
	Thumbnails []struct{ Font string } `json:"corner"`
}

func readEpisodes(rows []episodeRow, clip string) ([]catalog.Episode, error) {
	var episodes []catalog.Episode
	seen := map[int]bool{}
	for _, row := range rows {
		n, err := strconv.Atoi(row.Number)
		if err != nil || n < 1 || row.ClipID != clip || row.Intact != "1" || row.Type != "0" || !numericID.MatchString(row.VideoID) {
			continue
		}
		if seen[n] {
			return nil, fmt.Errorf("duplicate Mango full episode %d", n)
		}
		seen[n] = true
		access := ""
		if row.VIP == "1" {
			access = "会员"
		}
		for _, corner := range row.Thumbnails {
			if strings.TrimSpace(corner.Font) == "SVIP" {
				access = "SVIP"
			}
		}
		// The list's ts field is a media asset timestamp, not an air date.
		episodes = append(episodes, catalog.Episode{Number: n, Access: access})
	}
	if len(episodes) == 0 {
		return nil, fmt.Errorf("Mango full episodes not found")
	}
	return episodes, nil
}
