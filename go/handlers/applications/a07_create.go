package applications

import (
	"encoding/base64"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/str"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/docker"
	"app/middleware"
	"app/models"
)

// StorePublic answers POST /api/v1/applications/public.
func StorePublic(r *web.Request) *web.Response { return a07Store(r, "public") }

// StorePrivateGithubApp answers POST /api/v1/applications/private-github-app.
func StorePrivateGithubApp(r *web.Request) *web.Response {
	return a07Store(r, "private-gh-app")
}

// StorePrivateGiteaApp answers POST /api/v1/applications/private-gitea-app.
func StorePrivateGiteaApp(r *web.Request) *web.Response {
	return a07Store(r, "private-gitea-app")
}

// StorePrivateDeployKey answers POST /api/v1/applications/private-deploy-key.
func StorePrivateDeployKey(r *web.Request) *web.Response {
	return a07Store(r, "private-deploy-key")
}

// StoreDockerfile answers POST /api/v1/applications/dockerfile.
func StoreDockerfile(r *web.Request) *web.Response { return a07Store(r, "dockerfile") }

// StoreDockerImage answers POST /api/v1/applications/dockerimage.
func StoreDockerImage(r *web.Request) *web.Response { return a07Store(r, "dockerimage") }

// a07Store is create_application(): the checks every create shares, then the
// branch of its type.
func a07Store(r *web.Request, kind string) *web.Response {
	teamID, failure := a07TeamID(r)
	if failure != nil {
		return failure
	}

	body, failure := a07Body(r)
	if failure != nil {
		return failure
	}

	if a07Bool(body, "instant_deploy", false) {
		token := middleware.CurrentAPIToken(r.Context())
		if !token.Can("deploy") && !token.Can("root") {
			return web.JSON(map[string]any{"message": "Missing required permissions: deploy"}).WithStatus(403)
		}

		return web.JSON(map[string]any{
			"message": "Instant deploy is not available yet: the deployment engine (E-01) is not ported.",
		}).WithStatus(501)
	}

	errors := a07ValidateGeneral(body)
	a07RejectUnknownFields(body, errors)
	if len(errors) > 0 {
		return errors.response()
	}

	if kind != "public" && (a07Present(body, "git_https_username") || a07Present(body, "git_https_password")) {
		return a07Errors{"git_https_password": {
			"HTTPS credentials can only be used with a public or custom Git host repository (POST /applications/public).",
		}}.response()
	}

	if raw, ok := body["docker_compose_raw"].(string); ok && strings.TrimSpace(raw) != "" {
		if failure := a07ValidateComposeRaw(raw); failure != nil {
			return failure
		}
	}

	if tags, ok := body["tags"]; ok && tags != nil {
		if failure := a07ValidateTagsParameter(tags); failure != nil {
			return failure
		}
	}

	environmentName, _ := body["environment_name"].(string)
	environmentUUID, _ := body["environment_uuid"].(string)
	if strings.TrimSpace(environmentName) == "" && strings.TrimSpace(environmentUUID) == "" {
		return web.JSON(map[string]any{
			"message": "You need to provide at least one of environment_name or environment_uuid.",
		}).WithStatus(422)
	}

	projectUUID, _ := body["project_uuid"].(string)
	serverUUID, _ := body["server_uuid"].(string)

	project, err := model.Query[models.Project]().
		WhereEq("team_id", teamID).
		WhereEq("uuid", projectUUID).
		First(r)
	if db.IsNotFound(err) {
		return web.JSON(map[string]any{"message": "Project not found."}).WithStatus(404)
	}
	if err != nil {
		return web.Fail(fmt.Errorf("find project %s: %w", projectUUID, err))
	}

	environment, err := a07Environment(r, project.ID, environmentName, environmentUUID)
	if db.IsNotFound(err) {
		return web.JSON(map[string]any{"message": "Environment not found."}).WithStatus(404)
	}
	if err != nil {
		return web.Fail(err)
	}

	allowed, err := a07CanWriteTeam(r, teamID)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return web.JSON(map[string]any{"message": "This action is unauthorized."}).WithStatus(403)
	}

	server, err := model.Query[models.Server]().
		WhereEq("team_id", teamID).
		WhereEq("uuid", serverUUID).
		First(r)
	if db.IsNotFound(err) {
		return web.JSON(map[string]any{"message": "Server not found."}).WithStatus(404)
	}
	if err != nil {
		return web.Fail(fmt.Errorf("find server %s: %w", serverUUID, err))
	}
	if err := model.Load(r, &server, "settings"); err != nil {
		return web.Fail(fmt.Errorf("load the settings of server %d: %w", server.ID, err))
	}
	if !server.CanHostResources() {
		return a07Errors{"server_uuid": {
			"The specified server is configured as a build server and cannot host resources.",
		}}.response()
	}

	destination, failure := a07Destination(r, &server, a07String(body, "destination_uuid"))
	if failure != nil {
		return failure
	}

	if failure := a07ValidateType(body, kind); failure != nil {
		return failure
	}

	if failure := a07ValidateData(body); failure != nil {
		return failure
	}

	switch kind {
	case "public":
		return a07CreateGitSource(r, body, kind, &server, &environment, destination)
	case "private-deploy-key":
		return a07CreateDeployKey(r, body, teamID, &server, &environment, destination)
	case "private-gh-app", "private-gitea-app":
		return a07CreateAppSource(r, body, kind, teamID, &server, &environment, destination)
	case "dockerfile":
		return a07CreateDockerfile(r, body, &server, &environment, destination)
	case "dockerimage":
		return a07CreateDockerImage(r, body, &server, &environment, destination)
	}

	return web.JSON(map[string]any{"message": "Invalid type."}).WithStatus(400)
}

// a07CreateGitSource creates a public-repository application.
func a07CreateGitSource(r *web.Request, body map[string]any, kind string, server *models.Server, environment *models.Environment, destination *a07ChosenDestination) *web.Response {
	application, failure := a07NewApplication(r, body, kind, environment, destination)
	if failure != nil {
		return failure
	}

	application.BuildPack = models.BuildPackType(a07String(body, "build_pack"))

	repository := application.GitRepository
	if https := a07SSHGitURLToHTTPS(repository); https != "" {
		repository = https
		application.GitRepository = https
	}

	parsed, err := url.Parse(repository)
	if err != nil {
		return a07Errors{"git_repository": {"The git repository field format is invalid."}}.response()
	}
	host := parsed.Hostname()
	if password := a07String(body, "git_https_password"); password != "" {
		if strings.EqualFold(host, "github.com") {
			return a07Errors{"git_https_password": {
				"HTTPS credentials are not used for github.com. Use a GitHub App (POST /applications/private-github-app) for a private GitHub repository.",
			}}.response()
		}
		application.GitHTTPSPassword = &crypt.Encrypted[string]{Value: password}
	} else if a07String(body, "git_https_username") != "" {
		return a07Errors{"git_https_password": {
			"The git_https_password is required with git_https_username.",
		}}.response()
	}
	if strings.EqualFold(host, "github.com") {
		source := `App\Models\GithubApp`
		application.SourceType = &source
		var sourceID int64
		application.SourceID = &sourceID
		segments := strings.Split(strings.Trim(parsed.Path, "/"), "/")
		if len(segments) >= 2 {
			application.GitRepository = segments[0] + "/" + segments[1]
		}
	}

	return a07PersistApplication(r, body, kind, server, application)
}

// a07CreateDeployKey creates an application that clones with a team private
// key.
func a07CreateDeployKey(r *web.Request, body map[string]any, teamID int64, server *models.Server, environment *models.Environment, destination *a07ChosenDestination) *web.Response {
	privateKey, err := model.Query[models.PrivateKey]().
		WhereEq("team_id", teamID).
		WhereEq("uuid", a07String(body, "private_key_uuid")).
		First(r)
	if db.IsNotFound(err) {
		return web.JSON(map[string]any{"message": "Private Key not found."}).WithStatus(404)
	}
	if err != nil {
		return web.Fail(fmt.Errorf("find the private key: %w", err))
	}

	application, failure := a07NewApplication(r, body, "private-deploy-key", environment, destination)
	if failure != nil {
		return failure
	}
	application.BuildPack = models.BuildPackType(a07String(body, "build_pack"))
	application.PrivateKeyID = &privateKey.ID

	return a07PersistApplication(r, body, "private-deploy-key", server, application)
}

// a07CreateAppSource creates an application that clones through a GitHub or
// Gitea App.
func a07CreateAppSource(r *web.Request, body map[string]any, kind string, teamID int64, server *models.Server, environment *models.Environment, destination *a07ChosenDestination) *web.Response {
	field := "github_app_uuid"
	sourceType := `App\Models\GithubApp`
	if kind == "private-gitea-app" {
		field = "gitea_app_uuid"
		sourceType = `App\Models\GiteaApp`
	}

	sourceUUID := a07String(body, field)
	_, found, failure := a07AppSourceID(r, sourceType, sourceUUID, teamID)
	if failure != nil {
		return failure
	}
	if !found {
		if kind == "private-gitea-app" {
			return web.JSON(map[string]any{"message": "Gitea App not found."}).WithStatus(404)
		}

		return web.JSON(map[string]any{"message": "Github App not found."}).WithStatus(404)
	}

	// The PHP controller verifies that the App can read the repository with a
	// live provider call and records its id. That check belongs to P-13, so the
	// endpoint refuses the create instead of storing an unverified source.
	return web.JSON(map[string]any{
		"message": "Creating an application through a GitHub or Gitea App needs the repository access check of P-13.",
	}).WithStatus(501)
}

// a07CreateDockerfile creates an application that builds a Dockerfile sent in
// the request.
func a07CreateDockerfile(r *web.Request, body map[string]any, server *models.Server, environment *models.Environment, destination *a07ChosenDestination) *web.Response {
	decoded, err := base64.StdEncoding.DecodeString(a07String(body, "dockerfile"))
	if err != nil || !utf8.Valid(decoded) {
		return a07Errors{"dockerfile": {"The dockerfile should be base64 encoded."}}.response()
	}
	dockerfile := string(decoded)

	application, failure := a07NewApplication(r, body, "dockerfile", environment, destination)
	if failure != nil {
		return failure
	}
	application.BuildPack = models.BuildPackDockerfile
	application.Dockerfile = &dockerfile
	application.GitRepository = "coollabsio/coolify"
	application.GitBranch = "main"
	if ports := a07String(body, "ports_exposes"); ports != "" {
		application.PortsExposes = &ports
	} else {
		port := "80"
		if exposed, found := a07DockerfilePort(dockerfile); found {
			port = exposed
		}
		application.PortsExposes = &port
	}

	return a07PersistApplication(r, body, "dockerfile", server, application)
}

// a07CreateDockerImage creates an application that runs a registry image.
func a07CreateDockerImage(r *web.Request, body map[string]any, server *models.Server, environment *models.Environment, destination *a07ChosenDestination) *web.Response {
	name := a07String(body, "docker_registry_image_name")
	tag := a07String(body, "docker_registry_image_tag")
	reference := name
	if tag != "" {
		reference = name + ":" + tag
	}
	parsed := docker.ParseImage(reference)
	normalized := parsed.FullNameWithoutTag()
	normalizedTag := parsed.Tag
	normalizedBase := docker.ParseImage(normalized)
	if normalizedBase.Tag != "latest" {
		normalizedTag = normalizedBase.Tag
		normalized = normalizedBase.FullNameWithoutTag()
	}
	if parsed.Hash && !strings.HasSuffix(normalized, "@sha256") {
		normalized += "@sha256"
	}

	application, failure := a07NewApplication(r, body, "dockerimage", environment, destination)
	if failure != nil {
		return failure
	}
	application.BuildPack = models.BuildPackDockerImage
	application.DockerRegistryImageName = &normalized
	application.DockerRegistryImageTag = &normalizedTag
	application.GitRepository = "coollabsio/coolify"
	application.GitBranch = "main"

	return a07PersistApplication(r, body, "dockerimage", server, application)
}

// a07NewApplication fills the columns every create shares.
func a07NewApplication(r *web.Request, body map[string]any, kind string, environment *models.Environment, destination *a07ChosenDestination) (*models.Application, *web.Response) {
	application := models.Application{}
	if err := a07FillStruct(&application, body, a07ApplicationFillSkipped); err != nil {
		return nil, a07Errors{"name": {"The application fields are invalid."}}.response()
	}

	if a07String(body, "name") == "" {
		application.Name = a07GeneratedName(body, kind)
	}
	if domains := a07String(body, "domains"); domains != "" {
		application.FQDN = &domains
	}
	application.CustomNginxConfiguration = a07OptionalString(body, "custom_nginx_configuration")
	application.HTTPBasicAuthPassword = a07EncryptedField(body, "http_basic_auth_password")
	application.ManualWebhookSecretGithub = a07EncryptedField(body, "manual_webhook_secret_github")
	application.ManualWebhookSecretGitlab = a07EncryptedField(body, "manual_webhook_secret_gitlab")
	application.ManualWebhookSecretBitbucket = a07EncryptedField(body, "manual_webhook_secret_bitbucket")
	application.ManualWebhookSecretGitea = a07EncryptedField(body, "manual_webhook_secret_gitea")
	application.DestinationID = &destination.ID
	destinationType := destination.Type
	application.DestinationType = &destinationType
	application.EnvironmentID = environment.ID

	return &application, nil
}

// a07PersistApplication saves the application, its settings, and the side
// effects of a create, then answers 201 with its uuid and domains.
func a07PersistApplication(r *web.Request, body map[string]any, kind string, server *models.Server, application *models.Application) *web.Response {
	if err := model.Create(r, application); err != nil {
		return web.Fail(fmt.Errorf("create the application: %w", err))
	}

	// The Go model defaults dockerfile_location to /Dockerfile on create; the
	// PHP controller leaves the column null until a screen or deployment sets it.
	if application.BuildPack == models.BuildPackDockerfile && !a07Present(body, "dockerfile_location") {
		if _, err := db.Table("applications").WhereEq("id", application.ID).
			Update(r, db.Values{"dockerfile_location": nil}); err != nil {
			return web.Fail(fmt.Errorf("clear the dockerfile location of application %d: %w", application.ID, err))
		}
		application.DockerfileLocation = nil
	}

	settings := models.ApplicationSetting{ApplicationID: application.ID}
	if err := model.Create(r, &settings); err != nil {
		return web.Fail(fmt.Errorf("create the settings of application %d: %w", application.ID, err))
	}
	if err := a07ApplySettings(r, body, application, &settings); err != nil {
		return web.Fail(err)
	}
	if err := model.Load(r, application, "settings"); err != nil {
		return web.Fail(fmt.Errorf("reload the settings of application %d: %w", application.ID, err))
	}

	if a07Bool(body, "autogenerate_domain", true) && application.BuildPack != models.BuildPackDockerCompose &&
		(application.FQDN == nil || strings.TrimSpace(*application.FQDN) == "") {
		generated := a07GenerateURL(r, server, application.UUID)
		application.FQDN = &generated
		if err := model.Save(r, application); err != nil {
			return web.Fail(fmt.Errorf("store the generated domain of application %d: %w", application.ID, err))
		}
	}

	if tags, ok := body["tags"]; ok && tags != nil {
		if err := a07AttachTags(r, application, tags, a07TokenTeam(r)); err != nil {
			return web.Fail(err)
		}
	}

	audit.LogRequest(r, "api.application.created", map[string]any{
		"team_id":          a07TokenTeam(r),
		"application_uuid": application.UUID,
		"application_name": application.Name,
		"application_type": kind,
		"build_pack":       string(application.BuildPack),
		"instant_deploy":   a07Bool(body, "instant_deploy", false),
	}, "info")

	return web.Created(map[string]any{
		"uuid":    application.UUID,
		"domains": application.FQDN,
	})
}

// a07ApplySettings applies the settings fields of the request, then the flags
// that the PHP controller writes after the settings row.
func a07ApplySettings(r *web.Request, body map[string]any, application *models.Application, settings *models.ApplicationSetting) error {
	if err := a07FillStruct(settings, body, a07SettingFillSkipped); err != nil {
		return fmt.Errorf("fill the settings of application %d: %w", application.ID, err)
	}

	if prefix, ok := body["custom_container_name_prefix"].(string); ok {
		slug := str.Slug(prefix)
		settings.CustomContainerNamePrefix = &slug
	}
	if settings.CustomInternalName != nil && strings.TrimSpace(*settings.CustomInternalName) != "" &&
		!a07Present(body, "is_consistent_container_name_enabled") {
		settings.IsConsistentContainerNameEnabled = true
	}

	if value, ok := a07OptionalBool(body, "is_static"); ok {
		settings.IsStatic = value
	}
	if value, ok := a07OptionalBool(body, "is_spa"); ok {
		settings.IsSpa = value
	}
	if value, ok := a07OptionalBool(body, "is_auto_deploy_enabled"); ok {
		settings.IsAutoDeployEnabled = value
	}
	if value, ok := a07OptionalBool(body, "is_force_https_enabled"); ok {
		settings.IsForceHTTPSEnabled = value
	}
	if value, ok := a07OptionalBool(body, "is_preview_deployments_enabled"); ok {
		settings.IsPreviewDeploymentsEnabled = value
	}
	if value, ok := a07OptionalBool(body, "connect_to_docker_network"); ok {
		settings.ConnectToDockerNetwork = value
	}
	if value, ok := a07OptionalBool(body, "use_build_server"); ok {
		settings.IsBuildServerEnabled = value
	}
	if value, ok := a07OptionalBool(body, "use_build_secrets"); ok {
		settings.UseBuildSecrets = value
	}
	settings.IsContainerLabelEscapeEnabled = a07Bool(body, "is_container_label_escape_enabled", true)
	settings.IsPreserveRepositoryEnabled = a07Bool(body, "is_preserve_repository_enabled", false)

	if err := model.Save(r, settings); err != nil {
		return fmt.Errorf("save the settings of application %d: %w", application.ID, err)
	}

	return nil
}

// a07Destination chooses the destination of the server, with the 400 and 422
// answers of the PHP controller.
func a07Destination(r *web.Request, server *models.Server, uuid string) (*a07ChosenDestination, *web.Response) {
	standalone, err := model.Query[models.StandaloneDocker]().
		WhereEq("server_id", server.ID).
		OrderBy("id").
		Get(r)
	if err != nil {
		return nil, web.Fail(fmt.Errorf("list the destinations of server %d: %w", server.ID, err))
	}
	swarm, err := model.Query[models.SwarmDocker]().
		WhereEq("server_id", server.ID).
		OrderBy("id").
		Get(r)
	if err != nil {
		return nil, web.Fail(fmt.Errorf("list the swarm destinations of server %d: %w", server.ID, err))
	}

	destinations := make([]a07ChosenDestination, 0, len(standalone)+len(swarm))
	for _, item := range standalone {
		destinations = append(destinations, a07ChosenDestination{ID: item.ID, UUID: item.UUID, Type: a07StandaloneDockerMorph})
	}
	for _, item := range swarm {
		destinations = append(destinations, a07ChosenDestination{ID: item.ID, UUID: item.UUID, Type: a07SwarmDockerMorph})
	}

	if len(destinations) == 0 {
		return nil, web.JSON(map[string]any{"message": "Server has no destinations."}).WithStatus(400)
	}
	if len(destinations) > 1 && strings.TrimSpace(uuid) == "" {
		return nil, web.JSON(map[string]any{
			"message": "Server has multiple destinations and you do not set destination_uuid.",
		}).WithStatus(400)
	}
	chosen := destinations[0]
	if len(destinations) > 1 {
		found := false
		for _, candidate := range destinations {
			if candidate.UUID == uuid {
				chosen = candidate
				found = true

				break
			}
		}
		if !found {
			return nil, a07Errors{"destination_uuid": {
				"Provided destination_uuid does not belong to the specified server.",
			}}.response()
		}
	}

	return &chosen, nil
}

// a07ChosenDestination is the destination that a new application belongs to.
type a07ChosenDestination struct {
	ID   int64
	UUID string
	Type string
}

// a07Environment finds the environment of a create by name, then by uuid.
func a07Environment(r *web.Request, projectID int64, name, uuid string) (models.Environment, error) {
	query := model.Query[models.Environment]().WhereEq("project_id", projectID)
	if trimmed := strings.TrimSpace(name); trimmed != "" {
		environment, err := query.WhereEq("name", trimmed).First(r)
		if err == nil {
			return environment, nil
		}
		if !db.IsNotFound(err) {
			return environment, fmt.Errorf("find environment %s: %w", trimmed, err)
		}
	}

	if trimmed := strings.TrimSpace(uuid); trimmed != "" {
		environment, err := model.Query[models.Environment]().
			WhereEq("project_id", projectID).
			WhereEq("uuid", trimmed).
			First(r)
		if err != nil {
			return environment, err
		}

		return environment, nil
	}

	return models.Environment{}, &db.NotFoundError{}
}

// a07AppSourceID finds the GitHub or Gitea App of the team that the create
// names. A system-wide source is shared with every team, and a Gitea App must
// be connected, as teamSourceByUuid() and giteaAppRepository() require.
func a07AppSourceID(r *web.Request, sourceType, uuid string, teamID int64) (int64, bool, *web.Response) {
	switch sourceType {
	case `App\Models\GithubApp`:
		app, err := model.Query[models.GithubApp]().
			WhereEq("uuid", uuid).
			WhereGroup(func(query *model.Builder[models.GithubApp]) *model.Builder[models.GithubApp] {
				return query.WhereEq("team_id", teamID).OrWhereEq("is_system_wide", true)
			}).
			First(r)
		if err == nil {
			return app.ID, true, nil
		}
		if !db.IsNotFound(err) {
			return 0, false, web.Fail(fmt.Errorf("find github app %s: %w", uuid, err))
		}
	case `App\Models\GiteaApp`:
		app, err := model.Query[models.GiteaApp]().
			WhereEq("uuid", uuid).
			WhereGroup(func(query *model.Builder[models.GiteaApp]) *model.Builder[models.GiteaApp] {
				return query.WhereEq("team_id", teamID).OrWhereEq("is_system_wide", true)
			}).
			First(r)
		if err == nil && app.IsConnected() {
			return app.ID, true, nil
		}
		if err != nil && !db.IsNotFound(err) {
			return 0, false, web.Fail(fmt.Errorf("find gitea app %s: %w", uuid, err))
		}
	}

	return 0, false, nil
}

// a07TokenTeam returns the team of the request token, which the handlers have
// already validated.
func a07TokenTeam(r *web.Request) int64 {
	token := middleware.CurrentAPIToken(r.Context())
	if token == nil {
		return 0
	}
	var teamID int64
	_, _ = fmt.Sscanf(token.TeamID, "%d", &teamID)

	return teamID
}

// a07GeneratedName builds the name of a create that sends none, as
// generate_application_name() and the dockerfile and dockerimage defaults do.
func a07GeneratedName(body map[string]any, kind string) string {
	switch kind {
	case "dockerimage":
		return "docker-image-" + a07PublicID()
	case "dockerfile":
		return "dockerfile-" + a07PublicID()
	}

	repository := a07String(body, "git_repository")
	if repository == "" {
		return "app-" + a07PublicID()
	}
	branch := a07String(body, "git_branch")
	repositoryName := repository
	if index := strings.LastIndex(repository, "/"); index >= 0 {
		repositoryName = repository[index+1:]
	}

	name := str.Kebab(repositoryName + ":" + branch + "-" + a07PublicID())
	name = strings.Map(func(char rune) rune {
		if a07NamePattern.MatchString(string(char)) {
			return char
		}

		return -1
	}, name)
	if utf8.RuneCountInString(name) < 3 {
		return "app-" + a07PublicID()
	}

	return name
}

// a07DockerfilePort returns the first EXPOSE port of a Dockerfile.
func a07DockerfilePort(dockerfile string) (string, bool) {
	for _, line := range strings.Split(dockerfile, "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "EXPOSE") {
			continue
		}
		port := strings.TrimSpace(strings.TrimPrefix(trimmed, "EXPOSE"))
		if port == "" {
			return "", false
		}

		return port, true
	}

	return "", false
}

// a07SSHGitURLToHTTPS converts an ssh:// or scp-style Git URL to https.
func a07SSHGitURLToHTTPS(repository string) string {
	if strings.HasPrefix(repository, "ssh://") {
		parsed, err := url.Parse(repository)
		if err != nil {
			return ""
		}

		return "https://" + parsed.Hostname() + parsed.Path
	}
	if strings.HasPrefix(repository, "git@") {
		rest := strings.TrimPrefix(repository, "git@")
		host, path, found := strings.Cut(rest, ":")
		if !found {
			return ""
		}

		return "https://" + host + "/" + path
	}

	return ""
}

// a07GitRepositoryProblem returns the message of a repository URL that the
// ValidGitRepositoryUrl rule refuses.
func a07GitRepositoryProblem(repository string) (string, bool) {
	if a07ControlCharacters.MatchString(repository) {
		return "The git repository contains invalid characters.", true
	}
	for _, character := range []string{";", "|", "`", "$(", "${"} {
		if strings.Contains(repository, character) {
			return "The git repository contains invalid characters.", true
		}
	}

	return "", false
}

// a07ValidGitBranch reports whether a branch name passes ValidGitBranch.
func a07ValidGitBranch(branch string) bool {
	trimmed := strings.TrimSpace(branch)
	for _, character := range []string{
		";", "|", "&", "$", "`", "(", ")", "{", "}", "<", ">", "\n", "\r", "\x00",
		"\"", "'", "\\", "!", "*", "?", "[", "]", "~", "^", ":", " ", "#",
	} {
		if strings.Contains(trimmed, character) {
			return false
		}
	}
	if strings.Contains(trimmed, "..") || strings.Contains(trimmed, "//") || strings.Contains(trimmed, "@{") {
		return false
	}
	if strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, ".") {
		return false
	}
	if strings.HasSuffix(trimmed, "/") || strings.HasSuffix(trimmed, ".") {
		return false
	}

	return true
}

// a07AttachTags creates the tags that do not exist yet and links them to the
// application.
func a07AttachTags(r *web.Request, application *models.Application, value any, teamID int64) error {
	list, ok := value.([]any)
	if !ok {
		return nil
	}
	for _, item := range list {
		text, isString := item.(string)
		if !isString {
			continue
		}
		name := a07NormalizeTagName(text)
		if utf8.RuneCountInString(name) < 2 {
			continue
		}

		tag, err := model.Query[models.Tag]().
			WhereEq("team_id", teamID).
			WhereEq("name", name).
			First(r)
		if db.IsNotFound(err) {
			tag = models.Tag{TeamID: &teamID, Name: name}
			if err := model.Create(r, &tag); err != nil {
				return fmt.Errorf("create tag %s: %w", name, err)
			}
		} else if err != nil {
			return fmt.Errorf("find tag %s: %w", name, err)
		}

		exists, err := db.Table("taggables").
			WhereEq("tag_id", tag.ID).
			WhereEq("taggable_id", application.ID).
			WhereEq("taggable_type", a07ApplicationMorph).
			Exists(r)
		if err != nil {
			return fmt.Errorf("check tag %s on application %d: %w", name, application.ID, err)
		}
		if exists {
			continue
		}
		if err := db.Table("taggables").Insert(r, db.Values{
			"tag_id":        tag.ID,
			"taggable_id":   application.ID,
			"taggable_type": a07ApplicationMorph,
		}); err != nil {
			return fmt.Errorf("attach tag %s to application %d: %w", name, application.ID, err)
		}
	}

	return nil
}

func a07NormalizeTagName(value string) string {
	return strings.ToLower(strings.TrimSpace(stripTags(value)))
}

func stripTags(value string) string {
	return regexp.MustCompile(`<[^>]*>`).ReplaceAllString(value, "")
}

func a07PublicID() string {
	return strings.ToLower(str.Random(24))
}

// a07GenerateURL builds the domain of an application that sends none, as
// generateUrl() does: the wildcard domain of the server, or its sslip.io name.
func a07GenerateURL(_ *web.Request, server *models.Server, random string) string {
	wildcard := ""
	if server != nil && server.Settings != nil && server.Settings.WildcardDomain != nil {
		wildcard = strings.TrimSpace(*server.Settings.WildcardDomain)
	}
	if wildcard == "" && server != nil {
		wildcard = "http://" + a07SlipHostLabel(a07ResolveHostToIP(server.IP)) + ".sslip.io"
	}

	parsed, err := url.Parse(wildcard)
	if err != nil || parsed.Hostname() == "" {
		return wildcard + "/" + random
	}
	path := parsed.Path
	if path == "/" {
		path = ""
	}

	return parsed.Scheme + "://" + random + "." + parsed.Hostname() + path
}

// a07ResolveHostToIP returns the address a hostname resolves to, so an sslip.io
// name can carry it. A name that does not resolve stays as it is.
func a07ResolveHostToIP(host string) string {
	if net.ParseIP(host) != nil {
		return host
	}
	addresses, err := net.LookupHost(host)
	if err != nil {
		return host
	}
	for _, address := range addresses {
		if net.ParseIP(address) != nil && strings.Count(address, ":") == 0 {
			return address
		}
	}
	if len(addresses) > 0 {
		return addresses[0]
	}

	return host
}

// a07SlipHostLabel is the host label of an address for sslip.io: the address
// itself, with the colons of IPv6 written as dashes.
func a07SlipHostLabel(address string) string {
	if net.ParseIP(address) == nil || !strings.Contains(address, ":") {
		return address
	}
	if strings.HasPrefix(address, "::") {
		address = "0" + address
	}
	if strings.HasSuffix(address, "::") {
		address += "0"
	}

	return strings.ReplaceAll(address, ":", "-")
}
