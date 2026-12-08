package main

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
	"github.com/atomjaylee/juhou/internal/tmdb"
)

type searchResult struct {
	Key            string `json:"key"`
	Source         string `json:"source,omitempty"`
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
	PanSearchHref  string `json:"pan_search_href,omitempty"`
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
	EmbyItemID     string `json:"emby_item_id,omitempty"`
	EmbyEpCount    int    `json:"emby_ep_count,omitempty"`
	EmbyAiredLack  int    `json:"emby_aired_lack,omitempty"`
	EmbyRemaining  int    `json:"emby_remaining,omitempty"`
	EmbyResolution string `json:"emby_resolution,omitempty"`
	EmbyHasZhSub   bool   `json:"emby_has_zh_sub,omitempty"`

	Cast          []string             `json:"cast,omitempty"`
	CastDetails   []catalog.CastMember `json:"cast_details,omitempty"`
	PlatformLogos []moviePlatformLogo  `json:"platform_logos,omitempty"`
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
		} else if c.Region == "OVERSEAS" || c.Region == "US" {
			info = c.FilmAccessLabel()
		} else if c.Digital {
			info = "数字发行记录"
		}
	}
	badge := c.NextLabel(bucket)
	panHref := buildSearchPanHref(c.Movie, c.TMDBID, c.Title)
	return searchResult{
		Key:            c.WorkKey,
		Source:         "schedule",
		Kind:           kind,
		TMDBID:         c.TMDBID,
		Title:          c.Title,
		Thumb:          posterProxyURL(c.Poster, true),
		Poster:         posterProxyURL(c.Poster, false),
		Region:         region,
		Platforms:      platforms,
		PlatformLogos:  c.MoviePlatformLogos(),
		Season:         c.Season,
		Episodes:       c.EpisodeRange,
		TotalEp:        c.TotalEpisodes,
		ReleaseNote:    c.ReleaseNote,
		Rating:         c.RatingText,
		Year:           year,
		Genres:         c.GenresText,
		Overview:       c.Overview,
		Cast:           c.CastNames(),
		CastDetails:    c.detailCast(),
		Page:           page,
		TMDB:           c.TMDBURL,
		PanSearchHref:  panHref,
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
		EmbyItemID:     c.EmbyItemID,
		EmbyEpCount:    c.EmbyEpCount,
		EmbyAiredLack:  c.EmbyAiredLack,
		EmbyRemaining:  c.EmbyRemaining,
		EmbyResolution: c.EmbyResolution,
		EmbyHasZhSub:   c.EmbyHasZhSub,
	}
}

func buildSearchPanHref(isMovie bool, tmdbID int64, title string) string {
	if tmdbID > 0 {
		if isMovie {
			return fmt.Sprintf("https://re0.me/tmdb/movie/%d", tmdbID)
		}
		return fmt.Sprintf("https://re0.me/tmdb/tv/%d", tmdbID)
	}
	t := strings.TrimSpace(title)
	if t == "" {
		return ""
	}
	return "https://re0.me/search?keyword=" + url.QueryEscape(t)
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

var (
	reTMDBURLQuery  = regexp.MustCompile(`(?i)themoviedb\.org/(movie|tv)/(\d+)`)
	reTMDBPrefQuery = regexp.MustCompile(`(?i)^tmdb:(?:(movie|tv):)?(\d+)$`)
	reTrailingYear  = regexp.MustCompile(`^(.*?)\s+((?:19|20)\d{2})$`)
)

type parsedSearchQuery struct {
	raw        string
	text       string // cleaned query without trailing year
	lower      string
	year       string
	directID   int64
	directType string // "movie", "tv", or ""
}

func parseSearchQuery(raw string) parsedSearchQuery {
	trimmed := strings.TrimSpace(raw)
	pq := parsedSearchQuery{raw: trimmed, text: trimmed, lower: strings.ToLower(trimmed)}
	if trimmed == "" {
		return pq
	}
	if m := reTMDBURLQuery.FindStringSubmatch(trimmed); len(m) == 3 {
		if id, err := strconv.ParseInt(m[2], 10, 64); err == nil && id > 0 {
			pq.directType = strings.ToLower(m[1])
			pq.directID = id
			return pq
		}
	}
	if m := reTMDBPrefQuery.FindStringSubmatch(trimmed); len(m) == 3 {
		if id, err := strconv.ParseInt(m[2], 10, 64); err == nil && id > 0 {
			pq.directType = strings.ToLower(m[1])
			pq.directID = id
			return pq
		}
	}
	if m := reTrailingYear.FindStringSubmatch(trimmed); len(m) == 3 {
		head := strings.TrimSpace(m[1])
		if head != "" {
			pq.text = head
			pq.lower = strings.ToLower(head)
			pq.year = m[2]
		}
	}
	return pq
}

func searchHandler(db *sql.DB, now func() time.Time, mp *mpManager, em *embyManager, tmdbClient *tmdb.Client) http.HandlerFunc {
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
		trendingMovies, _ := readSnapshot(ctx, db, trendingMovieSource, instant)
		var movieSnaps []snapshot
		for _, src := range sources {
			s, _ := readSnapshot(ctx, db, src, instant)
			movieSnaps = append(movieSnaps, s)
		}

		pq := parseSearchQuery(r.URL.Query().Get("q"))
		rawQ := pq.text
		q := pq.lower
		wantTMDB := r.URL.Query().Get("tmdb") == "1" || pq.directID > 0

		type candidate struct {
			res        searchResult
			score      int
			popularity float64
		}
		var matches []candidate
		seen := map[string]bool{}
		seenTMDB := map[string]int{} // "movie:123", "drama:123", or "person:123" -> index in matches
		seenTitle := map[string]bool{}
		type localPersonHit struct {
			id     int64
			name   string
			avatar string
			works  []string
			seenW  map[string]bool
			score  int
		}
		localPeople := map[int64]*localPersonHit{}

		recordMatch := func(cand candidate) {
			idx := len(matches)
			matches = append(matches, cand)
			if cand.res.TMDBID > 0 {
				seenTMDB[cand.res.Kind+":"+strconv.FormatInt(cand.res.TMDBID, 10)] = idx
			}
			if t := strings.ToLower(strings.TrimSpace(cand.res.Title)); t != "" {
				seenTitle[cand.res.Kind+":"+t] = true
			}
		}

		consider := func(c card, bucket string) {
			enrichCardMeta(&c)
			if mpState.Configured {
				if sub, ok := mpIdx.matchCard(c.TMDBID, c.Title, c.Season, c.Movie); ok {
					annotateCardWithMP(&c, sub, todayKey)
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
			if q != "" && pq.directID == 0 {
				for _, m := range c.detailCast() {
					if m.PersonID < 1 || strings.TrimSpace(m.Name) == "" {
						continue
					}
					nameLower := strings.ToLower(strings.TrimSpace(m.Name))
					pScore := 0
					switch {
					case nameLower == q:
						pScore = 110
					case strings.HasPrefix(nameLower, q):
						pScore = 92
					case strings.Contains(nameLower, q):
						pScore = 64
					default:
						continue
					}
					entry := localPeople[m.PersonID]
					if entry == nil {
						entry = &localPersonHit{
							id:     m.PersonID,
							name:   strings.TrimSpace(m.Name),
							avatar: m.Avatar,
							seenW:  map[string]bool{},
							score:  pScore,
						}
						localPeople[m.PersonID] = entry
					} else {
						if pScore > entry.score {
							entry.score = pScore
						}
						if entry.avatar == "" && m.Avatar != "" {
							entry.avatar = m.Avatar
						}
					}
					if c.Title != "" && !entry.seenW[c.Title] && len(entry.works) < 3 {
						entry.seenW[c.Title] = true
						entry.works = append(entry.works, c.Title)
					}
				}
			}
			sr := cardToSearchResult(c, bucket, prefs)
			score := 0
			if pq.directID > 0 {
				if c.TMDBID != pq.directID {
					return
				}
				if pq.directType == "movie" && !c.Movie {
					return
				}
				if pq.directType == "tv" && c.Movie {
					return
				}
				score = 140
			} else if q != "" {
				titleLower := strings.ToLower(sr.Title)
				metaLower := strings.ToLower(sr.Region + " " + sr.Platforms + " " + sr.Genres)
				switch {
				case titleLower == q:
					score = 115
				case strings.HasPrefix(titleLower, q):
					score = 100
				case strings.Contains(titleLower, q):
					score = 70
				case strings.Contains(metaLower, q):
					score = 35
				default:
					return
				}
				if pq.year != "" && sr.Year == pq.year {
					score += 35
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
			recordMatch(candidate{res: sr, score: score, popularity: c.Popularity})
		}

		for _, entry := range collectUniqueDramaCards(calendar, overseas, today) {
			consider(entry.card, entry.bucket)
		}
		for _, c := range buildTheater(theater, instant).Showing {
			consider(c, "today")
		}
		for _, c := range buildTrendingMovies(trendingMovies, instant).MovieRadarCards {
			consider(c, "recent")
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

		// Search local Emby 20k+ library in-memory (zero network calls) when a query is entered.
		if (q != "" || pq.directID > 0) && emState.Configured && len(emState.Items) > 0 {
			embyHits := 0
			for _, item := range emState.Items {
				nameLower := strings.ToLower(strings.TrimSpace(item.Name))
				if nameLower == "" {
					continue
				}
				isMovie := strings.EqualFold(item.Type, "movie")
				kind := "drama"
				if isMovie {
					kind = "movie"
				}
				score := 58
				if pq.directID > 0 {
					if item.TMDBID != pq.directID {
						continue
					}
					if pq.directType == "movie" && !isMovie {
						continue
					}
					if pq.directType == "tv" && isMovie {
						continue
					}
					score = 135
				} else {
					if !strings.Contains(nameLower, q) {
						continue
					}
					if nameLower == q {
						score = 92
					} else if strings.HasPrefix(nameLower, q) {
						score = 78
					}
					if pq.year != "" && item.Year > 0 && strconv.Itoa(item.Year) == pq.year {
						score += 35
					}
				}
				if item.TMDBID > 0 {
					if _, exists := seenTMDB[kind+":"+strconv.FormatInt(item.TMDBID, 10)]; exists {
						continue
					}
				}
				if seenTitle[kind+":"+nameLower] {
					continue
				}
				var yearStr string
				if item.Year > 0 {
					yearStr = strconv.Itoa(item.Year)
				}
				tmdbURL := ""
				if item.TMDBID > 0 {
					if isMovie {
						tmdbURL = fmt.Sprintf("https://www.themoviedb.org/movie/%d", item.TMDBID)
					} else {
						tmdbURL = fmt.Sprintf("https://www.themoviedb.org/tv/%d", item.TMDBID)
					}
				}
				key := "emby:" + item.ID
				if item.TMDBID > 0 {
					key = fmt.Sprintf("tmdb:%s:%d", kind, item.TMDBID)
				}
				region := "Emby 剧集"
				if isMovie {
					region = "Emby 电影"
				}
				epCount := 0
				if !isMovie && emState.EpisodesBySeries != nil {
					epCount = len(emState.EpisodesBySeries[item.ID])
				}
				sr := searchResult{
					Key:            key,
					Source:         "emby",
					Kind:           kind,
					TMDBID:         item.TMDBID,
					Title:          item.Name,
					Region:         region,
					Year:           yearStr,
					TMDB:           tmdbURL,
					PanSearchHref:  buildSearchPanHref(isMovie, item.TMDBID, item.Name),
					NextLabel:      "Emby 已入库",
					EmbyConfigured: true,
					EmbyInLibrary:  true,
					EmbyItemID:     item.ID,
					EmbyEpCount:    epCount,
					EmbyResolution: item.Resolution,
					EmbyHasZhSub:   item.HasChineseSub,
				}
				if mpState.Configured {
					if sub, ok := mpIdx.matchCard(item.TMDBID, item.Name, 0, isMovie); ok {
						sr.MPSubscribed = true
						sr.MPSubID = sub.ID
						sr.MPState = sub.State
						sr.MPTotalEp = sub.TotalEpisode
						sr.MPLackEp = sub.LackEpisode
						sr.MPBestVersion = sub.BestVersion
						sr.MPQuality = sub.Quality
						sr.Followed = true
					}
				}
				recordMatch(candidate{res: sr, score: score, popularity: float64(item.Year)})
				embyHits++
				if embyHits >= 24 {
					break
				}
			}
		}

		// Record local cast member matches from current schedule/catalog.
		for _, p := range localPeople {
			info := ""
			if len(p.works) > 0 {
				info = "近期参演：" + strings.Join(p.works, "、")
			}
			sr := searchResult{
				Key:       fmt.Sprintf("person:%d", p.id),
				Source:    "schedule",
				Kind:      "person",
				TMDBID:    p.id,
				Title:     p.name,
				Thumb:     p.avatar,
				Poster:    p.avatar,
				Region:    "演员",
				Info:      info,
				TMDB:      fmt.Sprintf("https://www.themoviedb.org/person/%d", p.id),
				NextLabel: "演员",
			}
			recordMatch(candidate{res: sr, score: p.score, popularity: float64(len(p.works))})
		}

		// Optional TMDB online multi-search or direct ID lookup.
		tmdbEnabled := tmdbClient != nil && tmdbClient.HasToken()
		if wantTMDB && tmdbEnabled && (pq.directID > 0 || len([]rune(rawQ)) >= 2) {
			tctx, cancel := context.WithTimeout(ctx, 3*time.Second)
			var tmdbHits []tmdb.MultiResult
			var terr error
			if pq.directID > 0 {
				types := []string{"movie", "tv"}
				if pq.directType != "" {
					types = []string{pq.directType}
				}
				for _, mt := range types {
					if hit, err := tmdbClient.GetByID(tctx, mt, pq.directID); err == nil && hit != nil {
						tmdbHits = append(tmdbHits, *hit)
					}
				}
			} else {
				tmdbHits, terr = tmdbClient.SearchMulti(tctx, rawQ)
			}
			cancel()
			if terr == nil {
				for _, hit := range tmdbHits {
					if hit.MediaType == "person" {
						profile := ""
						if hit.PosterPath != "" {
							profile = "https://image.tmdb.org/t/p/w342" + hit.PosterPath
						}
						dept := "演员"
						switch hit.KnownForDepartment {
						case "Directing":
							dept = "导演"
						case "Writing":
							dept = "编剧"
						case "Production":
							dept = "制片"
						case "", "Acting":
							dept = "演员"
						default:
							dept = "影人"
						}
						info := ""
						if len(hit.KnownFor) > 0 {
							info = "代表作：" + strings.Join(hit.KnownFor, "、")
						}
						tmdbKey := "person:" + strconv.FormatInt(hit.ID, 10)
						if existIdx, ok := seenTMDB[tmdbKey]; ok {
							ex := &matches[existIdx].res
							if ex.Thumb == "" && profile != "" {
								ex.Thumb = posterProxyURL(profile, true)
								ex.Poster = posterProxyURL(profile, false)
							}
							if info != "" && ex.Info == "" {
								ex.Info = info
							}
							continue
						}
						sr := searchResult{
							Key:       fmt.Sprintf("tmdb:person:%d", hit.ID),
							Source:    "tmdb",
							Kind:      "person",
							TMDBID:    hit.ID,
							Title:     hit.Title,
							Thumb:     posterProxyURL(profile, true),
							Poster:    posterProxyURL(profile, false),
							Region:    dept,
							Info:      info,
							TMDB:      fmt.Sprintf("https://www.themoviedb.org/person/%d", hit.ID),
							NextLabel: dept,
						}
						score := 44
						if strings.EqualFold(hit.Title, rawQ) || strings.EqualFold(hit.OriginalTitle, rawQ) {
							score = 72
						} else if strings.HasPrefix(strings.ToLower(hit.Title), q) || strings.HasPrefix(strings.ToLower(hit.OriginalTitle), q) {
							score = 58
						}
						recordMatch(candidate{res: sr, score: score, popularity: hit.Popularity})
						continue
					}
					isMovie := hit.MediaType == "movie"
					kind := "drama"
					if isMovie {
						kind = "movie"
					}
					poster := ""
					if hit.PosterPath != "" {
						poster = "https://image.tmdb.org/t/p/w780" + hit.PosterPath
					}
					rating := ""
					if hit.VoteAverage > 0 {
						rating = fmt.Sprintf("%.1f", hit.VoteAverage)
					}
					yearStr := ""
					if len(hit.ReleaseDate) >= 4 {
						yearStr = hit.ReleaseDate[:4]
					}
					tmdbKey := kind + ":" + strconv.FormatInt(hit.ID, 10)
					// If this TMDB item already matched an Emby-only hit, enrich its artwork/overview in place.
					if existIdx, ok := seenTMDB[tmdbKey]; ok {
						ex := &matches[existIdx].res
						if ex.Thumb == "" && poster != "" {
							ex.Thumb = posterProxyURL(poster, true)
							ex.Poster = posterProxyURL(poster, false)
						}
						if ex.Overview == "" && hit.Overview != "" {
							ex.Overview = hit.Overview
						}
						if ex.Rating == "" && rating != "" {
							ex.Rating = rating
						}
						continue
					}
					tmdbURL := fmt.Sprintf("https://www.themoviedb.org/%s/%d", hit.MediaType, hit.ID)
					region := "TMDB 剧集"
					if isMovie {
						region = "TMDB 电影"
					}
					sr := searchResult{
						Key:            fmt.Sprintf("tmdb:%s:%d", kind, hit.ID),
						Source:         "tmdb",
						Kind:           kind,
						TMDBID:         hit.ID,
						Title:          hit.Title,
						Thumb:          posterProxyURL(poster, true),
						Poster:         posterProxyURL(poster, false),
						Region:         region,
						Rating:         rating,
						Year:           yearStr,
						Date:           hit.ReleaseDate,
						Overview:       hit.Overview,
						TMDB:           tmdbURL,
						PanSearchHref:  buildSearchPanHref(isMovie, hit.ID, hit.Title),
						NextLabel:      "TMDB",
						EmbyConfigured: emState.Configured,
					}
					// Check if it exists in Emby (e.g., under an alternate title) or MP.
					if emState.Configured {
						var tmp card
						tmp.TMDBID = hit.ID
						tmp.Title = hit.Title
						tmp.Movie = isMovie
						annotateCardWithEmby(&tmp, emIdx, true, todayKey)
						if tmp.EmbyInLibrary {
							sr.EmbyInLibrary = true
							sr.EmbyItemID = tmp.EmbyItemID
							sr.EmbyEpCount = tmp.EmbyEpCount
							sr.EmbyResolution = tmp.EmbyResolution
							sr.EmbyHasZhSub = tmp.EmbyHasZhSub
							sr.NextLabel = "Emby 已入库"
						}
					}
					if mpState.Configured {
						if sub, ok := mpIdx.matchCard(hit.ID, hit.Title, 0, isMovie); ok {
							sr.MPSubscribed = true
							sr.MPSubID = sub.ID
							sr.MPState = sub.State
							sr.MPTotalEp = sub.TotalEpisode
							sr.MPLackEp = sub.LackEpisode
							sr.MPBestVersion = sub.BestVersion
							sr.MPQuality = sub.Quality
							sr.Followed = true
							sr.NextLabel = "MP 订阅中"
						}
					}
					score := 42
					if pq.directID > 0 {
						score = 130
					} else if strings.EqualFold(hit.Title, rawQ) {
						score = 68
					} else if strings.HasPrefix(strings.ToLower(hit.Title), q) {
						score = 55
					}
					if pq.year != "" && yearStr == pq.year {
						score += 35
					}
					recordMatch(candidate{res: sr, score: score, popularity: hit.Popularity})
				}
			}
		}

		slices.SortStableFunc(matches, func(a, b candidate) int {
			if c := cmp.Compare(b.score, a.score); c != 0 {
				return c
			}
			return cmp.Compare(b.popularity, a.popularity)
		})
		limit := 24
		if wantTMDB {
			limit = 30
		}
		if len(matches) > limit {
			matches = matches[:limit]
		}
		results := make([]searchResult, 0, len(matches))
		for _, m := range matches {
			results = append(results, m.res)
		}

		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(struct {
			Results     []searchResult `json:"results"`
			TMDBEnabled bool           `json:"tmdb_enabled"`
			EmbyEnabled bool           `json:"emby_enabled"`
		}{
			Results:     results,
			TMDBEnabled: tmdbEnabled,
			EmbyEnabled: emState.Configured,
		})
	}
}
