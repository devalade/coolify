package servers

import (
	"go.laravel.com/inertia"
	"go.laravel.com/web"
)

// U16Terminal answers GET /server/{server_uuid}/terminal, the server page of
// App\Livewire\Project\Shared\ExecuteContainerCommand: the shell of the host.
// The terminal gate has already limited the route to team admins. The page
// starts the session itself through POST /terminal/token.
func U16Terminal(r *web.Request) *web.Response {
	server, failure := u15bPageServer(r)
	if failure != nil {
		return failure
	}
	if failure := u15bRequireView(r, server); failure != nil {
		return failure
	}

	return inertia.Render("Server/Terminal", inertia.Props{
		"server":     u13Summary(server),
		"enabled":    server.IsTerminalEnabled(),
		"functional": server.IsFunctional(),
	})
}
