package routes

import (
	"go.laravel.com/routing"

	"app/handlers/servers"
	"app/middleware"
)

// a06Routes registers the server transfer endpoints of task A-06: the transfer
// status of a server, the migrate action, the import check and import of a
// transfer bundle, and the source-side completion step.
func a06Routes(v1 *routing.Router) {
	readOrWrite := middleware.APIAbility{Abilities: []string{"read", "write"}}
	write := middleware.APIAbility{Abilities: []string{"write"}}
	deploy := middleware.APIAbility{Abilities: []string{"deploy"}}

	// The fixed import routes come before the parameter routes; the router
	// prefers a fixed segment over a parameter.
	v1.Get("/servers/import/check", servers.A06Check).Middleware(write, deploy)
	v1.Post("/servers/import", servers.A06Import).Middleware(write, deploy)

	v1.Post("/servers/{uuid}/migrate", servers.A06Migrate).Middleware(write)
	v1.Get("/servers/{uuid}/transfer", servers.A06Status).Middleware(readOrWrite)
	v1.Post("/servers/{uuid}/transfer/complete", servers.A06Complete).Middleware(write)
}
