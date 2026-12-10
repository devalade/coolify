package routes

import (
	"net/http"

	"go.laravel.com/config"
	"go.laravel.com/routing"

	"app/handlers/mcpserver"
	"app/middleware"
)

// X04MCP serves the MCP server at /mcp, as routes/ai.php does in the PHP
// application. The route authenticates the same team API token as /api/v1, and
// the instance and team switches keep their own order: an instance with the
// MCP server off answers 404 before any token is read, and a team with it off
// answers 403 after the token team is known.
func X04MCP(route *routing.Router, _ *config.Config) {
	route.Match([]string{http.MethodPost}, "/mcp", mcpserver.X04Endpoint).Middleware(
		middleware.X04MCPEnabled{},
		middleware.APIIPAllowed{},
		middleware.APIAuthenticate{},
		middleware.APITokenTeam{},
		middleware.X04TeamMCPEnabled{},
	)
}
