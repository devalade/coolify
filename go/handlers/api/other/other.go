// Package other serves the instance endpoints of the REST API: the version,
// the healthcheck, and the switches for the API and the MCP server.
package other

import (
	"net/http"
	"os"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/handlers/api/shared"
	"app/internal/audit"
	"app/models"
)

// Version answers GET /api/v1/version with the running Coolify version. The
// release image sets COOLIFY_VERSION, as the PHP app reads it in
// config/constants.php. The PHP fallback to release.json is not reachable
// here: the image ships the binary without the repository's release.json.
func Version(*web.Request) *web.Response {
	return web.Text(os.Getenv("COOLIFY_VERSION"))
}

// Health answers GET /api/health and GET /api/v1/health.
//
// The PHP healthcheck also answers 503 while a PHP migration is pending. The
// schema stays PHP's until task Z-02, so the Go application runs no migration
// of its own and has none to report; a deployed instance has always finished
// the PHP migrations before traffic reaches this handler.
func Health(*web.Request) *web.Response {
	return web.Text("OK")
}

// PostRequired answers GET /api/v1/disable, which changed to a POST request.
func PostRequired(*web.Request) *web.Response {
	return web.JSON(map[string]string{
		"message": "This endpoint has changed to a POST request.",
	}).
		WithStatus(http.StatusMethodNotAllowed).
		WithHeader("Allow", "POST")
}

// DisableAPI answers POST /api/v1/disable.
func DisableAPI(r *web.Request) *web.Response {
	return setInstanceSwitch(r, "is_api_enabled", false,
		"api.instance.disable_denied", "api.instance.disabled",
		"You are not allowed to disable the API.", "API disabled.")
}

// EnableMCP answers POST /api/v1/mcp/enable.
func EnableMCP(r *web.Request) *web.Response {
	return setInstanceSwitch(r, "is_mcp_server_enabled", true,
		"api.mcp.enable_denied", "api.mcp.enabled",
		"You are not allowed to enable the MCP server.", "MCP server enabled.")
}

// DisableMCP answers POST /api/v1/mcp/disable.
func DisableMCP(r *web.Request) *web.Response {
	return setInstanceSwitch(r, "is_mcp_server_enabled", false,
		"api.mcp.disable_denied", "api.mcp.disabled",
		"You are not allowed to disable the MCP server.", "MCP server disabled.")
}

// setInstanceSwitch writes one instance setting, but only for the instance
// administrator whose token belongs to the root team.
func setInstanceSwitch(r *web.Request, column string, value bool, deniedEvent, doneEvent, deniedMessage, doneMessage string) *web.Response {
	teamID, ok := shared.A01TokenTeam(r)
	if !ok {
		return shared.A01InvalidToken()
	}

	user := models.CurrentUser(r.Context())
	allowed := teamID == models.RootTeamID && user != nil
	if allowed {
		admin, err := user.IsInstanceAdmin(r.Context())
		if err != nil {
			return web.Fail(err)
		}
		allowed = admin
	}
	if !allowed {
		audit.LogRequest(r, deniedEvent, map[string]any{"team_id": teamID}, "warning")

		return shared.A01Message(http.StatusForbidden, deniedMessage)
	}

	settings, err := models.InstanceSettingsFor(r.Context())
	if err != nil {
		return web.Fail(err)
	}
	if err := settings.Update(r.Context(), db.Values{column: value}); err != nil {
		return web.Fail(err)
	}

	audit.LogRequest(r, doneEvent, map[string]any{"team_id": teamID}, "info")

	return shared.A01Message(http.StatusOK, doneMessage)
}
