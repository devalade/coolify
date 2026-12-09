package routes

import (
	"go.laravel.com/routing"

	"app/handlers/servers"
	"app/middleware"
)

// a04Routes registers the server proxy, Docker cleanup, Docker registry, and
// log drain endpoints of task A-04.
func a04Routes(v1 *routing.Router) {
	read := middleware.APIAbility{Abilities: []string{"read"}}
	write := middleware.APIAbility{Abilities: []string{"write"}}
	deploy := middleware.APIAbility{Abilities: []string{"deploy"}}
	remove := middleware.APIAbility{Abilities: []string{"delete"}}
	sensitive := middleware.APIAbility{Abilities: []string{"read:sensitive"}}

	v1.Get("/servers/{uuid}/proxy", servers.ShowProxy).Middleware(read)
	v1.Patch("/servers/{uuid}/proxy", servers.UpdateProxy).Middleware(write)
	v1.Put("/servers/{uuid}/proxy/configuration", servers.SaveProxyConfiguration).Middleware(write)
	v1.Post("/servers/{uuid}/proxy/restart", servers.RestartProxy).Middleware(deploy)

	v1.Get("/servers/{uuid}/docker-cleanup", servers.ShowDockerCleanup).Middleware(read)
	v1.Patch("/servers/{uuid}/docker-cleanup", servers.UpdateDockerCleanup).Middleware(write)
	v1.Post("/servers/{uuid}/docker-cleanup/run", servers.RunDockerCleanup).Middleware(write, deploy)
	v1.Get("/servers/{uuid}/docker-cleanup/executions", servers.DockerCleanupExecutions).Middleware(read)

	v1.Get("/servers/{uuid}/log-drains", servers.ShowLogDrains).Middleware(read)
	v1.Patch("/servers/{uuid}/log-drains", servers.UpdateLogDrains).Middleware(write, deploy)

	v1.Get("/servers/{uuid}/registries", servers.RegistryIndex).Middleware(sensitive)
	v1.Post("/servers/{uuid}/registries", servers.LoginRegistry).Middleware(write, deploy)
	v1.Post("/servers/{uuid}/registries/{registry}/check", servers.CheckRegistry).Middleware(write, deploy)
	v1.Delete("/servers/{uuid}/registries/{registry}", servers.LogoutRegistry).Middleware(remove)
}
