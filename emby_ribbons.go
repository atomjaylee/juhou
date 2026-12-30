package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/atomjaylee/juhou/internal/emby"
	"github.com/atomjaylee/juhou/internal/jobs"
)

func registerEmbyRibbonRoutes(mux *http.ServeMux, db *sql.DB, em *embyManager) {
	requireAction := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Header.Get("X-Juhou-Action") != "1" {
			writeJSONResponse(w, http.StatusForbidden, map[string]any{"ok": false, "error": "缺少操作校验头"})
			return false
		}
		return true
	}
	csrf := http.NewCrossOriginProtection()

	svc := newRibbonService(db, em)
	// 0. Serve embedded lossless 4K / Blu-ray header strips for exact browser preview
	mux.HandleFunc("GET /api/emby/ribbons/bar/{kind}", func(w http.ResponseWriter, r *http.Request) {
		kind := strings.TrimSpace(r.PathValue("kind"))
		data, err := emby.RibbonBarPNG(kind)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "public, max-age=86400")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = w.Write(data)
	})

	thumbSlot := make(chan struct{}, 3)
	// 1. List movies in the 原盘 library with auto-detected ribbon status (fast thumbnail scan)
	mux.HandleFunc("GET /api/emby/ribbons/items", func(w http.ResponseWriter, r *http.Request) {
		if em == nil {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "Emby 服务未就绪"})
			return
		}
		client, _, err := em.clientFromConfig(r.Context(), nil)
		if err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		start, _ := strconv.Atoi(r.URL.Query().Get("start"))
		if start < 0 {
			start = 0
		}
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if limit <= 0 || limit > 60 {
			limit = 30
		}

		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()

		libID, libName, err := resolveDiscLibrary(ctx, client)
		if err != nil {
			writeJSONResponse(w, http.StatusNotFound, map[string]any{"ok": false, "error": err.Error()})
			return
		}

		items, total, err := client.ListLibraryMovies(ctx, libID, start, limit)
		if err != nil {
			writeJSONResponse(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
			return
		}

		type ribbonItemView struct {
			ID              string `json:"id"`
			Name            string `json:"name"`
			Year            int    `json:"year,omitempty"`
			FileHint        string `json:"file_hint,omitempty"`
			SuggestedRibbon string `json:"suggested_ribbon"`
			CurrentRibbon   string `json:"current_ribbon"`
			HasBackup       bool   `json:"has_backup"`
			ImageURL        string `json:"image_url"`
			FullImageURL    string `json:"full_image_url"`
		}

		out := make([]ribbonItemView, len(items))

		var wg sync.WaitGroup
		for i, it := range items {
			imgURL := "/api/emby/image/" + it.ID + "?type=Primary&maxWidth=320"
			fullURL := "/api/emby/image/" + it.ID + "?type=Primary&maxWidth=640"
			if it.PrimaryImageTag != "" {
				imgURL += "&tag=" + it.PrimaryImageTag
				fullURL += "&tag=" + it.PrimaryImageTag
			}
			out[i] = ribbonItemView{
				ID:              it.ID,
				Name:            it.Name,
				Year:            it.Year,
				FileHint:        path.Base(strings.ReplaceAll(it.Path, "\\", "/")),
				SuggestedRibbon: it.SuggestedRibbon,
				HasBackup:       svc.hasBackup(it.ID),
				ImageURL:        imgURL,
				FullImageURL:    fullURL,
			}
			if it.PrimaryImageTag == "" {
				continue
			}
			wg.Add(1)
			go func(idx int, itemID string) {
				defer wg.Done()
				defer jobs.Recover("ribbon thumbnail", nil)
				select {
				case thumbSlot <- struct{}{}:
					defer func() { <-thumbSlot }()
				case <-ctx.Done():
					return
				}
				thumb, _, err := client.FetchItemImageSized(ctx, itemID, 240)
				if err == nil && len(thumb) > 0 {
					out[idx].CurrentRibbon = emby.DetectThumbnailRibbon(thumb)
				}
			}(i, it.ID)
		}
		wg.Wait()

		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":           true,
			"library_id":   libID,
			"library_name": libName,
			"total":        total,
			"start":        start,
			"limit":        limit,
			"items":        out,
		})
	})

	// 2. Apply ribbons to one or more explicit items
	mux.Handle("POST /api/emby/ribbons/apply", csrf.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !requireAction(w, r) {
			return
		}
		if em == nil {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "Emby 服务未就绪"})
			return
		}
		client, _, err := em.clientFromConfig(r.Context(), nil)
		if err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		var req struct {
			Items []struct {
				ID     string `json:"id"`
				Ribbon string `json:"ribbon"`
			} `json:"items"`
			Force bool `json:"force"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&req); err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "请求格式无效"})
			return
		}
		if len(req.Items) == 0 {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "请选择至少一部影片"})
			return
		}
		if len(req.Items) > 60 {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "单次最多处理 60 部影片，整库处理请使用全库补全"})
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), 120*time.Second)
		defer cancel()

		type applyResult struct {
			ID       string `json:"id"`
			Ribbon   string `json:"ribbon"`
			Status   string `json:"status"`
			ImageURL string `json:"image_url,omitempty"`
			Error    string `json:"error,omitempty"`
		}
		results := make([]applyResult, len(req.Items))
		applied, skipped, failed := 0, 0, 0
		nowTag := strconv.FormatInt(time.Now().UnixNano(), 10)

		for i, item := range req.Items {
			id, ribbon := strings.TrimSpace(item.ID), strings.TrimSpace(item.Ribbon)
			status, err := jobs.Call("ribbon stamp", func() (string, error) { return svc.stampOne(ctx, client, id, ribbon, req.Force) })
			if err != nil {
				status = "failed"
			}
			res := applyResult{ID: id, Ribbon: ribbon, Status: status}
			if err != nil {
				res.Error = err.Error()
			}
			if status == "applied" {
				res.ImageURL = "/api/emby/image/" + id + "?type=Primary&maxWidth=320&v=" + nowTag
			}
			results[i] = res
			switch status {
			case "applied":
				applied++
			case "skipped":
				skipped++
			default:
				failed++
			}
		}

		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":      true,
			"applied": applied,
			"skipped": skipped,
			"failed":  failed,
			"results": results,
			"message": fmt.Sprintf("完成：新增打标 %d 部，跳过已有 %d 部%s", applied, skipped, func() string {
				if failed > 0 {
					return fmt.Sprintf("，失败 %d 部", failed)
				}
				return ""
			}()),
		})
	})))

	mux.HandleFunc("GET /api/emby/ribbons/config", func(w http.ResponseWriter, r *http.Request) {
		svc.autoMu.Lock()
		snap := svc.autoState
		svc.autoMu.Unlock()
		snap.Enabled = svc.loadAutoEnabled()
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":           true,
			"auto_stamp":   snap.Enabled,
			"running":      snap.Running,
			"last_run_at":  snap.LastRunAt,
			"last_applied": snap.LastApplied,
			"last_scanned": snap.LastScanned,
			"last_error":   snap.LastError,
		})
	})

	mux.Handle("POST /api/emby/ribbons/config", csrf.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !requireAction(w, r) {
			return
		}
		var req struct {
			AutoStamp bool `json:"auto_stamp"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "无效的请求格式"})
			return
		}
		if err := svc.saveAutoEnabled(req.AutoStamp); err != nil {
			writeJSONResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		svc.autoMu.Lock()
		svc.autoState.Enabled = req.AutoStamp
		svc.autoMu.Unlock()
		if req.AutoStamp && em != nil {
			em.background.Go("auto stamp", func(ctx context.Context) { svc.runAutoStamp(ctx, 50) })
		}
		msg := "已关闭新片自动打标"
		if req.AutoStamp {
			msg = "已开启新片自动打标，正在后台检查最近入库原盘"
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":         true,
			"auto_stamp": req.AutoStamp,
			"message":    msg,
		})
	})))

	mux.HandleFunc("GET /api/emby/ribbons/job", func(w http.ResponseWriter, r *http.Request) {
		svc.jobMu.Lock()
		snap := svc.jobState
		svc.jobMu.Unlock()
		writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true, "job": snap})
	})

	mux.Handle("POST /api/emby/ribbons/apply-library", csrf.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !requireAction(w, r) {
			return
		}
		if em == nil {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "Emby 服务未就绪"})
			return
		}
		client, _, err := em.clientFromConfig(r.Context(), nil)
		if err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		ctxResolve, cancelResolve := context.WithTimeout(r.Context(), 10*time.Second)
		libID, _, err := resolveDiscLibrary(ctxResolve, client)
		cancelResolve()
		if err != nil {
			writeJSONResponse(w, http.StatusNotFound, map[string]any{"ok": false, "error": err.Error()})
			return
		}

		if current, err := svc.startBatch(client, libID); err != nil {
			if current.Running {
				writeJSONResponse(w, http.StatusConflict, map[string]any{"ok": false, "error": err.Error(), "job": current})
			} else {
				http.Error(w, "shutting down", http.StatusServiceUnavailable)
			}
			return
		}
		writeJSONResponse(w, http.StatusAccepted, map[string]any{"ok": true, "message": "已启动全库扫描打标"})
	})))

	// 4. Restore original untagged poster from backup
	mux.Handle("POST /api/emby/ribbons/restore", csrf.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !requireAction(w, r) {
			return
		}
		if em == nil {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "Emby 服务未就绪"})
			return
		}
		client, _, err := em.clientFromConfig(r.Context(), nil)
		if err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		var req struct {
			ID string `json:"id"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "请求格式无效"})
			return
		}
		itemID := strings.TrimSpace(req.ID)
		if !reSafeEmbyID.MatchString(itemID) {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "无效的项目 ID"})
			return
		}
		data, ct, ok := svc.loadBackup(itemID)
		if !ok {
			writeJSONResponse(w, http.StatusNotFound, map[string]any{"ok": false, "error": "没有该影片的原海报备份"})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		if err := client.UploadItemImage(ctx, itemID, "Primary", ct, data); err != nil {
			writeJSONResponse(w, http.StatusBadGateway, map[string]any{"ok": false, "error": "还原上传失败：" + err.Error()})
			return
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":        true,
			"image_url": "/api/emby/image/" + itemID + "?type=Primary&maxWidth=320&v=" + strconv.FormatInt(time.Now().UnixNano(), 10),
			"message":   "已还原原始海报",
		})
	})))
}
