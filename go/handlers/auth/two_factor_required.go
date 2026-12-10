package auth

import (
	"fmt"

	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/twofactor"
	"app/models"
)

// u002TeamOption is one team of the "switch to a team without 2FA" list.
type u002TeamOption struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// u002SwitchTeamFields is the team the member picks on that list.
type u002SwitchTeamFields struct {
	TeamID int64 `json:"team_id"`
}

// U002RequiredShow answers GET /two-factor-required: the page a member of a team
// that requires two-factor authentication sees until they configure it.
func U002RequiredShow(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.Fail(auth.ErrUnauthenticated)
	}

	confirmed := user.TwoFactorConfirmedAt != nil
	if confirmed && r.Session().Get("status") != u002StatusConfirmed {
		return web.Redirect(homePath)
	}

	props := inertia.Props{
		"teamName":              r.Session().Get(u001SessionTeamKey + ".name"),
		"confirmed":             confirmed,
		"hasSecret":             user.TwoFactorSecret != nil,
		"teamsWithoutTwoFactor": []u002TeamOption{},
	}

	if confirmed {
		encrypter, err := u002Encrypter(r)
		if err != nil {
			return web.Fail(err)
		}
		codes, err := u002RecoveryCodes(encrypter, user)
		if err != nil {
			return web.Fail(err)
		}
		props["recoveryCodes"] = codes
	} else if user.TwoFactorSecret != nil {
		encrypter, err := u002Encrypter(r)
		if err != nil {
			return web.Fail(err)
		}
		secret, err := u002Secret(encrypter, user)
		if err != nil {
			return web.Fail(err)
		}
		url := twofactor.QRCodeURL(config.From(r).App.Name, user.Email, secret)
		svg, err := twofactor.SVG(url, 192)
		if err != nil {
			return web.Fail(err)
		}
		props["qrCodeSvg"] = svg
		props["qrCodeUrl"] = url
		props["secretKey"] = secret
	}

	teams, err := u002TeamsWithoutTwoFactor(r, user.ID)
	if err != nil {
		return web.Fail(err)
	}
	if !confirmed && len(teams) > 0 {
		props["teamsWithoutTwoFactor"] = teams
	}

	return inertia.Render("auth/TwoFactorRequired", props)
}

// u002TeamsWithoutTwoFactor lists the teams the member may switch to instead of
// configuring a second factor.
func u002TeamsWithoutTwoFactor(r *web.Request, userID int64) ([]u002TeamOption, error) {
	teams, err := db.Table("teams").
		Join("team_user", "team_user.team_id", "=", "teams.id").
		WhereEq("team_user.user_id", userID).
		WhereEq("teams.is_two_factor_required", false).
		OrderBy("teams.id").
		Get[u002TeamOption](r)
	if err != nil {
		return nil, fmt.Errorf("list the teams of user %d without a two-factor requirement: %w", userID, err)
	}

	return teams, nil
}

// U002RequiredSwitchTeam answers POST /two-factor-required/switch-team: the
// member moves to a team that does not require a second factor.
func U002RequiredSwitchTeam(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.Fail(auth.ErrUnauthenticated)
	}

	form, err := r.Bind[u002SwitchTeamFields]()
	if err != nil {
		return web.Fail(err)
	}

	team, err := model.Query[models.Team]().
		Join("team_user", "team_user.team_id", "=", "teams.id").
		WhereEq("team_user.user_id", user.ID).
		WhereEq("teams.id", form.TeamID).
		WhereEq("teams.is_two_factor_required", false).
		First(r)
	if err != nil {
		if db.IsNotFound(err) {
			return web.RedirectRoute("two-factor.required")
		}

		return web.Fail(fmt.Errorf("load team %d for user %d: %w", form.TeamID, user.ID, err))
	}

	u001RememberTeam(r, &team)
	if user.CurrentTeamID == nil || *user.CurrentTeamID != team.ID {
		if err := models.F14Update(r, user, db.Values{"current_team_id": team.ID}); err != nil {
			return web.Fail(fmt.Errorf("remember team %d for user %d: %w", team.ID, user.ID, err))
		}
	}

	return web.Redirect(homePath)
}
