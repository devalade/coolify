package stripe

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"

	"app/models"
)

// RefundWindowDays is how long after subscribing a full refund is allowed.
const RefundWindowDays = 30

// RefundEligibility tells whether a team may be refunded.
type RefundEligibility struct {
	Eligible         bool
	DaysRemaining    int
	Reason           string
	CurrentPeriodEnd *int64
}

// CheckRefundEligibility reports whether the team's subscription is inside the
// refund window.
func (b *Billing) CheckRefundEligibility(ctx context.Context, team models.Team) (RefundEligibility, error) {
	subscription, err := TeamSubscription(ctx, team.ID)
	if err != nil {
		return ineligible(""), err
	}
	if subscription != nil && subscription.StripeRefundedAt != nil {
		return ineligible("A refund has already been processed for this team."), nil
	}
	if subscription == nil || subscription.StripeSubscriptionID == nil {
		return ineligible("No active subscription found."), nil
	}
	if !subscription.StripeInvoicePaid {
		return ineligible("Subscription invoice is not paid."), nil
	}

	var remote Subscription
	err = b.Client.Get(ctx, "/v1/subscriptions/"+url.PathEscape(*subscription.StripeSubscriptionID), nil, &remote)
	if err != nil {
		if IsAPIError(err) {
			return ineligible("Subscription not found in Stripe."), nil
		}

		return RefundEligibility{}, fmt.Errorf("read subscription %s: %w", *subscription.StripeSubscriptionID, err)
	}

	periodEnd := remote.CurrentPeriodEnd
	if remote.Status != StatusActive && remote.Status != StatusTrialing {
		return ineligibleWithPeriod("Subscription status is '"+remote.Status+"'.", &periodEnd), nil
	}

	now := date.Now(ctx)
	started := time.Unix(remote.StartDate, 0).UTC()
	daysSinceStart := int(now.Sub(started).Hours() / 24)
	daysRemaining := RefundWindowDays - daysSinceStart
	if daysRemaining <= 0 {
		return ineligibleWithPeriod("The 30-day refund window has expired.", &periodEnd), nil
	}

	return RefundEligibility{
		Eligible:         true,
		DaysRemaining:    daysRemaining,
		Reason:           "Eligible for refund.",
		CurrentPeriodEnd: &periodEnd,
	}, nil
}

// Refund issues a full refund and cancels the subscription.
func (b *Billing) Refund(ctx context.Context, team models.Team) (Result, error) {
	eligibility, err := b.CheckRefundEligibility(ctx, team)
	if err != nil {
		return Result{}, err
	}
	if !eligibility.Eligible {
		return failure(eligibility.Reason), nil
	}

	subscription, err := TeamSubscription(ctx, team.ID)
	if err != nil {
		return Result{}, err
	}
	if subscription == nil || subscription.StripeSubscriptionID == nil {
		return failure("No active subscription found."), nil
	}
	subscriptionID := *subscription.StripeSubscriptionID

	var invoices []Invoice
	invoices, err = GetAll(ctx, b.Client, "/v1/invoices", url.Values{
		"subscription": {subscriptionID},
		"status":       {"paid"},
		"limit":        {"1"},
	}, func(invoice Invoice) string { return invoice.ID })
	if err != nil {
		return b.refundFailure(ctx, team.ID, err), nil
	}
	if len(invoices) == 0 {
		return failure("No paid invoice found to refund."), nil
	}

	paymentIntent := invoices[0].PaymentIntent
	if paymentIntent == "" {
		return failure("No payment intent found on the invoice."), nil
	}

	if err := b.Client.Post(ctx, "/v1/refunds", url.Values{
		"payment_intent": {paymentIntent},
	}, "refund-"+paymentIntent, nil); err != nil {
		return b.refundFailure(ctx, team.ID, err), nil
	}

	// Record the refund before cancelling, so it cannot be retried when the
	// cancel fails.
	now := date.Now(ctx)
	if err := updateSubscription(ctx, subscription, db.Values{
		"stripe_refunded_at": &now,
		"stripe_feedback":    "Refund requested by user",
		"stripe_comment":     "Full refund processed within 30-day window at " + now.Format("2006-01-02 15:04:05"),
	}); err != nil {
		return Result{}, err
	}

	if err := b.Client.Delete(ctx, "/v1/subscriptions/"+url.PathEscape(subscriptionID), nil, nil); err != nil {
		slog.ErrorContext(ctx, "refund succeeded but subscription cancel failed", "team_id", team.ID, "stripe_subscription_id", subscriptionID, "error", err)
		internalNotification(ctx, fmt.Sprintf("CRITICAL: Refund succeeded but cancel failed for subscription %s, team %d. Manual intervention required.", subscriptionID, team.ID))

		return failure("Refund succeeded, but subscription cancellation failed."), nil
	}

	if err := updateSubscription(ctx, subscription, db.Values{
		"stripe_cancel_at_period_end": false,
		"stripe_invoice_paid":         false,
		"stripe_trial_already_ended":  false,
		"stripe_past_due":             false,
	}); err != nil {
		return Result{}, err
	}
	if err := EndTeamSubscription(ctx, subscription); err != nil {
		return Result{}, err
	}

	slog.InfoContext(ctx, "refunded and cancelled a subscription", "team_id", team.ID, "stripe_subscription_id", subscriptionID)

	return Result{Success: true}, nil
}

func (b *Billing) refundFailure(ctx context.Context, teamID int64, err error) Result {
	if IsAPIError(err) {
		slog.ErrorContext(ctx, "stripe refund error", "team_id", teamID, "error", err)

		return failure("Stripe error: " + err.Error())
	}
	slog.ErrorContext(ctx, "refund error", "team_id", teamID, "error", err)

	return failure("An unexpected error occurred. Please contact support.")
}

func ineligible(reason string) RefundEligibility {
	return RefundEligibility{Reason: reason}
}

func ineligibleWithPeriod(reason string, periodEnd *int64) RefundEligibility {
	return RefundEligibility{Reason: reason, CurrentPeriodEnd: periodEnd}
}

// internalNotification records a message for the instance team. The
// notification channels are ported with the notification tasks; until then the
// message is logged.
func internalNotification(ctx context.Context, message string) {
	slog.ErrorContext(ctx, "internal notification", "message", message)
}
