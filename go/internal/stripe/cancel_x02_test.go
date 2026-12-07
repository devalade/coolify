package stripe_test

import "testing"

func TestCancelAtPeriodEndAndResume(t *testing.T) {
	replay := x02NewStripe(t)
	replay.response("POST", "/v1/subscriptions/sub_x02", 200, `{"id":"sub_x02","status":"active","cancel_at_period_end":true}`)

	_, ctx := x02App(t, replay)
	team := x02Team(t, ctx, "Cloud team")
	subscription := x02Subscription(t, ctx, x02SubscriptionRow{TeamID: team.ID, Customer: "cus_x02", StripeSub: "sub_x02", InvoicePaid: true})

	billing := x02Billing(replay)
	result, err := billing.CancelAtPeriodEnd(ctx, team)
	if err != nil || !result.Success {
		t.Fatalf("cancel result = %+v, err = %v", result, err)
	}
	if got := x02Reload(t, ctx, subscription.ID); !got.StripeCancelAtPeriodEnd {
		t.Error("the local row is not set to cancel at period end")
	}

	result, err = billing.ResumeSubscription(ctx, team)
	if err != nil || !result.Success {
		t.Fatalf("resume result = %+v, err = %v", result, err)
	}
	if got := x02Reload(t, ctx, subscription.ID); got.StripeCancelAtPeriodEnd {
		t.Error("the local row is still set to cancel at period end")
	}
	if calls := replay.callsTo("POST", "/v1/subscriptions/sub_x02"); len(calls) != 2 {
		t.Fatalf("POST requests = %d, want 2", len(calls))
	}
}

func TestCancelAtPeriodEndRefusesAnInactiveSubscription(t *testing.T) {
	replay := x02NewStripe(t)
	_, ctx := x02App(t, replay)
	team := x02Team(t, ctx, "Cloud team")
	x02Subscription(t, ctx, x02SubscriptionRow{TeamID: team.ID, Customer: "cus_x02", StripeSub: "sub_x02"})

	billing := x02Billing(replay)
	result, err := billing.CancelAtPeriodEnd(ctx, team)
	if err != nil {
		t.Fatal(err)
	}
	if result.Success || result.Error != "Subscription is not active." {
		t.Fatalf("result = %+v", result)
	}
	replay.assertNoCall(t, "POST", "/v1/subscriptions/sub_x02")
}

func TestCancelByIDEndsALocalRowWhenStripeAlreadyLostIt(t *testing.T) {
	replay := x02NewStripe(t)

	_, ctx := x02App(t, replay)
	team := x02Team(t, ctx, "Cloud team")
	subscription := x02Subscription(t, ctx, x02SubscriptionRow{TeamID: team.ID, Customer: "cus_x02", StripeSub: "sub_gone", InvoicePaid: true})

	billing := x02Billing(replay)
	cancelled, err := billing.CancelByID(ctx, "sub_gone")
	if err != nil || !cancelled {
		t.Fatalf("cancelled = %v, err = %v", cancelled, err)
	}

	row := x02Reload(t, ctx, subscription.ID)
	if row.StripeSubscriptionID != nil || row.StripeInvoicePaid {
		t.Fatalf("row = %+v", row)
	}
	replay.assertNoCall(t, "DELETE", "/v1/subscriptions/sub_gone")
}

func TestSubscriptionHelpers(t *testing.T) {
	replay := x02NewStripe(t)
	_, ctx := x02App(t, replay)

	team := x02Team(t, ctx, "Cloud team")
	paid := x02Subscription(t, ctx, x02SubscriptionRow{TeamID: team.ID, Customer: "cus_x02", StripeSub: "sub_x02", InvoicePaid: true})

	billing := x02Billing(replay)

	active, err := billing.IsSubscriptionActive(ctx, team.ID)
	if err != nil || !active {
		t.Fatalf("active = %v, err = %v", active, err)
	}
	rootActive, err := billing.IsSubscriptionActive(ctx, 0)
	if err != nil || !rootActive {
		t.Fatalf("root active = %v, err = %v", rootActive, err)
	}

	_ = paid

	grace, err := billing.IsSubscriptionOnGracePeriod(ctx, team.ID)
	if err != nil || grace {
		t.Fatalf("grace = %v, err = %v", grace, err)
	}
}

func TestVerifySubscriptionsInStripeSeparatesLiveRowsFromGoneOnes(t *testing.T) {
	replay := x02NewStripe(t)
	replay.fixture("GET", "/v1/subscriptions/sub_x02", "subscription_active.json")

	_, ctx := x02App(t, replay)
	team := x02Team(t, ctx, "Cloud team")
	user := x02User(t, ctx, "owner@example.com")
	x02Member(t, ctx, team.ID, user.ID, "owner")
	x02Subscription(t, ctx, x02SubscriptionRow{TeamID: team.ID, Customer: "cus_x02", StripeSub: "sub_x02", InvoicePaid: true})
	x02Subscription(t, ctx, x02SubscriptionRow{TeamID: team.ID, Customer: "cus_gone", StripeSub: "sub_gone", InvoicePaid: true})

	billing := x02Billing(replay)
	verification, err := billing.VerifySubscriptionsInStripe(ctx, user.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(verification.Verified) != 1 || verification.Verified[0].StripeStatus != "active" {
		t.Fatalf("verified = %+v", verification.Verified)
	}
	if len(verification.NotFound) != 1 || verification.NotFound[0].Reason != "Not found in Stripe" {
		t.Fatalf("not found = %+v", verification.NotFound)
	}
}
