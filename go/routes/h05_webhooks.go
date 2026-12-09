package routes

import (
	"go.laravel.com/auth"
	"go.laravel.com/inertia"
	"go.laravel.com/routing"

	"app/handlers/webhook"
	"app/models"
)

// H05Webhooks registers the inbound webhook routes of routes/webhooks.php. The
// PHP application mounts them under /webhooks outside the web group, so a
// provider gets no session and no page rendering: only the plain HTTP answer.
func H05Webhooks(route *routing.Router) {
	route.Post("/webhooks/payments/stripe/events", webhook.H05StripeEvents).
		Without(auth.Session[models.User]{}, inertia.Middleware{})
}
