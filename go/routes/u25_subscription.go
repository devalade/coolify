package routes

import (
	laravelauth "go.laravel.com/auth"
	"go.laravel.com/routing"

	"app/handlers/subscriptionui"
	"app/middleware"
)

// U25Subscription registers the Coolify Cloud billing screens of task U-25 with
// the paths and names of the PHP application. The team-wide gate keeps a
// member whose grants cover only some projects out, as access.team-wide does
// for the PHP routes. The actions have paths of their own, where PHP calls
// Livewire methods.
func U25Subscription(route *routing.Router) {
	route.Middleware(laravelauth.Authenticate{}).Group(func(route *routing.Router) {
		route.Middleware(middleware.U006TeamWideAccess{}).Group(func(route *routing.Router) {
			route.Get("/subscription", subscriptionui.Show).Name("subscription.show")
			route.Get("/subscription/new", subscriptionui.Index).Name("subscription.index")

			route.Post("/subscription/status", subscriptionui.Status).Name("subscription.status")
			route.Post("/subscription/portal", subscriptionui.Portal).Name("subscription.portal")
			route.Post("/subscription/checkout", subscriptionui.Checkout).Name("subscription.checkout")
			route.Post("/subscription/preview", subscriptionui.Preview).Name("subscription.preview")
			route.Post("/subscription/quantity", subscriptionui.UpdateQuantity).Name("subscription.quantity")
			route.Post("/subscription/cancel", subscriptionui.CancelAtPeriodEnd).Name("subscription.cancel")
			route.Post("/subscription/cancel-now", subscriptionui.CancelNow).Name("subscription.cancel-now")
			route.Post("/subscription/resume", subscriptionui.Resume).Name("subscription.resume")
			route.Post("/subscription/refund", subscriptionui.Refund).Name("subscription.refund")
		})
	})
}
