package catalog

import "time"

// EpisodeDetails reuses only validated full episodes with the same video
// identity. Recent episode numbers are fetched every time, and older data
// gets revalidated within a day.
func EpisodeDetails(previous []Episode) map[int]Episode {
	cached := make(map[int]Episode, len(previous))
	for _, ep := range previous {
		if !ep.Archived && !ep.Observed && ep.Day != "" && ep.VideoKey != "" && ep.CheckedAt > 0 {
			cached[ep.Number] = ep
		}
	}
	return cached
}

func ReuseEpisode(ep Episode, key string, number, latest int, now time.Time) bool {
	return number < latest-1 && ep.Number == number && ep.VideoKey == key && ep.CheckedAt <= now.Unix() && now.Unix()-ep.CheckedAt < int64((24*time.Hour)/time.Second)
}
