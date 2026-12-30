package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/atomjaylee/juhou/internal/emby"
	"github.com/atomjaylee/juhou/internal/jobs"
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

type ribbonAutoState struct {
	Enabled     bool   `json:"auto_stamp"`
	Running     bool   `json:"running"`
	LastRunAt   int64  `json:"last_run_at,omitempty"`
	LastApplied int    `json:"last_applied"`
	LastScanned int    `json:"last_scanned"`
	LastError   string `json:"last_error,omitempty"`
}

const ribbonAutoSettingKey = "emby_ribbon_auto"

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
		return db.QueryRow(`SELECT COUNT(1) FROM emby_ribbon_backup WHERE item_id = ? AND length(data)>0`, itemID).Scan(&n) == nil && n > 0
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

	// All manual, library and automatic jobs share the same memory budget.
	stampSlot := make(chan struct{}, 1)
	// stampOne stamps a single Emby movie poster with the given ribbon ("4k" or "bluray").
	// Returns status: "applied" | "skipped" | "failed"
	stampOne := func(ctx context.Context, client *emby.Client, itemID, ribbonKind string, force bool) (string, error) {
		if !reSafeEmbyID.MatchString(itemID) {
			return "failed", fmt.Errorf("无效的项目 ID")
		}
		if ribbonKind != emby.Ribbon4K && ribbonKind != emby.RibbonBluRay {
			return "failed", fmt.Errorf("不支持的横标类型: %s", ribbonKind)
		}

		select {
		case stampSlot <- struct{}{}:
			defer func() { <-stampSlot }()
		case <-ctx.Done():
			return "failed", ctx.Err()
		}
		if err := ctx.Err(); err != nil {
			return "failed", err
		}
		var sourceBytes []byte
		var sourceCT string
		if orig, ct, ok := loadBackup(itemID); ok {
			// Re-stamp cleanly from original untagged backup
			force = true
			sourceBytes = orig
			sourceCT = ct
		} else {
			raw, ct, err := client.FetchItemImageSized(ctx, itemID, 0)
			if err != nil {
				return "failed", err
			}
			sourceBytes = raw
			sourceCT = ct
		}

		stamped, outCT, err := emby.StampIfNeeded(sourceBytes, ribbonKind, force)
		if err != nil {
			return "failed", err
		}
		if stamped == nil {
			return "skipped", nil
		}
		if db == nil {
			return "failed", fmt.Errorf("数据库未就绪，已停止覆盖")
		}
		_, err = db.ExecContext(ctx, `INSERT INTO emby_ribbon_backup (item_id,content_type,data,ribbon_kind,updated_at)
            VALUES (?,?,?,?,?) ON CONFLICT(item_id) DO UPDATE SET
            ribbon_kind=excluded.ribbon_kind, updated_at=excluded.updated_at`,
			itemID, sourceCT, sourceBytes, ribbonKind, time.Now().Unix())
		if err != nil || !hasBackup(itemID) {
			return "failed", fmt.Errorf("原海报备份失败，已停止覆盖")
		}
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
				status, err := jobs.Call("ribbon stamp", func() (string, error) { return stampOne(ctx, client, id, ribbon, req.Force) })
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

	// 3. Background whole-library scan & stamp job + auto-stamp on Emby sync
	var jobMu sync.Mutex
	var jobState ribbonBatchJobState
	var autoMu sync.Mutex
	var autoState ribbonAutoState

	loadAutoEnabled := func() bool {
		if db == nil {
			return false
		}
		var v string
		if err := db.QueryRow(`SELECT value FROM app_setting WHERE key = ?`, ribbonAutoSettingKey).Scan(&v); err != nil {
			return false
		}
		return strings.TrimSpace(v) == "1"
	}

	saveAutoEnabled := func(enabled bool) error {
		if db == nil {
			return fmt.Errorf("数据库未就绪")
		}
		val := "0"
		if enabled {
			val = "1"
		}
		nowStr := time.Now().UTC().Format(time.RFC3339)
		_, err := db.Exec(`INSERT INTO app_setting (key, value, updated_at) VALUES (?, ?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, ribbonAutoSettingKey, val, nowStr)
		return err
	}

	runAutoStamp := func(parentCtx context.Context, recentLimit int) {
		if em == nil || !loadAutoEnabled() {
			return
		}
		jobMu.Lock()
		batchBusy := jobState.Running
		jobMu.Unlock()
		if batchBusy {
			return
		}
		autoMu.Lock()
		if autoState.Running {
			autoMu.Unlock()
			return
		}
		autoState.Enabled = true
		autoState.Running = true
		autoState.LastError = ""
		autoMu.Unlock()

		defer func() {
			autoMu.Lock()
			autoState.Running = false
			autoState.LastRunAt = time.Now().Unix()
			autoMu.Unlock()
		}()

		ctx, cancel := context.WithTimeout(parentCtx, 3*time.Minute)
		defer cancel()
		client, _, err := em.clientFromConfig(ctx, nil)
		if err != nil {
			autoMu.Lock()
			autoState.LastError = err.Error()
			autoMu.Unlock()
			return
		}
		libID, _, err := resolveDiscLibrary(ctx, client)
		if err != nil {
			autoMu.Lock()
			autoState.LastError = err.Error()
			autoMu.Unlock()
			return
		}
		if recentLimit <= 0 || recentLimit > 100 {
			recentLimit = 50
		}
		items, _, err := client.ListLibraryMovies(ctx, libID, 0, recentLimit)
		if err != nil {
			autoMu.Lock()
			autoState.LastError = err.Error()
			autoMu.Unlock()
			return
		}

		scanned, applied := 0, 0
		for _, it := range items {
			if ctx.Err() != nil {
				return
			}
			if it.PrimaryImageTag == "" {
				continue
			}
			scanned++
			if hasBackup(it.ID) {
				continue
			}
			thumb, _, err := client.FetchItemImageSized(ctx, it.ID, 240)
			if err == nil && emby.DetectThumbnailRibbon(thumb) != "" {
				continue
			}
			status, _ := stampOne(ctx, client, it.ID, it.SuggestedRibbon, false)
			if status == "applied" {
				applied++
			}
		}

		autoMu.Lock()
		autoState.LastScanned = scanned
		autoState.LastApplied = applied
		autoMu.Unlock()
		if applied > 0 {
			log.Printf("emby auto-ribbon: stamped %d new disc movie(s) (scanned %d)", applied, scanned)
		}
	}

	if em != nil {
		em.SetOnSync(func(ctx context.Context) {
			runAutoStamp(ctx, 50)
		})
	}

	mux.HandleFunc("GET /api/emby/ribbons/config", func(w http.ResponseWriter, r *http.Request) {
		autoMu.Lock()
		snap := autoState
		autoMu.Unlock()
		snap.Enabled = loadAutoEnabled()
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
		if err := saveAutoEnabled(req.AutoStamp); err != nil {
			writeJSONResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		autoMu.Lock()
		autoState.Enabled = req.AutoStamp
		autoMu.Unlock()
		if req.AutoStamp {
			if em != nil {
				em.background.Go("auto stamp", func(ctx context.Context) { runAutoStamp(ctx, 50) })
			}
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

		if !em.background.Go("library stamp", func(parent context.Context) {
			var failure error
			defer func() {
				jobMu.Lock()
				defer jobMu.Unlock()
				jobState.Running = false
				jobState.Current = ""
				jobState.DoneAt = time.Now().Unix()
				if failure != nil {
					jobState.Error = failure.Error()
				}
			}()
			defer jobs.Recover("library stamp", &failure)
			ctx, cancel := context.WithTimeout(parent, 20*time.Minute)
			defer cancel()

			const pageSize = 100
			start := 0
			for {
				items, total, err := client.ListLibraryMovies(ctx, libID, start, pageSize)
				if err != nil {
					failure = err
					return
				}
				jobMu.Lock()
				jobState.Total = total
				jobMu.Unlock()

				if len(items) == 0 {
					break
				}
				for _, it := range items {
					if ctx.Err() != nil {
						failure = ctx.Err()
						return
					}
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
					if err == nil && emby.DetectThumbnailRibbon(thumb) != "" {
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

		}) {
			jobMu.Lock()
			jobState.Running = false
			jobMu.Unlock()
			http.Error(w, "shutting down", http.StatusServiceUnavailable)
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
