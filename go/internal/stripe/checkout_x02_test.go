package stripe_test

import (
	"strconv"
	"testing"
	"time"

	"app/internal/stripe"
)

func TestCheckoutCreatesTheCustomerAndTheSession(t *testing.T) {
	replay := x02NewStripe(t)
	replay.fixture("GET", "/v1/subscriptions", "subscriptions_empty.json")
	replay.fixture("GET", "/v1/checkout/sessions", "checkout_sessions_empty.json")
	replay.fixture("POST", "/v1/customers", "customer_new.json")
	replay.fixture("POST", "/v1/checkout/sessions", "checkout_session.json")

	_, ctx := x02App(t, replay)
	team := x02Team(t, ctx, "Cloud team")
	user := x02User(t, ctx, "owner@example.com")
	x02Member(t, ctx, team.ID, user.ID, "owner")

	billing := x02Billing(replay)
	before := time.Now()

	session, err := billing.CreateCheckoutSession(ctx, team, user, "price_monthly")
	if err != nil {
		t.Fatal(err)
	}
	if session.ID != "cs_x02" {
		t.Fatalf("session = %+v", session)
	}

	customerCall := replay.onlyCall(t, "POST", "/v1/customers")
	if customerCall.IdempotencyKey != "coolify-team-"+strconv.FormatInt(team.ID, 10)+"-customer" {
		t.Errorf("customer idempotency key = %q", customerCall.IdempotencyKey)
	}
	if got := customerCall.Body.Get("email"); got != user.Email {
		t.Errorf("customer email = %q", got)
	}

	sessionCall := replay.onlyCall(t, "POST", "/v1/checkout/sessions")
	if got := sessionCall.Body.Get("client_reference_id"); got != strconv.FormatInt(user.ID, 10)+":"+strconv.FormatInt(team.ID, 10) {
		t.Errorf("client_reference_id = %q", got)
	}
	if got := sessionCall.Body.Get("line_items[0][quantity]"); got != "2" {
		t.Errorf("quantity = %q", got)
	}
	if got := sessionCall.Body.Get("line_items[0][adjustable_quantity][minimum]"); got != "2" {
		t.Errorf("minimum = %q", got)
	}
	expiresAt, err := strconv.ParseInt(sessionCall.Body.Get("expires_at"), 10, 64)
	if err != nil {
		t.Fatalf("expires_at = %q: %v", sessionCall.Body.Get("expires_at"), err)
	}
	wantExpiry := before.Add(35 * time.Minute).Unix()
	if expiresAt < wantExpiry-5 || expiresAt > wantExpiry+5 {
		t.Errorf("expires_at = %d, want about %d", expiresAt, wantExpiry)
	}

	subscription, err := stripe.TeamSubscription(ctx, team.ID)
	if err != nil {
		t.Fatal(err)
	}
	if subscription == nil || subscription.StripeCustomerID == nil || *subscription.StripeCustomerID != "cus_x02_new" {
		t.Fatalf("stored subscription = %+v", subscription)
	}
}

func TestCheckoutReusesAnOpenSessionWithTheSamePrice(t *testing.T) {
	replay := x02NewStripe(t)
	replay.fixture("GET", "/v1/subscriptions", "subscriptions_empty.json")
	replay.fixture("GET", "/v1/checkout/sessions", "checkout_sessions_one_open.json")
	replay.fixture("GET", "/v1/checkout/sessions/cs_x02/line_items", "checkout_line_items_one.json")

	_, ctx := x02App(t, replay)
	team := x02Team(t, ctx, "Cloud team")
	user := x02User(t, ctx, "owner@example.com")
	x02Member(t, ctx, team.ID, user.ID, "owner")
	x02Subscription(t, ctx, x02SubscriptionRow{TeamID: team.ID, Customer: "cus_x02"})

	billing := x02Billing(replay)
	session, err := billing.CreateCheckoutSession(ctx, team, user, "price_monthly")
	if err != nil {
		t.Fatal(err)
	}
	if session.ID != "cs_x02" {
		t.Fatalf("session = %+v", session)
	}
	replay.assertNoCall(t, "POST", "/v1/checkout/sessions")
	replay.assertNoCall(t, "POST", "/v1/checkout/sessions/cs_x02/expire")
}

func TestCheckoutExpiresAnOpenSessionWithAnotherPrice(t *testing.T) {
	replay := x02NewStripe(t)
	replay.fixture("GET", "/v1/subscriptions", "subscriptions_empty.json")
	replay.fixture("GET", "/v1/checkout/sessions", "checkout_sessions_one_open.json")
	replay.fixture("GET", "/v1/checkout/sessions/cs_x02/line_items", "checkout_line_items_one.json")
	replay.response("POST", "/v1/checkout/sessions/cs_x02/expire", 200, `{"id":"cs_x02","status":"expired"}`)
	replay.fixture("POST", "/v1/checkout/sessions", "checkout_session.json")

	_, ctx := x02App(t, replay)
	team := x02Team(t, ctx, "Cloud team")
	user := x02User(t, ctx, "owner@example.com")
	x02Member(t, ctx, team.ID, user.ID, "owner")
	x02Subscription(t, ctx, x02SubscriptionRow{TeamID: team.ID, Customer: "cus_x02"})

	billing := x02Billing(replay)
	if _, err := billing.CreateCheckoutSession(ctx, team, user, "price_yearly"); err != nil {
		t.Fatal(err)
	}

	replay.onlyCall(t, "POST", "/v1/checkout/sessions/cs_x02/expire")
	sessionCall := replay.onlyCall(t, "POST", "/v1/checkout/sessions")
	if got := sessionCall.Body.Get("line_items[0][price]"); got != "price_yearly" {
		t.Errorf("price = %q, want price_yearly", got)
	}
}

func TestCheckoutIsBlockedByAPastDueSubscription(t *testing.T) {
	replay := x02NewStripe(t)
	replay.fixture("GET", "/v1/subscriptions", "subscriptions_past_due_list.json")
	replay.fixture("POST", "/v1/billing_portal/sessions", "billing_portal_session.json")

	_, ctx := x02App(t, replay)
	team := x02Team(t, ctx, "Cloud team")
	user := x02User(t, ctx, "owner@example.com")
	x02Member(t, ctx, team.ID, user.ID, "owner")
	x02Subscription(t, ctx, x02SubscriptionRow{TeamID: team.ID, Customer: "cus_x02"})

	billing := x02Billing(replay)
	_, err := billing.CreateCheckoutSession(ctx, team, user, "price_monthly")
	checkoutErr, ok := stripe.IsCheckoutUnavailable(err)
	if !ok {
		t.Fatalf("error = %v, want a checkout error", err)
	}
	if checkoutErr.Message != "This team's subscription payment is past due. Update the payment method or settle the outstanding invoice in the billing portal." {
		t.Errorf("message = %q", checkoutErr.Message)
	}
	if checkoutErr.PortalURL != "https://billing.stripe.test/session/bps_x02" {
		t.Errorf("portal URL = %q", checkoutErr.PortalURL)
	}
	replay.assertNoCall(t, "POST", "/v1/checkout/sessions")
}
