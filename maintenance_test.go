package main

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
	"github.com/atomjaylee/juhou/internal/rules"
)

func TestAllTrackedFailuresKeepLastSuccessfulSnapshot(t *testing.T) {
	db, err := openDB(filepath.Join(t.TempDir(), "history ?#.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var journal string
	var timeout int
	if db.QueryRow(`PRAGMA journal_mode`).Scan(&journal) != nil || journal != "wal" || db.QueryRow(`PRAGMA busy_timeout`).Scan(&timeout) != nil || timeout < 5000 {
		t.Fatalf("sqlite pragmas: %s %d", journal, timeout)
	}
	ctx := context.Background()
	now := time.Date(2026, 11, 20, 9, 0, 0, 0, catalog.Beijing)
	last := now
	clock := func() time.Time { return now }
	good := func(context.Context) ([]catalog.Item, error) {
		return []catalog.Item{{ID: "a", Title: "已有记录"}}, nil
	}
	if err := refresh(ctx, db, updateSource, good, clock); err != nil {
		t.Fatal(err)
	}
	now = now.Add(refreshInterval)
	bad := func(context.Context) ([]catalog.Item, error) {
		return fetchTracks([]rules.Track{{ID: "a", Title: "剧 A"}, {ID: "b", Title: "剧 B"}}, func(rules.Track) (catalog.Item, error) { return catalog.Item{}, errors.New("upstream unavailable") })
	}
	if err := refresh(ctx, db, updateSource, bad, clock); err == nil {
		t.Fatal("full failure lost")
	}
	s, err := readSnapshot(ctx, db, updateSource, now)
	if err != nil || s.Status != "stale" || s.LastSuccess == nil || !s.LastSuccess.Equal(last) || len(s.Items) != 1 {
		t.Fatalf("full failure replaced the good snapshot: %+v (%v)", s, err)
	}
}

func TestArchivedEpisodesExpireWithoutDeletingActiveOldEpisodes(t *testing.T) {
	now := time.Date(2026, 11, 20, 9, 0, 0, 0, catalog.Beijing)
	previous := snapshot{LastSuccess: &now, Items: []catalog.Item{{ID: "a", Episodes: []catalog.Episode{{Number: 1, Day: "2026-09-01", LastSeen: now.AddDate(0, 0, -31).Unix(), Archived: true}, {Number: 2, Day: "2026-09-02", LastSeen: now.AddDate(0, 0, -29).Unix()}, {Number: 3, Day: "2026-09-03", LastSeen: now.AddDate(0, 0, -45).Unix()}}}}}
	current := []catalog.Item{{ID: "a", Episodes: []catalog.Episode{{Number: 3, Day: "2026-09-03"}}}}
	recordEpisodeDays(current, previous, now)
	episodes := current[0].Episodes
	if len(episodes) != 2 || episodes[0].Number != 3 || episodes[0].Archived || episodes[0].LastSeen != now.Unix() || episodes[1].Number != 2 || !episodes[1].Archived {
		t.Fatalf("wrong archive retention: %+v", episodes)
	}
}
