package subscriptionui

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/handlers/profile"
	"app/internal/serverchecks"
	"app/internal/stripe"
	"app/models"
)

// u25Refund is what the plan page learns from Stripe after it opened: whether
// the latest payment can still be refunded, and when the period ends.
type u25Refund struct {
	Eligible        bool    `json:"eligible"`
	DaysRemaining   int     `json:"daysRemaining"`
	AlreadyUsed     bool    `json:"alreadyUsed"`
	NextBillingDate *string `json:"nextBillingDate"`
}

// Show answers GET /subscription: the plan, the server limit, and the cancel
// and refund controls of a team that has a subscription row.
func Show(r *web.Request) *web.Response {
	page, failure := u25Load(r, true)
	if failure != nil {
		return failure
	}
	if page.role.IsMember() {
		return web.RedirectRoute("dashboard")
	}
	if denied := page.admin(); denied != nil {
		return denied
	}

	subscription, err := stripe.TeamSubscription(r, page.team.ID)
	if err != nil {
		return web.Fail(err)
	}
	if subscription == nil {
		return web.RedirectRoute("subscription.index")
	}

	asks, err := profile.U25AsksPassword(r, page.user)
	if err != nil {
		return web.Fail(err)
	}

	servers, err := u25Servers(r, page.team.ID)
	if err != nil {
		return web.Fail(err)
	}
	limit := serverchecks.TeamServerLimit(false, page.team.ID, page.team.CustomServerLimit)
	overflow := servers.managed > limit
	excess := 0
	if overflow {
		excess = servers.managed - limit
	}

	plan := page.billing.PlanType(*subscription)
	props := inertia.Props{
		"team":       map[string]any{"id": page.team.ID, "name": page.team.Name},
		"configured": page.billing.IsStripe(),
		"plan": map[string]any{
			"type":              plan,
			"interval":          page.billing.BillingInterval(*subscription),
			"cancelAtPeriodEnd": subscription.StripeCancelAtPeriodEnd,
		},
		"servers": map[string]any{
			"active":   servers.listed,
			"managed":  servers.managed,
			"paid":     limit,
			"overflow": overflow,
			"excess":   excess,
		},
		"limits":       map[string]any{"min": stripe.MinServerLimit, "max": stripe.MaxServerLimit},
		"asksPassword": asks,
		"contactUrl":   u25ContactURL,
		"refund": inertia.Defer(func(ctx context.Context) (u25Refund, error) {
			return u25RefundState(ctx, page.billing, *page.team, subscription), nil
		}),
	}

	return inertia.Render("Subscription/Show", props)
}

// u25RefundState is checkRefundEligibility: the Stripe lookups run after the
// page rendered, and a failed lookup reads as "not eligible".
func u25RefundState(ctx context.Context, billing *stripe.Billing, team models.Team, subscription *models.Subscription) u25Refund {
	state := u25Refund{}
	if subscription.StripeSubscriptionID == nil || *subscription.StripeSubscriptionID == "" {
		return state
	}
	state.AlreadyUsed = subscription.StripeRefundedAt != nil

	eligibility, err := billing.CheckRefundEligibility(ctx, team)
	if err != nil {
		slog.WarnContext(ctx, "Refund eligibility check failed", "team_id", team.ID, "error", err)

		return state
	}
	state.Eligible = eligibility.Eligible
	state.DaysRemaining = eligibility.DaysRemaining
	if eligibility.CurrentPeriodEnd != nil && *eligibility.CurrentPeriodEnd > 0 {
		date := time.Unix(*eligibility.CurrentPeriodEnd, 0).UTC().Format("Jan 2, 2006")
		state.NextBillingDate = &date
	}

	return state
}

type u25ServerCounts struct {
	listed  int
	managed int
}

// u25Servers counts the servers of a team. A server another instance took over
// is only an archive and does not use a slot.
func u25Servers(ctx context.Context, teamID int64) (u25ServerCounts, error) {
	servers, err := model.Query[models.Server]().WhereEq("team_id", teamID).Get(ctx)
	if err != nil {
		return u25ServerCounts{}, fmt.Errorf("list the servers of team %d: %w", teamID, err)
	}

	counts := u25ServerCounts{listed: len(servers)}
	for index := range servers {
		if !servers[index].IsTransferredAway() {
			counts.managed++
		}
	}

	return counts, nil
}

// Index answers GET /subscription/new: the pricing page of a team without a
// paid plan. A team that pays goes to its plan page.
func Index(r *web.Request) *web.Response {
	page, failure := u25Load(r, true)
	if failure != nil {
		return failure
	}

	subscription, err := stripe.TeamSubscription(r, page.team.ID)
	if err != nil {
		return web.Fail(err)
	}
	if subscription != nil {
		active, err := page.billing.IsSubscriptionActive(r, page.team.ID)
		if err != nil {
			return web.Fail(err)
		}
		if active {
			return web.RedirectRoute("subscription.show")
		}
	}

	admin, err := u25AdminFromSession(r, page)
	if err != nil {
		return web.Fail(err)
	}

	return inertia.Render("Subscription/Index", inertia.Props{
		"team":       map[string]any{"id": page.team.ID, "name": page.team.Name},
		"canManage":  admin,
		"checking":   subscription != nil,
		"contactUrl": u25ContactURL,
	})
}

// u25RootUserID is the id of the root user: Auth::id() === 0 in PHP.
const u25RootUserID int64 = 0

// u25AdminFromSession is isAdminFromSession: the root user, an admin of the
// root team, or an admin of the team of the session.
func u25AdminFromSession(r *web.Request, page *u25Page) (bool, error) {
	if page.user.ID == u25RootUserID || page.role.IsAdmin() {
		return true, nil
	}

	return page.user.IsInstanceAdmin(r)
}
