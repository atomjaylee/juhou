package main

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/atomjaylee/juhou/internal/emby"
	"github.com/atomjaylee/juhou/internal/jobs"
)

func TestRibbonShutdownStopsBatchAndQueue(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	em := newEmbyManager(nil, time.Now)
	em.background = jobs.New(ctx)
	svc := newRibbonService(nil, em)
	started := make(chan struct{})
	client, err := emby.NewClient(emby.Config{BaseURL: "https://example.org", APIKey: "test", HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		close(started)
		<-r.Context().Done()
		return nil, r.Context().Err()
	})}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = svc.startBatch(client, "1"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("batch blocked")
	}
	if s, err := svc.startBatch(client, "2"); err == nil || s.LibraryID != "1" {
		t.Fatal("overlapping batches")
	}
	svc.stampSlot <- struct{}{}
	cancel()
	if _, err := svc.stampOne(ctx, client, "1", emby.Ribbon4K, false); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	em.background.Wait()
	if svc.jobState.Running || svc.jobState.DoneAt == 0 || svc.jobState.Error == "" {
		t.Fatalf("missing final status: %+v", svc.jobState)
	}
	if _, err = svc.startBatch(client, "3"); !errors.Is(err, context.Canceled) {
		t.Fatal("accepted during shutdown")
	}
}
