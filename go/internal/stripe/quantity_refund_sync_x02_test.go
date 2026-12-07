package stripe_test

import (
	"testing"

	"go.laravel.com/db"
)

func TestUpdateQuantityPreviewsTheProration(t *testing.T) {
	replay := x02NewStripe(t)
	replay.fixture("GET", "/v1/subscriptions/sub_x02", "subscription_active.json")
	replay.fixture("GET", "/v1/invoices/upcoming", "invoice_upcoming.json")
	replay.fixture("GET", "/v1/tax_rates/txr_x02", "tax_rate.json")

	_, ctx := x02App(t, replay)
	team := x02Team(t, ctx, "Cloud team")
	x02Subscription(t, ctx, x02SubscriptionRow{TeamID: team.ID, Customer: "cus_x02", StripeSub: "sub_x02", InvoicePaid: true})

	billing := x02Billing(replay)
	result, err := billing.FetchPricePreview(ctx, team, 4)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Success || result.Preview == nil {
		t.Fatalf("result = %+v", result)
	}

	preview := result.Preview
	if preview.RecurringSubtotal != 4000 {
		t.Errorf("recurring subtotal = %d", preview.RecurringSubtotal)
	}
	if preview.RecurringTax != 800 || preview.RecurringTotal != 4800 {
		t.Errorf("tax = %d, total = %d", preview.RecurringTax, preview.RecurringTotal)
	}
	if preview.UnitPrice != 1000 {
		t.Errorf("unit price = %d", preview.UnitPrice)
	}
	if preview.DueNow != -3600 {
		t.Errorf("due now = %d", preview.DueNow)
	}
	if preview.TaxDescription == nil || *preview.TaxDescription != "VAT (FR) 20%" {
		t.Errorf("tax description = %v", preview.TaxDescription)
	}

	call := replay.onlyCall(t, "GET", "/v1/invoices/upcoming")
	if got := call.Body.Get("subscription_items[0][quantity]"); got != "" {
		t.Errorf("unexpected body %q on a GET", got)
	}
}

func TestUpdateQuantityRevertsAnUnpaidInvoice(t *testing.T) {
	replay := x02NewStripe(t)
	replay.fixture("GET", "/v1/subscriptions/sub_x02", "subscription_active.json")
	replay.fixture("POST", "/v1/subscriptions/sub_x02", "subscription_updated_invoice_open.json")
	replay.response("POST", "/v1/invoices/in_proration/void", 200, `{"id":"in_proration","status":"void"}`)

	_, ctx := x02App(t, replay)
	team := x02Team(t, ctx, "Cloud team")
	subscription := x02Subscription(t, ctx, x02SubscriptionRow{TeamID: team.ID, Customer: "cus_x02", StripeSub: "sub_x02", InvoicePaid: true})

	billing := x02Billing(replay)
	result, err := billing.UpdateQuantity(ctx, team, 4)
	if err != nil {
		t.Fatal(err)
	}
	if result.Success || result.Error != "Payment failed. Your server limit was not changed. Please check your payment method and try again." {
		t.Fatalf("result = %+v", result)
	}

	calls := replay.callsTo("POST", "/v1/subscriptions/sub_x02")
	if len(calls) != 2 {
		t.Fatalf("subscription updates = %d, want 2", len(calls))
	}
	if got := calls[1].Body.Get("items[0][quantity]"); got != "2" {
		t.Errorf("revert quantity = %q, want 2", got)
	}
	replay.onlyCall(t, "POST", "/v1/invoices/in_proration/void")

	row := x02Reload(t, ctx, subscription.ID)
	if row.TeamID != team.ID {
		t.Fatalf("row = %+v", row)
	}
	limit, err := billingLimit(ctx, team.ID)
	if err != nil {
		t.Fatal(err)
	}
	if limit != 0 {
		t.Errorf("server limit = %d, want unchanged", limit)
	}
}

func TestUpdateQuantityStoresTheNewLimit(t *testing.T) {
	replay := x02NewStripe(t)
	replay.fixture("GET", "/v1/subscriptions/sub_x02", "subscription_active.json")
	replay.fixture("POST", "/v1/subscriptions/sub_x02", "subscription_updated_paid.json")

	_, ctx := x02App(t, replay)
	team := x02Team(t, ctx, "Cloud team")
	x02Subscription(t, ctx, x02SubscriptionRow{TeamID: team.ID, Customer: "cus_x02", StripeSub: "sub_x02", InvoicePaid: true})

	billing := x02Billing(replay)
	result, err := billing.UpdateQuantity(ctx, team, 4)
	if err != nil || !result.Success {
		t.Fatalf("result = %+v, err = %v", result, err)
	}

	if limit, err := billingLimit(ctx, team.ID); err != nil || limit != 4 {
		t.Errorf("server limit = %d, err = %v", limit, err)
	}
}

func TestUpdateQuantityRefusesBelowTheMinimum(t *testing.T) {
	replay := x02NewStripe(t)
	_, ctx := x02App(t, replay)
	team := x02Team(t, ctx, "Cloud team")

	billing := x02Billing(replay)
	result, err := billing.UpdateQuantity(ctx, team, 1)
	if err != nil {
		t.Fatal(err)
	}
	if result.Success || result.Error != "Minimum server limit is 2." {
		t.Fatalf("result = %+v", result)
	}
}

func TestRefundWithinTheWindowCancelsAndClears(t *testing.T) {
	replay := x02NewStripe(t)
	start := x02DaysAgo(5)
	replay.response("GET", "/v1/subscriptions/sub_x02", 200, x02SubscriptionJSON(start))
	replay.fixture("GET", "/v1/invoices", "invoices_one_paid.json")
	replay.fixture("POST", "/v1/refunds", "refund.json")
	replay.fixture("DELETE", "/v1/subscriptions/sub_x02", "subscription_canceled.json")

	_, ctx := x02App(t, replay)
	team := x02Team(t, ctx, "Cloud team")
	subscription := x02Subscription(t, ctx, x02SubscriptionRow{TeamID: team.ID, Customer: "cus_x02", StripeSub: "sub_x02", InvoicePaid: true})

	billing := x02Billing(replay)
	eligibility, err := billing.CheckRefundEligibility(ctx, team)
	if err != nil {
		t.Fatal(err)
	}
	if !eligibility.Eligible || eligibility.DaysRemaining != 25 {
		t.Fatalf("eligibility = %+v", eligibility)
	}

	result, err := billing.Refund(ctx, team)
	if err != nil || !result.Success {
		t.Fatalf("result = %+v, err = %v", result, err)
	}

	refundCall := replay.onlyCall(t, "POST", "/v1/refunds")
	if got := refundCall.Body.Get("payment_intent"); got != "pi_x02" {
		t.Errorf("refund payment intent = %q", got)
	}

	row := x02Reload(t, ctx, subscription.ID)
	if row.StripeSubscriptionID != nil || row.StripeInvoicePaid || row.StripeRefundedAt == nil || row.EndedAt == nil {
		t.Fatalf("row = %+v", row)
	}
}

func TestRefundOutsideTheWindowIsRefused(t *testing.T) {
	replay := x02NewStripe(t)
	start := x02DaysAgo(40)
	replay.response("GET", "/v1/subscriptions/sub_x02", 200, x02SubscriptionJSON(start))

	_, ctx := x02App(t, replay)
	team := x02Team(t, ctx, "Cloud team")
	subscription := x02Subscription(t, ctx, x02SubscriptionRow{TeamID: team.ID, Customer: "cus_x02", StripeSub: "sub_x02", InvoicePaid: true})

	billing := x02Billing(replay)
	result, err := billing.Refund(ctx, team)
	if err != nil {
		t.Fatal(err)
	}
	if result.Success || result.Error != "The 30-day refund window has expired." {
		t.Fatalf("result = %+v", result)
	}
	replay.assertNoCall(t, "POST", "/v1/refunds")

	if row := x02Reload(t, ctx, subscription.ID); row.StripeRefundedAt != nil {
		t.Error("the row was marked refunded")
	}
}

func TestSyncEndsAStaleSubscription(t *testing.T) {
	replay := x02NewStripe(t)
	replay.fixture("GET", "/v1/subscriptions", "subscriptions_empty.json")
	replay.fixture("GET", "/v1/subscriptions/sub_x02", "subscription_canceled.json")
	replay.fixture("GET", "/v1/customers/cus_x02", "customer_existing.json")
	replay.fixture("GET", "/v1/customers", "customers_by_email.json")

	_, ctx := x02App(t, replay)
	team := x02Team(t, ctx, "Cloud team")
	subscription := x02Subscription(t, ctx, x02SubscriptionRow{TeamID: team.ID, Customer: "cus_x02", StripeSub: "sub_x02", InvoicePaid: true})

	billing := x02Billing(replay)
	report, err := billing.SyncSubscriptions(ctx, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if report.Error != "" || report.TotalChecked != 1 || report.FixedCount != 1 {
		t.Fatalf("report = %+v", report)
	}
	if len(report.Discrepancies) != 1 || report.Discrepancies[0].Resolution != "end_subscription" {
		t.Fatalf("discrepancies = %+v", report.Discrepancies)
	}

	row := x02Reload(t, ctx, subscription.ID)
	if row.StripeSubscriptionID != nil || row.StripeInvoicePaid || row.EndedAt == nil {
		t.Fatalf("row = %+v", row)
	}
}

func TestSyncLinksARowWithoutSubscriptionID(t *testing.T) {
	replay := x02NewStripe(t)
	replay.fixture("GET", "/v1/subscriptions", "subscriptions_active_list.json")

	_, ctx := x02App(t, replay)
	team := x02Team(t, ctx, "Cloud team")
	subscription := x02Subscription(t, ctx, x02SubscriptionRow{TeamID: team.ID, Customer: "cus_x02", InvoicePaid: true})

	billing := x02Billing(replay)
	report, err := billing.SyncSubscriptions(ctx, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if report.FixedCount != 1 || len(report.Discrepancies) != 1 || report.Discrepancies[0].Resolution != "link_subscription" {
		t.Fatalf("report = %+v", report)
	}

	row := x02Reload(t, ctx, subscription.ID)
	if row.StripeSubscriptionID == nil || *row.StripeSubscriptionID != "sub_x02" {
		t.Fatalf("row = %+v", row)
	}
}

// x02SubscriptionJSON builds a live subscription that started start seconds
// ago.
func x02SubscriptionJSON(start int64) string {
	return `{"id":"sub_x02","object":"subscription","status":"active","customer":"cus_x02","cancel_at_period_end":false,"start_date":` +
		x02Int(start) + `,"current_period_end":` + x02Int(start+2592000) + `,"items":{"data":[]}}`
}

func TestSyncDeletesAStaleDuplicateWithAValidReplacement(t *testing.T) {
	replay := x02NewStripe(t)
	replay.fixture("GET", "/v1/subscriptions", "subscriptions_active_list.json")
	replay.response("GET", "/v1/subscriptions/sub_old", 200, `{"id":"sub_old","object":"subscription","status":"canceled","customer":"cus_old","items":{"data":[]}}`)
	replay.fixture("GET", "/v1/customers/cus_old", "customer_old.json")
	replay.fixture("GET", "/v1/customers", "customers_by_email_old.json")

	_, ctx := x02App(t, replay)
	team := x02Team(t, ctx, "Cloud team")
	stale := x02Subscription(t, ctx, x02SubscriptionRow{TeamID: team.ID, Customer: "cus_old", StripeSub: "sub_old", InvoicePaid: true})
	x02Subscription(t, ctx, x02SubscriptionRow{TeamID: team.ID, Customer: "cus_x02", StripeSub: "sub_x02", InvoicePaid: true})

	billing := x02Billing(replay)
	report, err := billing.SyncSubscriptions(ctx, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if report.FixedCount != 1 || len(report.Discrepancies) != 1 || report.Discrepancies[0].Resolution != "delete_stale" {
		t.Fatalf("report = %+v", report)
	}

	remaining, err := db.Table("subscriptions").WhereEq("id", stale.ID).Count(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if remaining != 0 {
		t.Error("the stale duplicate was not deleted")
	}
}
