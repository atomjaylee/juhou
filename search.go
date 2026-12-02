package main

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
)

type searchResult struct {
	Key            string `json:"key"`
	Kind           string `json:"kind"`
	TMDBID         int64  `json:"tmdb_id,omitempty"`
	Title          string `json:"title"`
	Thumb          string `json:"thumb"`
	Poster         string `json:"poster"`
	Region         string `json:"region"`
	Platforms      string `json:"platforms"`
	Season         int    `json:"season,omitempty"`
	Episodes       string `json:"episodes,omitempty"`
	TotalEp        int    `json:"total_ep,omitempty"`
	ReleaseNote    string `json:"release_note,omitempty"`
	Rating         string `json:"rating,omitempty"`
	Year           string `json:"year,omitempty"`
	Genres         string `json:"genres,omitempty"`
	Overview       string `json:"overview,omitempty"`
	Page           string `json:"page,omitempty"`
	TMDB           string `json:"tmdb,omitempty"`
	Info           string `json:"info,omitempty"`
	Date           string `json:"date,omitempty"`
	State          string `json:"state,omitempty"`
	Schedule       string `json:"schedule,omitempty"`
	SeasonDetail   string `json:"season_detail,omitempty"`
	Followed       bool   `json:"followed,omitempty"`
	WatchedEp      int    `json:"watched_ep,omitempty"`
	AiredMax       int    `json:"aired_max,omitempty"`
	NextLabel      string `json:"next_label,omitempty"`
	NextDay        string `json:"next_day,omitempty"`
	Bucket         string `json:"bucket,omitempty"`
	MPSubscribed   bool   `json:"mp_subscribed,omitempty"`
	MPSubID        int    `json:"mp_sub_id,omitempty"`
	MPState        string `json:"mp_state,omitempty"`
	MPTotalEp      int    `json:"mp_total_ep,omitempty"`
	MPLackEp       int    `json:"mp_lack_ep,omitempty"`
	MPDownloadedEp int    `json:"mp_downloaded_ep,omitempty"`
	MPAiredLack    int    `json:"mp_aired_lack,omitempty"`
	MPBestVersion  bool   `json:"mp_best_version,omitempty"`
	MPQuality      string `json:"mp_quality,omitempty"`
	DoubanTotalEp  int    `json:"douban_total_ep,omitempty"`
	EmbyConfigured bool   `json:"emby_configured,omitempty"`
	EmbyInLibrary  bool   `json:"emby_in_library,omitempty"`
	EmbyEpCount    int    `json:"emby_ep_count,omitempty"`
	EmbyAiredLack  int    `json:"emby_aired_lack,omitempty"`
	EmbyRemaining  int    `json:"emby_remaining,omitempty"`
	EmbyResolution string `json:"emby_resolution,omitempty"`
	EmbyHasZhSub   bool   `json:"emby_has_zh_sub,omitempty"`
}

func cardToSearchResult(c card, bucket string, prefs userPrefs) searchResult {
	kind := "drama"
	if c.Movie {
		kind = "movie"
	}
	region := "国产剧"
	if c.Overseas {
		region = c.RegionLabel
	} else if c.Movie {
		region = c.Region
		if region == "" {
			region = "院线/数字"
		}
	}
	platforms := c.NetworkLabel
	if platforms == "" && len(c.Platforms) > 0 {
		names := make([]string, 0, len(c.Platforms))
		for _, p := range c.Platforms {
			if p.Name != "" {
				names = append(names, p.Name)
			}
		}
		platforms = strings.Join(names, " / ")
	}
	year := ""
	if c.Year > 0 {
		year = strconv.Itoa(c.Year)
	}
	page := c.Page
	if c.Movie && c.VerifiedPage != "" {
		page = c.VerifiedPage
	}
	info := c.ShowInfo
	if c.Movie && info == "" {
		if c.VerifiedPage != "" {
			info = "爱奇艺正片 · " + c.FilmAccess
		} else if c.Region == "OVERSEAS" {
			info = c.FilmAccess
		} else if c.Digital {
			info = "数字发行记录"
		}
	}
	badge := c.NextLabel(bucket)
	return searchResult{
		Key:            c.WorkKey,
		Kind:           kind,
		TMDBID:         c.TMDBID,
		Title:          c.Title,
		Thumb:          posterProxyURL(c.Poster, true),
		Poster:         posterProxyURL(c.Poster, false),
		Region:         region,
		Platforms:      platforms,
		Season:         c.Season,
		Episodes:       c.EpisodeRange,
		TotalEp:        c.TotalEpisodes,
		ReleaseNote:    c.ReleaseNote,
		Rating:         c.RatingText,
		Year:           year,
		Genres:         c.GenresText,
		Overview:       c.Overview,
		Page:           page,
		TMDB:           c.TMDBURL,
		Info:           info,
		Date:           c.Date,
		State:          c.UpdateState,
		Schedule:       c.ScheduleData,
		SeasonDetail:   c.SeasonDetailJSON,
		Followed:       prefs.Follows[c.WorkKey] || c.MPSubscribed,
		WatchedEp:      prefs.Watched[c.WorkKey],
		AiredMax:       c.AiredMaxEp,
		NextLabel:      badge,
		NextDay:        c.NextAirDay,
		Bucket:         bucket,
		MPSubscribed:   c.MPSubscribed,
		MPSubID:        c.MPSubID,
		MPState:        c.MPState,
		MPTotalEp:      c.MPTotalEp,
		MPLackEp:       c.MPLackEp,
		MPDownloadedEp: c.MPDownloadedEp,
		MPAiredLack:    c.MPAiredLack,
		MPBestVersion:  c.MPBestVersion,
		MPQuality:      c.MPQuality,
		DoubanTotalEp:  c.DoubanTotalEp,
		EmbyConfigured: c.EmbyConfigured,
		EmbyInLibrary:  c.EmbyInLibrary,
		EmbyEpCount:    c.EmbyEpCount,
		EmbyAiredLack:  c.EmbyAiredLack,
		EmbyRemaining:  c.EmbyRemaining,
		EmbyResolution: c.EmbyResolution,
		EmbyHasZhSub:   c.EmbyHasZhSub,
	}
}

func (c card) NextLabel(bucket string) string {
	switch bucket {
	case "today":
		if !c.Movie && c.EpisodeRange == "" {
			return "今日片单"
		}
		if c.EpisodeRange != "" {
			return "今天 · 第 " + c.EpisodeRange + " 集"
		}
		return "今日更新"
	case "upcoming":
		if c.NextAirLabel != "" && c.EpisodeRange != "" {
			return c.NextAirLabel + " · 第 " + c.EpisodeRange + " 集"
		}
		return c.NextAirLabel
	default:
		if c.NextAirLabel != "" {
			return c.NextAirLabel
		}
		return c.Date
	}
}

func searchHandler(db *sql.DB, now func() time.Time, mp *mpManager, em *embyManager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		instant := now()
		local := instant.In(catalog.Beijing)
		today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, catalog.Beijing)
		todayKey := today.Format(time.DateOnly)
		prefs, _ := readPrefs(ctx, db)
		mpState := mp.State(ctx)
		mpIdx := buildMPSubIndex(mpState.Subs)
		emState := em.State(ctx)
		emIdx := buildEmbyIndex(emState)

		calendar, err := readSnapshot(ctx, db, calendarSource, instant)
		if err != nil {
			http.Error(w, "database unavailable", http.StatusServiceUnavailable)
			return
		}
		overseas, _ := readSnapshot(ctx, db, overseasCalendarSource, instant)
		theater, _ := readSnapshot(ctx, db, theaterSource, instant)
		digital, _ := readSnapshot(ctx, db, digitalSource, instant)
		overseasDigital, _ := readSnapshot(ctx, db, overseasDigitalSource, instant)
		var movieSnaps []snapshot
		for _, src := range sources {
			s, _ := readSnapshot(ctx, db, src, instant)
			movieSnaps = append(movieSnaps, s)
		}

		q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))

		type candidate struct {
			res        searchResult
			score      int
			popularity float64
		}
		var matches []candidate
		seen := map[string]bool{}

		consider := func(c card, bucket string) {
			enrichCardMeta(&c)
			if mpState.Configured {
				if sub, ok := mpIdx.matchCard(c.TMDBID, c.Title, c.Season, c.Movie); ok {
					annotateCardWithMP(&c, sub)
					if mpState.DoubanTotals != nil && mpState.DoubanTotals[sub.ID] > 0 {
						c.DoubanTotalEp = mpState.DoubanTotals[sub.ID]
					}
				}
			}
			annotateCardWithEmby(&c, emIdx, emState.Configured, todayKey)
			if seen[c.WorkKey] {
				return
			}
			if _, hidden := prefs.Hidden[c.WorkKey]; hidden {
				return
			}
			seen[c.WorkKey] = true
			sr := cardToSearchResult(c, bucket, prefs)
			score := 0
			if q != "" {
				titleLower := strings.ToLower(sr.Title)
				metaLower := strings.ToLower(sr.Region + " " + sr.Platforms + " " + sr.Genres)
				switch {
				case strings.HasPrefix(titleLower, q):
					score = 100
				case strings.Contains(titleLower, q):
					score = 70
				case strings.Contains(metaLower, q):
					score = 35
				default:
					return
				}
			} else {
				switch bucket {
				case "today":
					score = 30
				case "upcoming":
					score = 20
				default:
					score = 10
				}
			}
			if sr.Followed {
				score += 25
			}
			matches = append(matches, candidate{res: sr, score: score, popularity: c.Popularity})
		}

		for _, entry := range collectUniqueDramaCards(calendar, overseas, today) {
			consider(entry.card, entry.bucket)
		}
		for _, c := range buildTheater(theater, instant).Showing {
			consider(c, "today")
		}
		for _, g := range buildStreamingWithOverseas(movieSnaps, digital, overseasDigital, instant, "").Dated {
			bucket := "recent"
			switch {
			case g.Day.Equal(today):
				bucket = "today"
			case g.Day.After(today):
				bucket = "upcoming"
			}
			for _, c := range g.Cards {
				c.NextAirDay = g.Day.Format(time.DateOnly)
				if bucket == "upcoming" {
					c.NextAirLabel = daysLabel(g.Day, today)
				}
				consider(c, bucket)
			}
		}

		slices.SortStableFunc(matches, func(a, b candidate) int {
			if c := cmp.Compare(b.score, a.score); c != 0 {
				return c
			}
			return cmp.Compare(b.popularity, a.popularity)
		})
		if len(matches) > 24 {
			matches = matches[:24]
		}
		results := make([]searchResult, 0, len(matches))
		for _, m := range matches {
			results = append(results, m.res)
		}

		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(struct {
			Results []searchResult `json:"results"`
		}{Results: results})
	}
}
