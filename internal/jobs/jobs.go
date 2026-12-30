// Package jobs owns work that can outlive the request that started it.
package jobs

import (
	"context"
	"fmt"
	"log"
	"runtime/debug"
	"sync"
	"time"
)

type Group struct {
	ctx    context.Context
	mu     sync.Mutex
	closed bool
	wg     sync.WaitGroup
}

func New(ctx context.Context) *Group { return &Group{ctx: ctx} }

// Enter also tracks HTTP handlers that may still be unwinding after Shutdown.
func (g *Group) Enter() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed || g.ctx.Err() != nil {
		return false
	}
	g.wg.Add(1)
	return true
}

func (g *Group) Leave() { g.wg.Done() }

func (g *Group) Go(name string, fn func(context.Context)) bool {
	if !g.Enter() {
		return false
	}
	go func() {
		defer g.Leave()
		defer Recover(name, nil)
		fn(g.ctx)
	}()
	return true
}

func (g *Group) Wait() {
	g.mu.Lock()
	g.closed = true
	g.mu.Unlock()
	g.wg.Wait()
}

// Recover must be deferred in the worker itself. Avoid logging response contents.
func Recover(name string, err *error) {
	if v := recover(); v != nil {
		failure := fmt.Errorf("%s: unexpected panic (%T)", name, v)
		log.Printf("%v\n%s", failure, debug.Stack())
		if err != nil {
			*err = failure
		}
	}
}

func Call[T any](name string, fn func() (T, error)) (value T, err error) {
	defer Recover(name, &err)
	return fn()
}

func Run(name string, fn func() error) (err error) {
	defer Recover(name, &err)
	return fn()
}

func Periodic(ctx context.Context, name string, interval time.Duration, fn func(initial bool) error) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for initial := true; ctx.Err() == nil; initial = false {
		err := Run(name, func() error { return fn(initial) })
		if err != nil && ctx.Err() == nil {
			log.Printf("%s: %v", name, err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
