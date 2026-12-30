package main

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/atomjaylee/juhou/internal/jobs"
)

const (
	maxPosterBytes        = 4 << 20
	posterCacheTTL        = 14 * 24 * time.Hour
	posterCacheMaxBytes   = 200 << 20
	posterCleanupInterval = 24 * time.Hour
)

var allowedPosterDomains = []string{
	"image.tmdb.org",
	"doubanio.com",
	"iqiyipic.com",
	"ykimg.com",
	"gtimg.com",
	"hitv.com",
	"maoyan.com",
	"meituan.net",
	"nflxso.net",
	"nflximg.net",
}

func allowedPosterURL(raw string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return "", false
	}
	host := strings.ToLower(u.Hostname())
	for _, domain := range allowedPosterDomains {
		if host == domain || strings.HasSuffix(host, "."+domain) {
			return u.String(), true
		}
	}
	return "", false
}

// posterProxyURL routes trusted remote posters through the local disk cache
// and downsizes TMDB grid posters from w780 to w342 for fast above-the-fold paint.
func posterProxyURL(raw string, thumb bool) string {
	clean, ok := allowedPosterURL(raw)
	if !ok {
		return raw
	}
	if thumb {
		for _, prefix := range []string{
			"https://image.tmdb.org/t/p/w780/",
			"https://image.tmdb.org/t/p/original/",
			"https://image.tmdb.org/t/p/w500/",
		} {
			if strings.HasPrefix(clean, prefix) {
				clean = "https://image.tmdb.org/t/p/w342/" + strings.TrimPrefix(clean, prefix)
				break
			}
		}
	}
	return "/img?u=" + url.QueryEscape(clean)
}

type posterFlight struct {
	done chan struct{}
	data []byte
	ct   string
	err  error
}

type posterCache struct {
	background *jobs.Group
	dir        string
	client     *http.Client
	mu         sync.Mutex
	active     map[string]*posterFlight
}

func newPosterCache(dir string, client *http.Client) *posterCache {
	if client == nil {
		client = &http.Client{
			Timeout: 10 * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 3 {
					return errors.New("too many redirects")
				}
				if _, ok := allowedPosterURL(req.URL.String()); !ok {
					return errors.New("untrusted redirect host")
				}
				return nil
			},
		}
	}
	if dir != "" {
		_ = os.MkdirAll(dir, 0o755)
	}
	return &posterCache{background: jobs.New(context.Background()), dir: dir, client: client, active: map[string]*posterFlight{}}
}

// StartCleanup periodically removes expired posters and enforces posterCacheMaxBytes.
func (p *posterCache) StartCleanup(ctx context.Context) {
	if p == nil || p.dir == "" {
		return
	}
	p.Prune(time.Now(), posterCacheMaxBytes)
	ticker := time.NewTicker(posterCleanupInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			p.Prune(time.Now(), posterCacheMaxBytes)
		}
	}
}

// Prune deletes cached poster files older than posterCacheTTL and trims oldest
// files when total cache size exceeds maxBytes.
func (p *posterCache) Prune(now time.Time, maxBytes int64) (removed int) {
	if p == nil || p.dir == "" {
		return 0
	}
	entries, err := os.ReadDir(p.dir)
	if err != nil {
		return 0
	}
	type diskFile struct {
		path    string
		size    int64
		modTime time.Time
	}
	var kept []diskFile
	var totalBytes int64
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		fullPath := filepath.Join(p.dir, entry.Name())
		if now.Sub(info.ModTime()) > posterCacheTTL {
			if os.Remove(fullPath) == nil {
				removed++
			}
			continue
		}
		kept = append(kept, diskFile{path: fullPath, size: info.Size(), modTime: info.ModTime()})
		totalBytes += info.Size()
	}
	if maxBytes > 0 && totalBytes > maxBytes {
		slices.SortFunc(kept, func(a, b diskFile) int {
			return cmp.Compare(a.modTime.UnixNano(), b.modTime.UnixNano())
		})
		for _, f := range kept {
			if totalBytes <= maxBytes {
				break
			}
			if os.Remove(f.path) == nil {
				totalBytes -= f.size
				removed++
			}
		}
	}
	return removed
}

func (p *posterCache) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	target, ok := allowedPosterURL(r.URL.Query().Get("u"))
	if !ok {
		http.Error(w, "invalid poster url", http.StatusBadRequest)
		return
	}
	sum := sha256.Sum256([]byte(target))
	key := hex.EncodeToString(sum[:])

	if data, ct, hit := p.readDisk(key); hit {
		p.writeImage(w, r, key, ct, data)
		return
	}

	data, ct, err := p.fetchSingleflight(r, key, target)
	if err != nil {
		http.Error(w, "poster unavailable", http.StatusBadGateway)
		return
	}
	p.writeImage(w, r, key, ct, data)
}

func (p *posterCache) writeImage(w http.ResponseWriter, r *http.Request, etag, ct string, data []byte) {
	quoted := `"` + etag[:16] + `"`
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "public, max-age=604800, immutable")
	w.Header().Set("ETag", quoted)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Header.Get("If-None-Match") == quoted {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	_, _ = w.Write(data)
}

func (p *posterCache) readDisk(key string) ([]byte, string, bool) {
	if p.dir == "" {
		return nil, "", false
	}
	path := filepath.Join(p.dir, key)
	info, err := os.Stat(path)
	if err != nil || time.Since(info.ModTime()) > posterCacheTTL {
		return nil, "", false
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 {
		return nil, "", false
	}
	ct := detectAllowedImageType(data, "")
	if ct == "" {
		return nil, "", false
	}
	return data, ct, true
}

func (p *posterCache) writeDisk(key string, data []byte) {
	if p.dir == "" || len(data) == 0 {
		return
	}
	tmp, err := os.CreateTemp(p.dir, key+".tmp-*")
	if err != nil {
		return
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		_ = os.Remove(name)
		return
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return
	}
	if err := os.Rename(name, filepath.Join(p.dir, key)); err != nil {
		_ = os.Remove(name)
	}
}

func (p *posterCache) fetchSingleflight(r *http.Request, key, target string) ([]byte, string, error) {
	p.mu.Lock()
	flight := p.active[key]
	if flight == nil {
		flight = &posterFlight{done: make(chan struct{})}
		p.active[key] = flight
		if !p.background.Go("poster download", func(ctx context.Context) {
			defer func() {
				p.mu.Lock()
				delete(p.active, key)
				close(flight.done)
				p.mu.Unlock()
			}()
			defer jobs.Recover("poster download", &flight.err)
			ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			flight.data, flight.ct, flight.err = p.download(ctx, key, target)
		}) {
			delete(p.active, key)
			p.mu.Unlock()
			return nil, "", context.Canceled
		}
	}
	p.mu.Unlock()
	select {
	case <-flight.done:
		return flight.data, flight.ct, flight.err
	case <-r.Context().Done():
		return nil, "", r.Context().Err()
	}
}

func (p *posterCache) download(ctx context.Context, key, target string) ([]byte, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Accept", "image/avif,image/webp,image/png,image/jpeg,*/*;q=0.8")
	if strings.HasSuffix(strings.ToLower(req.URL.Hostname()), "doubanio.com") {
		req.Header.Set("Referer", "https://movie.douban.com/")
		req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36")
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", errors.New("upstream non-200")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxPosterBytes+1))
	if err != nil || len(data) == 0 || len(data) > maxPosterBytes {
		return nil, "", errors.New("invalid poster payload")
	}
	ct := detectAllowedImageType(data, resp.Header.Get("Content-Type"))
	if ct == "" {
		return nil, "", errors.New("unsupported image content type")
	}
	p.writeDisk(key, data)
	return data, ct, nil
}

func detectAllowedImageType(data []byte, header string) string {
	detected := http.DetectContentType(data)
	switch detected {
	case "image/jpeg", "image/png", "image/webp", "image/gif":
		return detected
	}
	// AVIF isn't always sniffed by Go's DetectContentType; accept if header matches.
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(header)), "image/avif") {
		return "image/avif"
	}
	return ""
}
