package routes

import (
	"go.laravel.com/routing"

	"app/handlers/applications"
	"app/middleware"
)

// a07Applications registers the applications endpoints of task A-07.
func a07Applications(v1 *routing.Router) {
	read := middleware.APIAbility{Abilities: []string{"read"}}
	write := middleware.APIAbility{Abilities: []string{"write"}}

	v1.Get("/applications", applications.Index).Middleware(read)
	v1.Post("/applications/public", applications.StorePublic).Middleware(write)
	v1.Post("/applications/private-github-app", applications.StorePrivateGithubApp).Middleware(write)
	v1.Post("/applications/private-gitea-app", applications.StorePrivateGiteaApp).Middleware(write)
	v1.Post("/applications/private-deploy-key", applications.StorePrivateDeployKey).Middleware(write)
	v1.Post("/applications/dockerfile", applications.StoreDockerfile).Middleware(write)
	v1.Post("/applications/dockerimage", applications.StoreDockerImage).Middleware(write)
	v1.Get("/applications/{uuid}", applications.Show).Middleware(read)
}
