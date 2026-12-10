package sharedui

import (
	"fmt"
	"strings"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/canvas"
	"app/internal/envvars"
	"app/models"
	"app/policies"
)

// Overview answers GET /shared-variables.
func Overview(r *web.Request) *web.Response {
	teamID, failure := u23TeamID(r)
	if failure != nil {
		return failure
	}
	overview, err := canvas.A20New(r).U23Overview(teamID)
	if err != nil {
		return web.Fail(err)
	}

	return inertia.Render("SharedVariables/Overview", inertia.Props{"overview": overview})
}

type u23ListItem struct {
	UUID        string `json:"uuid"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Href        string `json:"href"`
}

type u23ListGroup struct {
	Name  string        `json:"name"`
	Items []u23ListItem `json:"items"`
}

func u23Describe(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

// Projects answers GET /shared-variables/projects: the projects whose
// variables the user may view.
func Projects(r *web.Request) *web.Response {
	teamID, failure := u23TeamID(r)
	if failure != nil {
		return failure
	}
	projects, err := models.ProjectsOfTeam(teamID).Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("list the projects of team %d: %w", teamID, err))
	}
	items := []u23ListItem{}
	for index := range projects {
		project := &projects[index]
		allowed, err := auth.Can(r, policies.ViewProjectSharedVariables(project))
		if err != nil {
			return web.Fail(err)
		}
		if allowed {
			items = append(items, u23ListItem{UUID: project.UUID, Name: project.Name, Description: u23Describe(project.Description), Href: "/shared-variables/project/" + project.UUID})
		}
	}

	return inertia.Render("SharedVariables/List", inertia.Props{"kind": "project", "groups": []u23ListGroup{{Name: "", Items: items}}})
}

// Environments answers GET /shared-variables/environments: the environments
// whose variables the user may view, grouped by project.
func Environments(r *web.Request) *web.Response {
	teamID, failure := u23TeamID(r)
	if failure != nil {
		return failure
	}
	projects, err := models.ProjectsOfTeam(teamID).Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("list the projects of team %d: %w", teamID, err))
	}
	groups := []u23ListGroup{}
	for index := range projects {
		project := &projects[index]
		environments, err := model.Query[models.Environment]().WhereEq("project_id", project.ID).OrderBy("name").Get(r)
		if err != nil {
			return web.Fail(fmt.Errorf("list the environments of project %d: %w", project.ID, err))
		}
		group := u23ListGroup{Name: project.Name, Items: []u23ListItem{}}
		for position := range environments {
			environment := &environments[position]
			allowed, err := auth.Can(r, policies.ViewEnvironmentSharedVariables(environment))
			if err != nil {
				return web.Fail(err)
			}
			if allowed {
				group.Items = append(group.Items, u23ListItem{
					UUID: environment.UUID, Name: environment.Name, Description: u23Describe(environment.Description),
					Href: "/shared-variables/environments/project/" + project.UUID + "/environment/" + environment.UUID,
				})
			}
		}
		if len(group.Items) > 0 {
			groups = append(groups, group)
		}
	}

	return inertia.Render("SharedVariables/List", inertia.Props{"kind": "environment", "groups": groups})
}

// Servers answers GET /shared-variables/servers.
func Servers(r *web.Request) *web.Response {
	teamID, failure := u23TeamID(r)
	if failure != nil {
		return failure
	}
	servers, err := model.Query[models.Server]().Scope(models.ServersOwnedByTeam(teamID)).Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("list the servers of team %d: %w", teamID, err))
	}
	items := []u23ListItem{}
	for index := range servers {
		server := &servers[index]
		items = append(items, u23ListItem{UUID: server.UUID, Name: server.Name, Description: u23Describe(server.Description), Href: "/shared-variables/server/" + server.UUID})
	}

	return inertia.Render("SharedVariables/List", inertia.Props{"kind": "server", "groups": []u23ListGroup{{Name: "", Items: items}}})
}

// U23Variable is a shared variable as the editor shows it. A locked value, or
// one that the user may not read, is never sent: the page only learns that it
// is hidden.
type U23Variable struct {
	ID          int64     `json:"id"`
	Key         string    `json:"key"`
	Value       string    `json:"value"`
	ValueHidden bool      `json:"valueHidden"`
	IsShownOnce bool      `json:"isShownOnce"`
	IsMultiline bool      `json:"isMultiline"`
	IsLiteral   bool      `json:"isLiteral"`
	Comment     string    `json:"comment"`
	CanUpdate   bool      `json:"canUpdate"`
	CanDelete   bool      `json:"canDelete"`
	CreatedAt   time.Time `json:"createdAt"`
}

type u23BuiltIn struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

func u23View(r *web.Request, variable *models.SharedEnvironmentVariable) (U23Variable, bool, error) {
	canViewValue, err := auth.Can(r, policies.ViewSharedEnvironmentVariableSensitive(variable))
	if err != nil {
		return U23Variable{}, false, err
	}
	canUpdate, err := auth.Can(r, policies.UpdateSharedEnvironmentVariable(variable))
	if err != nil {
		return U23Variable{}, false, err
	}
	canDelete, err := auth.Can(r, policies.DeleteSharedEnvironmentVariable(variable))
	if err != nil {
		return U23Variable{}, false, err
	}
	view := U23Variable{
		ID: variable.ID, Key: variable.Key, IsShownOnce: variable.IsShownOnce, IsMultiline: variable.IsMultiline,
		IsLiteral: variable.IsLiteral, CanUpdate: canUpdate, CanDelete: canDelete,
	}
	if variable.Comment != nil {
		view.Comment = *variable.Comment
	}
	if variable.CreatedAt != nil {
		view.CreatedAt = *variable.CreatedAt
	}
	if variable.IsShownOnce || !canViewValue {
		view.ValueHidden = true
	} else {
		view.Value = variable.Value.Value
	}

	return view, canViewValue, nil
}

// u23DevViewLine is formatEnvVariableForDevView.
func u23DevViewLine(variable *models.SharedEnvironmentVariable, canViewValue bool) string {
	if !canViewValue {
		return variable.Key + "=(Hidden, only admins can view)"
	}
	if variable.IsShownOnce {
		return variable.Key + "=(Locked Secret, delete and add again to change)"
	}
	if variable.IsMultiline {
		return variable.Key + "=(Multiline environment variable, edit in normal view)"
	}
	value, ok := envvars.FormatValue(variable.Value.Value)
	if !ok {
		return variable.Key + "=(Value cannot be shown in this view, edit in normal view)"
	}
	line := variable.Key + "=" + value
	if variable.IsLiteral {
		return "# coolify: literal\n" + line
	}

	return line
}

func u23IsBuiltIn(scope *u23Scope, key string) bool {
	return scope.kind == ScopeServer && (key == canvas.BuiltInServerKeys[0] || key == canvas.BuiltInServerKeys[1])
}

func u23Editor(r *web.Request, kind string) *web.Response {
	scope, failure := u23Resolve(r, kind)
	if failure != nil {
		return failure
	}
	canUpdate, err := auth.Can(r, scope.update)
	if err != nil {
		return web.Fail(err)
	}
	rows, err := scope.variables(r)
	if err != nil {
		return web.Fail(fmt.Errorf("list the %s variables: %w", kind, err))
	}

	variables := []U23Variable{}
	lines := []string{}
	builtIn := []u23BuiltIn{}
	for index := range rows {
		variable := &rows[index]
		if u23IsBuiltIn(scope, variable.Key) {
			builtIn = append(builtIn, u23BuiltIn{Key: variable.Key, Value: variable.Value.Value})

			continue
		}
		view, canViewValue, err := u23View(r, variable)
		if err != nil {
			return web.Fail(err)
		}
		variables = append(variables, view)
		lines = append(lines, u23DevViewLine(variable, canViewValue))
	}

	return inertia.Render("SharedVariables/Editor", inertia.Props{
		"scope": map[string]any{
			"kind": kind, "title": scope.title, "subtitle": scope.subtitle, "pageUrl": scope.pageURL,
			"writeUrl": scope.writeURL, "canvasUrl": scope.canvasURL, "apiPath": scope.apiPath,
		},
		"variables": variables,
		"builtIn":   builtIn,
		"devView":   strings.Join(lines, "\n"),
		"canUpdate": canUpdate,
		"view":      u23ViewName(r),
	})
}

func u23ViewName(r *web.Request) string {
	if r.URL.Query().Get("view") == "dev" {
		return "dev"
	}

	return "normal"
}

// Team answers GET /shared-variables/team.
func Team(r *web.Request) *web.Response { return u23Editor(r, ScopeTeam) }

// Project answers GET /shared-variables/project/{project_uuid}.
func Project(r *web.Request) *web.Response { return u23Editor(r, ScopeProject) }

// Environment answers GET /shared-variables/environments/project/{project_uuid}/environment/{environment_uuid}.
func Environment(r *web.Request) *web.Response { return u23Editor(r, ScopeEnvironment) }

// Server answers GET /shared-variables/server/{server_uuid}.
func Server(r *web.Request) *web.Response { return u23Editor(r, ScopeServer) }

func u23Canvas(r *web.Request, kind string) *web.Response {
	scope, failure := u23Resolve(r, kind)
	if failure != nil {
		return failure
	}
	canUpdate, err := auth.Can(r, scope.update)
	if err != nil {
		return web.Fail(err)
	}

	return inertia.Render("SharedVariables/Canvas", inertia.Props{
		"scope": map[string]any{
			"kind": kind, "title": scope.title, "subtitle": scope.subtitle, "pageUrl": scope.pageURL,
			"apiPath": scope.apiPath,
		},
		"canUpdate": canUpdate,
	})
}

// TeamCanvas answers GET /shared-variables/team/canvas.
func TeamCanvas(r *web.Request) *web.Response { return u23Canvas(r, ScopeTeam) }

// ProjectCanvas answers GET /shared-variables/project/{project_uuid}/canvas.
func ProjectCanvas(r *web.Request) *web.Response { return u23Canvas(r, ScopeProject) }

// EnvironmentCanvas answers GET /shared-variables/environments/project/{project_uuid}/environment/{environment_uuid}/canvas.
func EnvironmentCanvas(r *web.Request) *web.Response { return u23Canvas(r, ScopeEnvironment) }

// ServerCanvas answers GET /shared-variables/server/{server_uuid}/canvas.
func ServerCanvas(r *web.Request) *web.Response { return u23Canvas(r, ScopeServer) }
