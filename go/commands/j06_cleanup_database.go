package commands

// J-06: CleanupDatabase is the Go port of cleanup:database. It deletes the
// history rows older than the retention, in batches, so one long DELETE does
// not lock a large table.

import (
	"context"
	"flag"
	"fmt"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/console"
	"go.laravel.com/db"

	"app/models"
)

// j06DeleteBatchSize is CleanupDatabase::DELETE_BATCH_SIZE.
const j06DeleteBatchSize = 1000

// CleanupDatabase removes the rows that outlived their retention.
type CleanupDatabase struct {
	Yes      bool
	KeepDays int
}

func (*CleanupDatabase) Name() string        { return "cleanup:database" }
func (*CleanupDatabase) Description() string { return "Cleanup database" }

func (c *CleanupDatabase) Flags(flags *flag.FlagSet) {
	flags.BoolVar(&c.Yes, "yes", false, "Delete the rows instead of only counting them")
	flags.IntVar(&c.KeepDays, "keep-days", 60, "Days of history to keep")
}

func (c *CleanupDatabase) Run(ctx context.Context, con *console.Console) error {
	if c.Yes {
		con.Info("Running database cleanup...")
	} else {
		con.Info("Running database cleanup in dry-run mode...")
	}

	keepDays := c.KeepDays
	if keepDays == 0 {
		keepDays = 60
	}
	con.Infof("Keep days: %d", keepDays)

	now := time.Now()
	lifetime := config.From(ctx).Session.Lifetime

	if err := c.cleanupTable(ctx, con, "failed_jobs", "failed_at", now.AddDate(0, 0, -1), nil); err != nil {
		return err
	}

	// A session older than its lifetime can no longer be used, so it is not
	// kept for the retention days. last_activity is a Unix timestamp.
	if err := c.cleanupTable(ctx, con, "sessions", "last_activity", now.Add(-lifetime).Unix(), nil); err != nil {
		return err
	}

	if err := c.cleanupTable(ctx, con, "activity_log", "created_at", now.AddDate(0, 0, -keepDays), nil); err != nil {
		return err
	}

	auditCutoff := now.AddDate(0, 0, -90)
	count, err := db.Table("audit_events").WhereLt("created_at", auditCutoff).Count(ctx)
	if err != nil {
		return fmt.Errorf("count the expired audit events: %w", err)
	}
	con.Linef("Delete %d entries from audit_events.", count)
	if c.Yes {
		if err := j06PruneAuditEvents(ctx, auditCutoff); err != nil {
			return err
		}
	}

	if err := c.cleanupTable(ctx, con, "application_deployment_queues", "created_at", now.AddDate(0, 0, -keepDays), nil); err != nil {
		return err
	}
	if err := c.cleanupTable(ctx, con, "scheduled_task_executions", "created_at", now.AddDate(0, 0, -keepDays), nil); err != nil {
		return err
	}

	// Backup retention removes only successful runs. A failed run has no file,
	// so only its record is left.
	if err := c.cleanupTable(ctx, con, "scheduled_database_backup_executions", "created_at", now.AddDate(0, 0, -keepDays),
		func(query *db.Query) *db.Query {
			return query.WhereEq("status", "failed")
		}); err != nil {
		return err
	}

	active := make([]string, 0, len(models.ActiveRunnerStatuses()))
	for _, status := range models.ActiveRunnerStatuses() {
		active = append(active, string(status))
	}

	return c.cleanupTable(ctx, con, "github_runner_executions", "created_at", now.AddDate(0, 0, -keepDays),
		func(query *db.Query) *db.Query {
			return query.WhereNotIn("status", active)
		})
}

// cleanupTable deletes the rows older than olderThan in batches, so a large
// table is not locked by one long DELETE. Unless --yes, it only reports them.
func (c *CleanupDatabase) cleanupTable(ctx context.Context, con *console.Console, table, column string, olderThan any, constraint func(*db.Query) *db.Query) error {
	query := func() *db.Query {
		q := db.Table(table).WhereLt(column, olderThan)
		if constraint != nil {
			q = constraint(q)
		}

		return q
	}

	count, err := query().Count(ctx)
	if err != nil {
		return fmt.Errorf("count the expired rows of %s: %w", table, err)
	}
	con.Linef("Delete %d entries from %s.", count, table)
	if !c.Yes {
		return nil
	}

	for {
		// The database layer refuses a DELETE with a limit, so the batch is a
		// subquery on the same table.
		batch := query().Select("id").OrderBy("id").Limit(j06DeleteBatchSize)
		deleted, err := db.Table(table).WhereIn("id", batch).Delete(ctx)
		if err != nil {
			return fmt.Errorf("delete the expired rows of %s: %w", table, err)
		}
		if deleted == 0 {
			return nil
		}
	}
}

// j06PruneAuditEvents is AuditEvent::pruneExpired(): the audit events older
// than the cutoff, in batches.
func j06PruneAuditEvents(ctx context.Context, olderThan time.Time) error {
	for {
		batch := db.Table("audit_events").Select("id").WhereLt("created_at", olderThan).OrderBy("id").Limit(j06DeleteBatchSize)
		deleted, err := db.Table("audit_events").WhereIn("id", batch).Delete(ctx)
		if err != nil {
			return fmt.Errorf("prune the expired audit events: %w", err)
		}
		if deleted == 0 {
			return nil
		}
	}
}
