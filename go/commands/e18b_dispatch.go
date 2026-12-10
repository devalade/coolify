package commands

// E-18b: schedule:run-manual dispatches the Go DatabaseBackupJob.

import (
	"context"

	"go.laravel.com/queue"

	"app/jobs"
	"app/models"
)

func init() {
	j08DispatchDatabaseBackup = func(ctx context.Context, backup *models.ScheduledDatabaseBackup) error {
		_, err := queue.Dispatch(ctx, jobs.NewDatabaseBackup(backup, ""))

		return err
	}
}
