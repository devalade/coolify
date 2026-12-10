package projectui

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/models"
)

// u04WizardPrivateKey is one deploy key of the team in the wizard form.
type u04WizardPrivateKey struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// u04WizardSource is one Git provider App of the team in the wizard form.
type u04WizardSource struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	Subtitle string `json:"subtitle"`
}

// u04PrivateWizardType reports whether the type clones a private repository.
func u04PrivateWizardType(resourceType string) bool {
	switch resourceType {
	case "private-deploy-key", "private-gh-app", "private-gitlab-app", "private-gitea-app":
		return true
	default:
		return false
	}
}

// u04SourceWizardType reports whether the type clones through a Git provider
// App instead of a deploy key.
func u04SourceWizardType(resourceType string) bool {
	switch resourceType {
	case "private-gh-app", "private-gitlab-app", "private-gitea-app":
		return true
	default:
		return false
	}
}

// u04PrivateWizardAssets lists the deploy keys and the Git sources that the
// private types choose from.
func u04PrivateWizardAssets(r *web.Request, teamID int64) ([]u04WizardPrivateKey, []u04WizardSource, error) {
	keys := []u04WizardPrivateKey{}
	keyRows, err := model.Query[models.PrivateKey]().
		WhereEq("team_id", teamID).
		OrderByRaw("lower(name)").
		Get(r)
	if err != nil {
		return nil, nil, fmt.Errorf("list the private keys of team %d: %w", teamID, err)
	}
	for _, key := range keyRows {
		keys = append(keys, u04WizardPrivateKey{ID: key.ID, Name: key.Name})
	}

	sources := []u04WizardSource{}
	github, err := model.Query[models.GithubApp]().WhereEq("team_id", teamID).OrderByRaw("lower(name)").Get(r)
	if err != nil {
		return nil, nil, fmt.Errorf("list the GitHub Apps of team %d: %w", teamID, err)
	}
	for _, app := range github {
		if app.AppID == nil {
			continue
		}
		sources = append(sources, u04WizardSource{ID: app.ID, Name: app.Name, Type: models.GithubAppMorphName, Subtitle: "GitHub"})
	}
	gitlab, err := model.Query[models.GitlabApp]().WhereEq("team_id", teamID).OrderByRaw("lower(name)").Get(r)
	if err != nil {
		return nil, nil, fmt.Errorf("list the GitLab Apps of team %d: %w", teamID, err)
	}
	for _, app := range gitlab {
		sources = append(sources, u04WizardSource{ID: app.ID, Name: app.Name, Type: models.GitlabAppMorphName, Subtitle: "GitLab"})
	}
	gitea, err := model.Query[models.GiteaApp]().WhereEq("team_id", teamID).OrderByRaw("lower(name)").Get(r)
	if err != nil {
		return nil, nil, fmt.Errorf("list the Gitea Apps of team %d: %w", teamID, err)
	}
	for _, app := range gitea {
		sources = append(sources, u04WizardSource{ID: app.ID, Name: app.Name, Type: models.GiteaAppMorphName, Subtitle: "Gitea"})
	}

	return keys, sources, nil
}

// u04CreatePrivateApplication writes an application that clones a private
// repository with a deploy key or a Git provider App, with the defaults of the
// PHP forms of App\Livewire\Project\New.
func u04CreatePrivateApplication(r *web.Request, project *models.Project, environment *models.Environment, server *models.Server, destination *U03WizardDestination, form *U03StoreRequest) (*models.Application, *web.Response) {
	branch := strings.TrimSpace(form.GitBranch)
	if branch == "" {
		branch = "main"
	}
	if !u04WizardBranch(branch) {
		return nil, web.Invalid("git_branch", "The branch field contains invalid characters.")
	}
	buildPack := strings.TrimSpace(form.BuildPack)
	if buildPack == "" {
		buildPack = string(models.BuildPackRailpack)
	}
	switch models.BuildPackType(buildPack) {
	case models.BuildPackRailpack, models.BuildPackNixpacks, models.BuildPackStatic, models.BuildPackDockerfile, models.BuildPackDockerCompose:
	default:
		return nil, web.Invalid("build_pack", "The selected build pack is invalid.")
	}
	port := strings.TrimSpace(form.PortsExposes)
	if port == "" {
		port = "3000"
		if buildPack == string(models.BuildPackStatic) {
			port = "80"
		}
	}
	base := strings.TrimSpace(form.BaseDirectory)
	if base == "" {
		base = "/"
	}

	application := models.Application{
		UUID:               u03PublicID(),
		EnvironmentID:      environment.ID,
		GitBranch:          branch,
		BuildPack:          models.BuildPackType(buildPack),
		BaseDirectory:      base,
		PortsExposes:       &port,
		HealthCheckEnabled: false,
	}
	if buildPack == string(models.BuildPackDockerfile) {
		location := "/Dockerfile"
		application.DockerfileLocation = &location
	}
	if buildPack == string(models.BuildPackDockerCompose) {
		location := "/docker-compose.yaml"
		application.DockerComposeLocation = &location
	}
	if publish := strings.TrimSpace(form.PublishDirectory); publish != "" {
		application.PublishDirectory = &publish
	}

	destinationType := models.StandaloneDockerMorphName
	if destination.Swarm {
		destinationType = models.SwarmDockerMorphName
	}
	destinationID := destination.DestinationID
	if destinationID == "" {
		return nil, web.Invalid("destination", "The destination field is required.")
	}
	application.DestinationType = &destinationType
	parsedDestinationID, err := parseInt64(destinationID)
	if err != nil {
		return nil, web.Fail(fmt.Errorf("read destination of server %d: %w", server.ID, err))
	}
	application.DestinationID = &parsedDestinationID

	if u04SourceWizardType(form.Type) {
		source, failure := u04WizardSourceOf(r, project.TeamID, form)
		if failure != nil {
			return nil, failure
		}
		repository := strings.TrimSpace(form.RepositoryURL)
		if repository == "" {
			return nil, web.Invalid("repository_url", "The repository field is required.")
		}
		if !u04WizardRepositoryPath(repository) {
			parts, ok := u04SplitRepository(repository)
			if !ok {
				return nil, web.Invalid("repository_url", "The repository field format is invalid.")
			}
			repository = parts
		}
		application.GitRepository = repository
		application.SourceType = &source.Type
		application.SourceID = &source.ID
	} else {
		repository := strings.TrimSpace(form.RepositoryURL)
		if repository == "" {
			return nil, web.Invalid("repository_url", "The repository field is required.")
		}
		normalized, failure := u04DeployKeyRepository(repository)
		if failure != nil {
			return nil, failure
		}
		application.GitRepository = normalized
		if form.PrivateKeyID == nil || *form.PrivateKeyID == 0 {
			return nil, web.Invalid("private_key_id", "The deploy key field is required.")
		}
		if !u04WizardOwnsKey(r, project.TeamID, *form.PrivateKeyID) {
			return nil, web.Invalid("private_key_id", "You are not allowed to use this private key.")
		}
		application.PrivateKeyID = form.PrivateKeyID
		if strings.Contains(normalized, "github.com") {
			sourceType := models.GithubAppMorphName
			var sourceID int64
			application.SourceType = &sourceType
			application.SourceID = &sourceID
		}
	}

	application.Name = u03GeneratedApplicationName(&application)
	domain := u03GenerateURL(server, application.UUID)
	application.FQDN = &domain

	if err := model.Create(r, &application); err != nil {
		return nil, web.Fail(fmt.Errorf("create the application of project %s: %w", project.UUID, err))
	}
	settings := models.ApplicationSetting{
		ApplicationID: application.ID,
		IsStatic:      buildPack == string(models.BuildPackStatic),
	}
	if err := model.Create(r, &settings); err != nil {
		return nil, web.Fail(fmt.Errorf("create the settings of application %d: %w", application.ID, err))
	}

	return &application, nil
}

func u04WizardSourceOf(r *web.Request, teamID int64, form *U03StoreRequest) (u04WizardSource, *web.Response) {
	if form.GitSourceID == nil || *form.GitSourceID == 0 {
		return u04WizardSource{}, web.Invalid("git_source", "Choose a Git source before creating the application.")
	}
	sources := []u04WizardSource{}
	switch form.Type {
	case "private-gh-app":
		apps, err := model.Query[models.GithubApp]().WhereEq("team_id", teamID).WhereEq("id", *form.GitSourceID).Get(r)
		if err != nil {
			return u04WizardSource{}, web.Fail(fmt.Errorf("load GitHub App %d: %w", *form.GitSourceID, err))
		}
		for _, app := range apps {
			sources = append(sources, u04WizardSource{ID: app.ID, Name: app.Name, Type: models.GithubAppMorphName})
		}
	case "private-gitlab-app":
		apps, err := model.Query[models.GitlabApp]().WhereEq("team_id", teamID).WhereEq("id", *form.GitSourceID).Get(r)
		if err != nil {
			return u04WizardSource{}, web.Fail(fmt.Errorf("load GitLab App %d: %w", *form.GitSourceID, err))
		}
		for _, app := range apps {
			sources = append(sources, u04WizardSource{ID: app.ID, Name: app.Name, Type: models.GitlabAppMorphName})
		}
	case "private-gitea-app":
		apps, err := model.Query[models.GiteaApp]().WhereEq("team_id", teamID).WhereEq("id", *form.GitSourceID).Get(r)
		if err != nil {
			return u04WizardSource{}, web.Fail(fmt.Errorf("load Gitea App %d: %w", *form.GitSourceID, err))
		}
		for _, app := range apps {
			sources = append(sources, u04WizardSource{ID: app.ID, Name: app.Name, Type: models.GiteaAppMorphName})
		}
	}
	if len(sources) == 0 {
		return u04WizardSource{}, web.Invalid("git_source", "You are not allowed to use this Git source.")
	}

	return sources[0], nil
}

// u04DeployKeyRepository turns a repository URL into the SSH form that a deploy
// key clones, as the PHP get_git_source() does.
func u04DeployKeyRepository(repository string) (string, *web.Response) {
	if strings.Contains(repository, "@") && strings.Contains(repository, ":") && !strings.Contains(repository, "://") {
		return repository, nil
	}
	if strings.HasPrefix(repository, "ssh://") {
		return repository, nil
	}
	parsed, err := url.Parse(repository)
	if err != nil || parsed.Hostname() == "" {
		return "", web.Invalid("repository_url", "The repository field must be a URL or an SSH address.")
	}
	segments := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if len(segments) < 2 || segments[0] == "" || segments[1] == "" {
		return "", web.Invalid("repository_url", "The repository field must name a repository, for example https://github.com/owner/repository.")
	}
	path := segments[0] + "/" + strings.TrimSuffix(segments[1], ".git")

	return "git@" + parsed.Hostname() + ":" + path + ".git", nil
}

// u04SplitRepository turns a URL into the owner/name path that a Git source
// stores.
func u04SplitRepository(repository string) (string, bool) {
	parsed, err := url.Parse(repository)
	if err != nil || parsed.Hostname() == "" {
		return "", false
	}
	segments := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if len(segments) < 2 {
		return "", false
	}

	return segments[0] + "/" + strings.TrimSuffix(segments[1], ".git"), true
}

func u04WizardRepositoryPath(repository string) bool {
	parts := strings.Split(repository, "/")
	if len(parts) < 2 {
		return false
	}
	for _, part := range parts {
		if part == "" {
			return false
		}
	}

	return !strings.ContainsAny(repository, " :@")
}

func u04WizardBranch(branch string) bool {
	if branch == "HEAD" || strings.Contains(branch, "..") || strings.Contains(branch, "//") {
		return false
	}

	for _, char := range branch {
		if (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') || (char >= '0' && char <= '9') {
			continue
		}
		if char == '-' || char == '_' || char == '/' || char == '.' {
			continue
		}

		return false
	}

	return branch != ""
}

func u04WizardOwnsKey(r *web.Request, teamID, keyID int64) bool {
	count, err := model.Query[models.PrivateKey]().
		WhereEq("team_id", teamID).
		WhereEq("id", keyID).
		Count(r)

	return err == nil && count > 0
}

func parseInt64(value string) (int64, error) {
	return strconv.ParseInt(strings.TrimSpace(value), 10, 64)
}
