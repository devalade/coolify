// Package auth serves the browser sign-in flows of Coolify: login, logout,
// registration, password resets, email verification, password confirmation,
// and the forced password change after an invitation. It ports
// App\Actions\Fortify, the auth parts of App\Http\Controllers\Controller,
// App\Livewire\ForcePasswordReset, and App\Livewire\VerifyEmail.
package auth

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/hash"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/models"
)

// homePath is RouteServiceProvider::HOME, the page a sign-in lands on.
const homePath = "/"

// u001SessionTeamKey is the session key of the active team, as the PHP
// application stores it.
const u001SessionTeamKey = "currentTeam"

// u001PasswordConfirmedKey is the session key of the last password
// confirmation, as Laravel's RequirePassword middleware stores it.
const u001PasswordConfirmedKey = "auth.password_confirmed_at"

// u001PasswordRule is Password::defaults(): production asks for mixed case,
// letters, numbers and a symbol, every other environment for letters only.
// PHP also calls uncompromised(), which needs a network lookup; it is left out
// until a breach checker exists in Go.
func u001PasswordRule(r *web.Request) rule.PasswordRule {
	password := rule.Password.Min(8).Letters()
	if config.From(r).App.Env == "production" {
		password = password.MixedCase().Numbers().Symbols()
	}

	return password
}

// u001Settings returns the instance settings row. The row is key 0, which the
// PHP seeder creates on install.
func u001Settings(r *web.Request) (*models.InstanceSettings, error) {
	settings, err := models.InstanceSettingsFor(r)
	if err != nil {
		return nil, fmt.Errorf("load the instance settings: %w", err)
	}

	return settings, nil
}

// u001RegistrationAllowed reports whether the instance accepts password
// registrations.
func u001RegistrationAllowed(r *web.Request) (bool, error) {
	settings, err := u001Settings(r)
	if err != nil {
		return false, err
	}

	return settings.U001PasswordRegistrationAllowed(r)
}

// u001IsCloud mirrors isCloud(): Coolify Cloud when SELF_HOSTED is off.
func u001IsCloud() bool {
	value, found := os.LookupEnv("SELF_HOSTED")
	if !found || strings.TrimSpace(value) == "" {
		return false
	}

	switch strings.ToLower(strings.TrimSpace(value)) {
	case "false", "0", "no", "off":
		return true
	}

	return false
}

// u001Home ends a sign-in: back to the page the user asked for, or the home
// page.
func u001Home(r *web.Request) *web.Response {
	return auth.RedirectIntended(homePath)
}

// u001RememberTeam stores the active team in the session, in the shape the PHP
// application reads with data_get(session('currentTeam'), 'id').
func u001RememberTeam(r *web.Request, team *models.Team) {
	r.Session().Put(u001SessionTeamKey, map[string]any{"id": team.ID, "name": team.Name})
}

// u001ResolveTeam picks the team to activate after a sign-in: the user's last
// active team when they still belong to it, or the only team of a single-team
// user. A user with several teams and no stored choice gets none, and the team
// selection screen asks them later.
func u001ResolveTeam(ctx context.Context, userID int64) (*models.Team, error) {
	user, err := model.Query[models.User]().With("teams").Where("id", "=", userID).First(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the teams of user %d: %w", userID, err)
	}

	if user.CurrentTeamID != nil {
		for _, membership := range user.Teams {
			if membership.ID == *user.CurrentTeamID {
				team := membership.Team

				return &team, nil
			}
		}
	}

	if len(user.Teams) == 1 {
		team := user.Teams[0].Team

		return &team, nil
	}

	return nil, nil
}

// u001AttachTeam adds the user to the team as its owner.
func u001AttachTeam(r *web.Request, userID, teamID int64) error {
	now := date.Now(r)
	if err := db.Table("team_user").Insert(r, db.Values{
		"team_id":    teamID,
		"user_id":    userID,
		"role":       string(models.RoleOwner),
		"created_at": now,
		"updated_at": now,
	}); err != nil {
		return fmt.Errorf("add user %d to team %d: %w", userID, teamID, err)
	}

	return nil
}

// u001PersonalTeam creates the personal team a new account owns.
func u001PersonalTeam(r *web.Request, userName string) (*models.Team, error) {
	team := models.NewPersonalTeam(userName)
	if err := model.Create(r, &team); err != nil {
		return nil, fmt.Errorf("create the personal team of %q: %w", userName, err)
	}

	return &team, nil
}

// u001HashPassword returns the PHP-compatible bcrypt hash of password.
func u001HashPassword(ctx context.Context, password string) (string, error) {
	hashed, err := hash.Make(ctx, password)
	if err != nil {
		return "", fmt.Errorf("hash the password: %w", err)
	}

	return hashed, nil
}

// u001PasswordValidation is the password rules of every form that sets one.
func u001PasswordValidation(r *web.Request, field *string) validation.FieldRules {
	return rule.Field(field, rule.Required, u001PasswordRule(r), hash.Password, rule.Confirmed)
}

// u001Status flashes a success message that the Inertia page shows.
func u001Status(r *web.Request, message string) *web.Response {
	return web.Back().With("status", message)
}

// u001Unauthorized answers a request that may not change another account, as
// the PHP application's aborts do.
func u001Unauthorized() *web.Response {
	return web.Abort(http.StatusForbidden)
}
