package main

import (
	"testing"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
)

func TestTimelineGroupsAndSeparatesMovies(t *testing.T) {
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, catalog.Beijing)
	snaps := []snapshot{{Items: []catalog.Item{
		{Title: "跨年新剧", Date: "1月1日"},
		{Title: "未定剧集"},
		{Title: "电影样本", Movie: true, Date: "12月31日"},
		{Title: "晚场", Date: "12月31日 20:00"},
	}}, {Items: []catalog.Item{
		{Title: "同日早场", Date: "2026年12月31日 9:00"},
		{Title: "同日没时分", Date: "12月31日"},
	}}}
	dramas := buildView(snaps, false, now)
	if len(dramas.Dated) != 2 || len(dramas.Waiting) != 1 || dramas.Waiting[0].Title != "未定剧集" {
		t.Fatalf("unexpected drama groups: %+v", dramas)
	}
	first := dramas.Dated[0]
	if first.Label != "2026年12月31日" || len(first.Cards) != 3 || first.Cards[0].Title != "同日早场" || first.Cards[1].Title != "晚场" || dramas.Dated[1].Label != "1月1日" {
		t.Fatalf("wrong order across the year boundary: %+v", dramas.Dated)
	}
	movies := buildView(snaps, true, now)
	if len(movies.Dated) != 1 || len(movies.Dated[0].Cards) != 1 || movies.Dated[0].Cards[0].Title != "电影样本" || len(movies.Waiting) != 0 || len(movies.Sources) != 1 {
		t.Fatalf("unexpected movie groups: %+v", movies)
	}
}
