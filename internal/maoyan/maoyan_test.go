package maoyan

import (
	"strings"
	"testing"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
)

func TestParseOnlyCurrentTheatricalScreenings(t *testing.T) {
	now := time.Date(2026, 11, 19, 17, 0, 0, 0, catalog.Beijing)
	feed := `{"movieList":[
		{"id":1,"nm":"正在公映","rt":"2026-11-18","showInfo":"今天12家影院放映27场","showst":3,"globalReleased":true,"showStateButton":{"content":"购票"}},
		{"id":2,"nm":"仅点映","rt":"2026-11-18","showInfo":"今天12家影院放映27场","showst":3,"globalReleased":true,"showStateButton":{"content":"购票","onlyPreShow":true}},
		{"id":3,"nm":"预售","rt":"2026-11-20","showInfo":"2026-11-20 本周五上映","showst":4,"globalReleased":false,"showStateButton":{"content":"预售"}},
		{"id":4,"nm":"未来日期冲突","rt":"2026-11-20","showInfo":"今天1家影院放映1场","showst":3,"globalReleased":true,"showStateButton":{"content":"购票"}},
		{"id":5,"nm":"没有当日排片","rt":"2026-11-18","showInfo":"暂时没有今日场次","showst":3,"globalReleased":true,"showStateButton":{"content":"购票"}}
	]}`
	items, err := Parse(strings.NewReader(feed), now)
	if err != nil || len(items) != 1 || items[0].Title != "正在公映" || items[0].ScreeningDay != "2026-11-19" || items[0].Page != "https://m.maoyan.com/movie/1" {
		t.Fatalf("unexpected showings: %+v (%v)", items, err)
	}
	if _, err := Parse(strings.NewReader(`{"movieList":[]}`), now); err == nil {
		t.Fatal("invalid empty source was accepted")
	}
}
