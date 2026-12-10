package routes

import (
	laravelauth "go.laravel.com/auth"
	laravelmiddleware "go.laravel.com/middleware"
	"go.laravel.com/routing"

	"app/handlers/sourceui"
	"app/middleware"
)

// U22Sources registers the Git source pages with the paths and names of the PHP
// application, and the provider callbacks under /webhooks that finish the
// GitHub App manifest, the GitHub App installation, and the GitLab and Gitea
// OAuth flows. The callbacks need a signed-in user and are throttled to 60 a
// minute, as routes/webhooks.php does.
func U22Sources(route *routing.Router) {
	route.Middleware(laravelauth.Authenticate{}).Group(func(route *routing.Router) {
		route.Middleware(middleware.U006TeamWideAccess{}).Group(func(route *routing.Router) {
			route.Get("/sources", sourceui.U22Index).Name("source.all")
			route.Post("/sources/github", sourceui.U22StoreGithub)
			route.Post("/sources/gitlab", sourceui.U22StoreGitlab)
			route.Post("/sources/gitea", sourceui.U22StoreGitea)

			route.Get("/source/github/{github_app_uuid}", sourceui.U22ShowGithub).Name("source.github.show")
			route.Get("/source/github/{github_app_uuid}/danger", sourceui.U22ShowGithubDanger).Name("source.github.danger")
			route.Get("/source/github/{github_app_uuid}/permissions", sourceui.U22ShowGithubPermissions).Name("source.github.permissions")
			route.Get("/source/github/{github_app_uuid}/resources", sourceui.U22ShowGithubResources).Name("source.github.resources")
			route.Patch("/source/github/{github_app_uuid}", sourceui.U22UpdateGithub)
			route.Delete("/source/github/{github_app_uuid}", sourceui.U22DestroyGithub)
			route.Post("/source/github/{github_app_uuid}/manual", sourceui.U22CreateGithubManually)
			route.Post("/source/github/{github_app_uuid}/manifest", sourceui.U22GithubManifest)
			route.Post("/source/github/{github_app_uuid}/check-permissions", sourceui.U22CheckGithubPermissions)
			route.Post("/source/github/{github_app_uuid}/sync-name", sourceui.U22SyncGithubName)
			route.Post("/source/github/{github_app_uuid}/test-connection", sourceui.U22TestGithubConnection)

			route.Get("/source/gitlab/{gitlab_app_uuid}", sourceui.U22ShowGitlab).Name("source.gitlab.show")
			route.Patch("/source/gitlab/{gitlab_app_uuid}", sourceui.U22UpdateGitlab)
			route.Delete("/source/gitlab/{gitlab_app_uuid}", sourceui.U22DestroyGitlab)
			route.Post("/source/gitlab/{gitlab_app_uuid}/webhook-secret", sourceui.U22RegenerateGitlabToken)
			route.Post("/source/gitlab/{gitlab_app_uuid}/test-connection", sourceui.U22TestGitlabConnection)

			route.Get("/source/gitea/{gitea_app_uuid}", sourceui.U22ShowGitea).Name("source.gitea.show")
			route.Patch("/source/gitea/{gitea_app_uuid}", sourceui.U22UpdateGitea)
			route.Delete("/source/gitea/{gitea_app_uuid}", sourceui.U22DestroyGitea)
			route.Post("/source/gitea/{gitea_app_uuid}/webhook-secret", sourceui.U22RegenerateGiteaSecret)
			route.Post("/source/gitea/{gitea_app_uuid}/test-connection", sourceui.U22TestGiteaConnection)
		})

		route.Middleware(laravelmiddleware.ThrottlePerMinute(60).WithBucket("u22-source-callbacks")).Group(func(route *routing.Router) {
			route.Get("/webhooks/source/github/redirect", sourceui.U22GithubRedirect)
			route.Get("/webhooks/source/github/install", sourceui.U22GithubInstall)
			route.Get("/webhooks/source/gitlab/redirect", sourceui.U22GitlabRedirect)
			route.Get("/webhooks/source/gitea/redirect", sourceui.U22GiteaRedirect)
		})
	})
}
