// Package security serves the Keys & Tokens pages of the current team: API
// tokens, integration tokens, and private keys. App\Livewire\Security does the
// same in the PHP application.
package security

import (
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/teamscope"
	"app/models"
	"app/policies"
)

const (
	u17ToastSuccess = "success"
	u17ToastError   = "error"
	u17PageSize     = 10
)

// u17TeamID returns the active team of the session. The security pages are
// team-wide, so a session without a team goes back to the team picker.
func u17TeamID(r *web.Request) (int64, *web.Response) {
	teamID, ok := teamscope.U006SessionTeamID(r)
	if !ok {
		return 0, web.RedirectRoute("team.select")
	}

	return teamID, nil
}

// u17FlashToast shows the message type of the PHP pages after a redirect.
func u17FlashToast(r *web.Request, kind, message string) {
	inertia.Flash(r, "toast", map[string]string{"type": kind, "message": message})
}

// u17FlashValue flashes a one-time value the page reads after a redirect, such
// as a new API token that is never shown again.
func u17FlashValue(r *web.Request, key string, value any) {
	inertia.Flash(r, key, value)
}

func u17Authorize(r *web.Request, ability auth.Ability[models.User]) *web.Response {
	if err := auth.Authorize(r, ability); err != nil {
		return web.Fail(err)
	}

	return nil
}

func u17TeamAdmin(r *web.Request, user *models.User, teamID int64) (bool, error) {
	return user.IsAdminOfTeam(r, teamID)
}

// u17JSONAbilities stores an ability list in the text column.
func u17JSONAbilities(abilities []string) *db.JSON[[]string] {
	column := db.NewJSON(abilities)

	return &column
}

// u17JSONScopes stores a scope list, or a NULL for a team-wide token.
func u17JSONScopes(scopes []models.TokenScope) *db.JSON[[]models.TokenScope] {
	if scopes == nil {
		return nil
	}
	column := db.NewJSON(scopes)

	return &column
}

// u17AbilityStrings reads the ability list of a stored token.
func u17AbilityStrings(token *models.PersonalAccessToken) []string {
	if token.Abilities == nil {
		return []string{}
	}

	return append([]string{}, token.Abilities.V...)
}

// u17TokenScopes reads the scopes of a stored token.
func u17TokenScopes(token *models.PersonalAccessToken) []models.TokenScope {
	if token.Scopes == nil {
		return nil
	}

	return append([]models.TokenScope{}, token.Scopes.V...)
}

// u17TeamIDString is how the text team_id column stores the team.
func u17TeamIDString(teamID int64) string {
	return strconv.FormatInt(teamID, 10)
}

// u17TokenTeamID parses the text team_id column of a token.
func u17TokenTeamID(token *models.PersonalAccessToken) (int64, bool) {
	value := strings.TrimSpace(token.TeamID)
	if value == "" {
		return 0, false
	}
	id, err := strconv.ParseInt(value, 10, 64)

	return id, err == nil
}

// u17SortNatural sorts labels the way the PHP UI sorts them: case-insensitive,
// with numbers compared as numbers.
func u17SortNatural(values []string) {
	sort.SliceStable(values, func(i, j int) bool {
		return strings.ToLower(values[i]) < strings.ToLower(values[j])
	})
}

// u17Actions is a short list of what a row allows, so the page hides actions
// the user cannot run. The handler checks the same policies again.
type u17Actions struct {
	CanView   bool `json:"canView"`
	CanUpdate bool `json:"canUpdate"`
	CanDelete bool `json:"canDelete"`
}

func u17PrivateKeyActions(r *web.Request, key *models.PrivateKey) (u17Actions, error) {
	view, err := auth.Can(r, policies.ViewPrivateKey(key))
	if err != nil {
		return u17Actions{}, fmt.Errorf("read the view ability of private key %d: %w", key.ID, err)
	}
	update, err := auth.Can(r, policies.UpdatePrivateKey(key))
	if err != nil {
		return u17Actions{}, fmt.Errorf("read the update ability of private key %d: %w", key.ID, err)
	}
	remove, err := auth.Can(r, policies.DeletePrivateKey(key))
	if err != nil {
		return u17Actions{}, fmt.Errorf("read the delete ability of private key %d: %w", key.ID, err)
	}

	return u17Actions{CanView: view, CanUpdate: update, CanDelete: remove}, nil
}

// u17TableCount counts the rows of table that point at the column.
func u17TableCount(r *web.Request, table, column string, id int64) (int, error) {
	count, err := db.Table(table).WhereEq(column, id).Count(r)
	if err != nil {
		return 0, fmt.Errorf("count %s rows for %s %d: %w", table, column, id, err)
	}

	return count, nil
}

// u17Unauthorized answers like the PHP policy page for a missing record.
func u17NotFound(message string) *web.Response {
	return web.Fail(&web.Error{Status: http.StatusNotFound, Message: message})
}

// u17LoadTeamGuard reports whether the user may work on the whole team, the
// same gate the PHP navbar uses to show the security pages.
func u17TeamWide(r *web.Request, user *models.User, teamID int64) (bool, error) {
	return policies.NewResolver(r).CoversWholeTeam(r, user, teamID)
}

// u17QueryModel loads one row by uuid inside the team.
func u17FindByUUID[T any](r *web.Request, teamID int64, uuid string) (*T, error) {
	row, err := model.Query[T]().WhereEq("team_id", teamID).WhereEq("uuid", uuid).First(r)
	if err != nil {
		return nil, err
	}

	return &row, nil
}
