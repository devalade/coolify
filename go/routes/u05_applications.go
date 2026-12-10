package routes

import (
	laravelauth "go.laravel.com/auth"
	"go.laravel.com/routing"

	"app/handlers/applications"
)

// U05Applications registers the deployment, preview, and rollback screens of
// task U-05. The paths and route names are the ones of the PHP application, so
// the sidebar, the breadcrumbs, and the links of other screens keep working.
func U05Applications(route *routing.Router) {
	route.Middleware(laravelauth.Authenticate{}).Group(func(route *routing.Router) {
		prefix := "/project/{project_uuid}/environment/{environment_uuid}/application/{application_uuid}"

		route.Get(prefix+"/deployment", applications.U05Deployments).Name("project.application.deployment.index")
		route.Get(prefix+"/deployment/{deployment_uuid}", applications.U05DeploymentShow).Name("project.application.deployment.show")
		route.Post(prefix+"/deployment/{deployment_uuid}/cancel", applications.U05DeploymentCancel)
		route.Post(prefix+"/deployment/{deployment_uuid}/force-start", applications.U05DeploymentForceStart)
		route.Post(prefix+"/deployment/{deployment_uuid}/debug", applications.U05DeploymentToggleDebug)
		route.Post(prefix+"/deployment/{deployment_uuid}/deploy-anyway", applications.U05DeploymentDeployAnyway)
		route.Get(prefix+"/deployment/{deployment_uuid}/logs", applications.U05DeploymentDownloadLogs)

		route.Get(prefix+"/preview-deployments", applications.U05Previews).Name("project.application.preview-deployments")
		route.Post(prefix+"/preview-deployments/settings", applications.U05PreviewsSettings)
		route.Post(prefix+"/preview-deployments/toggle", applications.U05PreviewsToggle)
		route.Post(prefix+"/preview-deployments/template", applications.U05PreviewsTemplate)
		route.Post(prefix+"/preview-deployments/template/reset", applications.U05PreviewsTemplateReset)
		route.Post(prefix+"/preview-deployments/manual", applications.U05PreviewManual)
		route.Post(prefix+"/preview-deployments/{pull_request_id}/deploy", applications.U05PreviewDeploy)
		route.Post(prefix+"/preview-deployments/{pull_request_id}/stop", applications.U05PreviewStop)
		route.Post(prefix+"/preview-deployments/{pull_request_id}/delete", applications.U05PreviewDelete)
		route.Post(prefix+"/preview-deployments/{pull_request_id}/tag", applications.U05PreviewTag)

		route.Get(prefix+"/rollback", applications.U05Rollback).Name("project.application.rollback")
		route.Post(prefix+"/rollback/settings", applications.U05RollbackSettings)
		route.Post(prefix+"/rollback/image", applications.U05RollbackImage)
	})
}
