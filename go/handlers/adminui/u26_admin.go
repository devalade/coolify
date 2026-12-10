// Package adminui serves the instance admin page of Coolify Cloud and of a
// development instance: the subscriber counts, the user lookup, and switching
// into another account. App\Livewire\Admin\Index does the same in the PHP
// application.
//
// Only the root user (user id 0) is an admin. A root team admin with another
// user id has no access, and neither has a member of another team. While the
// root user is switched into another account, that account may open the page
// again to search and to return to the root user, but may not switch again.
package adminui

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/teamscope"
	"app/models"
)

// Session keys that PHP writes for an impersonation.
const (
	u26ImpersonatorKey  = "impersonator_id"
	u26ImpersonatingKey = "impersonating"
)

// u26RootUserID is the id of the root user, the only admin of this page.
const u26RootUserID int64 = 0

// U26FoundUser is one row of the user lookup.
type U26FoundUser struct {
	ID                    int64  `json:"id"`
	Name                  string `json:"name"`
	Email                 string `json:"email"`
	HasActiveSubscription bool   `json:"hasActiveSubscription"`
}

// U26Page is the page of the admin screen.
type U26Page struct {
	CurrentUser         U26FoundUser   `json:"currentUser"`
	ActiveSubscribers   int            `json:"activeSubscribers"`
	InactiveSubscribers int            `json:"inactiveSubscribers"`
	Impersonating       bool           `json:"impersonating"`
	CanSwitch           bool           `json:"canSwitch"`
	Search              string         `json:"search"`
	FoundUsers          []U26FoundUser `json:"foundUsers"`
}

// u26Open is the mount() gate: Coolify Cloud or a development instance only.
func u26Open(r *web.Request) bool {
	return u26IsCloud() || config.From(r).App.Env == "local"
}

// u26IsCloud is isCloud(): an instance image sets SELF_HOSTED=false.
func u26IsCloud() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("SELF_HOSTED"))) {
	case "false", "0":
		return true
	}

	return false
}

// u26ImpersonatorIsRoot is session('impersonator_id') === 0.
func u26ImpersonatorIsRoot(r *web.Request) bool {
	id, ok := r.Session().Value[int64](u26ImpersonatorKey)

	return ok && id == u26RootUserID
}

// u26AuthorizeAdmin is authorizeAdminAccess(): the root user, or an account the
// root user switched into.
func u26AuthorizeAdmin(r *web.Request) (*models.User, *web.Response) {
	if !u26Open(r) {
		return nil, web.Abort(403)
	}
	user := models.CurrentUser(r.Context())
	if user == nil {
		return nil, web.Abort(403)
	}
	if user.ID != u26RootUserID && !u26ImpersonatorIsRoot(r) {
		return nil, web.Abort(403)
	}

	return user, nil
}

// U26Index answers GET /admin. A search term in the query runs the user lookup.
func U26Index(r *web.Request) *web.Response {
	user, failure := u26AuthorizeAdmin(r)
	if failure != nil {
		return failure
	}

	active, err := u26Subscribers(r, true)
	if err != nil {
		return web.Fail(err)
	}
	inactive, err := u26Subscribers(r, false)
	if err != nil {
		return web.Fail(err)
	}

	search := r.URL.Query().Get("search")
	found := []U26FoundUser{}
	if search != "" {
		pattern := "%" + search + "%"
		users, err := model.Query[models.User]().
			WhereGroup(func(query *model.Builder[models.User]) *model.Builder[models.User] {
				return query.WhereLike("name", pattern, true).OrWhereLike("email", pattern, true)
			}).
			OrderBy("id").
			Get(r)
		if err != nil {
			return web.Fail(fmt.Errorf("search the users for %q: %w", search, err))
		}
		for index := range users {
			subscribed, err := u26HasActiveSubscription(r, users[index].ID)
			if err != nil {
				return web.Fail(err)
			}
			found = append(found, U26FoundUser{
				ID: users[index].ID, Name: users[index].Name, Email: users[index].Email, HasActiveSubscription: subscribed,
			})
		}
	}

	return inertia.Render("Admin/Index", inertia.Props{"admin": U26Page{
		CurrentUser:         U26FoundUser{ID: user.ID, Name: user.Name, Email: user.Email},
		ActiveSubscribers:   active,
		InactiveSubscribers: inactive,
		Impersonating:       r.Session().Has(u26ImpersonatingKey),
		CanSwitch:           user.ID == u26RootUserID,
		Search:              search,
		FoundUsers:          found,
	}})
}

// u26Subscribers counts the teams whose subscription invoice is (not) paid.
func u26Subscribers(r *web.Request, paid bool) (int, error) {
	rows, err := db.Select[int](r, "select count(distinct team_id) from subscriptions where stripe_invoice_paid = ?", paid)
	if err != nil {
		return 0, fmt.Errorf("count the subscribers: %w", err)
	}
	if len(rows) == 0 {
		return 0, nil
	}

	return rows[0], nil
}

// u26HasActiveSubscription reports whether one of the teams of the user has a
// paid subscription.
func u26HasActiveSubscription(r *web.Request, userID int64) (bool, error) {
	rows, err := db.Select[int](r,
		"select 1 from team_user join subscriptions on subscriptions.team_id = team_user.team_id "+
			"where team_user.user_id = ? and subscriptions.stripe_invoice_paid = ? limit 1", userID, true)
	if err != nil {
		return false, fmt.Errorf("read the subscription of user %d: %w", userID, err)
	}

	return len(rows) > 0, nil
}

// U26SwitchUser answers POST /admin/users/{id}/switch: the root user, and only
// the root user, signs in as another account.
func U26SwitchUser(r *web.Request) *web.Response {
	if !u26Open(r) {
		return web.Abort(403)
	}
	root := models.CurrentUser(r.Context())
	if root == nil || root.ID != u26RootUserID {
		return web.Abort(403)
	}

	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return web.Abort(404)
	}
	target, err := model.Query[models.User]().WhereEq("id", id).First(r)
	if db.IsNotFound(err) {
		return web.Abort(404)
	}
	if err != nil {
		return web.Fail(fmt.Errorf("load user %d: %w", id, err))
	}

	team, err := u26TeamOf(r, &target)
	if err != nil {
		return web.Fail(err)
	}

	attributes := map[string]any{
		"resource":       "user",
		"user_name":      target.Name,
		"target_user_id": target.ID,
	}
	if currentTeam, ok := teamscope.U006SessionTeamID(r); ok {
		attributes["team_id"] = currentTeam
	}
	if team != nil {
		attributes["target_team_id"] = team.ID
	}
	audit.LogRequest(r, "ui.user.impersonated", attributes, "")

	r.Session().Put(u26ImpersonatorKey, root.ID)
	r.Session().Put(u26ImpersonatingKey, true)
	if err := auth.Login(r, &target, false); err != nil {
		return web.Fail(fmt.Errorf("sign in as user %d: %w", target.ID, err))
	}
	if err := u26RefreshSession(r, &target, team); err != nil {
		return web.Fail(err)
	}

	return web.Redirect("/")
}

// U26Back answers POST /admin/back: an account the root user switched into
// returns to the root user. Without an impersonation it changes nothing.
func U26Back(r *web.Request) *web.Response {
	if _, failure := u26AuthorizeAdmin(r); failure != nil {
		return failure
	}
	if !u26ImpersonatorIsRoot(r) {
		return web.RedirectRoute("admin.index")
	}

	root, err := model.Query[models.User]().WhereEq("id", u26RootUserID).First(r)
	if err != nil {
		return web.Fail(fmt.Errorf("load the root user: %w", err))
	}
	team, err := u26TeamOf(r, &root)
	if err != nil {
		return web.Fail(err)
	}

	r.Session().Forget(u26ImpersonatorKey, u26ImpersonatingKey)
	if err := auth.Login(r, &root, false); err != nil {
		return web.Fail(fmt.Errorf("sign in as the root user: %w", err))
	}
	if err := u26RefreshSession(r, &root, team); err != nil {
		return web.Fail(err)
	}

	return web.RedirectRoute("admin.index")
}

// u26TeamOf is resolveStoredTeam() ?? teams->first().
func u26TeamOf(r *web.Request, user *models.User) (*models.Team, error) {
	team, err := teamscope.U006ResolveStoredTeam(r, user)
	if err != nil {
		return nil, err
	}
	if team != nil {
		return team, nil
	}

	loaded, err := model.Query[models.User]().With("teams").WhereEq("id", user.ID).First(r)
	if err != nil {
		return nil, fmt.Errorf("load the teams of user %d: %w", user.ID, err)
	}
	if len(loaded.Teams) == 0 {
		return nil, nil
	}
	first := loaded.Teams[0].Team

	return &first, nil
}

// u26RefreshSession is refreshSession($team): the session carries the team of
// the account. teamscope leaves the stored choice of an account alone while
// the session holds an impersonation.
func u26RefreshSession(r *web.Request, user *models.User, team *models.Team) error {
	if team == nil {
		return teamscope.U006Forget(r, user)
	}

	return teamscope.U006Remember(r, user, team)
}
