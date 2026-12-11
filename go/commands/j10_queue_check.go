package commands

// J-10: queue:check proves that a worker consumes each queue. It dispatches a
// probe job to every queue (or to --queue), then waits until the job has
// written its proof to the shared cache. Run it after a deploy on the staging
// host: `docker compose exec go ./app queue:check`.

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/console"
	"go.laravel.com/queue"
	"go.laravel.com/str"

	"app/jobs"
)

func init() {
	All = append(All, &QueueCheck{})
}

// QueueCheck dispatches probe jobs and waits for a worker to run them.
type QueueCheck struct {
	// Queue is a comma-separated list; empty checks every queue with a consumer.
	Queue string
	// Connection is the queue connection, empty for the default.
	Connection string
	// Wait is how long to wait for each probe, in seconds.
	Wait int
}

func (*QueueCheck) Name() string { return "queue:check" }

func (*QueueCheck) Description() string {
	return "Dispatch a probe job to each queue and wait until a worker has run it"
}

func (c *QueueCheck) Flags(flags *flag.FlagSet) {
	flags.StringVar(&c.Queue, "queue", "", "Comma-separated queue `list`, default every Go queue")
	flags.StringVar(&c.Connection, "connection", "", "Queue `connection`, default the application's default")
	flags.IntVar(&c.Wait, "wait", 60, "Seconds to wait for each probe")
}

func (c *QueueCheck) Run(ctx context.Context, con *console.Console) error {
	connection := c.Connection
	if connection == "" {
		connection = queue.From(ctx).DefaultConnection()
	}
	if connection == "sync" || connection == "discard" {
		return fmt.Errorf("the %s queue connection runs or drops a job in this process, so it proves nothing about the workers: set QUEUE_CONNECTION=redis", connection)
	}
	if !j10SharedStore(cache.From(ctx)) {
		return errors.New("the cache store is not shared between processes, so the proof of a worker cannot reach this command: set CACHE_STORE=redis")
	}

	queues := J10Queues()
	if c.Queue != "" {
		queues = nil
		for _, name := range strings.Split(c.Queue, ",") {
			queues = append(queues, strings.TrimSpace(name))
		}
	}

	var failed []string
	for _, name := range queues {
		proof, err := c.probe(ctx, connection, name)
		if err != nil {
			con.Errorf("%s:%s: %v", connection, name, err)
			failed = append(failed, name)

			continue
		}
		con.Successf("%s:%s ran the probe on %s.", connection, name, proof)
	}

	if len(failed) > 0 {
		return fmt.Errorf("no worker ran the probe on %s", strings.Join(failed, ", "))
	}

	return nil
}

// probe dispatches one probe to the queue and waits for its proof.
func (c *QueueCheck) probe(ctx context.Context, connection, name string) (string, error) {
	token := str.UUID7()
	key := jobs.J10QueueProbeKey(token)
	if _, err := queue.From(ctx).Connection(connection).OnQueue(name).Dispatch(ctx, jobs.J10QueueProbe{Token: token}); err != nil {
		return "", fmt.Errorf("dispatch the probe: %w", err)
	}

	wait := time.Duration(c.Wait) * time.Second
	deadline := time.Now().Add(wait)
	for {
		proof, found, err := cache.Get[string](ctx, key)
		if err != nil {
			return "", fmt.Errorf("read the proof: %w", err)
		}
		if found {
			_ = cache.Forget(ctx, key)

			return proof, nil
		}
		if time.Now().After(deadline) {
			return "", fmt.Errorf("not run within %s: start a worker that reads this queue", wait)
		}

		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}
