package youku

import (
	"strings"
	"testing"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
)

func TestParseUpcoming(t *testing.T) {
	html := `<script>window.__INITIAL_DATA__ = {"ad":undefined,"modules":[{"title":"其他","itemList":[{}]},{"title":"即将上线","moduleIndex":2,"itemList":[{"title":"样本剧","subtitle":"明天12:00上线","img":"http://m.ykimg.com/example","reserve":{"id":"reserve42"},"action_type":"JUMP_TO_SHOW","action_value":"show42"}]}]}</script>`
	items, err := Parse(strings.NewReader(html), false, time.Now())
	if err != nil || len(items) != 1 {
		t.Fatalf("items=%+v, err=%v", items, err)
	}
	got := items[0]
	if got.ID != "reserve42" || got.Poster != "https://m.ykimg.com/example" || got.Page != "https://v.youku.com/video?s=show42" || got.Date != "" || got.RawDate != "明天12:00上线" {
		t.Fatalf("unexpected item: %+v", got)
	}
	if _, err := Parse(strings.NewReader(strings.Replace(html, "即将上线", "其他", 1)), false, time.Now()); err == nil {
		t.Fatal("accepted missing module")
	}
	for _, metadata := range []string{`"shortShow":true,`, `"tags":[{"text":{"title":"漫剧"}}],`} {
		marked := strings.Replace(html, `"title":"样本剧"`, metadata+`"title":"样本剧"`, 1)
		items, err := Parse(strings.NewReader(marked), false, time.Now())
		if err != nil || len(items) != 1 || !items[0].ExcludedDrama {
			t.Fatalf("format flag not retained: %+v %v", items, err)
		}
	}
	movieHTML := strings.Replace(strings.Replace(html, "即将上线", "新片·即将上线", 1), `"moduleIndex":2`, `"moduleIndex":2.1`, 1)
	movies, err := Parse(strings.NewReader(movieHTML), true, time.Now())
	if err != nil || len(movies) != 1 || !movies[0].Movie {
		t.Fatalf("movie listing: %+v %v", movies, err)
	}
}

func TestRelativeDateRequiresFreshSourceTime(t *testing.T) {
	now := time.Date(2026, 12, 31, 18, 0, 0, 0, catalog.Beijing)
	if got := dateLabel("明天10:00上线", now.Add(-time.Hour).UnixMilli(), now); got != "2027年1月1日 10:00" {
		t.Fatalf("fresh source date = %q", got)
	}
	if got := dateLabel("明天10:00上线", now.Add(-24*time.Hour).UnixMilli(), now); got != "" {
		t.Fatalf("stale source date = %q", got)
	}
}
