package main

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/atomjaylee/juhou/internal/emby"
)

var reSafeEmbyID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,80}$`)

func registerEmbyBannerRoutes(mux *http.ServeMux, db *sql.DB, em *embyManager) {
	if db != nil {
		_, _ = db.Exec(`CREATE TABLE IF NOT EXISTS emby_banner_backup (
			library_id TEXT PRIMARY KEY,
			content_type TEXT NOT NULL,
			data BLOB NOT NULL,
			updated_at INTEGER NOT NULL
		)`)
	}

	hasBackup := func(libraryID string) bool {
		if db == nil || libraryID == "" {
			return false
		}
		var n int
		return db.QueryRow(`SELECT COUNT(1) FROM emby_banner_backup WHERE library_id = ? AND length(data)>0`, libraryID).Scan(&n) == nil && n > 0
	}

	// 1. List Emby media folders with current cover proxy URL and backup status
	mux.HandleFunc("GET /api/emby/libraries", func(w http.ResponseWriter, r *http.Request) {
		if em == nil {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "Emby 服务未就绪"})
			return
		}
		client, _, err := em.clientFromConfig(r.Context(), nil)
		if err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		folders, err := client.ListMediaFolders(ctx)
		if err != nil {
			writeJSONResponse(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		type libEntry struct {
			ID             string `json:"id"`
			Name           string `json:"name"`
			CollectionType string `json:"collection_type,omitempty"`
			ImageURL       string `json:"image_url,omitempty"`
			HasBackup      bool   `json:"has_backup"`
		}
		out := make([]libEntry, 0, len(folders))
		for _, f := range folders {
			imgURL := ""
			if f.PrimaryImageTag != "" {
				imgURL = "/api/emby/image/" + f.ID + "?type=Primary&maxWidth=640&tag=" + f.PrimaryImageTag
			}
			out = append(out, libEntry{
				ID:             f.ID,
				Name:           f.Name,
				CollectionType: f.CollectionType,
				ImageURL:       imgURL,
				HasBackup:      hasBackup(f.ID),
			})
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":        true,
			"libraries": out,
		})
	})

	// 2. List candidate posters inside a library (supports ?random=1&limit=24)
	mux.HandleFunc("GET /api/emby/libraries/{id}/posters", func(w http.ResponseWriter, r *http.Request) {
		libID := strings.TrimSpace(r.PathValue("id"))
		if !reSafeEmbyID.MatchString(libID) {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "无效的媒体库 ID"})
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
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if limit <= 0 || limit > 40 {
			limit = 24
		}
		random := r.URL.Query().Get("random") == "1"
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		items, err := client.ListFolderPosters(ctx, libID, limit, random)
		if err != nil {
			writeJSONResponse(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		type posterEntry struct {
			ID       string `json:"id"`
			Name     string `json:"name"`
			Year     int    `json:"year,omitempty"`
			ImageURL string `json:"image_url"`
		}
		out := make([]posterEntry, 0, len(items))
		for _, it := range items {
			out = append(out, posterEntry{
				ID:       it.ID,
				Name:     it.Name,
				Year:     it.Year,
				ImageURL: "/api/emby/image/" + it.ID + "?type=Primary&maxWidth=480&tag=" + it.PrimaryImageTag,
			})
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":      true,
			"posters": out,
		})
	})

	// 3. Same-origin Emby image proxy (prevents Canvas CORS tainting)
	mux.HandleFunc("GET /api/emby/image/{id}", func(w http.ResponseWriter, r *http.Request) {
		itemID := strings.TrimSpace(r.PathValue("id"))
		if !reSafeEmbyID.MatchString(itemID) {
			http.Error(w, "invalid id", http.StatusBadRequest)
			return
		}
		if em == nil {
			http.Error(w, "emby unavailable", http.StatusServiceUnavailable)
			return
		}
		client, _, err := em.clientFromConfig(r.Context(), nil)
		if err != nil {
			http.Error(w, "emby not configured", http.StatusBadRequest)
			return
		}
		imgType := strings.TrimSpace(r.URL.Query().Get("type"))
		if imgType != "Primary" && imgType != "Backdrop" {
			imgType = "Primary"
		}
		maxWidth, _ := strconv.Atoi(r.URL.Query().Get("maxWidth"))
		if maxWidth <= 0 || maxWidth > 1920 {
			maxWidth = 600
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		data, ct, err := client.FetchItemImage(ctx, itemID, imgType, maxWidth)
		if err != nil || len(data) == 0 {
			http.NotFound(w, r)
			return
		}
		if ct == "" {
			ct = http.DetectContentType(data)
		}
		w.Header().Set("Content-Type", ct)
		if r.URL.Query().Get("tag") != "" {
			w.Header().Set("Cache-Control", "private, max-age=86400")
		} else {
			w.Header().Set("Cache-Control", "no-store")
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = w.Write(data)
	})

	// 4. Upload generated PNG banner to Emby (auto-backs up original cover once)
	requireAction := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Header.Get("X-Juhou-Action") != "1" {
			writeJSONResponse(w, http.StatusForbidden, map[string]any{"ok": false, "error": "缺少操作校验头"})
			return false
		}
		return true
	}
	csrf := http.NewCrossOriginProtection()
	mux.Handle("POST /api/emby/libraries/{id}/banner", csrf.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !requireAction(w, r) {
			return
		}
		libID := strings.TrimSpace(r.PathValue("id"))
		if !reSafeEmbyID.MatchString(libID) {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "无效的媒体库 ID"})
			return
		}
		if em == nil {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "Emby 服务未就绪"})
			return
		}
		var body struct {
			ImageBase64 string `json:"image_base64"`
			ContentType string `json:"content_type"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 12<<20)).Decode(&body); err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "无效的图片请求格式"})
			return
		}
		rawB64 := strings.TrimSpace(body.ImageBase64)
		ct := strings.TrimSpace(body.ContentType)
		if strings.HasPrefix(rawB64, "data:") {
			if comma := strings.IndexByte(rawB64, ','); comma > 0 {
				meta := rawB64[5:comma]
				if semi := strings.IndexByte(meta, ';'); semi > 0 {
					ct = meta[:semi]
				}
				rawB64 = rawB64[comma+1:]
			}
		}
		if ct != "image/png" && ct != "image/jpeg" && ct != "image/webp" {
			ct = "image/png"
		}
		imgBytes, err := base64.StdEncoding.DecodeString(rawB64)
		if err != nil || len(imgBytes) < 100 || len(imgBytes) > 8<<20 {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "图片编码无效或超出大小限制"})
			return
		}

		client, _, err := em.clientFromConfig(r.Context(), nil)
		if err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()

		// Save original Emby cover once before first overwrite
		if !hasBackup(libID) {
			origBytes, origCT, err := client.FetchItemImage(ctx, libID, "Primary", 0)
			if err != nil && !errors.Is(err, emby.ErrImageNotFound) {
				writeJSONResponse(w, http.StatusBadGateway, map[string]any{"ok": false, "error": "原封面读取失败，已停止覆盖"})
				return
			}
			if err == nil {
				if origCT == "" {
					origCT = http.DetectContentType(origBytes)
				}
				if db != nil {
					_, err = db.ExecContext(ctx, `INSERT INTO emby_banner_backup (library_id, content_type, data, updated_at) VALUES (?, ?, ?, ?) ON CONFLICT(library_id) DO NOTHING`, libID, origCT, origBytes, time.Now().Unix())
				}
				if err != nil || !hasBackup(libID) {
					writeJSONResponse(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "原封面备份失败，已停止覆盖"})
					return
				}
			}
		}

		if err := client.UploadItemImage(ctx, libID, "Primary", ct, imgBytes); err != nil {
			writeJSONResponse(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":         true,
			"has_backup": hasBackup(libID),
			"image_url":  "/api/emby/image/" + libID + "?type=Primary&maxWidth=640&t=" + strconv.FormatInt(time.Now().UnixMilli(), 36),
			"message":    "已成功应用到 Emby 媒体库封面",
		})
	})))

	// 5. Restore original backed-up Emby cover
	mux.Handle("POST /api/emby/libraries/{id}/banner/restore", csrf.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !requireAction(w, r) {
			return
		}
		libID := strings.TrimSpace(r.PathValue("id"))
		if !reSafeEmbyID.MatchString(libID) {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "无效的媒体库 ID"})
			return
		}
		if db == nil || em == nil {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "服务未就绪"})
			return
		}
		var origCT string
		var origData []byte
		if err := db.QueryRow(`SELECT content_type, data FROM emby_banner_backup WHERE library_id = ?`, libID).Scan(&origCT, &origData); err != nil || len(origData) == 0 {
			writeJSONResponse(w, http.StatusNotFound, map[string]any{"ok": false, "error": "未找到该媒体库的原封面备份"})
			return
		}
		client, _, err := em.clientFromConfig(r.Context(), nil)
		if err != nil {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		if err := client.UploadItemImage(ctx, libID, "Primary", origCT, origData); err != nil {
			writeJSONResponse(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":        true,
			"image_url": "/api/emby/image/" + libID + "?type=Primary&maxWidth=640&t=" + strconv.FormatInt(time.Now().UnixMilli(), 36),
			"message":   "已还原 Emby 原封面",
		})
	})))
}
