package routes

import (
	"go.laravel.com/auth"
	"go.laravel.com/inertia"
	"go.laravel.com/routing"

	"app/handlers/webhook"
	"app/models"
)

// H03Webhooks registers the Bitbucket webhook route of routes/webhooks.php under
// /webhooks, outside the web group.
func H03Webhooks(route *routing.Router) {
	route.Post("/webhooks/source/bitbucket/events/manual", webhook.H03BitbucketManualEvents).
		Without(auth.Session[models.User]{}, inertia.Middleware{})
}
