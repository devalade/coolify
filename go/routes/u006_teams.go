package routes

import (
	laravelauth "go.laravel.com/auth"
	"go.laravel.com/routing"

	teamshandlers "app/handlers/teams"
)

// U006Teams registers the team session routes of task U0-06 with the names the
// PHP application uses. The selection screen is /select-team (team.select), as
// App\Livewire\SelectTeam. The navbar switcher of App\Livewire\SwitchTeam has
// no route in PHP, so the browser action gets its own /team/switch.
func U006Teams(route *routing.Router) {
	route.Middleware(laravelauth.Authenticate{}).Group(func(route *routing.Router) {
		route.Get("/select-team", teamshandlers.U006SelectTeamShow).Name("team.select")
		route.Post("/select-team", teamshandlers.U006SelectTeamStore).Name("team.select.store")

		route.Post("/team/switch", teamshandlers.U006SwitchTeam).Name("team.switch")
	})
}
