package routes

import (
	"go.laravel.com/auth"
	"go.laravel.com/inertia"
	"go.laravel.com/routing"

	"app/handlers/webhook"
	"app/models"
)

// H01Webhooks registers the GitHub webhook routes of routes/webhooks.php under
// /webhooks, outside the web group.
func H01Webhooks(route *routing.Router) {
	route.Post("/webhooks/source/github/events", webhook.H01GithubEvents).
		Without(auth.Session[models.User]{}, inertia.Middleware{})
	route.Post("/webhooks/source/github/events/manual", webhook.H01GithubManualEvents).
		Without(auth.Session[models.User]{}, inertia.Middleware{})
}
