package jobs

import (
	"context"
	"log/slog"
	"net/url"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/internal/stripe"
	"app/models"
	"app/services"
)

// VerifyStripeSubscriptionStatus refreshes a subscription row from Stripe.
// When the row has no Stripe subscription yet, it first links the customer's
// live subscription.
type VerifyStripeSubscriptionStatus struct {
	Subscription models.Subscription `queue:"model"`
}

func (VerifyStripeSubscriptionStatus) JobOptions() queue.Options {
	return queue.Options{
		Queue:   "go-high",
		Tries:   3,
		Backoff: []time.Duration{10 * time.Second, 30 * time.Second, 60 * time.Second},
	}
}

func (j VerifyStripeSubscriptionStatus) Handle(ctx context.Context) error {
	billing := services.From(ctx).Billing
	subscription := &j.Subscription

	if subscription.StripeSubscriptionID == nil && subscription.StripeCustomerID != nil {
		var listed struct {
			Data []stripe.Subscription `json:"data"`
		}
		err := billing.Client.Get(ctx, "/v1/subscriptions", url.Values{
			"customer": {*subscription.StripeCustomerID},
			"status":   {"all"},
			"limit":    {"10"},
		}, &listed)
		if err == nil {
			var found *stripe.Subscription
			for i := range listed.Data {
				candidate := listed.Data[i]
				if candidate.Status == stripe.StatusActive || candidate.Status == stripe.StatusPastDue {
					found = &candidate

					break
				}
			}
			if found == nil && len(listed.Data) > 0 {
				found = &listed.Data[0]
			}
			if found != nil {
				if err := model.Update(ctx, subscription, db.Values{"stripe_subscription_id": found.ID}); err != nil {
					return err
				}
			}
		}
	}

	if subscription.StripeSubscriptionID == nil {
		return nil
	}

	var remote stripe.Subscription
	if err := billing.Client.Get(ctx, "/v1/subscriptions/"+url.PathEscape(*subscription.StripeSubscriptionID), nil, &remote); err != nil {
		// The PHP job records the failure and does not retry.
		slog.ErrorContext(ctx, "verify subscription failed", "subscription_id", subscription.ID, "error", err)

		return nil
	}

	switch remote.Status {
	case stripe.StatusActive:
		return model.Update(ctx, subscription, db.Values{
			"stripe_invoice_paid":         true,
			"stripe_past_due":             false,
			"stripe_cancel_at_period_end": remote.CancelAtPeriodEnd,
		})
	case stripe.StatusPastDue:
		return model.Update(ctx, subscription, db.Values{
			"stripe_invoice_paid":         true,
			"stripe_past_due":             true,
			"stripe_cancel_at_period_end": remote.CancelAtPeriodEnd,
		})
	case stripe.StatusCanceled, stripe.StatusIncompleteExpired, stripe.StatusUnpaid:
		if err := model.Update(ctx, subscription, db.Values{
			"stripe_invoice_paid": false,
			"stripe_past_due":     false,
		}); err != nil {
			return err
		}

		return stripe.EndTeamSubscription(ctx, subscription)
	default:
		slog.WarnContext(ctx, "unknown subscription status in VerifyStripeSubscriptionStatus", "status", remote.Status, "stripe_customer_id", x02DerefString(subscription.StripeCustomerID))

		return nil
	}
}

func x02DerefString(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}
