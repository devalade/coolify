package jobs

import (
	"context"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"go.laravel.com/queue"

	"app/internal/stripe"
	"app/models"
	"app/services"
)

// UpdateStripeCustomerEmail updates a Stripe customer's email when a team
// owner changes their own email and the Stripe customer still has the old one.
type UpdateStripeCustomerEmail struct {
	TeamID   int64
	UserID   int64
	NewEmail string
	OldEmail string
}

func (UpdateStripeCustomerEmail) JobOptions() queue.Options {
	return queue.Options{
		Queue:   "go-high",
		Tries:   3,
		Backoff: []time.Duration{10 * time.Second, 30 * time.Second, 60 * time.Second},
	}
}

func (j UpdateStripeCustomerEmail) Handle(ctx context.Context) error {
	billing := services.From(ctx).Billing
	if !billing.IsCloud() {
		slog.InfoContext(ctx, "skipping Stripe email update - not cloud", "team_id", j.TeamID, "user_id", j.UserID)

		return nil
	}

	subscription, err := stripe.TeamSubscription(ctx, j.TeamID)
	if err != nil {
		return err
	}
	if subscription == nil {
		slog.InfoContext(ctx, "skipping Stripe email update - no subscription", "team_id", j.TeamID, "user_id", j.UserID)

		return nil
	}

	role, err := stripe.TeamMemberRole(ctx, j.TeamID, j.UserID)
	if err != nil {
		return err
	}
	if role != models.RoleOwner {
		slog.InfoContext(ctx, "skipping Stripe email update - user is not team owner", "team_id", j.TeamID, "user_id", j.UserID)

		return nil
	}

	if subscription.StripeCustomerID == nil || *subscription.StripeCustomerID == "" {
		slog.InfoContext(ctx, "skipping Stripe email update - no Stripe customer ID", "team_id", j.TeamID, "user_id", j.UserID)

		return nil
	}
	customerID := *subscription.StripeCustomerID

	var customer stripe.Customer
	if err := billing.Client.Get(ctx, "/v1/customers/"+url.PathEscape(customerID), nil, &customer); err != nil {
		slog.ErrorContext(ctx, "failed to read the Stripe customer", "team_id", j.TeamID, "stripe_customer_id", customerID, "error", err)

		return err
	}

	if !strings.EqualFold(customer.Email, j.OldEmail) {
		slog.InfoContext(ctx, "skipping Stripe email update - Stripe customer email does not match the user's old email", "team_id", j.TeamID, "user_id", j.UserID, "stripe_customer_id", customerID)

		return nil
	}

	if err := billing.Client.Post(ctx, "/v1/customers/"+url.PathEscape(customerID), url.Values{
		"email": {j.NewEmail},
	}, "", nil); err != nil {
		slog.ErrorContext(ctx, "failed to update the Stripe customer", "team_id", j.TeamID, "stripe_customer_id", customerID, "error", err)

		return err
	}

	slog.InfoContext(ctx, "successfully updated the Stripe customer email", "team_id", j.TeamID, "user_id", j.UserID, "stripe_customer_id", customerID)

	return nil
}

// Failed runs once the job is out of retries.
func (j UpdateStripeCustomerEmail) Failed(ctx context.Context, err error) error {
	slog.ErrorContext(ctx, "permanently failed to update the Stripe customer email", "team_id", j.TeamID, "user_id", j.UserID, "error", err)

	return nil
}
