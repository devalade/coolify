package commands

// J-10: health of the long-running processes. A worker and the scheduler
// leader write a heartbeat file every few seconds; the container health check
// runs workers:health, which fails when the file is missing or old. The web
// process has /up. A worker beats from a framework tick, which only runs when
// the host is a queue worker, so the web process never writes one.

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/console"
	"go.laravel.com/queue"
)

// Roles that write a heartbeat.
const (
	J10RoleWorker    = "worker"
	J10RoleScheduler = "scheduler"
)

// J10HeartbeatEvery is how often a worker beats.
const J10HeartbeatEvery = 15 * time.Second

// J10WorkerTickName names the worker heartbeat tick in logs.
const J10WorkerTickName = "j10-worker-heartbeat"

func init() {
	All = append(All, &WorkersHealth{})
}

// J10Ticks are the ticks of J-10 for Options.Ticks. The tick runs only in a
// queue worker.
func J10Ticks() []laravel.Tick {
	return []laravel.Tick{{
		Name:        J10WorkerTickName,
		Every:       J10HeartbeatEvery,
		Immediately: true,
		When:        func(host laravel.Host) bool { return host.IsWorker() },
		Run:         J10WorkerHeartbeat,
	}}
}

// J10WorkerHeartbeat proves that the worker can still reach Redis, where its
// queues live, and then writes the heartbeat. A failure leaves the file to
// age, so the health check turns red after its max age.
func J10WorkerHeartbeat(ctx context.Context) error {
	host, ok := laravel.CurrentHost(ctx)
	if ok && len(host.Queues) > 0 {
		if _, _, err := queue.From(ctx).Sizes(ctx, host.Connection, host.Queues[0]); err != nil {
			return fmt.Errorf("read the size of the queue %s: %w", host.Queues[0], err)
		}
	}

	j10Heartbeat(J10RoleWorker, "working")

	return nil
}

// j10HeartbeatPath is where a role keeps its heartbeat. J10_HEARTBEAT_DIR
// moves it; the default is the container's temp directory, which is not shared
// between containers.
func j10HeartbeatPath(role string) string {
	dir := os.Getenv("J10_HEARTBEAT_DIR")
	if dir == "" {
		dir = os.TempDir()
	}

	return filepath.Join(dir, "coolify-go-"+role+".heartbeat")
}

// j10Heartbeat records the time and the state of a role. It never fails the
// process: a missed beat is what the health check reports.
func j10Heartbeat(role, state string) {
	path := j10HeartbeatPath(role)
	line := time.Now().UTC().Format(time.RFC3339) + " " + state + "\n"
	if err := os.WriteFile(path, []byte(line), 0o600); err != nil {
		slog.Warn("write the heartbeat", "path", path, "error", err)
	}
}

// J10CheckHeartbeat reports an error when the role has not beaten within maxAge.
func J10CheckHeartbeat(role string, maxAge time.Duration, now time.Time) (string, error) {
	path := j10HeartbeatPath(role)
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("no heartbeat of the %s: %w", role, err)
	}

	fields := strings.Fields(string(data))
	if len(fields) < 2 {
		return "", fmt.Errorf("the heartbeat file %s is empty or malformed", path)
	}
	beat, err := time.Parse(time.RFC3339, fields[0])
	if err != nil {
		return "", fmt.Errorf("the heartbeat file %s has no time: %w", path, err)
	}
	if age := now.Sub(beat); age > maxAge {
		return "", fmt.Errorf("the %s last beat %s ago (limit %s)", role, age.Truncate(time.Second), maxAge)
	}

	return fields[1], nil
}

// WorkersHealth is the container health check of the worker and scheduler
// services.
type WorkersHealth struct {
	// Role is worker or scheduler.
	Role string
	// MaxAge is the longest accepted time since the last beat, in seconds.
	MaxAge int
}

func (*WorkersHealth) Name() string { return "workers:health" }

func (*WorkersHealth) Description() string {
	return "Exit with an error when the worker or the scheduler of this container stopped beating"
}

func (c *WorkersHealth) Flags(flags *flag.FlagSet) {
	flags.StringVar(&c.Role, "role", J10RoleWorker, "Process to check: worker or scheduler")
	flags.IntVar(&c.MaxAge, "max-age", 60, "Longest accepted `seconds` since the last heartbeat")
}

func (c *WorkersHealth) Run(_ context.Context, con *console.Console) error {
	if c.Role != J10RoleWorker && c.Role != J10RoleScheduler {
		return errors.New("--role must be worker or scheduler")
	}

	state, err := J10CheckHeartbeat(c.Role, time.Duration(c.MaxAge)*time.Second, time.Now())
	if err != nil {
		return err
	}
	con.Successf("The %s is %s.", c.Role, state)

	return nil
}
