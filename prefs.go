package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
)

type hiddenWork struct {
	Key   string `json:"key"`
	Title string `json:"title"`
}

type userPrefs struct {
	Follows map[string]bool
	Hidden  map[string]string
	Watched map[string]int
}

func (p userPrefs) hiddenList() []hiddenWork {
	if len(p.Hidden) == 0 {
		return nil
	}
	out := make([]hiddenWork, 0, len(p.Hidden))
	for key, title := range p.Hidden {
		out = append(out, hiddenWork{Key: key, Title: title})
	}
	slices.SortFunc(out, func(a, b hiddenWork) int {
		if c := strings.Compare(a.Title, b.Title); c != 0 {
			return c
		}
		return strings.Compare(a.Key, b.Key)
	})
	return out
}

func workKeyForItem(item catalog.Item) string {
	if item.TMDBID > 0 {
		if item.Movie {
			return "tmdb-movie:" + strconv.FormatInt(item.TMDBID, 10)
		}
		return "tmdb-tv:" + strconv.FormatInt(item.TMDBID, 10)
	}
	if item.ID != "" {
		if item.Movie {
			return "movie:" + item.ID
		}
		return "tv:" + item.ID
	}
	return "title:" + strings.TrimSpace(item.Title)
}

func readPrefs(ctx context.Context, db *sql.DB) (userPrefs, error) {
	prefs := userPrefs{
		Follows: map[string]bool{},
		Hidden:  map[string]string{},
		Watched: map[string]int{},
	}
	if db == nil {
		return prefs, nil
	}
	rows, err := db.QueryContext(ctx, `SELECT work_key, state, title, watched_ep FROM user_pref`)
	if err != nil {
		return prefs, err
	}
	defer rows.Close()
	for rows.Next() {
		var key, state, title string
		var watchedEp int
		if err := rows.Scan(&key, &state, &title, &watchedEp); err != nil {
			return prefs, err
		}
		switch state {
		case "follow":
			prefs.Follows[key] = true
			if watchedEp > 0 {
				prefs.Watched[key] = watchedEp
			}
		case "hide":
			prefs.Hidden[key] = title
		}
	}
	return prefs, rows.Err()
}

func prefsPayload(p userPrefs) struct {
	Follows []string       `json:"follows"`
	Hidden  []hiddenWork   `json:"hidden"`
	Watched map[string]int `json:"watched"`
} {
	follows := make([]string, 0, len(p.Follows))
	for k := range p.Follows {
		follows = append(follows, k)
	}
	slices.Sort(follows)
	hidden := p.hiddenList()
	if hidden == nil {
		hidden = []hiddenWork{}
	}
	watched := p.Watched
	if watched == nil {
		watched = map[string]int{}
	}
	return struct {
		Follows []string       `json:"follows"`
		Hidden  []hiddenWork   `json:"hidden"`
		Watched map[string]int `json:"watched"`
	}{Follows: follows, Hidden: hidden, Watched: watched}
}

func prefsHandler(db *sql.DB, now func() time.Time) http.Handler {
	return http.NewCrossOriginProtection().Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			prefs, err := readPrefs(r.Context(), db)
			if err != nil {
				http.Error(w, "database unavailable", http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			_ = json.NewEncoder(w).Encode(prefsPayload(prefs))
		case http.MethodPost:
			if r.Header.Get("X-Juhou-Action") != "1" {
				http.Error(w, "action header required", http.StatusForbidden)
				return
			}
			var body struct {
				Key       string `json:"key"`
				State     string `json:"state"`
				Title     string `json:"title"`
				WatchedEp *int   `json:"watched_ep,omitempty"`
			}
			if err := json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(&body); err != nil {
				http.Error(w, "invalid JSON", http.StatusBadRequest)
				return
			}
			key := strings.TrimSpace(body.Key)
			title := strings.TrimSpace(body.Title)
			if len(key) == 0 || len(key) > 128 || len(title) > 200 {
				http.Error(w, "invalid work key", http.StatusBadRequest)
				return
			}
			stamp := now().UTC().Format(time.RFC3339)
			switch body.State {
			case "follow":
				if _, err := db.ExecContext(r.Context(), `INSERT INTO user_pref (work_key, state, title, watched_ep, updated_at) VALUES (?, 'follow', ?, 0, ?)
					ON CONFLICT(work_key) DO UPDATE SET state = 'follow', title = CASE WHEN excluded.title != '' THEN excluded.title ELSE user_pref.title END, updated_at = excluded.updated_at`,
					key, title, stamp); err != nil {
					http.Error(w, "database unavailable", http.StatusServiceUnavailable)
					return
				}
			case "hide":
				if _, err := db.ExecContext(r.Context(), `INSERT INTO user_pref (work_key, state, title, watched_ep, updated_at) VALUES (?, 'hide', ?, 0, ?)
					ON CONFLICT(work_key) DO UPDATE SET state = 'hide', title = excluded.title, watched_ep = 0, updated_at = excluded.updated_at`,
					key, title, stamp); err != nil {
					http.Error(w, "database unavailable", http.StatusServiceUnavailable)
					return
				}
			case "progress":
				if body.WatchedEp == nil || *body.WatchedEp < 0 || *body.WatchedEp > 9999 {
					http.Error(w, "invalid watched_ep", http.StatusBadRequest)
					return
				}
				if _, err := db.ExecContext(r.Context(), `INSERT INTO user_pref (work_key, state, title, watched_ep, updated_at) VALUES (?, 'follow', ?, ?, ?)
					ON CONFLICT(work_key) DO UPDATE SET state = 'follow', watched_ep = excluded.watched_ep, title = CASE WHEN excluded.title != '' THEN excluded.title ELSE user_pref.title END, updated_at = excluded.updated_at`,
					key, title, *body.WatchedEp, stamp); err != nil {
					http.Error(w, "database unavailable", http.StatusServiceUnavailable)
					return
				}
			case "clear":
				if _, err := db.ExecContext(r.Context(), `DELETE FROM user_pref WHERE work_key = ?`, key); err != nil {
					http.Error(w, "database unavailable", http.StatusServiceUnavailable)
					return
				}
			default:
				http.Error(w, "invalid state", http.StatusBadRequest)
				return
			}
			prefs, err := readPrefs(r.Context(), db)
			if err != nil {
				http.Error(w, "database unavailable", http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			_ = json.NewEncoder(w).Encode(prefsPayload(prefs))
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	}))
}
