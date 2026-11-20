package iqiyi

import (
	"strings"
	"testing"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
)

func TestRelativePremiereRejectsStalePage(t *testing.T) {
	now := time.Date(2026, 11, 20, 10, 0, 0, 0, catalog.Beijing)
	if got := relativePremiere("今日19:30上线", now.Add(-time.Minute), now, now); got != "2026年11月20日 19:30" {
		t.Fatalf("fresh schedule date = %q", got)
	}
	midnight := time.Date(2026, 11, 20, 0, 5, 0, 0, catalog.Beijing)
	if got := relativePremiere("今日19:30上线", midnight.Add(-10*time.Minute), midnight, midnight); got != "" {
		t.Fatalf("converted a relative date from yesterday: %q", got)
	}
}

// Minimal fixture preserving the Nuxt wrapper and fields observed on newOnlinePCW.
const sample = `<script>window.__NUXT__=(function(a,b,c,d){return {layout:"default",data:[{allVideos:[
{name:"四渡",cid:1,isOnline:b,id:4879274042147200,publishText:"11月20日上线"},
{name:"待播样本",cid:a,isOnline:b,id:8536348139153801,publishText:c,pageUrl:"\u002F\u002Fwww.iqiyi.com\u002Fa_test.html",thumbnail:"//pic3.iqiyipic.com/a_141_188.jpg",star:[{name:"甲"}]},
{name:"未定样本",cid:a,isOnline:false,id:12,publishText:d,thumbnail:"https://example.com/a.jpg"},
{name:"已播样本",cid:a,isOnline:true,id:13,publishText:c},
{name:"已播电影",cid:1,isOnline:true,id:14,publishText:c}
]}]}}(2,false,"11月23日上线","明天12:00"));</script>`

func TestParse(t *testing.T) {
	items, err := Parse(strings.NewReader(sample))
	if err != nil || len(items) != 3 {
		t.Fatalf("items=%+v, err=%v", items, err)
	}
	if got := items[0]; !got.Movie || got.Title != "四渡" || got.Date != "11月20日" {
		t.Fatalf("unexpected movie: %+v", got)
	}
	if got := items[1]; got.Movie || got.ID != "8536348139153801" || got.Date != "11月23日" || got.Page != "https://www.iqiyi.com/a_test.html" || got.Poster != "https://pic3.iqiyipic.com/a_480_640.jpg" || got.Fallback != "https://pic3.iqiyipic.com/a_141_188.jpg" {
		t.Fatalf("unexpected dated item: %+v", got)
	}
	if got := items[2]; got.Date != "" || got.RawDate != "明天12:00" || got.Poster != "" {
		t.Fatalf("unexpected pending item: %+v", got)
	}
}

func TestRejectChangedOrEmptyPayload(t *testing.T) {
	for _, html := range []string{
		`<html>访问受限</html>`,
		strings.Replace(sample, "allVideos", "newList", 1),
		strings.Replace(strings.ReplaceAll(sample, "cid:1", "cid:3"), `}(2,false,`, `}(3,false,`, 1),
		strings.Replace(sample, `}(2,false,`, `}(getChannel(),false,`, 1),
	} {
		if _, err := Parse(strings.NewReader(html)); err == nil {
			t.Fatal("accepted an invalid or empty snapshot")
		}
	}
}

func TestDateLabel(t *testing.T) {
	for input, want := range map[string]string{
		"2027年1月4日20:00上线": "2027年1月4日 20:00",
		"2月30日上线":          "", "2027年2月29日上线": "", "2月29日上线": "2月29日",
		"12月1日24:00上线": "", "敬请期待": "", "明天12:00": "",
	} {
		if got := catalog.DateLabel(input); got != want {
			t.Errorf("dateLabel(%q) = %q, want %q", input, got, want)
		}
	}
}
