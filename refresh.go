package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
	"github.com/atomjaylee/juhou/internal/jobs"
)

const manualCooldown = 30 * time.Second

type refreshTask struct {
	name       string
	optional   bool
	interval   time.Duration
	enabled    func() bool
	mu         sync.Mutex
	wake       chan struct{}
	next       time.Time
	lastManual time.Time
	revision   uint64
	running    bool
	queued     bool
	failed     bool
}

func newRefreshTask(now time.Time) *refreshTask {
	return &refreshTask{wake: make(chan struct{}, 1), next: now}
}

func (t *refreshTask) isDisabled() bool {
	return t == nil || (t.enabled != nil && !t.enabled())
}

func (t *refreshTask) wakeNow() {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.queued = true
	select {
	case t.wake <- struct{}{}:
	default:
	}
	t.mu.Unlock()
}

func (t *refreshTask) request(now time.Time) {
	if t.isDisabled() {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.running && !t.queued && !now.Before(t.lastManual.Add(manualCooldown)) {
		t.lastManual, t.queued = now, true
		select {
		case t.wake <- struct{}{}:
		default:
		}
	}
}

func (t *refreshTask) run(ctx context.Context, fetch func(context.Context) error) {
	baseDelay := t.interval
	if baseDelay <= 0 {
		baseDelay = refreshInterval
	}
	delay := baseDelay
	for ctx.Err() == nil {
		if t.isDisabled() {
			t.mu.Lock()
			t.running, t.queued, t.failed = false, false, false
			t.mu.Unlock()
			select {
			case <-ctx.Done():
				return
			case <-t.wake:
				continue
			}
		}
		t.mu.Lock()
		t.running, t.queued = true, false
		// An automatic tick and a manual request may arrive together. Fetch once.
		select {
		case <-t.wake:
		default:
		}
		t.mu.Unlock()
		err := jobs.Run(t.name, func() error { return fetch(ctx) })
		// Keep healthy titles on schedule when only part of a feed failed.
		var partial *catalog.PartialError
		if err == nil || errors.As(err, &partial) {
			delay = baseDelay
		} else {
			delay = min(2*delay, max(2*time.Hour, baseDelay))
		}
		t.mu.Lock()
		t.running, t.failed = false, err != nil
		t.revision++
		t.next = time.Now().Add(delay)
		t.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-t.wake:
		case <-time.After(delay):
		}
	}
}

type refreshTasks map[string]*refreshTask

type refreshStatus struct {
	Running     bool   `json:"running"`
	Failed      bool   `json:"failed"`
	Revision    uint64 `json:"revision"`
	NextSeconds int    `json:"next_seconds"`
	NextSource  string `json:"next_source,omitempty"`
	WaitSeconds int    `json:"wait_seconds"`
}

func (tasks refreshTasks) scope(name string) []*refreshTask {
	var active []*refreshTask
	add := func(id string) {
		if task := tasks[id]; task != nil && !task.isDisabled() {
			active = append(active, task)
		}
	}
	switch name {
	case "drama":
		add(calendarSource.id)
		add(overseasCalendarSource.id)
		for _, src := range episodeSources {
			add(src.id)
		}
		for _, src := range sources {
			if src.drama {
				add(src.id)
			}
		}
	case "theater":
		add(theaterSource.id)
	case "streaming":
		add(digitalSource.id)
		add(overseasDigitalSource.id)
		add(trendingMovieSource.id)
		add(netflixSource.id)
		for _, src := range sources {
			if src.movies {
				add(src.id)
			}
		}
	}
	return active
}

func secondsUntil(target, now time.Time) int {
	delay := target.Sub(now)
	if delay <= 0 {
		return 0
	}
	return int((delay + time.Second - 1) / time.Second)
}

func scheduledStatus(tasks []*refreshTask, now func() time.Time) refreshStatus {
	var value refreshStatus
	var next, lastManual time.Time
	for _, t := range tasks {
		t.mu.Lock()
		value.Running = value.Running || t.running || t.queued
		value.Failed = value.Failed || (!t.optional && t.failed)
		value.Revision += t.revision
		if t.lastManual.After(lastManual) {
			lastManual = t.lastManual
		}
		if next.IsZero() || t.next.Before(next) {
			next, value.NextSource = t.next, t.name
		}
		t.mu.Unlock()
	}
	instant := now()
	value.NextSeconds = secondsUntil(next, instant)
	value.WaitSeconds = secondsUntil(lastManual.Add(manualCooldown), instant)
	return value
}

func refreshHandler(tasks refreshTasks, now func() time.Time) http.Handler {
	return http.NewCrossOriginProtection().Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		active := tasks.scope(r.URL.Query().Get("scope"))
		if len(active) == 0 {
			http.NotFound(w, r)
			return
		}
		if r.Method == http.MethodPost {
			// Only the app's fetch request carries this header; cross-site forms cannot.
			if r.Header.Get("X-Juhou-Refresh") != "1" {
				http.Error(w, "manual refresh header required", http.StatusForbidden)
				return
			}
			status := scheduledStatus(active, now)
			if !status.Running && status.WaitSeconds == 0 {
				for _, task := range active {
					task.request(now())
				}
			}
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(scheduledStatus(active, now))
	}))
}
