package stripe

import (
	"context"
	"log/slog"
	"net/url"

	"go.laravel.com/date"
	"go.laravel.com/db"

	"app/models"
)

// CancelNow ports Subscription\Actions::cancelSubscriptionNow for a plain
// cancellation: the Stripe subscription ends at once, the row records who
// ended it, and the team's servers become unusable unless another row pays.
func (b *Billing) CancelNow(ctx context.Context, team models.Team) (Result, error) {
	subscription, err := TeamSubscription(ctx, team.ID)
	if err != nil {
		return Result{}, err
	}
	if subscription == nil || subscription.StripeSubscriptionID == nil || *subscription.StripeSubscriptionID == "" {
		return failure("No active subscription found."), nil
	}
	subscriptionID := *subscription.StripeSubscriptionID

	if err := b.Client.Delete(ctx, "/v1/subscriptions/"+url.PathEscape(subscriptionID), nil, nil); err != nil {
		slog.ErrorContext(ctx, "immediate cancellation error", "team_id", team.ID, "error", err)

		return failure("An unexpected error occurred. Please contact support."), nil
	}

	now := date.Now(ctx)
	if err := updateSubscription(ctx, subscription, db.Values{
		"stripe_cancel_at_period_end": false,
		"stripe_invoice_paid":         false,
		"stripe_trial_already_ended":  false,
		"stripe_past_due":             false,
		"stripe_feedback":             "Cancelled immediately by user",
		"stripe_comment":              "Subscription cancelled immediately by user at " + now.Format("2006-01-02 15:04:05"),
	}); err != nil {
		return Result{}, err
	}
	if err := EndTeamSubscription(ctx, subscription); err != nil {
		return Result{}, err
	}

	slog.InfoContext(ctx, "subscription cancelled immediately", "team_id", team.ID, "stripe_subscription_id", subscriptionID)

	return Result{Success: true}, nil
}
