package commands

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.laravel.com/cache"
)

// j10FakeChild stands in for the schedule:work process.
type j10FakeChild struct {
	done    chan error
	stopped atomic.Bool
}

func newJ10FakeChild() *j10FakeChild { return &j10FakeChild{done: make(chan error, 1)} }

func (c *j10FakeChild) Stop() {
	if c.stopped.CompareAndSwap(false, true) {
		c.done <- nil
		close(c.done)
	}
}

func (c *j10FakeChild) Kill() { c.Stop() }

func (c *j10FakeChild) Done() <-chan error { return c.done }

type j10Instance struct {
	leader  *j10Leader
	mu      sync.Mutex
	running int
	started int
	last    *j10FakeChild
}

func (i *j10Instance) count() (running, started int) {
	i.mu.Lock()
	defer i.mu.Unlock()

	return i.running, i.started
}

func newJ10Instance(store *cache.Cache, ttl time.Duration) *j10Instance {
	instance := &j10Instance{}
	instance.leader = &j10Leader{
		lock: store.Lock("j10:test-leader", ttl),
		ttl:  ttl,
		poll: 20 * time.Millisecond,
		start: func(context.Context) (j10Child, error) {
			child := newJ10FakeChild()
			instance.mu.Lock()
			instance.running++
			instance.started++
			instance.last = child
			instance.mu.Unlock()
			go func() {
				<-child.done
				instance.mu.Lock()
				instance.running--
				instance.mu.Unlock()
			}()

			return child, nil
		},
		state: func(string) {},
		note:  func(string) {},
	}

	return instance
}

func j10Eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()

	deadline := time.Now().Add(10 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestJ10OnlyOneInstanceRunsTheSchedulerAndAStandbyTakesOver(t *testing.T) {
	store := cache.New(cache.NewMemoryStore(), "j10_")
	ttl := 600 * time.Millisecond
	a, b := newJ10Instance(store, ttl), newJ10Instance(store, ttl)

	ctxA, stopA := context.WithCancel(t.Context())
	ctxB, stopB := context.WithCancel(t.Context())
	defer stopB()
	doneA := make(chan error, 1)
	go func() { doneA <- a.leader.run(ctxA) }()
	j10Eventually(t, "the first instance to lead", func() bool { r, _ := a.count(); return r == 1 })

	doneB := make(chan error, 1)
	go func() { doneB <- b.leader.run(ctxB) }()

	// Several lock lifetimes: the standby never starts a scheduler while the
	// leader renews its lock.
	time.Sleep(3 * ttl)
	if r, s := b.count(); r != 0 || s != 0 {
		t.Fatalf("the standby started %d schedulers (%d running) beside the leader", s, r)
	}
	if r, _ := a.count(); r != 1 {
		t.Fatalf("the leader runs %d schedulers, want 1", r)
	}

	stopA()
	if err := <-doneA; err != nil {
		t.Fatalf("the leader stopped with an error: %v", err)
	}
	// The fake child ends in its own goroutine; under load that can take a moment.
	j10Eventually(t, "the stopped leader's scheduler to exit", func() bool { r, _ := a.count(); return r == 0 })
	j10Eventually(t, "the standby to take over", func() bool { r, _ := b.count(); return r == 1 })

	stopB()
	if err := <-doneB; err != nil {
		t.Fatalf("the second leader stopped with an error: %v", err)
	}
}

func TestJ10ASchedulerThatExitsEndsTheLeaderWithAnError(t *testing.T) {
	store := cache.New(cache.NewMemoryStore(), "j10_")
	instance := newJ10Instance(store, 600*time.Millisecond)

	done := make(chan error, 1)
	go func() { done <- instance.leader.run(t.Context()) }()
	j10Eventually(t, "the leader to start", func() bool { r, _ := instance.count(); return r == 1 })

	instance.mu.Lock()
	child := instance.last
	instance.mu.Unlock()
	child.done <- errors.New("boom")

	if err := <-done; err == nil {
		t.Fatal("run returned nil, want the scheduler's failure so the container restarts")
	}
	// The lock is released, so another instance leads at once.
	other := newJ10Instance(store, 600*time.Millisecond)
	if got, err := other.leader.lock.Acquire(t.Context()); err != nil || !got {
		t.Fatalf("the lock is still held after the leader failed: got=%v err=%v", got, err)
	}
}

func TestJ10ALocalCacheStoreIsNotShared(t *testing.T) {
	if j10SharedStore(cache.New(cache.NewMemoryStore(), "")) {
		t.Fatal("a memory store cannot elect a leader across processes")
	}
	if j10SharedStore(cache.New(cache.DiscardStore{}, "")) {
		t.Fatal("a discard store cannot elect a leader")
	}
}

func TestJ10HeartbeatIsFreshThenStale(t *testing.T) {
	t.Setenv("J10_HEARTBEAT_DIR", t.TempDir())

	if _, err := J10CheckHeartbeat(J10RoleWorker, time.Minute, time.Now()); err == nil {
		t.Fatal("a worker that never beat is healthy")
	}

	j10Heartbeat(J10RoleWorker, "working")
	state, err := J10CheckHeartbeat(J10RoleWorker, time.Minute, time.Now())
	if err != nil || state != "working" {
		t.Fatalf("fresh heartbeat: state=%q err=%v", state, err)
	}
	if _, err := J10CheckHeartbeat(J10RoleWorker, time.Minute, time.Now().Add(2*time.Minute)); err == nil {
		t.Fatal("a heartbeat two minutes old passed a one minute limit")
	}
	if _, err := J10CheckHeartbeat(J10RoleScheduler, time.Minute, time.Now()); err == nil {
		t.Fatal("the scheduler is healthy on the worker's heartbeat")
	}
}

func TestJ10TheHorizonViewAndThePoolsListTheSameQueues(t *testing.T) {
	if got, want := j09QueueNames, J10Queues(); !slices.Equal(got, want) {
		t.Fatalf("horizon:manage lists %v, the worker pools read %v", got, want)
	}
}

// j10ScriptedLock is a lock whose answers the test chooses. Acquire succeeds
// once, so a leader that steps down stays on standby.
type j10ScriptedLock struct {
	acquired atomic.Bool
	refresh  func(ctx context.Context) (bool, error)
	released atomic.Bool
}

func (l *j10ScriptedLock) Acquire(context.Context) (bool, error) {
	return l.acquired.CompareAndSwap(false, true), nil
}

func (l *j10ScriptedLock) Refresh(ctx context.Context) (bool, error) { return l.refresh(ctx) }

func (l *j10ScriptedLock) Release(context.Context) (bool, error) {
	l.released.Store(true)

	return true, nil
}

// j10StubbornChild ignores Stop and ends only when it is killed.
type j10StubbornChild struct {
	done   chan error
	killed atomic.Int64 // unix nanoseconds of the kill
}

func (c *j10StubbornChild) Stop() {}

func (c *j10StubbornChild) Kill() {
	if c.killed.CompareAndSwap(0, time.Now().UnixNano()) {
		c.done <- nil
		close(c.done)
	}
}

func (c *j10StubbornChild) Done() <-chan error { return c.done }

// j10Lead runs one leader with the scripted lock until the child has ended,
// and returns how long after the start that took.
func j10Lead(t *testing.T, lock *j10ScriptedLock, child j10Child, ttl, killAfter time.Duration) time.Duration {
	t.Helper()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	started := time.Now()
	leader := &j10Leader{
		lock:      lock,
		ttl:       ttl,
		poll:      10 * time.Millisecond,
		killAfter: killAfter,
		start:     func(context.Context) (j10Child, error) { return child, nil },
		state:     func(string) {},
		note:      func(string) {},
	}
	go func() { _ = leader.run(ctx) }()

	select {
	case <-child.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("the scheduler was never stopped")
	}

	return time.Since(started)
}

func TestJ10TheLeaderStepsDownBeforeTheLockExpiresWhenRenewalFails(t *testing.T) {
	ttl := 900 * time.Millisecond
	lock := &j10ScriptedLock{refresh: func(context.Context) (bool, error) { return false, errors.New("redis is down") }}

	elapsed := j10Lead(t, lock, newJ10FakeChild(), ttl, time.Second)
	// The scheduler stops at ttl - ttl/3 after the last renewal, before the
	// lock can pass to another instance.
	if elapsed >= ttl {
		t.Fatalf("the scheduler ran %s, as long as the lock lifetime %s", elapsed, ttl)
	}
	j10Eventually(t, "the lock to be given back", lock.released.Load)
}

func TestJ10TheLeaderStepsDownAtOnceWhenAnotherInstanceHoldsTheLock(t *testing.T) {
	ttl := 900 * time.Millisecond
	lock := &j10ScriptedLock{refresh: func(context.Context) (bool, error) { return false, nil }}

	elapsed := j10Lead(t, lock, newJ10FakeChild(), ttl, time.Second)
	if elapsed >= ttl*2/3+300*time.Millisecond {
		t.Fatalf("the scheduler ran %s after the lock was lost", elapsed)
	}
}

func TestJ10ABlockedRenewalCannotKeepTheSchedulerPastTheDeadline(t *testing.T) {
	ttl := 900 * time.Millisecond
	// Ignores its context for longer than the lock lives.
	lock := &j10ScriptedLock{refresh: func(ctx context.Context) (bool, error) {
		time.Sleep(3 * time.Second)

		return true, nil
	}}

	elapsed := j10Lead(t, lock, newJ10FakeChild(), ttl, time.Second)
	if elapsed >= ttl {
		t.Fatalf("a renewal that never returned kept the scheduler for %s (lock lifetime %s)", elapsed, ttl)
	}
}

func TestJ10ASchedulerThatIgnoresStopIsKilledAfterTheGracePeriod(t *testing.T) {
	ttl := 900 * time.Millisecond
	grace := 300 * time.Millisecond
	lock := &j10ScriptedLock{refresh: func(context.Context) (bool, error) { return false, nil }}
	child := &j10StubbornChild{done: make(chan error, 1)}

	started := time.Now()
	j10Lead(t, lock, child, ttl, grace)

	killed := time.Unix(0, child.killed.Load())
	if child.killed.Load() == 0 {
		t.Fatal("the scheduler was never killed")
	}
	// Lost at the first renewal (ttl/3), killed one grace period later.
	if gap := killed.Sub(started); gap < ttl/3+grace-50*time.Millisecond {
		t.Fatalf("killed after %s, before the grace period of %s was over", gap, grace)
	}
}
