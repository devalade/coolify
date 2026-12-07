package stripe

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"time"

	"go.laravel.com/db"
	"log/slog"

	"app/models"
)

// CancelSummary is the result of cancelling every subscription of a user.
type CancelSummary struct {
	Cancelled int
	Failed    int
	Errors    []string
}

// VerifiedSubscription is a local subscription that Stripe still carries.
type VerifiedSubscription struct {
	Subscription     models.Subscription
	StripeStatus     string
	CurrentPeriodEnd int64
}

// NotFoundSubscription is a local subscription that Stripe no longer carries.
type NotFoundSubscription struct {
	Subscription models.Subscription
	Reason       string
}

// SubscriptionVerification is the result of checking every subscription of a
// user against Stripe.
type SubscriptionVerification struct {
	Verified []VerifiedSubscription
	NotFound []NotFoundSubscription
	Errors   []string
}

// OwnerSubscriptions returns the active subscription of every team the user
// owns.
func OwnerSubscriptions(ctx context.Context, userID int64) ([]models.Subscription, error) {
	teams, err := db.Table("team_user").
		WhereEq("user_id", userID).
		WhereEq("role", string(models.RoleOwner)).
		Pluck[int64](ctx, "team_id")
	if err != nil {
		return nil, fmt.Errorf("load the teams of user %d: %w", userID, err)
	}
	if len(teams) == 0 {
		return nil, nil
	}

	subscriptions, err := db.Table("subscriptions").
		WhereIn("team_id", teams).
		WhereNotNull("stripe_subscription_id").
		WhereEq("stripe_invoice_paid", true).
		OrderBy("id").
		Get[models.Subscription](ctx)
	if err != nil {
		return nil, fmt.Errorf("load the subscriptions of user %d: %w", userID, err)
	}

	return subscriptions, nil
}

// VerifySubscriptionsInStripe checks every subscription of the user against
// Stripe, so the caller never cancels a subscription Stripe already ended.
func (b *Billing) VerifySubscriptionsInStripe(ctx context.Context, userID int64) (SubscriptionVerification, error) {
	var verification SubscriptionVerification
	if !b.IsCloud() {
		return verification, nil
	}

	subscriptions, err := OwnerSubscriptions(ctx, userID)
	if err != nil {
		return verification, err
	}

	for _, subscription := range subscriptions {
		if subscription.StripeSubscriptionID == nil {
			continue
		}
		id := *subscription.StripeSubscriptionID

		var remote Subscription
		err := b.Client.Get(ctx, "/v1/subscriptions/"+url.PathEscape(id), nil, &remote)
		switch {
		case err == nil && (remote.Status == StatusActive || remote.Status == StatusTrialing || remote.Status == StatusPastDue):
			verification.Verified = append(verification.Verified, VerifiedSubscription{
				Subscription:     subscription,
				StripeStatus:     remote.Status,
				CurrentPeriodEnd: remote.CurrentPeriodEnd,
			})
		case err == nil:
			verification.NotFound = append(verification.NotFound, NotFoundSubscription{
				Subscription: subscription,
				Reason:       "Status in Stripe: " + remote.Status,
			})
		case IsResourceMissing(err):
			verification.NotFound = append(verification.NotFound, NotFoundSubscription{
				Subscription: subscription,
				Reason:       "Not found in Stripe",
			})
		default:
			message := fmt.Sprintf("Error verifying subscription %s: %v", id, err)
			verification.Errors = append(verification.Errors, message)
			slog.ErrorContext(ctx, message)
		}
	}

	return verification, nil
}

// CancelAllSubscriptions cancels every active subscription the user owns.
func (b *Billing) CancelAllSubscriptions(ctx context.Context, userID int64) (CancelSummary, error) {
	var summary CancelSummary
	if !b.IsCloud() {
		return summary, nil
	}

	subscriptions, err := OwnerSubscriptions(ctx, userID)
	if err != nil {
		return summary, err
	}

	for i := range subscriptions {
		subscription := subscriptions[i]
		if err := b.cancelSingleSubscription(ctx, &subscription); err != nil {
			summary.Failed++
			message := fmt.Sprintf("Failed to cancel subscription %s: %v", deref(subscription.StripeSubscriptionID), err)
			summary.Errors = append(summary.Errors, message)
			slog.ErrorContext(ctx, message)
			continue
		}
		summary.Cancelled++
	}

	return summary, nil
}

func (b *Billing) cancelSingleSubscription(ctx context.Context, subscription *models.Subscription) error {
	if subscription.StripeSubscriptionID == nil {
		return errors.New("the subscription has no Stripe id")
	}

	if err := b.Client.Delete(ctx, "/v1/subscriptions/"+url.PathEscape(*subscription.StripeSubscriptionID), nil, nil); err != nil {
		return err
	}

	now := time.Now().UTC().Format("2006-01-02 15:04:05")
	if err := updateSubscription(ctx, subscription, db.Values{
		"stripe_cancel_at_period_end": false,
		"stripe_invoice_paid":         false,
		"stripe_trial_already_ended":  false,
		"stripe_past_due":             false,
		"stripe_feedback":             "User account deleted",
		"stripe_comment":              "Subscription cancelled due to user account deletion at " + now,
	}); err != nil {
		return err
	}

	slog.InfoContext(ctx, "cancelled a Stripe subscription", "stripe_subscription_id", *subscription.StripeSubscriptionID, "team_id", subscription.TeamID)

	return EndTeamSubscription(ctx, subscription)
}

// CancelByID cancels one Stripe subscription and ends every local row that
// records it. A subscription Stripe already ended counts as cancelled, so a
// lapsed owner can still delete the account.
func (b *Billing) CancelByID(ctx context.Context, subscriptionID string) (bool, error) {
	if !b.IsCloud() {
		return false, nil
	}

	if subscriptionID == "" {
		return false, nil
	}

	ended, err := b.endedAtStripe(ctx, subscriptionID)
	if err != nil {
		slog.ErrorContext(ctx, "failed to read a Stripe subscription before cancelling it", "stripe_subscription_id", subscriptionID, "error", err)

		return false, err
	}
	if !ended {
		if err := b.Client.Delete(ctx, "/v1/subscriptions/"+url.PathEscape(subscriptionID), nil, nil); err != nil {
			slog.ErrorContext(ctx, "failed to cancel a Stripe subscription", "stripe_subscription_id", subscriptionID, "error", err)

			return false, err
		}
	}

	subscriptions, err := db.Table("subscriptions").
		WhereEq("stripe_subscription_id", subscriptionID).
		Get[models.Subscription](ctx)
	if err != nil {
		return false, fmt.Errorf("load the local rows of subscription %s: %w", subscriptionID, err)
	}
	for i := range subscriptions {
		if err := EndTeamSubscription(ctx, &subscriptions[i]); err != nil {
			return false, err
		}
	}

	return true, nil
}

func (b *Billing) endedAtStripe(ctx context.Context, subscriptionID string) (bool, error) {
	var remote Subscription
	err := b.Client.Get(ctx, "/v1/subscriptions/"+url.PathEscape(subscriptionID), nil, &remote)
	if err != nil {
		if IsResourceMissing(err) {
			return true, nil
		}

		return false, err
	}

	return remote.Status == StatusCanceled || remote.Status == StatusIncompleteExpired, nil
}

func deref(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}
