// Package teams serves the browser team session of U0-06: the selection screen
// a multi-team user sees when no choice is stored, and the action that makes a
// team the active one. App\Livewire\SelectTeam and App\Livewire\SwitchTeam do
// the same in the PHP application.
package teams

import (
	"fmt"

	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/internal/teamscope"
	"app/models"
)

// U006SwitchRequest is the form of the team switcher. The selection screen and
// the navbar send the same field.
type U006SwitchRequest struct {
	TeamID *int64 `json:"team_id"`
}

func (f *U006SwitchRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.TeamID, rule.Required, rule.Integer),
	)
}

// U006SelectTeamShow answers GET /select-team: a signed-in user without an
// active team picks one. The middleware that runs before it resolves an
// obvious choice, so a user who has an active team is sent to the dashboard.
func U006SelectTeamShow(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.RedirectRoute("login")
	}
	if _, ok := teamscope.U006SessionTeamID(r); ok {
		return web.Redirect("/")
	}

	loaded, err := model.Query[models.User]().With("teams").WhereEq("id", user.ID).First(r)
	if err != nil {
		return web.Fail(fmt.Errorf("load the teams of user %d: %w", user.ID, err))
	}

	teams := make([]map[string]any, 0, len(loaded.Teams))
	for _, membership := range loaded.Teams {
		teams = append(teams, map[string]any{
			"id":   membership.ID,
			"name": membership.Name,
		})
	}

	return inertia.Render("Teams/Select", inertia.Props{"teams": teams})
}

// U006SelectTeamStore answers POST /select-team: make the chosen team active.
func U006SelectTeamStore(r *web.Request) *web.Response {
	return u006Switch(r)
}

// U006SwitchTeam answers POST /team/switch: the navbar switcher.
func U006SwitchTeam(r *web.Request) *web.Response {
	return u006Switch(r)
}

// u006Switch validates the choice and switches the session. A team the user
// does not belong to changes nothing, as Livewire's switch_to returns without
// switching.
func u006Switch(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.RedirectRoute("login")
	}

	form, err := r.Validate[U006SwitchRequest]()
	if err != nil {
		return web.Fail(err)
	}
	if form.TeamID == nil {
		return web.Back()
	}

	if _, err := teamscope.U006Switch(r, user, *form.TeamID); err != nil {
		return web.Fail(err)
	}

	return web.Redirect("/")
}
