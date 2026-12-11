package commands

import (
	"context"

	"go.laravel.com/schedule"
)

// Schedule is App\Console\Kernel::schedule(). J-01 owns every entry of the PHP
// schedule; see j01_schedule.go. J-10: only with GO_SCHEDULER_ENABLED=true;
// otherwise the Go scheduler runs the Go-only tasks of j10_schedule.go.
func Schedule(ctx context.Context, s *schedule.Schedule) {
	j10Schedule(ctx, s, j10FullScheduleEnabled())
}
