package routes

import (
	"time"

	"go.laravel.com/routing"
	"go.laravel.com/web"

	"app/handlers/servers"
	"app/middleware"
)

// e20gImportLimits are the body limits of POST /servers/import. A bundle of a
// large server is far above the 2 MiB default of the framework, and PHP
// accepts up to post_max_size (256M).
var e20gImportLimits = web.Limits{Body: 256 << 20, Fields: 200_000}

// e20gImportTimeout covers the import and the claim that follows it, which
// writes the owner marker over SSH. PHP has no 30 s application limit, and the
// source instance waits as long as the migrator's import timeout.
const e20gImportTimeout = 300 * time.Second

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
	v1.Post("/servers/import", servers.A06Import).Limits(e20gImportLimits).Timeout(e20gImportTimeout).Middleware(write, deploy)

	v1.Post("/servers/{uuid}/migrate", servers.A06Migrate).Middleware(write)
	v1.Get("/servers/{uuid}/transfer", servers.A06Status).Middleware(readOrWrite)
	v1.Post("/servers/{uuid}/transfer/complete", servers.A06Complete).Middleware(write)
}
