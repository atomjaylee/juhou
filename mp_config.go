package main

import (
	"context"
	"errors"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/atomjaylee/juhou/internal/moviepilot"
)

func (m *mpManager) LoadConfig(ctx context.Context) (moviepilot.Config, string, error) {
	stored := map[string]string{}
	fromDB := false
	if m.db != nil {
		rows, err := m.db.QueryContext(ctx, `SELECT key, value FROM app_setting WHERE key IN ('mp_url', 'mp_api_key', 'mp_username', 'mp_password')`)
		if err != nil {
			return moviepilot.Config{}, "", err
		}
		defer rows.Close()
		for rows.Next() {
			var k, v string
			if err := rows.Scan(&k, &v); err != nil {
				return moviepilot.Config{}, "", err
			}
			stored[k] = v
			if strings.TrimSpace(v) != "" {
				fromDB = true
			}
		}
		if err := rows.Err(); err != nil {
			return moviepilot.Config{}, "", err
		}
	}

	var fileCfg moviepilotFileConfig
	fromFile := false
	if m.config != nil {
		fileCfg = m.config.Snapshot().MoviePilot
		if strings.TrimSpace(fileCfg.URL) != "" || strings.TrimSpace(fileCfg.APIKey) != "" || strings.TrimSpace(fileCfg.Username) != "" || fileCfg.Password != "" {
			fromFile = true
		}
	}

	pick := func(fileVal, dbKey, envKey string) string {
		if v := strings.TrimSpace(fileVal); v != "" {
			return v
		}
		if v := strings.TrimSpace(stored[dbKey]); v != "" {
			return v
		}
		return strings.TrimSpace(os.Getenv(envKey))
	}

	cfg := moviepilot.Config{
		BaseURL:  pick(fileCfg.URL, "mp_url", "MOVIEPILOT_URL"),
		APIKey:   pick(fileCfg.APIKey, "mp_api_key", "MOVIEPILOT_API_KEY"),
		Username: pick(fileCfg.Username, "mp_username", "MOVIEPILOT_USERNAME"),
		Password: fileCfg.Password,
		HTTP:     m.httpClient,
	}
	if cfg.Password == "" {
		cfg.Password = stored["mp_password"]
	}
	if cfg.Password == "" {
		cfg.Password = os.Getenv("MOVIEPILOT_PASSWORD")
	}

	source := ""
	if cfg.Configured() {
		if fromFile {
			source = "file"
		} else if fromDB {
			source = "db"
		} else {
			source = "env"
		}
	}
	return cfg, source, nil
}

type mpConfigPatch struct {
	URL         string `json:"url"`
	APIKey      string `json:"api_key"`
	Username    string `json:"username"`
	Password    string `json:"password"`
	ClearSecret bool   `json:"clear_secret"`
	Disconnect  bool   `json:"disconnect"`
}

func validateMPURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("MoviePilot 地址不能为空")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", errors.New("MoviePilot 地址格式无效")
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "http" && scheme != "https") || u.Host == "" {
		return "", errors.New("MoviePilot 地址需包含 http:// 或 https://")
	}
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawQuery = ""
	u.Fragment = ""
	return strings.TrimRight(u.String(), "/"), nil
}

func (m *mpManager) SaveConfig(ctx context.Context, patch mpConfigPatch) error {
	if m.db == nil {
		return errors.New("database unavailable")
	}
	stamp := m.now().UTC().Format(time.RFC3339)

	if patch.Disconnect {
		tx, err := m.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if _, err := tx.ExecContext(ctx, `DELETE FROM app_setting WHERE key IN ('mp_url', 'mp_api_key', 'mp_username', 'mp_password')`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM source_snapshot WHERE id = ?`, mpSnapshotID); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		if m.config != nil {
			if err := m.config.Update(func(c *appConfig) {
				c.MoviePilot = moviepilotFileConfig{}
			}); err != nil {
				return err
			}
		}
		m.mu.Lock()
		m.subs = nil
		m.downloads = nil
		m.lastSync = time.Time{}
		m.lastErr = ""
		m.status = "unconfigured"
		m.mu.Unlock()
		return nil
	}

	existing, _, err := m.LoadConfig(ctx)
	if err != nil {
		return err
	}

	nextURL := strings.TrimSpace(patch.URL)
	if nextURL == "" {
		nextURL = existing.BaseURL
	}
	normalizedURL, err := validateMPURL(nextURL)
	if err != nil {
		return err
	}

	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	upsert := func(k, v string) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO app_setting (key, value, updated_at) VALUES (?, ?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, k, v, stamp)
		return err
	}

	if err := upsert("mp_url", normalizedURL); err != nil {
		return err
	}
	if patch.ClearSecret {
		if _, err := tx.ExecContext(ctx, `DELETE FROM app_setting WHERE key IN ('mp_api_key', 'mp_password')`); err != nil {
			return err
		}
	}
	if key := strings.TrimSpace(patch.APIKey); key != "" {
		if err := upsert("mp_api_key", key); err != nil {
			return err
		}
	}
	if user := strings.TrimSpace(patch.Username); user != "" {
		if err := upsert("mp_username", user); err != nil {
			return err
		}
	}
	if patch.Password != "" {
		if err := upsert("mp_password", patch.Password); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if m.config != nil {
		nextAPIKey := existing.APIKey
		nextUser := existing.Username
		nextPass := existing.Password
		if patch.ClearSecret {
			nextAPIKey = ""
			nextPass = ""
		}
		if key := strings.TrimSpace(patch.APIKey); key != "" {
			nextAPIKey = key
		}
		if user := strings.TrimSpace(patch.Username); user != "" {
			nextUser = user
		}
		if patch.Password != "" {
			nextPass = patch.Password
		}
		if err := m.config.Update(func(c *appConfig) {
			c.MoviePilot = moviepilotFileConfig{
				URL:      normalizedURL,
				APIKey:   nextAPIKey,
				Username: nextUser,
				Password: nextPass,
			}
		}); err != nil {
			return err
		}
	}
	return nil
}

func (m *mpManager) clientFromConfig(ctx context.Context, override *mpConfigPatch) (*moviepilot.Client, moviepilot.Config, error) {
	saved, _, err := m.LoadConfig(ctx)
	if err != nil {
		return nil, moviepilot.Config{}, err
	}
	cfg := saved
	if override != nil {
		if u := strings.TrimSpace(override.URL); u != "" {
			cfg.BaseURL = u
		}
		if k := strings.TrimSpace(override.APIKey); k != "" {
			cfg.APIKey = k
		} else if override.ClearSecret {
			cfg.APIKey = ""
		}
		if user := strings.TrimSpace(override.Username); user != "" {
			cfg.Username = user
		}
		if override.Password != "" {
			cfg.Password = override.Password
		} else if override.ClearSecret {
			cfg.Password = ""
		}
	}
	cfg.HTTP = m.httpClient
	client, err := moviepilot.NewClient(cfg)
	return client, cfg, err
}
