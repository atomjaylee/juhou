package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
	"github.com/atomjaylee/juhou/internal/jobs"
	"github.com/atomjaylee/juhou/internal/moviepilot"
)

type embyConfigPublicPayload struct {
	Configured  bool   `json:"configured"`
	URL         string `json:"url"`
	HasAPIKey   bool   `json:"has_api_key"`
	Source      string `json:"source"`
	Status      string `json:"status"`
	ServerName  string `json:"server_name,omitempty"`
	Version     string `json:"version,omitempty"`
	LastSync    string `json:"last_sync,omitempty"`
	LastError   string `json:"last_error,omitempty"`
	SeriesCount int    `json:"series_count"`
	MovieCount  int    `json:"movie_count"`
}

func (m *embyManager) publicPayload(ctx context.Context) embyConfigPublicPayload {
	cfg, source, _ := m.LoadConfig(ctx)
	state := m.State(ctx)
	lastSync := ""
	if !state.LastSync.IsZero() {
		lastSync = state.LastSync.In(catalog.Beijing).Format("01月02日 15:04")
	}
	return embyConfigPublicPayload{
		Configured:  state.Configured,
		URL:         cfg.BaseURL,
		HasAPIKey:   strings.TrimSpace(cfg.APIKey) != "",
		Source:      source,
		Status:      state.Status,
		ServerName:  state.ServerName,
		Version:     state.Version,
		LastSync:    lastSync,
		LastError:   state.LastError,
		SeriesCount: state.SeriesCount,
		MovieCount:  state.MovieCount,
	}
}

func registerEmbyRoutes(mux *http.ServeMux, em *embyManager, mp *mpManager) {
	csrf := http.NewCrossOriginProtection()
	requireAction := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Header.Get("X-Juhou-Action") != "1" {
			http.Error(w, "action header required", http.StatusForbidden)
			return false
		}
		return true
	}
	mpSubs := func(ctx context.Context) []moviepilot.Subscription {
		if mp == nil {
			return nil
		}
		return mp.State(ctx).Subs
	}

	mux.HandleFunc("GET /api/emby/config", func(w http.ResponseWriter, r *http.Request) {
		if em == nil {
			writeJSONResponse(w, http.StatusOK, embyConfigPublicPayload{Status: "unconfigured"})
			return
		}
		writeJSONResponse(w, http.StatusOK, em.publicPayload(r.Context()))
	})

	mux.Handle("POST /api/emby/config", csrf.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !requireAction(w, r) {
			return
		}
		if em == nil {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "Emby 服务未就绪"})
			return
		}
		var patch embyConfigPatch
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&patch); err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "无效的请求格式"})
			return
		}
		if err := em.SaveConfig(r.Context(), patch); err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		pending := false
		if !patch.Disconnect {
			subs := mpSubs(r.Context())
			done := make(chan struct{})
			if !em.background.Go("emby config sync", func(ctx context.Context) {
				defer close(done)
				_ = em.syncLibrary(ctx, subs, true)
			}) {
				http.Error(w, "shutting down", http.StatusServiceUnavailable)
				return
			}
			select {
			case <-done:
			case <-time.After(8 * time.Second):
				pending = true
			case <-r.Context().Done():
			}
		}
		p := em.publicPayload(r.Context())
		if pending {
			p.Status = "pending"
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":           true,
			"configured":   p.Configured,
			"url":          p.URL,
			"has_api_key":  p.HasAPIKey,
			"source":       p.Source,
			"status":       p.Status,
			"server_name":  p.ServerName,
			"version":      p.Version,
			"last_sync":    p.LastSync,
			"last_error":   p.LastError,
			"series_count": p.SeriesCount,
			"movie_count":  p.MovieCount,
		})
	})))

	mux.Handle("POST /api/emby/test", csrf.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !requireAction(w, r) {
			return
		}
		if em == nil {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "Emby 服务未就绪"})
			return
		}
		var patch embyConfigPatch
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&patch); err != nil && !errors.Is(err, io.EOF) {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "无效的请求格式"})
			return
		}
		client, _, err := em.clientFromConfig(r.Context(), &patch)
		if err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		res, err := client.Test(ctx)
		if err != nil {
			writeJSONResponse(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":           true,
			"server_name":  res.ServerName,
			"version":      res.Version,
			"series_count": res.SeriesCount,
			"movie_count":  res.MovieCount,
		})
	})))

	mux.Handle("POST /api/emby/sync", csrf.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !requireAction(w, r) {
			return
		}
		if em == nil {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "Emby 服务未就绪"})
			return
		}
		em.mu.RLock()
		recentSync := em.status == "ok" && !em.lastSync.IsZero() && em.now().Sub(em.lastSync) < embyManualSyncCooldown
		em.mu.RUnlock()
		var syncErr error
		if !recentSync {
			subs := mpSubs(r.Context())
			done := make(chan error, 1)
			if !em.background.Go("emby sync", func(ctx context.Context) {
				done <- jobs.Run("emby following", func() error { return em.SyncFollowing(ctx, subs) })
			}) {
				http.Error(w, "shutting down", http.StatusServiceUnavailable)
				return
			}
			select {
			case syncErr = <-done:
			case <-time.After(10 * time.Second):
				writeJSONResponse(w, http.StatusAccepted, map[string]any{"ok": true, "pending": true})
				return
			case <-r.Context().Done():
				return
			}
		}
		p := em.publicPayload(r.Context())
		if syncErr != nil {
			writeJSONResponse(w, http.StatusOK, map[string]any{
				"ok":           false,
				"series_count": p.SeriesCount,
				"movie_count":  p.MovieCount,
				"last_sync":    p.LastSync,
				"error":        syncErr.Error(),
			})
			return
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":           true,
			"server_name":  p.ServerName,
			"series_count": p.SeriesCount,
			"movie_count":  p.MovieCount,
			"last_sync":    p.LastSync,
			"error":        "",
		})
	})))

	mux.Handle("POST /api/emby/refresh", csrf.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !requireAction(w, r) {
			return
		}
		if em == nil {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "Emby 服务未就绪"})
			return
		}
		var reqBody struct {
			ItemID string `json:"item_id"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&reqBody); err != nil && !errors.Is(err, io.EOF) {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "无效的请求格式"})
			return
		}
		client, _, err := em.clientFromConfig(r.Context(), nil)
		if err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		rCtx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
		defer cancel()
		if err := client.RefreshLibrary(rCtx, reqBody.ItemID); err != nil {
			writeJSONResponse(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		if strings.TrimSpace(reqBody.ItemID) != "" {
			_ = em.RefreshSeriesEpisodes(r.Context(), reqBody.ItemID)
		} else {
			subs := mpSubs(r.Context())
			em.background.Go("emby refresh", func(ctx context.Context) { _ = em.SyncNow(ctx, subs) })
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":      true,
			"message": "已通知 Emby 扫描媒体库并刷新缓存",
		})
	})))
}
