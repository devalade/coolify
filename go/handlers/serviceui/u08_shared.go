// Package serviceui serves the U-08 service screens: the configuration of a
// compose service, the general settings of each of its containers, its
// domains, its compose editor, its read-only volume list, and its backups. It
// ports App\Livewire\Project\Service\* onto Inertia pages and keeps the checks
// of the PHP components: the session team, the record switch of the
// middleware, and the policies.
package serviceui

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/handlers/services"
	"app/internal/teamscope"
	"app/models"
	"app/policies"
)

// u08NamePattern is ValidationPatterns::NAME_PATTERN without the delimiters.
var u08NamePattern = regexp.MustCompile(`^[\p{L}\p{M}\p{N}\s\-_.@/&()#,:+]+$`)

// U08Project is the project of a service page.
type U08Project struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

// U08Environment is the environment of a service page.
type U08Environment struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

// U08Part is one container of a service stack.
type U08Part struct {
	UUID                 string   `json:"uuid"`
	Name                 string   `json:"name"`
	DisplayName          string   `json:"displayName"`
	Kind                 string   `json:"kind"`
	Image                string   `json:"image"`
	Status               string   `json:"status"`
	StatusLabel          string   `json:"statusLabel"`
	StatusType           string   `json:"statusType"`
	ExcludeFromStatus    bool     `json:"excludeFromStatus"`
	RemovedFromCompose   bool     `json:"removedFromCompose"`
	Href                 string   `json:"href"`
	FQDN                 string   `json:"fqdn"`
	IsPublic             bool     `json:"isPublic"`
	PublicPort           int32    `json:"publicPort"`
	PublicPortTimeout    int32    `json:"publicPortTimeout"`
	HumanName            string   `json:"humanName"`
	Description          string   `json:"description"`
	IsGzipEnabled        bool     `json:"isGzipEnabled"`
	IsStripprefixEnabled bool     `json:"isStripprefixEnabled"`
	IsLogDrainEnabled    bool     `json:"isLogDrainEnabled"`
	IsForceHTTPSEnabled  bool     `json:"isForceHttpsEnabled"`
	IsPermanentRedirect  bool     `json:"isPermanentRedirectEnabled"`
	Redirect             string   `json:"redirect"`
	MaxRestartCount      int32    `json:"maxRestartCount"`
	RestartCount         int32    `json:"restartCount"`
	RestartLimitReached  bool     `json:"restartLimitReached"`
	NoindexDomains       []string `json:"noindexDomains"`
}

// U08Service is the header and settings of a service page.
type U08Service struct {
	UUID                   string `json:"uuid"`
	Name                   string `json:"name"`
	Description            string `json:"description"`
	Status                 string `json:"status"`
	StatusLabel            string `json:"statusLabel"`
	StatusType             string `json:"statusType"`
	ServiceType            string `json:"serviceType"`
	Documentation          string `json:"documentation"`
	ConnectToDockerNetwork bool   `json:"connectToDockerNetwork"`
	ComposeParsingVersion  string `json:"composeParsingVersion"`
	IsContainerLabelEscape bool   `json:"isContainerLabelEscapeEnabled"`
	IsDeployable           bool   `json:"isDeployable"`
	CanDeploy              bool   `json:"canDeploy"`
	CanUpdate              bool   `json:"canUpdate"`
	CanDelete              bool   `json:"canDelete"`
	ServerName             string `json:"serverName"`
}

// u08Page is the resolved record of a service route.
type u08Page struct {
	Project     *models.Project
	Environment *models.Environment
	Service     *models.Service
	User        *models.User
}

// u08Load resolves the project, environment, and service of the route inside
// the session team, and refuses a service of another team with a 404.
func u08Load(r *web.Request) (*u08Page, *web.Response) {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return nil, web.RedirectRoute("login")
	}
	teamID, ok := teamscope.U006SessionTeamID(r)
	if !ok {
		return nil, web.Redirect("/team/select")
	}

	project, err := model.Query[models.Project]().
		WhereEq("team_id", teamID).
		WhereEq("uuid", r.PathValue("project_uuid")).
		First(r)
	if db.IsNotFound(err) {
		return nil, web.Abort(404)
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("load project %q: %w", r.PathValue("project_uuid"), err))
	}

	environment, err := model.Query[models.Environment]().
		WhereEq("project_id", project.ID).
		WhereEq("uuid", r.PathValue("environment_uuid")).
		First(r)
	if db.IsNotFound(err) {
		return nil, web.Abort(404)
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("load environment %q: %w", r.PathValue("environment_uuid"), err))
	}

	service, err := model.Query[models.Service]().
		WhereEq("environment_id", environment.ID).
		WhereEq("uuid", r.PathValue("service_uuid")).
		WhereNull("deleted_at").
		First(r)
	if db.IsNotFound(err) {
		return nil, web.Abort(404)
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("load service %q: %w", r.PathValue("service_uuid"), err))
	}

	if err := auth.Authorize(r.Context(), policies.ViewService(&service)); err != nil {
		return nil, web.Fail(err)
	}

	return &u08Page{Project: &project, Environment: &environment, Service: &service, User: user}, nil
}

// u08RequireUpdate refuses a write of a user who may not update the service.
func u08RequireUpdate(r *web.Request, page *u08Page) *web.Response {
	if err := auth.Authorize(r.Context(), policies.UpdateService(page.Service)); err != nil {
		return web.Fail(err)
	}

	return nil
}

// u08RequireDeploy refuses a lifecycle action of a user who may not deploy.
func u08RequireDeploy(r *web.Request, page *u08Page) *web.Response {
	if err := auth.Authorize(r.Context(), policies.DeployService(page.Service)); err != nil {
		return web.Fail(err)
	}

	return nil
}

// u08AuthorizeDeleteService refuses the delete of a service the user may not
// delete.
func u08AuthorizeDeleteService(r *web.Request, page *u08Page) error {
	return auth.Authorize(r.Context(), policies.DeleteService(page.Service))
}

// u08Parts loads the applications and databases of the service.
func u08Parts(r *web.Request, service *models.Service) ([]models.ServiceApplication, []models.ServiceDatabase, error) {
	applications, err := model.Query[models.ServiceApplication]().
		WhereEq("service_id", service.ID).
		WhereNull("deleted_at").
		OrderByRaw("lower(name)").
		Get(r)
	if err != nil {
		return nil, nil, fmt.Errorf("list the applications of service %s: %w", service.UUID, err)
	}
	databases, err := model.Query[models.ServiceDatabase]().
		WhereEq("service_id", service.ID).
		WhereNull("deleted_at").
		OrderByRaw("lower(name)").
		Get(r)
	if err != nil {
		return nil, nil, fmt.Errorf("list the databases of service %s: %w", service.UUID, err)
	}

	return applications, databases, nil
}

// u08ServiceView builds the header props of a service.
func u08ServiceView(r *web.Request, page *u08Page, applications []models.ServiceApplication, databases []models.ServiceDatabase) (U08Service, error) {
	status, err := services.U08ServiceStatus(r.Context(), page.Service, applications, databases)
	if err != nil {
		return U08Service{}, err
	}
	canDeploy, err := auth.Allows(r.Context(), page.User, policies.DeployService(page.Service))
	if err != nil {
		return U08Service{}, err
	}
	canUpdate, err := auth.Allows(r.Context(), page.User, policies.UpdateService(page.Service))
	if err != nil {
		return U08Service{}, err
	}
	canDelete, err := auth.Allows(r.Context(), page.User, policies.DeleteService(page.Service))
	if err != nil {
		return U08Service{}, err
	}
	deployable, err := u08IsDeployable(r.Context(), page.Service.ID)
	if err != nil {
		return U08Service{}, err
	}

	serviceType := ""
	if page.Service.ServiceType != nil {
		serviceType = *page.Service.ServiceType
	}
	serverName := ""
	if page.Service.Server != nil {
		serverName = page.Service.Server.Name
	} else if page.Service.ServerID != nil {
		server, err := model.Find[models.Server](r.Context(), *page.Service.ServerID)
		if err == nil {
			serverName = server.Name
		}
	}

	label, kind := u08FormatStatus(status)

	return U08Service{
		UUID:                   page.Service.UUID,
		Name:                   page.Service.Name,
		Description:            u08String(page.Service.Description),
		Status:                 status,
		StatusLabel:            label,
		StatusType:             kind,
		ServiceType:            serviceType,
		Documentation:          u08Documentation(serviceType),
		ConnectToDockerNetwork: page.Service.ConnectToDockerNetwork,
		ComposeParsingVersion:  page.Service.ComposeParsingVersion,
		IsContainerLabelEscape: page.Service.IsContainerLabelEscapeEnabled,
		IsDeployable:           deployable,
		CanDeploy:              canDeploy,
		CanUpdate:              canUpdate,
		CanDelete:              canDelete,
		ServerName:             serverName,
	}, nil
}

// u08PartViews builds the cards of the containers of a service.
func u08PartViews(project *models.Project, environment *models.Environment, service *models.Service, applications []models.ServiceApplication, databases []models.ServiceDatabase) []U08Part {
	parts := make([]U08Part, 0, len(applications)+len(databases))
	for index := range applications {
		application := &applications[index]
		label, kind := u08FormatStatus(application.Status)
		part := U08Part{
			UUID:                 application.UUID,
			Name:                 application.Name,
			DisplayName:          u08PartDisplayName(application.HumanName, application.Name),
			Kind:                 "application",
			Image:                u08String(application.Image),
			Status:               application.Status,
			StatusLabel:          label,
			StatusType:           kind,
			ExcludeFromStatus:    application.ExcludeFromStatus,
			RemovedFromCompose:   application.IsRemovedFromCompose,
			Href:                 u08PartHref(project.UUID, environment.UUID, service.UUID, application.UUID),
			FQDN:                 applicationDomain(application),
			HumanName:            u08String(application.HumanName),
			Description:          u08String(application.Description),
			IsGzipEnabled:        application.IsGzipEnabled,
			IsStripprefixEnabled: application.IsStripprefixEnabled,
			IsLogDrainEnabled:    application.IsLogDrainEnabled,
			IsForceHTTPSEnabled:  application.IsForceHTTPSEnabled,
			IsPermanentRedirect:  application.IsPermanentRedirectEnabled,
			Redirect:             application.Redirect,
			MaxRestartCount:      application.MaxRestartCount,
			RestartCount:         application.RestartCount,
			RestartLimitReached:  application.RestartLimitReached,
			NoindexDomains:       u08StringSlice(application.NoindexDomains),
		}
		parts = append(parts, part)
	}
	for index := range databases {
		database := &databases[index]
		label, kind := u08FormatStatus(database.Status)
		part := U08Part{
			UUID:                 database.UUID,
			Name:                 database.Name,
			DisplayName:          u08PartDisplayName(database.HumanName, database.Name),
			Kind:                 "database",
			Image:                u08String(database.Image),
			Status:               database.Status,
			StatusLabel:          label,
			StatusType:           kind,
			ExcludeFromStatus:    database.ExcludeFromStatus,
			RemovedFromCompose:   database.IsRemovedFromCompose,
			Href:                 u08PartHref(project.UUID, environment.UUID, service.UUID, database.UUID),
			IsPublic:             database.IsPublic,
			PublicPort:           u08Int32(database.PublicPort),
			PublicPortTimeout:    u08Int32(database.PublicPortTimeout),
			HumanName:            u08String(database.HumanName),
			Description:          u08String(database.Description),
			IsGzipEnabled:        database.IsGzipEnabled,
			IsStripprefixEnabled: database.IsStripprefixEnabled,
			IsLogDrainEnabled:    database.IsLogDrainEnabled,
		}
		parts = append(parts, part)
	}

	return parts
}

// u08FindPart loads the application or database of the route or form uuid.
func u08FindPart(r *web.Request, service *models.Service, uuid string) (*models.ServiceApplication, *models.ServiceDatabase, error) {
	if strings.TrimSpace(uuid) == "" {
		return nil, nil, nil
	}
	application, err := model.Query[models.ServiceApplication]().
		WhereEq("service_id", service.ID).
		WhereEq("uuid", uuid).
		WhereNull("deleted_at").
		First(r)
	if err == nil {
		return &application, nil, nil
	}
	if !db.IsNotFound(err) {
		return nil, nil, fmt.Errorf("load service application %q: %w", uuid, err)
	}
	database, err := model.Query[models.ServiceDatabase]().
		WhereEq("service_id", service.ID).
		WhereEq("uuid", uuid).
		WhereNull("deleted_at").
		First(r)
	if err == nil {
		return nil, &database, nil
	}
	if !db.IsNotFound(err) {
		return nil, nil, fmt.Errorf("load service database %q: %w", uuid, err)
	}

	return nil, nil, nil
}

// u08IsDeployable reports a service without a required variable that has no
// value, as Service::isDeployable does.
func u08IsDeployable(ctx context.Context, serviceID int64) (bool, error) {
	missing, err := model.Query[models.EnvironmentVariable]().
		WhereEq("resourceable_type", models.ServiceMorphName).
		WhereEq("resourceable_id", serviceID).
		WhereEq("is_required", true).
		WhereNull("value").
		Count(ctx)
	if err != nil {
		return false, fmt.Errorf("count the missing variables of service %d: %w", serviceID, err)
	}

	return missing == 0, nil
}

// u08FormatStatus is formatContainerStatus(): "running:healthy" reads
// "Running (healthy)".
func u08FormatStatus(raw string) (string, string) {
	status := strings.TrimSpace(raw)
	if status == "" {
		status = "exited"
	}
	lower := strings.ToLower(status)
	parts := strings.Split(lower, ":")
	excluded := strings.HasSuffix(lower, ":excluded")

	var label string
	switch {
	case excluded && len(parts) == 3:
		label = u08Headline(parts[0]) + " (" + parts[1] + ", excluded)"
	case excluded:
		label = u08Headline(parts[0]) + " (excluded)"
	case len(parts) >= 2 && parts[1] != "":
		label = u08Headline(parts[0]) + " (" + parts[1] + ")"
	default:
		label = u08Headline(parts[0])
	}

	kind := "error"
	switch {
	case strings.Contains(lower, "running") && !strings.Contains(lower, "starting") && !strings.Contains(lower, "restarting"):
		kind = "success"
	case strings.Contains(lower, "starting") || strings.Contains(lower, "restarting") || strings.Contains(lower, "degraded"):
		kind = "warning"
	}

	return label, kind
}

// u08Headline capitalizes one status word.
func u08Headline(value string) string {
	if value == "" {
		return ""
	}
	runes := []rune(value)
	runes[0] = []rune(strings.ToUpper(string(runes[0])))[0]

	return string(runes)
}

func u08PartDisplayName(human *string, name string) string {
	if human != nil && strings.TrimSpace(*human) != "" {
		return *human
	}

	return name
}

func applicationDomain(application *models.ServiceApplication) string {
	domains := application.FQDNs()
	if len(domains) > 0 {
		return domains[0]
	}

	return ""
}

func u08String(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

func u08Int32(value *int32) int32 {
	if value == nil {
		return 0
	}

	return *value
}

func u08StringSlice(value *db.JSON[[]string]) []string {
	if value == nil || value.V == nil {
		return []string{}
	}

	return value.V
}

func u08Documentation(serviceType string) string {
	if strings.TrimSpace(serviceType) == "" {
		return "https://coolify.io/docs/services/introduction"
	}

	return "https://coolify.io/docs/services/" + serviceType
}

func u08PartHref(projectUUID, environmentUUID, serviceUUID, partUUID string) string {
	return u08ServiceHref(projectUUID, environmentUUID, serviceUUID) + "/" + partUUID
}

func u08ServiceHref(projectUUID, environmentUUID, serviceUUID string) string {
	return "/project/" + projectUUID + "/environment/" + environmentUUID + "/service/" + serviceUUID
}

func u08TabHref(projectUUID, environmentUUID, serviceUUID, tab string) string {
	href := u08ServiceHref(projectUUID, environmentUUID, serviceUUID)
	if tab == "" || tab == "general" {
		return href
	}

	return href + "/" + tab
}

func u08ProjectView(project *models.Project) U08Project {
	return U08Project{UUID: project.UUID, Name: project.Name}
}

func u08EnvironmentView(environment *models.Environment) U08Environment {
	return U08Environment{UUID: environment.UUID, Name: environment.Name}
}

func u08FlashToast(r *web.Request, kind, message string) {
	inertia.Flash(r, "toast", map[string]string{"type": kind, "message": message})
}

func u08Invalid(field, message string) *web.Response {
	return web.Invalid(field, message)
}
