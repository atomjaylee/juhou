package main

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
	"github.com/atomjaylee/juhou/internal/emby"
	"github.com/atomjaylee/juhou/internal/moviepilot"
)

type mpDetailEpisode struct {
	Number         int    `json:"number"`
	Name           string `json:"name,omitempty"`
	AirDate        string `json:"air_date,omitempty"`
	Runtime        int    `json:"runtime,omitempty"`
	Overview       string `json:"overview,omitempty"`
	Aired          bool   `json:"aired"`
	Downloaded     bool   `json:"downloaded"`
	Emby           bool   `json:"emby"`
	EmbyResolution string `json:"emby_resolution,omitempty"`
	EmbyZhSub      bool   `json:"emby_zh_sub,omitempty"`
}

func buildMPSubscriptionDetail(ctx context.Context, mp *mpManager, em *embyManager, state mpViewState, sub moviepilot.Subscription) map[string]any {
	instant := mp.now()
	local := instant.In(catalog.Beijing)
	today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, catalog.Beijing)
	todayKey := today.Format(time.DateOnly)

	var matchedCard *card
	if mp.db != nil {
		if sub.IsMovie() {
			theater, _ := readSnapshot(ctx, mp.db, theaterSource, instant)
			digital, _ := readSnapshot(ctx, mp.db, digitalSource, instant)
			overseasDigital, _ := readSnapshot(ctx, mp.db, overseasDigitalSource, instant)
			var movieSnaps []snapshot
			for _, src := range sources {
				s, _ := readSnapshot(ctx, mp.db, src, instant)
				movieSnaps = append(movieSnaps, s)
			}
			for _, c := range buildTheater(theater, instant).Showing {
				enrichCardMeta(&c)
				if matchSubToCard(sub, c) {
					cc := c
					matchedCard = &cc
					break
				}
			}
			if matchedCard == nil {
				for _, g := range buildStreamingWithOverseas(movieSnaps, digital, overseasDigital, instant, "").Dated {
					for _, c := range g.Cards {
						enrichCardMeta(&c)
						if matchSubToCard(sub, c) {
							cc := c
							cc.NextAirDay = g.Day.Format(time.DateOnly)
							if g.Day.Equal(today) {
								cc.NextAirLabel = "今天"
							} else if g.Day.After(today) {
								cc.NextAirLabel = daysLabel(g.Day, today)
							} else {
								cc.NextAirLabel = g.Day.Format("1月2日") + "已上线"
							}
							matchedCard = &cc
							break
						}
					}
					if matchedCard != nil {
						break
					}
				}
			}
		} else {
			calendar, _ := readSnapshot(ctx, mp.db, calendarSource, instant)
			overseas, _ := readSnapshot(ctx, mp.db, overseasCalendarSource, instant)
			for _, entry := range collectUniqueDramaCards(calendar, overseas, today) {
				if matchSubToCard(sub, entry.card) {
					cc := entry.card
					matchedCard = &cc
					break
				}
			}
		}
	}

	tmdbID := sub.TMDBID
	if tmdbID <= 0 && matchedCard != nil && matchedCard.TMDBID > 0 {
		tmdbID = matchedCard.TMDBID
	}
	tmdbURL := ""
	if tmdbID > 0 {
		if sub.IsMovie() {
			tmdbURL = "https://www.themoviedb.org/movie/" + strconv.FormatInt(tmdbID, 10)
		} else {
			tmdbURL = "https://www.themoviedb.org/tv/" + strconv.FormatInt(tmdbID, 10)
		}
	} else if matchedCard != nil && matchedCard.TMDBURL != "" {
		tmdbURL = matchedCard.TMDBURL
	}

	airedMax := 0
	airedLack := 0
	nextAirLabel := ""
	nextAirDay := ""
	region := ""
	platforms := ""
	genres := ""
	rating := ""
	var episodes []mpDetailEpisode

	if matchedCard != nil {
		annotateCardWithMP(matchedCard, sub, todayKey)
		airedMax = matchedCard.AiredMaxEp
		airedLack = matchedCard.MPAiredLack
		nextAirLabel = matchedCard.NextAirLabel
		nextAirDay = matchedCard.NextAirDay
		genres = matchedCard.GenresText
		rating = matchedCard.RatingText
		if matchedCard.Overseas {
			region = matchedCard.RegionLabel
			platforms = matchedCard.NetworkLabel
		} else {
			region = "国产剧"
			var names []string
			for _, p := range matchedCard.Platforms {
				if p.Name != "" {
					names = append(names, p.Name)
				}
			}
			platforms = strings.Join(names, " / ")
		}
	}

	emState := em.State(ctx)
	embyConfigured := emState.Configured
	embyInLibrary := false
	embyItemID := ""
	embyEpCount := 0
	embyAiredLack := 0
	embyRes := ""
	embyZhSub := false
	embyEpMap := map[int]emby.EpisodeInfo{}

	if embyConfigured {
		emIdx := buildEmbyIndex(emState)
		if it, eps, ok := emIdx.match(tmdbID, sub.Name, sub.IsMovie()); ok {
			embyInLibrary = true
			embyItemID = it.ID
			if sub.IsMovie() {
				embyRes = it.Resolution
				embyZhSub = it.HasChineseSub
			} else {
				if len(eps) == 0 && em != nil {
					eps = em.EnsureSeriesEpisodes(ctx, it.ID)
				}
				targetSeason := sub.Season
				if targetSeason <= 0 {
					targetSeason = 1
				}
				for _, eep := range eps {
					if eep.Episode > 0 && (eep.Season == targetSeason || (sub.Season == 0 && eep.Season == 1)) {
						embyEpMap[eep.Episode] = eep
						if bestResolutionRank(eep.Resolution) > bestResolutionRank(embyRes) {
							embyRes = eep.Resolution
						}
						if eep.HasChineseSub {
							embyZhSub = true
						}
					}
				}
				embyEpCount = len(embyEpMap)
			}
		}
	}

	doubanTotalEp := 0
	effectiveTotal := sub.TotalEpisode
	if state.DoubanTotals != nil && state.DoubanTotals[sub.ID] > 0 {
		doubanTotalEp = state.DoubanTotals[sub.ID]
	}

	if !sub.IsMovie() {
		epMeta := map[int]catalog.Episode{}
		maxMetaNum := 0
		if matchedCard != nil {
			srcEps := matchedCard.SeasonEpisodes
			if len(srcEps) == 0 {
				srcEps = matchedCard.Episodes
			}
			for _, ep := range srcEps {
				if ep.Number <= 0 {
					continue
				}
				epMeta[ep.Number] = ep
				if ep.Number > maxMetaNum {
					maxMetaNum = ep.Number
				}
			}
		}
		total := sub.TotalEpisode
		if matchedCard != nil && matchedCard.TotalEpisodes > total {
			total = matchedCard.TotalEpisodes
		}
		if maxMetaNum > total {
			total = maxMetaNum
		}
		if total <= 1 && doubanTotalEp <= 1 && mp != nil {
			if client, _, cerr := mp.clientFromConfig(ctx, nil); cerr == nil {
				dCtx, dCancel := context.WithTimeout(ctx, 5*time.Second)
				dTotal, _ := mp.lookupSubDoubanTotal(dCtx, client, sub)
				dCancel()
				if dTotal > doubanTotalEp {
					doubanTotalEp = dTotal
				}
			}
		}
		if doubanTotalEp > total {
			total = doubanTotalEp
		}
		for _, n := range sub.Note {
			if n > total {
				total = n
			}
		}
		for n := range embyEpMap {
			if n > total {
				total = n
			}
		}
		effectiveTotal = total
		startEp := sub.StartEpisode
		if startEp <= 0 {
			startEp = 1
		}
		downloadedSet := map[int]bool{}
		if len(sub.Note) > 0 {
			minNote := 0
			for _, n := range sub.Note {
				if n >= startEp {
					downloadedSet[n] = true
					if minNote == 0 || n < minNote {
						minNote = n
					}
				}
			}
			if sub.StartEpisode <= 0 && minNote > startEp && sub.DownloadedEpisodes() > len(downloadedSet) {
				for n := startEp; n < minNote; n++ {
					downloadedSet[n] = true
				}
			}
		} else if sub.TotalEpisode > 0 {
			dlCount := sub.DownloadedEpisodes()
			for n := startEp; n < startEp+dlCount && n <= total; n++ {
				downloadedSet[n] = true
			}
		}
		if total > 0 && total <= mpMaxDetailEpisodes && startEp <= total {
			maxHave := 0
			for n := range downloadedSet {
				if n >= startEp && n > maxHave {
					maxHave = n
				}
			}
			for n := range embyEpMap {
				if n >= startEp && n > maxHave {
					maxHave = n
				}
			}
			airedLack = 0
			embyAiredLack = 0
			for n := startEp; n <= total; n++ {
				meta := epMeta[n]
				pastAired := meta.Day != "" && meta.Day < todayKey
				gapBeforeAcquired := n < maxHave
				expected := pastAired || gapBeforeAcquired
				inMP := downloadedSet[n]
				eep, inEmby := embyEpMap[n]
				aired := expected || inMP || inEmby
				if expected && !inMP {
					airedLack++
				}
				if embyConfigured && (expected || inMP) && !inEmby {
					embyAiredLack++
				}
				episodes = append(episodes, mpDetailEpisode{
					Number:         n,
					Name:           meta.Name,
					AirDate:        meta.Day,
					Runtime:        meta.Runtime,
					Overview:       meta.Overview,
					Aired:          aired,
					Downloaded:     inMP,
					Emby:           inEmby,
					EmbyResolution: eep.Resolution,
					EmbyZhSub:      eep.HasChineseSub,
				})
			}
			if sub.LackEpisode > 0 && airedLack > sub.LackEpisode {
				airedLack = sub.LackEpisode
			}
			slices.SortFunc(episodes, func(a, b mpDetailEpisode) int {
				return cmp.Compare(a.Number, b.Number)
			})
		}
	}

	if episodes == nil {
		episodes = []mpDetailEpisode{}
	}

	return map[string]any{
		"ok":                 true,
		"subscription":       sub,
		"state_label":        sub.StateLabel(),
		"downloaded_ep":      sub.DownloadedEpisodes(),
		"douban_total_ep":    doubanTotalEp,
		"effective_total_ep": effectiveTotal,
		"quality_label":      formatMPQuality(sub),
		"aired_max":          airedMax,
		"aired_lack":         airedLack,
		"next_air_label":     nextAirLabel,
		"next_air_day":       nextAirDay,
		"tmdb_id":            tmdbID,
		"tmdb_url":           tmdbURL,
		"emby_configured":    embyConfigured,
		"emby_server_name":   emState.ServerName,
		"emby_in_library":    embyInLibrary,
		"emby_item_id":       embyItemID,
		"emby_ep_count":      embyEpCount,
		"emby_aired_lack":    embyAiredLack,
		"emby_resolution":    embyRes,
		"emby_zh_sub":        embyZhSub,
		"card_meta": map[string]string{
			"region":    region,
			"platforms": platforms,
			"genres":    genres,
			"rating":    rating,
		},
		"episodes": episodes,
	}
}

func matchSubToCard(sub moviepilot.Subscription, c card) bool {
	if sub.IsMovie() != c.Movie {
		return false
	}
	if sub.TMDBID > 0 && c.TMDBID > 0 {
		if sub.TMDBID != c.TMDBID {
			return false
		}
		if c.Movie || sub.Season == 0 || c.Season == 0 || sub.Season == c.Season {
			return true
		}
		return false
	}
	if sub.TMDBID > 0 && c.TMDBID > 0 {
		return false
	}
	subTitle := normalizeMPTitle(sub.Name)
	cardTitle := normalizeMPTitle(c.Title)
	if subTitle == "" || subTitle != cardTitle {
		return false
	}
	if c.Movie || sub.Season == 0 || c.Season == 0 || sub.Season == c.Season {
		return true
	}
	return false
}
