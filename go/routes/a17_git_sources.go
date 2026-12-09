package routes

import (
	"go.laravel.com/routing"

	"app/handlers/gitsources"
	"app/middleware"
)

// a17GitSources registers the GitHub, GitLab, and Gitea endpoints of the REST
// API with the ability each controller requires (task A-17).
func a17GitSources(v1 *routing.Router) {
	read := middleware.APIAbility{Abilities: []string{"read"}}
	write := middleware.APIAbility{Abilities: []string{"write"}}
	remove := middleware.APIAbility{Abilities: []string{"delete"}}

	v1.Get("/github-apps", gitsources.GithubIndex).Middleware(read)
	v1.Post("/github-apps", gitsources.GithubStore).Middleware(write)
	v1.Patch("/github-apps/{github_app_id}", gitsources.GithubUpdate).Middleware(write)
	v1.Delete("/github-apps/{github_app_id}", gitsources.GithubDestroy).Middleware(remove)
	v1.Get("/github-apps/{github_app_id}/repositories", gitsources.GithubRepositories).Middleware(read)
	v1.Get("/github-apps/{github_app_id}/repositories/{owner}/{repo}/branches", gitsources.GithubBranches).Middleware(read)

	v1.Get("/gitlab-apps", gitsources.GitlabIndex).Middleware(read)
	v1.Post("/gitlab-apps", gitsources.GitlabStore).Middleware(write)
	v1.Patch("/gitlab-apps/{gitlab_app_id}", gitsources.GitlabUpdate).Middleware(write)
	v1.Delete("/gitlab-apps/{gitlab_app_id}", gitsources.GitlabDestroy).Middleware(remove)

	v1.Get("/gitea-apps", gitsources.GiteaIndex).Middleware(read)
}
