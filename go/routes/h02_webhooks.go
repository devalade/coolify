package routes

import (
	"go.laravel.com/auth"
	"go.laravel.com/inertia"
	"go.laravel.com/routing"

	"app/handlers/webhook"
	"app/models"
)

// H02Webhooks registers the GitLab webhook routes of routes/webhooks.php under
// /webhooks, outside the web group.
func H02Webhooks(route *routing.Router) {
	route.Post("/webhooks/source/gitlab/events", webhook.H02GitlabEvents).
		Without(auth.Session[models.User]{}, inertia.Middleware{})
	route.Post("/webhooks/source/gitlab/events/manual", webhook.H02GitlabManualEvents).
		Without(auth.Session[models.User]{}, inertia.Middleware{})
}
