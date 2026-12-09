package databases

import (
	"net/http"
	"strings"

	"go.laravel.com/web"

	"app/internal/audit"
)

// A11Start answers POST /api/v1/databases/{uuid}/start.
func A11Start(r *web.Request) *web.Response {
	teamID, err := a10TeamID(r)
	if err != nil {
		return web.Fail(err)
	}
	row, found, err := a10DatabaseByUUID(r, r.PathValue("uuid"), teamID)
	if err != nil {
		return web.Fail(err)
	}
	if !found {
		return a11Message(http.StatusNotFound, "Database not found.")
	}
	if strings.Contains(a11RowStatus(row), "running") {
		return a11Message(http.StatusBadRequest, "Database is already running.")
	}

	audit.LogRequest(r, "api.database.started", a11ActionAttributes(teamID, row), "info")

	return web.JSON(map[string]any{"message": "Database starting request queued."})
}

// A11Stop answers POST /api/v1/databases/{uuid}/stop.
func A11Stop(r *web.Request) *web.Response {
	teamID, err := a10TeamID(r)
	if err != nil {
		return web.Fail(err)
	}
	row, found, err := a10DatabaseByUUID(r, r.PathValue("uuid"), teamID)
	if err != nil {
		return web.Fail(err)
	}
	if !found {
		return a11Message(http.StatusNotFound, "Database not found.")
	}
	status := a11RowStatus(row)
	if strings.Contains(status, "stopped") || strings.Contains(status, "exited") {
		return a11Message(http.StatusBadRequest, "Database is already stopped.")
	}

	audit.LogRequest(r, "api.database.stopped", a11ActionAttributes(teamID, row), "info")

	return web.JSON(map[string]any{"message": "Database stopping request queued."})
}

// A11Restart answers POST /api/v1/databases/{uuid}/restart.
func A11Restart(r *web.Request) *web.Response {
	teamID, err := a10TeamID(r)
	if err != nil {
		return web.Fail(err)
	}
	row, found, err := a10DatabaseByUUID(r, r.PathValue("uuid"), teamID)
	if err != nil {
		return web.Fail(err)
	}
	if !found {
		return a11Message(http.StatusNotFound, "Database not found.")
	}

	audit.LogRequest(r, "api.database.restarted", a11ActionAttributes(teamID, row), "info")

	return web.JSON(map[string]any{"message": "Database restarting request queued."})
}

// a11ActionAttributes is the audit context of a database action.
func a11ActionAttributes(teamID int64, row a10Row) map[string]any {
	return map[string]any{
		"team_id":       teamID,
		"database_uuid": row.UUID,
		"database_name": a11RowName(row),
		"database_type": row.DatabaseType,
	}
}
