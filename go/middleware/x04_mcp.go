package middleware

import (
	"context"
	"fmt"
	"net/http"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/models"
)

// X04MCPEnabled hides the MCP endpoint while an instance admin turned the MCP
// server off, as EnsureMcpEnabled aborts with 404.
type X04MCPEnabled struct{}

// Handle answers 404 when the instance MCP switch is off.
func (X04MCPEnabled) Handle(r *web.Request, next web.Next) *web.Response {
	instance, err := models.InstanceSettingsFor(r.Context())
	if err != nil {
		return web.Fail(fmt.Errorf("load instance settings: %w", err))
	}
	if !instance.IsMcpServerEnabled {
		return web.Abort(http.StatusNotFound)
	}

	return next(r)
}

// X04TeamMCPEnabled refuses a team whose MCP server is off, as
// EnsureTeamMcpEnabled does.
type X04TeamMCPEnabled struct{}

// Handle answers 403 for a token whose team turned the MCP server off.
func (X04TeamMCPEnabled) Handle(r *web.Request, next web.Next) *web.Response {
	token := CurrentAPIToken(r.Context())
	if token == nil {
		return web.Fail(&web.Error{Status: http.StatusForbidden, Message: "MCP server is disabled for this team."})
	}

	teamID, ok := tokenTeamID(token)
	if !ok {
		return web.Fail(invalidToken())
	}

	team, err := model.Query[models.Team]().WhereEq("id", teamID).First(r)
	if db.IsNotFound(err) {
		return web.Fail(&web.Error{Status: http.StatusForbidden, Message: "MCP server is disabled for this team."})
	}
	if err != nil {
		return web.Fail(fmt.Errorf("load team %d: %w", teamID, err))
	}
	if !team.IsMcpServerEnabled {
		return web.Fail(&web.Error{Status: http.StatusForbidden, Message: "MCP server is disabled for this team."})
	}

	return next(r)
}

// X04CoversWholeTeam reports whether the request token and its owner may work
// on the whole team, which the team-level MCP tools require. A token limited
// to some projects, environments, or resources does not.
func X04CoversWholeTeam(ctx context.Context) (bool, error) {
	user := models.CurrentUser(ctx)
	token := CurrentAPIToken(ctx)
	if user == nil || token == nil {
		return false, nil
	}

	teamID, ok := tokenTeamID(token)
	if !ok {
		return false, nil
	}

	return coversWholeTeam(ctx, user, token, teamID)
}
