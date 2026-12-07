package ssh

import (
	"context"
	"sync"
	"time"
)

// Runner runs SSH commands and keeps the multiplexed connections of servers.
// It is safe for concurrent use; one connection lock exists per server UUID.
type Runner struct {
	options Options
	locks   *keyedLocks
}

// NewRunner returns a runner. Empty option fields take their defaults, except
// MuxEnabled: pass DefaultOptions() and change it to turn multiplexing off.
func NewRunner(options Options) *Runner {
	return &Runner{
		options: options.withDefaults(),
		locks:   newKeyedLocks(),
	}
}

// Options returns the effective options of the runner.
func (r *Runner) Options() Options {
	return r.options
}

// keyedLocks is an in-process replacement for the Cache::lock() of the PHP
// helper. The Go app runs the scheduler and the workers in one process, so a
// per-UUID lock is enough; a distributed lock waits for the runner to be
// shared by several instances.
type keyedLocks struct {
	mu    sync.Mutex
	locks map[string]chan struct{}
}

func newKeyedLocks() *keyedLocks {
	return &keyedLocks{locks: map[string]chan struct{}{}}
}

// acquire waits for the lock of key. The returned function releases it.
func (k *keyedLocks) acquire(ctx context.Context, key string, wait time.Duration) (func(), error) {
	k.mu.Lock()
	release, ok := k.locks[key]
	if !ok {
		release = make(chan struct{}, 1)
		release <- struct{}{}
		k.locks[key] = release
	}
	k.mu.Unlock()

	timer := time.NewTimer(wait)
	defer timer.Stop()

	select {
	case <-release:
		return func() { release <- struct{}{} }, nil
	case <-timer.C:
		return nil, ErrMuxLockTimeout
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
