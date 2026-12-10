// Package sharedui serves the shared variable pages: the overview, the
// per-scope lists, and the editors of the team, project, environment, and
// server variables. App\Livewire\SharedVariables does the same in the PHP
// application.
package sharedui

import (
	"context"
	"strconv"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/canvas"
	"app/internal/teamscope"
	"app/models"
	"app/policies"
)

// The four owners of shared variables.
const (
	ScopeTeam        = "team"
	ScopeProject     = "project"
	ScopeEnvironment = "environment"
	ScopeServer      = "server"
)

func u23Toast(r *web.Request, kind, message string) {
	inertia.Flash(r, "toast", map[string]string{"type": kind, "message": message})
}

func u23TeamID(r *web.Request) (int64, *web.Response) {
	teamID, ok := teamscope.U006SessionTeamID(r)
	if !ok {
		return 0, web.RedirectRoute("team.select")
	}

	return teamID, nil
}

func u23Authorize(r *web.Request, ability auth.Ability[models.User]) *web.Response {
	if err := auth.Authorize(r, ability); err != nil {
		return web.Fail(err)
	}

	return nil
}

// u23Scope is the owner of the variables that a request works on, with what
// the pages need to link to it.
type u23Scope struct {
	kind   string
	teamID int64
	owner  canvas.SharedVariableOwner

	// column is the shared_environment_variables column that holds the owner.
	column string
	// canView and canUpdate are the policies of the owner.
	view   auth.Ability[models.User]
	update auth.Ability[models.User]

	title    string
	subtitle string
	pageURL  string
	// writeURL is the base of the write routes of the scope.
	writeURL  string
	canvasURL string
	apiPath   string
}

func (s *u23Scope) ownerID() int64 { return s.owner.RowID }

// variables loads the variables of the owner, hiding what PHP hides.
func (s *u23Scope) variables(ctx context.Context) ([]models.SharedEnvironmentVariable, error) {
	query := model.Query[models.SharedEnvironmentVariable]().
		WhereEq("type", s.kind).
		WhereEq("team_id", s.teamID).
		WhereEq(s.column, s.ownerID()).
		OrderBy("key")
	rows, err := query.Get(ctx)
	if err != nil {
		return nil, err
	}

	return rows, nil
}

// u23Resolve loads the owner that the route names. The owner must belong to
// the team of the session: PHP sends a project of another team to the
// dashboard, and the other owners to a 404.
func u23Resolve(r *web.Request, kind string) (*u23Scope, *web.Response) {
	teamID, failure := u23TeamID(r)
	if failure != nil {
		return nil, failure
	}
	scope := &u23Scope{kind: kind, teamID: teamID}

	switch kind {
	case ScopeTeam:
		team, err := model.Find[models.Team](r, teamID)
		if db.IsNotFound(err) {
			return nil, web.Abort(404)
		}
		if err != nil {
			return nil, web.Fail(err)
		}
		scope.owner = canvas.SharedVariableOwner{RowID: team.ID, TeamID: team.ID, Name: "Team"}
		scope.column = "team_id"
		scope.view, scope.update = policies.ViewTeamSharedVariables(&team), policies.UpdateTeam(&team)
		scope.title, scope.subtitle = "Team variables", "Shared by every resource of the team. Reference them with {{team.KEY}}."
		scope.pageURL = "/shared-variables/team"
		scope.canvasURL = "/shared-variables/team/canvas"
		scope.apiPath = "/canvas/api/shared-variables/team/canvas"
	case ScopeProject:
		project, err := model.Query[models.Project]().
			WhereEq("team_id", teamID).WhereEq("uuid", r.PathValue("project_uuid")).First(r)
		if db.IsNotFound(err) {
			return nil, web.RedirectRoute("dashboard")
		}
		if err != nil {
			return nil, web.Fail(err)
		}
		scope.owner = canvas.SharedVariableOwner{RowID: project.ID, TeamID: project.TeamID, Name: project.Name, UUID: project.UUID}
		scope.column = "project_id"
		scope.view, scope.update = policies.ViewProjectSharedVariables(&project), policies.UpdateProject(&project)
		scope.title, scope.subtitle = project.Name, "Shared by every environment of the project. Reference them with {{project.KEY}}."
		scope.pageURL = "/shared-variables/project/" + project.UUID
		scope.canvasURL = scope.pageURL + "/canvas"
		scope.apiPath = "/canvas/api/shared-variables/project/" + project.UUID + "/canvas"
	case ScopeEnvironment:
		project, err := model.Query[models.Project]().
			WhereEq("team_id", teamID).WhereEq("uuid", r.PathValue("project_uuid")).First(r)
		if db.IsNotFound(err) {
			return nil, web.Abort(404)
		}
		if err != nil {
			return nil, web.Fail(err)
		}
		environment, err := model.Query[models.Environment]().
			WhereEq("project_id", project.ID).WhereEq("uuid", r.PathValue("environment_uuid")).First(r)
		if db.IsNotFound(err) {
			return nil, web.Abort(404)
		}
		if err != nil {
			return nil, web.Fail(err)
		}
		scope.owner = canvas.SharedVariableOwner{
			RowID: environment.ID, TeamID: project.TeamID, Name: environment.Name, UUID: environment.UUID,
			ProjectName: project.Name, ProjectUUID: project.UUID,
		}
		scope.column = "environment_id"
		scope.view, scope.update = policies.ViewEnvironmentSharedVariables(&environment), policies.UpdateEnvironment(&environment)
		scope.title = project.Name + " / " + environment.Name
		scope.subtitle = "Shared by every resource of the environment. Reference them with {{environment.KEY}}."
		scope.pageURL = "/shared-variables/environments/project/" + project.UUID + "/environment/" + environment.UUID
		scope.canvasURL = scope.pageURL + "/canvas"
		scope.apiPath = "/canvas/api/shared-variables/environment/" + environment.UUID + "/canvas"
	case ScopeServer:
		server, err := model.Query[models.Server]().
			WhereEq("team_id", teamID).WhereEq("uuid", r.PathValue("server_uuid")).First(r)
		if db.IsNotFound(err) {
			return nil, web.Abort(404)
		}
		if err != nil {
			return nil, web.Fail(err)
		}
		scope.owner = canvas.SharedVariableOwner{RowID: server.ID, TeamID: server.TeamID, Name: server.Name, UUID: server.UUID}
		scope.column = "server_id"
		scope.view, scope.update = policies.ViewServerSharedVariables(&server), policies.UpdateServer(&server)
		scope.title, scope.subtitle = server.Name, "Shared by every resource that runs on the server. Reference them with {{server.KEY}}."
		scope.pageURL = "/shared-variables/server/" + server.UUID
		scope.canvasURL = scope.pageURL + "/canvas"
		scope.apiPath = "/canvas/api/shared-variables/server/" + server.UUID + "/canvas"
	default:
		return nil, web.Abort(404)
	}
	scope.writeURL = scope.pageURL + "/variables"

	if failure := u23Authorize(r, scope.view); failure != nil {
		return nil, failure
	}

	return scope, nil
}

func u23ID(id int64) string { return strconv.FormatInt(id, 10) }
