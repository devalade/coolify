package jobs

// J-10: the probe that `queue:check` dispatches to prove that a worker
// consumes a queue. It writes one cache key that the command reads back, so
// the check needs a cache store that the web, the worker and the command
// share (CACHE_STORE=redis).

import (
	"context"
	"fmt"
	"os"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/queue"
)

// J10QueueProbeTTL is how long the proof of a probe stays in the cache.
const J10QueueProbeTTL = 10 * time.Minute

// J10QueueProbeKey is the cache key a probe with this token writes.
func J10QueueProbeKey(token string) string {
	return "j10:queue-probe:" + token
}

func init() {
	All = append(All, J10QueueProbe{})
}

// J10QueueProbe records that a worker ran it.
type J10QueueProbe struct {
	// Token pairs the probe with the command that dispatched it.
	Token string `json:"token"`
}

// JobOptions: the dispatch chooses the queue with OnQueue; one short try.
func (J10QueueProbe) JobOptions() queue.Options {
	return queue.Options{Queue: "go-default", Tries: 1, Timeout: 30 * time.Second}
}

// Handle writes the host name and the queue worker's process ID.
func (j J10QueueProbe) Handle(ctx context.Context) error {
	host, _ := os.Hostname()
	proof := fmt.Sprintf("%s pid=%d", host, os.Getpid())
	if err := cache.Put(ctx, J10QueueProbeKey(j.Token), proof, J10QueueProbeTTL); err != nil {
		return fmt.Errorf("record the queue probe: %w", err)
	}

	return nil
}
