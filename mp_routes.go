package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
	"github.com/atomjaylee/juhou/internal/moviepilot"
)

type mpConfigPublicPayload struct {
	Configured    bool   `json:"configured"`
	URL           string `json:"url"`
	HasAPIKey     bool   `json:"has_api_key"`
	Username      string `json:"username"`
	HasPassword   bool   `json:"has_password"`
	Source        string `json:"source"`
	Status        string `json:"status"`
	LastSync      string `json:"last_sync,omitempty"`
	LastError     string `json:"last_error,omitempty"`
	SubCount      int    `json:"sub_count"`
	DownloadCount int    `json:"download_count"`
}

func (m *mpManager) publicPayload(ctx context.Context) mpConfigPublicPayload {
	cfg, source, _ := m.LoadConfig(ctx)
	state := m.State(ctx)
	lastSync := ""
	if !state.LastSync.IsZero() {
		lastSync = state.LastSync.In(catalog.Beijing).Format("01月02日 15:04")
	}
	return mpConfigPublicPayload{
		Configured:    state.Configured,
		URL:           cfg.BaseURL,
		HasAPIKey:     strings.TrimSpace(cfg.APIKey) != "",
		Username:      cfg.Username,
		HasPassword:   cfg.Password != "",
		Source:        source,
		Status:        state.Status,
		LastSync:      lastSync,
		LastError:     state.LastError,
		SubCount:      len(state.Subs),
		DownloadCount: len(state.Downloads),
	}
}

func writeJSONResponse(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

const mpTorrentSearchTimeout = 60 * time.Second

func requireMPAction(w http.ResponseWriter, r *http.Request) bool {
	if r.Header.Get("X-Juhou-Action") != "1" {
		http.Error(w, "action header required", http.StatusForbidden)
		return false
	}
	return true
}

func registerMoviePilotRoutes(mux *http.ServeMux, mp *mpManager, em *embyManager) {
	csrf := http.NewCrossOriginProtection()
	mux.HandleFunc("GET /api/mp/config", func(w http.ResponseWriter, r *http.Request) {
		if mp == nil {
			writeJSONResponse(w, http.StatusOK, mpConfigPublicPayload{Status: "unconfigured"})
			return
		}
		writeJSONResponse(w, http.StatusOK, mp.publicPayload(r.Context()))
	})

	mux.Handle("POST /api/mp/config", csrf.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !requireMPAction(w, r) {
			return
		}
		if mp == nil {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "MoviePilot 服务未就绪"})
			return
		}
		var patch mpConfigPatch
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&patch); err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "无效的请求格式"})
			return
		}
		if err := mp.SaveConfig(r.Context(), patch); err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		if !patch.Disconnect {
			_ = mp.SyncNow(r.Context())
		}
		payload := mp.publicPayload(r.Context())
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":             true,
			"configured":     payload.Configured,
			"url":            payload.URL,
			"has_api_key":    payload.HasAPIKey,
			"username":       payload.Username,
			"has_password":   payload.HasPassword,
			"source":         payload.Source,
			"status":         payload.Status,
			"last_sync":      payload.LastSync,
			"last_error":     payload.LastError,
			"sub_count":      payload.SubCount,
			"download_count": payload.DownloadCount,
		})
	})))

	mux.Handle("POST /api/mp/test", csrf.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !requireMPAction(w, r) {
			return
		}
		if mp == nil {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "MoviePilot 服务未就绪"})
			return
		}
		var patch mpConfigPatch
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&patch); err != nil && !errors.Is(err, io.EOF) {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "无效的请求格式"})
			return
		}
		client, _, err := mp.clientFromConfig(r.Context(), &patch)
		if err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		res, err := client.Test(ctx)
		if err != nil {
			writeJSONResponse(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error(), "auth_mode": res.AuthMode})
			return
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":        true,
			"version":   res.Version,
			"sub_count": res.SubscriptionCount,
			"auth_mode": res.AuthMode,
		})
	})))

	mux.Handle("POST /api/mp/sync", csrf.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !requireMPAction(w, r) {
			return
		}
		if mp == nil {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "MoviePilot 服务未就绪"})
			return
		}
		err := mp.SyncNow(r.Context())
		p := mp.publicPayload(r.Context())
		if err != nil {
			writeJSONResponse(w, http.StatusOK, map[string]any{
				"ok":             false,
				"sub_count":      p.SubCount,
				"download_count": p.DownloadCount,
				"last_sync":      p.LastSync,
				"error":          err.Error(),
			})
			return
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":             true,
			"sub_count":      p.SubCount,
			"download_count": p.DownloadCount,
			"last_sync":      p.LastSync,
			"error":          "",
		})
	})))

	mux.Handle("POST /api/mp/subscribe", csrf.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !requireMPAction(w, r) {
			return
		}
		if mp == nil {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "MoviePilot 服务未就绪"})
			return
		}
		var reqBody struct {
			TMDBID      int64  `json:"tmdbid"`
			Name        string `json:"name"`
			Year        string `json:"year"`
			Kind        string `json:"kind"`
			Season      int    `json:"season"`
			BestVersion bool   `json:"best_version"`
			Resolution  string `json:"resolution"`
			Quality     string `json:"quality"`
			Effect      string `json:"effect"`
			Include     string `json:"include"`
			Exclude     string `json:"exclude"`
			SavePath    string `json:"save_path"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&reqBody); err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "无效的请求格式"})
			return
		}
		client, _, err := mp.clientFromConfig(r.Context(), nil)
		if err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		mpType := "电视剧"
		var seasonPtr *int
		if strings.EqualFold(reqBody.Kind, "movie") || reqBody.Kind == "电影" {
			mpType = "电影"
		} else if reqBody.Season > 0 {
			s := reqBody.Season
			seasonPtr = &s
		}
		var bestPtr *int
		if reqBody.BestVersion {
			b := 1
			bestPtr = &b
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		sub, msg, err := client.AddSubscription(ctx, moviepilot.AddRequest{
			Name:        strings.TrimSpace(reqBody.Name),
			Year:        strings.TrimSpace(reqBody.Year),
			Type:        mpType,
			TMDBID:      reqBody.TMDBID,
			Season:      seasonPtr,
			Resolution:  strings.TrimSpace(reqBody.Resolution),
			Quality:     strings.TrimSpace(reqBody.Quality),
			Effect:      strings.TrimSpace(reqBody.Effect),
			Include:     strings.TrimSpace(reqBody.Include),
			Exclude:     strings.TrimSpace(reqBody.Exclude),
			SavePath:    strings.TrimSpace(reqBody.SavePath),
			BestVersion: bestPtr,
		})
		if err != nil {
			writeJSONResponse(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		_ = mp.SyncNow(r.Context())
		if sub == nil {
			idx := buildMPSubIndex(mp.State(r.Context()).Subs)
			if matched, ok := idx.match(reqBody.TMDBID, reqBody.Season, mpType == "电影"); ok {
				sub = &matched
			}
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":           true,
			"subscription": sub,
			"message":      msg,
		})
	})))

	mux.Handle("POST /api/mp/subscribe/search", csrf.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !requireMPAction(w, r) {
			return
		}
		if mp == nil {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "MoviePilot 服务未就绪"})
			return
		}
		var reqBody struct {
			ID int `json:"id"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&reqBody); err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "无效的请求格式"})
			return
		}
		nowInstant := mp.now()
		mp.epSearchMu.Lock()
		if mp.epSearchActive {
			mp.epSearchMu.Unlock()
			writeJSONResponse(w, http.StatusTooManyRequests, map[string]any{"ok": false, "error": "当前已有检索任务正在进行，请稍后再试"})
			return
		}
		if !mp.lastSubSearch.IsZero() && nowInstant.Sub(mp.lastSubSearch) < mpSubSearchCooldown {
			wait := int((mpSubSearchCooldown - nowInstant.Sub(mp.lastSubSearch) + time.Second - 1) / time.Second)
			mp.epSearchMu.Unlock()
			writeJSONResponse(w, http.StatusTooManyRequests, map[string]any{"ok": false, "error": "补搜请求过于频繁，请 " + strconv.Itoa(wait) + " 秒后再试（避免远程主机过载）"})
			return
		}
		mp.epSearchActive = true
		mp.lastSubSearch = nowInstant
		mp.epSearchMu.Unlock()
		defer func() {
			mp.epSearchMu.Lock()
			mp.epSearchActive = false
			mp.epSearchMu.Unlock()
		}()

		client, _, err := mp.clientFromConfig(r.Context(), nil)
		if err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		msg, err := client.SearchSubscription(ctx, reqBody.ID)
		if err != nil {
			writeJSONResponse(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true, "message": msg})
	})))

	mux.Handle("POST /api/mp/subscribe/delete", csrf.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !requireMPAction(w, r) {
			return
		}
		if mp == nil {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "MoviePilot 服务未就绪"})
			return
		}
		var reqBody struct {
			ID int `json:"id"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&reqBody); err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "无效的请求格式"})
			return
		}
		client, _, err := mp.clientFromConfig(r.Context(), nil)
		if err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		if err := client.DeleteSubscription(ctx, reqBody.ID); err != nil {
			writeJSONResponse(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		_ = mp.SyncNow(r.Context())
		writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true, "message": "已取消 MoviePilot 订阅"})
	})))

	mux.HandleFunc("GET /api/mp/subscribe/detail", func(w http.ResponseWriter, r *http.Request) {
		if mp == nil {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "MoviePilot 服务未就绪"})
			return
		}
		id, err := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("id")))
		if err != nil || id <= 0 {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "无效的订阅 ID"})
			return
		}
		state := mp.State(r.Context())
		var target *moviepilot.Subscription
		for i := range state.Subs {
			if state.Subs[i].ID == id {
				s := state.Subs[i]
				target = &s
				break
			}
		}
		if target == nil {
			writeJSONResponse(w, http.StatusNotFound, map[string]any{"ok": false, "error": "未找到对应的 MoviePilot 订阅"})
			return
		}

		detail := buildMPSubscriptionDetail(r.Context(), mp, em, state, *target)
		writeJSONResponse(w, http.StatusOK, detail)
	})

	mux.Handle("POST /api/mp/subscribe/status", csrf.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !requireMPAction(w, r) {
			return
		}
		if mp == nil {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "MoviePilot 服务未就绪"})
			return
		}
		var reqBody struct {
			ID    int    `json:"id"`
			State string `json:"state"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&reqBody); err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "无效的请求格式"})
			return
		}
		cleanState := strings.ToUpper(strings.TrimSpace(reqBody.State))
		if cleanState != "R" && cleanState != "S" {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "状态仅支持 R 或 S"})
			return
		}
		client, _, err := mp.clientFromConfig(r.Context(), nil)
		if err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		msg, err := client.UpdateSubscriptionStatus(ctx, reqBody.ID, cleanState)
		if err != nil {
			writeJSONResponse(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		_ = mp.SyncNow(r.Context())
		label := moviepilot.Subscription{State: cleanState}.StateLabel()
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":          true,
			"state":       cleanState,
			"state_label": label,
			"message":     msg,
		})
	})))

	mux.Handle("POST /api/mp/subscribe/update", csrf.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !requireMPAction(w, r) {
			return
		}
		if mp == nil {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "MoviePilot 服务未就绪"})
			return
		}
		var reqBody moviepilot.UpdateRequest
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&reqBody); err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "无效的请求格式"})
			return
		}
		client, _, err := mp.clientFromConfig(r.Context(), nil)
		if err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		msg, err := client.UpdateSubscription(ctx, reqBody)
		if err != nil {
			writeJSONResponse(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		_ = mp.SyncNow(r.Context())
		var updated *moviepilot.Subscription
		for _, s := range mp.State(r.Context()).Subs {
			if s.ID == reqBody.ID {
				copySub := s
				updated = &copySub
				break
			}
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":           true,
			"subscription": updated,
			"message":      msg,
		})
	})))

	registerMPEpisodeRoutes(mux, mp, csrf)
}
