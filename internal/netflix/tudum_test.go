package netflix

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestTudumRequiresUSAndOfficialDate(t *testing.T) {
	const html = `<filterable-item date="2026-11-20T02:00:00Z" is-movie="true" is-show="false"><video-recommendation videoid="1"></video-recommendation></filterable-item>` +
		`<filterable-item date="2026-11-21T08:00:00Z" is-movie="false" is-show="true"><video-recommendation videoid="2"></video-recommendation></filterable-item>` +
		`<filterable-item date="2026-11-20T08:00:00Z" is-movie="true" is-show="false"><video-recommendation videoid="2"></video-recommendation></filterable-item>`
	e := map[string]any{"html": html, "embeddedVideos": []map[string]any{
		{"video": map[string]any{"__typename": "Movie", "videoId": 1, "title": "电影样本", "isAvailable": true, "isPlayable": true, "availabilityStartTime": "2026-11-20T02:00:00Z", `artwork({"params":{"artworkType":"BOXSHOT"}})`: map[string]string{"url": "https://example.com/image.jpg"}}},
		{"video": map[string]any{"__typename": "Show", "videoId": 2, "title": "剧集样本", "isAvailable": true, "isPlayable": true, "availabilityStartTime": "2026-11-13T08:00:00Z"}},
	}}
	data, err := json.Marshal(map[string]any{"data": map[string]any{"PulseHtmlRichTextEntity:article": e}})
	if err != nil {
		t.Fatal(err)
	}
	argument, err := json.Marshal(string(data))
	if err != nil {
		t.Fatal(err)
	}
	page := `<script>netflix.reactContext = {"models":{"tudumLocale":{"data":{"language":"en","preferredLanguages":["en"],"countryCode":"US"}}}};</script><script>netflix.reactContext.models.graphql = JSON.parse(` + string(argument) + `);</script>`
	now := time.Date(2026, 11, 20, 8, 0, 0, 0, time.UTC)
	items, err := parse(strings.NewReader(page), now)
	if err != nil || len(items) != 2 || !items[0].Item.Movie || items[0].Item.Region != "US" || items[0].Item.Date != "2026年11月19日" || items[0].Item.Poster != "" || items[0].Item.FilmAccess != "官方目录显示可看" || items[1].Item.Movie || items[1].Item.FilmAccess != "" {
		t.Fatalf("incorrect date, region, media kind or playback: %+v / %v", items, err)
	}
	if _, err := parse(strings.NewReader(strings.Replace(page, `"countryCode":"US"`, `"countryCode":"CA"`, 1)), now); err == nil {
		t.Fatal("accepted a non-US catalog")
	}
}
