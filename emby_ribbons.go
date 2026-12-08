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
)

type ribbonBatchJobState struct {
	Running   bool   `json:"running"`
	LibraryID string `json:"library_id"`
	Total     int    `json:"total"`
	Scanned   int    `json:"scanned"`
	Applied   int    `json:"applied"`
	Skipped   int    `json:"skipped"`
	Failed    int    `json:"failed"`
	Current   string `json:"current,omitempty"`
	Error     string `json:"error,omitempty"`
	DoneAt    int64  `json:"done_at,omitempty"`
}

func registerEmbyRibbonRoutes(mux *http.ServeMux, db *sql.DB, em *embyManager) {
	if db != nil {
		_, _ = db.Exec(`CREATE TABLE IF NOT EXISTS emby_ribbon_backup (
			item_id TEXT PRIMARY KEY,
			content_type TEXT NOT NULL,
			data BLOB NOT NULL,
			ribbon_kind TEXT NOT NULL DEFAULT '',
			updated_at INTEGER NOT NULL
		)`)
	}

	requireAction := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Header.Get("X-Juhou-Action") != "1" {
			writeJSONResponse(w, http.StatusForbidden, map[string]any{"ok": false, "error": "缺少操作校验头"})
			return false
		}
		return true
	}
	csrf := http.NewCrossOriginProtection()

	hasBackup := func(itemID string) bool {
		if db == nil || itemID == "" {
			return false
		}
		var n int
		return db.QueryRow(`SELECT COUNT(1) FROM emby_ribbon_backup WHERE item_id = ?`, itemID).Scan(&n) == nil && n > 0
	}

	loadBackup := func(itemID string) ([]byte, string, bool) {
		if db == nil || itemID == "" {
			return nil, "", false
		}
		var data []byte
		var ct string
		if err := db.QueryRow(`SELECT data, content_type FROM emby_ribbon_backup WHERE item_id = ?`, itemID).Scan(&data, &ct); err != nil || len(data) == 0 {
			return nil, "", false
		}
		return data, ct, true
	}

	saveBackupOnce := func(itemID, contentType string, data []byte, ribbonKind string) {
		if db == nil || itemID == "" || len(data) == 0 {
			return
		}
		_, _ = db.Exec(
			`INSERT OR IGNORE INTO emby_ribbon_backup (item_id, content_type, data, ribbon_kind, updated_at) VALUES (?, ?, ?, ?, ?)`,
			itemID, contentType, data, ribbonKind, time.Now().Unix(),
		)
		_, _ = db.Exec(
			`UPDATE emby_ribbon_backup SET ribbon_kind = ?, updated_at = ? WHERE item_id = ?`,
			ribbonKind, time.Now().Unix(), itemID,
		)
	}

	// stampOne stamps a single Emby movie poster with the given ribbon ("4k" or "bluray").
	// Returns status: "applied" | "skipped" | "failed"
	stampOne := func(ctx context.Context, client *emby.Client, itemID, ribbonKind string, force bool) (string, error) {
		if !reSafeEmbyID.MatchString(itemID) {
			return "failed", fmt.Errorf("无效的项目 ID")
		}
		if ribbonKind != emby.Ribbon4K && ribbonKind != emby.RibbonBluRay {
			return "failed", fmt.Errorf("不支持的横标类型: %s", ribbonKind)
		}

		var sourceBytes []byte
		var sourceCT string
		if orig, ct, ok := loadBackup(itemID); ok {
			// Re-stamp cleanly from original untagged backup
			sourceBytes = orig
			sourceCT = ct
		} else {
			raw, ct, err := client.FetchItemImageSized(ctx, itemID, 0)
			if err != nil {
				return "failed", err
			}
			existing := emby.DetectExistingRibbonFromBytes(raw)
			if existing != "" && !force {
				return "skipped", nil
			}
			sourceBytes = raw
			sourceCT = ct
		}

		stamped, outCT, err := emby.StampPosterRibbon(sourceBytes, ribbonKind)
		if err != nil {
			return "failed", err
		}
		saveBackupOnce(itemID, sourceCT, sourceBytes, ribbonKind)
		if err := client.UploadItemImage(ctx, itemID, "Primary", outCT, stamped); err != nil {
			return "failed", err
		}
		return "applied", nil
	}

	resolveDiscLibrary := func(ctx context.Context, client *emby.Client) (string, string, error) {
		folders, err := client.ListMediaFolders(ctx)
		if err != nil {
			return "", "", err
		}
		for _, f := range folders {
			if strings.Contains(f.Name, "原盘") {
				return f.ID, f.Name, nil
			}
		}
		for _, f := range folders {
			if strings.Contains(f.Name, "蓝光") {
				return f.ID, f.Name, nil
			}
		}
		return "", "", fmt.Errorf("未在 Emby 中找到「原盘」媒体库")
	}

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
		sem := make(chan struct{}, 6)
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
				HasBackup:       hasBackup(it.ID),
				ImageURL:        imgURL,
				FullImageURL:    fullURL,
			}
			if it.PrimaryImageTag == "" {
				continue
			}
			wg.Add(1)
			go func(idx int, itemID string) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				thumb, _, err := client.FetchItemImageSized(ctx, itemID, 240)
				if err == nil && len(thumb) > 0 {
					out[idx].CurrentRibbon = emby.DetectExistingRibbonFromBytes(thumb)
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
		var mu sync.Mutex
		applied, skipped, failed := 0, 0, 0
		sem := make(chan struct{}, 3)
		var wg sync.WaitGroup
		nowTag := strconv.FormatInt(time.Now().UnixNano(), 10)

		for i, item := range req.Items {
			wg.Add(1)
			go func(idx int, id, ribbon string) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				status, err := stampOne(ctx, client, id, ribbon, req.Force)
				res := applyResult{ID: id, Ribbon: ribbon, Status: status}
				if err != nil {
					res.Error = err.Error()
				}
				if status == "applied" {
					res.ImageURL = "/api/emby/image/" + id + "?type=Primary&maxWidth=320&v=" + nowTag
				}
				mu.Lock()
				results[idx] = res
				switch status {
				case "applied":
					applied++
				case "skipped":
					skipped++
				default:
					failed++
				}
				mu.Unlock()
			}(i, strings.TrimSpace(item.ID), strings.TrimSpace(item.Ribbon))
		}
		wg.Wait()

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

	// 3. Background whole-library scan & stamp job
	var jobMu sync.Mutex
	var jobState ribbonBatchJobState

	mux.HandleFunc("GET /api/emby/ribbons/job", func(w http.ResponseWriter, r *http.Request) {
		jobMu.Lock()
		snap := jobState
		jobMu.Unlock()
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

		jobMu.Lock()
		if jobState.Running {
			snap := jobState
			jobMu.Unlock()
			writeJSONResponse(w, http.StatusConflict, map[string]any{"ok": false, "error": "已有扫描打标任务正在运行", "job": snap})
			return
		}
		jobState = ribbonBatchJobState{
			Running:   true,
			LibraryID: libID,
		}
		jobMu.Unlock()

		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
			defer cancel()

			const pageSize = 100
			start := 0
			for {
				items, total, err := client.ListLibraryMovies(ctx, libID, start, pageSize)
				if err != nil {
					jobMu.Lock()
					jobState.Running = false
					jobState.Error = err.Error()
					jobState.DoneAt = time.Now().Unix()
					jobMu.Unlock()
					return
				}
				jobMu.Lock()
				jobState.Total = total
				jobMu.Unlock()

				if len(items) == 0 {
					break
				}
				for _, it := range items {
					jobMu.Lock()
					jobState.Current = it.Name
					jobMu.Unlock()

					if it.PrimaryImageTag == "" {
						jobMu.Lock()
						jobState.Scanned++
						jobState.Skipped++
						jobMu.Unlock()
						continue
					}
					// Fast thumbnail pre-check to avoid downloading 2MB full-res posters for already-tagged items
					thumb, _, err := client.FetchItemImageSized(ctx, it.ID, 240)
					if err == nil && emby.DetectExistingRibbonFromBytes(thumb) != "" {
						jobMu.Lock()
						jobState.Scanned++
						jobState.Skipped++
						jobMu.Unlock()
						continue
					}

					status, _ := stampOne(ctx, client, it.ID, it.SuggestedRibbon, false)
					jobMu.Lock()
					jobState.Scanned++
					switch status {
					case "applied":
						jobState.Applied++
					case "skipped":
						jobState.Skipped++
					default:
						jobState.Failed++
					}
					jobMu.Unlock()
				}
				start += len(items)
				if start >= total {
					break
				}
			}

			jobMu.Lock()
			jobState.Running = false
			jobState.Current = ""
			jobState.DoneAt = time.Now().Unix()
			jobMu.Unlock()
		}()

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
		data, ct, ok := loadBackup(itemID)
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
