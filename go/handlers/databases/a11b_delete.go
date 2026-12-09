package databases

// A-11b: DELETE /api/v1/databases/{uuid}.

import (
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/queue"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/jobs"
	"app/models"
)

// A11bDestroy answers DELETE /api/v1/databases/{uuid}: it soft-deletes the
// database, then queues the delete job that removes its container, volumes, and
// rows from the server.
func A11bDestroy(r *web.Request) *web.Response {
	return a11bOf(r, func(database a11bDatabase, teamID int64) *web.Response {
		if database.Row.DatabaseType == "standalone-sqlite" {
			names, err := a11bSqliteMountingApplications(r, database.ID)
			if err != nil {
				return web.Fail(err)
			}
			if len(names) > 0 {
				return a11Message(http.StatusUnprocessableEntity, "This database volume is mounted by "+
					strings.Join(names, ", ")+". Remove those mounts before deleting the database.")
			}
		}

		if _, err := db.Table(database.Table).WhereEq("id", database.ID).Update(r.Context(), db.Values{
			"deleted_at": date.Now(r.Context()),
		}); err != nil {
			return web.Fail(fmt.Errorf("soft-delete database %s: %w", database.Row.UUID, err))
		}

		if _, err := queue.Dispatch(r, jobs.DeleteResource{
			Kind: database.Row.DatabaseType,
			ID:   database.ID,
			Options: &jobs.DeleteResourceOptions{
				DeleteVolumes:           a11bQueryBool(r, "delete_volumes", true),
				DeleteConnectedNetworks: a11bQueryBool(r, "delete_connected_networks", true),
				DeleteConfigurations:    a11bQueryBool(r, "delete_configurations", true),
				DeleteBackups:           a11bQueryBool(r, "delete_backups", false),
			},
		}); err != nil {
			// A sync queue returns the job's error; the rows are gone from
			// Coolify either way, as PHP answers after the remote attempt.
			slog.WarnContext(r.Context(), "database delete job failed on the sync queue",
				"database", database.Row.UUID, "error", err)
		}

		audit.LogRequest(r, "api.database.deleted", a11ActionAttributes(teamID, database.Row), "info")

		return web.JSON(map[string]any{"message": "Database deletion request queued."})
	})
}

// a11bSqliteMountingApplications lists the applications that mount the data
// volume of a SQLite database.
func a11bSqliteMountingApplications(r *web.Request, databaseID int64) ([]string, error) {
	names, err := db.Select[string](r.Context(),
		`select distinct applications.name from local_persistent_volumes
		 join applications on applications.id = local_persistent_volumes.resource_id
		 where local_persistent_volumes.standalone_sqlite_id = ?
		   and local_persistent_volumes.resource_type = ?`,
		databaseID, models.ApplicationMorphName)
	if err != nil {
		return nil, fmt.Errorf("list the applications that mount SQLite database %d: %w", databaseID, err)
	}

	return names, nil
}
