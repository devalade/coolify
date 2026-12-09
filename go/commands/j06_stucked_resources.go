package commands

// J-06: CleanupStuckedResources is the Go port of cleanup:stucked-resources. It
// removes the rows that a killed job or a half-finished delete left behind, so
// the instance does not keep showing resources that no longer work.

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"go.laravel.com/console"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/internal/serveractions"
	"app/models"
)

// CleanupStuckedResources removes the resources that lost their owner, their
// environment, or their server.
type CleanupStuckedResources struct{}

func (*CleanupStuckedResources) Name() string        { return "cleanup:stucked-resources" }
func (*CleanupStuckedResources) Description() string { return "Cleanup Stucked Resources" }

func (c *CleanupStuckedResources) Run(ctx context.Context, con *console.Console) error {
	steps := []struct {
		name string
		run  func(context.Context, *console.Console) error
	}{
		{"cleaning stucked teams", c.cleanupTeams},
		{"cleaning stucked helper containers", c.cleanupHelperContainers},
		{"cleaning stuck servers", c.cleanupStuckServers},
		{"cleaning stuck application deployment queue", c.cleanupDeploymentQueue},
		{"cleaning stuck application", c.deleteTrashedApplications},
		{"cleaning stuck application previews", c.cleanupPreviews},
		{"cleaning stuck databases", c.deleteTrashedDatabases},
		{"cleaning stuck service", c.deleteTrashedServices},
		{"cleaning stuck service resources", c.deleteTrashedServiceResources},
		{"cleaning stuck scheduledtasks", c.cleanupScheduledTasks},
		{"cleaning stuck scheduledbackups", c.cleanupScheduledBackups},
		{"cleaning stuck applications without an environment", c.cleanupOrphanedApplications},
		{"cleaning stuck databases without an environment", c.cleanupOrphanedDatabases},
		{"cleaning stuck services without an environment", c.cleanupOrphanedServices},
		{"cleaning stuck service applications", c.cleanupOrphanedServiceResources},
	}

	for _, step := range steps {
		if err := step.run(ctx, con); err != nil {
			con.Linef("Error in %s: %v", step.name, err)
		}
	}

	return nil
}

// cleanupTeams deletes the teams that have no member and no server.
func (c *CleanupStuckedResources) cleanupTeams(ctx context.Context, con *console.Console) error {
	ids, err := db.Select[int64](ctx, `select id from teams
		where not exists (select 1 from team_user where team_user.team_id = teams.id)
		and not exists (select 1 from servers where servers.team_id = teams.id)
		order by id`)
	if err != nil {
		return fmt.Errorf("list the teams without a member or a server: %w", err)
	}

	for _, id := range ids {
		if _, err := db.Table("teams").WhereEq("id", id).Delete(ctx); err != nil {
			return fmt.Errorf("delete team %d: %w", id, err)
		}
		con.Linef("Deleted stuck team: %d", id)
	}

	return nil
}

// cleanupHelperContainers asks every functional server to remove its helper
// containers. On Cloud only the servers of a paying team are asked, because a
// stopped subscription keeps no containers.
func (c *CleanupStuckedResources) cleanupHelperContainers(ctx context.Context, con *console.Console) error {
	servers, err := model.Query[models.Server]().With("settings").Get(ctx)
	if err != nil {
		return fmt.Errorf("list the servers: %w", err)
	}

	paying := map[int64]bool{}
	cloud := j06IsCloud(ctx)
	if cloud {
		subscriptions, err := model.Query[models.Subscription]().Get(ctx)
		if err != nil {
			return fmt.Errorf("list the subscriptions: %w", err)
		}
		for _, subscription := range subscriptions {
			paying[subscription.TeamID] = subscription.StripeInvoicePaid
		}
	}

	for index := range servers {
		server := &servers[index]
		if !server.IsFunctional() {
			continue
		}
		if cloud && !paying[server.TeamID] {
			continue
		}
		if err := j06DispatchHelperCleanup(ctx, server.ID); err != nil {
			con.Linef("Error dispatching the helper cleanup of server %d: %v", server.ID, err)
		}
	}

	return nil
}

// cleanupStuckServers force-deletes the servers that stayed soft-deleted for a
// day, so the queue that held their delete job cannot keep them forever.
func (c *CleanupStuckedResources) cleanupStuckServers(ctx context.Context, con *console.Console) error {
	servers, err := model.Query[models.Server]().
		WhereNotNull("deleted_at").
		WhereLt("deleted_at", time.Now().Add(-24*time.Hour)).
		Get(ctx)
	if err != nil {
		return fmt.Errorf("list the stuck servers: %w", err)
	}

	for index := range servers {
		server := &servers[index]
		con.Linef("Force deleting stuck server: %s", server.Name)

		resources, err := j06ServerResources(ctx, server.ID)
		if err != nil {
			return err
		}

		// The choice made at the delete is not known, so the containers stay.
		if err := serveractions.DeleteServer(ctx, server, serveractions.E17bDeleteServerOptions{
			RemoveResourcesFromServer: false,
			Resources:                 resources,
		}); err != nil {
			return fmt.Errorf("force delete server %d: %w", server.ID, err)
		}
	}

	return nil
}

// cleanupDeploymentQueue deletes the deployment rows whose application is gone.
func (c *CleanupStuckedResources) cleanupDeploymentQueue(ctx context.Context, con *console.Console) error {
	deployments, err := db.Select[struct {
		ID            int64  `db:"id"`
		ApplicationID string `db:"application_id"`
	}](ctx, "select id, application_id from application_deployment_queues order by id")
	if err != nil {
		return fmt.Errorf("list the deployment queue: %w", err)
	}

	applications, err := db.Table("applications").Pluck[int64](ctx, "id")
	if err != nil {
		return fmt.Errorf("list the application ids: %w", err)
	}
	exists := j06IDSet(applications)

	for _, deployment := range deployments {
		applicationID, err := strconv.ParseInt(deployment.ApplicationID, 10, 64)
		if err == nil && exists[applicationID] {
			continue
		}
		if _, err := db.Table("application_deployment_queues").WhereEq("id", deployment.ID).Delete(ctx); err != nil {
			return fmt.Errorf("delete deployment %d: %w", deployment.ID, err)
		}
		con.Linef("Deleting stuck application deployment queue: %d", deployment.ID)
	}

	return nil
}

// deleteTrashedApplications asks for the deletion of the applications that are
// already soft-deleted.
func (c *CleanupStuckedResources) deleteTrashedApplications(ctx context.Context, con *console.Console) error {
	applications, err := db.Table("applications").Select("id", "name").WhereNotNull("deleted_at").Get[struct {
		ID   int64  `db:"id"`
		Name string `db:"name"`
	}](ctx)
	if err != nil {
		return fmt.Errorf("list the deleted applications: %w", err)
	}

	for _, application := range applications {
		con.Linef("Deleting stuck application: %s", application.Name)
		if err := j06DeleteResource(ctx, "application", application.ID); err != nil {
			return err
		}
	}

	return nil
}

// cleanupPreviews deletes the previews without an application, then asks for
// the deletion of the previews that are already soft-deleted.
func (c *CleanupStuckedResources) cleanupPreviews(ctx context.Context, con *console.Console) error {
	previews, err := db.Table("application_previews").
		Select("id", "uuid", "fqdn", "application_id", "deleted_at").
		Get[struct {
		ID            int64      `db:"id"`
		UUID          string     `db:"uuid"`
		FQDN          *string    `db:"fqdn"`
		ApplicationID int64      `db:"application_id"`
		DeletedAt     *time.Time `db:"deleted_at"`
	}](ctx)
	if err != nil {
		return fmt.Errorf("list the previews: %w", err)
	}
	applications, err := db.Table("applications").Pluck[int64](ctx, "id")
	if err != nil {
		return fmt.Errorf("list the application ids: %w", err)
	}
	live := j06IDSet(applications)

	for _, preview := range previews {
		if preview.DeletedAt == nil && live[preview.ApplicationID] {
			continue
		}

		label := preview.UUID
		if preview.FQDN != nil {
			label = *preview.FQDN
		}
		con.Linef("Deleting stuck application preview: %s", label)
		if err := j06DeleteResource(ctx, "application-preview", preview.ID); err != nil {
			return err
		}
	}

	return nil
}

// j06DatabaseTables are the standalone database tables, with the kind that
// their deletion uses.
var j06DatabaseTables = []struct {
	Kind  string
	Table string
}{
	{Kind: "standalone-postgresql", Table: "standalone_postgresqls"},
	{Kind: "standalone-redis", Table: "standalone_redis"},
	{Kind: "standalone-keydb", Table: "standalone_keydbs"},
	{Kind: "standalone-dragonfly", Table: "standalone_dragonflies"},
	{Kind: "standalone-clickhouse", Table: "standalone_clickhouses"},
	{Kind: "standalone-mongodb", Table: "standalone_mongodbs"},
	{Kind: "standalone-mysql", Table: "standalone_mysqls"},
	{Kind: "standalone-mariadb", Table: "standalone_mariadbs"},
	{Kind: "standalone-sqlite", Table: "standalone_sqlites"},
}

// deleteTrashedDatabases asks for the deletion of the databases that are
// already soft-deleted.
func (c *CleanupStuckedResources) deleteTrashedDatabases(ctx context.Context, con *console.Console) error {
	for _, entry := range j06DatabaseTables {
		type row struct {
			ID   int64  `db:"id"`
			Name string `db:"name"`
		}

		rows, err := db.Table(entry.Table).Select("id", "name").WhereNotNull("deleted_at").Get[row](ctx)
		if err != nil {
			return fmt.Errorf("list the deleted %s databases: %w", entry.Kind, err)
		}
		for _, database := range rows {
			con.Linef("Deleting stuck %s: %s", entry.Kind, database.Name)
			if err := j06DeleteResource(ctx, entry.Kind, database.ID); err != nil {
				return err
			}
		}
	}

	return nil
}

// deleteTrashedServices asks for the deletion of the services that are already
// soft-deleted.
func (c *CleanupStuckedResources) deleteTrashedServices(ctx context.Context, con *console.Console) error {
	services, err := db.Table("services").Select("id", "name").WhereNotNull("deleted_at").Get[struct {
		ID   int64  `db:"id"`
		Name string `db:"name"`
	}](ctx)
	if err != nil {
		return fmt.Errorf("list the deleted services: %w", err)
	}

	for _, service := range services {
		con.Linef("Deleting stuck service: %s", service.Name)
		if err := j06DeleteResource(ctx, "service", service.ID); err != nil {
			return err
		}
	}

	return nil
}

// deleteTrashedServiceResources deletes the soft-deleted containers of a
// service stack. They have no remote cleanup of their own.
func (c *CleanupStuckedResources) deleteTrashedServiceResources(ctx context.Context, con *console.Console) error {
	for _, table := range []string{"service_applications", "service_databases"} {
		type row struct {
			ID   int64  `db:"id"`
			Name string `db:"name"`
		}

		rows, err := db.Table(table).Select("id", "name").WhereNotNull("deleted_at").Get[row](ctx)
		if err != nil {
			return fmt.Errorf("list the deleted rows of %s: %w", table, err)
		}
		for _, row := range rows {
			con.Linef("Deleting stuck %s: %s", table, row.Name)
			if _, err := db.Table(table).WhereEq("id", row.ID).Delete(ctx); err != nil {
				return fmt.Errorf("delete %s %d: %w", table, row.ID, err)
			}
		}
	}

	return nil
}

// cleanupScheduledTasks deletes the tasks that lost their application and
// their service.
func (c *CleanupStuckedResources) cleanupScheduledTasks(ctx context.Context, con *console.Console) error {
	tasks, err := db.Table("scheduled_tasks").Select("id", "name", "application_id", "service_id").Get[struct {
		ID            int64  `db:"id"`
		Name          string `db:"name"`
		ApplicationID *int64 `db:"application_id"`
		ServiceID     *int64 `db:"service_id"`
	}](ctx)
	if err != nil {
		return fmt.Errorf("list the scheduled tasks: %w", err)
	}

	applications, err := db.Table("applications").Pluck[int64](ctx, "id")
	if err != nil {
		return fmt.Errorf("list the application ids: %w", err)
	}
	services, err := db.Table("services").Pluck[int64](ctx, "id")
	if err != nil {
		return fmt.Errorf("list the service ids: %w", err)
	}
	liveApplications := j06IDSet(applications)
	liveServices := j06IDSet(services)

	for _, task := range tasks {
		orphaned := false
		switch {
		case task.ApplicationID == nil && task.ServiceID == nil:
			orphaned = true
		case task.ApplicationID != nil && !liveApplications[*task.ApplicationID]:
			orphaned = true
		case task.ServiceID != nil && !liveServices[*task.ServiceID]:
			orphaned = true
		}
		if !orphaned {
			continue
		}

		con.Linef("Deleting stuck scheduledtask: %s", task.Name)
		if _, err := db.Table("scheduled_tasks").WhereEq("id", task.ID).Delete(ctx); err != nil {
			return fmt.Errorf("delete scheduled task %d: %w", task.ID, err)
		}
	}

	return nil
}

// cleanupScheduledBackups deletes the backup schedules whose database or whose
// destination server is gone.
func (c *CleanupStuckedResources) cleanupScheduledBackups(ctx context.Context, con *console.Console) error {
	backups, err := model.Query[models.ScheduledDatabaseBackup]().Get(ctx)
	if err != nil {
		return fmt.Errorf("list the backup schedules: %w", err)
	}

	for index := range backups {
		backup := &backups[index]

		server, err := j06BackupServer(ctx, backup)
		if err != nil {
			con.Linef("Error checking server for scheduledbackup %d: %v", backup.ID, err)

			continue
		}
		if server != nil {
			continue
		}

		con.Linef("Deleting stuck scheduledbackup: %d", backup.ID)
		if _, err := db.Table("scheduled_database_backups").WhereEq("id", backup.ID).Delete(ctx); err != nil {
			return fmt.Errorf("delete backup schedule %d: %w", backup.ID, err)
		}
	}

	return nil
}

// cleanupOrphanedApplications asks for the deletion of the applications that
// lost their environment, their destination, or their server.
func (c *CleanupStuckedResources) cleanupOrphanedApplications(ctx context.Context, con *console.Console) error {
	applications, err := model.Query[models.Application]().Get(ctx)
	if err != nil {
		return fmt.Errorf("list the applications: %w", err)
	}
	environments, err := db.Table("environments").Pluck[int64](ctx, "id")
	if err != nil {
		return fmt.Errorf("list the environment ids: %w", err)
	}
	live := j06IDSet(environments)

	for index := range applications {
		application := &applications[index]
		reason := ""
		switch {
		case !live[application.EnvironmentID]:
			reason = "environment"
		default:
			server, err := application.DestinationServer(ctx)
			if err != nil {
				return err
			}
			if application.DestinationID == nil || application.DestinationType == nil {
				reason = "destination"
			} else if server == nil {
				reason = "server"
			}
		}
		if reason == "" {
			continue
		}

		con.Linef("Application without %s: %s", reason, application.Name)
		if err := j06DeleteResource(ctx, "application", application.ID); err != nil {
			return err
		}
	}

	return nil
}

// j06OrphanedDatabase is one database of a standalone table, with the columns
// its environment and destination use.
type j06OrphanedDatabase struct {
	ID              int64  `db:"id"`
	Name            string `db:"name"`
	EnvironmentID   int64  `db:"environment_id"`
	DestinationType string `db:"destination_type"`
	DestinationID   int64  `db:"destination_id"`
}

// cleanupOrphanedDatabases asks for the deletion of the databases that lost
// their environment, their destination, or their server. PHP skips the
// instance database, which has id 0.
func (c *CleanupStuckedResources) cleanupOrphanedDatabases(ctx context.Context, con *console.Console) error {
	environments, err := db.Table("environments").Pluck[int64](ctx, "id")
	if err != nil {
		return fmt.Errorf("list the environment ids: %w", err)
	}
	live := j06IDSet(environments)

	for _, entry := range j06DatabaseTables {
		query := db.Table(entry.Table).
			Select("id", "name", "environment_id", "destination_type", "destination_id").
			WhereNe("id", 0)
		databases, err := query.Get[j06OrphanedDatabase](ctx)
		if err != nil {
			return fmt.Errorf("list the %s databases: %w", entry.Kind, err)
		}

		for _, database := range databases {
			reason := ""
			switch {
			case !live[database.EnvironmentID]:
				reason = "environment"
			default:
				server, err := j06DestinationServer(ctx, &database.DestinationType, &database.DestinationID)
				if err != nil {
					return err
				}
				if database.DestinationType == "" || database.DestinationID == 0 {
					reason = "destination"
				} else if server == nil {
					reason = "server"
				}
			}
			if reason == "" {
				continue
			}

			con.Linef("%s without %s: %s", entry.Kind, reason, database.Name)
			if err := j06DeleteResource(ctx, entry.Kind, database.ID); err != nil {
				return err
			}
		}
	}

	return nil
}

// cleanupOrphanedServices asks for the deletion of the services that lost
// their environment, their destination, or their server.
func (c *CleanupStuckedResources) cleanupOrphanedServices(ctx context.Context, con *console.Console) error {
	services, err := model.Query[models.Service]().Get(ctx)
	if err != nil {
		return fmt.Errorf("list the services: %w", err)
	}
	environments, err := db.Table("environments").Pluck[int64](ctx, "id")
	if err != nil {
		return fmt.Errorf("list the environment ids: %w", err)
	}
	live := j06IDSet(environments)

	for index := range services {
		service := &services[index]
		reason := ""
		switch {
		case !live[service.EnvironmentID]:
			reason = "environment"
		default:
			server, err := j06DestinationServer(ctx, service.DestinationType, service.DestinationID)
			if err != nil {
				return err
			}
			if service.DestinationType == nil || service.DestinationID == nil {
				reason = "destination"
			} else if server == nil {
				reason = "server"
			}
		}
		if reason == "" {
			continue
		}

		con.Linef("Service without %s: %s", reason, service.Name)
		if err := j06DeleteResource(ctx, "service", service.ID); err != nil {
			return err
		}
	}

	return nil
}

// cleanupOrphanedServiceResources deletes the containers of a service stack
// that lost their service.
func (c *CleanupStuckedResources) cleanupOrphanedServiceResources(ctx context.Context, con *console.Console) error {
	services, err := db.Table("services").Pluck[int64](ctx, "id")
	if err != nil {
		return fmt.Errorf("list the service ids: %w", err)
	}
	live := j06IDSet(services)

	for _, table := range []string{"service_applications", "service_databases"} {
		rows, err := db.Table(table).Select("id", "name", "service_id").Get[struct {
			ID        int64  `db:"id"`
			Name      string `db:"name"`
			ServiceID int64  `db:"service_id"`
		}](ctx)
		if err != nil {
			return fmt.Errorf("list %s: %w", table, err)
		}

		for _, row := range rows {
			if live[row.ServiceID] {
				continue
			}
			con.Linef("%s without service: %s", table, row.Name)
			if _, err := db.Table(table).WhereEq("id", row.ID).Delete(ctx); err != nil {
				return fmt.Errorf("delete %s %d: %w", table, row.ID, err)
			}
		}
	}

	return nil
}

// j06IDSet turns ids into a lookup set.
func j06IDSet(ids []int64) map[int64]bool {
	set := make(map[int64]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}

	return set
}
