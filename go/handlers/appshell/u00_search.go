package appshell

import (
	"fmt"
	"strings"

	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/teamscope"
	"app/models"
)

// U00SearchResult is one row of the global search palette.
type U00SearchResult struct {
	Label       string `json:"label"`
	Description string `json:"description"`
	Href        string `json:"href"`
	Type        string `json:"type"`
}

// u00SearchPages are the pages every user can open. The palette lists them
// before the resources of the team, as the PHP global search does.
var u00SearchPages = []U00SearchResult{
	{Label: "Dashboard", Href: "/", Type: "page"},
	{Label: "Projects", Href: "/projects", Type: "page"},
	{Label: "Servers", Href: "/servers", Type: "page"},
	{Label: "Team", Href: "/team", Type: "page"},
	{Label: "Profile", Href: "/profile", Type: "page"},
	{Label: "API Tokens", Href: "/security/api-tokens", Type: "page"},
}

// u00SearchPagesForALimitedMember are the pages of a member whose grants cover
// only some projects: the team pages answer 403 for them.
var u00SearchPagesForALimitedMember = []U00SearchResult{
	{Label: "Dashboard", Href: "/", Type: "page"},
	{Label: "Projects", Href: "/projects", Type: "page"},
	{Label: "Profile", Href: "/profile", Type: "page"},
}

// U00Search answers GET /search for the global search palette.
func U00Search(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.JSON([]U00SearchResult{})
	}
	teamID, ok := teamscope.U006SessionTeamID(r)
	if !ok {
		return web.JSON([]U00SearchResult{})
	}

	visible, err := u00CanSeeTeam(r, user, teamID)
	if err != nil {
		if teamscope.U006MissingTeamSchema(err) {
			return web.JSON([]U00SearchResult{})
		}
		return web.Fail(err)
	}

	query := strings.TrimSpace(r.URL.Query().Get("q"))
	if query == "" {
		return web.JSON([]U00SearchResult{})
	}
	pattern := "%" + query + "%"

	pages := u00SearchPages
	if !visible {
		pages = u00SearchPagesForALimitedMember
	}
	results := make([]U00SearchResult, 0, len(pages))
	for _, page := range pages {
		if strings.Contains(strings.ToLower(page.Label), strings.ToLower(query)) {
			results = append(results, page)
		}
	}
	if !visible {
		return web.JSON(results)
	}

	projects, err := model.Query[models.Project]().
		WhereEq("team_id", teamID).
		WhereLike("name", pattern, false).
		OrderBy("name").
		Limit(8).
		Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("search the projects of team %d: %w", teamID, err))
	}
	for _, project := range projects {
		results = append(results, U00SearchResult{
			Label:       project.Name,
			Description: "Project",
			Href:        "/project/" + project.UUID,
			Type:        "project",
		})
	}

	servers, err := model.Query[models.Server]().
		WhereEq("team_id", teamID).
		WhereNull("deleted_at").
		WhereLike("name", pattern, false).
		OrderBy("name").
		Limit(8).
		Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("search the servers of team %d: %w", teamID, err))
	}
	for _, server := range servers {
		results = append(results, U00SearchResult{
			Label:       server.Name,
			Description: "Server",
			Href:        "/server/" + server.UUID,
			Type:        "server",
		})
	}

	return web.JSON(results)
}
