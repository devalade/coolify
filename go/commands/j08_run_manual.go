package commands

// J-08: RunScheduledJobsManually is the Go port of schedule:run-manual. It
// dispatches the enabled backups and tasks that cron did not start, and skips
// or deletes the schedules whose resource is gone, as the PHP command does.

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"go.laravel.com/console"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/internal/status"
	"app/jobs"
	"app/models"
)

// RunScheduledJobsManually dispatches every enabled backup and task by hand.
type RunScheduledJobsManually struct {
	Type      string
	Frequency string
	Chunk     int
	Delay     int
	Max       int
	DryRun    bool
}

func (*RunScheduledJobsManually) Name() string { return "schedule:run-manual" }

func (*RunScheduledJobsManually) Description() string {
	return "Manually run scheduled database backups and tasks when cron fails"
}

func (c *RunScheduledJobsManually) Flags(flags *flag.FlagSet) {
	flags.StringVar(&c.Type, "type", "all", "Type of jobs to run: `all`, `backups`, `tasks`")
	flags.StringVar(&c.Frequency, "frequency", "", "Filter by `frequency` (daily, hourly, weekly, monthly, yearly, or a cron expression)")
	flags.IntVar(&c.Chunk, "chunk", 5, "Number of jobs to process in each `batch`")
	flags.IntVar(&c.Delay, "delay", 30, "Delay in `seconds` between batches")
	flags.IntVar(&c.Max, "max", 0, "Maximum number of jobs to process (useful for testing)")
	flags.BoolVar(&c.DryRun, "dry-run", false, "Show what would be executed without actually running jobs")
}

// j08DispatchDatabaseBackup queues DatabaseBackupJob for one backup. E-18
// provides internal/backup.RunDatabaseBackup, but its queue job does not exist
// yet, so a live run reports the gap instead of pretending the backup ran.
var j08DispatchDatabaseBackup = func(context.Context, *models.ScheduledDatabaseBackup) error {
	return fmt.Errorf("DatabaseBackupJob has no Go implementation yet (E-18 job)")
}

func (c *RunScheduledJobsManually) Run(ctx context.Context, con *console.Console) error {
	suffix := ""
	if c.DryRun {
		suffix = " (DRY RUN)"
	}
	con.Info("Starting manual execution of scheduled jobs..." + suffix)

	details := "Type: " + c.Type
	if c.Frequency != "" {
		details += ", Frequency: " + c.Frequency
	}
	details += fmt.Sprintf(", Chunk size: %d, Delay: %ds", c.Chunk, c.Delay)
	if c.Max > 0 {
		details += fmt.Sprintf(", Max jobs: %d", c.Max)
	}
	if c.DryRun {
		details += ", Dry run: enabled"
	}
	con.Info(details)

	if c.DryRun {
		con.Warn("DRY RUN MODE: No jobs will actually be dispatched")
	}

	if c.Type == "all" || c.Type == "backups" {
		if err := c.runScheduledBackups(ctx, con); err != nil {
			return err
		}
	}
	if c.Type == "all" || c.Type == "tasks" {
		if err := c.runScheduledTasks(ctx, con); err != nil {
			return err
		}
	}

	con.Info("Completed manual execution of scheduled jobs." + suffix)

	return nil
}

func (c *RunScheduledJobsManually) runScheduledBackups(ctx context.Context, con *console.Console) error {
	con.Info("Processing scheduled database backups...")

	query := model.Query[models.ScheduledDatabaseBackup]().WhereEq("enabled", true).OrderBy("id")
	if c.Frequency != "" {
		query = query.WhereEq("frequency", c.Frequency)
	}

	backups, err := query.Get(ctx)
	if err != nil {
		return fmt.Errorf("list the enabled backups: %w", err)
	}

	if len(backups) == 0 {
		con.Info("No enabled scheduled backups found" + j08FrequencyNote(c.Frequency) + ".")

		return nil
	}

	valid := make([]models.ScheduledDatabaseBackup, 0, len(backups))
	for index := range backups {
		backup := &backups[index]
		database, err := j08MorphedDatabase(ctx, backup.DatabaseType, backup.DatabaseID)
		if err != nil {
			return err
		}
		if database == nil {
			con.Warnf("Deleting backup %d - missing database", backup.ID)
			if err := model.Delete(ctx, backup); err != nil {
				return fmt.Errorf("delete backup %d: %w", backup.ID, err)
			}

			continue
		}

		server, err := backup.Server(ctx, database)
		if err != nil {
			return err
		}
		if server == nil {
			con.Warnf("Deleting backup %d - missing server", backup.ID)
			if err := model.Delete(ctx, backup); err != nil {
				return fmt.Errorf("delete backup %d: %w", backup.ID, err)
			}

			continue
		}

		skippable, reason, err := c.skipServer(ctx, server)
		if err != nil {
			return err
		}
		if skippable {
			con.Warnf("Skipping backup %d - %s", backup.ID, reason)

			continue
		}

		valid = append(valid, *backup)
	}

	if c.Max > 0 && len(valid) > c.Max {
		valid = valid[:c.Max]
		con.Infof("Limited to %d scheduled backups for testing", c.Max)
	}

	con.Info(fmt.Sprintf("Found %d valid scheduled backups to process", len(valid)) + j08FrequencyNote(c.Frequency))

	batches := j08Chunks(valid, c.Chunk)
	for index, batch := range batches {
		con.Infof("Processing backup batch %d of %d (%d items)", index+1, len(batches), len(batch))

		for batchIndex := range batch {
			backup := &batch[batchIndex]
			label := fmt.Sprintf("%s (ID: %d, Frequency: %s)", j08BackupName(backup), backup.ID, backup.Frequency)
			if c.DryRun {
				con.Info("🔍 Would dispatch backup job for: " + label)

				continue
			}
			if err := j08DispatchDatabaseBackup(ctx, backup); err != nil {
				con.Errorf("✗ Failed to dispatch backup job for %d: %v", backup.ID, err)
				slog.ErrorContext(ctx, "dispatch the scheduled backup", "backup_id", backup.ID, "error", err)

				continue
			}
			con.Info("✓ Dispatched backup job for: " + label)
		}

		if err := c.waitBetweenBatches(ctx, con, index, len(batches)); err != nil {
			return err
		}
	}

	return nil
}

func (c *RunScheduledJobsManually) runScheduledTasks(ctx context.Context, con *console.Console) error {
	con.Info("Processing scheduled tasks...")

	query := model.Query[models.ScheduledTask]().WhereEq("enabled", true).OrderBy("id")
	if c.Frequency != "" {
		query = query.WhereEq("frequency", c.Frequency)
	}

	tasks, err := query.Get(ctx)
	if err != nil {
		return fmt.Errorf("list the enabled scheduled tasks: %w", err)
	}

	if len(tasks) == 0 {
		con.Info("No enabled scheduled tasks found" + j08FrequencyNote(c.Frequency) + ".")

		return nil
	}

	valid := make([]models.ScheduledTask, 0, len(tasks))
	for index := range tasks {
		task := &tasks[index]
		if err := model.LoadMissing(ctx, task, "service", "application"); err != nil {
			return fmt.Errorf("load the resource of scheduled task %d: %w", task.ID, err)
		}

		server, err := task.Server(ctx)
		if err != nil {
			return err
		}
		if server == nil {
			con.Warnf("Deleting task %d - missing server", task.ID)
			if err := model.Delete(ctx, task); err != nil {
				return fmt.Errorf("delete scheduled task %d: %w", task.ID, err)
			}

			continue
		}

		skippable, reason, err := c.skipServer(ctx, server)
		if err != nil {
			return err
		}
		if skippable {
			con.Warnf("Skipping task %d - %s", task.ID, reason)

			continue
		}

		if task.Service == nil && task.Application == nil {
			con.Warnf("Deleting task %d - missing service and application", task.ID)
			if err := model.Delete(ctx, task); err != nil {
				return fmt.Errorf("delete scheduled task %d: %w", task.ID, err)
			}

			continue
		}

		if task.Application != nil && !strings.Contains(task.Application.Status, "running") {
			con.Warnf("Skipping task %d - application not running", task.ID)

			continue
		}
		if task.Service != nil {
			running, err := j08ServiceRunning(ctx, task.Service)
			if err != nil {
				return fmt.Errorf("read the status of service %d: %w", task.Service.ID, err)
			}
			if !running {
				con.Warnf("Skipping task %d - service not running", task.ID)

				continue
			}
		}

		valid = append(valid, *task)
	}

	if c.Max > 0 && len(valid) > c.Max {
		valid = valid[:c.Max]
		con.Infof("Limited to %d scheduled tasks for testing", c.Max)
	}

	con.Info(fmt.Sprintf("Found %d valid scheduled tasks to process", len(valid)) + j08FrequencyNote(c.Frequency))

	batches := j08Chunks(valid, c.Chunk)
	for index, batch := range batches {
		con.Infof("Processing task batch %d of %d (%d items)", index+1, len(batches), len(batch))

		for batchIndex := range batch {
			task := &batch[batchIndex]
			label := fmt.Sprintf("%s (ID: %d, Frequency: %s)", task.Name, task.ID, task.Frequency)
			if c.DryRun {
				con.Info("🔍 Would dispatch task job for: " + label)

				continue
			}
			if _, err := queue.Dispatch(ctx, jobs.NewScheduledTask(task, "")); err != nil {
				con.Errorf("✗ Failed to dispatch task job for %d: %v", task.ID, err)
				slog.ErrorContext(ctx, "dispatch the scheduled task", "task_id", task.ID, "error", err)

				continue
			}
			con.Info("✓ Dispatched task job for: " + label)
		}

		if err := c.waitBetweenBatches(ctx, con, index, len(batches)); err != nil {
			return err
		}
	}

	return nil
}

// skipServer applies the server-level checks that both loops share.
func (c *RunScheduledJobsManually) skipServer(ctx context.Context, server *models.Server) (bool, string, error) {
	if err := j08LoadServerSettings(ctx, server); err != nil {
		return false, "", err
	}
	if !server.IsFunctional() {
		return true, "server not functional", nil
	}

	if !j08IsCloud(ctx) {
		return false, "", nil
	}
	if server.TeamID == 0 {
		return false, "", nil
	}

	paid, err := j08SubscriptionPaid(ctx, server.TeamID)
	if err != nil {
		return false, "", err
	}
	if !paid {
		return true, "subscription not paid", nil
	}

	return false, "", nil
}

// waitBetweenBatches sleeps between batches, as the PHP command does, and
// stops settling when the context ends.
func (c *RunScheduledJobsManually) waitBetweenBatches(ctx context.Context, con *console.Console, index, total int) error {
	if index >= total-1 || c.DryRun {
		return nil
	}

	con.Infof("Waiting %d seconds before next batch...", c.Delay)
	timer := time.NewTimer(time.Duration(c.Delay) * time.Second)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// j08ServiceRunning aggregates the stored statuses of a service's
// applications and databases, as Service::getStatusAttribute() does, and
// reports whether the service runs.
func j08ServiceRunning(ctx context.Context, service *models.Service) (bool, error) {
	applications, err := model.Query[models.ServiceApplication]().WhereEq("service_id", service.ID).Get(ctx)
	if err != nil {
		return false, fmt.Errorf("list the applications of service %d: %w", service.ID, err)
	}
	databases, err := model.Query[models.ServiceDatabase]().WhereEq("service_id", service.ID).Get(ctx)
	if err != nil {
		return false, fmt.Errorf("list the databases of service %d: %w", service.ID, err)
	}

	statuses := make([]string, 0, len(applications)+len(databases))
	for _, application := range applications {
		if application.IsRemovedFromCompose || application.ExcludeFromStatus || strings.Contains(application.Status, ":excluded") {
			continue
		}
		statuses = append(statuses, strings.SplitN(application.Status, ":excluded", 2)[0])
	}
	for _, database := range databases {
		if database.IsRemovedFromCompose || database.ExcludeFromStatus || strings.Contains(database.Status, ":excluded") {
			continue
		}
		statuses = append(statuses, strings.SplitN(database.Status, ":excluded", 2)[0])
	}
	if len(statuses) == 0 {
		return false, nil
	}

	return strings.Contains(status.AggregateFromStrings(statuses, 0, false), "running"), nil
}

// j08BackupName is the label of a backup schedule. The table has no name
// column; PHP's accessor falls back to the description.
func j08BackupName(backup *models.ScheduledDatabaseBackup) string {
	if backup.Description != nil && strings.TrimSpace(*backup.Description) != "" {
		return *backup.Description
	}

	return fmt.Sprintf("backup %d", backup.ID)
}

// j08FrequencyNote is the tail of the "No ... found" and "Found ..." lines.
func j08FrequencyNote(frequency string) string {
	if frequency == "" {
		return ""
	}

	return fmt.Sprintf(" with frequency '%s'", frequency)
}

// j08Chunks splits values into chunks of at most size items. A size of zero or
// less becomes one chunk, so a bad option never loses a job.
func j08Chunks[T any](values []T, size int) [][]T {
	if size <= 0 || size >= len(values) {
		if len(values) == 0 {
			return nil
		}

		return [][]T{values}
	}

	chunks := make([][]T, 0, (len(values)+size-1)/size)
	for start := 0; start < len(values); start += size {
		end := start + size
		if end > len(values) {
			end = len(values)
		}
		chunks = append(chunks, values[start:end])
	}

	return chunks
}
