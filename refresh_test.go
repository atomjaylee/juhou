package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"runtime"
	"testing"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
)

func TestManualRefreshWakesScopedTaskWithoutOverlap(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	task, unrelated := newRefreshTask(time.Now()), newRefreshTask(time.Now())
	started, finish := make(chan struct{}, 3), make(chan error, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		task.run(ctx, func(ctx context.Context) error {
			started <- struct{}{}
			select {
			case err := <-finish:
				return err
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()
	defer func() { cancel(); <-done }()
	awaitRun := func() {
		t.Helper()
		select {
		case <-started:
		case <-time.After(time.Second):
			t.Fatal("refresh did not start")
		}
	}
	h := refreshHandler(refreshTasks{theaterSource.id: task, calendarSource.id: unrelated}, time.Now)
	request := func(method, origin, header string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://juhou.test/refresh?scope=theater", nil)
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		r.Header.Set("X-Juhou-Refresh", header)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	status := func(method string) refreshStatus {
		w := request(method, "http://juhou.test", "1")
		var value refreshStatus
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &value) != nil {
			t.Fatalf("unexpected refresh response: %d %s", w.Code, w.Body)
		}
		return value
	}
	awaitRevision := func(revision uint64) refreshStatus {
		t.Helper()
		for end := time.Now().Add(time.Second); time.Now().Before(end); runtime.Gosched() {
			if s := scheduledStatus([]*refreshTask{task}, time.Now); s.Revision == revision && !s.Running {
				return s
			}
		}
		t.Fatal("refresh did not finish")
		return refreshStatus{}
	}
	awaitRun()
	finish <- nil
	wantSec := int(refreshInterval.Seconds())
	if s := awaitRevision(1); s.NextSeconds < wantSec-1 || s.NextSeconds > wantSec {
		t.Fatalf("wrong automatic countdown: %+v", s)
	}
	if w := request(http.MethodPost, "http://evil.test", "1"); w.Code != http.StatusForbidden {
		t.Fatalf("cross-origin request accepted: %d", w.Code)
	}
	if w := request(http.MethodPost, "", ""); w.Code != http.StatusForbidden {
		t.Fatalf("request without refresh header accepted: %d", w.Code)
	}
	if s := status(http.MethodPost); !s.Running || s.WaitSeconds == 0 {
		t.Fatalf("manual refresh not queued: %+v", s)
	}
	awaitRun()
	if s := status(http.MethodPost); !s.Running || s.Revision != 1 {
		t.Fatalf("running status changed: %+v", s)
	}
	finish <- &catalog.PartialError{FailedKeys: []string{"one"}, Err: errors.New("one title unavailable")}
	if s := awaitRevision(2); !s.Failed || s.NextSeconds < wantSec-1 || s.NextSeconds > wantSec {
		t.Fatalf("partial failure delayed healthy titles: %+v", s)
	}
	task.wakeNow()
	awaitRun()
	finish <- errors.New("upstream unavailable")
	if s := awaitRevision(3); !s.Failed || s.NextSeconds < 2*wantSec-1 || s.NextSeconds > 2*wantSec {
		t.Fatalf("failure backoff not reported: %+v", s)
	}
	if s := status(http.MethodPost); s.Running || s.WaitSeconds == 0 || unrelated.queued {
		t.Fatalf("cooldown or scope not applied: %+v", s)
	}
}

func TestRefreshRecoversAndKeepsLastSnapshot(t *testing.T) {
	db, err := openDB(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	good := func(context.Context) ([]catalog.Item, error) { return []catalog.Item{{ID: "kept"}}, nil }
	if err := refresh(ctx, db, theaterSource, good, time.Now); err != nil {
		t.Fatal(err)
	}
	task := newRefreshTask(time.Now())
	rounds := 0
	task.run(ctx, func(ctx context.Context) error {
		rounds++
		switch rounds {
		case 1:
			task.wakeNow()
			return refresh(ctx, db, theaterSource, func(context.Context) ([]catalog.Item, error) { panic("bad data") }, time.Now)
		case 2:
			snap, err := readSnapshot(ctx, db, theaterSource, time.Now())
			if err != nil || snap.Status != "stale" || len(snap.Items) != 1 || snap.Items[0].ID != "kept" {
				t.Fatalf("lost snapshot: %+v %v", snap, err)
			}
			task.wakeNow()
			panic("post processing")
		default:
			defer cancel()
			return refresh(ctx, db, theaterSource, good, time.Now)
		}
	})
	if rounds != 3 || task.failed || task.running {
		t.Fatalf("rounds=%d failed=%v running=%v", rounds, task.failed, task.running)
	}
}
