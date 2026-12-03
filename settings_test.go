package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atomjaylee/juhou/internal/tmdb"
)

func TestConfigStorePersistenceAndPrecedence(t *testing.T) {
	t.Setenv("TMDB_READ_TOKEN", "env-token-12345678")

	cfgPath := filepath.Join(t.TempDir(), "config", "config.json")
	store, err := loadConfigStore(cfgPath)
	if err != nil {
		t.Fatalf("load empty config store: %v", err)
	}
	if tok, src := store.EffectiveTMDBToken(); tok != "env-token-12345678" || src != "env" {
		t.Fatalf("expected env fallback, got token=%q source=%q", tok, src)
	}

	if err := store.Update(func(c *appConfig) {
		c.TMDB.ReadToken = "file-token-99999999"
	}); err != nil {
		t.Fatalf("update config store: %v", err)
	}

	reloaded, err := loadConfigStore(cfgPath)
	if err != nil {
		t.Fatalf("reload config store: %v", err)
	}
	if tok, src := reloaded.EffectiveTMDBToken(); tok != "file-token-99999999" || src != "file" {
		t.Fatalf("expected file override, got token=%q source=%q", tok, src)
	}

	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("read written config.json: %v", err)
	}
	if !strings.Contains(string(raw), "file-token-99999999") {
		t.Fatalf("expected config.json to contain saved token, got: %s", raw)
	}
}

func TestSettingsHotReloadTMDB(t *testing.T) {
	t.Setenv("TMDB_READ_TOKEN", "")

	db, err := openDB(":memory:")
	if err != nil {
		t.Fatalf("openDB: %v", err)
	}
	defer db.Close()

	cfgPath := filepath.Join(t.TempDir(), "config.json")
	store, err := loadConfigStore(cfgPath)
	if err != nil {
		t.Fatalf("loadConfigStore: %v", err)
	}

	client := &tmdb.Client{
		HTTP: &http.Client{
			Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.Header.Get("Authorization") == "Bearer valid-jwt-token-1234" {
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": []string{"application/json"}},
						Body:       io.NopCloser(strings.NewReader(`{"success":true}`)),
					}, nil
				}
				return &http.Response{
					StatusCode: http.StatusUnauthorized,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"success":false}`)),
				}, nil
			}),
		},
	}

	now := func() time.Time { return time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC) }
	tasks := refreshTasks{
		calendarSource.id:        newRefreshTask(now()),
		overseasCalendarSource.id: newRefreshTask(now()),
		digitalSource.id:         newRefreshTask(now()),
		overseasDigitalSource.id: newRefreshTask(now()),
	}
	for _, id := range []string{calendarSource.id, overseasCalendarSource.id, digitalSource.id, overseasDigitalSource.id} {
		tasks[id].enabled = client.HasToken
	}

	if !tasks[calendarSource.id].isDisabled() {
		t.Fatal("expected TMDB calendar task to start disabled")
	}

	mp := newMPManager(db, now)
	mp.SetConfigStore(store)
	em := newEmbyManager(db, now)
	em.SetConfigStore(store)

	svc := &settingsService{
		config: store,
		tmdb:   client,
		tasks:  tasks,
		mp:     mp,
		em:     em,
	}
	h := handlerWithSettings(db, now, tasks, nil, "", mp, em, svc)

	// 1. /settings redirects to /?view=settings
	wRedir := httptest.NewRecorder()
	h.ServeHTTP(wRedir, httptest.NewRequest(http.MethodGet, "/settings", nil))
	if wRedir.Code != http.StatusFound || wRedir.Header().Get("Location") != "/?view=settings" {
		t.Fatalf("expected /settings redirect, got %d %q", wRedir.Code, wRedir.Header().Get("Location"))
	}

	// 2. /?view=settings renders unified settings page
	wPage := httptest.NewRecorder()
	h.ServeHTTP(wPage, httptest.NewRequest(http.MethodGet, "/?view=settings", nil))
	if wPage.Code != http.StatusOK {
		t.Fatalf("/?view=settings returned %d", wPage.Code)
	}
	body := wPage.Body.String()
	for _, want := range []string{"系统设置", "tmdb-setup-form", "mp-setup-form", "emby-setup-form"} {
		if !strings.Contains(body, want) {
			t.Errorf("/?view=settings missing %q", want)
		}
	}

	// 3. Test invalid token rejected
	wBad := httptest.NewRecorder()
	h.ServeHTTP(wBad, httptest.NewRequest(http.MethodPost, "/api/settings/tmdb/test", bytes.NewBufferString(`{"read_token":"bad-token"}`)))
	if wBad.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 for invalid token, got %d: %s", wBad.Code, wBad.Body.String())
	}

	// 4. Test valid token accepted
	wGood := httptest.NewRecorder()
	h.ServeHTTP(wGood, httptest.NewRequest(http.MethodPost, "/api/settings/tmdb/test", bytes.NewBufferString(`{"read_token":"valid-jwt-token-1234"}`)))
	if wGood.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid token, got %d: %s", wGood.Code, wGood.Body.String())
	}

	// 5. Save token -> hot-reload enables TMDB tasks and wakes them immediately
	wSave := httptest.NewRecorder()
	h.ServeHTTP(wSave, httptest.NewRequest(http.MethodPost, "/api/settings/tmdb", bytes.NewBufferString(`{"read_token":"valid-jwt-token-1234"}`)))
	if wSave.Code != http.StatusOK {
		t.Fatalf("save TMDB token returned %d: %s", wSave.Code, wSave.Body.String())
	}
	if !client.HasToken() || tasks[calendarSource.id].isDisabled() {
		t.Fatal("expected TMDB client and tasks to be enabled immediately after save")
	}
	select {
	case <-tasks[calendarSource.id].wake:
	default:
		t.Fatal("expected TMDB calendar task to be woken immediately on hot-reload")
	}

	// 6. Save MP and Emby config also persists into config.json
	if err := mp.SaveConfig(context.Background(), mpConfigPatch{URL: "http://127.0.0.1:3000", APIKey: "mp-secret-key"}); err != nil {
		t.Fatalf("mp.SaveConfig: %v", err)
	}
	if err := em.SaveConfig(context.Background(), embyConfigPatch{URL: "http://127.0.0.1:8096", APIKey: "emby-secret-key"}); err != nil {
		t.Fatalf("em.SaveConfig: %v", err)
	}

	var persisted appConfig
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("read config.json: %v", err)
	}
	if err := json.Unmarshal(raw, &persisted); err != nil {
		t.Fatalf("unmarshal config.json: %v", err)
	}
	if persisted.TMDB.ReadToken != "valid-jwt-token-1234" {
		t.Errorf("persisted TMDB token = %q", persisted.TMDB.ReadToken)
	}
	if persisted.MoviePilot.URL != "http://127.0.0.1:3000" || persisted.MoviePilot.APIKey != "mp-secret-key" {
		t.Errorf("persisted MP = %+v", persisted.MoviePilot)
	}
	if persisted.Emby.URL != "http://127.0.0.1:8096" || persisted.Emby.APIKey != "emby-secret-key" {
		t.Errorf("persisted Emby = %+v", persisted.Emby)
	}

	// 7. Clear TMDB token -> disables tasks again
	wClear := httptest.NewRecorder()
	h.ServeHTTP(wClear, httptest.NewRequest(http.MethodPost, "/api/settings/tmdb", bytes.NewBufferString(`{"clear":true}`)))
	if wClear.Code != http.StatusOK {
		t.Fatalf("clear TMDB token returned %d: %s", wClear.Code, wClear.Body.String())
	}
	if client.HasToken() || !tasks[calendarSource.id].isDisabled() {
		t.Fatal("expected TMDB client and tasks to be disabled after clearing token")
	}
}

func TestOptionalAuthProtection(t *testing.T) {
	t.Setenv("JUHOU_PASSWORD", "")

	db, err := openDB(":memory:")
	if err != nil {
		t.Fatalf("openDB: %v", err)
	}
	defer db.Close()

	cfgPath := filepath.Join(t.TempDir(), "config.json")
	store, err := loadConfigStore(cfgPath)
	if err != nil {
		t.Fatalf("loadConfigStore: %v", err)
	}

	now := func() time.Time { return time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC) }
	svc := &settingsService{config: store}
	h := handlerWithSettings(db, now, nil, nil, "", nil, nil, svc)

	// 1. Disabled by default: / returns 200 without login.
	wOpen := httptest.NewRecorder()
	h.ServeHTTP(wOpen, httptest.NewRequest(http.MethodGet, "/", nil))
	if wOpen.Code != http.StatusOK {
		t.Fatalf("expected 200 when auth disabled, got %d", wOpen.Code)
	}

	// 2. Enable password via API -> returns session cookie for current browser.
	wSet := httptest.NewRecorder()
	h.ServeHTTP(wSet, httptest.NewRequest(http.MethodPost, "/api/settings/auth", bytes.NewBufferString(`{"password":"my-secret-pass"}`)))
	if wSet.Code != http.StatusOK {
		t.Fatalf("set auth password failed: %d %s", wSet.Code, wSet.Body.String())
	}
	cookies := wSet.Result().Cookies()
	if len(cookies) == 0 || cookies[0].Name != authCookieName {
		t.Fatalf("expected session cookie after setting password, got %+v", cookies)
	}

	// 3. Unauthenticated browser request redirects to /login; API returns 401; /healthz remains 200.
	wAnon := httptest.NewRecorder()
	h.ServeHTTP(wAnon, httptest.NewRequest(http.MethodGet, "/?tab=movies", nil))
	if wAnon.Code != http.StatusFound || !strings.HasPrefix(wAnon.Header().Get("Location"), "/login?next=") {
		t.Fatalf("expected redirect to /login, got %d %q", wAnon.Code, wAnon.Header().Get("Location"))
	}
	wAPI := httptest.NewRecorder()
	h.ServeHTTP(wAPI, httptest.NewRequest(http.MethodGet, "/api/settings", nil))
	if wAPI.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on unauthenticated API, got %d", wAPI.Code)
	}
	wHealth := httptest.NewRecorder()
	h.ServeHTTP(wHealth, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if wHealth.Code != http.StatusOK {
		t.Fatalf("expected /healthz to stay 200, got %d", wHealth.Code)
	}

	// 4. Request with valid session cookie succeeds.
	reqAuth := httptest.NewRequest(http.MethodGet, "/api/settings", nil)
	reqAuth.AddCookie(cookies[0])
	wAuthed := httptest.NewRecorder()
	h.ServeHTTP(wAuthed, reqAuth)
	if wAuthed.Code != http.StatusOK {
		t.Fatalf("expected 200 with valid session cookie, got %d", wAuthed.Code)
	}

	// 5. POST /login with wrong password returns 401; right password sets cookie and redirects.
	reqWrong := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader("password=wrong&next=/"))
	reqWrong.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	wWrong := httptest.NewRecorder()
	h.ServeHTTP(wWrong, reqWrong)
	if wWrong.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for wrong password, got %d", wWrong.Code)
	}

	reqRight := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader("password=my-secret-pass&next=/?tab=movies"))
	reqRight.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	wRight := httptest.NewRecorder()
	h.ServeHTTP(wRight, reqRight)
	if wRight.Code != http.StatusFound || wRight.Header().Get("Location") != "/?tab=movies" {
		t.Fatalf("expected login redirect to /?tab=movies, got %d %q", wRight.Code, wRight.Header().Get("Location"))
	}
}

func TestLoginBruteForceRateLimit(t *testing.T) {
	t.Setenv("JUHOU_PASSWORD", "strong-pass")

	db, err := openDB(":memory:")
	if err != nil {
		t.Fatalf("openDB: %v", err)
	}
	defer db.Close()

	now := func() time.Time { return time.Date(2026, 12, 3, 15, 0, 0, 0, time.UTC) }
	svc := &settingsService{}
	h := handlerWithSettings(db, now, nil, nil, "", nil, nil, svc)

	postLogin := func(ip, pwd string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader("password="+pwd+"&next=/"))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.RemoteAddr = ip + ":12345"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}

	// First 4 failures return 401; 5th failure locks IP and returns 429.
	for i := 1; i <= 4; i++ {
		if w := postLogin("10.0.0.9", "wrong"); w.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: expected 401, got %d", i, w.Code)
		}
	}
	if w := postLogin("10.0.0.9", "wrong"); w.Code != http.StatusTooManyRequests {
		t.Fatalf("attempt 5: expected 429 lockout, got %d", w.Code)
	}
	// Even correct password is blocked while locked for that IP.
	if w := postLogin("10.0.0.9", "strong-pass"); w.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 while locked, got %d", w.Code)
	}
	// Another IP is unaffected and can log in cleanly.
	if w := postLogin("10.0.0.10", "strong-pass"); w.Code != http.StatusFound {
		t.Fatalf("expected different IP to succeed (302), got %d", w.Code)
	}
}
