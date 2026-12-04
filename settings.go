package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/atomjaylee/juhou/internal/fanart"
	"github.com/atomjaylee/juhou/internal/tmdb"
)

type settingsService struct {
	config *configStore
	tmdb   *tmdb.Client
	fanart *fanart.Client
	tasks  refreshTasks
	mp     *mpManager
	em     *embyManager
}

type settingsViewState struct {
	ConfigPath       string
	TMDBConfigured   bool
	TMDBSource       string
	TMDBTokenMask    string
	FanartConfigured bool
	FanartSaved      bool
	MPSource         string
	MPUsername       string
	MPHasAPIKey      bool
	MPHasPassword    bool
	EmbySource       string
	EmbyHasAPIKey    bool
	AuthEnabled      bool
	AuthSource       string
}

func maskSecret(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if len(s) <= 8 {
		return "••••"
	}
	return s[:4] + "••••" + s[len(s)-4:]
}

func (s *settingsService) currentTMDB() (token, source string) {
	if s != nil && s.config != nil {
		if tok, src := s.config.EffectiveTMDBToken(); tok != "" {
			return tok, src
		}
	}
	if s != nil && s.tmdb != nil && s.tmdb.HasToken() {
		return "configured", "env"
	}
	return "", ""
}

func (s *settingsService) viewState(ctx context.Context) settingsViewState {
	var st settingsViewState
	if s == nil {
		return st
	}
	if s.config != nil {
		st.ConfigPath = s.config.Path()
		st.FanartSaved = s.config.Snapshot().Fanart.ClientKey != ""
	}
	st.FanartConfigured = s.config.EffectiveFanartKeys().Configured()
	if tok, src := s.currentTMDB(); tok != "" {
		st.TMDBConfigured = true
		st.TMDBSource = src
		if tok != "configured" {
			st.TMDBTokenMask = maskSecret(tok)
		}
	}
	if s.mp != nil {
		if cfg, src, err := s.mp.LoadConfig(ctx); err == nil {
			st.MPSource = src
			st.MPUsername = cfg.Username
			st.MPHasAPIKey = cfg.APIKey != ""
			st.MPHasPassword = cfg.Password != ""
		}
	}
	if s.em != nil {
		if cfg, src, err := s.em.LoadConfig(ctx); err == nil {
			st.EmbySource = src
			st.EmbyHasAPIKey = cfg.APIKey != ""
		}
	}
	if pwd, src := s.config.EffectiveAuthPassword(); pwd != "" {
		st.AuthEnabled = true
		st.AuthSource = src
	}
	return st
}

func (s *settingsService) wakeTMDBTasks() {
	if s == nil || s.tasks == nil {
		return
	}
	for _, id := range []string{
		calendarSource.id,
		overseasCalendarSource.id,
		digitalSource.id,
		overseasDigitalSource.id,
		trendingMovieSource.id,
	} {
		if task := s.tasks[id]; task != nil {
			task.wakeNow()
		}
	}
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func registerSettingsRoutes(mux *http.ServeMux, svc *settingsService) {
	if svc == nil {
		return
	}
	csrf := http.NewCrossOriginProtection()

	mux.HandleFunc("GET /api/settings", func(w http.ResponseWriter, r *http.Request) {
		st := svc.viewState(r.Context())
		writeJSON(w, http.StatusOK, map[string]any{
			"config_path":       st.ConfigPath,
			"tmdb_configured":   st.TMDBConfigured,
			"tmdb_source":       st.TMDBSource,
			"tmdb_token_mask":   st.TMDBTokenMask,
			"fanart_configured": st.FanartConfigured,
		})
	})

	mux.Handle("POST /api/settings/tmdb/test", csrf.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ReadToken string `json:"read_token"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&body); err != nil && err != io.EOF {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求格式无效"})
			return
		}
		tok := strings.TrimSpace(body.ReadToken)
		if tok == "" && svc.config != nil {
			tok, _ = svc.config.EffectiveTMDBToken()
		}
		client := svc.tmdb
		if client == nil {
			client = &tmdb.Client{HTTP: &http.Client{Timeout: 8 * time.Second}}
		}
		testCtx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		if err := client.ValidateToken(testCtx, tok); err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})))

	mux.Handle("POST /api/settings/tmdb", csrf.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ReadToken string `json:"read_token"`
			Clear     bool   `json:"clear"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求格式无效"})
			return
		}
		if body.Clear {
			if svc.config != nil {
				if err := svc.config.Update(func(c *appConfig) {
					c.TMDB.ReadToken = ""
				}); err != nil {
					writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "写入配置文件失败：" + err.Error()})
					return
				}
			}
			var effective, src string
			if svc.config != nil {
				effective, src = svc.config.EffectiveTMDBToken()
			}
			if svc.tmdb != nil {
				svc.tmdb.SetToken(effective)
			}
			if effective != "" {
				svc.wakeTMDBTasks()
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":         true,
				"configured": effective != "",
				"source":     src,
			})
			return
		}

		tok := strings.TrimSpace(body.ReadToken)
		if tok == "" {
			// Keep existing token if user submitted without changing it.
			tok, _ = svc.currentTMDB()
		}
		if tok == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请填写 TMDB Read Access Token"})
			return
		}
		if svc.config != nil {
			if err := svc.config.Update(func(c *appConfig) {
				c.TMDB.ReadToken = tok
			}); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "写入配置文件失败：" + err.Error()})
				return
			}
		}
		if svc.tmdb != nil {
			svc.tmdb.SetToken(tok)
		}
		svc.wakeTMDBTasks()
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":         true,
			"configured": true,
			"source":     "file",
			"token_mask": maskSecret(tok),
		})
	})))

	mux.Handle("POST /api/settings/fanart", csrf.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Juhou-Action") != "1" {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "请求缺少操作标记"})
			return
		}
		var body struct {
			ClientKey string `json:"client_key"`
			Clear     bool   `json:"clear"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<12)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求格式无效"})
			return
		}
		if svc.config == nil || svc.fanart == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "Fanart.tv 配置未就绪"})
			return
		}
		key := strings.TrimSpace(body.ClientKey)
		if body.Clear {
			key = ""
		} else {
			if key == "" {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请填写 Fanart.tv 个人 API Key"})
				return
			}
			keys := svc.config.EffectiveFanartKeys()
			keys.Personal = key
			ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			defer cancel()
			if err := svc.fanart.Validate(ctx, keys); err != nil {
				writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
				return
			}
		}
		if err := svc.config.Update(func(c *appConfig) { c.Fanart.ClientKey = key }); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "写入 Fanart.tv 配置失败"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "configured": svc.config.EffectiveFanartKeys().Configured()})
	})))

	mux.Handle("POST /api/settings/auth", csrf.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Password string `json:"password"`
			Clear    bool   `json:"clear"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求格式无效"})
			return
		}
		if body.Clear {
			if svc.config != nil {
				if err := svc.config.Update(func(c *appConfig) {
					c.Auth.Password = ""
				}); err != nil {
					writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "写入配置文件失败：" + err.Error()})
					return
				}
			}
			clearSessionCookie(w, r)
			effective, src := svc.config.EffectiveAuthPassword()
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":      true,
				"enabled": effective != "",
				"source":  src,
			})
			return
		}
		pwd := strings.TrimSpace(body.Password)
		if len(pwd) < 4 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "访问密码至少需要 4 位字符"})
			return
		}
		if svc.config != nil {
			if err := svc.config.Update(func(c *appConfig) {
				c.Auth.Password = pwd
			}); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "写入配置文件失败：" + err.Error()})
				return
			}
		}
		setSessionCookie(w, r, pwd)
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":      true,
			"enabled": true,
			"source":  "file",
		})
	})))
}

func buildSettingsView(ctx context.Context, svc *settingsService, mpState mpViewState, emState embyViewState) pageView {
	view := pageView{
		Settings: true,
	}
	applyMoviePilotStatus(&view, mpState, "")
	applyEmbyStatus(&view, emState, "")
	if svc != nil {
		st := svc.viewState(ctx)
		view.ConfigPath = st.ConfigPath
		view.TMDBConfigured = st.TMDBConfigured
		view.TMDBSource = st.TMDBSource
		view.TMDBTokenMask = st.TMDBTokenMask
		view.FanartConfigured = st.FanartConfigured
		view.FanartSaved = st.FanartSaved
		view.MPSource = st.MPSource
		view.MPUsername = st.MPUsername
		view.EmbySource = st.EmbySource
		view.AuthEnabled = st.AuthEnabled
		view.AuthSource = st.AuthSource
	}
	return view
}
