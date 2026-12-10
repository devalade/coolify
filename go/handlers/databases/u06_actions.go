package databases

// U-06: the start, stop, and restart buttons of the database heading. The
// remote work runs in the DatabaseLifecycle job, as the PHP components dispatch
// StartDatabase, StopDatabase, and RestartDatabase.

import (
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/queue"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/jobs"
	"app/policies"
)

// U06Start answers POST of the start button.
func U06Start(r *web.Request) *web.Response {
	return u06Action(r, "start")
}

// U06Stop answers POST of the stop button.
func U06Stop(r *web.Request) *web.Response {
	return u06Action(r, "stop")
}

// U06Restart answers POST of the restart button.
func U06Restart(r *web.Request) *web.Response {
	return u06Action(r, "restart")
}

// u06Action queues the lifecycle job and flashes the toast of the button.
func u06Action(r *web.Request, action string) *web.Response {
	database, failure := u06Find(r)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.DeployDatabase(database.resource())); err != nil {
		return web.Fail(err)
	}

	switch action {
	case "start":
		if strings.Contains(database.Status, "running") {
			u06FlashToast(r, "error", "Database is already running.")

			return u06RedirectToDatabase(r)
		}
		if database.Type == "standalone-clickhouse" {
			volume, err := a11bAnonymousDataVolume(r, a11bDatabase{
				Row: a10Row{
					Model:           database.Model,
					UUID:            database.UUID,
					DatabaseType:    database.Type,
					DestinationID:   database.DestinationID,
					DestinationType: database.DestinationType,
				},
				Morph: u06MorphOf(database.Type),
				ID:    database.ID,
				Table: database.Table,
			})
			if err != nil {
				return web.Fail(err)
			}
			if volume != "" {
				u06FlashToast(r, "error", "This ClickHouse database keeps its current data in the unnamed Docker volume "+
					volume+", not in its data volume. Click \"Keep current data\" first.")

				return u06RedirectToDatabase(r)
			}
		}
	case "stop":
		if strings.Contains(database.Status, "stopped") || strings.Contains(database.Status, "exited") {
			u06FlashToast(r, "error", "Database is already stopped.")

			return u06RedirectToDatabase(r)
		}
	}

	job := jobs.DatabaseLifecycle{
		Kind:          database.Type,
		ID:            database.ID,
		Action:        action,
		DockerCleanup: true,
	}
	if _, err := queue.Dispatch(r, job); err != nil {
		u06FlashToast(r, "error", "The database action could not be queued: "+err.Error())

		return u06RedirectToDatabase(r)
	}

	events := map[string]string{"start": "started", "stop": "stopped", "restart": "restarted"}
	audit.LogRequest(r, "ui.database."+events[action], map[string]any{
		"team_id":       u06TeamID(r),
		"database_uuid": database.UUID,
		"database_name": database.Name,
	}, "info")

	messages := map[string]string{
		"start":   "Database starting.",
		"stop":    "Gracefully stopping database.",
		"restart": "Restarting database.",
	}
	u06FlashToast(r, "info", messages[action])

	return u06RedirectToDatabase(r)
}
