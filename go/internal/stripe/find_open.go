package stripe

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

// Result is the success-and-message pair the PHP actions return.
type Result struct {
	Success bool
	Error   string
}

func failure(message string) Result { return Result{Error: message} }

// FindOpenSubscriptions ports FindOpenStripeSubscriptions: every subscription
// that did not end, of the customers with one of the emails and of the given
// customers. One email can have more than one Stripe customer, and a
// subscription can exist at Stripe without a row in Coolify.
func (b *Billing) FindOpenSubscriptions(ctx context.Context, emails []string, customerIDs []string) ([]Subscription, error) {
	// Stripe's email filter is case-sensitive.
	seenEmails := map[string]bool{}
	var wantedEmails []string
	for _, email := range emails {
		if email == "" {
			continue
		}
		for _, candidate := range []string{email, strings.ToLower(email)} {
			if !seenEmails[candidate] {
				seenEmails[candidate] = true
				wantedEmails = append(wantedEmails, candidate)
			}
		}
	}

	seenCustomers := map[string]bool{}
	var customers []string
	for _, id := range customerIDs {
		if id != "" && !seenCustomers[id] {
			seenCustomers[id] = true
			customers = append(customers, id)
		}
	}

	for _, email := range wantedEmails {
		found, err := GetAll(ctx, b.Client, "/v1/customers", url.Values{
			"email": {email},
			"limit": {"100"},
		}, func(c Customer) string { return c.ID })
		if err != nil {
			return nil, fmt.Errorf("list the Stripe customers of %s: %w", email, err)
		}
		for _, customer := range found {
			if !seenCustomers[customer.ID] {
				seenCustomers[customer.ID] = true
				customers = append(customers, customer.ID)
			}
		}
		if err := pause(ctx, requestDelay); err != nil {
			return nil, err
		}
	}

	var subscriptions []Subscription
	seenSubscriptions := map[string]bool{}
	for _, customerID := range customers {
		// Without a status filter, Stripe lists every subscription that is
		// not canceled.
		found, err := GetAll(ctx, b.Client, "/v1/subscriptions", url.Values{
			"customer": {customerID},
			"limit":    {"100"},
		}, func(s Subscription) string { return s.ID })
		if err != nil {
			return nil, fmt.Errorf("list the Stripe subscriptions of customer %s: %w", customerID, err)
		}
		for _, subscription := range found {
			if subscription.Status == StatusIncompleteExpired || seenSubscriptions[subscription.ID] {
				continue
			}
			seenSubscriptions[subscription.ID] = true
			subscriptions = append(subscriptions, subscription)
		}
		if err := pause(ctx, requestDelay); err != nil {
			return nil, err
		}
	}

	return subscriptions, nil
}

// TeamIDOf returns the team that records the subscription, else the team in
// its metadata.
func TeamIDOf(ctx context.Context, subscription Subscription) (int64, bool) {
	teamID, err := db.Table("subscriptions").
		WhereEq("stripe_subscription_id", subscription.ID).
		Value[int64](ctx, "team_id")
	if err == nil {
		return teamID, true
	}

	raw := subscription.Metadata["team_id"]
	parsed, parseErr := strconv.ParseInt(raw, 10, 64)
	if parseErr != nil {
		return 0, false
	}

	return parsed, true
}

const requestDelay = 50 * time.Millisecond

func pause(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		return nil
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// updateSubscription writes the given columns on a subscription row. It goes
// through model.Update so the model's ended_at hook runs.
func updateSubscription(ctx context.Context, subscription *models.Subscription, values db.Values) error {
	if err := model.Update(ctx, subscription, values); err != nil {
		return fmt.Errorf("update subscription %d: %w", subscription.ID, err)
	}

	return nil
}
