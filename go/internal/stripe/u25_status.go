package stripe

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
	"strings"

	"go.laravel.com/db"

	"app/models"
)

// StatusOutcome is what a status check found at Stripe for a team that has no
// active plan yet.
type StatusOutcome struct {
	// Active means the subscription is paid and the row was updated.
	Active bool
	// LimitChanged means the team's server limit was set from the plan, so the
	// server limit check should run.
	LimitChanged bool
	Unpaid       bool
	Cancelled    bool
}

// RefreshStatus ports Subscription\Index::getStripeStatus: it looks up the
// Stripe customer of the team, finds the subscription that carries the team in
// its metadata, and copies a paid plan into the row. A team without a Stripe
// customer yields an empty outcome.
func (b *Billing) RefreshStatus(ctx context.Context, team models.Team) (StatusOutcome, error) {
	var outcome StatusOutcome

	subscription, err := TeamSubscription(ctx, team.ID)
	if err != nil {
		return outcome, err
	}
	if subscription == nil || subscription.StripeCustomerID == nil || *subscription.StripeCustomerID == "" {
		return outcome, nil
	}

	var customer Customer
	if err := b.Client.Get(ctx, "/v1/customers/"+url.PathEscape(*subscription.StripeCustomerID), nil, &customer); err != nil {
		return outcome, fmt.Errorf("read the Stripe customer of team %d: %w", team.ID, err)
	}

	var remote list[Subscription]
	if err := b.Client.Get(ctx, "/v1/subscriptions", url.Values{"customer": {customer.ID}}, &remote); err != nil {
		return outcome, fmt.Errorf("list the Stripe subscriptions of team %d: %w", team.ID, err)
	}
	if len(remote.Data) == 0 {
		outcome.Cancelled = true

		return outcome, nil
	}

	teamID := strconv.FormatInt(team.ID, 10)
	var found *Subscription
	for i := range remote.Data {
		if remote.Data[i].Metadata["team_id"] == teamID {
			found = &remote.Data[i]

			break
		}
	}
	if found == nil {
		return outcome, nil
	}

	if err := updateSubscription(ctx, subscription, db.Values{"stripe_subscription_id": found.ID}); err != nil {
		return outcome, err
	}

	switch found.Status {
	case StatusActive:
		var item SubscriptionItem
		if len(found.Items.Data) > 0 {
			item = found.Items.Data[0]
		}
		values := db.Values{
			"stripe_invoice_paid":         true,
			"stripe_past_due":             false,
			"stripe_cancel_at_period_end": found.CancelAtPeriodEnd,
		}
		if item.Price.ID != "" {
			values["stripe_plan_id"] = item.Price.ID
		}
		if err := updateSubscription(ctx, subscription, values); err != nil {
			return outcome, err
		}

		if strings.Contains(item.Price.LookupKey, "dynamic") {
			quantity := item.Quantity
			if len(found.Items.Data) == 0 {
				quantity = MinServerLimit
			}
			limit := max(int64(MinServerLimit), min(quantity, int64(MaxServerLimit)))
			if _, err := db.Table("teams").WhereEq("id", team.ID).Update(ctx, db.Values{"custom_server_limit": int32(limit)}); err != nil {
				return outcome, fmt.Errorf("set the server limit of team %d: %w", team.ID, err)
			}
			outcome.LimitChanged = true
		}

		outcome.Active = true
		slog.InfoContext(ctx, "subscription status refreshed from Stripe", "team_id", team.ID, "stripe_subscription_id", found.ID)
	case StatusUnpaid:
		outcome.Unpaid = true
	}

	return outcome, nil
}
