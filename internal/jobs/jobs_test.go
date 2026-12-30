package jobs

import (
	"context"
	"testing"
	"time"
)

func TestWaitDrainsAndRejectsNewJobs(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	g := New(ctx)
	release, started, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	g.Go("sync", func(ctx context.Context) { <-ctx.Done(); close(started); <-release })
	cancel()
	<-started
	go func() { g.Wait(); close(done) }()
	if g.Go("late", func(context.Context) {}) {
		t.Error("accepted work after cancellation")
	}
	select {
	case <-done:
		t.Error("returned before job completed")
	default:
	}
	close(release)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("shutdown blocked")
	}
}

func TestPeriodicContinuesAfterPanic(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	runs := 0
	Periodic(ctx, "test", time.Millisecond, func(bool) error {
		runs++
		if runs == 1 {
			panic("bad response")
		}
		cancel()
		return nil
	})
	if runs != 2 {
		t.Fatalf("runs = %d", runs)
	}
}
