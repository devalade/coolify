package middleware

import (
	"fmt"
	"net/http"

	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/internal/phpsession"
	"app/internal/teamscope"
	"app/models"
)

// U006TeamWideDeniedMessage is the 403 of EnsureTeamWideAccess.
const U006TeamWideDeniedMessage = "Your access in this team is limited to some projects."

// U006KeepConcurrentTeamSwitch keeps a team switch that another request made
// while this one ran. Laravel writes the whole session payload at the end of
// every request, so a request that started before a switch (for example a poll
// update) would write the previous team back. When this request did not change
// the team itself, the team stored by the other request wins.
type U006KeepConcurrentTeamSwitch struct{}

// Handle re-reads the stored team after the handler and copies it into this
// request's session, as KeepConcurrentTeamSwitch does.
func (U006KeepConcurrentTeamSwitch) Handle(r *web.Request, next web.Next) *web.Response {
	// Routes without a session or a signed-in user have no team to keep.
	if !r.HasSession() || auth.ID(r) == "" {
		return next(r)
	}

	startID, hadStart := teamscope.U006SessionTeamID(r)

	response := next(r)

	if id, ok := teamscope.U006SessionTeamID(r); ok != hadStart || (ok && id != startID) {
		return response
	}

	// Only the database store keeps the row that another request can change.
	// The other stores are read through the session object that this request
	// already owns.
	if config.From(r).Session.Driver != "database" {
		return response
	}

	storedID, ok, err := phpsession.U006StoredSessionTeamID(r.Context(), r.Session().ID())
	if err != nil {
		return web.Fail(fmt.Errorf("read the stored session team: %w", err))
	}
	if !ok || (hadStart && storedID == startID) {
		return response
	}

	team, err := teamscope.U006Team(r, storedID)
	if db.IsNotFound(err) {
		return response
	}
	if err != nil {
		return web.Fail(err)
	}

	r.Session().Put(teamscope.U006SessionTeamKey, map[string]any{"id": team.ID, "name": team.Name})

	return response
}

// u006TeamOwned is one route parameter and the table that owns it.
type u006TeamOwned struct {
	parameter string
	table     string
}

// u006TeamOwnedParameters are the resource pages whose record belongs to a
// team, in the order SwitchToResourceTeam checks them.
var u006TeamOwnedParameters = []u006TeamOwned{
	{"project_uuid", "projects"},
	{"server_uuid", "servers"},
	{"storage_uuid", "s3_storages"},
	{"private_key_uuid", "private_keys"},
	{"cloud_token_uuid", "cloud_provider_tokens"},
	{"cloud_init_script_uuid", "cloud_init_scripts"},
}

// u006GitSourceParameters are the git sources. A system-wide source opens from
// every team and must not switch the session.
var u006GitSourceParameters = []u006TeamOwned{
	{"github_app_uuid", "github_apps"},
	{"gitlab_app_uuid", "gitlab_apps"},
	{"gitea_app_uuid", "gitea_apps"},
}

// U006SwitchToResourceTeam switches the session to the team of a record that a
// GET route loads, so a direct link to a record of another team the user
// belongs to opens instead of a 404. Teams the user is not a member of are
// never switched to.
type U006SwitchToResourceTeam struct{}

// Handle switches the session before the handler looks the record up.
func (U006SwitchToResourceTeam) Handle(r *web.Request, next web.Next) *web.Response {
	if auth.ID(r) == "" || r.Method != http.MethodGet {
		return next(r)
	}

	user := models.CurrentUser(r.Context())
	if user == nil || r.Method != http.MethodGet {
		return next(r)
	}

	teamID, ok, err := u006ResourceTeamID(r)
	if err != nil {
		return web.Fail(err)
	}
	if !ok {
		return next(r)
	}

	current, hasCurrent := teamscope.U006SessionTeamID(r)
	if hasCurrent && current == teamID {
		return next(r)
	}

	if _, err := teamscope.U006Switch(r, user, teamID); err != nil {
		return web.Fail(err)
	}

	return next(r)
}

// u006ResourceTeamID returns the team of the record a route parameter names.
func u006ResourceTeamID(r *web.Request) (int64, bool, error) {
	for _, owned := range u006TeamOwnedParameters {
		if uuid := r.PathValue(owned.parameter); uuid != "" {
			return u006TeamOf(r, owned.table, uuid, false)
		}
	}

	for _, source := range u006GitSourceParameters {
		if uuid := r.PathValue(source.parameter); uuid != "" {
			return u006TeamOf(r, source.table, uuid, true)
		}
	}

	if uuid := r.PathValue("destination_uuid"); uuid != "" {
		return u006DestinationTeam(r, uuid)
	}

	return 0, false, nil
}

// u006TeamOf reads team_id of the row with this uuid. A system-wide git source
// has no team of its own and leaves the session alone.
func u006TeamOf(r *web.Request, table, uuid string, notSystemWide bool) (int64, bool, error) {
	query := db.Table(table).WhereEq("uuid", uuid)
	if notSystemWide {
		query = query.WhereEq("is_system_wide", false)
	}

	teamID, err := query.Value[int64](r, "team_id")
	if db.IsNotFound(err) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("read the team of %s %q: %w", table, uuid, err)
	}

	return teamID, true, nil
}

// u006DestinationTeam follows a destination to the team of its server.
func u006DestinationTeam(r *web.Request, uuid string) (int64, bool, error) {
	serverID, ok, err := u006DestinationServer(r, uuid)
	if err != nil || !ok {
		return 0, false, err
	}

	teamID, err := db.Table("servers").WhereEq("id", serverID).Value[int64](r, "team_id")
	if db.IsNotFound(err) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("read the team of server %d: %w", serverID, err)
	}

	return teamID, true, nil
}

// u006DestinationServer finds the server of a standalone or Swarm destination.
func u006DestinationServer(r *web.Request, uuid string) (int64, bool, error) {
	for _, table := range []string{"standalone_dockers", "swarm_dockers"} {
		serverID, err := db.Table(table).WhereEq("uuid", uuid).Value[int64](r, "server_id")
		if db.IsNotFound(err) {
			continue
		}
		if err != nil {
			return 0, false, fmt.Errorf("read the server of %s %q: %w", table, uuid, err)
		}

		return serverID, true, nil
	}

	return 0, false, nil
}

// U006DecideWhatToDoWithUser resolves the active team of a signed-in user
// before the page runs, as DecideWhatToDoWithUser does: a user without a team
// gets one again, a session team the user left is dropped, and a user with no
// active team is sent to the selection screen unless the choice is obvious.
type U006DecideWhatToDoWithUser struct{}

// Handle resolves the team, and redirects to the selection screen when a
// multi-team user has no stored choice.
func (U006DecideWhatToDoWithUser) Handle(r *web.Request, next web.Next) *web.Response {
	if auth.ID(r) == "" {
		return next(r)
	}

	user := models.CurrentUser(r.Context())
	if user == nil {
		return next(r)
	}

	count, err := teamscope.U006TeamCount(r, user.ID)
	if err != nil {
		if teamscope.U006MissingTeamSchema(err) {
			return next(r)
		}

		return web.Fail(err)
	}
	if count == 0 {
		team, err := teamscope.U006RecreatePersonalTeam(r, user)
		if err != nil {
			return web.Fail(err)
		}
		if err := teamscope.U006Remember(r, user, team); err != nil {
			return web.Fail(err)
		}
	} else if id, ok := teamscope.U006SessionTeamID(r); ok {
		role, err := user.RoleInTeam(r, id)
		if err != nil {
			return web.Fail(err)
		}
		if role != "" {
			team, err := teamscope.U006Team(r, id)
			if err != nil {
				return web.Fail(err)
			}
			if err := teamscope.U006Remember(r, user, team); err != nil {
				return web.Fail(err)
			}
			if r.RouteIs("team.select") {
				return web.Redirect("/")
			}

			return next(r)
		}

		// The session names a team the user left: drop it and resolve again.
		if err := teamscope.U006Forget(r, user); err != nil {
			return web.Fail(err)
		}
	}

	team, err := teamscope.U006ResolveStoredTeam(r, user)
	if err != nil {
		return web.Fail(err)
	}
	if team != nil {
		if err := teamscope.U006Remember(r, user, team); err != nil {
			return web.Fail(err)
		}
		if r.RouteIs("team.select") {
			return web.Redirect("/")
		}

		return next(r)
	}

	if count > 0 {
		// Ambiguous: let the user pick, and let the form that does the picking
		// run even though no team is active yet.
		if r.RouteIs("team.select", "team.select.store", "team.switch") {
			return next(r)
		}

		return web.RedirectRoute("team.select")
	}

	return next(r)
}

// U006TeamWideAccess blocks team-level pages (servers, keys, sources,
// notifications, team settings) for members whose grants cover only some
// projects, environments, or resources of the team.
type U006TeamWideAccess struct{}

// Handle answers 403 when the member does not cover the whole team.
func (U006TeamWideAccess) Handle(r *web.Request, next web.Next) *web.Response {
	if auth.ID(r) == "" {
		return next(r)
	}

	user := models.CurrentUser(r.Context())
	if user == nil {
		return next(r)
	}

	teamID, ok, err := u006TeamID(r, user)
	if err != nil {
		return web.Fail(err)
	}
	if !ok {
		return next(r)
	}

	covers, err := u006CoversWholeTeam(r, user, teamID)
	if err != nil {
		return web.Fail(err)
	}
	if !covers {
		return web.Fail(&web.Error{Status: http.StatusForbidden, Message: U006TeamWideDeniedMessage})
	}

	return next(r)
}

// u006TeamID returns the team the request works in: the token team when an API
// token authenticated the request, else the session team.
func u006TeamID(r *web.Request, user *models.User) (int64, bool, error) {
	if token := CurrentAPIToken(r.Context()); token != nil {
		if teamID, ok := tokenTeamID(token); ok {
			role, err := user.RoleInTeam(r, teamID)
			if err != nil {
				return 0, false, err
			}
			if role != "" {
				return teamID, true, nil
			}
		}
	}

	teamID, ok := teamscope.U006SessionTeamID(r)

	return teamID, ok, nil
}

// u006CoversWholeTeam reports whether the member may work on the whole team. An
// admin or owner always may; a member needs a team-wide grant. A token limited
// to some scopes is refused by the API middleware, not here.
func u006CoversWholeTeam(r *web.Request, user *models.User, teamID int64) (bool, error) {
	if token := CurrentAPIToken(r.Context()); token != nil {
		return coversWholeTeam(r.Context(), user, token, teamID)
	}

	grants, unrestricted, err := memberGrants(r.Context(), user, teamID)
	if err != nil {
		return false, err
	}
	if unrestricted {
		return true, nil
	}

	return len(teamLevels(grants)) > 0, nil
}
