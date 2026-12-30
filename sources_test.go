package main

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestSourceRegistry(t *testing.T) {
	seen := map[string]bool{}
	for _, src := range allSources() {
		if src.id == "" || seen[src.id] || src.fetch == nil || src.interval <= 0 || src.timeout <= 0 {
			t.Fatalf("invalid source %q", src.id)
		}
		seen[src.id] = true
	}
	if calendarSource.interval != 2*time.Hour || trendingMovieSource.interval != 6*time.Hour || theaterSource.interval != 30*time.Minute || !theaterSource.allowEmpty || sources[0].allowEmpty {
		t.Error("source policies changed")
	}
}

func TestRestartSchedule(t *testing.T) {
	db, err := openDB(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now().Truncate(time.Second)
	for _, tc := range []struct {
		age    time.Duration
		failed int
		delay  time.Duration
	}{
		{10 * time.Minute, 0, 20 * time.Minute}, {time.Hour, 0, 0}, {-time.Minute, 0, 0}, {time.Minute, 1, 0}, {time.Minute, 2, 0},
	} {
		if _, err := db.Exec("INSERT OR REPLACE INTO source_snapshot(id,last_success,failed) VALUES(?,?,?)", theaterSource.id, now.Add(-tc.age).Format(time.RFC3339), tc.failed); err != nil {
			t.Fatal(err)
		}
		if got := nextRefresh(t.Context(), db, theaterSource, now); !got.Equal(now.Add(tc.delay)) {
			t.Errorf("%+v got %v", tc, got.Sub(now))
		}
	}
}

func TestRestartWaitCanBeInterrupted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, manual := range []bool{false, true} {
			ctx, cancel := context.WithCancel(t.Context())
			task := newRefreshTask(time.Now().Add(time.Hour))
			var ran atomic.Bool
			go task.run(ctx, func(context.Context) error { ran.Store(true); cancel(); return nil })
			synctest.Wait()
			if ran.Load() {
				t.Fatal("fresh feed fetched immediately")
			}
			if manual {
				task.request(time.Now())
			} else {
				time.Sleep(time.Hour)
			}
			synctest.Wait()
			cancel()
			if !ran.Load() {
				t.Fatalf("refresh never woke, manual=%v", manual)
			}
		}
	})
}
