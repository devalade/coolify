// Package resourceui serves the shared resource screens of task U-12 for an
// application, a service, and a standalone database: the servers, scheduled
// tasks, webhooks, health check, resource limits, resource operations, tags,
// and danger zone pages. It ports App\Livewire\Project\Shared\Destination,
// ScheduledTask\*, Webhooks, HealthChecks, ResourceLimits, ResourceOperations,
// Tags, and Danger onto Inertia pages that render inside the frame of the
// resource, so the page keeps the sidebar of its application, service, or
// database.
package resourceui

import (
	"context"
	"fmt"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/handlers/applications"
	"app/handlers/serviceui"
	"app/internal/teamscope"
	"app/models"
	"app/policies"
)

// Resource kinds of the three route families.
const (
	kindApplication = "application"
	kindService     = "service"
	kindDatabase    = "database"
)

// U12Project is the project of the page breadcrumb.
type U12Project struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

// U12Environment is the environment of the page breadcrumb.
type U12Environment struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

// u12ResourceView is the heading of a database frame and the facts that every
// page reads about its resource.
type u12ResourceView struct {
	UUID       string `json:"uuid"`
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	Type       string `json:"type"`
	TypeLabel  string `json:"typeLabel"`
	Status     string `json:"status"`
	StatusType string `json:"statusType"`
	ServerName string `json:"serverName"`
	BuildPack  string `json:"buildPack"`
	IsCompose  bool   `json:"isCompose"`
}

// u12Frame is the part of every page that picks and fills the frame of the
// resource.
type u12Frame struct {
	Kind        string                  `json:"kind"`
	Base        string                  `json:"base"`
	Project     U12Project              `json:"project"`
	Environment U12Environment          `json:"environment"`
	Resource    u12ResourceView         `json:"resource"`
	Screen      *applications.U04Screen `json:"screen,omitempty"`
	Service     *serviceui.U08Service   `json:"service,omitempty"`
	CanUpdate   bool                    `json:"canUpdate"`
	CanDelete   bool                    `json:"canDelete"`
	CanDeploy   bool                    `json:"canDeploy"`
}

// u12Resource is a resource of the three route kinds with the facts the
// screens read.
type u12Resource struct {
	Kind          string
	Type          string
	Morph         string
	Table         string
	Label         string
	ID            int64
	UUID          string
	Name          string
	Status        string
	EnvironmentID int64
	BuildPack     string

	Application *models.Application
	Service     *models.Service
	Database    models.Resource

	canView   auth.Ability[models.User]
	canUpdate auth.Ability[models.User]
	canDelete auth.Ability[models.User]
	canDeploy auth.Ability[models.User]
}

// u12Page is the resolved record of a route.
type u12Page struct {
	User        *models.User
	TeamID      int64
	Project     *models.Project
	Environment *models.Environment
	Resource    *u12Resource
}

// u12Load resolves the project, environment, and resource of the route inside
// the session team. A record of another team, or a soft-deleted one, is a 404.
func u12Load(r *web.Request) (*u12Page, *web.Response) {
	return u12LoadScoped(r, false)
}

// u12LoadScoped is u12Load; with anyTeam the project may belong to any team of
// the user, as ResourceScans::find does for the image scan screens, and the
// page carries the team of the project.
func u12LoadScoped(r *web.Request, anyTeam bool) (*u12Page, *web.Response) {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return nil, web.RedirectRoute("login")
	}
	projects := model.Query[models.Project]().WhereEq("uuid", r.PathValue("project_uuid"))
	if anyTeam {
		teamIDs, err := db.Table("team_user").WhereEq("user_id", user.ID).Pluck[int64](r, "team_id")
		if err != nil {
			return nil, web.Fail(fmt.Errorf("load the teams of user %d: %w", user.ID, err))
		}
		if len(teamIDs) == 0 {
			return nil, web.Abort(404)
		}
		projects = projects.WhereIn("team_id", teamIDs)
	} else {
		teamID, ok := teamscope.U006SessionTeamID(r)
		if !ok {
			return nil, web.Redirect("/team/select")
		}
		projects = projects.WhereEq("team_id", teamID)
	}

	project, err := projects.First(r)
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

	resource, failure := u12LoadResource(r, environment.ID)
	if failure != nil {
		return nil, failure
	}

	return &u12Page{User: user, TeamID: project.TeamID, Project: &project, Environment: &environment, Resource: resource}, nil
}

func u12LoadResource(r *web.Request, environmentID int64) (*u12Resource, *web.Response) {
	switch {
	case r.PathValue("application_uuid") != "":
		return u12LoadApplication(r, environmentID)
	case r.PathValue("service_uuid") != "":
		return u12LoadService(r, environmentID)
	case r.PathValue("database_uuid") != "":
		return u12LoadDatabase(r, environmentID)
	}

	return nil, web.Abort(404)
}

func u12LoadApplication(r *web.Request, environmentID int64) (*u12Resource, *web.Response) {
	application, err := model.Query[models.Application]().
		WhereEq("environment_id", environmentID).
		WhereEq("uuid", r.PathValue("application_uuid")).
		With("settings").
		First(r)
	if db.IsNotFound(err) {
		return nil, web.Abort(404)
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("load application %q: %w", r.PathValue("application_uuid"), err))
	}
	if application.Trashed() {
		return nil, web.Abort(404)
	}

	return &u12Resource{
		Kind:          kindApplication,
		Type:          application.Type(),
		Morph:         models.ApplicationMorphName,
		Table:         "applications",
		Label:         "Application",
		ID:            application.ID,
		UUID:          application.UUID,
		Name:          application.Name,
		Status:        application.Status,
		EnvironmentID: environmentID,
		BuildPack:     string(application.BuildPack),
		Application:   &application,
		canView:       policies.ViewApplication(&application),
		canUpdate:     policies.UpdateApplication(&application),
		canDelete:     policies.DeleteApplication(&application),
		canDeploy:     policies.DeployApplication(&application),
	}, nil
}

func u12LoadService(r *web.Request, environmentID int64) (*u12Resource, *web.Response) {
	service, err := model.Query[models.Service]().
		WhereEq("environment_id", environmentID).
		WhereEq("uuid", r.PathValue("service_uuid")).
		First(r)
	if db.IsNotFound(err) {
		return nil, web.Abort(404)
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("load service %q: %w", r.PathValue("service_uuid"), err))
	}
	if service.Trashed() {
		return nil, web.Abort(404)
	}

	return &u12Resource{
		Kind:          kindService,
		Type:          service.Type(),
		Morph:         models.ServiceMorphName,
		Table:         "services",
		Label:         "Service",
		ID:            service.ID,
		UUID:          service.UUID,
		Name:          service.Name,
		EnvironmentID: environmentID,
		Service:       &service,
		canView:       policies.ViewService(&service),
		canUpdate:     policies.UpdateService(&service),
		canDelete:     policies.DeleteService(&service),
		canDeploy:     policies.DeployService(&service),
	}, nil
}

// u12FindDatabase reads one standalone database model of an environment.
func u12FindDatabase[T any, P interface {
	*T
	models.Resource
}](ctx context.Context, environmentID int64, uuid string) (models.Resource, error) {
	row, err := model.Query[T]().WhereEq("environment_id", environmentID).WhereEq("uuid", uuid).First(ctx)
	if err != nil {
		return nil, err
	}

	return P(&row), nil
}

// u12DatabaseLoaders are the standalone tables, in the order of
// queryDatabaseByUuidWithinTeam.
var u12DatabaseLoaders = []func(context.Context, int64, string) (models.Resource, error){
	u12FindDatabase[models.StandalonePostgresql],
	u12FindDatabase[models.StandaloneRedis],
	u12FindDatabase[models.StandaloneMongodb],
	u12FindDatabase[models.StandaloneMysql],
	u12FindDatabase[models.StandaloneMariadb],
	u12FindDatabase[models.StandaloneKeydb],
	u12FindDatabase[models.StandaloneDragonfly],
	u12FindDatabase[models.StandaloneClickhouse],
	u12FindDatabase[models.StandaloneSqlite],
}

var u12DatabaseLabels = map[string]string{
	"standalone-postgresql": "PostgreSQL",
	"standalone-mysql":      "MySQL",
	"standalone-mariadb":    "MariaDB",
	"standalone-mongodb":    "MongoDB",
	"standalone-redis":      "Redis",
	"standalone-keydb":      "KeyDB",
	"standalone-dragonfly":  "DragonFly",
	"standalone-clickhouse": "ClickHouse",
	"standalone-sqlite":     "SQLite",
}

func u12LoadDatabase(r *web.Request, environmentID int64) (*u12Resource, *web.Response) {
	uuid := r.PathValue("database_uuid")
	for _, load := range u12DatabaseLoaders {
		resource, err := load(r, environmentID, uuid)
		if db.IsNotFound(err) {
			continue
		}
		if err != nil {
			return nil, web.Fail(fmt.Errorf("load database %q: %w", uuid, err))
		}
		if resource.Trashed() {
			return nil, web.Abort(404)
		}
		table, ok := models.M16MorphTable(resource.MorphName())
		if !ok {
			return nil, web.Fail(fmt.Errorf("database %q has the unknown morph %q", uuid, resource.MorphName()))
		}
		label := u12DatabaseLabels[resource.Type()]
		if label == "" {
			label = "Database"
		}

		return &u12Resource{
			Kind:          kindDatabase,
			Type:          resource.Type(),
			Morph:         resource.MorphName(),
			Table:         table,
			Label:         label,
			ID:            resource.ResourceKey(),
			UUID:          resource.ResourceUUID(),
			Name:          resource.ResourceName(),
			Status:        resource.ResourceStatus(),
			EnvironmentID: environmentID,
			Database:      resource,
			canView:       policies.ViewDatabase(resource),
			canUpdate:     policies.UpdateDatabase(resource),
			canDelete:     policies.DeleteDatabase(resource),
			canDeploy:     policies.DeployDatabase(resource),
		}, nil
	}

	return nil, web.Abort(404)
}

// u12Destination is the destination columns of a resource row.
type u12Destination struct {
	Type *string `db:"destination_type"`
	ID   *int64  `db:"destination_id"`
}

// u12ServerOf loads the server that hosts the resource through its destination
// row, or nil when it has none.
func u12ServerOf(ctx context.Context, resource *u12Resource) (*models.Server, *models.StandaloneDocker, error) {
	destination, err := db.Table(resource.Table).WhereEq("id", resource.ID).First[u12Destination](ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("load the destination of %s %d: %w", resource.Type, resource.ID, err)
	}
	if destination.ID == nil || destination.Type == nil {
		return nil, nil, nil
	}

	var serverID int64
	var docker *models.StandaloneDocker
	switch *destination.Type {
	case models.StandaloneDockerMorphName:
		row, err := model.Find[models.StandaloneDocker](ctx, *destination.ID)
		if db.IsNotFound(err) {
			return nil, nil, nil
		}
		if err != nil {
			return nil, nil, fmt.Errorf("load destination %d: %w", *destination.ID, err)
		}
		serverID = row.ServerID
		docker = &row
	case models.SwarmDockerMorphName:
		row, err := model.Find[models.SwarmDocker](ctx, *destination.ID)
		if db.IsNotFound(err) {
			return nil, nil, nil
		}
		if err != nil {
			return nil, nil, fmt.Errorf("load destination %d: %w", *destination.ID, err)
		}
		serverID = row.ServerID
	default:
		return nil, nil, nil
	}

	server, err := model.Query[models.Server]().With("settings").Find(ctx, serverID)
	if db.IsNotFound(err) {
		return nil, docker, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("load server %d: %w", serverID, err)
	}

	return &server, docker, nil
}

// u12StatusType colors a status string.
func u12StatusType(status string) string {
	switch {
	case strings.HasPrefix(status, "running"):
		if strings.Contains(status, "unhealthy") {
			return "warning"
		}

		return "success"
	case strings.HasPrefix(status, "exited"), strings.Contains(status, "error"):
		return "error"
	}

	return "warning"
}

// u12StatusLabel is the text of a status: the part before the colon.
func u12StatusLabel(status string) string {
	status = strings.TrimSpace(status)
	if status == "" {
		return "Unknown"
	}
	label, _, _ := strings.Cut(status, ":")
	label = strings.ReplaceAll(label, "_", " ")

	return strings.ToUpper(label[:1]) + label[1:]
}

// u12Base is the base path of the resource.
func u12Base(page *u12Page) string {
	return fmt.Sprintf("/project/%s/environment/%s/%s/%s",
		page.Project.UUID, page.Environment.UUID, page.Resource.Kind, page.Resource.UUID)
}

// u12BuildFrame builds the frame props of the resource shells.
func u12BuildFrame(r *web.Request, page *u12Page) (u12Frame, error) {
	resource := page.Resource
	canUpdate, err := auth.Allows(r.Context(), page.User, resource.canUpdate)
	if err != nil {
		return u12Frame{}, err
	}
	canDelete, err := auth.Allows(r.Context(), page.User, resource.canDelete)
	if err != nil {
		return u12Frame{}, err
	}
	canDeploy, err := auth.Allows(r.Context(), page.User, resource.canDeploy)
	if err != nil {
		return u12Frame{}, err
	}

	frame := u12Frame{
		Kind:        resource.Kind,
		Base:        u12Base(page),
		Project:     U12Project{UUID: page.Project.UUID, Name: page.Project.Name},
		Environment: U12Environment{UUID: page.Environment.UUID, Name: page.Environment.Name},
		CanUpdate:   canUpdate,
		CanDelete:   canDelete,
		CanDeploy:   canDeploy,
		Resource: u12ResourceView{
			UUID:       resource.UUID,
			Name:       resource.Name,
			Kind:       resource.Kind,
			Type:       resource.Type,
			TypeLabel:  resource.Label,
			Status:     resource.Status,
			StatusType: u12StatusType(resource.Status),
			BuildPack:  resource.BuildPack,
			IsCompose:  resource.BuildPack == string(models.BuildPackDockerCompose),
		},
	}

	switch resource.Kind {
	case kindApplication:
		screen, err := applications.U12Screen(r, page.Project, page.Environment, resource.Application)
		if err != nil {
			return u12Frame{}, err
		}
		frame.Screen = &screen
		frame.Resource.ServerName = screen.Application.Server
		frame.Resource.Status = screen.Application.Status
		frame.Resource.StatusType = screen.Application.StatusType
	case kindService:
		view, err := serviceui.U12ServiceView(r, page.User, page.Project, page.Environment, resource.Service)
		if err != nil {
			return u12Frame{}, err
		}
		frame.Service = &view
		frame.Resource.ServerName = view.ServerName
		frame.Resource.Status = view.StatusLabel
		frame.Resource.StatusType = view.StatusType
	default:
		server, _, err := u12ServerOf(r.Context(), resource)
		if err != nil {
			return u12Frame{}, err
		}
		if server != nil {
			frame.Resource.ServerName = server.Name
		}
	}

	return frame, nil
}

// u12Authorize answers 404 for a user who may not view the resource, as the
// Livewire mount does.
func u12Authorize(r *web.Request, page *u12Page, ability auth.Ability[models.User]) *web.Response {
	if err := auth.Authorize(r.Context(), ability); err != nil {
		return web.Fail(err)
	}

	return nil
}

// u12Render renders one section page with the frame of the resource.
func u12Render(r *web.Request, page *u12Page, component string, props inertia.Props) *web.Response {
	frame, err := u12BuildFrame(r, page)
	if err != nil {
		return web.Fail(err)
	}
	props["frame"] = frame

	return inertia.Render(component, props)
}

// u12Show loads the page, authorizes the view, and renders the section.
func u12Show(r *web.Request, supports func(*u12Resource) bool, build func(*web.Request, *u12Page) (string, inertia.Props, *web.Response)) *web.Response {
	return u12ShowScoped(r, false, supports, build)
}

func u12ShowScoped(r *web.Request, anyTeam bool, supports func(*u12Resource) bool, build func(*web.Request, *u12Page) (string, inertia.Props, *web.Response)) *web.Response {
	page, failure := u12LoadScoped(r, anyTeam)
	if failure != nil {
		return failure
	}
	if supports != nil && !supports(page.Resource) {
		return web.Abort(404)
	}
	if failure := u12Authorize(r, page, page.Resource.canView); failure != nil {
		return failure
	}
	component, props, failure := build(r, page)
	if failure != nil {
		return failure
	}

	return u12Render(r, page, component, props)
}

// u12Write loads the page and authorizes the update ability for a write.
func u12Write(r *web.Request, supports func(*u12Resource) bool) (*u12Page, *web.Response) {
	return u12WriteScoped(r, false, supports)
}

func u12WriteScoped(r *web.Request, anyTeam bool, supports func(*u12Resource) bool) (*u12Page, *web.Response) {
	page, failure := u12LoadScoped(r, anyTeam)
	if failure != nil {
		return nil, failure
	}
	if supports != nil && !supports(page.Resource) {
		return nil, web.Abort(404)
	}
	if failure := u12Authorize(r, page, page.Resource.canUpdate); failure != nil {
		return nil, failure
	}

	return page, nil
}

func u12Toast(r *web.Request, kind, message string) {
	inertia.Flash(r, "toast", map[string]string{"type": kind, "message": message})
}

// u12Back redirects to a section of the resource.
func u12Back(page *u12Page, section string) *web.Response {
	return web.Redirect(u12Base(page) + "/" + section)
}

func u12String(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

// u12AnyKind lets a section page serve every kind.
func u12AnyKind(*u12Resource) bool { return true }

func u12OnlyApplication(resource *u12Resource) bool { return resource.Kind == kindApplication }

func u12ApplicationOrService(resource *u12Resource) bool {
	return resource.Kind == kindApplication || resource.Kind == kindService
}

func u12ApplicationOrDatabase(resource *u12Resource) bool {
	return resource.Kind == kindApplication || resource.Kind == kindDatabase
}

// u12CanUpdate reports whether the user may update the resource.
func u12CanUpdate(r *web.Request, page *u12Page) (bool, error) {
	return auth.Allows(r.Context(), page.User, page.Resource.canUpdate)
}
