package bridge

import (
	"context"
	"sync"
	"time"
)

// State is what a Store knows about an envelope id.
type State uint8

const (
	// StateNew means no delivery of this id is running or done.
	StateNew State = iota
	// StateRunning means another delivery of this id holds the job.
	StateRunning
	// StateDone means a delivery of this id succeeded.
	StateDone
)

func (s State) String() string {
	switch s {
	case StateNew:
		return "new"
	case StateRunning:
		return "running"
	case StateDone:
		return "done"
	default:
		return "unknown"
	}
}

// Store records which envelope ids a Receiver has run.
//
// A durable Store (a table once the schema belongs to Go, or Redis) is what
// makes the guarantee survive a restart. The memory store dedupes the retries
// of one process, which covers a lost response.
type Store interface {
	// Reserve claims an id. It returns StateNew to the one caller that may run
	// the job, StateRunning while another caller runs it, and StateDone when it
	// already succeeded.
	Reserve(ctx context.Context, id string) (State, error)
	// Complete marks the id as done. Every later delivery is a duplicate.
	Complete(ctx context.Context, id string) error
	// Release gives up a claim whose job failed, so a retry runs again.
	Release(ctx context.Context, id string) error
}

// Defaults of a MemoryStore. Done is long, because it absorbs every retry a
// sender makes. Running is short, because a claim older than this belongs to a
// process that died and the job must run again.
const (
	DefaultStoreTTL   = 24 * time.Hour
	DefaultRunningTTL = 2 * time.Minute
)

// MemoryStore keeps the reservations in this process.
type MemoryStore struct {
	// DoneTTL is how long a finished id stays a duplicate.
	DoneTTL time.Duration
	// RunningTTL is how long a claim keeps a second delivery out.
	RunningTTL time.Duration
	// Now defaults to time.Now. Tests move it.
	Now func() time.Time

	mu      sync.Mutex
	entries map[string]memoryEntry
	reserve int
}

type memoryEntry struct {
	state State
	at    time.Time
}

// NewMemoryStore builds a store whose finished ids expire after ttl; ttl <= 0
// uses DefaultStoreTTL.
func NewMemoryStore(ttl time.Duration) *MemoryStore {
	if ttl <= 0 {
		ttl = DefaultStoreTTL
	}

	return &MemoryStore{
		DoneTTL:    ttl,
		RunningTTL: DefaultRunningTTL,
		Now:        time.Now,
		entries:    make(map[string]memoryEntry),
	}
}

func (s *MemoryStore) Reserve(_ context.Context, id string) (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.now()
	s.sweep(now)

	if entry, ok := s.entries[id]; ok && now.Sub(entry.at) <= s.ttl(entry.state) {
		return entry.state, nil
	}

	s.entries[id] = memoryEntry{state: StateRunning, at: now}

	return StateNew, nil
}

func (s *MemoryStore) Complete(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.entries[id] = memoryEntry{state: StateDone, at: s.now()}

	return nil
}

func (s *MemoryStore) Release(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	// Only a running claim is ours to drop. A late release after another
	// delivery completed the id must not forget the success.
	if entry, ok := s.entries[id]; ok && entry.state == StateRunning {
		delete(s.entries, id)
	}

	return nil
}

// sweep drops expired entries so one long-lived process does not grow without
// a bound. It runs on every thousandth reserve.
func (s *MemoryStore) sweep(now time.Time) {
	s.reserve++
	if s.reserve%1000 != 0 {
		return
	}

	for id, entry := range s.entries {
		if now.Sub(entry.at) > s.ttl(entry.state) {
			delete(s.entries, id)
		}
	}
}

func (s *MemoryStore) ttl(state State) time.Duration {
	if state == StateDone {
		return s.DoneTTL
	}

	return s.RunningTTL
}

func (s *MemoryStore) now() time.Time {
	if s.Now == nil {
		return time.Now()
	}

	return s.Now()
}
