package youku

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
	"golang.org/x/net/html"
)

func DramaEpisodes(ctx context.Context, client *http.Client, showID, title, watchURL, poster string, previous []catalog.Episode, now time.Time) ([]catalog.Item, error) {
	body, err := readWatchPage(ctx, client, watchURL)
	if err != nil {
		return nil, err
	}
	// The embedded anthology distinguishes 正片 from 预告 and identifies the show
	// by platform ID. Limit the detail reads to the most recent twelve episodes.
	pattern := regexp.MustCompile(`"title":"` + regexp.QuoteMeta(title) + ` 第(\d{1,3})集","type":\d+,"mark":\{[^{}]*"text":"([^"\n]*)"[^{}]*\},"img":"[^"\n]*","stage":\d+,"summaryType":"STAGE","rank":\d+,"episodeInfo":\{[^{}]*"isZp":true[^{}]*\},"videoType":"正片","action":\{"type":"JUMP_TO_VIDEO","value":"([A-Za-z0-9_=-]+)"[^{}]*"extra":\{"showId":"` + regexp.QuoteMeta(showID) + `"`)
	matches := pattern.FindAllStringSubmatch(body, 101)
	if len(matches) == 0 || len(matches) > 100 {
		return nil, fmt.Errorf("invalid Youku full episode list")
	}
	item := catalog.Item{ID: showID, Title: title, Page: watchURL, Poster: poster}
	maxNumber := 0
	for _, m := range matches {
		n, _ := strconv.Atoi(m[1])
		maxNumber = max(maxNumber, n)
	}
	seen := map[int]bool{}
	cache := catalog.EpisodeDetails(previous)
	for _, m := range matches {
		n, _ := strconv.Atoi(m[1])
		if n < max(1, maxNumber-11) || seen[n] {
			continue
		}
		seen[n] = true
		var access string
		switch m[2] {
		case "VIP":
			access = "会员"
		case "SVIP":
			access = "SVIP"
		case "":
		default:
			access = "付费条件见平台"
		}
		if cached := cache[n]; catalog.ReuseEpisode(cached, m[3], n, maxNumber, now) {
			cached.Access = access
			item.Episodes = append(item.Episodes, cached)
			continue
		}
		page, err := readWatchPage(ctx, client, "https://v.youku.com/v_show/id_"+m[3]+".html")
		if err != nil {
			return nil, err
		}
		if day, ok := publishedEpisode(page, title, n); ok {
			item.Episodes = append(item.Episodes, catalog.Episode{Number: n, Access: access, Day: day, VideoKey: m[3], CheckedAt: now.Unix()})
		}
	}
	if len(item.Episodes) == 0 {
		return nil, fmt.Errorf("Youku full episode publication dates not found")
	}
	return []catalog.Item{item}, nil
}

func publishedEpisode(body, series string, number int) (string, bool) {
	z := html.NewTokenizer(strings.NewReader(body))
	var title, kind, published string
	for token := z.Next(); token != html.ErrorToken; token = z.Next() {
		if token != html.StartTagToken && token != html.SelfClosingTagToken {
			continue
		}
		t := z.Token()
		if t.Data == "body" {
			break
		}
		if t.Data != "meta" {
			continue
		}
		var key, content string
		for _, a := range t.Attr {
			switch a.Key {
			case "property":
				key = a.Val
			case "content":
				content = a.Val
			}
		}
		switch key {
		case "og:title":
			title = content
		case "og:type":
			kind = content
		case "video:release_date":
			published = content
		}
	}
	label := fmt.Sprintf("%s 第%d集", series, number)
	if kind != "video.episode" || (title != label && !strings.HasPrefix(title, label+" ")) {
		return "", false
	}
	d, err := time.Parse(time.DateTime, published)
	if err != nil {
		return "", false
	}
	return d.Format(time.DateOnly), true
}

func readWatchPage(ctx context.Context, client *http.Client, pageURL string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pageURL, nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("Youku episode HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil {
		return "", err
	}
	if len(body) > maxResponse {
		return "", fmt.Errorf("Youku episode page too large")
	}
	return string(body), nil
}
