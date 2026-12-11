// Package subscriptionui serves the Coolify Cloud billing screens: the plan
// page of a paying team, the pricing page of a team without a plan, and the
// billing actions behind them. App\Livewire\Subscription does the same in the
// PHP application. Self-hosted instances have none of it.
package subscriptionui

import (
	"fmt"
	"log/slog"
	"net/http"

	"go.laravel.com/inertia"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/stripe"
	"app/internal/teamscope"
	"app/models"
	"app/services"
)

const (
	u25ToastSuccess = "success"
	u25ToastError   = "error"

	// u25ContactURL is config('constants.urls.contact'), a fixed value.
	u25ContactURL = "https://coolify.io/docs/contact"
)

// u25Page is what every billing request needs: the user, the team of the
// session, the role of the user in it, and the billing client.
type u25Page struct {
	user    *models.User
	team    *models.Team
	role    models.Role
	billing *stripe.Billing
}

// u25Load reads the user and the team of the session. A guest goes to the
// login and a session without a team to the team picker. Self-hosted
// instances have no billing: a page goes to the dashboard, an action is not
// found.
func u25Load(r *web.Request, isPage bool) (*u25Page, *web.Response) {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return nil, web.RedirectRoute("login")
	}
	billing := services.From(r).Billing
	if !billing.IsCloud() {
		if isPage {
			return nil, web.RedirectRoute("dashboard")
		}

		return nil, web.Abort(http.StatusNotFound)
	}
	teamID, ok := teamscope.U006SessionTeamID(r)
	if !ok {
		return nil, web.RedirectRoute("team.select")
	}
	team, err := teamscope.U006Team(r, teamID)
	if err != nil {
		return nil, web.Fail(err)
	}
	role, err := user.RoleInTeam(r, teamID)
	if err != nil {
		return nil, web.Fail(err)
	}

	return &u25Page{user: user, team: team, role: role, billing: billing}, nil
}

// admin is abort_unless(isAdminOfTeam): only admins and owners of the team
// of the session manage its billing.
func (p *u25Page) admin() *web.Response {
	if !p.role.IsAdmin() {
		return web.Abort(http.StatusForbidden)
	}

	return nil
}

// u25TeamRequest carries the team a page was opened for. PHP locks it at mount
// and refuses the action when the session moved to another team since.
type u25TeamRequest struct {
	TeamID int64 `json:"teamId"`
}

// authorizeTeam refuses a request whose page belonged to another team than the one
// the session works in now.
func (p *u25Page) authorizeTeam(teamID int64) *web.Response {
	if teamID != p.team.ID {
		return web.Abort(http.StatusForbidden)
	}

	return p.admin()
}

func u25Toast(r *web.Request, kind, message string) {
	inertia.Flash(r, "toast", map[string]string{"type": kind, "message": message})
}

// audit is auditSubscriptionChange: the event of a billing change the user
// made, with the team and the subscription it touched. A failed audit write
// never undoes a change that already happened at Stripe.
func (p *u25Page) audit(r *web.Request, action string, extra map[string]any) {
	subscription, err := stripe.TeamSubscription(r, p.team.ID)
	if err != nil {
		slog.WarnContext(r, "Audit of a subscription change skipped", "action", action, "error", err)

		return
	}
	context := map[string]any{
		"team_id":   p.team.ID,
		"resource":  "subscription",
		"team_name": p.team.Name,
	}
	if subscription != nil {
		context["subscription_id"] = subscription.ID
	}
	for key, value := range extra {
		context[key] = value
	}
	audit.LogRequest(r, "ui.subscription."+action, context, models.AuditLevelInfo)
}

// u25ContactMessage is the failure text that points the user to support.
func u25ContactMessage(what string) string {
	return fmt.Sprintf("Something went wrong with the %s. Please contact us at %s.", what, u25ContactURL)
}
