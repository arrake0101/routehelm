package workflow

import (
	"context"
	"strings"
	"sync"
)

type namedSemaphore struct {
	sem  chan struct{}
	cap  int
	refs int
}

// ResourceLockPool implements a context-aware, deadlock-safe named semaphore pool keyed by
// node `concurrencyKey` (e.g. `local-nic`, `host:jp-01`, `connector:api-1`).
// Shared across both nested `logic.batch` parallel items and outer `StartBatchRun` runs!
type ResourceLockPool struct {
	mu    sync.Mutex
	locks map[string]*namedSemaphore
}

func NewResourceLockPool() *ResourceLockPool {
	return &ResourceLockPool{
		locks: make(map[string]*namedSemaphore),
	}
}

type heldLockKeysCtxKey struct{}

// Acquire acquires a slot for `key` with concurrency limit `limit` (default 1 when <= 0).
// Returns a release function that MUST be called (idempotently) via defer.
func (p *ResourceLockPool) Acquire(ctx context.Context, key string, limit int) (func(), error) {
	_, release, err := p.AcquireContext(ctx, key, limit)
	return release, err
}

// AcquireContext acquires a slot for `key` and returns a derived context tracking held keys so
// nested parent->child execution (e.g. logic.batch -> child node sharing a key) cannot self-deadlock.
func (p *ResourceLockPool) AcquireContext(ctx context.Context, key string, limit int) (context.Context, func(), error) {
	if p == nil {
		return ctx, func() {}, nil
	}
	cleanKey := strings.TrimSpace(key)
	if cleanKey == "" {
		return ctx, func() {}, nil
	}
	if held, ok := ctx.Value(heldLockKeysCtxKey{}).(map[string]bool); ok && held[cleanKey] {
		return ctx, func() {}, nil
	}
	if limit <= 0 {
		limit = 1
	}
	if limit > 32 {
		limit = 32
	}

	p.mu.Lock()
	if p.locks == nil {
		p.locks = make(map[string]*namedSemaphore)
	}
	ns, ok := p.locks[cleanKey]
	if !ok {
		ns = &namedSemaphore{
			sem: make(chan struct{}, limit),
			cap: limit,
		}
		p.locks[cleanKey] = ns
	}
	ns.refs++
	sem := ns.sem
	p.mu.Unlock()

	select {
	case sem <- struct{}{}:
		nextHeld := make(map[string]bool)
		if prev, ok := ctx.Value(heldLockKeysCtxKey{}).(map[string]bool); ok {
			for k, v := range prev {
				nextHeld[k] = v
			}
		}
		nextHeld[cleanKey] = true
		nextCtx := context.WithValue(ctx, heldLockKeysCtxKey{}, nextHeld)
		var once sync.Once
		return nextCtx, func() {
			once.Do(func() {
				<-sem
				p.mu.Lock()
				ns.refs--
				if ns.refs <= 0 && len(ns.sem) == 0 {
					if cur, exists := p.locks[cleanKey]; exists && cur == ns {
						delete(p.locks, cleanKey)
					}
				}
				p.mu.Unlock()
			})
		}, nil
	case <-ctx.Done():
		p.mu.Lock()
		ns.refs--
		if ns.refs <= 0 && len(ns.sem) == 0 {
			if cur, exists := p.locks[cleanKey]; exists && cur == ns {
				delete(p.locks, cleanKey)
			}
		}
		p.mu.Unlock()
		return ctx, func() {}, ctx.Err()
	}
}
