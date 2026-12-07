package stripe_test

import (
	"testing"

	"go.laravel.com/mail"
	"go.laravel.com/mailtest"

	"app/jobs"
	"app/mails"
)

func TestVerifyStripeSubscriptionStatusLinksACustomerSubscription(t *testing.T) {
	replay := x02NewStripe(t)
	replay.fixture("GET", "/v1/subscriptions", "subscriptions_active_list.json")
	replay.fixture("GET", "/v1/subscriptions/sub_x02", "subscription_active.json")

	_, ctx := x02App(t, replay)
	team := x02Team(t, ctx, "Cloud team")
	subscription := x02Subscription(t, ctx, x02SubscriptionRow{TeamID: team.ID, Customer: "cus_x02", InvoicePaid: true})

	if err := (jobs.VerifyStripeSubscriptionStatus{Subscription: subscription}).Handle(ctx); err != nil {
		t.Fatal(err)
	}

	row := x02Reload(t, ctx, subscription.ID)
	if row.StripeSubscriptionID == nil || *row.StripeSubscriptionID != "sub_x02" {
		t.Fatalf("row = %+v", row)
	}
	if !row.StripeInvoicePaid {
		t.Error("the row is not paid")
	}
}

func TestVerifyStripeSubscriptionStatusEndsACanceledSubscription(t *testing.T) {
	replay := x02NewStripe(t)
	replay.fixture("GET", "/v1/subscriptions/sub_x02", "subscription_canceled.json")

	_, ctx := x02App(t, replay)
	team := x02Team(t, ctx, "Cloud team")
	subscription := x02Subscription(t, ctx, x02SubscriptionRow{TeamID: team.ID, Customer: "cus_x02", StripeSub: "sub_x02", InvoicePaid: true})

	if err := (jobs.VerifyStripeSubscriptionStatus{Subscription: subscription}).Handle(ctx); err != nil {
		t.Fatal(err)
	}

	row := x02Reload(t, ctx, subscription.ID)
	if row.StripeSubscriptionID != nil || row.StripeInvoicePaid || row.EndedAt == nil {
		t.Fatalf("row = %+v", row)
	}
}

func TestUpdateStripeCustomerEmailUpdatesTheCustomer(t *testing.T) {
	replay := x02NewStripe(t)
	replay.fixture("GET", "/v1/customers/cus_x02", "customer_existing.json")
	replay.response("POST", "/v1/customers/cus_x02", 200, `{"id":"cus_x02","email":"new@example.com"}`)

	_, ctx := x02App(t, replay)
	team := x02Team(t, ctx, "Cloud team")
	user := x02User(t, ctx, "owner@example.com")
	x02Member(t, ctx, team.ID, user.ID, "owner")
	x02Subscription(t, ctx, x02SubscriptionRow{TeamID: team.ID, Customer: "cus_x02", StripeSub: "sub_x02", InvoicePaid: true})

	err := (jobs.UpdateStripeCustomerEmail{
		TeamID:   team.ID,
		UserID:   user.ID,
		NewEmail: "new@example.com",
		OldEmail: "owner@example.com",
	}).Handle(ctx)
	if err != nil {
		t.Fatal(err)
	}

	call := replay.onlyCall(t, "POST", "/v1/customers/cus_x02")
	if got := call.Body.Get("email"); got != "new@example.com" {
		t.Errorf("email = %q", got)
	}
}

func TestUpdateStripeCustomerEmailSkipsAMember(t *testing.T) {
	replay := x02NewStripe(t)

	_, ctx := x02App(t, replay)
	team := x02Team(t, ctx, "Cloud team")
	user := x02User(t, ctx, "member@example.com")
	x02Member(t, ctx, team.ID, user.ID, "member")
	x02Subscription(t, ctx, x02SubscriptionRow{TeamID: team.ID, Customer: "cus_x02", StripeSub: "sub_x02", InvoicePaid: true})

	err := (jobs.UpdateStripeCustomerEmail{
		TeamID:   team.ID,
		UserID:   user.ID,
		NewEmail: "new@example.com",
		OldEmail: "member@example.com",
	}).Handle(ctx)
	if err != nil {
		t.Fatal(err)
	}
	replay.assertNoCall(t, "POST", "/v1/customers/cus_x02")
}

func TestSubscriptionInvoiceFailedEmailsTheAdmins(t *testing.T) {
	replay := x02NewStripe(t)
	replay.fixture("GET", "/v1/subscriptions/sub_x02", "subscription_incomplete.json")
	replay.fixture("GET", "/v1/invoices", "invoices_empty.json")
	replay.fixture("POST", "/v1/billing_portal/sessions", "billing_portal_session.json")

	client, ctx := x02App(t, replay)
	emails := mailtest.New(client)

	team := x02Team(t, ctx, "Cloud team")
	owner := x02User(t, ctx, "owner@example.com")
	member := x02User(t, ctx, "member@example.com")
	x02Member(t, ctx, team.ID, owner.ID, "owner")
	x02Member(t, ctx, team.ID, member.ID, "member")
	x02Subscription(t, ctx, x02SubscriptionRow{TeamID: team.ID, Customer: "cus_x02", StripeSub: "sub_x02"})

	if err := (jobs.SubscriptionInvoiceFailed{TeamID: team.ID}).Handle(ctx); err != nil {
		t.Fatal(err)
	}

	emails.AssertSentTimes[mails.SubscriptionInvoiceFailed](1)
	emails.AssertSent(func(m mails.SubscriptionInvoiceFailed, email *mail.Email) bool {
		return email.HasTo("owner@example.com") &&
			m.StripeCustomerPortal == "https://billing.stripe.test/session/bps_x02"
	})
}

func TestSubscriptionInvoiceFailedStaysQuietWhenStripeShowsItActive(t *testing.T) {
	replay := x02NewStripe(t)
	replay.fixture("GET", "/v1/subscriptions/sub_x02", "subscription_active.json")

	client, ctx := x02App(t, replay)
	emails := mailtest.New(client)

	team := x02Team(t, ctx, "Cloud team")
	x02Subscription(t, ctx, x02SubscriptionRow{TeamID: team.ID, Customer: "cus_x02", StripeSub: "sub_x02"})

	if err := (jobs.SubscriptionInvoiceFailed{TeamID: team.ID}).Handle(ctx); err != nil {
		t.Fatal(err)
	}

	emails.AssertNothingSent()
	if row, err := billingPaid(ctx, team.ID); err != nil || !row {
		t.Errorf("the row was not marked paid: paid = %v, err = %v", row, err)
	}
}

func TestSubscriptionCheckoutReminderEmailsTheUser(t *testing.T) {
	replay := x02NewStripe(t)
	client, ctx := x02App(t, replay)
	emails := mailtest.New(client)

	user := x02User(t, ctx, "owner@example.com")

	err := (jobs.SubscriptionCheckoutReminder{UserID: user.ID, CheckoutURL: "https://checkout.stripe.test/cs_x02"}).Handle(ctx)
	if err != nil {
		t.Fatal(err)
	}

	emails.AssertSent(func(m mails.SubscriptionCheckoutReminder, email *mail.Email) bool {
		return email.HasTo("owner@example.com") && m.CheckoutURL == "https://checkout.stripe.test/cs_x02"
	})
}
