package projectui

import (
	"crypto/rand"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/str"
	"go.laravel.com/web"

	"app/handlers/serviceui"
	"app/internal/docker"
	"app/models"
	"app/policies"
)

// U03TypeCard is one resource type of the wizard.
type U03TypeCard struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Description   string `json:"description"`
	Documentation string `json:"documentation"`
	Section       string `json:"section"`
	Experimental  bool   `json:"experimental"`
}

// U03WizardServer is one server of the wizard.
type U03WizardServer struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Host        string `json:"host"`
	BuildOnly   bool   `json:"buildOnly"`
}

// U03WizardDestination is one Docker destination of a server.
type U03WizardDestination struct {
	UUID          string `json:"uuid"`
	Name          string `json:"name"`
	Network       string `json:"network"`
	ServerName    string `json:"serverName"`
	Swarm         bool   `json:"swarm"`
	DestinationID string `json:"-"`
}

// U03WizardForm is the create form of the selected type. The private Git types
// also receive the deploy keys and the Git sources of the team (U-04).
type U03WizardForm struct {
	ImageName     string                `json:"imageName"`
	ImageTag      string                `json:"imageTag"`
	ImageSHA256   string                `json:"imageSha256"`
	Dockerfile    string                `json:"dockerfile"`
	RepositoryURL string                `json:"repositoryUrl"`
	GitBranch     string                `json:"gitBranch"`
	BuildPack     string                `json:"buildPack"`
	PortsExposes  string                `json:"portsExposes"`
	Name          string                `json:"name"`
	Image         string                `json:"image"`
	PrivateKeys   []u04WizardPrivateKey `json:"privateKeys,omitzero"`
	GitSources    []u04WizardSource     `json:"gitSources,omitzero"`
}

// U03Create answers GET /project/{project_uuid}/environment/{uuid}/new: the
// new-resource wizard of App\Livewire\Project\New\Select and the create forms
// it opens. The step comes from the query string, so a reload keeps it.
func U03Create(r *web.Request) *web.Response {
	project, environment, failure := u03EnvironmentFromRoute(r)
	if failure != nil {
		return failure
	}
	allowed, err := u03CanCreateResourceIn(r, project, environment)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return web.Abort(403)
	}

	resourceType := strings.TrimSpace(r.URL.Query().Get("type"))
	props := inertia.Props{
		"project":     u03ProjectDetail(project),
		"environment": u03EnvironmentDetail(environment),
		"canCreate":   allowed,
		"step":        "type",
		"type":        resourceType,
	}
	if resourceType == "" {
		props["applications"] = u03ApplicationTypes()
		props["databases"] = u03DatabaseTypes()
		services, err := u08ServiceTypeCards(r)
		if err != nil {
			return web.Fail(err)
		}
		props["services"] = services

		return inertia.Render("Project/New", props)
	}
	card, found := u03TypeByID(resourceType)
	if !found {
		serviceCard, serviceFound, err := u08ServiceTypeCard(r, resourceType)
		if err != nil {
			return web.Fail(err)
		}
		if !serviceFound {
			return web.Redirect(u03CreateResourceHref(project.UUID, environment.UUID))
		}
		card = serviceCard
	}
	props["typeLabel"] = card.Name

	// Server 0 is the localhost server Coolify seeds, so only a missing or
	// malformed parameter means no server is chosen yet.
	serverID, serverErr := strconv.ParseInt(r.URL.Query().Get("server_id"), 10, 64)
	destinationUUID := strings.TrimSpace(r.URL.Query().Get("destination"))

	servers, buildServers, err := u03WizardServers(r, project.TeamID)
	if err != nil {
		return web.Fail(err)
	}
	props["onlyBuildServerAvailable"] = len(servers) == 0 && len(buildServers) > 0

	if serverErr != nil {
		props["step"] = "servers"
		props["servers"] = servers
		props["buildServers"] = buildServers

		return inertia.Render("Project/New", props)
	}

	server := u03FindServer(servers, serverID)
	if server == nil {
		return web.Redirect(u03CreateResourceHref(project.UUID, environment.UUID) + "?type=" + url.QueryEscape(resourceType))
	}
	props["server"] = server

	destinations, err := u03WizardDestinations(r, server.ID)
	if err != nil {
		return web.Fail(err)
	}
	if destinationUUID == "" {
		if len(destinations) == 1 {
			return web.Redirect(u03WizardURL(project.UUID, environment.UUID, resourceType, server.ID, destinations[0].UUID))
		}
		props["step"] = "destinations"
		props["destinations"] = destinations

		return inertia.Render("Project/New", props)
	}

	destination := u03FindDestination(destinations, destinationUUID)
	if destination == nil {
		return web.Redirect(u03WizardURL(project.UUID, environment.UUID, resourceType, server.ID, ""))
	}

	props["step"] = "form"
	props["destination"] = destination
	form := u03WizardForm(resourceType)
	if u04PrivateWizardType(resourceType) {
		keys, sources, err := u04PrivateWizardAssets(r, project.TeamID)
		if err != nil {
			return web.Fail(err)
		}
		form.PrivateKeys = keys
		form.GitSources = sources
	}
	props["form"] = form

	return inertia.Render("Project/New", props)
}

// U03TypeStore answers POST of the type step: the chosen type, then its server
// step, or the create form when the team has one usable server and one
// destination.
func U03TypeStore(r *web.Request) *web.Response {
	project, environment, failure := u03EnvironmentFromRoute(r)
	if failure != nil {
		return failure
	}
	if failure := u03AuthorizeCreateResource(r, project, environment); failure != nil {
		return failure
	}

	var form struct {
		Type string `json:"type"`
	}
	if err := r.ValidateInto(&form); err != nil {
		return web.Fail(err)
	}
	resourceType := strings.TrimSpace(form.Type)
	if _, found := u03TypeByID(resourceType); !found {
		if _, serviceFound, err := u08ServiceTypeCard(r, resourceType); err != nil {
			return web.Fail(err)
		} else if !serviceFound {
			return web.Redirect(u03CreateResourceHref(project.UUID, environment.UUID))
		}
	}

	servers, buildServers, err := u03WizardServers(r, project.TeamID)
	if err != nil {
		return web.Fail(err)
	}
	if len(servers) == 0 {
		u03FlashToast(r, "error", "No server can host this resource. Validate a reachable server first.")

		return web.Redirect(u03CreateResourceHref(project.UUID, environment.UUID))
	}

	if len(servers) == 1 && len(buildServers) == 0 {
		destinations, err := u03WizardDestinations(r, servers[0].ID)
		if err != nil {
			return web.Fail(err)
		}
		if len(destinations) == 1 {
			return web.Redirect(u03WizardURL(project.UUID, environment.UUID, resourceType, servers[0].ID, destinations[0].UUID))
		}

		return web.Redirect(u03WizardURL(project.UUID, environment.UUID, resourceType, servers[0].ID, ""))
	}

	return web.Redirect(u03CreateResourceHref(project.UUID, environment.UUID) + "?type=" + url.QueryEscape(resourceType))
}

// U03ServerStore answers POST of the server step.
func U03ServerStore(r *web.Request) *web.Response {
	project, environment, failure := u03EnvironmentFromRoute(r)
	if failure != nil {
		return failure
	}
	if failure := u03AuthorizeCreateResource(r, project, environment); failure != nil {
		return failure
	}

	var form struct {
		Type     string `json:"type"`
		ServerID int64  `json:"server_id"`
	}
	if err := r.ValidateInto(&form); err != nil {
		return web.Fail(err)
	}
	typeURL := u03CreateResourceHref(project.UUID, environment.UUID) + "?type=" + url.QueryEscape(form.Type)

	servers, _, err := u03WizardServers(r, project.TeamID)
	if err != nil {
		return web.Fail(err)
	}
	server := u03FindServer(servers, form.ServerID)
	if server == nil {
		return web.Redirect(typeURL)
	}

	destinations, err := u03WizardDestinations(r, server.ID)
	if err != nil {
		return web.Fail(err)
	}
	if len(destinations) == 1 {
		return web.Redirect(u03WizardURL(project.UUID, environment.UUID, form.Type, server.ID, destinations[0].UUID))
	}

	return web.Redirect(u03WizardURL(project.UUID, environment.UUID, form.Type, server.ID, ""))
}

// U03DestinationStore answers POST of the destination step.
func U03DestinationStore(r *web.Request) *web.Response {
	project, environment, failure := u03EnvironmentFromRoute(r)
	if failure != nil {
		return failure
	}
	if failure := u03AuthorizeCreateResource(r, project, environment); failure != nil {
		return failure
	}

	var form struct {
		Type        string `json:"type"`
		ServerID    int64  `json:"server_id"`
		Destination string `json:"destination"`
	}
	if err := r.ValidateInto(&form); err != nil {
		return web.Fail(err)
	}

	server := u03FindServerByID(r, project.TeamID, form.ServerID)
	if server == nil {
		return web.Redirect(u03CreateResourceHref(project.UUID, environment.UUID) + "?type=" + url.QueryEscape(form.Type))
	}
	destinations, err := u03WizardDestinations(r, server.ID)
	if err != nil {
		return web.Fail(err)
	}
	if u03FindDestination(destinations, form.Destination) == nil {
		return web.Redirect(u03WizardURL(project.UUID, environment.UUID, form.Type, server.ID, ""))
	}

	return web.Redirect(u03WizardURL(project.UUID, environment.UUID, form.Type, server.ID, form.Destination))
}

// U03StoreRequest is the create form of every type.
type U03StoreRequest struct {
	Type             string `json:"type"`
	ServerID         int64  `json:"server_id"`
	Destination      string `json:"destination"`
	ImageName        string `json:"image_name"`
	ImageTag         string `json:"image_tag"`
	ImageSHA256      string `json:"image_sha256"`
	Dockerfile       string `json:"dockerfile"`
	RepositoryURL    string `json:"repository_url"`
	GitBranch        string `json:"git_branch"`
	BuildPack        string `json:"build_pack"`
	PortsExposes     string `json:"ports_exposes"`
	Name             string `json:"name"`
	Image            string `json:"image"`
	BaseDirectory    string `json:"base_directory"`
	PublishDirectory string `json:"publish_directory"`
	PrivateKeyID     *int64 `json:"private_key_id"`
	GitSourceID      *int64 `json:"git_source_id"`
	Description      string `json:"description"`
	DockerComposeRaw string `json:"docker_compose_raw"`
}

// U03ResourceStore answers POST of the create form and redirects to the
// environment page. The PHP components redirect to the new resource's
// configuration page, which U-04, U-06, and U-08 own; until then the
// environment page shows it.
func U03ResourceStore(r *web.Request) *web.Response {
	project, environment, failure := u03EnvironmentFromRoute(r)
	if failure != nil {
		return failure
	}
	if failure := u03AuthorizeCreateResource(r, project, environment); failure != nil {
		return failure
	}

	var form U03StoreRequest
	if err := r.ValidateInto(&form); err != nil {
		return web.Fail(err)
	}
	if _, found := u03TypeByID(strings.TrimSpace(form.Type)); !found {
		if _, serviceFound, err := u08ServiceTypeCard(r, strings.TrimSpace(form.Type)); err != nil {
			return web.Fail(err)
		} else if !serviceFound {
			return web.Redirect(u03CreateResourceHref(project.UUID, environment.UUID))
		}
	}

	server := u03FindServerByID(r, project.TeamID, form.ServerID)
	if server == nil {
		return web.Redirect(u03CreateResourceHref(project.UUID, environment.UUID) + "?type=" + url.QueryEscape(form.Type))
	}
	destinations, err := u03WizardDestinations(r, server.ID)
	if err != nil {
		return web.Fail(err)
	}
	destination := u03FindDestination(destinations, form.Destination)
	if destination == nil {
		return web.Redirect(u03WizardURL(project.UUID, environment.UUID, form.Type, server.ID, ""))
	}

	switch {
	case form.Type == "public" || form.Type == "dockerfile" || form.Type == "docker-image" || u04PrivateWizardType(form.Type):
		application, failure := u03CreateApplication(r, project, environment, server, destination, &form)
		if failure != nil {
			return failure
		}
		u03FlashToast(r, "success", "The resource is created.")

		return web.Redirect(u03ApplicationHref(project.UUID, environment.UUID, application.UUID))
	case form.Type == "docker-compose-empty":
		failure := u08CreateService(r, project, environment, server, destination, &form)
		if failure != nil {
			return failure
		}
	default:
		if serviceui.U08IsServiceType(form.Type) {
			failure := u08CreateService(r, project, environment, server, destination, &form)
			if failure != nil {
				return failure
			}

			break
		}
		failure := u03CreateDatabase(r, environment, server, destination, &form)
		if failure != nil {
			return failure
		}
	}

	u03FlashToast(r, "success", "The resource is created.")

	return web.Redirect(u03EnvironmentHref(project.UUID, environment.UUID))
}

// u03CreateApplication writes an application of the wizard, its settings, and
// its generated domain.
func u03CreateApplication(r *web.Request, project *models.Project, environment *models.Environment, server *models.Server, destination *U03WizardDestination, form *U03StoreRequest) (*models.Application, *web.Response) {
	destinationType := models.StandaloneDockerMorphName
	if destination.Swarm {
		destinationType = models.SwarmDockerMorphName
	}
	destinationID, err := strconv.ParseInt(destination.DestinationID, 10, 64)
	if err != nil {
		return nil, web.Fail(fmt.Errorf("read destination of server %d: %w", server.ID, err))
	}
	if u04PrivateWizardType(form.Type) {
		return u04CreatePrivateApplication(r, project, environment, server, destination, form)
	}

	application := models.Application{
		RepositoryProjectID: int32Pointer(0),
		EnvironmentID:       environment.ID,
		DestinationID:       &destinationID,
		DestinationType:     &destinationType,
		HealthCheckEnabled:  false,
	}

	switch form.Type {
	case "public":
		if failure := u03FillPublicApplication(r, &application, form); failure != nil {
			return nil, failure
		}
	case "dockerfile":
		dockerfile := form.Dockerfile
		if strings.TrimSpace(dockerfile) == "" {
			return nil, web.Invalid("dockerfile", "The dockerfile field is required.")
		}
		port := u03DockerfilePort(dockerfile)
		if port == "" {
			port = "80"
		}
		sourceType := models.GithubAppMorphName
		var sourceID int64
		application.Name = "dockerfile-" + u03PublicID()
		application.GitRepository = "coollabsio/coolify"
		application.GitBranch = "main"
		application.BuildPack = models.BuildPackDockerfile
		application.Dockerfile = &dockerfile
		application.PortsExposes = &port
		application.SourceType = &sourceType
		application.SourceID = &sourceID
	case "docker-image":
		if failure := u03FillDockerImageApplication(&application, form); failure != nil {
			return nil, failure
		}
	}

	if application.UUID == "" {
		application.UUID = u03PublicID()
	}
	if application.Name == "" {
		application.Name = u03GeneratedApplicationName(&application)
	}
	domain := u03GenerateURL(server, application.UUID)
	application.FQDN = &domain

	if err := model.Create(r, &application); err != nil {
		return nil, web.Fail(fmt.Errorf("create the application of project %s: %w", project.UUID, err))
	}

	settings := models.ApplicationSetting{ApplicationID: application.ID}
	if err := model.Create(r, &settings); err != nil {
		return nil, web.Fail(fmt.Errorf("create the settings of application %d: %w", application.ID, err))
	}

	return &application, nil
}

func u03FillPublicApplication(r *web.Request, application *models.Application, form *U03StoreRequest) *web.Response {
	repository := strings.TrimSpace(form.RepositoryURL)
	if repository == "" {
		return web.Invalid("repository_url", "The repository field is required.")
	}
	branch := strings.TrimSpace(form.GitBranch)
	if branch == "" {
		branch = "main"
	}
	buildPack := strings.TrimSpace(form.BuildPack)
	if buildPack == "" {
		buildPack = string(models.BuildPackRailpack)
	}
	switch models.BuildPackType(buildPack) {
	case models.BuildPackRailpack, models.BuildPackNixpacks, models.BuildPackStatic, models.BuildPackDockerfile:
	default:
		return web.Invalid("build_pack", "The selected build pack is invalid.")
	}

	parsed, err := url.Parse(repository)
	if err != nil || parsed.Hostname() == "" {
		return web.Invalid("repository_url", "The repository field format is invalid.")
	}
	segments := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	name := "app"
	if len(segments) > 0 && segments[len(segments)-1] != "" {
		name = segments[len(segments)-1]
	}
	name = strings.TrimSuffix(name, ".git")
	port := "3000"
	if buildPack == string(models.BuildPackStatic) {
		port = "80"
	}
	if strings.TrimSpace(form.PortsExposes) != "" {
		port = strings.TrimSpace(form.PortsExposes)
	}

	application.Name = strings.ToLower(str.Kebab(name + ":" + branch + "-" + u03PublicID()))
	application.GitRepository = repository
	application.GitBranch = branch
	application.BuildPack = models.BuildPackType(buildPack)
	application.PortsExposes = &port
	if parsed.Hostname() == "github.com" && len(segments) >= 2 {
		sourceType := models.GithubAppMorphName
		var sourceID int64
		application.GitRepository = segments[0] + "/" + segments[1]
		application.SourceType = &sourceType
		application.SourceID = &sourceID
	}

	return nil
}

func u03FillDockerImageApplication(application *models.Application, form *U03StoreRequest) *web.Response {
	name := strings.TrimSpace(form.ImageName)
	if name == "" {
		return web.Invalid("image_name", "The image name field is required.")
	}
	tag := strings.TrimSpace(form.ImageTag)
	sha := strings.TrimPrefix(strings.TrimSpace(form.ImageSHA256), "sha256:")
	switch {
	case tag != "" && sha != "":
		return web.Invalid("image_tag", "Provide either a tag or SHA256 digest, not both.")
	case sha != "":
		if len(sha) != 64 {
			return web.Invalid("image_sha256", "The SHA256 digest must be 64 hexadecimal characters.")
		}
		name = name + "@sha256:" + sha
	case tag != "":
		name = name + ":" + tag
	default:
		name = name + ":latest"
	}

	parsed := docker.ParseImage(name)
	normalized := parsed.FullNameWithoutTag()
	normalizedTag := parsed.Tag
	base := docker.ParseImage(normalized)
	if base.Tag != "latest" {
		normalizedTag = base.Tag
		normalized = base.FullNameWithoutTag()
	}
	if parsed.Hash && !strings.HasSuffix(normalized, "@sha256") {
		normalized += "@sha256"
	}

	application.Name = "docker-image-" + u03PublicID()
	application.GitRepository = "coollabsio/coolify"
	application.GitBranch = "main"
	application.BuildPack = models.BuildPackDockerImage
	application.PortsExposes = stringPointer("80")
	application.DockerRegistryImageName = &normalized
	application.DockerRegistryImageTag = &normalizedTag

	return nil
}

// u03CreateDatabase writes a standalone database with the defaults of its
// model, then names it after its uuid as the PHP helper does.
func u03CreateDatabase(r *web.Request, environment *models.Environment, server *models.Server, destination *U03WizardDestination, form *U03StoreRequest) *web.Response {
	destinationType := models.StandaloneDockerMorphName
	if destination.Swarm {
		destinationType = models.SwarmDockerMorphName
	}
	destinationID, err := strconv.ParseInt(destination.DestinationID, 10, 64)
	if err != nil {
		return web.Fail(fmt.Errorf("read destination of server %d: %w", server.ID, err))
	}
	environmentID := environment.ID
	name := strings.TrimSpace(form.Name)
	image := strings.TrimSpace(form.Image)

	save := func(database any, set func(uuid string) error) *web.Response {
		return u03CreateDatabaseRow(r, form.Type, database, environmentID, name, set)
	}

	switch form.Type {
	case "postgresql":
		database := &models.StandalonePostgresql{
			EnvironmentID:    &environmentID,
			DestinationID:    destinationID,
			DestinationType:  destinationType,
			PostgresPassword: crypt.NewEncrypted(u03Password()),
		}
		if image != "" {
			database.Image = image
		}

		return save(database, func(uuid string) error {
			return model.Update(r, database, db.Values{"name": u03DatabaseName(name, "postgresql-database-", uuid)})
		})
	case "mysql":
		database := &models.StandaloneMysql{
			EnvironmentID:     &environmentID,
			DestinationID:     destinationID,
			DestinationType:   destinationType,
			MysqlRootPassword: crypt.NewEncrypted(u03Password()),
			MysqlPassword:     crypt.NewEncrypted(u03Password()),
		}
		if image != "" {
			database.Image = image
		}

		return save(database, func(uuid string) error {
			return model.Update(r, database, db.Values{"name": u03DatabaseName(name, "mysql-database-", uuid)})
		})
	case "mariadb":
		database := &models.StandaloneMariadb{
			EnvironmentID:       &environmentID,
			DestinationID:       destinationID,
			DestinationType:     destinationType,
			MariadbRootPassword: crypt.NewEncrypted(u03Password()),
			MariadbPassword:     crypt.NewEncrypted(u03Password()),
		}
		if image != "" {
			database.Image = image
		}

		return save(database, func(uuid string) error {
			return model.Update(r, database, db.Values{"name": u03DatabaseName(name, "mariadb-database-", uuid)})
		})
	case "redis":
		database := &models.StandaloneRedis{
			EnvironmentID:   &environmentID,
			DestinationID:   destinationID,
			DestinationType: destinationType,
		}
		if image != "" {
			database.Image = image
		}

		return save(database, func(uuid string) error {
			return model.Update(r, database, db.Values{"name": u03DatabaseName(name, "redis-database-", uuid)})
		})
	case "keydb":
		database := &models.StandaloneKeydb{
			EnvironmentID:   &environmentID,
			DestinationID:   destinationID,
			DestinationType: destinationType,
			KeydbPassword:   crypt.NewEncrypted(u03Password()),
		}
		if image != "" {
			database.Image = image
		}

		return save(database, func(uuid string) error {
			return model.Update(r, database, db.Values{"name": u03DatabaseName(name, "keydb-database-", uuid)})
		})
	case "dragonfly":
		database := &models.StandaloneDragonfly{
			EnvironmentID:     &environmentID,
			DestinationID:     destinationID,
			DestinationType:   destinationType,
			DragonflyPassword: crypt.NewEncrypted(u03Password()),
		}
		if image != "" {
			database.Image = image
		}

		return save(database, func(uuid string) error {
			return model.Update(r, database, db.Values{"name": u03DatabaseName(name, "dragonfly-database-", uuid)})
		})
	case "mongodb":
		database := &models.StandaloneMongodb{
			EnvironmentID:           &environmentID,
			DestinationID:           destinationID,
			DestinationType:         destinationType,
			MongoInitdbRootPassword: crypt.NewEncrypted(u03Password()),
		}
		if image != "" {
			database.Image = image
		}

		return save(database, func(uuid string) error {
			return model.Update(r, database, db.Values{"name": u03DatabaseName(name, "mongodb-database-", uuid)})
		})
	case "clickhouse":
		database := &models.StandaloneClickhouse{
			EnvironmentID:           &environmentID,
			DestinationID:           destinationID,
			DestinationType:         destinationType,
			ClickhouseAdminPassword: crypt.NewEncrypted(u03Password()),
		}
		if image != "" {
			database.Image = image
		}

		return save(database, func(uuid string) error {
			return model.Update(r, database, db.Values{"name": u03DatabaseName(name, "clickhouse-database-", uuid)})
		})
	case "sqlite":
		database := &models.StandaloneSqlite{
			EnvironmentID:   &environmentID,
			DestinationID:   destinationID,
			DestinationType: destinationType,
			Image:           "peakimages/sqlite:3.54.1-v0.2.0",
		}

		return save(database, func(uuid string) error {
			return model.Update(r, database, db.Values{"name": u03DatabaseName(name, "sqlite-database-", uuid)})
		})
	}

	return web.Invalid("type", "The type field is invalid.")
}

// u03CreateDatabaseRow writes the database, then names it after its uuid.
func u03CreateDatabaseRow(r *web.Request, resourceType string, database any, environmentID int64, name string, set func(uuid string) error) *web.Response {
	switch value := database.(type) {
	case *models.StandalonePostgresql:
		if err := model.Create(r, value); err != nil {
			return web.Fail(fmt.Errorf("create a %s of environment %d: %w", resourceType, environmentID, err))
		}
	case *models.StandaloneMysql:
		if err := model.Create(r, value); err != nil {
			return web.Fail(fmt.Errorf("create a %s of environment %d: %w", resourceType, environmentID, err))
		}
	case *models.StandaloneMariadb:
		if err := model.Create(r, value); err != nil {
			return web.Fail(fmt.Errorf("create a %s of environment %d: %w", resourceType, environmentID, err))
		}
	case *models.StandaloneRedis:
		if err := model.Create(r, value); err != nil {
			return web.Fail(fmt.Errorf("create a %s of environment %d: %w", resourceType, environmentID, err))
		}
	case *models.StandaloneKeydb:
		if err := model.Create(r, value); err != nil {
			return web.Fail(fmt.Errorf("create a %s of environment %d: %w", resourceType, environmentID, err))
		}
	case *models.StandaloneDragonfly:
		if err := model.Create(r, value); err != nil {
			return web.Fail(fmt.Errorf("create a %s of environment %d: %w", resourceType, environmentID, err))
		}
	case *models.StandaloneMongodb:
		if err := model.Create(r, value); err != nil {
			return web.Fail(fmt.Errorf("create a %s of environment %d: %w", resourceType, environmentID, err))
		}
	case *models.StandaloneClickhouse:
		if err := model.Create(r, value); err != nil {
			return web.Fail(fmt.Errorf("create a %s of environment %d: %w", resourceType, environmentID, err))
		}
	case *models.StandaloneSqlite:
		if err := model.Create(r, value); err != nil {
			return web.Fail(fmt.Errorf("create a %s of environment %d: %w", resourceType, environmentID, err))
		}
	default:
		return web.Fail(fmt.Errorf("create a %s: unknown database model", resourceType))
	}

	return u03SaveDatabaseName(r, resourceType, database, name, set)
}

// u03SaveDatabaseName reads the uuid of the new row and stores the name that
// the PHP helper builds from it.
func u03SaveDatabaseName(r *web.Request, resourceType string, database any, name string, set func(uuid string) error) *web.Response {
	uuid := u03DatabaseUUID(resourceType, database)
	if uuid == "" {
		return web.Fail(fmt.Errorf("read the uuid of the new %s", resourceType))
	}
	if err := set(uuid); err != nil {
		return web.Fail(fmt.Errorf("name the new %s: %w", resourceType, err))
	}

	return nil
}

func u03DatabaseUUID(resourceType string, database any) string {
	switch value := database.(type) {
	case *models.StandalonePostgresql:
		return value.UUID
	case *models.StandaloneMysql:
		return value.UUID
	case *models.StandaloneMariadb:
		return value.UUID
	case *models.StandaloneRedis:
		return value.UUID
	case *models.StandaloneKeydb:
		return value.UUID
	case *models.StandaloneDragonfly:
		return value.UUID
	case *models.StandaloneMongodb:
		return value.UUID
	case *models.StandaloneClickhouse:
		return value.UUID
	case *models.StandaloneSqlite:
		return value.UUID
	}

	return ""
}

func u03DatabaseName(name, prefix, uuid string) string {
	if name != "" {
		return name
	}

	return prefix + uuid
}

// u03WizardServers lists the servers that may host the new resource.
func u03WizardServers(r *web.Request, teamID int64) ([]U03WizardServer, []U03WizardServer, error) {
	usable, err := models.ServersOwnedByTeam(teamID)(models.UsableServers(model.Query[models.Server]())).
		With("settings").
		Get(r)
	if err != nil {
		return nil, nil, fmt.Errorf("list the usable servers of team %d: %w", teamID, err)
	}

	servers := []U03WizardServer{}
	for i := range usable {
		server := &usable[i]
		allowed, err := auth.Allows(r.Context(), u03User(r), policies.PlaceResource(server))
		if err != nil {
			return nil, nil, err
		}
		if !allowed || !server.CanHostResources() {
			continue
		}
		servers = append(servers, u03WizardServerOf(server))
	}

	build, err := models.BuildServers(teamID)(model.Query[models.Server]()).With("settings").Get(r)
	if err != nil {
		return nil, nil, fmt.Errorf("list the build servers of team %d: %w", teamID, err)
	}
	buildServers := []U03WizardServer{}
	seen := map[int64]bool{}
	for i := range servers {
		seen[servers[i].ID] = true
	}
	for i := range build {
		if seen[build[i].ID] {
			continue
		}
		card := u03WizardServerOf(&build[i])
		card.BuildOnly = true
		buildServers = append(buildServers, card)
	}

	return servers, buildServers, nil
}

func u03WizardServerOf(server *models.Server) U03WizardServer {
	return U03WizardServer{
		ID:          server.ID,
		Name:        server.Name,
		Description: u03String(server.Description),
		Host:        server.IP,
	}
}

func u03WizardDestinations(r *web.Request, serverID int64) ([]U03WizardDestination, error) {
	destinations := []U03WizardDestination{}

	standalone, err := model.Query[models.StandaloneDocker]().
		WhereEq("server_id", serverID).
		OrderBy("id").
		Get(r)
	if err != nil {
		return nil, fmt.Errorf("list the destinations of server %d: %w", serverID, err)
	}
	for _, destination := range standalone {
		destinations = append(destinations, U03WizardDestination{
			UUID:          destination.UUID,
			Name:          destination.Name,
			Network:       destination.Network,
			ServerName:    "",
			Swarm:         false,
			DestinationID: strconv.FormatInt(destination.ID, 10),
		})
	}

	swarm, err := model.Query[models.SwarmDocker]().
		WhereEq("server_id", serverID).
		OrderBy("id").
		Get(r)
	if err != nil {
		return nil, fmt.Errorf("list the swarm destinations of server %d: %w", serverID, err)
	}
	for _, destination := range swarm {
		destinations = append(destinations, U03WizardDestination{
			UUID:          destination.UUID,
			Name:          destination.Name,
			Network:       destination.Network,
			ServerName:    "",
			Swarm:         true,
			DestinationID: strconv.FormatInt(destination.ID, 10),
		})
	}

	return destinations, nil
}

func u03FindServer(servers []U03WizardServer, id int64) *U03WizardServer {
	for i := range servers {
		if servers[i].ID == id {
			return &servers[i]
		}
	}

	return nil
}

func u03FindServerByID(r *web.Request, teamID, id int64) *models.Server {
	servers, _, err := u03WizardServers(r, teamID)
	if err != nil {
		return nil
	}
	for _, server := range servers {
		if server.ID == id {
			found, err := model.Query[models.Server]().WhereEq("id", id).With("settings").First(r)
			if err != nil {
				return nil
			}

			return &found
		}
	}

	return nil
}

func u03FindDestination(destinations []U03WizardDestination, uuid string) *U03WizardDestination {
	for i := range destinations {
		if destinations[i].UUID == uuid {
			return &destinations[i]
		}
	}

	return nil
}

// u03AuthorizeCreateResource checks the create gate of the environment.
func u03AuthorizeCreateResource(r *web.Request, project *models.Project, environment *models.Environment) *web.Response {
	if environment.ProjectID != project.ID {
		return web.Abort(403)
	}
	if err := auth.Authorize(r.Context(), policies.CreateResourceIn(environment)); err != nil {
		return web.Fail(err)
	}

	return nil
}

func u03WizardURL(projectUUID, environmentUUID, resourceType string, serverID int64, destination string) string {
	values := url.Values{}
	values.Set("type", resourceType)
	values.Set("server_id", strconv.FormatInt(serverID, 10))
	if destination != "" {
		values.Set("destination", destination)
	}

	return u03CreateResourceHref(projectUUID, environmentUUID) + "?" + values.Encode()
}

func u03WizardForm(resourceType string) U03WizardForm {
	switch resourceType {
	case "public", "private-deploy-key", "private-gh-app", "private-gitlab-app", "private-gitea-app":
		return U03WizardForm{BuildPack: string(models.BuildPackRailpack), GitBranch: "main", PortsExposes: "3000"}
	case "docker-image":
		return U03WizardForm{ImageTag: "latest"}
	}

	return U03WizardForm{}
}

// u03ApplicationTypes and u03DatabaseTypes are the type cards of the wizard.
// The git sources that need a provider app and the one-click services belong
// to U-04 and U-08, which own their forms.
func u03ApplicationTypes() []U03TypeCard {
	return []U03TypeCard{
		{
			ID: "public", Name: "Public Git Repository", Section: "applications",
			Description:   "Deploy any public Git repository. Coolify builds it from source, no credentials required.",
			Documentation: "https://coolify.io/docs/applications/ci-cd",
		},
		{
			ID: "dockerfile", Name: "Dockerfile", Section: "applications",
			Description:   "Deploy an application using a Dockerfile, without a Git repository.",
			Documentation: "https://coolify.io/docs/applications/build-packs/dockerfile",
		},
		{
			ID: "docker-image", Name: "Docker Image", Section: "applications",
			Description:   "Deploy an application using a prebuilt image from any Docker registry, without a Git repository.",
			Documentation: "https://coolify.io/docs/applications",
		},
		{
			ID: "private-deploy-key", Name: "Private Git Repository (with Deploy Key)", Section: "applications",
			Description:   "Deploy a private repository over SSH with a repository-scoped deploy key.",
			Documentation: "https://coolify.io/docs/applications/ci-cd/github/deploy-key",
		},
		{
			ID: "private-gh-app", Name: "Git Repository (with GitHub App)", Section: "applications",
			Description:   "Deploy public or private GitHub repositories through a GitHub App, with automatic webhooks.",
			Documentation: "https://coolify.io/docs/applications/ci-cd/github/setup-app",
		},
		{
			ID: "private-gitlab-app", Name: "Git Repository (with GitLab App)", Section: "applications",
			Description:   "Deploy public or private GitLab projects through a GitLab App, with automatic webhooks.",
			Documentation: "https://coolify.io/docs/applications/ci-cd/gitlab/setup-app",
		},
		{
			ID: "private-gitea-app", Name: "Git Repository (with Gitea / Forgejo App)", Section: "applications",
			Description:   "Deploy public or private Gitea, Forgejo, or Codeberg repositories through an App.",
			Documentation: "https://coolify.io/docs/applications/ci-cd/gitea",
		},
	}
}

func u03DatabaseTypes() []U03TypeCard {
	return []U03TypeCard{
		{ID: "postgresql", Name: "PostgreSQL", Section: "databases", Description: "An extensible relational database with strong SQL support."},
		{ID: "mysql", Name: "MySQL", Section: "databases", Description: "A relational database for web and general-purpose applications."},
		{ID: "mariadb", Name: "MariaDB", Section: "databases", Description: "A relational database and drop-in replacement for MySQL."},
		{ID: "redis", Name: "Redis / Valkey", Section: "databases", Description: "An in-memory key-value store for caching, queues, and sessions."},
		{ID: "keydb", Name: "KeyDB", Section: "databases", Description: "A multithreaded, Redis-compatible in-memory store."},
		{ID: "dragonfly", Name: "Dragonfly", Section: "databases", Description: "An in-memory datastore compatible with Redis and Memcached."},
		{ID: "mongodb", Name: "MongoDB", Section: "databases", Description: "A NoSQL database that stores JSON-like documents."},
		{ID: "clickhouse", Name: "ClickHouse", Section: "databases", Description: "A column-oriented database for real-time analytics."},
		{ID: "sqlite", Name: "SQLite", Section: "databases", Experimental: true, Description: "A lightweight relational database stored in a single file."},
	}
}

func u03TypeByID(id string) (U03TypeCard, bool) {
	for _, card := range append(u03ApplicationTypes(), u03DatabaseTypes()...) {
		if card.ID == id {
			return card, true
		}
	}

	return U03TypeCard{}, false
}

// u03GenerateURL builds the domain of a new application, as generateUrl does:
// the wildcard domain of the server, or its sslip.io name.
func u03GenerateURL(server *models.Server, random string) string {
	wildcard := ""
	if server != nil && server.Settings != nil && server.Settings.WildcardDomain != nil {
		wildcard = strings.TrimSpace(*server.Settings.WildcardDomain)
	}
	if wildcard == "" && server != nil {
		wildcard = "http://" + server.IP + ".sslip.io"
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

func u03GeneratedApplicationName(application *models.Application) string {
	return application.UUID
}

func u03DockerfilePort(dockerfile string) string {
	for _, line := range strings.Split(dockerfile, "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "EXPOSE") {
			continue
		}

		return strings.TrimSpace(strings.TrimPrefix(trimmed, "EXPOSE"))
	}

	return ""
}

func u03PublicID() string {
	return strings.ToLower(str.Random(24))
}

// u03Password generates the database password of a new resource.
func u03Password() string {
	const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	random := make([]byte, 64)
	if _, err := rand.Read(random); err != nil {
		return ""
	}
	password := make([]byte, 64)
	for index := range random {
		password[index] = alphabet[int(random[index])%len(alphabet)]
	}

	return string(password)
}

func int32Pointer(value int32) *int32 { return &value }

func stringPointer(value string) *string { return &value }
