package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/atomjaylee/juhou/internal/fanart"
)

const (
	defaultMoviePanDetailURL = "https://re0.me/tmdb/movie/{tmdbid}"
	defaultMoviePanSearchURL = "https://re0.me/search?tab=media&query={title}&page=1&type=movie"
)

type appConfig struct {
	TMDB       tmdbFileConfig       `json:"tmdb"`
	Fanart     fanartFileConfig     `json:"fanart,omitempty"`
	MoviePilot moviepilotFileConfig `json:"moviepilot"`
	Emby       embyFileConfig       `json:"emby"`
	Auth       authFileConfig       `json:"auth,omitempty"`
}

type authFileConfig struct {
	Password string `json:"password,omitempty"`
}

type tmdbFileConfig struct {
	ReadToken string `json:"read_token,omitempty"`
}

type fanartFileConfig struct {
	ClientKey string `json:"client_key,omitempty"`
}

type moviepilotFileConfig struct {
	URL      string `json:"url,omitempty"`
	APIKey   string `json:"api_key,omitempty"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
}

type embyFileConfig struct {
	URL    string `json:"url,omitempty"`
	APIKey string `json:"api_key,omitempty"`
}

type configStore struct {
	path string
	mu   sync.RWMutex
	cfg  appConfig
}

func loadConfigStore(path string) (*configStore, error) {
	s := &configStore{path: strings.TrimSpace(path)}
	if s.path == "" {
		return s, nil
	}
	data, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return s, nil
		}
		return nil, err
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return s, nil
	}
	if err := json.Unmarshal(data, &s.cfg); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *configStore) Path() string {
	if s == nil {
		return ""
	}
	return s.path
}

func (s *configStore) Snapshot() appConfig {
	if s == nil {
		return appConfig{}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg
}

func (s *configStore) Update(fn func(*appConfig)) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.cfg
	fn(&next)
	if s.path != "" {
		if err := writeConfigFileAtomic(s.path, next); err != nil {
			return err
		}
	}
	s.cfg = next
	return nil
}

func writeConfigFileAtomic(path string, cfg appConfig) error {
	dir := filepath.Dir(path)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(dir, ".config-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

func (s *configStore) EffectiveTMDBToken() (token, source string) {
	if s != nil {
		cfg := s.Snapshot()
		if v := strings.TrimSpace(cfg.TMDB.ReadToken); v != "" {
			return v, "file"
		}
	}
	if v := strings.TrimSpace(os.Getenv("TMDB_READ_TOKEN")); v != "" {
		return v, "env"
	}
	return "", ""
}

func (s *configStore) EffectiveFanartKeys() fanart.Keys {
	personal := strings.TrimSpace(s.Snapshot().Fanart.ClientKey)
	if personal == "" {
		personal = strings.TrimSpace(os.Getenv("FANART_CLIENT_KEY"))
	}
	return fanart.Keys{Project: strings.TrimSpace(os.Getenv("FANART_API_KEY")), Personal: personal}
}

func (s *configStore) EffectiveAuthPassword() (password, source string) {
	if s != nil {
		if v := strings.TrimSpace(s.Snapshot().Auth.Password); v != "" {
			return v, "file"
		}
	}
	if v := strings.TrimSpace(os.Getenv("JUHOU_PASSWORD")); v != "" {
		return v, "env"
	}
	return "", ""
}
