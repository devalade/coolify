package stripe

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"net/url"
	"strconv"

	"go.laravel.com/db"

	"app/models"
)

// Server limit bounds, the same as the PHP action.
const (
	MaxServerLimit = 100
	MinServerLimit = 2
)

// PricePreview is the cost of changing the server limit of a subscription.
type PricePreview struct {
	DueNow            int64
	RecurringSubtotal int64
	RecurringTax      int64
	RecurringTotal    int64
	UnitPrice         int64
	TaxDescription    *string
	Quantity          int64
	Currency          string
	BillingInterval   string
}

// PreviewResult is the price preview with its outcome.
type PreviewResult struct {
	Success bool
	Error   string
	Preview *PricePreview
}

// FetchPricePreview asks Stripe for the prorated amount due now and the
// recurring cost of a quantity change.
func (b *Billing) FetchPricePreview(ctx context.Context, team models.Team, quantity int64) (PreviewResult, error) {
	subscription, err := TeamSubscription(ctx, team.ID)
	if err != nil {
		return PreviewResult{}, err
	}
	if subscription == nil || subscription.StripeSubscriptionID == nil || !subscription.StripeInvoicePaid {
		return PreviewResult{Error: "No active subscription found."}, nil
	}

	var remote Subscription
	if err := b.Client.Get(ctx, "/v1/subscriptions/"+url.PathEscape(*subscription.StripeSubscriptionID), nil, &remote); err != nil {
		return b.previewFailure(ctx, team.ID, err), nil
	}
	if len(remote.Items.Data) == 0 {
		return PreviewResult{Error: "Could not retrieve subscription details."}, nil
	}

	item := remote.Items.Data[0]
	currency := item.Price.Currency
	if currency == "" {
		currency = "usd"
	}
	interval := item.Price.Recurring.Interval
	if interval == "" {
		interval = "month"
	}

	var upcoming Invoice
	if err := b.Client.Get(ctx, "/v1/invoices/upcoming", url.Values{
		"customer":                        {deref(subscription.StripeCustomerID)},
		"subscription":                    {*subscription.StripeSubscriptionID},
		"subscription_items[0][id]":       {item.ID},
		"subscription_items[0][quantity]": {strconv.FormatInt(quantity, 10)},
		"subscription_proration_behavior": {"create_prorations"},
	}, &upcoming); err != nil {
		return b.previewFailure(ctx, team.ID, err), nil
	}

	var taxPercentage float64
	var taxDescription *string
	if len(upcoming.TotalTaxAmounts) > 0 && upcoming.TotalTaxAmounts[0].TaxRate != "" {
		var rate TaxRate
		if err := b.Client.Get(ctx, "/v1/tax_rates/"+url.PathEscape(upcoming.TotalTaxAmounts[0].TaxRate), nil, &rate); err == nil {
			taxPercentage = rate.Percentage
			description := rate.DisplayName + " (" + rate.Jurisdiction + ") " + formatPercent(rate.Percentage) + "%"
			taxDescription = &description
		}
	}
	if taxPercentage == 0 && upcoming.Tax > 0 && upcoming.Subtotal > 0 {
		taxPercentage = math.Round(float64(upcoming.Tax)/float64(upcoming.Subtotal)*10000) / 100
	}

	var recurringSubtotal int64
	for _, line := range upcoming.Lines.Data {
		if !line.Proration {
			recurringSubtotal += line.Amount
		}
	}

	var unitPrice int64
	if quantity > 0 {
		unitPrice = int64(math.Round(float64(recurringSubtotal) / float64(quantity)))
	}

	var recurringTax int64
	if taxPercentage > 0 {
		recurringTax = int64(math.Round(float64(recurringSubtotal) * taxPercentage / 100))
	}
	recurringTotal := recurringSubtotal + recurringTax

	amountDue := upcoming.AmountDue
	if amountDue == 0 {
		amountDue = upcoming.Total
	}

	return PreviewResult{
		Success: true,
		Preview: &PricePreview{
			DueNow:            amountDue - recurringTotal,
			RecurringSubtotal: recurringSubtotal,
			RecurringTax:      recurringTax,
			RecurringTotal:    recurringTotal,
			UnitPrice:         unitPrice,
			TaxDescription:    taxDescription,
			Quantity:          quantity,
			Currency:          currency,
			BillingInterval:   interval,
		},
	}, nil
}

// UpdateQuantity changes the subscription quantity (the server limit) and
// reverts it when the proration invoice is not paid.
func (b *Billing) UpdateQuantity(ctx context.Context, team models.Team, quantity int64) (Result, error) {
	if quantity < MinServerLimit {
		return failure("Minimum server limit is " + strconv.Itoa(MinServerLimit) + "."), nil
	}

	subscription, err := TeamSubscription(ctx, team.ID)
	if err != nil {
		return Result{}, err
	}
	if subscription == nil || subscription.StripeSubscriptionID == nil {
		return failure("No active subscription found."), nil
	}
	if !subscription.StripeInvoicePaid {
		return failure("Subscription is not active."), nil
	}

	var remote Subscription
	if err := b.Client.Get(ctx, "/v1/subscriptions/"+url.PathEscape(*subscription.StripeSubscriptionID), nil, &remote); err != nil {
		return b.quantityFailure(ctx, team.ID, err), nil
	}
	if len(remote.Items.Data) == 0 || remote.Items.Data[0].ID == "" {
		return failure("Could not find subscription item."), nil
	}
	item := remote.Items.Data[0]

	previousQuantity := item.Quantity
	if previousQuantity == 0 && team.CustomServerLimit != nil {
		previousQuantity = int64(*team.CustomServerLimit)
	}

	var updated Subscription
	if err := b.Client.Post(ctx, "/v1/subscriptions/"+url.PathEscape(*subscription.StripeSubscriptionID), url.Values{
		"items[0][id]":       {item.ID},
		"items[0][quantity]": {strconv.FormatInt(quantity, 10)},
		"proration_behavior": {"always_invoice"},
		"expand[]":           {"latest_invoice"},
	}, "", &updated); err != nil {
		return b.quantityFailure(ctx, team.ID, err), nil
	}

	if updated.LatestInvoice != nil && updated.LatestInvoice.Status != "" && updated.LatestInvoice.Status != "paid" {
		slog.WarnContext(ctx, "subscription quantity updated but the invoice is not paid", "team_id", team.ID, "stripe_subscription_id", *subscription.StripeSubscriptionID, "status", updated.LatestInvoice.Status)

		if err := b.Client.Post(ctx, "/v1/subscriptions/"+url.PathEscape(*subscription.StripeSubscriptionID), url.Values{
			"items[0][id]":       {item.ID},
			"items[0][quantity]": {strconv.FormatInt(previousQuantity, 10)},
			"proration_behavior": {"none"},
		}, "", nil); err != nil {
			slog.ErrorContext(ctx, "failed to revert the Stripe subscription quantity", "team_id", team.ID, "stripe_subscription_id", *subscription.StripeSubscriptionID, "quantity", quantity, "previous_quantity", previousQuantity, "error", err)
			internalNotification(ctx, fmt.Sprintf("CRITICAL: Stripe quantity revert failed for subscription %s, team %d. Manual reconciliation required.", *subscription.StripeSubscriptionID, team.ID))
		}

		if updated.LatestInvoice.ID != "" {
			if err := b.Client.Post(ctx, "/v1/invoices/"+url.PathEscape(updated.LatestInvoice.ID)+"/void", nil, "", nil); err != nil {
				slog.ErrorContext(ctx, "failed to void the unpaid proration invoice", "invoice_id", updated.LatestInvoice.ID, "error", err)
			}
		}

		return failure("Payment failed. Your server limit was not changed. Please check your payment method and try again."), nil
	}

	limit := int32(quantity)
	if _, err := db.Table("teams").WhereEq("id", team.ID).Update(ctx, db.Values{"custom_server_limit": limit}); err != nil {
		return Result{}, fmt.Errorf("set the server limit of team %d: %w", team.ID, err)
	}

	// The server limit check job is ported with the server checks (E-16).
	slog.InfoContext(ctx, "subscription quantity updated", "team_id", team.ID, "stripe_subscription_id", *subscription.StripeSubscriptionID, "quantity", quantity)

	return Result{Success: true}, nil
}

func (b *Billing) previewFailure(ctx context.Context, teamID int64, err error) PreviewResult {
	slog.WarnContext(ctx, "stripe price preview error", "team_id", teamID, "error", err)

	return PreviewResult{Error: "Could not load price preview."}
}

func (b *Billing) quantityFailure(ctx context.Context, teamID int64, err error) Result {
	if IsAPIError(err) {
		slog.ErrorContext(ctx, "stripe update quantity error", "team_id", teamID, "error", err)

		return failure("Stripe error: " + err.Error())
	}
	slog.ErrorContext(ctx, "update subscription quantity error", "team_id", teamID, "error", err)

	return failure("An unexpected error occurred. Please contact support.")
}

func formatPercent(value float64) string {
	return strconv.FormatFloat(value, 'f', -1, 64)
}
