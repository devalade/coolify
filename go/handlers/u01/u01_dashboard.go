package u01

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/urls"
	"go.laravel.com/web"

	"app/internal/avatar"
	"app/internal/teamscope"
	"app/models"
	"app/policies"
)

// U01DashboardLimit is how many projects and servers the dashboard lists, as
// Dashboard::ITEM_LIMIT.
const U01DashboardLimit = 8

// u01InvitationExpirationDays is constants.invitation.link.expiration_days.
const u01InvitationExpirationDays = 3

// U01Project is a project card of the dashboard.
type U01Project struct {
	UUID             string  `json:"uuid"`
	Name             string  `json:"name"`
	Description      string  `json:"description"`
	Environments     int     `json:"environments"`
	ResourceCount    int     `json:"resourceCount"`
	Href             string  `json:"href"`
	FirstEnvironment string  `json:"firstEnvironment"`
	CanUpdate        bool    `json:"canUpdate"`
	CanCreate        bool    `json:"canCreate"`
	IconURL          *string `json:"iconUrl"`
}

// U01Server is a server card of the dashboard.
type U01Server struct {
	UUID           string `json:"uuid"`
	Name           string `json:"name"`
	Description    string `json:"description"`
	Status         string `json:"status"`
	StatusType     string `json:"statusType"`
	Href           string `json:"href"`
	MetricsEnabled bool   `json:"metricsEnabled"`
}

// U01Starred is one starred resource card.
type U01Starred struct {
	StarID  int64  `json:"starId"`
	Name    string `json:"name"`
	Context string `json:"context"`
	Href    string `json:"href"`
	Type    string `json:"type"`
}

// U01Invitation is one pending team invitation banner.
type U01Invitation struct {
	UUID     string `json:"uuid"`
	TeamName string `json:"teamName"`
	Role     string `json:"role"`
	Href     string `json:"href"`
}

// U01Deployment is one row of the active or recent deployment list.
type U01Deployment struct {
	ID                 int64   `json:"id"`
	ApplicationName    string  `json:"applicationName"`
	DeploymentUUID     string  `json:"deploymentUuid"`
	DeploymentURL      string  `json:"deploymentUrl"`
	PullRequestID      int32   `json:"pullRequestId"`
	ServerName         string  `json:"serverName"`
	Status             string  `json:"status"`
	StatusLabel        string  `json:"statusLabel"`
	StatusType         string  `json:"statusType"`
	Spinning           bool    `json:"spinning"`
	Environment        string  `json:"environment"`
	StartedAt          *string `json:"startedAt"`
	StartedForHumans   string  `json:"startedForHumans"`
	FinishedAt         *string `json:"finishedAt"`
	FinishedForHumans  string  `json:"finishedForHumans"`
	BlockedByImageScan bool    `json:"blockedByImageScan"`
}

// U01Deployments is the payload of GET /dashboard/deployments.
type U01Deployments struct {
	Active []U01Deployment `json:"active"`
	Recent []U01Deployment `json:"recent"`
}

// U01DashboardProps are the props of the Dashboard page beyond the shell.
type U01DashboardProps struct {
	Projects            []U01Project    `json:"projects"`
	Servers             []U01Server     `json:"servers"`
	Restricted          bool            `json:"restricted"`
	HasPrivateKey       bool            `json:"hasPrivateKey"`
	Starred             []U01Starred    `json:"starred"`
	Invitations         []U01Invitation `json:"invitations"`
	SecurityUpdateNow   []string        `json:"securityUpdateNow"`
	Deployments         U01Deployments  `json:"deployments"`
	TrafficEnabled      bool            `json:"trafficEnabled"`
	CanCreateAny        bool            `json:"canCreateAny"`
	CanCreateServer     bool            `json:"canCreateServer"`
	CanCreateProject    bool            `json:"canCreateProject"`
	CanCreatePrivateKey bool            `json:"canCreatePrivateKey"`
}

func (u01DashboardPage) Component() string { return "Dashboard" }

type u01DashboardPage struct{ U01DashboardProps }

// U01Dashboard answers GET /, the dashboard framed by the shell.
func U01Dashboard(r *web.Request) *web.Response {
	user, response := u01CurrentUser(r)
	if response != nil {
		return response
	}
	ctx := r.Context()

	props := U01DashboardProps{
		Projects:          []U01Project{},
		Servers:           []U01Server{},
		Starred:           []U01Starred{},
		Invitations:       []U01Invitation{},
		SecurityUpdateNow: []string{},
		Deployments:       U01Deployments{Active: []U01Deployment{}, Recent: []U01Deployment{}},
	}

	teamID, hasTeam := u01TeamID(r)
	if !hasTeam {
		return inertia.RenderPage(u01DashboardPage{props})
	}

	visible, err := u01CoversWholeTeam(r, user, teamID)
	if err != nil {
		if teamscope.U006MissingTeamSchema(err) {
			return inertia.RenderPage(u01DashboardPage{props})
		}
		return web.Fail(err)
	}

	props.Invitations, err = u01PendingInvitations(r, user)
	if err != nil {
		return web.Fail(err)
	}

	props.CanCreateAny, err = u01CanCreateAnyResource(r, user, teamID)
	if err != nil {
		return web.Fail(err)
	}
	props.CanCreateProject = props.CanCreateAny
	props.CanCreateServer = props.CanCreateAny
	props.CanCreatePrivateKey = props.CanCreateAny

	if !visible {
		props.Restricted = true
		return inertia.RenderPage(u01DashboardPage{props})
	}

	projects, err := model.Query[models.Project]().
		WhereEq("team_id", teamID).
		With("environments").
		OrderByRaw("lower(name)").
		Get(r)
	if err != nil {
		if teamscope.U006MissingTeamSchema(err) {
			return inertia.RenderPage(u01DashboardPage{props})
		}
		return web.Fail(fmt.Errorf("list the projects of team %d: %w", teamID, err))
	}

	projectIDs := make([]int64, 0, len(projects))
	for _, project := range projects {
		projectIDs = append(projectIDs, project.ID)
	}
	counts, err := u01ProjectCounts(ctx, projectIDs)
	if err != nil {
		return web.Fail(err)
	}

	resolver := policies.NewResolver(ctx)
	props.Projects = make([]U01Project, 0, len(projects))
	icons := avatar.U27ProjectIconURLs(ctx, projects)
	for _, project := range projects {
		firstEnvironment := ""
		if len(project.Environments) > 0 {
			firstEnvironment = project.Environments[0].UUID
		}
		canUpdate, err := resolver.AllowsProject(ctx, user, policies.LevelWrite, &project)
		if err != nil {
			return web.Fail(err)
		}
		props.Projects = append(props.Projects, U01Project{
			UUID:             project.UUID,
			Name:             project.Name,
			Description:      u01String(project.Description),
			Environments:     len(project.Environments),
			ResourceCount:    int(counts[project.ID]),
			Href:             "/project/" + project.UUID,
			FirstEnvironment: firstEnvironment,
			CanUpdate:        canUpdate,
			CanCreate:        props.CanCreateAny,
			IconURL:          u01IconURL(icons, project.UUID),
		})
	}

	privateKeys, err := model.Query[models.PrivateKey]().WhereEq("team_id", teamID).Count(r)
	if err != nil {
		if !u01ErrMissingTable(err) {
			return web.Fail(fmt.Errorf("count the private keys of team %d: %w", teamID, err))
		}
	} else {
		props.HasPrivateKey = privateKeys > 0
	}

	servers, err := u01TeamServers(ctx, teamID)
	if err != nil {
		return web.Fail(err)
	}
	props.Servers = make([]U01Server, 0, len(servers))
	for _, server := range servers {
		status, statusType := u01ServerStatus(&server)
		if server.IsTrafficAnalyticsEnabled() {
			props.TrafficEnabled = true
		}
		props.Servers = append(props.Servers, U01Server{
			UUID:           server.UUID,
			Name:           server.Name,
			Description:    u01String(server.Description),
			Status:         status,
			StatusType:     statusType,
			Href:           "/server/" + server.UUID,
			MetricsEnabled: server.IsMetricsEnabled(),
		})
	}

	props.Starred, err = u01StarredResources(ctx, r, user, teamID, visible)
	if err != nil {
		return web.Fail(err)
	}
	if props.Starred == nil {
		props.Starred = []U01Starred{}
	}

	props.SecurityUpdateNow, err = u01UpdateNowResources(ctx, teamID)
	if err != nil {
		if !u01ErrMissingTable(err) {
			return web.Fail(err)
		}
		props.SecurityUpdateNow = []string{}
	}

	props.Deployments, err = u01DashboardDeployments(ctx, teamID)
	if err != nil {
		if !u01ErrMissingTable(err) {
			return web.Fail(err)
		}
	}

	return inertia.RenderPage(u01DashboardPage{props})
}

// u01CanCreateAnyResource is ResourceCreatePolicy::createAny for a team page:
// write access on the whole team.
func u01CanCreateAnyResource(r *web.Request, user *models.User, teamID int64) (bool, error) {
	return policies.NewResolver(r.Context()).AllowsTeamWide(r.Context(), user, policies.LevelWrite, teamID)
}

// u01PendingInvitations lists the unexpired invitations of the user's email to
// teams the user has not joined.
func u01PendingInvitations(ctx context.Context, user *models.User) ([]U01Invitation, error) {
	result := []U01Invitation{}

	invitations, err := model.Query[models.TeamInvitation]().
		WhereEq("email", strings.ToLower(user.Email)).
		With("team").
		OrderBy("created_at").
		Get(ctx)
	if err != nil {
		if u01ErrMissingTable(err) || teamscope.U006MissingTeamSchema(err) {
			return result, nil
		}
		return nil, fmt.Errorf("list the invitations of user %d: %w", user.ID, err)
	}
	if len(invitations) == 0 {
		return result, nil
	}

	var joinedIDs []int64
	if err := db.SelectInto(ctx, &joinedIDs, "select team_id from team_user where user_id = ?", user.ID); err != nil &&
		!u01ErrMissingTable(err) {
		return nil, fmt.Errorf("list the teams of user %d: %w", user.ID, err)
	}
	joined := make(map[int64]bool, len(joinedIDs))
	for _, id := range joinedIDs {
		joined[id] = true
	}

	now := date.Now(ctx)
	for _, invitation := range invitations {
		if invitation.Team == nil || joined[invitation.TeamID] || invitation.HasExpired(now, u01InvitationExpirationDays) {
			continue
		}
		href, err := u01InvitationHref(ctx, invitation.UUID)
		if err != nil {
			return nil, err
		}
		result = append(result, U01Invitation{
			UUID:     invitation.UUID,
			TeamName: invitation.Team.Name,
			Role:     invitation.Role,
			Href:     href,
		})
	}

	return result, nil
}

// u01InvitationHref is route('team.invitation.show', uuid) as a path: the
// browser keeps the host it is on.
func u01InvitationHref(ctx context.Context, uuid string) (string, error) {
	link, err := urls.Route(ctx, "team.invitation.show", "uuid", uuid)
	if err != nil {
		return "", fmt.Errorf("build the link of invitation %s: %w", uuid, err)
	}
	parsed, err := url.Parse(link)
	if err != nil {
		return "", fmt.Errorf("parse the link of invitation %s: %w", uuid, err)
	}

	return parsed.RequestURI(), nil
}

// u01IconURL is the address of the icon of a project, or nil when it has none.
func u01IconURL(icons map[string]string, uuid string) *string {
	address, ok := icons[uuid]
	if !ok {
		return nil
	}

	return &address
}
