package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/atomjaylee/juhou/internal/emby"
)

func (m *embyManager) LoadConfig(ctx context.Context) (emby.Config, string, error) {
	stored := map[string]string{}
	fromDB := false
	if m.db != nil {
		rows, err := m.db.QueryContext(ctx, `SELECT key, value FROM app_setting WHERE key IN ('emby_url', 'emby_api_key')`)
		if err != nil {
			return emby.Config{}, "", err
		}
		defer rows.Close()
		for rows.Next() {
			var k, v string
			if err := rows.Scan(&k, &v); err != nil {
				return emby.Config{}, "", err
			}
			stored[k] = v
			if strings.TrimSpace(v) != "" {
				fromDB = true
			}
		}
		if err := rows.Err(); err != nil {
			return emby.Config{}, "", err
		}
	}

	var fileCfg embyFileConfig
	fromFile := false
	if m.config != nil {
		fileCfg = m.config.Snapshot().Emby
		if strings.TrimSpace(fileCfg.URL) != "" || strings.TrimSpace(fileCfg.APIKey) != "" {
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

	cfg := emby.Config{
		BaseURL: pick(fileCfg.URL, "emby_url", "EMBY_URL"),
		APIKey:  pick(fileCfg.APIKey, "emby_api_key", "EMBY_API_KEY"),
		HTTP:    m.httpClient,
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

type embyConfigPatch struct {
	URL         string `json:"url"`
	APIKey      string `json:"api_key"`
	ClearSecret bool   `json:"clear_secret"`
	Disconnect  bool   `json:"disconnect"`
}

func (m *embyManager) SaveConfig(ctx context.Context, patch embyConfigPatch) error {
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
		if _, err := tx.ExecContext(ctx, `DELETE FROM app_setting WHERE key IN ('emby_url', 'emby_api_key')`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM source_snapshot WHERE id = ?`, embySnapshotID); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		if m.config != nil {
			if err := m.config.Update(func(c *appConfig) {
				c.Emby = embyFileConfig{}
			}); err != nil {
				return err
			}
		}
		m.mu.Lock()
		m.serverName = ""
		m.version = ""
		m.items = nil
		m.episodesBySeries = map[string][]emby.EpisodeInfo{}
		m.index = nil
		m.seriesCount = 0
		m.movieCount = 0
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
	normalizedURL, err := emby.NormalizeURL(nextURL)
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

	if err := upsert("emby_url", normalizedURL); err != nil {
		return err
	}
	if patch.ClearSecret {
		if _, err := tx.ExecContext(ctx, `DELETE FROM app_setting WHERE key = 'emby_api_key'`); err != nil {
			return err
		}
	}
	if key := strings.TrimSpace(patch.APIKey); key != "" {
		if err := upsert("emby_api_key", key); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if m.config != nil {
		nextAPIKey := existing.APIKey
		if patch.ClearSecret {
			nextAPIKey = ""
		}
		if key := strings.TrimSpace(patch.APIKey); key != "" {
			nextAPIKey = key
		}
		if err := m.config.Update(func(c *appConfig) {
			c.Emby = embyFileConfig{
				URL:    normalizedURL,
				APIKey: nextAPIKey,
			}
		}); err != nil {
			return err
		}
	}
	return nil
}

func (m *embyManager) clientFromConfig(ctx context.Context, override *embyConfigPatch) (*emby.Client, emby.Config, error) {
	saved, _, err := m.LoadConfig(ctx)
	if err != nil {
		return nil, emby.Config{}, err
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
	}
	cfg.HTTP = m.httpClient
	client, err := emby.NewClient(cfg)
	return client, cfg, err
}
