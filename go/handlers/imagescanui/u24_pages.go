package imagescanui

import (
	"net/http"
	"strconv"

	"go.laravel.com/auth"
	"go.laravel.com/inertia"
	"go.laravel.com/web"

	"app/internal/teamscope"
	"app/models"
	"app/policies"
)

// teamNav says which tabs of the team pages the user may open, as the team
// settings layout shows them.
type teamNav struct {
	Audit  bool `json:"audit"`
	Admin  bool `json:"admin"`
	Danger bool `json:"danger"`
}

// U24InstancePage answers GET /settings/image-scanning: the default rules of
// every team. Only an instance admin may open it; others go to the dashboard.
func U24InstancePage(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.RedirectRoute("login")
	}
	admin, err := user.IsInstanceAdmin(r.Context())
	if err != nil {
		return web.Fail(err)
	}
	if !admin {
		return web.RedirectRoute("dashboard")
	}
	scope, failure := LoadScope(r, ScopeInstance, "")
	if failure != nil {
		return failure
	}
	settings, err := SettingsFor(r, scope)
	if err != nil {
		return web.Fail(err)
	}

	return inertia.Render("Settings/ImageScanning", inertia.Props{"settings": settings})
}

// U24TeamPage answers GET /team/image-scanning. Members see the values; users
// with team-wide write edit them.
func U24TeamPage(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.RedirectRoute("login")
	}
	teamID, ok := teamscope.U006SessionTeamID(r)
	if !ok {
		return web.RedirectRoute("team.select")
	}
	role, err := user.RoleInTeam(r.Context(), teamID)
	if err != nil {
		return web.Fail(err)
	}
	if role == "" {
		return web.Abort(http.StatusForbidden)
	}
	scope, failure := LoadScope(r, ScopeTeam, strconv.FormatInt(teamID, 10))
	if failure != nil {
		return failure
	}
	settings, err := SettingsFor(r, scope)
	if err != nil {
		return web.Fail(err)
	}
	instanceAdmin, err := user.IsInstanceAdmin(r.Context())
	if err != nil {
		return web.Fail(err)
	}
	canDelete, err := auth.Can(r, policies.DeleteTeam(scope.Team))
	if err != nil {
		return web.Fail(err)
	}

	return inertia.Render("Team/ImageScanning", inertia.Props{
		"settings": settings,
		"nav":      teamNav{Audit: role.IsAdmin(), Admin: instanceAdmin, Danger: canDelete},
	})
}
