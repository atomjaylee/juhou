package youku

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
)

type watchTransport func(*http.Request) (*http.Response, error)

func (f watchTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDramaEpisodesReusesDateButReadsCurrentAccess(t *testing.T) {
	now := time.Date(2026, 11, 20, 10, 0, 0, 0, catalog.Beijing)
	var details []string
	client := &http.Client{Transport: watchTransport(func(r *http.Request) (*http.Response, error) {
		var body string
		if r.URL.Path == "/series" {
			for i := 1; i <= 4; i++ {
				body += fmt.Sprintf(`{"title":"样本剧 第%d集","type":10013,"mark":{"text":"VIP"},"img":"", "stage":%d,"summaryType":"STAGE","rank":%d,"episodeInfo":{"isZp":true},"videoType":"正片","action":{"type":"JUMP_TO_VIDEO","value":"video%d","extra":{"showId":"show1"}}}`, i, i, i, i)
			}
			body = strings.ReplaceAll(body, `, "stage"`, `,"stage"`)
		} else {
			n := r.URL.Path[len(r.URL.Path)-6 : len(r.URL.Path)-5]
			if _, err := strconv.Atoi(n); err != nil {
				t.Fatalf("bad URL %s", r.URL)
			}
			details = append(details, n)
			body = fmt.Sprintf(`<head><meta property="og:title" content="样本剧 第%s集"><meta property="og:type" content="video.episode"><meta property="video:release_date" content="2026-11-18 12:00:00"></head><body>`, n)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	items, err := DramaEpisodes(context.Background(), client, "show1", "样本剧", "https://v.youku.com/series", "", nil, now)
	if err != nil || len(items) != 1 || len(items[0].Episodes) != 4 || len(details) != 4 {
		t.Fatalf("cold results %v: %v", details, err)
	}
	prior := items[0].Episodes
	prior[0].Access = ""
	details = nil
	items, err = DramaEpisodes(context.Background(), client, "show1", "样本剧", "https://v.youku.com/series", "", prior, now.Add(time.Minute))
	if err != nil || len(items) != 1 || len(items[0].Episodes) != 4 || items[0].Episodes[0].Access != "会员" || strings.Join(details, ",") != "3,4" {
		t.Fatalf("warm results %v: %v", details, err)
	}
}
