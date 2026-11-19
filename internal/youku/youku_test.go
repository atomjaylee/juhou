package youku

import (
	"strings"
	"testing"
)

func TestParseUpcoming(t *testing.T) {
	html := `<script>window.__INITIAL_DATA__ = {"ad":undefined,"modules":[{"title":"其他","itemList":[{}]},{"title":"即将上线","moduleIndex":2,"itemList":[{"title":"样本剧","subtitle":"明天12:00上线","img":"http://m.ykimg.com/example","reserve":{"id":"reserve42"},"action_type":"JUMP_TO_SHOW","action_value":"show42"}]}]}</script>`
	items, err := Parse(strings.NewReader(html))
	if err != nil || len(items) != 1 {
		t.Fatalf("items=%+v, err=%v", items, err)
	}
	got := items[0]
	if got.ID != "reserve42" || got.Poster != "https://m.ykimg.com/example" || got.Page != "https://v.youku.com/video?s=show42" || got.Date != "" || got.RawDate != "明天12:00上线" {
		t.Fatalf("unexpected item: %+v", got)
	}
	if _, err := Parse(strings.NewReader(strings.Replace(html, "即将上线", "其他", 1))); err == nil {
		t.Fatal("accepted missing module")
	}
}
