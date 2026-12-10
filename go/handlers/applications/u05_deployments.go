package applications

// U-05: the deployment history page of App\Livewire\Project\Application\Deployment\Index.

import (
	"go.laravel.com/inertia"
	"go.laravel.com/web"
)

// U05Deployments answers GET .../application/{application}/deployment with the
// history of the application's deployments, their filters, and their pages.
func U05Deployments(r *web.Request) *web.Response {
	page, failure := u05Load(r)
	if failure != nil {
		return failure
	}
	query := u05ParseDeploymentsQuery(r)
	list, err := u05Deployments(r.Context(), page.Application, query)
	if err != nil {
		return web.Fail(err)
	}

	return inertia.Render("Project/Application/Deployments", inertia.Props{
		"screen":      page.Screen,
		"deployments": list,
	})
}
