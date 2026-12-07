package stripe_test

import (
	"testing"

	"app/internal/stripe"
	"app/models"
)

func TestBillingIntervalAndPlanType(t *testing.T) {
	billing := stripe.NewBilling(stripe.Settings{
		Provider:       "stripe",
		PriceIDMonthly: "price_monthly",
		PriceIDYearly:  "price_yearly",
	})

	yearly := "price_yearly"
	paidYearly := models.Subscription{StripePlanID: &yearly, StripeInvoicePaid: true}
	if got := billing.BillingInterval(paidYearly); got != "yearly" {
		t.Errorf("billing interval = %q, want yearly", got)
	}
	if got := billing.PlanType(paidYearly); got != "dynamic" {
		t.Errorf("plan type = %q, want dynamic", got)
	}

	monthly := "price_monthly"
	unpaid := models.Subscription{StripePlanID: &monthly}
	if got := billing.BillingInterval(unpaid); got != "monthly" {
		t.Errorf("billing interval = %q, want monthly", got)
	}
	if got := billing.PlanType(unpaid); got != "" {
		t.Errorf("plan type = %q, want empty for an unpaid row", got)
	}

	if got := billing.PlanType(models.Subscription{}); got != "zero" {
		t.Errorf("plan type = %q, want zero without a plan", got)
	}
}
