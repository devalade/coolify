package appshell

import (
	"fmt"

	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/teamscope"
	"app/models"
)

// u00DashboardLimit is how many projects and servers the dashboard lists, as
// Dashboard::ITEM_LIMIT.
const u00DashboardLimit = 8

// U00Project is a project card of the dashboard.
type U00Project struct {
	UUID         string `json:"uuid"`
	Name         string `json:"name"`
	Description  string `json:"description"`
	Environments int    `json:"environments"`
}

// U00Server is a server card of the dashboard.
type U00Server struct {
	UUID        string `json:"uuid"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Status      string `json:"status"`
	StatusType  string `json:"statusType"`
}

// U00DashboardProps are the props of the Dashboard page beyond the shell.
type U00DashboardProps struct {
	Projects   []U00Project `json:"projects"`
	Servers    []U00Server  `json:"servers"`
	Restricted bool         `json:"restricted"`
}

// U00Dashboard answers GET /, the page the shell frames. It lists the same
// first projects and servers as App\Livewire\Dashboard.
func U00Dashboard(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.RedirectRoute("login")
	}

	teamID, hasTeam := teamscope.U006SessionTeamID(r)

	props := U00DashboardProps{
		Projects: []U00Project{},
		Servers:  []U00Server{},
	}
	if !hasTeam {
		return u00RenderDashboard(props)
	}

	visible, err := u00CanSeeTeam(r, user, teamID)
	if err != nil {
		if teamscope.U006MissingTeamSchema(err) {
			return u00RenderDashboard(props)
		}
		return web.Fail(err)
	}
	if !visible {
		props.Restricted = true

		return u00RenderDashboard(props)
	}

	projects, err := model.Query[models.Project]().
		WhereEq("team_id", teamID).
		With("environments").
		OrderByRaw("lower(name)").
		Limit(u00DashboardLimit).
		Get(r)
	if err != nil {
		if teamscope.U006MissingTeamSchema(err) {
			return u00RenderDashboard(props)
		}
		return web.Fail(fmt.Errorf("list the projects of team %d: %w", teamID, err))
	}

	servers, err := model.Query[models.Server]().
		WhereEq("team_id", teamID).
		WhereNull("deleted_at").
		With("settings").
		OrderByRaw("lower(name)").
		Limit(u00DashboardLimit).
		Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("list the servers of team %d: %w", teamID, err))
	}

	props.Projects = make([]U00Project, 0, len(projects))
	props.Servers = make([]U00Server, 0, len(servers))
	for _, project := range projects {
		props.Projects = append(props.Projects, U00Project{
			UUID:         project.UUID,
			Name:         project.Name,
			Description:  u00String(project.Description),
			Environments: len(project.Environments),
		})
	}
	for _, server := range servers {
		status, statusType := u00ServerStatus(&server)
		props.Servers = append(props.Servers, U00Server{
			UUID:        server.UUID,
			Name:        server.Name,
			Description: u00String(server.Description),
			Status:      status,
			StatusType:  statusType,
		})
	}

	return u00RenderDashboard(props)
}

func u00RenderDashboard(props U00DashboardProps) *web.Response {
	return inertia.Render("Dashboard", inertia.Props{
		"projects":   props.Projects,
		"servers":    props.Servers,
		"restricted": props.Restricted,
	})
}

// u00ServerStatus is the reachability label of a dashboard server card, as the
// PHP dashboard reads it from the settings row.
func u00ServerStatus(server *models.Server) (string, string) {
	ip := server.IP
	if ip == "" {
		return "Not validated", "warning"
	}
	if server.Settings == nil {
		return "Not validated", "warning"
	}
	if !server.Settings.IsReachable {
		return "Unreachable", "warning"
	}
	if !server.Settings.IsUsable {
		return "Not usable", "warning"
	}

	return "Ready", "success"
}

func u00String(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}
