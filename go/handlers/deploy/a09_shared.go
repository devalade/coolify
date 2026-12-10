// Package deploy serves the deployment endpoints of the Coolify REST API:
// task A-09 ports DeployController (list, show, cancel, deploy by tag or uuid,
// and the deployments of one application).
package deploy

import (
	"strconv"
	"strings"

	"go.laravel.com/str"
	"go.laravel.com/web"

	"app/middleware"
)

// a09TeamID returns the team of the request token, or the invalid token
// response of getTeamIdFromToken().
func a09TeamID(r *web.Request) (int64, *web.Response) {
	token := middleware.CurrentAPIToken(r.Context())
	if token == nil {
		return 0, a09InvalidToken()
	}
	teamID, err := strconv.ParseInt(strings.TrimSpace(token.TeamID), 10, 64)
	if err != nil {
		return 0, a09InvalidToken()
	}

	return teamID, nil
}

func a09InvalidToken() *web.Response {
	return web.JSON(map[string]any{
		"message": "Invalid token.",
		"docs":    "https://coolify.io/docs/api-reference/authorization",
	}).WithStatus(400)
}

// A09PublicID is the 24-character lowercase id that new_public_id() returns.
func A09PublicID() string {
	return strings.ToLower(str.Random(24))
}
