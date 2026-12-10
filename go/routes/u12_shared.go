package routes

import (
	laravelauth "go.laravel.com/auth"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"app/handlers/resourceui"
)

// U12Shared registers the shared resource screens of task U-12 for an
// application, a service, and a standalone database: scheduled tasks, health
// check, resource limits, webhooks, tags, servers, resource operations, and the
// danger zone. The route names match the PHP application.
func U12Shared(route *routing.Router) {
	route.Middleware(laravelauth.Authenticate{}).Group(func(route *routing.Router) {
		for _, kind := range []string{"application", "service", "database"} {
			base := "/project/{project_uuid}/environment/{environment_uuid}/" + kind + "/{" + kind + "_uuid}"
			name := "project." + kind + "."

			route.Get(base+"/tags", resourceui.U12Tags).Name(name + "tags")
			route.Post(base+"/tags", resourceui.U12TagsAdd)
			route.Post(base+"/tags/attach", resourceui.U12TagsAttach)
			route.Post(base+"/tags/detach", resourceui.U12TagsDetach)

			route.Get(base+"/webhooks", resourceui.U12Webhooks).Name(name + "webhooks")
			route.Get(base+"/danger", resourceui.U12Danger).Name(name + "danger")
			route.Post(base+"/danger", resourceui.U12Delete)

			route.Get(base+"/resource-operations", resourceui.U12Operations).Name(name + "resource-operations")
			route.Post(base+"/resource-operations/clone", resourceui.U12OperationsClone)
			route.Post(base+"/resource-operations/move", resourceui.U12OperationsMove)

			if kind != "service" {
				route.Get(base+"/resource-limits", resourceui.U12Limits).Name(name + "resource-limits")
				route.Post(base+"/resource-limits", resourceui.U12LimitsSave)
				route.Get(base+"/servers", resourceui.U12Servers).Name(name + "servers")
			}
			if kind != "database" {
				route.Get(base+"/scheduled-tasks", resourceui.U12Tasks).Name(name + "scheduled-tasks")
				route.Post(base+"/scheduled-tasks", resourceui.U12TaskCreate)
				route.Post(base+"/scheduled-tasks/{task_uuid}/update", resourceui.U12TaskUpdate)
				route.Post(base+"/scheduled-tasks/{task_uuid}/toggle", resourceui.U12TaskToggle)
				route.Post(base+"/scheduled-tasks/{task_uuid}/execute", resourceui.U12TaskExecute)
				route.Post(base+"/scheduled-tasks/{task_uuid}/delete", resourceui.U12TaskDelete)
				route.Get(base+"/tasks/{task_uuid}", func(r *web.Request) *web.Response {
					return web.Redirect(u12ResourcePath(r, kind) + "/scheduled-tasks?task_uuid=" + r.PathValue("task_uuid"))
				})
			}
			if kind == "application" {
				route.Get(base+"/healthcheck", resourceui.U12Health).Name(name + "healthcheck")
				route.Post(base+"/healthcheck", resourceui.U12HealthSave)
				route.Post(base+"/healthcheck/toggle", resourceui.U12HealthToggle)
				route.Post(base+"/webhooks", resourceui.U12WebhooksSave)
				route.Post(base+"/webhooks/generate", resourceui.U12WebhooksGenerate)
				route.Post(base+"/servers", resourceui.U12ServersAdd)
				route.Post(base+"/servers/promote", resourceui.U12ServersPromote)
				route.Post(base+"/servers/remove", resourceui.U12ServersRemove)
			}
		}
	})
}

func u12ResourcePath(r *web.Request, kind string) string {
	return "/project/" + r.PathValue("project_uuid") + "/environment/" + r.PathValue("environment_uuid") + "/" + kind + "/" + r.PathValue(kind+"_uuid")
}
