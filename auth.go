package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	authCookieName    = "juhou_session"
	maxLoginFailures  = 5
	loginLockDuration = 5 * time.Minute
)

type loginAttemptState struct {
	fails       int
	lockedUntil time.Time
	lastSeen    time.Time
}

type loginRateLimiter struct {
	mu      sync.Mutex
	entries map[string]*loginAttemptState
}

func newLoginRateLimiter() *loginRateLimiter {
	return &loginRateLimiter{entries: map[string]*loginAttemptState{}}
}

func clientIPFromRequest(r *http.Request) string {
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		if first, _, ok := strings.Cut(xff, ","); ok {
			xff = first
		}
		if ip := strings.TrimSpace(xff); ip != "" {
			return ip
		}
	}
	if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); xri != "" {
		return xri
	}
	if host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr)); err == nil && host != "" {
		return host
	}
	return strings.TrimSpace(r.RemoteAddr)
}

func (l *loginRateLimiter) remainingLock(ip string, now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	st, ok := l.entries[ip]
	if !ok {
		return 0
	}
	if now.Before(st.lockedUntil) {
		return st.lockedUntil.Sub(now)
	}
	if !st.lockedUntil.IsZero() {
		st.fails = 0
		st.lockedUntil = time.Time{}
	}
	return 0
}

func (l *loginRateLimiter) recordFailure(ip string, now time.Time) (remainingAttempts int, lockFor time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.entries) > 256 {
		for k, v := range l.entries {
			if now.Sub(v.lastSeen) > 30*time.Minute && !now.Before(v.lockedUntil) {
				delete(l.entries, k)
			}
		}
	}
	st, ok := l.entries[ip]
	if !ok {
		st = &loginAttemptState{}
		l.entries[ip] = st
	}
	if !st.lockedUntil.IsZero() && !now.Before(st.lockedUntil) {
		st.fails = 0
		st.lockedUntil = time.Time{}
	}
	st.lastSeen = now
	st.fails++
	if st.fails >= maxLoginFailures {
		st.lockedUntil = now.Add(loginLockDuration)
		return 0, loginLockDuration
	}
	return maxLoginFailures - st.fails, 0
}

func (l *loginRateLimiter) reset(ip string) {
	l.mu.Lock()
	delete(l.entries, ip)
	l.mu.Unlock()
}

func formatLockDuration(d time.Duration) string {
	secs := int((d + time.Second - 1) / time.Second)
	if secs <= 0 {
		return "1 秒"
	}
	mins := secs / 60
	rem := secs % 60
	if mins > 0 && rem > 0 {
		return fmt.Sprintf("%d 分 %d 秒", mins, rem)
	}
	if mins > 0 {
		return fmt.Sprintf("%d 分钟", mins)
	}
	return fmt.Sprintf("%d 秒", rem)
}

func authSessionToken(password string) string {
	mac := hmac.New(sha256.New, []byte(password))
	mac.Write([]byte("juhou-session-v1"))
	return hex.EncodeToString(mac.Sum(nil))
}

func isValidSessionCookie(r *http.Request, password string) bool {
	if password == "" {
		return true
	}
	c, err := r.Cookie(authCookieName)
	if err != nil || c.Value == "" {
		return false
	}
	want := authSessionToken(password)
	return subtle.ConstantTimeCompare([]byte(c.Value), []byte(want)) == 1
}

func setSessionCookie(w http.ResponseWriter, r *http.Request, password string) {
	if password == "" {
		return
	}
	secure := r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	http.SetCookie(w, &http.Cookie{
		Name:     authCookieName,
		Value:    authSessionToken(password),
		Path:     "/",
		MaxAge:   30 * 24 * 3600,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

func clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	secure := r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	http.SetCookie(w, &http.Cookie{
		Name:     authCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

func safeNextPath(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") {
		return "/"
	}
	return raw
}

func isPublicAuthPath(path string) bool {
	if strings.HasPrefix(path, "/fonts/") {
		return true
	}
	switch path {
	case "/healthz", "/login", "/style.css", "/showtime.css", "/drama-mark.svg", "/apple-touch-icon.png", "/favicon.ico", "/manifest.webmanifest", "/sw.js":
		return true
	default:
		return false
	}
}

func isAPIPath(path string) bool {
	return strings.HasPrefix(path, "/api/") || path == "/prefs" || path == "/refresh" || path == "/search" || path == "/upcoming"
}

var loginPageTmpl = template.Must(template.New("login").Parse(`<!doctype html>
<html lang="zh-CN">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>追光 · 访问验证</title>
  <link rel="icon" type="image/x-icon" sizes="16x16 32x32" href="/favicon.ico">
  <style>
    :root { --bg: #FAF9F5; --surface: #FFFFFF; --fg: #141413; --muted: #6B6A65; --border: #E6E4DC; --accent: #C95B34; --input-bg: #FAF9F5; --err-bg: #FCF0EA; --err-border: #F0C7B5; --err-fg: #A84426; }
    @media (prefers-color-scheme: dark) {
      :root { --bg: #161615; --surface: #20201E; --fg: #F2F0EA; --muted: #A19E95; --border: #31302C; --input-bg: #161615; --err-bg: #331B16; --err-border: #6E3325; --err-fg: #F5A38C; }
    }
    * { box-sizing: border-box; }
    body { margin: 0; min-height: 100vh; display: grid; place-items: center; padding: 20px; background: var(--bg); color: var(--fg); font-family: -apple-system, BlinkMacSystemFont, "PingFang SC", "Helvetica Neue", sans-serif; }
    .card { width: 100%; max-width: 360px; padding: 26px 24px; border-radius: 16px; background: var(--surface); border: 1px solid var(--border); box-shadow: 0 8px 30px rgba(0,0,0,.12); }
    .brand { display: flex; align-items: center; gap: 9px; margin-bottom: 14px; font-size: 18px; font-weight: 700; }
    p { margin: 0 0 18px; font-size: 13px; line-height: 1.5; color: var(--muted); }
    label { display: grid; gap: 6px; font-size: 12.5px; font-weight: 600; margin-bottom: 14px; }
    input { width: 100%; height: 42px; padding: 0 12px; border-radius: 10px; border: 1px solid var(--border); background: var(--input-bg); color: var(--fg); font: inherit; font-size: 16px; outline: none; }
    input:focus { border-color: var(--fg); }
    button { width: 100%; height: 42px; border: 0; border-radius: 10px; background: var(--fg); color: var(--bg); font: inherit; font-size: 14.5px; font-weight: 600; cursor: pointer; }
    button:hover { opacity: .9; }
    .err { margin: 0 0 14px; padding: 9px 11px; border-radius: 9px; background: var(--err-bg); border: 1px solid var(--err-border); color: var(--err-fg); font-size: 12.5px; }
  </style>
</head>
<body>
  <main class="card">
    <div class="brand"><img src="/drama-mark.svg" width="24" height="24" alt=""><span>追光</span></div>
    <p>已开启访问密码保护，请输入口令继续。</p>
    {{if .Error}}<div class="err">{{.Error}}</div>{{end}}
    <form method="post" action="/login">
      <input type="hidden" name="next" value="{{.Next}}">
      <label>
        <span>访问密码</span>
        <input type="password" name="password" autocomplete="current-password" autofocus required>
      </label>
      <button type="submit">进入追光</button>
    </form>
  </main>
</body>
</html>`))

func registerAuthRoutes(mux *http.ServeMux, cfg *configStore) {
	limiter := newLoginRateLimiter()

	mux.HandleFunc("GET /login", func(w http.ResponseWriter, r *http.Request) {
		pwd, _ := cfg.EffectiveAuthPassword()
		next := safeNextPath(r.URL.Query().Get("next"))
		if pwd == "" || isValidSessionCookie(r, pwd) {
			http.Redirect(w, r, next, http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_ = loginPageTmpl.Execute(w, struct{ Next, Error string }{Next: next})
	})

	mux.HandleFunc("POST /login", func(w http.ResponseWriter, r *http.Request) {
		pwd, _ := cfg.EffectiveAuthPassword()
		next := safeNextPath(r.FormValue("next"))
		if pwd == "" {
			http.Redirect(w, r, next, http.StatusFound)
			return
		}
		ip := clientIPFromRequest(r)
		now := time.Now()
		if rem := limiter.remainingLock(ip, now); rem > 0 {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusTooManyRequests)
			_ = loginPageTmpl.Execute(w, struct{ Next, Error string }{
				Next:  next,
				Error: fmt.Sprintf("密码输错次数过多，已临时锁定，请 %s 后再试。", formatLockDuration(rem)),
			})
			return
		}
		given := r.FormValue("password")
		if subtle.ConstantTimeCompare([]byte(given), []byte(pwd)) != 1 {
			left, lockedFor := limiter.recordFailure(ip, now)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			if lockedFor > 0 {
				w.WriteHeader(http.StatusTooManyRequests)
				_ = loginPageTmpl.Execute(w, struct{ Next, Error string }{
					Next:  next,
					Error: fmt.Sprintf("密码连续输错 %d 次，已锁定 %s。", maxLoginFailures, formatLockDuration(lockedFor)),
				})
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
			_ = loginPageTmpl.Execute(w, struct{ Next, Error string }{
				Next:  next,
				Error: fmt.Sprintf("访问密码不正确（还可尝试 %d 次）。", left),
			})
			return
		}
		limiter.reset(ip)
		setSessionCookie(w, r, pwd)
		http.Redirect(w, r, next, http.StatusFound)
	})

	csrf := http.NewCrossOriginProtection()
	mux.Handle("POST /logout", csrf.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		clearSessionCookie(w, r)
		http.Redirect(w, r, "/login", http.StatusFound)
	})))
}

func authMiddleware(cfg *configStore, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pwd, _ := cfg.EffectiveAuthPassword()
		if pwd == "" || isPublicAuthPath(r.URL.Path) || isValidSessionCookie(r, pwd) {
			next.ServeHTTP(w, r)
			return
		}
		if isAPIPath(r.URL.Path) {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "请先登录后再操作"})
			return
		}
		target := r.URL.RequestURI()
		http.Redirect(w, r, "/login?next="+url.QueryEscape(safeNextPath(target)), http.StatusFound)
	})
}
