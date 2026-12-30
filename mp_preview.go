package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/atomjaylee/juhou/internal/jobs"
	"github.com/atomjaylee/juhou/internal/moviepilot"
)

// A title search normally answers in 1-3 seconds, including a second page.
const mpTitleSearchTimeout = 20 * time.Second

type mpPreviewRequest struct {
	TMDBID int64  `json:"tmdbid"`
	Movie  bool   `json:"movie"`
	Season int    `json:"season"`
	Sites  []int  `json:"sites"`
	Title  string `json:"title"`
	Year   int    `json:"year"`
	Exact  bool   `json:"exact"`
}

type mpPreviewBatch struct {
	SiteID   int                           `json:"site_id"`
	Results  []moviepilot.TorrentSearchHit `json:"results,omitempty"`
	Failed   bool                          `json:"failed,omitempty"`
	TimedOut bool                          `json:"timed_out,omitempty"`
	Partial  bool                          `json:"partial,omitempty"`
}

func (m *mpManager) previewSearch(w http.ResponseWriter, r *http.Request) {
	if m == nil {
		writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"error": "MoviePilot 服务未就绪"})
		return
	}
	var request mpPreviewRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&request); err != nil || request.TMDBID <= 0 || request.Season < 0 {
		writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": "缺少有效的影片编号或季数"})
		return
	}
	var sites []int
	seen := make(map[int]bool)
	for _, id := range request.Sites {
		if id > 0 && !seen[id] {
			sites = append(sites, id)
			seen[id] = true
		}
	}
	if len(sites) == 0 || len(sites) > maxEpisodeSearchSites {
		writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": "请选择 1～5 个站点再检索"})
		return
	}
	m.epSearchMu.Lock()
	if m.epSearchActive {
		m.epSearchMu.Unlock()
		writeJSONResponse(w, http.StatusTooManyRequests, map[string]any{"error": "当前已有检索正在进行，请等待完成后再试"})
		return
	}
	m.epSearchActive = true
	m.epSearchMu.Unlock()
	defer func() {
		m.epSearchMu.Lock()
		m.epSearchActive = false
		m.epSearchMu.Unlock()
	}()

	client, err := m.torrentSearchClient(r.Context())
	if err != nil {
		writeJSONResponse(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	controller := http.NewResponseController(w)
	_ = controller.SetWriteDeadline(time.Now().Add(mpTorrentSearchTimeout + 5*time.Second))
	w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	if err := controller.Flush(); err != nil {
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), mpTorrentSearchTimeout)
	var workers sync.WaitGroup
	defer func() {
		cancel()
		workers.Wait()
	}()
	queue := make(chan int, len(sites))
	for _, site := range sites {
		queue <- site
	}
	close(queue)
	results := make(chan mpPreviewBatch, len(sites))
	query := moviepilot.TitleQuery{
		Title: strings.TrimSpace(request.Title), Movie: request.Movie, Season: request.Season, Year: request.Year,
	}
	exact := request.Exact || query.Title == ""
	// A title search is one quick request per site. An exact search keeps
	// MoviePilot busy for much longer, so it runs on fewer sites at a time.
	parallelSites := maxEpisodeSearchSites
	if exact {
		parallelSites = 2
	}
	// Reserve time for later sites even if the first sites are slow to respond.
	waves := (len(sites) + parallelSites - 1) / parallelSites
	siteTimeout := mpTorrentSearchTimeout / time.Duration(waves)
	if !exact {
		siteTimeout = mpTitleSearchTimeout
	}
	mediaID := strconv.FormatInt(request.TMDBID, 10)
	for range min(parallelSites, len(sites)) {
		workers.Go(func() {
			for site := range queue {
				func() {
					batch := mpPreviewBatch{SiteID: site, Failed: true}
					defer func() { results <- batch }()
					defer jobs.Recover("moviepilot preview", nil)
					if ctx.Err() != nil {
						return
					}
					siteCtx, stop := context.WithTimeout(ctx, siteTimeout)
					defer stop()
					var hits []moviepilot.TorrentSearchHit
					var partial bool
					var err error
					if exact {
						hits, err = client.SearchMediaTorrents(siteCtx, "themoviedb", mediaID, request.Movie, request.Season, []int{site})
					} else {
						hits, partial, err = client.SearchTitleTorrents(siteCtx, query, site)
					}
					batch = mpPreviewBatch{
						SiteID: site, Results: hits, Partial: partial, Failed: err != nil,
						TimedOut: err != nil && errors.Is(siteCtx.Err(), context.DeadlineExceeded),
					}
				}()
			}
		})
	}
	encoder := json.NewEncoder(w)
	for range sites {
		select {
		case <-r.Context().Done():
			return
		case batch := <-results:
			if err := encoder.Encode(batch); err != nil {
				return
			}
			if err := controller.Flush(); err != nil {
				return
			}
		}
	}
}
