package listeners

// J-09: Horizon kept a history of every job it ran. With the Go queue, that
// history is the worker's own log: each attempt is logged with the values that
// identify it, and the job's OpenTelemetry span (enabled with OTEL_* in .env)
// carries the same context, so a log line links to its trace.

import (
	"context"
	"log/slog"
	"time"

	"go.laravel.com/queue"
)

// J09SlowJob is how long an attempt may run before it is logged at warning.
const J09SlowJob = 30 * time.Second

// J09LogJobProcessed records an attempt in the log. A successful job is a
// debug line, so the default level stays quiet; a slow attempt is a warning,
// and a failed one is left to [J09LogJobFailed], which has the error.
func J09LogJobProcessed(ctx context.Context, e queue.JobProcessed) error {
	attrs := []any{
		"job", e.Job.Name,
		"id", string(e.Job.ID),
		"connection", e.Job.Connection,
		"queue", e.Job.Queue,
		"attempt", e.Job.Attempt,
		"outcome", e.Outcome.String(),
		"duration", e.Duration,
	}

	switch {
	case e.Outcome == queue.Failed:
		// JobFailed logs the error; a second line would only add noise.
	case e.Duration >= J09SlowJob:
		slog.WarnContext(ctx, "slow queue job", attrs...)
	default:
		slog.DebugContext(ctx, "queue job processed", attrs...)
	}

	return nil
}

// J09LogJobFailed records a permanent failure with the values an operator
// needs to find the job again and retry it.
func J09LogJobFailed(ctx context.Context, e queue.JobFailed) error {
	slog.ErrorContext(ctx, "queue job failed permanently",
		"job", e.Job.Name,
		"id", string(e.Job.ID),
		"connection", e.Job.Connection,
		"queue", e.Job.Queue,
		"attempt", e.Job.Attempt,
		"error", e.Err,
	)

	return nil
}
