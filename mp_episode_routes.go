package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/atomjaylee/juhou/internal/moviepilot"
)

func registerMPEpisodeRoutes(mux *http.ServeMux, mp *mpManager, csrf *http.CrossOriginProtection) {
	mux.HandleFunc("GET /api/mp/sites", func(w http.ResponseWriter, r *http.Request) {
		if mp == nil {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "MoviePilot 服务未就绪"})
			return
		}
		sites, err := mp.ListSitesCached(r.Context())
		if err != nil {
			writeJSONResponse(w, http.StatusOK, map[string]any{"ok": false, "sites": []moviepilot.SiteInfo{}, "error": err.Error()})
			return
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":    true,
			"sites": sites,
		})
	})

	mux.HandleFunc("GET /api/mp/episode/history", func(w http.ResponseWriter, r *http.Request) {
		if mp == nil {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "MoviePilot 服务未就绪"})
			return
		}
		q := r.URL.Query()
		subID, _ := strconv.Atoi(strings.TrimSpace(q.Get("sub_id")))
		tmdbID, _ := strconv.ParseInt(strings.TrimSpace(q.Get("tmdbid")), 10, 64)
		season, _ := strconv.Atoi(strings.TrimSpace(q.Get("season")))
		epNum, _ := strconv.Atoi(strings.TrimSpace(q.Get("episode")))
		if epNum <= 0 {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "缺少有效集数"})
			return
		}
		ms, mid, title, season, _ := mp.resolveEpisodeTarget(r.Context(), subID, tmdbID, q.Get("media_source"), q.Get("media_id"), q.Get("title"), season)
		client, _, err := mp.clientFromConfig(r.Context(), nil)
		if err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		hCtx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		records, err := client.ListEpisodeTransferHistory(hCtx, ms, mid, title, season, epNum)
		if err != nil {
			writeJSONResponse(w, http.StatusOK, map[string]any{"ok": false, "records": []moviepilot.TransferHistoryItem{}, "error": err.Error()})
			return
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":      true,
			"records": records,
		})
	})

	mux.Handle("POST /api/mp/episode/clear-history", csrf.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !requireMPAction(w, r) {
			return
		}
		if mp == nil {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "MoviePilot 服务未就绪"})
			return
		}
		var reqBody struct {
			SubID       int    `json:"sub_id"`
			TMDBID      int64  `json:"tmdbid"`
			MediaSource string `json:"media_source"`
			MediaID     string `json:"media_id"`
			Title       string `json:"title"`
			Season      int    `json:"season"`
			Episode     int    `json:"episode"`
			HistoryIDs  []int  `json:"history_ids"`
			DeleteDest  bool   `json:"delete_dest"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&reqBody); err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "无效的请求格式"})
			return
		}
		if reqBody.Episode <= 0 {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "缺少有效集数"})
			return
		}
		ms, mid, title, season, _ := mp.resolveEpisodeTarget(r.Context(), reqBody.SubID, reqBody.TMDBID, reqBody.MediaSource, reqBody.MediaID, reqBody.Title, reqBody.Season)
		client, _, err := mp.clientFromConfig(r.Context(), nil)
		if err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		records, err := client.ListEpisodeTransferHistory(ctx, ms, mid, title, season, reqBody.Episode)
		if err != nil {
			writeJSONResponse(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		wantIDs := map[int]bool{}
		for _, id := range reqBody.HistoryIDs {
			if id > 0 {
				wantIDs[id] = true
			}
		}
		cleared := 0
		for _, rec := range records {
			if len(wantIDs) > 0 && !wantIDs[rec.ID] {
				continue
			}
			if err := client.DeleteTransferHistory(ctx, rec, reqBody.DeleteDest); err != nil {
				writeJSONResponse(w, http.StatusBadGateway, map[string]any{"ok": false, "cleared": cleared, "error": err.Error()})
				return
			}
			cleared++
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":      true,
			"cleared": cleared,
			"message": "已清除旧整理记录",
		})
	})))

	mux.Handle("POST /api/mp/subscribe/preview-search", csrf.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requireMPAction(w, r) {
			mp.previewSearch(w, r)
		}
	})))

	mux.Handle("POST /api/mp/episode/search", csrf.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !requireMPAction(w, r) {
			return
		}
		if mp == nil {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "MoviePilot 服务未就绪"})
			return
		}
		var reqBody struct {
			SubID       int    `json:"sub_id"`
			TMDBID      int64  `json:"tmdbid"`
			MediaSource string `json:"media_source"`
			MediaID     string `json:"media_id"`
			Title       string `json:"title"`
			Season      int    `json:"season"`
			Episode     int    `json:"episode"`
			Sites       []int  `json:"sites"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&reqBody); err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "无效的请求格式"})
			return
		}
		if reqBody.Episode <= 0 {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "缺少有效集数"})
			return
		}

		// Sanitize requested site IDs; never allow unbounded all-site searches that can OOM/freeze remote MoviePilot hosts.
		var sites []int
		seenSite := map[int]bool{}
		for _, id := range reqBody.Sites {
			if id > 0 && !seenSite[id] {
				seenSite[id] = true
				sites = append(sites, id)
			}
		}
		if len(sites) == 0 && reqBody.SubID > 0 {
			for _, s := range mp.State(r.Context()).Subs {
				if s.ID == reqBody.SubID && len(s.Sites) > 0 && len(s.Sites) <= maxEpisodeSearchSites {
					for _, raw := range s.Sites {
						if id, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && id > 0 && !seenSite[id] {
							seenSite[id] = true
							sites = append(sites, id)
						}
					}
					break
				}
			}
		}
		if len(sites) == 0 {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "为避免远程主机负载过高，请先勾选 1～5 个具体站点再检索（已禁用全站并发检索）"})
			return
		}
		if len(sites) > maxEpisodeSearchSites {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "为避免远程主机负载过高，单次最多同时检索 5 个站点，请减少所选站点后重试"})
			return
		}

		mp.epSearchMu.Lock()
		if mp.epSearchActive {
			mp.epSearchMu.Unlock()
			writeJSONResponse(w, http.StatusTooManyRequests, map[string]any{"ok": false, "error": "当前已有单集检索正在进行，请等待完成后再试"})
			return
		}
		mp.epSearchActive = true
		mp.epSearchMu.Unlock()
		defer func() {
			mp.epSearchMu.Lock()
			mp.epSearchActive = false
			mp.epSearchMu.Unlock()
		}()

		mediaSource, mediaID, title, season, savePath := mp.resolveEpisodeTarget(r.Context(), reqBody.SubID, reqBody.TMDBID, reqBody.MediaSource, reqBody.MediaID, reqBody.Title, reqBody.Season)

		searchClient, err := mp.torrentSearchClient(r.Context())
		if err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		rc := http.NewResponseController(w)
		_ = rc.SetWriteDeadline(time.Now().Add(65 * time.Second))
		ctx, cancel := context.WithTimeout(r.Context(), mpTorrentSearchTimeout)
		defer cancel()
		hits, err := searchClient.SearchEpisodeTorrents(ctx, mediaSource, mediaID, season, reqBody.Episode, sites)
		if err != nil {
			writeJSONResponse(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		token := mp.storeEpisodeSearch(reqBody.SubID, title, season, reqBody.Episode, mediaSource, mediaID, savePath, hits)
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":        true,
			"token":     token,
			"season":    season,
			"episode":   reqBody.Episode,
			"save_path": savePath,
			"total":     len(hits),
			"results":   hits,
		})
	})))

	mux.Handle("POST /api/mp/episode/download", csrf.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !requireMPAction(w, r) {
			return
		}
		if mp == nil {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "MoviePilot 服务未就绪"})
			return
		}
		var reqBody struct {
			Token        string `json:"token"`
			Index        int    `json:"index"`
			SavePath     string `json:"save_path"`
			ClearHistory bool   `json:"clear_history"`
			DeleteDest   bool   `json:"delete_dest"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&reqBody); err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "无效的请求格式"})
			return
		}
		entry, hit, ok := mp.getEpisodeSearchHit(reqBody.Token, reqBody.Index)
		if !ok {
			writeJSONResponse(w, http.StatusNotFound, map[string]any{"ok": false, "error": "检索结果已过期或不存在，请重新检索"})
			return
		}
		savePath := strings.TrimSpace(reqBody.SavePath)
		if savePath == "" {
			savePath = entry.SavePath
		}
		client, _, err := mp.clientFromConfig(r.Context(), nil)
		if err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
		defer cancel()

		cleared := 0
		if reqBody.ClearHistory && entry.Episode > 0 {
			records, herr := client.ListEpisodeTransferHistory(ctx, entry.MediaSource, entry.MediaID, entry.Title, entry.Season, entry.Episode)
			if herr != nil {
				writeJSONResponse(w, http.StatusBadGateway, map[string]any{"ok": false, "error": "清除旧整理记录前查询失败: " + herr.Error()})
				return
			}
			for _, rec := range records {
				if derr := client.DeleteTransferHistory(ctx, rec, reqBody.DeleteDest); derr != nil {
					writeJSONResponse(w, http.StatusBadGateway, map[string]any{"ok": false, "cleared": cleared, "error": derr.Error()})
					return
				}
				cleared++
			}
		}

		msg, err := client.AddTorrentDownload(ctx, hit.RawMediaInfo, hit.RawTorrentInfo, entry.MediaSource, entry.MediaID, savePath)
		if err != nil {
			writeJSONResponse(w, http.StatusBadGateway, map[string]any{"ok": false, "cleared": cleared, "error": err.Error()})
			return
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":      true,
			"cleared": cleared,
			"message": msg,
		})
	})))
}
