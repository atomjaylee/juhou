package main

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
	"github.com/atomjaylee/juhou/internal/jobs"
	"github.com/atomjaylee/juhou/internal/moviepilot"
)

type mpAuditEpisode struct {
	Episode      int    `json:"episode"`
	Kind         string `json:"kind"` // "mp_mismatch" | "aired_missing"
	HistoryCount int    `json:"history_count,omitempty"`
	LastDest     string `json:"last_dest,omitempty"`
	LastDate     string `json:"last_date,omitempty"`
}

type mpAuditItem struct {
	Kind          string           `json:"kind"` // "mp_mismatch" | "aired_missing" | "new_season"
	SubID         int              `json:"sub_id,omitempty"`
	TMDBID        int64            `json:"tmdbid,omitempty"`
	MediaSource   string           `json:"media_source,omitempty"`
	MediaID       string           `json:"media_id,omitempty"`
	Title         string           `json:"title"`
	Poster        string           `json:"poster,omitempty"`
	Year          string           `json:"year,omitempty"`
	Season        int              `json:"season"`
	PrevSeason    int              `json:"prev_season,omitempty"`
	SubState      string           `json:"sub_state,omitempty"`
	AiredMax      int              `json:"aired_max,omitempty"`
	EmbyCount     int              `json:"emby_count,omitempty"`
	NextAirLabel  string           `json:"next_air_label,omitempty"`
	MismatchCount int              `json:"mismatch_count,omitempty"`
	MissingCount  int              `json:"missing_count,omitempty"`
	Episodes      []mpAuditEpisode `json:"episodes,omitempty"`
}

func computeMissingEpisodesForSub(sub moviepilot.Subscription, matchedCard *card, embyEpSet map[int]bool, embyConfigured bool, todayKey string) (missing []int, airedMax int) {
	seen := map[int]bool{}
	if matchedCard != nil {
		eps := matchedCard.SeasonEpisodes
		if len(eps) == 0 {
			eps = matchedCard.Episodes
		}
		for _, ep := range eps {
			if ep.Number <= 0 || ep.Day == "" || ep.Day > todayKey {
				continue
			}
			if ep.Number > airedMax {
				airedMax = ep.Number
			}
			if embyConfigured {
				if !embyEpSet[ep.Number] && !seen[ep.Number] {
					seen[ep.Number] = true
					missing = append(missing, ep.Number)
				}
			}
		}
		// If MP itself reports lack and Emby is not configured, synthesize trailing missing episodes up to airedMax
		if !embyConfigured && airedMax > 0 && sub.TotalEpisode > 0 {
			mpHave := sub.TotalEpisode - sub.LackEpisode
			if mpHave < 0 {
				mpHave = 0
			}
			for ep := mpHave + 1; ep <= airedMax; ep++ {
				if !seen[ep] {
					seen[ep] = true
					missing = append(missing, ep)
				}
			}
		}
	} else if embyConfigured && len(embyEpSet) > 0 {
		// Outside the 14-day calendar window: detect internal gaps (e.g. has E01, E02, E04 -> E03 missing)
		maxInEmby := 0
		for ep := range embyEpSet {
			if ep > maxInEmby {
				maxInEmby = ep
			}
		}
		airedMax = maxInEmby
		for ep := 1; ep < maxInEmby; ep++ {
			if !embyEpSet[ep] && !seen[ep] {
				seen[ep] = true
				missing = append(missing, ep)
			}
		}
	}
	slices.Sort(missing)
	return missing, airedMax
}

func registerMPAuditRoutes(mux *http.ServeMux, db *sql.DB, now func() time.Time, mp *mpManager, em *embyManager) {
	csrf := http.NewCrossOriginProtection()
	requireAction := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Header.Get("X-Juhou-Action") != "1" {
			writeJSONResponse(w, http.StatusForbidden, map[string]any{"ok": false, "error": "缺少操作校验头"})
			return false
		}
		return true
	}

	mux.HandleFunc("GET /api/mp/audit", func(w http.ResponseWriter, r *http.Request) {
		if mp == nil {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "MoviePilot 服务未就绪"})
			return
		}
		mpState := mp.State(r.Context())
		if !mpState.Configured {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "请先在设置中配置 MoviePilot"})
			return
		}
		var es embyViewState
		if em != nil {
			es = em.State(r.Context())
		}
		if mpState.Status != "ok" || (es.Configured && es.Status != "ok") {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "订阅或媒体库尚未同步成功，请先同步再巡检"})
			return
		}
		emIdx := buildEmbyIndex(es)

		instant := now()
		local := instant.In(catalog.Beijing)
		today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, catalog.Beijing)
		todayKey := today.Format(time.DateOnly)

		var calendarSnap, overseasSnap snapshot
		if db != nil {
			var localErr, overseasErr error
			calendarSnap, localErr = readSnapshot(r.Context(), db, calendarSource, instant)
			overseasSnap, overseasErr = readSnapshot(r.Context(), db, overseasCalendarSource, instant)
			if localErr != nil || overseasErr != nil {
				writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "排期读取失败，请稍后重试"})
				return
			}
		}
		dramaEntries := collectUniqueDramaCards(calendarSnap, overseasSnap, today)

		dramaBySeason := map[mpSeasonKey]card{}
		dramaByTitleSeason := map[mpTitleKey]card{}
		for _, entry := range dramaEntries {
			s := entry.card.Season
			if s <= 0 {
				s = 1
			}
			if entry.card.TMDBID > 0 {
				k := mpSeasonKey{tmdbID: entry.card.TMDBID, isMovie: false, season: s}
				if _, ok := dramaBySeason[k]; !ok {
					dramaBySeason[k] = entry.card
				}
			}
			if norm := normalizeMPTitle(entry.card.Title); norm != "" {
				tk := mpTitleKey{title: norm, isMovie: false, season: s}
				if _, ok := dramaByTitleSeason[tk]; !ok {
					dramaByTitleSeason[tk] = entry.card
				}
			}
		}

		type subCandidate struct {
			sub             moviepilot.Subscription
			season          int
			missingEps      []int
			airedMax        int
			embyCount       int
			unknownEpisodes bool
			poster          string
		}

		var candidates []subCandidate
		maxSubSeasonByTMDB := map[int64]int{}
		subSeasonSetByTMDB := map[int64]map[int]bool{}
		tvSubCount := 0

		for _, sub := range mpState.Subs {
			if sub.IsMovie() {
				continue
			}
			tvSubCount++
			season := sub.Season
			if season <= 0 {
				season = 1
			}
			if sub.TMDBID > 0 {
				if season > maxSubSeasonByTMDB[sub.TMDBID] {
					maxSubSeasonByTMDB[sub.TMDBID] = season
				}
				if subSeasonSetByTMDB[sub.TMDBID] == nil {
					subSeasonSetByTMDB[sub.TMDBID] = map[int]bool{}
				}
				subSeasonSetByTMDB[sub.TMDBID][season] = true
			}

			var matched *card
			if sub.TMDBID > 0 {
				if c, ok := dramaBySeason[mpSeasonKey{tmdbID: sub.TMDBID, isMovie: false, season: season}]; ok {
					cc := c
					matched = &cc
				}
			}
			if matched == nil {
				if norm := normalizeMPTitle(sub.Name); norm != "" {
					if c, ok := dramaByTitleSeason[mpTitleKey{title: norm, isMovie: false, season: season}]; ok {
						cc := c
						matched = &cc
					}
				}
			}

			embyEpSet := map[int]bool{}
			unknownEpisodes := false
			if es.Configured {
				if it, eps, found := emIdx.match(sub.TMDBID, sub.Name, false); found {
					_, known := emIdx.episodesBySeries[it.ID]
					unknownEpisodes = !known
					for _, ep := range eps {
						if ep.Season == season && ep.Episode > 0 {
							embyEpSet[ep.Episode] = true
						}
					}
				}
			}

			missingEps, airedMax := computeMissingEpisodesForSub(sub, matched, embyEpSet, es.Configured, todayKey)
			if len(missingEps) == 0 && !unknownEpisodes {
				continue
			}
			poster := sub.Poster
			if poster == "" && matched != nil {
				poster = matched.Poster
			}
			candidates = append(candidates, subCandidate{
				sub:             sub,
				season:          season,
				missingEps:      missingEps,
				airedMax:        airedMax,
				embyCount:       len(embyEpSet),
				unknownEpisodes: unknownEpisodes,
				poster:          poster,
			})
		}

		client, _, clientErr := mp.clientFromConfig(r.Context(), nil)
		auditCtx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()

		items := make([]mpAuditItem, 0, len(candidates)+4)
		var itemsMu sync.Mutex

		// Concurrently inspect MP transfer history for missing episodes to detect "假已下" (mp_mismatch)
		const maxWorkers = 4
		lookups := make(map[string]func() (moviepilot.TransferHistory, error))
		sem := make(chan struct{}, maxWorkers)
		failures := make(chan error, len(candidates))
		var wg sync.WaitGroup

		for _, cand := range candidates {
			title := strings.TrimSpace(cand.sub.Name)
			lookup := lookups[title]
			if lookup == nil && es.Configured && clientErr == nil {
				lookup = sync.OnceValues(func() (moviepilot.TransferHistory, error) { return client.ListTransferHistory(auditCtx, title) })
				lookups[title] = lookup
			}
			sem <- struct{}{}
			wg.Add(1)
			go func() {
				defer wg.Done()
				var failure error
				defer func() {
					if failure != nil {
						failures <- failure
					}
				}()
				defer jobs.Recover("moviepilot audit", &failure)
				defer func() { <-sem }()

				epResults := make([]mpAuditEpisode, 0, len(cand.missingEps))
				mismatchCount := 0
				missingCount := 0

				var history map[int][]moviepilot.TransferHistoryItem
				kind := "aired_missing"
				if es.Configured {
					if lookup == nil || cand.unknownEpisodes {
						kind = "unverified"
					} else if records, err := lookup(); err != nil {
						kind = "unverified"
					} else {
						id := cand.sub.MediaID
						if id == "" && cand.sub.TMDBID > 0 {
							id = strconv.FormatInt(cand.sub.TMDBID, 10)
						}
						history = records.ByEpisode(id, cand.sub.Name, cand.season)
					}
				}
				for _, epNum := range cand.missingEps {
					epItem := mpAuditEpisode{Episode: epNum, Kind: "aired_missing"}
					if kind == "unverified" {
						epItem.Kind = "unverified"
					} else if recs := history[epNum]; len(recs) > 0 {
						epItem.Kind = "mp_mismatch"
						epItem.HistoryCount = len(recs)
						epItem.LastDest = recs[0].Dest
						epItem.LastDate = recs[0].Date
						mismatchCount++
					} else {
						missingCount++
					}
					epResults = append(epResults, epItem)
				}
				if mismatchCount > 0 {
					kind = "mp_mismatch"
				}
				itemsMu.Lock()
				defer itemsMu.Unlock()
				items = append(items, mpAuditItem{
					Kind:          kind,
					SubID:         cand.sub.ID,
					TMDBID:        cand.sub.TMDBID,
					MediaSource:   cand.sub.MediaSource,
					MediaID:       cand.sub.MediaID,
					Title:         cand.sub.Name,
					Poster:        cand.poster,
					Year:          cand.sub.Year,
					Season:        cand.season,
					SubState:      cand.sub.StateLabel(),
					AiredMax:      cand.airedMax,
					EmbyCount:     cand.embyCount,
					MismatchCount: mismatchCount,
					MissingCount:  missingCount,
					Episodes:      epResults,
				})
			}()
		}
		wg.Wait()
		if len(failures) > 0 {
			writeJSONResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "核查失败，请稍后重试"})
			return
		}

		// Detect newly aired/upcoming higher seasons not yet subscribed in MoviePilot
		seenNewSeason := map[mpSeasonKey]bool{}
		checkSnapshotNewSeasons := func(snap snapshot, overseas bool) {
			for _, raw := range snap.Items {
				tmdbID := raw.TMDBID
				season := raw.Season
				if tmdbID <= 0 || season <= 1 {
					continue
				}
				prevMax := maxSubSeasonByTMDB[tmdbID]
				if prevMax <= 0 || season <= prevMax {
					continue
				}
				if subSeasonSetByTMDB[tmdbID][season] {
					continue
				}
				sk := mpSeasonKey{tmdbID: tmdbID, isMovie: false, season: season}
				if seenNewSeason[sk] {
					continue
				}
				seenNewSeason[sk] = true

				c, _, _ := buildDramaCardSummary(raw, overseas, today)
				yearStr := ""
				if c.Year > 0 {
					yearStr = strconv.Itoa(c.Year)
				}
				items = append(items, mpAuditItem{
					Kind:         "new_season",
					TMDBID:       tmdbID,
					Title:        c.Title,
					Poster:       c.Poster,
					Year:         yearStr,
					Season:       season,
					PrevSeason:   prevMax,
					NextAirLabel: c.NextAirLabel,
				})
			}
		}
		checkSnapshotNewSeasons(calendarSnap, false)
		checkSnapshotNewSeasons(overseasSnap, true)

		kindRank := func(k string) int {
			switch k {
			case "mp_mismatch":
				return 0
			case "new_season":
				return 1
			default:
				return 2
			}
		}
		slices.SortStableFunc(items, func(a, b mpAuditItem) int {
			if c := cmp.Compare(kindRank(a.Kind), kindRank(b.Kind)); c != 0 {
				return c
			}
			if c := cmp.Compare(b.MismatchCount+b.MissingCount, a.MismatchCount+a.MissingCount); c != 0 {
				return c
			}
			return strings.Compare(a.Title, b.Title)
		})

		mismatchTotal, missingTotal, newSeasonTotal, unverified := 0, 0, 0, 0
		for _, it := range items {
			switch it.Kind {
			case "mp_mismatch":
				mismatchTotal++
			case "new_season":
				newSeasonTotal++
			case "unverified":
				unverified++
			default:
				missingTotal++
			}
		}

		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":              true,
			"emby_configured": es.Configured,
			"mp_configured":   mpState.Configured,
			"total_subs":      tvSubCount,
			"checked_at":      instant.Unix(),
			"summary": map[string]int{
				"mismatch":   mismatchTotal,
				"missing":    missingTotal,
				"unverified": unverified,
				"new_season": newSeasonTotal,
				"total":      len(items),
			},
			"items": items,
		})
	})

	// One-click fix: clear MP transfer history for mismatched episodes (never deleting source files) + trigger re-search
	mux.Handle("POST /api/mp/audit/fix", csrf.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !requireAction(w, r) {
			return
		}
		if mp == nil {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "MoviePilot 服务未就绪"})
			return
		}
		var req struct {
			Action      string `json:"action"` // "clear_and_search" | "search"
			SubID       int    `json:"sub_id"`
			TMDBID      int64  `json:"tmdbid"`
			MediaSource string `json:"media_source"`
			MediaID     string `json:"media_id"`
			Title       string `json:"title"`
			Season      int    `json:"season"`
			Episodes    []int  `json:"episodes"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 32<<10)).Decode(&req); err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "无效的请求格式"})
			return
		}
		if req.SubID <= 0 {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "缺少有效订阅 ID"})
			return
		}
		client, _, err := mp.clientFromConfig(r.Context(), nil)
		if err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()

		cleared := 0
		if req.Action == "clear_and_search" && len(req.Episodes) > 0 {
			_, mid, title, season, _ := mp.resolveEpisodeTarget(r.Context(), req.SubID, req.TMDBID, req.MediaSource, req.MediaID, req.Title, req.Season)
			records, err := client.ListTransferHistory(ctx, title)
			if err != nil {
				writeJSONResponse(w, http.StatusBadGateway, map[string]any{"ok": false, "error": "整理记录未核实，已停止修复"})
				return
			}
			history := records.ByEpisode(mid, title, season)
			seen := map[int]bool{}
			for _, epNum := range req.Episodes {
				for _, rec := range history[epNum] {
					if seen[rec.ID] {
						continue
					}
					if err := client.DeleteTransferHistory(ctx, rec, false); err != nil {
						writeJSONResponse(w, http.StatusBadGateway, map[string]any{"ok": false, "cleared": cleared, "error": fmt.Sprintf("已清除 %d 条，后续清理失败，未触发补搜", cleared)})
						return
					}
					seen[rec.ID] = true
					cleared++
				}
			}
		}

		msg, err := client.SearchSubscription(ctx, req.SubID)
		if err != nil {
			writeJSONResponse(w, http.StatusBadGateway, map[string]any{
				"ok":      false,
				"cleared": cleared,
				"error":   err.Error(),
			})
			return
		}
		if msg == "" {
			if cleared > 0 {
				msg = fmt.Sprintf("已清除 %d 条旧整理记录并触发立即补搜", cleared)
			} else {
				msg = "已触发 MoviePilot 立即补搜"
			}
		} else if cleared > 0 {
			msg = fmt.Sprintf("已清除 %d 条旧整理记录 · %s", cleared, msg)
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":       true,
			"cleared":  cleared,
			"searched": true,
			"message":  msg,
		})
	})))
}
