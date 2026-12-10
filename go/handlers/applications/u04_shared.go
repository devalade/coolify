package applications

import (
	"fmt"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/domains"
	"app/internal/teamscope"
	"app/models"
	"app/policies"
)

// U04Project and U04Environment are the breadcrumb of the application screens.
type U04Project struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

type U04Environment struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

// U04Application is the header that every application screen shows: the name,
// the status, the domains, and the server that hosts it.
type U04Application struct {
	UUID          string   `json:"uuid"`
	Name          string   `json:"name"`
	Description   string   `json:"description"`
	Status        string   `json:"status"`
	StatusType    string   `json:"statusType"`
	Domains       []string `json:"domains"`
	DomainCount   int      `json:"domainCount"`
	Server        string   `json:"server"`
	GitRepository string   `json:"gitRepository"`
	GitBranch     string   `json:"gitBranch"`
	BuildPack     string   `json:"buildPack"`
}

// U04Screen is what every application screen receives besides its own props.
type U04Screen struct {
	Project     U04Project     `json:"project"`
	Environment U04Environment `json:"environment"`
	Application U04Application `json:"application"`
	CanUpdate   bool           `json:"canUpdate"`
}

// u04Route loads the project, the environment, and the application of the
// route. The U0-06 middleware switched the session to the team of the record
// on a GET request, and a POST keeps that session team.
func u04Route(r *web.Request) (*models.Project, *models.Environment, *models.Application, *web.Response) {
	teamID, ok := teamscope.U006SessionTeamID(r)
	if !ok {
		return nil, nil, nil, web.Redirect("/team/select")
	}

	project, err := model.Query[models.Project]().
		WhereEq("team_id", teamID).
		WhereEq("uuid", r.PathValue("project_uuid")).
		First(r)
	if db.IsNotFound(err) {
		return nil, nil, nil, web.Abort(404)
	}
	if err != nil {
		return nil, nil, nil, web.Fail(fmt.Errorf("load project %q: %w", r.PathValue("project_uuid"), err))
	}

	environment, err := model.Query[models.Environment]().
		WhereEq("project_id", project.ID).
		WhereEq("uuid", r.PathValue("environment_uuid")).
		First(r)
	if db.IsNotFound(err) {
		return nil, nil, nil, web.Abort(404)
	}
	if err != nil {
		return nil, nil, nil, web.Fail(fmt.Errorf("load environment %q: %w", r.PathValue("environment_uuid"), err))
	}

	application, err := model.Query[models.Application]().
		WhereEq("environment_id", environment.ID).
		WhereEq("uuid", r.PathValue("application_uuid")).
		With("settings").
		First(r)
	if db.IsNotFound(err) {
		return nil, nil, nil, web.Abort(404)
	}
	if err != nil {
		return nil, nil, nil, web.Fail(fmt.Errorf("load application %q: %w", r.PathValue("application_uuid"), err))
	}
	if application.Trashed() {
		return nil, nil, nil, web.Abort(404)
	}

	return &project, &environment, &application, nil
}

// u04Screen builds the header of the application screens. The server comes from
// the destination row, which is polymorphic: a Swarm destination points at a
// swarm_dockers row.
func u04Screen(r *web.Request, project *models.Project, environment *models.Environment, application *models.Application) (U04Screen, error) {
	server, _, err := u04Destination(r, application)
	if err != nil {
		return U04Screen{}, err
	}
	canUpdate, err := auth.Allows(r.Context(), u04User(r), policies.UpdateApplication(application))
	if err != nil {
		return U04Screen{}, err
	}
	screen := U04Screen{
		Project:     U04Project{UUID: project.UUID, Name: project.Name},
		Environment: U04Environment{UUID: environment.UUID, Name: environment.Name},
		CanUpdate:   canUpdate,
	}
	screen.Application = u04ApplicationOf(application, server)

	return screen, nil
}

func u04ApplicationOf(application *models.Application, server *models.Server) U04Application {
	status, statusType := u04ApplicationStatus(application)
	domains := application.FQDNs()
	if domains == nil {
		domains = []string{}
	}
	serverName := ""
	if server != nil {
		serverName = server.Name
	}

	return U04Application{
		UUID:          application.UUID,
		Name:          application.Name,
		Description:   u04String(application.Description),
		Status:        status,
		StatusType:    statusType,
		Domains:       domains,
		DomainCount:   len(domains),
		Server:        serverName,
		GitRepository: application.GitRepository,
		GitBranch:     application.GitBranch,
		BuildPack:     string(application.BuildPack),
	}
}

// u04ApplicationStatus is the status badge of the application heading.
func u04ApplicationStatus(application *models.Application) (string, string) {
	status := strings.TrimSpace(application.Status)
	switch {
	case status == "":
		return "Not deployed", "warning"
	case strings.HasPrefix(status, "running"):
		if strings.Contains(status, "unhealthy") {
			return status, "warning"
		}

		return status, "success"
	case strings.Contains(status, "exited"), strings.Contains(status, "degraded"):
		return status, "warning"
	default:
		return status, "error"
	}
}

// u04Destination loads the server of the destination of the application, and
// whether the destination is a Swarm one.
func u04Destination(r *web.Request, application *models.Application) (*models.Server, bool, error) {
	if application.DestinationID == nil {
		return nil, false, nil
	}
	destinationID := *application.DestinationID

	swarm := application.DestinationType != nil && *application.DestinationType == models.SwarmDockerMorphName
	if swarm {
		destination, err := model.Query[models.SwarmDocker]().WhereEq("id", destinationID).With("server").First(r)
		if db.IsNotFound(err) {
			return nil, true, nil
		}
		if err != nil {
			return nil, false, fmt.Errorf("load swarm destination %d: %w", destinationID, err)
		}

		return destination.Server, true, nil
	}

	destination, err := model.Query[models.StandaloneDocker]().WhereEq("id", destinationID).With("server").First(r)
	if db.IsNotFound(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("load destination %d: %w", destinationID, err)
	}

	return destination.Server, false, nil
}

// u04AuthorizeUpdate checks the update ability of the application.
func u04AuthorizeUpdate(r *web.Request, application *models.Application) *web.Response {
	if err := auth.Authorize(r.Context(), policies.UpdateApplication(application)); err != nil {
		return web.Fail(err)
	}

	return nil
}

// u04UpdateSettings writes the settings row of the application. The row of a
// fresh application always exists: every create path writes it.
func u04UpdateSettings(r *web.Request, application *models.Application, values db.Values) error {
	if application.Settings == nil {
		return fmt.Errorf("application %d has no settings row", application.ID)
	}
	if err := model.Update(r, application.Settings, values); err != nil {
		return fmt.Errorf("update the settings of application %d: %w", application.ID, err)
	}

	return nil
}

// u04SiteType is the UI-only aggregate of the two settings: dynamic, static, or
// spa.
func u04SiteType(settings *models.ApplicationSetting) string {
	if settings == nil || !settings.IsStatic {
		return "dynamic"
	}
	if settings.IsSpa {
		return "spa"
	}

	return "static"
}

// u04Domains returns the domain list of the application, without empty entries.
func u04Domains(application *models.Application) []string {
	return domains.ApplicationDomainList(u04String(application.FQDN))
}

func u04FlashToast(r *web.Request, kind, message string) {
	inertia.Flash(r, "toast", map[string]string{"type": kind, "message": message})
}

func u04User(r *web.Request) *models.User {
	return models.CurrentUser(r.Context())
}

func u04String(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

func u04StringPointer(value string) *string {
	return &value
}

// u04Blank trims a form value and returns nil when nothing is left, so an
// emptied optional field clears its column.
func u04Blank(value string) *string {
	trimmed := strings.TrimSpace(value)

	if trimmed == "" {
		return nil
	}

	return &trimmed
}
