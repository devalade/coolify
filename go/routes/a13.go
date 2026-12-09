package routes

import (
	"go.laravel.com/routing"

	"app/handlers/destinations"
	"app/handlers/resources"
	"app/handlers/tags"
	"app/middleware"
)

// a13Routes registers the resources, destinations, and tags endpoints of task
// A-13.
func a13Routes(v1 *routing.Router) {
	read := middleware.APIAbility{Abilities: []string{"read"}}
	write := middleware.APIAbility{Abilities: []string{"write"}}
	remove := middleware.APIAbility{Abilities: []string{"delete"}}

	v1.Get("/resources", resources.Index).Middleware(read)

	v1.Get("/destinations", destinations.Index).Middleware(read)
	v1.Get("/destinations/{uuid}", destinations.Show).Middleware(read)
	v1.Patch("/destinations/{uuid}", destinations.Update).Middleware(write)
	v1.Delete("/destinations/{uuid}", destinations.Destroy).Middleware(remove)
	v1.Get("/servers/{server_uuid}/destinations", destinations.ServerIndex).Middleware(read)
	v1.Post("/servers/{server_uuid}/destinations", destinations.Create).Middleware(write)

	v1.Get("/tags", tags.Index).Middleware(read)
	v1.Post("/tags", tags.Create).Middleware(write)
	v1.Patch("/tags/{uuid}", tags.Update).Middleware(write)
	v1.Delete("/tags/{uuid}", tags.Destroy).Middleware(remove)
}
