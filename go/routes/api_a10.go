package routes

import (
	"go.laravel.com/routing"

	"app/handlers/databases"
	"app/middleware"
)

// apiA10Databases registers the create and read endpoints of the databases API
// (task A-10). The update, action, and backup endpoints belong to A-11.
func apiA10Databases(route *routing.Router) {
	read := middleware.APIAbility{Abilities: []string{"read"}}
	write := middleware.APIAbility{Abilities: []string{"write"}}

	route.Get("/databases", databases.A10Index).Middleware(read)
	route.Get("/databases/{uuid}", databases.A10Show).Middleware(read)

	engines := []databases.A10Engine{
		databases.A10Postgresql,
		databases.A10Mysql,
		databases.A10Mariadb,
		databases.A10Mongodb,
		databases.A10Redis,
		databases.A10Clickhouse,
		databases.A10Dragonfly,
		databases.A10Keydb,
		databases.A10Sqlite,
	}
	for _, engine := range engines {
		route.Post("/databases/"+string(engine), databases.A10Store(engine)).Middleware(write)
	}
}
