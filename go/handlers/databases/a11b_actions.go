package databases

// A-11b: the start, stop, and restart actions of a standalone database. They
// queue the DatabaseLifecycle job; the remote work runs on a worker.

import (
	"log/slog"
	"net/http"
	"strings"

	"go.laravel.com/queue"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/docker"
	"app/jobs"
)

// A11bStart answers POST /api/v1/databases/{uuid}/start.
func A11bStart(r *web.Request) *web.Response {
	return a11bAction(r, "start", "Database starting request queued.")
}

// A11bStop answers POST /api/v1/databases/{uuid}/stop.
func A11bStop(r *web.Request) *web.Response {
	return a11bAction(r, "stop", "Database stopping request queued.")
}

// A11bRestart answers POST /api/v1/databases/{uuid}/restart.
func A11bRestart(r *web.Request) *web.Response {
	return a11bAction(r, "restart", "Database restarting request queued.")
}

// a11bAction runs the checks of the PHP action endpoints, then queues the job.
func a11bAction(r *web.Request, action, message string) *web.Response {
	return a11bOf(r, func(database a11bDatabase, teamID int64) *web.Response {
		status := a11RowStatus(database.Row)
		switch action {
		case "start":
			if strings.Contains(status, "running") {
				return a11Message(http.StatusBadRequest, "Database is already running.")
			}
		case "stop":
			if strings.Contains(status, "stopped") || strings.Contains(status, "exited") {
				return a11Message(http.StatusBadRequest, "Database is already stopped.")
			}
		}

		if action != "stop" {
			if failure := a11bStartPrerequisite(r, database); failure != nil {
				return failure
			}
		}

		job := jobs.DatabaseLifecycle{
			Kind:          database.Row.DatabaseType,
			ID:            database.ID,
			Action:        action,
			DockerCleanup: a11bQueryBool(r, "docker_cleanup", true),
		}
		if _, err := queue.Dispatch(r, job); err != nil {
			// A sync queue returns the job's error, while PHP has already
			// answered the request at that point. The action is queued; a
			// worker reports a real dispatch failure.
			slog.WarnContext(r.Context(), "database action job failed on the sync queue",
				"database", database.Row.UUID, "action", action, "error", err)
		}

		event := map[string]string{
			"start":   "started",
			"stop":    "stopped",
			"restart": "restarted",
		}[action]
		attributes := a11ActionAttributes(teamID, database.Row)
		if action == "stop" {
			attributes["docker_cleanup"] = job.DockerCleanup
		}
		audit.LogRequest(r, "api.database."+event, attributes, "info")

		return web.JSON(map[string]any{"message": message})
	})
}

// a11bStartPrerequisite refuses a start that could only fail on the server.
func a11bStartPrerequisite(r *web.Request, database a11bDatabase) *web.Response {
	if database.Row.DatabaseType != "standalone-clickhouse" {
		return nil
	}
	volume, err := a11bAnonymousDataVolume(r, database)
	if err != nil {
		return web.Fail(err)
	}
	if volume != "" {
		return a11Message(http.StatusUnprocessableEntity, "This ClickHouse database keeps its current data in the unnamed Docker volume "+
			volume+", not in its data volume. A start or restart would use the data volume, and the current data would seem lost. "+
			"On the database's General page, click \"Keep current data\" first.")
	}

	return nil
}

// a11bAnonymousDataVolume is StandaloneClickhouse::anonymousDataVolume(): the
// unnamed volume that holds the data directory, when the data directory is not
// one of the stored volumes.
func a11bAnonymousDataVolume(r *web.Request, database a11bDatabase) (string, error) {
	server, err := a11ServerOf(r.Context(), database.Row)
	if err != nil {
		return "", err
	}
	if server == nil || !server.IsFunctional() || server.IsSwarm() {
		return "", nil
	}
	format := `{{range .Mounts}}{{if eq .Destination "/var/lib/clickhouse"}}{{.Type}} {{.Name}}{{end}}{{end}}`
	output, err := a11bRunOnServer(r, server, `docker inspect --format `+docker.EscapeShellValue(format)+` `+
		docker.EscapeShellValue(database.Row.UUID)+` 2>/dev/null || true`)
	if err != nil {
		return "", nil
	}
	parts := strings.SplitN(strings.TrimSpace(output), " ", 2)
	if len(parts) < 2 || parts[0] != "volume" || parts[1] == "" {
		return "", nil
	}
	stored, err := a11bPersistentStorages(r, database)
	if err != nil {
		return "", err
	}
	for _, storage := range stored {
		if storage.Name == parts[1] {
			return "", nil
		}
	}

	return parts[1], nil
}
