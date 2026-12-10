package routes

import (
	laravelauth "go.laravel.com/auth"
	"go.laravel.com/routing"

	"app/handlers/destinationui"
)

// U23Destinations registers the destination pages with the paths and names of
// routes/web.php. The handlers check the policies of the server that the
// destination belongs to.
func U23Destinations(route *routing.Router) {
	route.Middleware(laravelauth.Authenticate{}).Group(func(route *routing.Router) {
		route.Get("/destinations", destinationui.Index).Name("destination.index")
		route.Post("/destinations", destinationui.Store).Name("destination.store")
		route.Get("/destination/{destination_uuid}", destinationui.Show).Name("destination.show")
		route.Get("/destination/{destination_uuid}/danger", destinationui.Danger).Name("destination.danger")
		route.Get("/destination/{destination_uuid}/resources", destinationui.Resources).Name("destination.resources")
		route.Patch("/destination/{destination_uuid}", destinationui.Update).Name("destination.update")
		route.Delete("/destination/{destination_uuid}", destinationui.Destroy).Name("destination.destroy")
	})
}
