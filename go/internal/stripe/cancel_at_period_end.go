package stripe

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"

	"go.laravel.com/db"

	"app/models"
)

// CancelAtPeriodEnd cancels a team's subscription at the end of the current
// billing period.
func (b *Billing) CancelAtPeriodEnd(ctx context.Context, team models.Team) (Result, error) {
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
	if subscription.StripeCancelAtPeriodEnd {
		return failure("Subscription is already set to cancel at the end of the billing period."), nil
	}

	err = b.Client.Post(ctx, "/v1/subscriptions/"+url.PathEscape(*subscription.StripeSubscriptionID), url.Values{
		"cancel_at_period_end": {"true"},
	}, "", nil)
	if err != nil {
		if IsAPIError(err) {
			slog.ErrorContext(ctx, "stripe cancel at period end error", "team_id", team.ID, "error", err)

			return failure("Stripe error: " + err.Error()), nil
		}
		slog.ErrorContext(ctx, "cancel at period end error", "team_id", team.ID, "error", err)

		return failure("An unexpected error occurred. Please contact support."), nil
	}

	if err := updateSubscription(ctx, subscription, db.Values{"stripe_cancel_at_period_end": true}); err != nil {
		return Result{}, err
	}

	slog.InfoContext(ctx, "subscription set to cancel at period end", "team_id", team.ID, "stripe_subscription_id", *subscription.StripeSubscriptionID)

	return Result{Success: true}, nil
}

// ResumeSubscription resumes a subscription that was set to cancel at the end
// of the billing period.
func (b *Billing) ResumeSubscription(ctx context.Context, team models.Team) (Result, error) {
	subscription, err := TeamSubscription(ctx, team.ID)
	if err != nil {
		return Result{}, err
	}
	if subscription == nil || subscription.StripeSubscriptionID == nil {
		return failure("No active subscription found."), nil
	}
	if !subscription.StripeCancelAtPeriodEnd {
		return failure("Subscription is not set to cancel."), nil
	}

	err = b.Client.Post(ctx, "/v1/subscriptions/"+url.PathEscape(*subscription.StripeSubscriptionID), url.Values{
		"cancel_at_period_end": {"false"},
	}, "", nil)
	if err != nil {
		if IsAPIError(err) {
			slog.ErrorContext(ctx, "stripe resume subscription error", "team_id", team.ID, "error", err)

			return failure("Stripe error: " + err.Error()), nil
		}
		slog.ErrorContext(ctx, "resume subscription error", "team_id", team.ID, "error", err)

		return failure("An unexpected error occurred. Please contact support."), nil
	}

	if err := updateSubscription(ctx, subscription, db.Values{"stripe_cancel_at_period_end": false}); err != nil {
		return Result{}, err
	}

	slog.InfoContext(ctx, "subscription resumed", "team_id", team.ID, "stripe_subscription_id", *subscription.StripeSubscriptionID)

	return Result{Success: true}, nil
}

// UpdateCustomerEmail keeps a team's Stripe customer email in step with an
// owner's new email.
func (b *Billing) UpdateCustomerEmail(ctx context.Context, teamID int64, newEmail string) error {
	if !b.IsStripe() {
		return nil
	}

	subscription, err := TeamSubscription(ctx, teamID)
	if err != nil || subscription == nil || subscription.StripeCustomerID == nil || *subscription.StripeCustomerID == "" {
		return err
	}

	if err := b.Client.Post(ctx, "/v1/customers/"+url.PathEscape(*subscription.StripeCustomerID), url.Values{
		"email": {newEmail},
	}, "", nil); err != nil {
		return fmt.Errorf("update the Stripe customer email of team %d: %w", teamID, err)
	}

	return nil
}
