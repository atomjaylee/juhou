package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
	"github.com/atomjaylee/juhou/internal/jobs"
	"github.com/atomjaylee/juhou/internal/rules"
)

type snapshot struct {
	Source      string         `json:"source"`
	LastSuccess *time.Time     `json:"last_success,omitempty"`
	Status      string         `json:"status"`
	Items       []catalog.Item `json:"items"`
}

func refresh(ctx context.Context, db *sql.DB, src source, fetch func(context.Context) ([]catalog.Item, error), now func() time.Time) error {
	items, err := jobs.Call(src.id, func() ([]catalog.Item, error) { return fetch(ctx) })
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err == nil && len(items) == 0 && !src.allowEmpty {
		err = errors.New("empty source snapshot")
	}
	var partial *catalog.PartialError
	isPartial := errors.As(err, &partial)
	if err != nil && (!isPartial || len(items) == 0) {
		_, saveErr := db.ExecContext(ctx, `INSERT INTO source_snapshot (id, failed) VALUES (?, 1)
			ON CONFLICT(id) DO UPDATE SET failed = 1`, src.id)
		invalidateSnapshotCache(db, src.id)
		return errors.Join(err, saveErr)
	}
	checked := now()
	if src.merge != nil {
		previous, readErr := readSnapshot(ctx, db, src, checked)
		if readErr != nil {
			return readErr
		}
		items = src.merge(items, previous, checked, partial)
	}
	if items == nil {
		items = []catalog.Item{}
	}
	payload, marshalErr := json.Marshal(items)
	if marshalErr != nil {
		return marshalErr
	}
	state := 0
	if isPartial {
		state = 2
	}
	_, saveErr := db.ExecContext(ctx, `INSERT INTO source_snapshot (id, last_success, payload, failed) VALUES (?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET last_success = excluded.last_success, payload = excluded.payload, failed = excluded.failed`, src.id, checked.UTC().Format(time.RFC3339), string(payload), state)
	invalidateSnapshotCache(db, src.id)
	return errors.Join(err, saveErr)
}

type snapshotCacheKey struct {
	db *sql.DB
	id string
}

type cachedSnapshotEntry struct {
	hasLast     bool
	lastSuccess time.Time
	failed      int
	items       []catalog.Item
}

var (
	snapCacheMu  sync.RWMutex
	snapRevision uint64
	snapCache    = map[snapshotCacheKey]cachedSnapshotEntry{}
)

func invalidateSnapshotCache(db *sql.DB, id string) {
	if db == nil {
		return
	}
	snapCacheMu.Lock()
	snapRevision++
	delete(snapCache, snapshotCacheKey{db: db, id: id})
	snapCacheMu.Unlock()
}

func buildSnapshotFromEntry(src source, entry cachedSnapshotEntry, now time.Time) snapshot {
	s := snapshot{Source: src.url, Status: "pending"}
	if entry.hasLast {
		t := entry.lastSuccess
		s.LastSuccess = &t
		s.Status = "ok"
		if now.Sub(t) > 2*src.interval {
			s.Status = "stale"
		}
	}
	if entry.failed == 1 {
		s.Status = "stale"
	} else if entry.failed == 2 && s.Status == "ok" {
		s.Status = "partial"
	}
	items := make([]catalog.Item, 0, len(entry.items))
	for _, item := range entry.items {
		if item.Movie || (!item.ExcludedDrama && !rules.Excluded(src.id+"/"+item.ID)) {
			items = append(items, item)
		}
	}
	s.Items = items
	return s
}

func readSnapshot(ctx context.Context, db *sql.DB, src source, now time.Time) (snapshot, error) {
	key := snapshotCacheKey{db: db, id: src.id}
	snapCacheMu.RLock()
	cached, ok := snapCache[key]
	revision := snapRevision
	snapCacheMu.RUnlock()
	if ok {
		return buildSnapshotFromEntry(src, cached, now), nil
	}

	s := snapshot{Source: src.url, Status: "pending", Items: []catalog.Item{}}
	var last sql.NullString
	var payload string
	var failed int
	err := db.QueryRowContext(ctx, `SELECT last_success, payload, failed FROM source_snapshot WHERE id = ?`, src.id).Scan(&last, &payload, &failed)
	if errors.Is(err, sql.ErrNoRows) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	entry := cachedSnapshotEntry{failed: failed}
	if last.Valid {
		t, err := time.Parse(time.RFC3339, last.String)
		if err != nil {
			return s, err
		}
		entry.hasLast = true
		entry.lastSuccess = t
	}
	if err := json.Unmarshal([]byte(payload), &entry.items); err != nil {
		return s, err
	}
	cacheSnapshot(key, entry, revision)
	return buildSnapshotFromEntry(src, entry, now), nil
}

// A refresh may invalidate the cache while a reader is decoding a database row.
func cacheSnapshot(key snapshotCacheKey, entry cachedSnapshotEntry, revision uint64) {
	snapCacheMu.Lock()
	defer snapCacheMu.Unlock()
	if revision != snapRevision {
		return
	}
	if len(snapCache) > 256 {
		clear(snapCache)
	}
	snapCache[key] = entry
}
