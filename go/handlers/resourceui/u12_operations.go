package resourceui

// U-12: the resource operations screen, ported from
// App\Livewire\Project\Shared\ResourceOperations. Clone copies the resource to
// a server and an environment; move changes its environment. Moving to another
// server is not offered: the PHP screen shows it in development only and no
// Go job runs it.

import (
	"fmt"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/handlers/applications"
	"app/handlers/databases"
	"app/handlers/services"
	"app/models"
	"app/policies"
)

type u12CloneTarget struct {
	NetworkUUID string `json:"networkUuid"`
	Name        string `json:"name"`
	Network     string `json:"network"`
	ServerName  string `json:"serverName"`
}

type u12EnvironmentChoice struct {
	UUID        string `json:"uuid"`
	Name        string `json:"name"`
	ProjectName string `json:"projectName"`
	Current     bool   `json:"current"`
}

type u12OperationsProps struct {
	Name         string                 `json:"name"`
	Label        string                 `json:"label"`
	Targets      []u12CloneTarget       `json:"targets"`
	Environments []u12EnvironmentChoice `json:"environments"`
	CanClone     bool                   `json:"canClone"`
	CanMove      bool                   `json:"canMove"`
}

// u12Environments lists the environments of the team projects.
func u12Environments(r *web.Request, page *u12Page) ([]models.Environment, error) {
	environments, err := model.Query[models.Environment]().
		WhereIn("project_id", model.Query[models.Project]().WhereEq("team_id", page.TeamID).Select("id")).
		With("project").
		OrderBy("name").
		Get(r)
	if err != nil {
		return nil, fmt.Errorf("list the environments of team %d: %w", page.TeamID, err)
	}

	return environments, nil
}

func u12CreateAbility(resource *u12Resource, environment *models.Environment) auth.Ability[models.User] {
	switch resource.Kind {
	case kindApplication:
		return policies.CreateApplicationInEnvironment(environment)
	case kindService:
		return policies.CreateServiceInEnvironment(environment)
	}

	return policies.CreateDatabaseInEnvironment(environment)
}

// U12Operations answers GET of the resource operations screen.
func U12Operations(r *web.Request) *web.Response {
	return u12Show(r, u12AnyKind, func(r *web.Request, page *u12Page) (string, inertia.Props, *web.Response) {
		props := u12OperationsProps{
			Name:         page.Resource.Name,
			Label:        u12ResourceLabel(page.Resource),
			Targets:      []u12CloneTarget{},
			Environments: []u12EnvironmentChoice{},
		}
		allowed, err := auth.Allows(r.Context(), page.User, page.Resource.canUpdate)
		if err != nil {
			return "", nil, web.Fail(err)
		}
		props.CanClone, props.CanMove = allowed, allowed

		servers, err := model.Query[models.Server]().WhereEq("team_id", page.TeamID).With("settings", "standalone_dockers").OrderBy("name").Get(r)
		if err != nil {
			return "", nil, web.Fail(fmt.Errorf("list the servers of team %d: %w", page.TeamID, err))
		}
		for index := range servers {
			server := &servers[index]
			if !u12UsableServer(r, server) {
				continue
			}
			for _, network := range server.StandaloneDockers {
				props.Targets = append(props.Targets, u12CloneTarget{
					NetworkUUID: network.UUID, Name: network.Name, Network: network.Network, ServerName: server.Name,
				})
			}
		}
		environments, err := u12Environments(r, page)
		if err != nil {
			return "", nil, web.Fail(err)
		}
		for index := range environments {
			environment := &environments[index]
			projectName := ""
			if environment.Project != nil {
				projectName = environment.Project.Name
			}
			props.Environments = append(props.Environments, u12EnvironmentChoice{
				UUID: environment.UUID, Name: environment.Name, ProjectName: projectName,
				Current: environment.ID == page.Environment.ID,
			})
		}

		return "Project/Shared/Resource/Operations", inertia.Props{"operations": props}, nil
	})
}

func u12TargetEnvironment(r *web.Request, page *u12Page, uuid string) (*models.Environment, *web.Response) {
	if uuid == "" || uuid == page.Environment.UUID {
		return page.Environment, nil
	}
	environment, err := model.Query[models.Environment]().
		WhereEq("uuid", uuid).
		WhereIn("project_id", model.Query[models.Project]().WhereEq("team_id", page.TeamID).Select("id")).
		With("project").
		First(r)
	if db.IsNotFound(err) {
		return nil, web.Invalid("environment_uuid", "The selected environment was not found.")
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("load environment %q: %w", uuid, err))
	}

	return &environment, nil
}

// U12OperationsClone answers the clone form.
func U12OperationsClone(r *web.Request) *web.Response {
	page, failure := u12Write(r, u12AnyKind)
	if failure != nil {
		return failure
	}
	var form struct {
		Destination  string `json:"destination_uuid"`
		Environment  string `json:"environment_uuid"`
		Name         string `json:"name"`
		CloneVolumes bool   `json:"clone_volumes"`
	}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	environment, failure := u12TargetEnvironment(r, page, form.Environment)
	if failure != nil {
		return failure
	}
	if failure := u12Authorize(r, page, u12CreateAbility(page.Resource, environment)); failure != nil {
		return failure
	}
	destination, server, err := u12TeamDestination(r, page.TeamID, form.Destination)
	if err != nil {
		return web.Fail(err)
	}
	if destination == nil {
		return web.Invalid("destination_uuid", "The selected destination was not found.")
	}
	if failure := u12Authorize(r, page, policies.PlaceResource(server)); failure != nil {
		return failure
	}
	name := strings.TrimSpace(form.Name)

	var cloneUUID string
	switch page.Resource.Kind {
	case kindApplication:
		clone, err := applications.U12Clone(r, page.Resource.Application, destination, server, name, form.CloneVolumes)
		if err != nil {
			return web.Fail(fmt.Errorf("clone application %s: %w", page.Resource.UUID, err))
		}
		cloneUUID = clone.UUID
	case kindService:
		clone, err := services.U12Clone(r, page.Resource.Service, destination, server, name, form.CloneVolumes)
		if err != nil {
			return web.Fail(fmt.Errorf("clone service %s: %w", page.Resource.UUID, err))
		}
		cloneUUID = clone.UUID
	default:
		uuid, problem, err := databases.U12Clone(r, page.Resource.UUID, page.TeamID, destination.UUID, name, form.CloneVolumes)
		if err != nil {
			return web.Fail(fmt.Errorf("clone database %s: %w", page.Resource.UUID, err))
		}
		if problem != "" {
			return web.Invalid("destination_uuid", problem)
		}
		cloneUUID = uuid
	}

	if environment.ID != page.Environment.ID {
		if _, err := db.Table(page.Resource.Table).WhereEq("uuid", cloneUUID).Update(r.Context(), db.Values{
			"environment_id": environment.ID,
			"updated_at":     date.Now(r.Context()),
		}); err != nil {
			return web.Fail(fmt.Errorf("place clone %s in environment %s: %w", cloneUUID, environment.UUID, err))
		}
	}
	projectUUID := page.Project.UUID
	if environment.Project != nil {
		projectUUID = environment.Project.UUID
	}
	u12Audit(r, page, "ui."+page.Resource.Kind+".cloned", map[string]any{"clone_uuid": cloneUUID, "environment_uuid": environment.UUID})
	u12Toast(r, "success", "Cloned.")

	return web.Redirect(fmt.Sprintf("/project/%s/environment/%s/%s/%s", projectUUID, environment.UUID, page.Resource.Kind, cloneUUID))
}

// U12OperationsMove answers the move form: the resource keeps its server and
// data and changes its environment.
func U12OperationsMove(r *web.Request) *web.Response {
	page, failure := u12Write(r, u12AnyKind)
	if failure != nil {
		return failure
	}
	var form struct {
		Environment string `json:"environment_uuid"`
	}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	if form.Environment == "" {
		return web.Invalid("environment_uuid", "The environment uuid field is required.")
	}
	environment, failure := u12TargetEnvironment(r, page, form.Environment)
	if failure != nil {
		return failure
	}
	if environment.ID == page.Environment.ID {
		return web.Invalid("environment_uuid", "The resource is already in this environment.")
	}
	if failure := u12Authorize(r, page, policies.UpdateEnvironment(environment)); failure != nil {
		return failure
	}
	if _, err := db.Table(page.Resource.Table).WhereEq("id", page.Resource.ID).Update(r.Context(), db.Values{
		"environment_id": environment.ID,
		"updated_at":     date.Now(r.Context()),
	}); err != nil {
		return web.Fail(fmt.Errorf("move %s %s to environment %s: %w", page.Resource.Type, page.Resource.UUID, environment.UUID, err))
	}
	projectUUID := page.Project.UUID
	if environment.Project != nil {
		projectUUID = environment.Project.UUID
	}
	u12Audit(r, page, "ui."+page.Resource.Kind+".moved", map[string]any{"environment_uuid": environment.UUID})
	u12Toast(r, "success", "Moved to "+environment.Name+".")

	return web.Redirect(fmt.Sprintf("/project/%s/environment/%s/%s/%s/resource-operations", projectUUID, environment.UUID, page.Resource.Kind, page.Resource.UUID))
}
