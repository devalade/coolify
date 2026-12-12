package feature_test

import (
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/queuetest"

	"app/internal/stripe"
	"app/internal/teamscope"
	"app/jobs"
	"app/models"
	"app/services"
)

// A team that pays opens its plan page; only its admins and owners do.
func TestU25PlanPageIsForAdminsOfTheirOwnTeam(t *testing.T) {
	app := u25App(t, nil)
	app.stripe.forPaidTeam()

	// Jane owns team 10 and Dana administers it: both see team 10's plan.
	for name, user := range map[string]*models.User{"owner": app.jane, "admin": app.dana} {
		page := app.client.ActingAs(user).Get("/subscription").AssertOK().AssertInertia("Subscription/Show")
		page.AssertProp("team.id", u25PaidTeam)
		page.AssertProp("team.name", "Team A")
		page.AssertProp("configured", true)
		page.AssertProp("plan.type", "dynamic")
		page.AssertProp("plan.interval", "monthly")
		page.AssertProp("servers.active", 3)
		page.AssertProp("servers.paid", 3)
		page.AssertProp("servers.overflow", false)
		page.AssertProp("limits.min", 2)
		page.AssertProp("limits.max", 100)
		page.AssertProp("asksPassword", true)
		page.AssertDeferred("refund").AssertPropMissing("refund")
		if t.Failed() {
			t.Fatalf("%s: plan page", name)
		}
	}

	// The Stripe lookups run after the page, and say how long a refund is possible.
	page := app.client.ActingAs(app.jane).Get("/subscription").AssertOK()
	page.LoadDeferredProps().AssertProp("refund.eligible", true).AssertProp("refund.daysRemaining", 25).AssertProp("refund.alreadyUsed", false)

	// A plain member is sent to the dashboard and reads nothing.
	app.client.WithoutRedirects().ActingAs(app.alex).Get("/subscription").AssertRedirectToRoute("dashboard")

	// Another team sees its own plan, never team 10's.
	other := app.client.ActingAs(app.casey).Get("/subscription").AssertOK()
	other.AssertProp("team.id", u25OtherTeam).AssertProp("team.name", "Team B").AssertProp("servers.active", 1)

	// A guest goes to the login page.
	app.client.WithoutRedirects().Get("/subscription").AssertRedirectToRoute("login")

	// The page carries no Stripe secret.
	body := app.client.ActingAs(app.jane).Get("/subscription").AssertOK().Body
	if strings.Contains(body, u25APIKey) || strings.Contains(body, u25WebhookKey) {
		t.Fatalf("the plan page leaks a Stripe secret")
	}
	pricing := app.client.ActingAs(app.eli).Get("/subscription/new").AssertOK().Body
	if strings.Contains(pricing, u25APIKey) || strings.Contains(pricing, u25WebhookKey) {
		t.Fatalf("the pricing page leaks a Stripe secret")
	}
}

func TestU25PlanPageShowsServerOverflow(t *testing.T) {
	app := u25App(t, nil)
	ctx := app.client.Context()
	if _, err := db.Table("teams").WhereEq("id", u25PaidTeam).Update(ctx, db.Values{"custom_server_limit": 2}); err != nil {
		t.Fatal(err)
	}

	page := app.client.ActingAs(app.jane).Get("/subscription").AssertOK()
	page.AssertProp("servers.paid", 2).AssertProp("servers.overflow", true).AssertProp("servers.excess", 1)
}

// Production builds its billing client from the environment and points it at
// Stripe, not at a test server.
func TestU25BillingIsWiredFromTheEnvironment(t *testing.T) {
	app := u25App(t, nil)
	billing := services.From(app.client.Context()).Billing

	if !billing.IsCloud() || !billing.IsStripe() {
		t.Fatalf("billing cloud=%v stripe=%v, want a cloud instance with Stripe", billing.IsCloud(), billing.IsStripe())
	}
	if billing.Settings.PriceIDMonthly != u25MonthlyID || billing.Settings.PriceIDYearly != u25YearlyID {
		t.Fatalf("price ids = %q, %q", billing.Settings.PriceIDMonthly, billing.Settings.PriceIDYearly)
	}
	if billing.Client.APIKey != u25APIKey {
		t.Fatalf("the Stripe client has no API key from STRIPE_API_KEY")
	}
	// The test pointed the client at its fake; the default is the real API.
	if stripe.NewClient("x").BaseURL != stripe.DefaultBaseURL || stripe.DefaultBaseURL != "https://api.stripe.com" {
		t.Fatalf("the default Stripe endpoint changed")
	}
}

type u25Action struct {
	path string
	body map[string]any
}

func u25Actions(teamID int64) []u25Action {
	return []u25Action{
		{"/subscription/preview", map[string]any{"teamId": teamID, "quantity": 5}},
		{"/subscription/quantity", map[string]any{"teamId": teamID, "quantity": 5}},
		{"/subscription/cancel", map[string]any{"teamId": teamID, "password": u25Password}},
		{"/subscription/cancel-now", map[string]any{"teamId": teamID, "password": u25Password}},
		{"/subscription/cancel-now", map[string]any{"teamId": teamID, "password": u25Password, "refundLatestPayment": true}},
		{"/subscription/refund", map[string]any{"teamId": teamID, "password": u25Password}},
		{"/subscription/resume", map[string]any{"teamId": teamID}},
		{"/subscription/portal", map[string]any{}},
		{"/subscription/status", map[string]any{}},
		{"/subscription/checkout", map[string]any{"type": "dynamic-monthly"}},
	}
}

// Nobody but an admin of the team of the session changes or reads billing, and
// a refused request neither reaches Stripe nor changes a row.
func TestU25ActionsRefuseMembersAndOtherTeams(t *testing.T) {
	app := u25App(t, nil)
	ctx := app.client.Context()
	app.stripe.forPaidTeam()
	queued := queuetest.New(app.client)

	before := u25Subscription(t, ctx, u25PaidTeam)
	otherBefore := u25Subscription(t, ctx, u25OtherTeam)

	// A plain member of team 10.
	for _, action := range u25Actions(u25PaidTeam) {
		app.client.ActingAs(app.alex).From("/subscription").PostJSON(action.path, action.body).AssertForbidden()
	}
	// The owner of team 11 names team 10, or acts for her own team.
	for _, action := range u25Actions(u25PaidTeam) {
		if _, named := action.body["teamId"]; named {
			app.client.ActingAs(app.casey).From("/subscription").PostJSON(action.path, action.body).AssertForbidden()
		}
	}
	// An admin of team 10 whose session works in team 11, where she is a member,
	// reaches neither team.
	// The cookie jar is shared by every client, so each request seeds its session again.
	inTeamB := func() *laraveltest.Client {
		return app.client.ActingAs(app.dana).WithSession(map[string]any{
			teamscope.U006SessionTeamKey: map[string]any{"id": u25OtherTeam, "name": "Team B"},
		})
	}
	for _, teamID := range []int64{u25PaidTeam, u25OtherTeam} {
		for _, action := range u25Actions(teamID) {
			inTeamB().From("/subscription").PostJSON(action.path, action.body).AssertForbidden()
		}
	}
	// With her session back in team 10, where she is an admin, a stale page of
	// team 11 is still refused.
	app.client.ActingAs(app.dana).WithSession(map[string]any{
		teamscope.U006SessionTeamKey: map[string]any{"id": u25PaidTeam, "name": "Team A"},
	}).From("/subscription").
		PostJSON("/subscription/quantity", map[string]any{"teamId": u25OtherTeam, "quantity": 5}).AssertForbidden()
	// A request without the team of the page is refused as well.
	app.client.ActingAs(app.jane).From("/subscription").
		PostJSON("/subscription/quantity", map[string]any{"quantity": 5}).AssertForbidden()

	// A guest is no one.
	for _, action := range u25Actions(u25PaidTeam) {
		status := app.client.WithoutRedirects().PostJSON(action.path, action.body)
		if status.Status != 302 && status.Status != 401 {
			t.Fatalf("guest POST %s = %d, want a redirect or 401", action.path, status.Status)
		}
	}

	// The pages of another team's admin never show team 10, and a member of team
	// 11's page (Dana in team B) is only her dashboard.
	inTeamB().WithoutRedirects().Get("/subscription").AssertRedirectToRoute("dashboard")

	if calls := app.stripe.callCount(); calls != 0 {
		t.Fatalf("refused requests made %d Stripe calls", calls)
	}
	after := u25Subscription(t, ctx, u25PaidTeam)
	if after.StripeCancelAtPeriodEnd || !after.StripeInvoicePaid || after.StripeRefundedAt != nil ||
		after.StripeSubscriptionID == nil || *after.StripeSubscriptionID != *before.StripeSubscriptionID {
		t.Fatalf("team 10 subscription changed: %+v", after)
	}
	if other := u25Subscription(t, ctx, u25OtherTeam); other.StripeCancelAtPeriodEnd || !other.StripeInvoicePaid ||
		*other.StripeSubscriptionID != *otherBefore.StripeSubscriptionID {
		t.Fatalf("team 11 subscription changed: %+v", other)
	}
	if u25ServerLimit(t, ctx, u25PaidTeam) != 3 || u25ServerLimit(t, ctx, u25OtherTeam) != 3 {
		t.Fatalf("a server limit changed")
	}
	queued.AssertNothingPushed()
	if u25AuditCount(t, ctx, "ui.subscription.quantity_updated") != 0 {
		t.Fatalf("a refused request left an audit event")
	}
}

func TestU25ServerLimitChange(t *testing.T) {
	app := u25App(t, nil)
	ctx := app.client.Context()
	app.stripe.forPaidTeam()
	queued := queuetest.New(app.client)
	dana := app.client.ActingAs(app.dana).From("/subscription")

	// The preview asks Stripe what a limit of five servers costs.
	dana.PostJSON("/subscription/preview", map[string]any{"teamId": u25PaidTeam, "quantity": 5}).AssertOK().
		AssertJSONPath("preview.dueNow", 300).
		AssertJSONPath("preview.recurringTotal", 1200).
		AssertJSONPath("preview.unitPrice", 240).
		AssertJSONPath("preview.currency", "USD").
		AssertJSONPath("preview.quantity", 5)

	// Limits outside two to a hundred never reach Stripe.
	for _, quantity := range []int{1, 101} {
		dana.PostJSON("/subscription/preview", map[string]any{"teamId": u25PaidTeam, "quantity": quantity}).AssertOK().AssertJSONMissingPath("preview.dueNow")
		response := dana.PostJSON("/subscription/quantity", map[string]any{"teamId": u25PaidTeam, "quantity": quantity})
		response.AssertRedirectBack()
		if response.Flash[string]("toast.type") != "error" {
			t.Fatalf("quantity %d: toast = %v", quantity, response.Flash[string]("toast.type"))
		}
	}
	if len(app.stripe.callsTo("POST", "/v1/subscriptions/"+u25PaidSubID)) != 0 || u25ServerLimit(t, ctx, u25PaidTeam) != 3 {
		t.Fatalf("an out-of-range limit reached Stripe")
	}

	// The same limit changes nothing.
	dana.PostJSON("/subscription/quantity", map[string]any{"teamId": u25PaidTeam, "quantity": 3}).AssertRedirectBack()
	if len(app.stripe.callsTo("POST", "/v1/subscriptions/"+u25PaidSubID)) != 0 {
		t.Fatalf("an unchanged limit reached Stripe")
	}

	// A paid change updates the item, stores the limit, audits it and checks the servers.
	response := dana.PostJSON("/subscription/quantity", map[string]any{"teamId": u25PaidTeam, "quantity": 5})
	response.AssertRedirectBack()
	if response.Flash[string]("toast.message") != "Server limit updated to 5." {
		t.Fatalf("toast = %q", response.Flash[string]("toast.message"))
	}
	updates := app.stripe.callsTo("POST", "/v1/subscriptions/"+u25PaidSubID)
	if len(updates) != 1 || updates[0].Body.Get("items[0][quantity]") != "5" || updates[0].Body.Get("proration_behavior") != "always_invoice" {
		t.Fatalf("Stripe updates = %+v", updates)
	}
	if u25ServerLimit(t, ctx, u25PaidTeam) != 5 || u25ServerLimit(t, ctx, u25OtherTeam) != 3 {
		t.Fatalf("limits after the change = %d and %d", u25ServerLimit(t, ctx, u25PaidTeam), u25ServerLimit(t, ctx, u25OtherTeam))
	}
	if u25AuditCount(t, ctx, "ui.subscription.quantity_updated") != 1 {
		t.Fatalf("no audit event for the change")
	}
	queued.AssertPushed(func(job queuetest.Job[jobs.ServerLimitCheck]) bool { return job.Job.Team.ID == u25PaidTeam })

	// An unpaid proration invoice reverts the change and keeps the old limit.
	app.stripe.answer("POST", "/v1/subscriptions/"+u25PaidSubID, `{"id":"`+u25PaidSubID+`","latest_invoice":{"id":"in_open","status":"open"}}`)
	app.stripe.answer("POST", "/v1/invoices/in_open/void", `{}`)
	failed := dana.PostJSON("/subscription/quantity", map[string]any{"teamId": u25PaidTeam, "quantity": 8})
	failed.AssertRedirectBack()
	if !strings.Contains(failed.Flash[string]("toast.message"), "Payment failed") || u25ServerLimit(t, ctx, u25PaidTeam) != 5 {
		t.Fatalf("failed change: toast %q, limit %d", failed.Flash[string]("toast.message"), u25ServerLimit(t, ctx, u25PaidTeam))
	}
	if len(app.stripe.callsTo("POST", "/v1/invoices/in_open/void")) != 1 {
		t.Fatalf("the unpaid invoice was not voided")
	}
}

func TestU25CancelAndResumeNeedThePassword(t *testing.T) {
	app := u25App(t, nil)
	ctx := app.client.Context()
	app.stripe.forPaidTeam()
	jane := app.client.ActingAs(app.jane).From("/subscription")

	// A wrong password changes nothing at Stripe.
	jane.PostJSON("/subscription/cancel", map[string]any{"teamId": u25PaidTeam, "password": "wrong"}).AssertInvalid("password")
	jane.PostJSON("/subscription/cancel", map[string]any{"teamId": u25PaidTeam}).AssertInvalid("password")
	if app.stripe.callCount() != 0 || u25Subscription(t, ctx, u25PaidTeam).StripeCancelAtPeriodEnd {
		t.Fatalf("a cancellation went through without the password")
	}

	jane.PostJSON("/subscription/cancel", map[string]any{"teamId": u25PaidTeam, "password": u25Password}).AssertRedirectBack()
	calls := app.stripe.callsTo("POST", "/v1/subscriptions/"+u25PaidSubID)
	if len(calls) != 1 || calls[0].Body.Get("cancel_at_period_end") != "true" {
		t.Fatalf("Stripe calls = %+v", calls)
	}
	if !u25Subscription(t, ctx, u25PaidTeam).StripeCancelAtPeriodEnd || u25AuditCount(t, ctx, "ui.subscription.cancellation_scheduled") != 1 {
		t.Fatalf("the cancellation was not recorded")
	}
	if u25Subscription(t, ctx, u25OtherTeam).StripeCancelAtPeriodEnd {
		t.Fatalf("team 11 was cancelled too")
	}

	// A team that is cancelling shows Resume and can resume without a password.
	app.client.ActingAs(app.jane).Get("/subscription").AssertOK().AssertProp("plan.cancelAtPeriodEnd", true)
	jane.PostJSON("/subscription/resume", map[string]any{"teamId": u25PaidTeam}).AssertRedirectBack()
	if u25Subscription(t, ctx, u25PaidTeam).StripeCancelAtPeriodEnd || u25AuditCount(t, ctx, "ui.subscription.resumed") != 1 {
		t.Fatalf("the subscription did not resume")
	}
}

func TestU25CancelImmediatelyEndsTheSubscription(t *testing.T) {
	app := u25App(t, nil)
	ctx := app.client.Context()
	app.stripe.forPaidTeam()
	jane := app.client.ActingAs(app.jane).From("/subscription")

	jane.PostJSON("/subscription/cancel-now", map[string]any{"teamId": u25PaidTeam, "password": "wrong"}).AssertInvalid("password")
	jane.PostJSON("/subscription/cancel-now", map[string]any{"teamId": u25PaidTeam, "password": u25Password, "deleteAccount": true}).AssertInvalid("deleteAccount")
	if app.stripe.callCount() != 0 {
		t.Fatalf("a refused cancellation reached Stripe")
	}

	jane.PostJSON("/subscription/cancel-now", map[string]any{"teamId": u25PaidTeam, "password": u25Password}).
		AssertRedirectToRoute("subscription.index")
	if len(app.stripe.callsTo("DELETE", "/v1/subscriptions/"+u25PaidSubID)) != 1 || len(app.stripe.callsTo("POST", "/v1/refunds")) != 0 {
		t.Fatalf("Stripe calls: %+v", app.stripe.calls)
	}
	subscription := u25Subscription(t, ctx, u25PaidTeam)
	if subscription.StripeInvoicePaid || subscription.StripeSubscriptionID != nil || subscription.StripeFeedback == nil ||
		*subscription.StripeFeedback != "Cancelled immediately by user" {
		t.Fatalf("subscription after the cancellation: %+v", subscription)
	}
	// The servers of team 10 stop; those of team 11 keep running.
	usable, err := db.Table("server_settings").WhereEq("server_id", 10).Value[bool](ctx, "is_usable")
	if err != nil || usable {
		t.Fatalf("server 10 usable = %v (%v), want false", usable, err)
	}
	if usable, _ := db.Table("server_settings").WhereEq("server_id", 20).Value[bool](ctx, "is_usable"); !usable {
		t.Fatalf("the server of team 11 was stopped")
	}
	if u25AuditCount(t, ctx, "ui.subscription.cancelled") != 1 {
		t.Fatalf("no audit event for the cancellation")
	}

	// The team now has no plan, so the plan page sends it to pricing.
	app.client.WithoutRedirects().ActingAs(app.jane).Get("/subscription").AssertRedirectToRoute("subscription.index")
}

func TestU25RefundCancelsAndRefundsOnce(t *testing.T) {
	app := u25App(t, nil)
	ctx := app.client.Context()
	app.stripe.forPaidTeam()
	jane := app.client.ActingAs(app.jane).From("/subscription")

	jane.PostJSON("/subscription/refund", map[string]any{"teamId": u25PaidTeam, "password": "wrong"}).AssertInvalid("password")
	if app.stripe.callCount() != 0 {
		t.Fatalf("a refused refund reached Stripe")
	}

	// The refund can ride on the immediate cancellation as well.
	jane.PostJSON("/subscription/cancel-now", map[string]any{"teamId": u25PaidTeam, "password": u25Password, "refundLatestPayment": true}).
		AssertRedirectToRoute("subscription.index")
	refunds := app.stripe.callsTo("POST", "/v1/refunds")
	if len(refunds) != 1 || refunds[0].Body.Get("payment_intent") != "pi_1" {
		t.Fatalf("refunds = %+v", refunds)
	}
	subscription := u25Subscription(t, ctx, u25PaidTeam)
	if subscription.StripeRefundedAt == nil || subscription.StripeInvoicePaid || u25AuditCount(t, ctx, "ui.subscription.refunded") != 1 {
		t.Fatalf("subscription after the refund: %+v", subscription)
	}

	// Each team is refunded once: the team has no plan now, so the gate sends
	// another request to pricing before it reaches Stripe.
	app.client.WithoutRedirects().ActingAs(app.jane).From("/subscription").
		PostJSON("/subscription/refund", map[string]any{"teamId": u25PaidTeam, "password": u25Password}).AssertRedirectToRoute("subscription.index")
	if len(app.stripe.callsTo("POST", "/v1/refunds")) != 1 {
		t.Fatalf("the team was refunded twice")
	}
	if refunds[0].IdempotencyKey != "refund-pi_1" {
		t.Fatalf("refund idempotency key = %q", refunds[0].IdempotencyKey)
	}
}

// A team that refunded once and pays again (new subscription, invoice paid) is
// not refunded a second time: the check reaches the refund guard itself.
func TestU25RefundIsUsedOncePerTeam(t *testing.T) {
	app := u25App(t, nil)
	ctx := app.client.Context()
	app.stripe.forPaidTeam()
	app.stripe.answer("GET", "/v1/subscriptions/sub_u25_again", u25ActiveSubscription("sub_u25_again", 3, u25PaidTeam))

	refundedAt := time.Now().UTC().Add(-72 * time.Hour)
	if _, err := db.Table("subscriptions").WhereEq("team_id", u25PaidTeam).Update(ctx, db.Values{
		"stripe_subscription_id": "sub_u25_again", "stripe_invoice_paid": true, "stripe_refunded_at": refundedAt,
	}); err != nil {
		t.Fatalf("mark the team as refunded and paying again: %v", err)
	}

	team, err := model.Find[models.Team](ctx, u25PaidTeam)
	if err != nil {
		t.Fatalf("load the team: %v", err)
	}
	billing := services.From(ctx).Billing
	eligibility, err := billing.CheckRefundEligibility(ctx, team)
	if err != nil || eligibility.Eligible || eligibility.Reason != "A refund has already been processed for this team." {
		t.Fatalf("eligibility = %+v, %v", eligibility, err)
	}
	result, err := billing.Refund(ctx, team)
	if err != nil || result.Success || result.Error != "A refund has already been processed for this team." {
		t.Fatalf("refund result = %+v, %v", result, err)
	}

	// The team pays, so the gate lets the request reach the handler.
	app.client.ActingAs(app.jane).From("/subscription").
		PostJSON("/subscription/refund", map[string]any{"teamId": u25PaidTeam, "password": u25Password}).AssertRedirectBack()
	if len(app.stripe.callsTo("POST", "/v1/refunds")) != 0 {
		t.Fatalf("a team that was refunded before reached the refund call")
	}
}

func TestU25RefundOutsideTheWindowIsRefused(t *testing.T) {
	app := u25App(t, nil)
	app.stripe.forPaidTeam()
	app.stripe.answer("GET", "/v1/subscriptions/"+u25PaidSubID, `{"id":"`+u25PaidSubID+`","status":"active","start_date":1700000000,"current_period_end":4102444800}`)

	app.client.ActingAs(app.jane).Get("/subscription").LoadDeferredProps().AssertProp("refund.eligible", false)
	app.client.ActingAs(app.jane).From("/subscription").
		PostJSON("/subscription/refund", map[string]any{"teamId": u25PaidTeam, "password": u25Password}).AssertRedirectBack()
	if len(app.stripe.callsTo("POST", "/v1/refunds")) != 0 {
		t.Fatalf("a refund outside the window reached Stripe")
	}
}

func TestU25PortalCheckoutAndStatus(t *testing.T) {
	app := u25App(t, nil)
	ctx := app.client.Context()
	app.stripe.forPaidTeam()

	// The billing portal opens for the customer of the session team only.
	app.client.ActingAs(app.jane).From("/subscription").PostJSON("/subscription/portal", map[string]any{}).
		AssertRedirect("https://billing.stripe.test/session/abc")
	portal := app.stripe.callsTo("POST", "/v1/billing_portal/sessions")
	if len(portal) != 1 || portal[0].Body.Get("customer") != u25PaidCustomer {
		t.Fatalf("portal calls = %+v", portal)
	}

	// Team 12 has a customer but no plan. Checkout needs a price and an admin.
	app.stripe.answer("GET", "/v1/subscriptions", `{"data":[],"has_more":false}`)
	app.stripe.answer("GET", "/v1/checkout/sessions", `{"data":[],"has_more":false}`)
	app.stripe.answer("POST", "/v1/checkout/sessions", `{"id":"cs_1","url":"https://checkout.stripe.test/pay/cs_1"}`)
	eli := app.client.ActingAs(app.eli).From("/subscription/new")

	eli.PostJSON("/subscription/checkout", map[string]any{"type": "dynamic-yearly"}).AssertRedirect("https://checkout.stripe.test/pay/cs_1")
	sessions := app.stripe.callsTo("POST", "/v1/checkout/sessions")
	if len(sessions) != 1 || sessions[0].Body.Get("line_items[0][price]") != u25YearlyID || sessions[0].Body.Get("customer") != "cus_u25_lapsed" ||
		sessions[0].Body.Get("subscription_data[metadata][team_id]") != "12" {
		t.Fatalf("checkout sessions = %+v", sessions)
	}

	// A team that already pays is told so, without a Stripe call.
	app.client.ActingAs(app.jane).From("/subscription").PostJSON("/subscription/checkout", map[string]any{"type": "dynamic-monthly"}).AssertRedirectBack()
	if len(app.stripe.callsTo("POST", "/v1/checkout/sessions")) != 1 {
		t.Fatalf("a paying team started a second checkout")
	}

	// Stripe reports that team 12 now pays four servers: the row follows.
	app.stripe.answer("GET", "/v1/customers/cus_u25_lapsed", `{"id":"cus_u25_lapsed"}`)
	app.stripe.answer("GET", "/v1/subscriptions", `{"data":[`+u25ActiveSubscription("sub_u25_new", 4, u25UnpaidTeam)+`],"has_more":false}`)
	queued := queuetest.New(app.client)
	eli.PostJSON("/subscription/status", map[string]any{}).AssertOK().
		AssertJSONPath("state", "active").AssertJSONPath("redirect", "/subscription")
	subscription := u25Subscription(t, ctx, u25UnpaidTeam)
	if !subscription.StripeInvoicePaid || subscription.StripeSubscriptionID == nil || *subscription.StripeSubscriptionID != "sub_u25_new" {
		t.Fatalf("team 12 subscription: %+v", subscription)
	}
	if u25ServerLimit(t, ctx, u25UnpaidTeam) != 4 || u25ServerLimit(t, ctx, u25PaidTeam) != 3 {
		t.Fatalf("limits = %d and %d", u25ServerLimit(t, ctx, u25UnpaidTeam), u25ServerLimit(t, ctx, u25PaidTeam))
	}
	queued.AssertPushed(func(job queuetest.Job[jobs.ServerLimitCheck]) bool { return job.Job.Team.ID == u25UnpaidTeam })
	// A team that pays never sees pricing again, as isSubscriptionActive does in PHP.
	app.client.WithoutRedirects().ActingAs(app.eli).Get("/subscription/new").AssertRedirect("/")

	// A stored customer with no Stripe subscriptions reads as cancelled.
	app.stripe.answer("GET", "/v1/customers/cus_u25_grace", `{"id":"cus_u25_grace"}`)
	app.stripe.answer("GET", "/v1/subscriptions", `{"data":[],"has_more":false}`)
	app.client.ActingAs(app.fay).From("/subscription/new").PostJSON("/subscription/status", map[string]any{}).AssertOK().AssertJSONPath("state", "cancelled")
}

func TestU25PricingPageIsForAdminsOnly(t *testing.T) {
	app := u25App(t, nil)

	app.client.ActingAs(app.eli).Get("/subscription/new").AssertOK().AssertInertia("Subscription/Index").
		AssertProp("canManage", true).AssertProp("checking", true).AssertProp("team.id", u25UnpaidTeam)
	// A member of the team only sees the permission notice, and manages nothing.
	gus := app.client.ActingAs(app.gus)
	gus.Get("/subscription/new").AssertOK().AssertProp("canManage", false)
	for _, path := range []string{"/subscription/checkout", "/subscription/status", "/subscription/portal"} {
		gus.From("/subscription/new").PostJSON(path, map[string]any{"type": "dynamic-monthly"}).AssertForbidden()
	}
	if app.stripe.callCount() != 0 {
		t.Fatalf("a member reached Stripe")
	}
	// A team that pays goes home.
	app.client.WithoutRedirects().ActingAs(app.jane).Get("/subscription/new").AssertRedirect("/")
}

// The cloud gate sends a team without a paid plan to the pricing page, and a
// self-hosted instance never enforces billing.
func TestU25GateSendsUnpaidCloudTeamsToPricing(t *testing.T) {
	app := u25App(t, nil)
	eli := app.client.WithoutRedirects().ActingAs(app.eli)

	eli.Get("/").AssertRedirectToRoute("subscription.index")
	eli.Get("/projects").AssertRedirectToRoute("subscription.index")
	eli.Get("/subscription").AssertRedirectToRoute("subscription.index")
	// Pricing, the account pages and the logout stay open.
	eli.Get("/subscription/new").AssertOK()
	eli.Get("/profile/appearance").AssertOK()
	eli.Post("/logout", nil).AssertStatus(302)

	// A team inside its paid period, and a paying team, work normally.
	app.client.WithoutRedirects().ActingAs(app.fay).Get("/").AssertOK()
	app.client.WithoutRedirects().ActingAs(app.jane).Get("/").AssertOK()
	// The root team never needs a plan.
	app.client.WithoutRedirects().ActingAs(app.root).Get("/").AssertOK()

	// An unverified account verifies first.
	app.client.WithoutRedirects().ActingAs(app.pat).Get("/").AssertRedirectToRoute("verify.email")

	// The navbar entry follows the plan: pricing for Eli, plan for Jane.
	app.client.ActingAs(app.eli).Get("/subscription/new").AssertProp("shell.billingLink", "/subscription/new")
	app.client.ActingAs(app.jane).Get("/").AssertProp("shell.billingLink", "/subscription")
	app.client.ActingAs(app.alex).Get("/").AssertProp("shell.billingLink", "")
}

// An unpaid cloud team may open only the pricing and account pages: paid
// actions of every kind go to pricing, and so do the billing actions of the
// plan page. An instance admin still reaches the settings.
func TestU25GateAllowListForAnUnpaidTeam(t *testing.T) {
	app := u25App(t, nil)
	ctx := app.client.Context()
	eli := app.client.WithoutRedirects().ActingAs(app.eli)

	eli.Post("/project/p1/environment/e1/application/a1/preview-deployments/1/deploy", nil).AssertRedirectToRoute("subscription.index")
	eli.PostJSON("/projects", map[string]any{"name": "Shop"}).AssertRedirectToRoute("subscription.index")
	eli.PatchJSON("/canvas/api/projects/canvas/positions", map[string]any{"positions": []any{}}).AssertRedirectToRoute("subscription.index")
	eli.PostJSON("/subscription/quantity", map[string]any{"quantity": 5}).AssertRedirectToRoute("subscription.index")
	eli.PostJSON("/subscription/refund", map[string]any{"teamId": u25UnpaidTeam, "password": u25Password}).AssertRedirectToRoute("subscription.index")

	// Eli also owns the instance: the settings open whatever the plan of the session team.
	eli.Get("/settings").AssertRedirectToRoute("subscription.index")
	now := time.Now().UTC()
	if err := db.Table("team_user").Insert(ctx, db.Values{"team_id": 0, "user_id": app.eli.ID, "role": "admin", "created_at": now, "updated_at": now}); err != nil {
		t.Fatalf("make the user an instance admin: %v", err)
	}
	eli.Get("/settings").AssertOK()
}

// An unverified account reaches only the verify pages and the logout. The
// account prefixes of the unpaid branch do not apply to it.
func TestU25GateKeepsUnverifiedAccountsOnTheVerifyPages(t *testing.T) {
	app := u25App(t, nil)
	pat := app.client.WithoutRedirects().ActingAs(app.pat)

	pat.Get("/invitations/x").AssertRedirectToRoute("verify.email")
	pat.Get("/profile").AssertRedirectToRoute("verify.email")
	pat.Get("/profile/appearance").AssertRedirectToRoute("verify.email")
	pat.Get("/verify").AssertOK()
	pat.Post("/email/verification-notification", nil).AssertStatus(302)
}

// A verified account has no business on the verify page; a paid one goes home.
func TestU25GateSendsVerifiedAccountsAwayFromVerify(t *testing.T) {
	app := u25App(t, nil)

	app.client.WithoutRedirects().ActingAs(app.jane).Get("/verify").AssertRedirect("/")
}

// A team that has not finished the onboarding is sent there on Cloud, but a
// plain member, an unpaid team's account pages and the wizard itself are not.
func TestU25GateSendsUnboardedTeamsToOnboarding(t *testing.T) {
	app := u25App(t, nil)
	ctx := app.client.Context()
	if _, err := db.Table("teams").WhereEq("id", u25PaidTeam).Update(ctx, db.Values{"show_boarding": true}); err != nil {
		t.Fatalf("start the onboarding: %v", err)
	}

	jane := app.client.WithoutRedirects().ActingAs(app.jane)
	jane.Get("/projects").AssertRedirectToRoute("onboarding")
	jane.Get("/profile/appearance").AssertOK()
	jane.Get("/onboarding").AssertOK()
	// The monitor of the validation step polls the activity before the wizard ends.
	jane.Get("/activity/1").AssertOK()
	app.client.WithoutRedirects().ActingAs(app.alex).Get("/projects").AssertOK()
}

func TestU25SelfHostedHasNoBilling(t *testing.T) {
	app := u25App(t, map[string]string{"SELF_HOSTED": "true"})
	app.stripe.forPaidTeam()

	// No page and no action exists, and the gate never redirects.
	jane := app.client.WithoutRedirects().ActingAs(app.jane)
	jane.Get("/subscription").AssertRedirectToRoute("dashboard")
	jane.Get("/subscription/new").AssertRedirectToRoute("dashboard")
	for _, action := range u25Actions(u25PaidTeam) {
		app.client.ActingAs(app.jane).From("/subscription").PostJSON(action.path, action.body).AssertNotFound()
	}
	app.client.WithoutRedirects().ActingAs(app.eli).Get("/").AssertOK()
	app.client.ActingAs(app.jane).Get("/").AssertProp("shell.billingLink", "")

	if app.stripe.callCount() != 0 {
		t.Fatalf("a self-hosted instance called Stripe")
	}
	if u25Subscription(t, app.client.Context(), u25PaidTeam).StripeCancelAtPeriodEnd {
		t.Fatalf("a self-hosted request changed a subscription")
	}
}
