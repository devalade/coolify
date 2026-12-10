package routes

import (
	"go.laravel.com/auth"
	"go.laravel.com/inertia"
	"go.laravel.com/routing"

	"app/handlers/webhook"
	"app/models"
)

// H04Webhooks registers the Gitea and Forgejo webhook routes of
// routes/webhooks.php under /webhooks, outside the web group.
func H04Webhooks(route *routing.Router) {
	route.Post("/webhooks/source/gitea/events", webhook.H04GiteaEvents).
		Without(auth.Session[models.User]{}, inertia.Middleware{})
	route.Post("/webhooks/source/gitea/events/manual", webhook.H04GiteaManualEvents).
		Without(auth.Session[models.User]{}, inertia.Middleware{})
}
