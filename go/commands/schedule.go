package commands

import (
	"context"

	"go.laravel.com/schedule"
)

// Schedule is App\Console\Kernel::schedule(). J-01 owns every entry of the PHP
// schedule; see j01_schedule.go.
func Schedule(ctx context.Context, s *schedule.Schedule) {
	j01Schedule(ctx, s)
}
