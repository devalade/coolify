package middleware

import (
	"slices"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/web"

	"app/internal/stripe"
	"app/internal/teamscope"
	"app/models"
	"app/services"
)

// u25AllowedPrefixes are the pages and actions that Livewire serves through
// its single livewire/update endpoint in the PHP application, which the PHP
// middleware always lets through. The Go application gives them paths of their
// own, so the same account basics stay reachable here.
var u25AllowedPrefixes = []string{
	"profile/",
	"user/",
	"passkeys/",
	"admin/",
	"invitations",
	// The activity monitor of the onboarding validation step polls here.
	"activity/",
}

// u25AllowedPaths are the Go-only paths that serve what a Livewire update
// served in PHP: the billing actions an unpaid team needs, the team switcher,
// and the helpers of the navbar.
var u25AllowedPaths = []string{
	"subscription/status",
	"subscription/portal",
	"subscription/checkout",
	"select-team",
	"team/switch",
	"help",
	"deployments",
	"search",
	"whats-new",
	"whats-new/read",
}

// U25SubscriptionGate sends a signed-in user of Coolify Cloud to the pricing
// page while the team of the session has no paid plan, as the cloud half of
// DecideWhatToDoWithUser does. A self-hosted instance never enforces billing.
type U25SubscriptionGate struct{}

// Handle lets the request through, or redirects to verify the email address or
// to subscribe.
func (U25SubscriptionGate) Handle(r *web.Request, next web.Next) *web.Response {
	if auth.ID(r) == "" {
		return next(r)
	}
	user := models.CurrentUser(r.Context())
	if user == nil {
		return next(r)
	}
	billing := services.From(r).Billing
	if !billing.IsCloud() {
		return next(r)
	}

	// A magic link logs in for the invited account itself.
	if r.RouteIs("auth.link", "auth.link.accept") {
		return next(r)
	}

	path := strings.TrimPrefix(r.URL.Path, "/")

	// Instance admins reach settings and admin routes whatever their plan. The
	// path check also covers the settings actions that have no route name.
	if r.RouteIs("settings.*") || path == "settings" || strings.HasPrefix(path, "settings/") || path == "admin" {
		admin, err := user.IsInstanceAdmin(r)
		if err != nil {
			return web.Fail(err)
		}
		if admin {
			return next(r)
		}
	}

	if user.EmailVerifiedAt == nil {
		// Only the pages of allowedPathsForInvalidAccounts() and the verify
		// routes: the account prefixes of the unsubscribed branch do not apply.
		if path == "verify" || r.RouteIs("verify.verify") ||
			slices.Contains(stripe.AllowedPathsForInvalidAccounts(), path) || path == "email/verification-notification" {
			return next(r)
		}

		return web.RedirectRoute("verify.email")
	}

	teamID, ok := teamscope.U006SessionTeamID(r)
	if !ok {
		// The team selection runs first; nothing is billed without a team.
		return next(r)
	}

	active, err := billing.IsSubscriptionActive(r, teamID)
	if err != nil {
		return web.Fail(err)
	}
	grace, err := billing.IsSubscriptionOnGracePeriod(r, teamID)
	if err != nil {
		return web.Fail(err)
	}

	if !active && !grace {
		if u25Allowed(path, stripe.AllowedPathsForUnsubscribedAccounts(), u25AllowedPaths) {
			return next(r)
		}

		return web.RedirectRoute("subscription.index")
	}

	boarding, err := u25ShowBoarding(r, user, teamID)
	if err != nil {
		return web.Fail(err)
	}
	if boarding && !u25Allowed(path, stripe.AllowedPathsForBoardingAccounts(), u25AllowedPaths) && !strings.HasPrefix(path, "onboarding") {
		return web.RedirectRoute("onboarding")
	}

	// A verified user has no business on the verify page.
	if path == "verify" {
		return web.Redirect("/")
	}

	if active && r.RouteIs("subscription.index") {
		return web.Redirect("/")
	}

	return next(r)
}

// u25ShowBoarding is showBoarding(): the team of the session still has its
// onboarding to finish, outside a local development instance and for anyone but
// a plain member.
func u25ShowBoarding(r *web.Request, user *models.User, teamID int64) (bool, error) {
	if config.From(r).App.Env == "local" {
		return false, nil
	}

	role, err := user.RoleInTeam(r, teamID)
	if err != nil {
		return false, err
	}
	if role.IsMember() {
		return false, nil
	}

	team, err := teamscope.U006Team(r, teamID)
	if err != nil {
		return false, err
	}

	return team.ShowBoarding, nil
}

// u25Allowed reports whether a path may open without a paid plan.
func u25Allowed(path string, lists ...[]string) bool {
	for _, list := range lists {
		if slices.Contains(list, path) {
			return true
		}
	}

	for _, prefix := range u25AllowedPrefixes {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}

	return false
}
