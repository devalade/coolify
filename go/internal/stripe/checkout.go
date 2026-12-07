package stripe

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

// Subscription statuses that block a new checkout.
var blockingStatuses = []string{
	StatusActive,
	StatusIncomplete,
	StatusPastDue,
	StatusPaused,
	StatusTrialing,
	StatusUnpaid,
}

// Statuses a customer can recover from in the billing portal.
var recoverableStatuses = []string{
	StatusIncomplete,
	StatusPastDue,
	StatusPaused,
	StatusUnpaid,
}

// CheckoutLockKey is the cache lock that serializes checkout attempts of one
// team.
func CheckoutLockKey(teamID int64) string {
	return "stripe-checkout:team:" + strconv.FormatInt(teamID, 10)
}

// CreateCheckoutSession opens or reuses a Stripe Checkout session for a team.
// Two near-simultaneous attempts of one team share one session through a cache
// lock.
func (b *Billing) CreateCheckoutSession(ctx context.Context, team models.Team, user models.User, priceID string) (*CheckoutSession, error) {
	lock := cache.Lock(CheckoutLockKey(team.ID), 30*time.Second)

	var session *CheckoutSession
	acquired, err := lock.Run(ctx, func(lockCtx context.Context) error {
		created, err := b.createOrReuseSession(lockCtx, team, user, priceID)
		if err != nil {
			return err
		}
		session = created

		return nil
	})
	if err != nil {
		return nil, err
	}
	if !acquired {
		return nil, &CheckoutError{Message: "A subscription checkout is already being created for this team."}
	}

	return session, nil
}

func (b *Billing) createOrReuseSession(ctx context.Context, team models.Team, user models.User, priceID string) (*CheckoutSession, error) {
	// The PHP action raises the SDK's network retry count for the duration of
	// the checkout.
	client := *b.Client
	client.MaxNetworkRetries = 2

	subscription, err := db.Table("subscriptions").WhereEq("team_id", team.ID).OrderBy("id").First[models.Subscription](ctx)
	if err != nil && !db.IsNotFound(err) {
		return nil, fmt.Errorf("load the subscription of team %d: %w", team.ID, err)
	}
	rowExists := err == nil

	customerID := ""
	if rowExists && subscription.StripeCustomerID != nil {
		customerID = *subscription.StripeCustomerID
	}
	if customerID == "" {
		var customer Customer
		if err := client.Post(ctx, "/v1/customers", url.Values{
			"email":             {user.Email},
			"metadata[team_id]": {strconv.FormatInt(team.ID, 10)},
		}, "coolify-team-"+strconv.FormatInt(team.ID, 10)+"-customer", &customer); err != nil {
			return nil, fmt.Errorf("create the Stripe customer of team %d: %w", team.ID, err)
		}
		customerID = customer.ID

		if !rowExists {
			subscription = models.Subscription{TeamID: team.ID}
			if err := model.Create(ctx, &subscription); err != nil {
				return nil, fmt.Errorf("create the subscription row of team %d: %w", team.ID, err)
			}
		}
		if err := model.Update(ctx, &subscription, db.Values{"stripe_customer_id": customerID}); err != nil {
			return nil, fmt.Errorf("save the Stripe customer of team %d: %w", team.ID, err)
		}

		slog.InfoContext(ctx, "stripe customer assigned for subscription checkout", "team_id", team.ID, "stripe_customer_id", customerID)
	}

	var blocking *Subscription
	err = eachSubscription(ctx, &client, url.Values{
		"customer": {customerID},
		"limit":    {"10"},
		"status":   {"all"},
	}, func(candidate Subscription) bool {
		for _, status := range blockingStatuses {
			if candidate.Status == status {
				blocking = &candidate

				return false
			}
		}

		return true
	})
	if err != nil {
		return nil, fmt.Errorf("list the Stripe subscriptions of customer %s: %w", customerID, err)
	}
	if blocking != nil {
		return nil, b.checkoutBlocked(ctx, team, customerID, *blocking)
	}

	var sessions list[CheckoutSession]
	if err := client.Get(ctx, "/v1/checkout/sessions", url.Values{
		"customer": {customerID},
		"limit":    {"10"},
		"status":   {"open"},
	}, &sessions); err != nil {
		return nil, fmt.Errorf("list the open checkout sessions of customer %s: %w", customerID, err)
	}

	var open *CheckoutSession
	for i := range sessions.Data {
		candidate := sessions.Data[i]
		if candidate.Mode == "subscription" && candidate.Status == "open" {
			open = &candidate
			break
		}
	}

	if open != nil {
		var lineItems list[LineItem]
		if err := client.Get(ctx, "/v1/checkout/sessions/"+url.PathEscape(open.ID)+"/line_items", nil, &lineItems); err != nil {
			return nil, fmt.Errorf("list the line items of checkout session %s: %w", open.ID, err)
		}
		if len(lineItems.Data) == 1 && lineItems.Data[0].Price.ID == priceID {
			slog.InfoContext(ctx, "reusing a pending Stripe subscription checkout", "team_id", team.ID, "stripe_customer_id", customerID, "stripe_checkout_session_id", open.ID)

			return open, nil
		}

		if err := client.Post(ctx, "/v1/checkout/sessions/"+url.PathEscape(open.ID)+"/expire", nil, "", nil); err != nil {
			return nil, fmt.Errorf("expire checkout session %s: %w", open.ID, err)
		}
	}

	appURL := config.From(ctx).App.URL
	expiresAt := date.Now(ctx).Add(35 * time.Minute).Unix()

	params := url.Values{
		"allow_promotion_codes":                             {"true"},
		"billing_address_collection":                        {"required"},
		"client_reference_id":                               {strconv.FormatInt(user.ID, 10) + ":" + strconv.FormatInt(team.ID, 10)},
		"customer":                                          {customerID},
		"customer_update[name]":                             {"auto"},
		"customer_update[address]":                          {"auto"},
		"line_items[0][price]":                              {priceID},
		"line_items[0][adjustable_quantity][enabled]":       {"true"},
		"line_items[0][adjustable_quantity][minimum]":       {"2"},
		"line_items[0][quantity]":                           {"2"},
		"tax_id_collection[enabled]":                        {"true"},
		"automatic_tax[enabled]":                            {"true"},
		"subscription_data[metadata][user_id]":              {strconv.FormatInt(user.ID, 10)},
		"subscription_data[metadata][team_id]":              {strconv.FormatInt(team.ID, 10)},
		"payment_method_collection":                         {"if_required"},
		"mode":                                              {"subscription"},
		"expires_at":                                        {strconv.FormatInt(expiresAt, 10)},
		"after_expiration[recovery][enabled]":               {"true"},
		"after_expiration[recovery][allow_promotion_codes]": {"false"},
		"success_url":                                       {appURL + "/?success=1"},
		"cancel_url":                                        {appURL + "/subscription/new?cancelled=1"},
	}

	var created CheckoutSession
	if err := client.Post(ctx, "/v1/checkout/sessions", params, "", &created); err != nil {
		return nil, fmt.Errorf("create the Stripe checkout session of team %d: %w", team.ID, err)
	}

	slog.InfoContext(ctx, "stripe subscription checkout created", "team_id", team.ID, "stripe_customer_id", customerID, "stripe_checkout_session_id", created.ID)

	return &created, nil
}

func (b *Billing) checkoutBlocked(ctx context.Context, team models.Team, customerID string, blocking Subscription) *CheckoutError {
	slog.WarnContext(ctx, "stripe subscription checkout blocked by existing subscription", "team_id", team.ID, "stripe_customer_id", customerID, "stripe_subscription_id", blocking.ID, "stripe_subscription_status", blocking.Status)

	checkoutErr := &CheckoutError{Message: blockingMessage(blocking.Status)}
	for _, status := range recoverableStatuses {
		if blocking.Status == status {
			checkoutErr.PortalURL = b.billingPortalURL(ctx, customerID)

			break
		}
	}

	return checkoutErr
}

func blockingMessage(status string) string {
	switch status {
	case StatusIncomplete:
		return "This team's subscription payment is incomplete. Complete the payment in the billing portal."
	case StatusPastDue:
		return "This team's subscription payment is past due. Update the payment method or settle the outstanding invoice in the billing portal."
	case StatusUnpaid:
		return "This team's subscription is unpaid. Settle the outstanding invoice in the billing portal."
	case StatusPaused:
		return "This team's subscription is paused. Resume it in the billing portal."
	default:
		return "Team already has an active subscription."
	}
}

func (b *Billing) billingPortalURL(ctx context.Context, customerID string) string {
	var session PortalSession
	err := b.Client.Post(ctx, "/v1/billing_portal/sessions", url.Values{
		"customer":   {customerID},
		"return_url": {config.From(ctx).App.URL + "/subscription"},
	}, "", &session)
	if err != nil || session.URL == "" {
		return ""
	}

	return session.URL
}

// eachSubscription walks every page of a subscription list and stops when fn
// returns false.
func eachSubscription(ctx context.Context, client *Client, params url.Values, fn func(Subscription) bool) error {
	after := ""
	for {
		page := url.Values{}
		for key, values := range params {
			page[key] = append([]string(nil), values...)
		}
		if after != "" {
			page.Set("starting_after", after)
		}

		var response list[Subscription]
		if err := client.Get(ctx, "/v1/subscriptions", page, &response); err != nil {
			return err
		}
		for _, subscription := range response.Data {
			if !fn(subscription) {
				return nil
			}
		}
		if !response.HasMore || len(response.Data) == 0 {
			return nil
		}
		after = response.Data[len(response.Data)-1].ID
	}
}

// IsCheckoutUnavailable reports whether err is a checkout that a billing state
// blocks.
func IsCheckoutUnavailable(err error) (*CheckoutError, bool) {
	var checkoutErr *CheckoutError
	if errors.As(err, &checkoutErr) {
		return checkoutErr, true
	}

	return nil, false
}
