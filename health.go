package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

func checkHealth(endpoint string) error {
	client := http.Client{Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Get(endpoint)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("health check: %s", resp.Status)
	}
	return nil
}

type feedHealth struct {
	ID           string     `json:"id"`
	Name         string     `json:"name"`
	Status       string     `json:"status"`
	LastSnapshot *time.Time `json:"last_snapshot_at,omitempty"`
	Items        int        `json:"items"`
	Required     bool       `json:"required"`
}

type pageHealth struct {
	Name    string       `json:"name"`
	Status  string       `json:"status"`
	Sources []feedHealth `json:"sources"`
}

// Liveness is separate from readiness: cached pages can still be served while
// an external feed is stale. Details identify stale, partial and disabled feeds.
func readiness(db *sql.DB, tasks refreshTasks, now func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		instant := now()
		var drama, streaming []source
		drama = append(drama, calendarSource, overseasCalendarSource)
		drama = append(drama, episodeSources...)
		streaming = append(streaming, digitalSource, overseasDigitalSource)
		if tasks[netflixSource.id] != nil && !tasks[netflixSource.id].isDisabled() {
			streaming = append(streaming, netflixSource)
		}
		for _, src := range sources {
			if src.drama {
				drama = append(drama, src)
			}
			if src.movies {
				streaming = append(streaming, src)
			}
		}
		groups := []struct {
			name  string
			feeds []source
		}{{"drama", drama}, {"theater", []source{theaterSource}}, {"streaming", streaming}}
		result := struct {
			Status string       `json:"status"`
			Pages  []pageHealth `json:"pages"`
		}{Status: "ready"}
		for _, group := range groups {
			page := pageHealth{Name: group.name, Status: "ready"}
			for index, src := range group.feeds {
				detail := feedHealth{ID: src.id, Name: src.name, Status: "disabled", Required: index == 0}
				if tasks[src.id] != nil && !tasks[src.id].isDisabled() {
					snap, err := readSnapshot(r.Context(), db, src, instant)
					if err != nil {
						detail.Status = "unavailable"
					} else {
						detail.Status, detail.LastSnapshot, detail.Items = snap.Status, snap.LastSuccess, len(snap.Items)
					}
				}
				if detail.Status != "ok" && (detail.Required || page.Status == "ready") {
					if detail.Required && detail.Status != "partial" {
						page.Status = "not_ready"
					} else {
						page.Status = "degraded"
					}
				}
				page.Sources = append(page.Sources, detail)
			}
			if page.Status == "not_ready" || (page.Status == "degraded" && result.Status == "ready") {
				result.Status = page.Status
			}
			result.Pages = append(result.Pages, page)
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		if result.Status != "ready" {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		_ = json.NewEncoder(w).Encode(result)
	}
}
