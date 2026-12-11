package commands

// J-10: which schedule a Go scheduler runs.
//
// PHP's schedule:work still runs the whole App\Console\Kernel schedule, and
// the Go lock keys differ from PHP's, so a Go scheduler that ran the whole J-01
// table beside it would run every task twice (server checks, update checks,
// warning emails, cleanups). Until the cutover the Go scheduler therefore runs
// only the tasks PHP does not run for it: the hourly upload cleanups that the
// U-27 tick did. GO_SCHEDULER_ENABLED=true switches on the full J-01 table; set
// it together with SCHEDULER_ENABLED=false for PHP at the cutover, never before.

import (
	"context"
	"time"

	laravelconfig "go.laravel.com/config"
	"go.laravel.com/schedule"
)

// J10FullScheduleEnv switches the Go scheduler to the whole J-01 schedule.
const J10FullScheduleEnv = "GO_SCHEDULER_ENABLED"

// j10GoOnlyTasks are the tasks of the Go scheduler before the cutover. The
// chunks and the staged imports of uploads through the Go UI live in the Go
// storage volume, which PHP's scheduler cannot clean.
func j10GoOnlyTasks() []j01Task {
	return []j01Task{
		{name: "uploads:clear", expression: "0 * * * *", overlapFor: 55 * time.Minute},
		{name: "cleanup:database-import-uploads", expression: "0 * * * *", onOneRunner: true},
	}
}

// j10Schedule registers the full J-01 schedule or only the Go tasks.
func j10Schedule(ctx context.Context, s *schedule.Schedule, full bool) {
	if full {
		j01Schedule(ctx, s)

		return
	}

	options := j01Options{appTimezone: "UTC"}.normalize()
	for _, task := range j10GoOnlyTasks() {
		j01Register(s, task, options)
	}
}

// j10FullScheduleEnabled reads GO_SCHEDULER_ENABLED, false when unset.
func j10FullScheduleEnabled() bool {
	return laravelconfig.ReadEnv(laravelconfig.Root()).Bool(J10FullScheduleEnv, false)
}
