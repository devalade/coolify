package routes

import (
	"go.laravel.com/routing"

	"app/handlers/applications"
	deployapi "app/handlers/deploy"
	"app/middleware"
)

// a09Deployments registers the deployment endpoints of DeployController and
// the application preview endpoints of ApplicationPreviewsController (task
// A-09).
func a09Deployments(v1 *routing.Router) {
	read := middleware.APIAbility{Abilities: []string{"read"}}
	deploy := middleware.APIAbility{Abilities: []string{"deploy"}}

	// The deployments of one application come before the single deployment
	// route; the router prefers a fixed segment over a parameter, and the
	// order keeps the intent explicit.
	v1.Get("/deployments/applications/{uuid}", deployapi.ApplicationDeployments).Middleware(read)
	v1.Get("/deployments", deployapi.List).Middleware(read)
	v1.Get("/deployments/{uuid}", deployapi.Show).Middleware(read)
	v1.Post("/deployments/{uuid}/cancel", deployapi.Cancel).Middleware(deploy)
	v1.Post("/deploy", deployapi.Deploy).Middleware(deploy)

	v1.Get("/applications/{uuid}/previews", applications.A09Index).Middleware(read)
	v1.Post("/applications/{uuid}/previews", applications.A09Store).Middleware(deploy)
	v1.Get("/applications/{uuid}/previews/{pull_request_id}", applications.A09Show).Middleware(read)
}
