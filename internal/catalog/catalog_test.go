package catalog

import (
	"slices"
	"testing"
	"time"
)

func TestCastNamesPrefersLocalizedTMDBNamesAndDeduplicates(t *testing.T) {
	tmdb := Item{ID: "tv/100/1", TMDBID: 100, Cast: []string{"郭京飞", "郭京飞", "张晨光", "張晨光", "", "Jane Example", "郭京飞", "Guo Jingfei"}}
	if got := tmdb.CastNames(); !slices.Equal(got, []string{"郭京飞", "张晨光", "Jane Example"}) {
		t.Errorf("TMDB cast names = %v", got)
	}
	platform := Item{ID: "platform-archive", Cast: []string{"  张晨光 ", "", "宋茜", "张晨光"}}
	if got := platform.CastNames(); !slices.Equal(got, []string{"张晨光", "宋茜"}) {
		t.Errorf("platform cast names = %v", got)
	}
}

func TestTimelineDatePreservesPrecisionAndYearBoundary(t *testing.T) {
	ref := time.Date(2026, 12, 31, 20, 0, 0, 0, Beijing)
	for _, c := range []struct {
		input, date, display string
		minute               int
	}{
		{"1月1日9:05开播", "2027-01-01", "1月1日", 9*60 + 5},
		{"2026年1月1日", "2026-01-01", "2026年1月1日", 24 * 60},
		{"12月31日", "2026-12-31", "12月31日", 24 * 60},
		{"2028年2月29日 00:00", "2028-02-29", "2028年2月29日", 0},
	} {
		day, label, minute := TimelineDate(c.input, ref)
		if day.Format(time.DateOnly) != c.date || day.Location() != Beijing || label != c.display || minute != c.minute {
			t.Errorf("%q: %s %q %d", c.input, day, label, minute)
		}
	}
	for _, input := range []string{"2027年2月29日", "11月31日", "12月1日24:00", "明天19:00", "敬请期待"} {
		if d, _, _ := TimelineDate(input, ref); !d.IsZero() || DateLabel(input) != "" {
			t.Errorf("accepted invalid schedule %q", input)
		}
	}
}

func TestEpisodeDetailsOnlyReusesCurrentMatchingOlderVideo(t *testing.T) {
	now := time.Date(2026, 11, 20, 10, 0, 0, 0, Beijing)
	old := Episode{Number: 1, Day: "2026-11-19", VideoKey: "valid", CheckedAt: now.Add(-time.Hour).Unix()}
	cache := EpisodeDetails([]Episode{old, {Number: 2, Day: old.Day, VideoKey: "archived", CheckedAt: old.CheckedAt, Archived: true}, {Number: 3, Day: old.Day, VideoKey: "estimated", CheckedAt: old.CheckedAt, Observed: true}})
	if len(cache) != 1 || !ReuseEpisode(cache[1], "valid", 1, 8, now) || ReuseEpisode(old, "new-cut", 1, 8, now) || ReuseEpisode(old, "valid", 1, 2, now) || ReuseEpisode(old, "valid", 1, 8, now.Add(24*time.Hour)) {
		t.Fatalf("wrong cache eligibility: %+v", cache)
	}
}
