package youku

import (
	"strings"
	"testing"
)

func TestPublishedEpisodeRequiresMatchingEpisodeMetadata(t *testing.T) {
	const body = `<html><head><meta property="og:title" content="谷雨 第26集 正片标题"><meta property="og:type" content="video.episode"><meta property="video:release_date" content="2026-11-16 17:59:58"></head><body></body></html>`
	if date, ok := publishedEpisode(body, "谷雨", 26); !ok || date != "2026-11-16" {
		t.Fatalf("date=%q, ok=%v", date, ok)
	}
	for _, value := range []string{strings.Replace(body, "video.episode", "video.other", 1), strings.Replace(body, "第26集", "第27集", 1), strings.Replace(body, "2026-11-16 17:59:58", "今天", 1)} {
		if d, ok := publishedEpisode(value, "谷雨", 26); ok || d != "" {
			t.Fatalf("invalid episode metadata accepted: %q", d)
		}
	}
}
