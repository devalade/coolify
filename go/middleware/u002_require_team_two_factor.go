package middleware

import (
	"fmt"
	"net/http"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/models"
)

// u002SessionTeamKey is the session key of the active team, as the PHP
// application stores it.
const u002SessionTeamKey = "currentTeam"

// u002AllowedPathsForTwoFactorSetup is allowedPathsForTwoFactorSetup(): the
// paths a member needs while they configure the second factor their team
// requires.
var u002AllowedPathsForTwoFactorSetup = map[string]bool{
	"two-factor-required":                      true,
	"two-factor-required/switch-team":          true,
	"two-factor-challenge":                     true,
	"logout":                                   true,
	"user/confirm-password":                    true,
	"user/confirmed-password-status":           true,
	"passkeys/confirm":                         true,
	"passkeys/confirm/options":                 true,
	"user/two-factor-authentication":           true,
	"user/confirmed-two-factor-authentication": true,
	"user/two-factor-qr-code":                  true,
	"user/two-factor-secret-key":               true,
	"user/two-factor-recovery-codes":           true,
}

// U002RequireTeamTwoFactor is RequireTeamTwoFactor: a signed-in member without a
// confirmed second factor whose active team requires one is sent to the setup
// page, or refused when they asked for JSON.
type U002RequireTeamTwoFactor struct{}

// Handle sends the member to the setup page while their team requires 2FA.
func (U002RequireTeamTwoFactor) Handle(r *web.Request, next web.Next) *web.Response {
	// Webhook routes run without auth.Session, so no guard exists there.
	if auth.ID(r) == "" {
		return next(r)
	}

	user := models.CurrentUser(r.Context())
	// A member who must set a password first stays on the password page: they
	// need a known password to confirm the setup.
	if user == nil || user.TwoFactorConfirmedAt != nil || user.ForcePasswordReset {
		return next(r)
	}

	teamID, hasTeam := r.Session().Value[int64](u002SessionTeamKey + ".id")
	if !hasTeam || u002AllowedPathsForTwoFactorSetup[strings.TrimPrefix(r.URL.Path, "/")] {
		return next(r)
	}

	// Read the flag from the database: the session can hold a team from before
	// the switch changed it.
	required, err := db.Table("teams").WhereEq("id", teamID).Value[bool](r, "is_two_factor_required")
	if err != nil {
		return web.Fail(fmt.Errorf("read the two-factor requirement of team %d: %w", teamID, err))
	}
	if !required {
		return next(r)
	}

	if r.ExpectsJSON() {
		return web.Fail(&web.Error{
			Status:  http.StatusForbidden,
			Message: "Your team requires two-factor authentication. Configure it to continue.",
		})
	}

	return web.RedirectRoute("two-factor.required")
}
