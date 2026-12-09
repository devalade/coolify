package routes

import (
	"go.laravel.com/routing"

	"app/handlers/api/other"
	"app/handlers/api/security"
	"app/handlers/api/teams"
	"app/middleware"
)

// A01 registers the REST API endpoints of task A-01: the version, the
// healthcheck, the API and MCP switches, the teams of the token, and the
// private keys of the team.
//
// v1 carries the token middleware of the API group, and api is the router the
// group is built on. The switches go in a group of their own because they must
// work while the API is disabled.
func A01(api *routing.Router, v1 *routing.Router) {
	v1.Get("/teams", teams.Index).Middleware(middleware.APIAbility{Abilities: []string{"read"}})
	v1.Get("/teams/current", teams.Current).Middleware(middleware.APIAbility{Abilities: []string{"read"}})
	v1.Get("/teams/current/members", teams.CurrentMembers).Middleware(middleware.APIAbility{Abilities: []string{"read"}})
	v1.Get("/teams/{id}", teams.Show).Middleware(middleware.APIAbility{Abilities: []string{"read"}})
	v1.Get("/teams/{id}/members", teams.Members).Middleware(middleware.APIAbility{Abilities: []string{"read"}})

	v1.Get("/team", teams.Current).Middleware(middleware.APIAbility{Abilities: []string{"read"}})
	v1.Patch("/team", teams.UpdateCurrent).Middleware(middleware.APIAbility{Abilities: []string{"write"}})
	v1.Get("/team/members", teams.CurrentMembers).Middleware(middleware.APIAbility{Abilities: []string{"read"}})

	v1.Get("/security/keys", security.Index).Middleware(middleware.APIAbility{Abilities: []string{"read"}})
	v1.Post("/security/keys", security.Create).Middleware(
		middleware.APIAbility{Abilities: []string{"write"}},
		security.A01JSONBody{},
	)
	v1.Get("/security/keys/{uuid}", security.Show).Middleware(middleware.APIAbility{Abilities: []string{"read"}})
	v1.Patch("/security/keys/{uuid}", security.Update).Middleware(
		middleware.APIAbility{Abilities: []string{"write"}},
		security.A01JSONBody{},
	)
	v1.Delete("/security/keys/{uuid}", security.Delete).Middleware(middleware.APIAbility{Abilities: []string{"delete"}})

	switches := api.Prefix("/v1").Middleware(
		middleware.APIIPAllowed{},
		middleware.APIAuthenticate{},
		middleware.APITokenTeam{},
		middleware.APIAbility{Abilities: []string{"write"}},
	)
	switches.Get("/disable", other.PostRequired)
	switches.Post("/disable", other.DisableAPI)
	switches.Post("/mcp/enable", other.EnableMCP)
	switches.Post("/mcp/disable", other.DisableMCP)
}
