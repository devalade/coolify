package routes

import (
	laravelauth "go.laravel.com/auth"
	"go.laravel.com/routing"

	boardinghandlers "app/handlers/boarding"
)

// U02Boarding registers the onboarding wizard of task U-02 at the path of
// App\Livewire\Boarding\Index. The Livewire actions become POST endpoints
// under /onboarding, one for each step action.
func U02Boarding(route *routing.Router) {
	route.Middleware(laravelauth.Authenticate{}).Group(func(route *routing.Router) {
		route.Get("/onboarding", boardinghandlers.U02Page).Name("onboarding")
		route.Post("/onboarding/explanation", boardinghandlers.U02Explanation).Name("onboarding.explanation")
		route.Post("/onboarding/server-type", boardinghandlers.U02ServerType).Name("onboarding.server-type")
		route.Post("/onboarding/skip", boardinghandlers.U02Skip).Name("onboarding.skip")
		route.Post("/onboarding/restart", boardinghandlers.U02Restart).Name("onboarding.restart")
		route.Post("/onboarding/private-key/type", boardinghandlers.U02PrivateKeyType).Name("onboarding.private-key.type")
		route.Post("/onboarding/private-key", boardinghandlers.U02PrivateKeyStore).Name("onboarding.private-key.store")
		route.Post("/onboarding/private-key/select", boardinghandlers.U02PrivateKeySelect).Name("onboarding.private-key.select")
		route.Post("/onboarding/server", boardinghandlers.U02ServerStore).Name("onboarding.server.store")
		route.Post("/onboarding/server/validate", boardinghandlers.U02ServerValidate).Name("onboarding.server.validate")
		route.Post("/onboarding/server/install", boardinghandlers.U02ServerInstall).Name("onboarding.server.install")
		route.Post("/onboarding/server/continue", boardinghandlers.U02ServerContinue).Name("onboarding.server.continue")
		route.Post("/onboarding/project", boardinghandlers.U02ProjectCreate).Name("onboarding.project.create")
		route.Post("/onboarding/project/select", boardinghandlers.U02ProjectSelect).Name("onboarding.project.select")
		route.Post("/onboarding/resource", boardinghandlers.U02Resource).Name("onboarding.resource")
	})
}
