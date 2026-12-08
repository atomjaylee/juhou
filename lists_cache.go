package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/atomjaylee/juhou/internal/tmdb"
)

const listsCacheTTL = 7 * 24 * time.Hour

type listsCacheStore struct {
	db           *sql.DB
	mu           sync.RWMutex
	cols         map[int64]tmdb.CollectionDetail
	mrefs        map[int64]int64 // movie_id -> collection_id (0 = checked, no collection)
	mmetas       map[int64]tmdb.MultiResult
	queries      map[string]int64
	doubanList   []doubanTopItem
	doubanTMDB   map[string]tmdb.MultiResult // douban_id -> TMDB match (ID == 0 means checked, no match)
	lastWarmDone time.Time
	warming      atomic.Bool
}

func newListsCacheStore(db *sql.DB) *listsCacheStore {
	s := &listsCacheStore{
		db:         db,
		cols:       map[int64]tmdb.CollectionDetail{},
		mrefs:      map[int64]int64{},
		mmetas:     map[int64]tmdb.MultiResult{},
		queries:    map[string]int64{},
		doubanTMDB: map[string]tmdb.MultiResult{},
	}
	if db == nil {
		return s
	}
	_, _ = db.Exec(`CREATE TABLE IF NOT EXISTS lists_kv_cache (
		key TEXT PRIMARY KEY,
		value TEXT NOT NULL,
		updated_at INTEGER NOT NULL
	)`)
	s.loadAll()
	return s
}

func (s *listsCacheStore) loadAll() {
	if s.db == nil {
		return
	}
	cutoff := time.Now().Add(-listsCacheTTL).Unix()
	rows, err := s.db.Query(`SELECT key, value FROM lists_kv_cache WHERE updated_at >= ?`, cutoff)
	if err != nil {
		return
	}
	defer rows.Close()

	s.mu.Lock()
	defer s.mu.Unlock()
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			continue
		}
		switch {
		case strings.HasPrefix(k, "col:"):
			id, err := strconv.ParseInt(strings.TrimPrefix(k, "col:"), 10, 64)
			if err != nil || id < 1 {
				continue
			}
			var detail tmdb.CollectionDetail
			if json.Unmarshal([]byte(v), &detail) == nil && detail.ID > 0 {
				s.cols[id] = detail
				for _, p := range detail.Parts {
					if p.ID > 0 {
						s.mrefs[p.ID] = detail.ID
					}
				}
			}
		case strings.HasPrefix(k, "mref:"):
			id, err := strconv.ParseInt(strings.TrimPrefix(k, "mref:"), 10, 64)
			if err != nil || id < 1 {
				continue
			}
			var box struct {
				ID int64 `json:"id"`
			}
			if json.Unmarshal([]byte(v), &box) == nil {
				s.mrefs[id] = box.ID
			}
		case strings.HasPrefix(k, "mmeta:"):
			id, err := strconv.ParseInt(strings.TrimPrefix(k, "mmeta:"), 10, 64)
			if err != nil || id < 1 {
				continue
			}
			var hit tmdb.MultiResult
			if json.Unmarshal([]byte(v), &hit) == nil && hit.ID > 0 {
				s.mmetas[id] = hit
			}
		case strings.HasPrefix(k, "cquery:"):
			q := strings.TrimPrefix(k, "cquery:")
			var box struct {
				ID int64 `json:"id"`
			}
			if q != "" && json.Unmarshal([]byte(v), &box) == nil {
				s.queries[q] = box.ID
			}
		case k == "chart:douban_top250":
			var list []doubanTopItem
			if json.Unmarshal([]byte(v), &list) == nil && len(list) > 0 {
				s.doubanList = list
			}
		case strings.HasPrefix(k, "dbtmdb:"):
			did := strings.TrimPrefix(k, "dbtmdb:")
			var hit tmdb.MultiResult
			if did != "" && json.Unmarshal([]byte(v), &hit) == nil {
				s.doubanTMDB[did] = hit
			}
		}
	}
}

func (s *listsCacheStore) persist(key string, payload any) {
	if s.db == nil {
		return
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return
	}
	_, _ = s.db.Exec(
		`INSERT INTO lists_kv_cache (key, value, updated_at) VALUES (?, ?, ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		key, string(data), time.Now().Unix(),
	)
}

func (s *listsCacheStore) GetCollection(id int64) (tmdb.CollectionDetail, bool) {
	s.mu.RLock()
	d, ok := s.cols[id]
	s.mu.RUnlock()
	if !ok {
		return tmdb.CollectionDetail{}, false
	}
	d.Parts = append([]tmdb.CollectionPart(nil), d.Parts...)
	return d, true
}

func (s *listsCacheStore) PutCollection(detail tmdb.CollectionDetail) {
	if detail.ID < 1 {
		return
	}
	cp := detail
	cp.Parts = append([]tmdb.CollectionPart(nil), detail.Parts...)
	s.mu.Lock()
	s.cols[detail.ID] = cp
	for _, p := range cp.Parts {
		if p.ID > 0 {
			s.mrefs[p.ID] = detail.ID
		}
	}
	s.mu.Unlock()
	s.persist("col:"+strconv.FormatInt(detail.ID, 10), cp)
}

func (s *listsCacheStore) GetMovieColRef(movieID int64) (int64, bool) {
	s.mu.RLock()
	cid, ok := s.mrefs[movieID]
	s.mu.RUnlock()
	return cid, ok
}

func (s *listsCacheStore) PutMovieColRef(movieID, colID int64) {
	if movieID < 1 {
		return
	}
	s.mu.Lock()
	s.mrefs[movieID] = colID
	s.mu.Unlock()
	s.persist("mref:"+strconv.FormatInt(movieID, 10), struct {
		ID int64 `json:"id"`
	}{ID: colID})
}

func (s *listsCacheStore) GetMovieMeta(movieID int64) (tmdb.MultiResult, bool) {
	s.mu.RLock()
	hit, ok := s.mmetas[movieID]
	s.mu.RUnlock()
	return hit, ok
}

func (s *listsCacheStore) PutMovieMeta(hit tmdb.MultiResult) {
	if hit.ID < 1 {
		return
	}
	s.mu.Lock()
	s.mmetas[hit.ID] = hit
	s.mu.Unlock()
	s.persist("mmeta:"+strconv.FormatInt(hit.ID, 10), hit)
}

func (s *listsCacheStore) GetQueryColID(query string) (int64, bool) {
	s.mu.RLock()
	id, ok := s.queries[query]
	s.mu.RUnlock()
	return id, ok
}

func (s *listsCacheStore) PutQueryColID(query string, colID int64) {
	if query == "" {
		return
	}
	s.mu.Lock()
	s.queries[query] = colID
	s.mu.Unlock()
	s.persist("cquery:"+query, struct {
		ID int64 `json:"id"`
	}{ID: colID})
}

func (s *listsCacheStore) PutEmptyCollection(id int64) {
	if id < 1 {
		return
	}
	empty := tmdb.CollectionDetail{ID: id}
	s.mu.Lock()
	s.cols[id] = empty
	s.mu.Unlock()
	s.persist("col:"+strconv.FormatInt(id, 10), empty)
}

func (s *listsCacheStore) GetDoubanList() ([]doubanTopItem, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.doubanList) == 0 {
		return nil, false
	}
	return append([]doubanTopItem(nil), s.doubanList...), true
}

func (s *listsCacheStore) PutDoubanList(items []doubanTopItem) {
	if len(items) == 0 {
		return
	}
	cp := append([]doubanTopItem(nil), items...)
	s.mu.Lock()
	s.doubanList = cp
	s.mu.Unlock()
	s.persist("chart:douban_top250", cp)
}

func (s *listsCacheStore) GetDoubanTMDB(doubanID string) (tmdb.MultiResult, bool) {
	s.mu.RLock()
	hit, ok := s.doubanTMDB[doubanID]
	s.mu.RUnlock()
	return hit, ok
}

func (s *listsCacheStore) PutDoubanTMDB(doubanID string, hit tmdb.MultiResult) {
	if doubanID == "" {
		return
	}
	s.mu.Lock()
	s.doubanTMDB[doubanID] = hit
	s.mu.Unlock()
	s.persist("dbtmdb:"+doubanID, hit)
}

func (s *listsCacheStore) RecentlyWarmed() bool {
	s.mu.RLock()
	done := s.lastWarmDone
	s.mu.RUnlock()
	return !done.IsZero() && time.Since(done) < 5*time.Minute
}

// TriggerWarm runs a single-flight background warm-up for curated collections, Emby movie collection refs, and Douban Top 50 metadata.
func (s *listsCacheStore) TriggerWarm(tmdbClient *tmdb.Client, em *embyManager) {
	if s == nil || tmdbClient == nil || !tmdbClient.HasToken() {
		return
	}
	if s.RecentlyWarmed() {
		return
	}
	if !s.warming.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer func() {
			s.mu.Lock()
			s.lastWarmDone = time.Now()
			s.mu.Unlock()
			s.warming.Store(false)
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()

		sem := make(chan struct{}, 6)
		var wg sync.WaitGroup

		// 1. Warm curated collections
		for _, seed := range curatedCollections {
			colID := seed.ID
			if colID < 1 && seed.Query != "" {
				if cachedID, ok := s.GetQueryColID(seed.Query); ok {
					colID = cachedID
				}
			}
			if colID > 0 {
				if _, ok := s.GetCollection(colID); ok {
					continue
				}
			}
			wg.Add(1)
			go func(sd curatedCollectionSeed) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				cid := sd.ID
				if cid < 1 && sd.Query != "" {
					if hits, err := tmdbClient.SearchCollections(ctx, sd.Query); err == nil && len(hits) > 0 {
						cid = hits[0].ID
						s.PutQueryColID(sd.Query, cid)
					} else if err == nil {
						s.PutQueryColID(sd.Query, 0)
					}
				}
				if cid < 1 {
					return
				}
				if detail, err := tmdbClient.Collection(ctx, cid); err == nil {
					if len(detail.Parts) > 0 {
						if detail.Name == "" {
							detail.Name = sd.Name
						}
						s.PutCollection(detail)
					} else {
						s.PutEmptyCollection(cid)
					}
				} else {
					s.PutEmptyCollection(cid)
				}
			}(seed)
		}
		wg.Wait()

		// 2. Warm Emby library movie -> collection mappings & discovered collections
		if em != nil {
			emSt := em.State(ctx)
			if emSt.Configured {
				emIdx := buildEmbyIndex(emSt)
				discovered := map[int64]bool{}
				var discMu sync.Mutex
				for k := range emIdx.byTMDB {
					if !k.isMovie || k.tmdbID < 1 {
						continue
					}
					if cid, ok := s.GetMovieColRef(k.tmdbID); ok {
						if cid > 0 {
							if _, hasCol := s.GetCollection(cid); !hasCol {
								discMu.Lock()
								discovered[cid] = true
								discMu.Unlock()
							}
						}
						continue
					}
					wg.Add(1)
					go func(movieID int64) {
						defer wg.Done()
						sem <- struct{}{}
						defer func() { <-sem }()
						ref, err := tmdbClient.MovieCollectionRef(ctx, movieID)
						if err != nil {
							return
						}
						if ref == nil || ref.ID < 1 {
							s.PutMovieColRef(movieID, 0)
							return
						}
						s.PutMovieColRef(movieID, ref.ID)
						if _, hasCol := s.GetCollection(ref.ID); !hasCol {
							discMu.Lock()
							discovered[ref.ID] = true
							discMu.Unlock()
						}
					}(k.tmdbID)
				}
				wg.Wait()

				for cid := range discovered {
					wg.Add(1)
					go func(colID int64) {
						defer wg.Done()
						sem <- struct{}{}
						defer func() { <-sem }()
						if detail, err := tmdbClient.Collection(ctx, colID); err == nil && len(detail.Parts) >= 2 {
							s.PutCollection(detail)
						} else {
							s.PutEmptyCollection(colID)
						}
					}(cid)
				}
				wg.Wait()
			}
		}

		// 3. Warm full Douban Top 250 list and resolve exact TMDB IDs by title + year
		dbList, ok := s.GetDoubanList()
		if !ok {
			if fetched, err := fetchDoubanTop250(ctx, nil); err == nil && len(fetched) > 0 {
				s.PutDoubanList(fetched)
				dbList = fetched
			}
		}
		for _, entry := range dbList {
			if _, ok := s.GetDoubanTMDB(entry.DoubanID); ok {
				continue
			}
			wg.Add(1)
			go func(item doubanTopItem) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				if hit, matched := tmdbClient.SearchMovieByTitleYear(ctx, item.Title, item.Year); matched && hit.ID > 0 {
					s.PutDoubanTMDB(item.DoubanID, hit)
				} else {
					s.PutDoubanTMDB(item.DoubanID, tmdb.MultiResult{})
				}
			}(entry)
		}
		wg.Wait()
	}()
}
