package routes

import (
	"go.laravel.com/routing"

	"app/handlers/applications"
	"app/middleware"
)

// a08Applications registers the application update, environment variable, and
// stop/restart endpoints of task A-08.
func a08Applications(v1 *routing.Router) {
	read := middleware.APIAbility{Abilities: []string{"read"}}
	write := middleware.APIAbility{Abilities: []string{"write"}}
	deleteAbility := middleware.APIAbility{Abilities: []string{"delete"}}
	deploy := middleware.APIAbility{Abilities: []string{"deploy"}}

	v1.Patch("/applications/{uuid}", applications.Update).Middleware(write)

	v1.Get("/applications/{uuid}/envs", applications.Envs).Middleware(read)
	v1.Post("/applications/{uuid}/envs", applications.CreateEnv).Middleware(write)
	v1.Patch("/applications/{uuid}/envs/bulk", applications.BulkEnvs).Middleware(write)
	v1.Patch("/applications/{uuid}/envs", applications.UpdateEnv).Middleware(write)
	v1.Delete("/applications/{uuid}/envs/{env_uuid}", applications.DeleteEnv).Middleware(deleteAbility)

	v1.Post("/applications/{uuid}/stop", applications.Stop).Middleware(deploy)
	v1.Post("/applications/{uuid}/restart", applications.Restart).Middleware(deploy)
}
