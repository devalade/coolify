package commands

// J-08: ScheduledJobDiagnostics is the Go port of scheduled:diagnostics. It
// reports what the scheduler would do now and never writes: no cache entry, no
// state row, no queue item.

import (
	"context"
	"flag"
	"fmt"
	"strconv"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/console"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/internal/serverchecks"
	"app/models"
)

// ScheduledJobDiagnostics prints the scheduled state, the due schedules, and
// the open deliveries of the instance.
type ScheduledJobDiagnostics struct {
	// Type narrows the report: docker-cleanup, backups, tasks, server-jobs,
	// deliveries, or all.
	Type string
	// Server filters the server-based sections by server ID.
	Server string
}

func (*ScheduledJobDiagnostics) Name() string { return "scheduled:diagnostics" }

func (*ScheduledJobDiagnostics) Description() string {
	return "Inspect scheduled job state, due schedules, and open deliveries without changing anything"
}

func (c *ScheduledJobDiagnostics) Flags(flags *flag.FlagSet) {
	flags.StringVar(&c.Type, "type", "all", "Type to inspect: `docker-cleanup`, `backups`, `tasks`, `server-jobs`, `deliveries`, `all`")
	flags.StringVar(&c.Server, "server", "", "Filter by server `ID`")
}

func (c *ScheduledJobDiagnostics) Run(ctx context.Context, con *console.Console) error {
	serverID, err := c.serverFilter()
	if err != nil {
		return err
	}

	c.heartbeat(ctx, con)

	sections := []struct {
		types []string
		run   func(context.Context, *console.Console, int64) error
	}{
		{[]string{"all", "docker-cleanup"}, c.inspectDockerCleanups},
		{[]string{"all", "backups"}, func(ctx context.Context, con *console.Console, _ int64) error {
			return c.inspectBackups(ctx, con)
		}},
		{[]string{"all", "tasks"}, func(ctx context.Context, con *console.Console, _ int64) error {
			return c.inspectTasks(ctx, con)
		}},
		{[]string{"all", "server-jobs"}, c.inspectServerJobs},
		{[]string{"all", "deliveries"}, func(ctx context.Context, con *console.Console, _ int64) error {
			return c.inspectDeliveries(ctx, con)
		}},
	}

	for _, section := range sections {
		if !j08Contains(section.types, c.Type) {
			continue
		}
		if err := section.run(ctx, con, serverID); err != nil {
			return err
		}
	}

	return nil
}

// serverFilter is the --server option as an ID, or 0 when it is empty.
func (c *ScheduledJobDiagnostics) serverFilter() (int64, error) {
	if c.Server == "" {
		return 0, nil
	}
	id, err := strconv.ParseInt(c.Server, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("--server must be a server ID, got %q", c.Server)
	}

	return id, nil
}

// heartbeat reports the last time ScheduledJobManager wrote its cache entry.
// The Go scheduler does not write it yet, so a missing entry is expected.
func (c *ScheduledJobDiagnostics) heartbeat(ctx context.Context, con *console.Console) {
	raw, seen, err := cache.Get[string](ctx, "scheduled-job-manager:heartbeat")
	if err != nil {
		con.Errorf("Scheduler heartbeat: could not be read (%v)", err)
		con.NewLine()

		return
	}
	if !seen || raw == "" {
		con.Error("Scheduler heartbeat: MISSING — ScheduledJobManager may not be running")
		con.NewLine()

		return
	}

	at, err := j08ParseTimestamp(raw)
	if err != nil {
		con.Infof("Scheduler heartbeat: %s", raw)
		con.NewLine()

		return
	}

	con.Infof("Scheduler heartbeat: %s (%s)", raw, date.ForHumans(ctx, at))
	con.NewLine()
}

func (c *ScheduledJobDiagnostics) inspectDockerCleanups(ctx context.Context, con *console.Console, serverID int64) error {
	con.Info("=== Docker Cleanup Jobs ===")

	servers, err := c.servers(ctx, serverID)
	if err != nil {
		return err
	}

	now := date.Now(ctx)
	rows := make([][]string, 0, len(servers))
	for index := range servers {
		server := &servers[index]
		frequency := serverchecks.TranslateCron(j08ServerDockerCleanupFrequency(server))
		dedupKey := fmt.Sprintf("docker-cleanup:%d", server.ID)
		timezone := j08ServerTimezone(server)

		lastState, err := j08LastScheduledFor(ctx, dedupKey)
		if err != nil {
			return err
		}

		lastExecution, err := model.Query[models.DockerCleanupExecution]().
			WhereEq("server_id", server.ID).
			OrderByDesc("created_at").
			First(ctx)
		execution := "never"
		if err == nil {
			execution = string(lastExecution.Status) + " @ " + j08Timestamp(lastExecution.CreatedAt)
		} else if !db.IsNotFound(err) {
			return fmt.Errorf("read the last docker cleanup of server %d: %w", server.ID, err)
		}

		rows = append(rows, []string{
			strconv.FormatInt(server.ID, 10),
			server.Name,
			timezone,
			frequency,
			dedupKey,
			j08Timestamp(lastState),
			j08YesNo(j08DueNow(frequency, timezone, now)),
			execution,
		})
	}

	con.Table([]string{"ID", "Server", "TZ", "Frequency", "Schedule Key", "Last Scheduled For", "Due Now", "Last Execution"}, rows)
	con.NewLine()

	return nil
}

func (c *ScheduledJobDiagnostics) inspectBackups(ctx context.Context, con *console.Console) error {
	con.Info("=== Scheduled Backups ===")

	backups, err := model.Query[models.ScheduledDatabaseBackup]().WhereEq("enabled", true).OrderBy("id").Get(ctx)
	if err != nil {
		return fmt.Errorf("list the enabled backups: %w", err)
	}

	now := date.Now(ctx)
	rows := make([][]string, 0, len(backups))
	for index := range backups {
		backup := &backups[index]
		database, err := j08MorphedDatabase(ctx, backup.DatabaseType, backup.DatabaseID)
		if err != nil {
			return err
		}

		server, err := backup.Server(ctx, database)
		if err != nil {
			return err
		}
		if err := j08LoadServerSettings(ctx, server); err != nil {
			return err
		}

		frequency := serverchecks.TranslateCron(backup.Frequency)
		timezone := j08ServerTimezone(server)
		lastState, err := j08LastScheduledFor(ctx, fmt.Sprintf("scheduled-backup:%d", backup.ID))
		if err != nil {
			return err
		}

		databaseType := backup.DatabaseType
		if databaseType == "" {
			databaseType = "unknown"
		}
		serverName := "N/A"
		if server != nil {
			serverName = server.Name
		}

		rows = append(rows, []string{
			strconv.FormatInt(backup.ID, 10),
			databaseType,
			serverName,
			frequency,
			j08Timestamp(lastState),
			j08YesNo(j08DueNow(frequency, timezone, now)),
		})
	}

	con.Table([]string{"Backup ID", "DB Type", "Server", "Frequency", "Last Scheduled For", "Due Now"}, rows)
	con.NewLine()

	return nil
}

func (c *ScheduledJobDiagnostics) inspectTasks(ctx context.Context, con *console.Console) error {
	con.Info("=== Scheduled Tasks ===")

	tasks, err := model.Query[models.ScheduledTask]().WhereEq("enabled", true).OrderBy("id").Get(ctx)
	if err != nil {
		return fmt.Errorf("list the enabled scheduled tasks: %w", err)
	}

	now := date.Now(ctx)
	rows := make([][]string, 0, len(tasks))
	for index := range tasks {
		task := &tasks[index]
		server, err := task.Server(ctx)
		if err != nil {
			return err
		}

		frequency := serverchecks.TranslateCron(task.Frequency)
		timezone := j08ServerTimezone(server)
		lastState, err := j08LastScheduledFor(ctx, fmt.Sprintf("scheduled-task:%d", task.ID))
		if err != nil {
			return err
		}

		serverName := "N/A"
		if server != nil {
			serverName = server.Name
		}

		rows = append(rows, []string{
			strconv.FormatInt(task.ID, 10),
			task.Name,
			serverName,
			frequency,
			j08Timestamp(lastState),
			j08YesNo(j08DueNow(frequency, timezone, now)),
		})
	}

	con.Table([]string{"Task ID", "Name", "Server", "Frequency", "Last Scheduled For", "Due Now"}, rows)
	con.NewLine()

	return nil
}

func (c *ScheduledJobDiagnostics) inspectServerJobs(ctx context.Context, con *console.Console, serverID int64) error {
	con.Info("=== Server Manager Jobs ===")

	servers, err := c.servers(ctx, serverID)
	if err != nil {
		return err
	}

	cloud := j08IsCloud(ctx)
	now := date.Now(ctx)
	rows := make([][]string, 0, len(servers)*4)
	for index := range servers {
		server := &servers[index]
		timezone := j08ServerTimezone(server)

		dedupKeys := []struct {
			key       string
			frequency string
		}{
			{fmt.Sprintf("server-patch-check-v2:%d", server.ID), j08PatchCheckCron(server)},
			{fmt.Sprintf("sentinel-version-check-v2:%d", server.ID), serverchecks.SentinelVersionCheckCron(server.ID)},
			{fmt.Sprintf("server-check:%d", server.ID), serverchecks.ServerCheckFrequency(cloud)},
			{fmt.Sprintf("server-storage-check:%d", server.ID), j08ServerStorageCheckCron(server)},
		}

		for _, entry := range dedupKeys {
			frequency := serverchecks.TranslateCron(entry.frequency)
			value, seen, err := cache.Get[any](ctx, entry.key)
			if err != nil {
				return fmt.Errorf("read the cache key %s: %w", entry.key, err)
			}
			cacheValue := "<missing>"
			if seen {
				cacheValue = fmt.Sprintf("%v", value)
			}

			rows = append(rows, []string{
				strconv.FormatInt(server.ID, 10),
				server.Name,
				entry.key,
				frequency,
				cacheValue,
				j08YesNo(j08DueNow(frequency, timezone, now)),
			})
		}
	}

	con.Table([]string{"Server ID", "Server", "Dedup Key", "Frequency", "Cache Value", "Due Now"}, rows)
	con.NewLine()

	return nil
}

// inspectDeliveries lists the occurrences that are not finished. An old
// "enqueued" row usually means its queued job was lost.
func (c *ScheduledJobDiagnostics) inspectDeliveries(ctx context.Context, con *console.Console) error {
	con.Info("=== Open and failed deliveries (failed ones are kept for 30 days) ===")

	type j08DeliveryGroup struct {
		JobType string     `db:"job_type"`
		Status  string     `db:"status"`
		Total   int64      `db:"total"`
		Oldest  *time.Time `db:"oldest"`
	}

	groups, err := db.Table("scheduled_job_deliveries").
		WhereIn("status", []string{"pending", "enqueued", "claimed", "failed"}).
		Select("job_type", "status").
		SelectRaw("count(*) as total, min(scheduled_for) as oldest").
		GroupBy("job_type", "status").
		OrderBy("job_type").
		OrderBy("status").
		Get[j08DeliveryGroup](ctx)
	if err != nil {
		return fmt.Errorf("group the open deliveries: %w", err)
	}

	rows := make([][]string, 0, len(groups))
	for _, group := range groups {
		rows = append(rows, []string{
			group.JobType,
			group.Status,
			strconv.FormatInt(group.Total, 10),
			j08Timestamp(group.Oldest),
		})
	}

	con.Table([]string{"Job Type", "Status", "Count", "Oldest Due (UTC)"}, rows)
	con.NewLine()

	return nil
}

// servers lists the servers the diagnostics inspect: every server except the
// placeholder IP, narrowed by --server. On Cloud it keeps the servers of a
// paying team, plus the root team's own servers.
func (c *ScheduledJobDiagnostics) servers(ctx context.Context, serverID int64) ([]models.Server, error) {
	query := model.Query[models.Server]().Where("ip", "!=", "1.2.3.4").OrderBy("id")
	if serverID > 0 {
		query = query.WhereEq("id", serverID)
	}

	servers, err := query.Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the servers: %w", err)
	}

	for index := range servers {
		if err := model.LoadMissing(ctx, &servers[index], "settings"); err != nil {
			return nil, fmt.Errorf("load the settings of server %d: %w", servers[index].ID, err)
		}
	}

	if !j08IsCloud(ctx) {
		return servers, nil
	}

	kept := make([]models.Server, 0, len(servers))
	for _, server := range servers {
		if server.TeamID == 0 {
			kept = append(kept, server)

			continue
		}
		paid, err := j08SubscriptionPaid(ctx, server.TeamID)
		if err != nil {
			return nil, err
		}
		if paid {
			kept = append(kept, server)
		}
	}

	return kept, nil
}

// j08LastScheduledFor reads the last occurrence that the scheduler recorded for
// a schedule key, or nil when it never ran.
func j08LastScheduledFor(ctx context.Context, scheduleKey string) (*time.Time, error) {
	state, err := model.Query[models.ScheduledJobState]().WhereEq("schedule_key", scheduleKey).First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return nil, nil
		}

		return nil, fmt.Errorf("read the schedule state %s: %w", scheduleKey, err)
	}

	return state.LastScheduledFor, nil
}

// j08ServerDockerCleanupFrequency is data_get($server->settings,
// 'docker_cleanup_frequency', '0 * * * *').
func j08ServerDockerCleanupFrequency(server *models.Server) string {
	if server != nil && server.Settings != nil && server.Settings.DockerCleanupFrequency != "" {
		return server.Settings.DockerCleanupFrequency
	}

	return "0 * * * *"
}

// j08ServerStorageCheckCron is data_get($server->settings,
// 'server_disk_usage_check_frequency', '0 23 * * *').
func j08ServerStorageCheckCron(server *models.Server) string {
	if server != nil && server.Settings != nil && server.Settings.ServerDiskUsageCheckFrequency != "" {
		return server.Settings.ServerDiskUsageCheckFrequency
	}

	return "0 23 * * *"
}

// j08PatchCheckCron is ServerManagerJob::patchCheckCron($server).
func j08PatchCheckCron(server *models.Server) string {
	var frequency *string
	if server.Settings != nil {
		frequency = server.Settings.PatchCheckFrequency
	}

	return serverchecks.PatchCheckCron(server.ID, frequency)
}

// j08ParseTimestamp reads the ISO 8601 timestamp that the heartbeat holds.
func j08ParseTimestamp(raw string) (time.Time, error) {
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05"} {
		if at, err := time.Parse(layout, raw); err == nil {
			return at, nil
		}
	}

	return time.Time{}, fmt.Errorf("not a timestamp: %q", raw)
}

// j08YesNo is the Due Now column.
func j08YesNo(due bool) string {
	if due {
		return "YES"
	}

	return "no"
}

// j08Contains reports whether values holds wanted.
func j08Contains(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}

	return false
}
