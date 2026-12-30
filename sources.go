package main

import (
	"context"
	"database/sql"
	"log"
	"net/http"
	"os"
	"slices"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
	"github.com/atomjaylee/juhou/internal/iqiyi"
	"github.com/atomjaylee/juhou/internal/jobs"
	"github.com/atomjaylee/juhou/internal/mango"
	"github.com/atomjaylee/juhou/internal/maoyan"
	"github.com/atomjaylee/juhou/internal/netflix"
	"github.com/atomjaylee/juhou/internal/tencent"
	"github.com/atomjaylee/juhou/internal/tmdb"
	"github.com/atomjaylee/juhou/internal/youku"
)

const refreshInterval = 30 * time.Minute
const defaultTimeout = 35 * time.Second

type fetchInput struct {
	client   *http.Client
	artwork  *tmdb.Client
	now      time.Time
	previous []catalog.Item
}

type source struct {
	id, name, url                            string
	drama, movies                            bool
	interval, timeout                        time.Duration
	optional, allowEmpty, enrich, needsToken bool
	skipReadiness                            bool
	enabled                                  func() bool
	usePrevious                              bool
	fetch                                    func(context.Context, fetchInput) ([]catalog.Item, error)
	merge                                    func([]catalog.Item, snapshot, time.Time, *catalog.PartialError) []catalog.Item
}

type simpleFetch func(context.Context, *http.Client, time.Time) ([]catalog.Item, error)

func platform(id, name, url string, drama, movies bool, fetch simpleFetch) source {
	s := source{id: id, name: name, url: url, drama: drama, movies: movies, interval: refreshInterval, timeout: defaultTimeout, optional: true, enrich: movies,
		fetch: func(ctx context.Context, in fetchInput) ([]catalog.Item, error) {
			return fetch(ctx, in.client, in.now)
		}}
	if movies {
		s.merge = func(items []catalog.Item, prior snapshot, now time.Time, _ *catalog.PartialError) []catalog.Item {
			return rememberMovieSchedules(items, prior, now)
		}
	}
	return s
}

var sources = []source{
	platform("iqiyi", "爱奇艺", iqiyi.Source, true, true, func(ctx context.Context, c *http.Client, _ time.Time) ([]catalog.Item, error) {
		return iqiyi.Fetch(ctx, c)
	}),
	platform("youku", "优酷", youku.Source, true, false, func(ctx context.Context, c *http.Client, now time.Time) ([]catalog.Item, error) {
		return youku.Fetch(ctx, c, youku.Source, now)
	}),
	platform("tencent", "腾讯视频", tencent.Source, true, false, func(ctx context.Context, c *http.Client, _ time.Time) ([]catalog.Item, error) {
		return tencent.Fetch(ctx, c)
	}),
	platform("mango", "芒果TV", mango.Source, true, true, func(ctx context.Context, c *http.Client, _ time.Time) ([]catalog.Item, error) {
		return mango.Fetch(ctx, c)
	}),
	platform("youku-movie", "优酷", youku.MovieSource, false, true, func(ctx context.Context, c *http.Client, now time.Time) ([]catalog.Item, error) {
		return youku.Fetch(ctx, c, youku.MovieSource, now)
	}),
}

func episodeFeed(id, name, url string, fetch simpleFetch) source {
	s := platform(id+"-episodes", name, url, false, false, fetch)
	s.merge = mergeEpisodes
	if fetch == nil {
		s.usePrevious = true
		s.fetch = func(ctx context.Context, in fetchInput) ([]catalog.Item, error) {
			return fetchCachedEpisodes(ctx, in.client, id, in.previous, in.now)
		}
	}
	return s
}

var updateSource = episodeFeed("tencent", "腾讯视频", tencentEpisodesURL, fetchEpisodes)
var iqiyiUpdateSource = episodeFeed("iqiyi", "爱奇艺", iqiyiEpisodesURL, nil)
var episodeSources = []source{updateSource, iqiyiUpdateSource,
	episodeFeed("mango", "芒果TV", mangoEpisodesURL, fetchMangoEpisodes),
	episodeFeed("youku", "优酷", youkuEpisodesURL, nil),
}

func mergeEpisodes(items []catalog.Item, prior snapshot, now time.Time, partial *catalog.PartialError) []catalog.Item {
	recordEpisodeDays(items, prior, now)
	if partial != nil {
		for _, item := range prior.Items {
			if slices.Contains(partial.FailedKeys, item.ID) {
				item.EvidenceStale = true
				items = append(items, item)
			}
		}
	}
	return items
}

func tmdbSchedule(id, name, url string, fetch func(*tmdb.Client, context.Context, time.Time) ([]catalog.Item, error)) source {
	return source{id: id, name: name, url: url, interval: 2 * time.Hour, timeout: 2 * time.Minute, needsToken: true, allowEmpty: true,
		fetch: func(ctx context.Context, in fetchInput) ([]catalog.Item, error) {
			return fetch(in.artwork, ctx, in.now)
		},
		merge: func(items []catalog.Item, prior snapshot, _ time.Time, partial *catalog.PartialError) []catalog.Item {
			if partial != nil {
				for _, item := range prior.Items {
					if slices.Contains(partial.FailedIDs, item.TMDBID) {
						items = append(items, item)
					}
				}
			}
			return items
		}}
}

var calendarSource = tmdbSchedule("tmdb-calendar", "TMDB 排期", tmdb.CalendarSource, (*tmdb.Client).Calendar)
var overseasCalendarSource = tmdbSchedule("tmdb-overseas", "TMDB 海外剧排期", tmdb.CalendarSource, (*tmdb.Client).OverseasCalendar)
var overseasDigitalSource = tmdbSchedule("tmdb-digital-overseas", "TMDB 海外数字发行", tmdb.DigitalSource, (*tmdb.Client).OverseasDigitalMovies)
var theaterSource = source{id: "maoyan", name: "猫眼", url: maoyan.Source, interval: refreshInterval, timeout: defaultTimeout, allowEmpty: true, enrich: true,
	fetch: func(ctx context.Context, in fetchInput) ([]catalog.Item, error) {
		return maoyan.Fetch(ctx, in.client, in.now)
	},
}
var digitalSource = source{id: "tmdb-digital", name: "TMDB 数字发行", url: tmdb.DigitalSource, interval: 2 * time.Hour, timeout: 2 * time.Minute, allowEmpty: true, needsToken: true,
	fetch: func(ctx context.Context, in fetchInput) ([]catalog.Item, error) {
		items, err := in.artwork.DigitalMovies(ctx, in.now)
		if err != nil {
			return nil, err
		}
		return verifyDigitalMovies(ctx, in.client, items, in.now)
	},
	merge: func(items []catalog.Item, prior snapshot, now time.Time, _ *catalog.PartialError) []catalog.Item {
		return retainVerifiedMovies(items, prior, now)
	},
}
var trendingMovieSource = source{id: "tmdb-trending-movies", skipReadiness: true, name: "TMDB 本周热门电影", url: tmdb.DigitalSource, interval: 6 * time.Hour, timeout: defaultTimeout, allowEmpty: true, needsToken: true,
	fetch: func(ctx context.Context, in fetchInput) ([]catalog.Item, error) {
		return in.artwork.TrendingMovies(ctx)
	},
}
var netflixSource = source{id: "netflix-us", name: "Netflix 美区", url: netflix.Source, interval: 2 * time.Hour, timeout: 2 * time.Minute, allowEmpty: true,
	enabled: func() bool { return os.Getenv("ENABLE_NETFLIX_TUDUM") == "1" },
	fetch: func(ctx context.Context, in fetchInput) ([]catalog.Item, error) {
		return fetchNetflix(ctx, in.client, in.artwork, in.now)
	},
	merge: func(items []catalog.Item, prior snapshot, now time.Time, partial *catalog.PartialError) []catalog.Item {
		var failed []string
		if partial != nil {
			failed = partial.FailedKeys
		}
		return rememberNetflixMonth(items, prior, now, failed)
	},
}

// The first feed on each page is required for readiness.
func pageSources(name string) []source {
	var feeds []source
	switch name {
	case "drama":
		feeds = append([]source{calendarSource, overseasCalendarSource}, episodeSources...)
	case "theater":
		return []source{theaterSource}
	case "streaming":
		feeds = []source{digitalSource, overseasDigitalSource, trendingMovieSource, netflixSource}
	default:
		return nil
	}
	for _, src := range sources {
		if (name == "drama" && src.drama) || (name == "streaming" && src.movies) {
			feeds = append(feeds, src)
		}
	}
	return feeds
}

func allSources() []source {
	return slices.Concat(sources, episodeSources, []source{theaterSource, netflixSource, calendarSource, overseasCalendarSource, digitalSource, overseasDigitalSource, trendingMovieSource})
}

func nextRefresh(ctx context.Context, db *sql.DB, src source, now time.Time) time.Time {
	var last string
	err := db.QueryRowContext(ctx, "SELECT last_success FROM source_snapshot WHERE id=? AND failed=0 AND last_success IS NOT NULL", src.id).Scan(&last)
	if err != nil {
		return now
	}
	t, err := time.Parse(time.RFC3339, last)
	if err != nil || t.After(now) || !t.Add(src.interval).After(now) {
		return now
	}
	return t.Add(src.interval)
}

func startFeeds(ctx context.Context, background *jobs.Group, db *sql.DB, artwork *tmdb.Client) refreshTasks {
	client := &http.Client{Timeout: 15 * time.Second}
	active := make(chan struct{}, 2)
	tasks := refreshTasks{}
	for _, src := range allSources() {
		task := newRefreshTask(nextRefresh(ctx, db, src, time.Now()))
		task.name, task.optional, task.interval, task.enabled = src.name, src.optional, src.interval, src.enabled
		if src.needsToken {
			task.enabled = artwork.HasToken
		}
		tasks[src.id] = task
		background.Go(src.id, func(ctx context.Context) {
			task.run(ctx, func(ctx context.Context) error {
				err := refresh(ctx, db, src, func(ctx context.Context) ([]catalog.Item, error) {
					select {
					case active <- struct{}{}:
						defer func() { <-active }()
					case <-ctx.Done():
						return nil, ctx.Err()
					}
					return src.load(ctx, db, client, artwork)
				}, time.Now)
				if err != nil && ctx.Err() == nil {
					log.Printf("refresh %s: %v", src.id, err)
				}
				return err
			})
		})
	}
	return tasks
}

func (src source) load(ctx context.Context, db *sql.DB, client *http.Client, artwork *tmdb.Client) ([]catalog.Item, error) {
	fetchCtx, cancel := context.WithTimeout(ctx, src.timeout)
	defer cancel()
	now := time.Now()
	var prior snapshot
	if src.usePrevious {
		var err error
		prior, err = readSnapshot(fetchCtx, db, src, now)
		if err != nil {
			return nil, err
		}
	}
	items, err := src.fetch(fetchCtx, fetchInput{client, artwork, now, prior.Items})
	if err == nil && src.enrich {
		artCtx, stop := context.WithTimeout(ctx, 5*time.Second)
		defer stop()
		artwork.Enrich(artCtx, src.id, items, time.Now())
	}
	return items, err
}
