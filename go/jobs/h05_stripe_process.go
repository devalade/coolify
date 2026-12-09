package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/internal/stripe"
	"app/models"
	"app/services"
)

// H05StripeProcess applies a Stripe webhook event, ported from
// App\Jobs\StripeProcessJob. The event is the signed body the webhook accepted
// and stored as raw JSON.
type H05StripeProcess struct {
	Event stripe.H05Event `json:"event"`
}

func (H05StripeProcess) JobOptions() queue.Options {
	return queue.Options{Queue: "go-high", Tries: 3, Timeout: 5 * time.Minute}
}

// Handle records a failure as an internal notification instead of retrying,
// the way the PHP job catches its own exceptions.
func (j H05StripeProcess) Handle(ctx context.Context) error {
	if err := j.process(ctx); err != nil {
		x02InternalNotification(ctx, "StripeProcessJob error: "+err.Error())
	}

	return nil
}

func (j H05StripeProcess) process(ctx context.Context) error {
	billing := services.From(ctx).Billing

	switch j.Event.Type {
	case "radar.early_fraud_warning.created":
		return h05EarlyFraudWarning(ctx, billing, j.Event)
	case "checkout.session.completed":
		return h05CheckoutCompleted(ctx, j.Event)
	case "checkout.session.expired":
		return h05CheckoutExpired(ctx, billing, j.Event)
	case "invoice.paid":
		return h05InvoicePaid(ctx, billing, j.Event)
	case "invoice.payment_failed":
		return h05InvoicePaymentFailed(ctx, billing, j.Event)
	case "payment_intent.payment_failed":
		return h05PaymentIntentFailed(ctx, j.Event)
	case "customer.subscription.created":
		return h05SubscriptionCreated(ctx, j.Event)
	case "customer.subscription.updated":
		return h05SubscriptionUpdated(ctx, j.Event)
	case "customer.subscription.deleted":
		return h05SubscriptionDeleted(ctx, j.Event)
	default:
		return fmt.Errorf("Unhandled event type: %s", j.Event.Type)
	}
}

func h05EarlyFraudWarning(ctx context.Context, billing *stripe.Billing, event stripe.H05Event) error {
	warning, err := stripe.H05Object[stripe.H05FraudWarning](event)
	if err != nil {
		return err
	}

	if warning.Charge != "" {
		if err := billing.Client.Post(ctx, "/v1/refunds", url.Values{
			"charge": {warning.Charge},
		}, "", nil); err != nil {
			return fmt.Errorf("refund charge %s: %w", warning.Charge, err)
		}
	}

	var intent stripe.PaymentIntent
	if err := billing.Client.Get(ctx, "/v1/payment_intents/"+url.PathEscape(warning.PaymentIntent), nil, &intent); err != nil {
		return fmt.Errorf("retrieve payment intent %s: %w", warning.PaymentIntent, err)
	}

	email := ""
	if intent.Customer != "" {
		var customer stripe.Customer
		if err := billing.Client.Get(ctx, "/v1/customers/"+url.PathEscape(intent.Customer), nil, &customer); err != nil {
			return fmt.Errorf("retrieve Stripe customer %s: %w", intent.Customer, err)
		}
		email = customer.Email
	}

	open, err := billing.FindOpenSubscriptions(ctx, []string{email}, []string{intent.Customer})
	if err != nil {
		return err
	}
	subscriptionIDs := make([]string, 0, len(open))
	for _, subscription := range open {
		subscriptionIDs = append(subscriptionIDs, subscription.ID)
	}

	local, err := db.Table("subscriptions").
		WhereEq("stripe_customer_id", intent.Customer).
		WhereNotNull("stripe_subscription_id").
		Pluck[string](ctx, "stripe_subscription_id")
	if err != nil {
		return fmt.Errorf("load the local rows of Stripe customer %s: %w", intent.Customer, err)
	}
	subscriptionIDs = h05Unique(append(subscriptionIDs, local...))

	detail := fmt.Sprintf("Charge: %s, id: %s, pi: %s", warning.Charge, warning.ID, warning.PaymentIntent)
	if len(subscriptionIDs) == 0 {
		message := "Early fraud warning: subscription not found. " + detail
		x02InternalNotification(ctx, message)

		return errors.New(message)
	}

	var failed []string
	for _, subscriptionID := range subscriptionIDs {
		cancelled, err := billing.CancelByID(ctx, subscriptionID)
		if err != nil || !cancelled {
			failed = append(failed, subscriptionID)
		}
	}
	if len(failed) > 0 {
		message := "Early fraud warning: could not cancel subscriptions " + strings.Join(failed, ", ") + ". " + detail
		x02InternalNotification(ctx, "Early fraud warning: refunded, but could not cancel subscriptions "+strings.Join(failed, ", ")+". "+detail)

		return errors.New(message)
	}

	x02InternalNotification(ctx, "Early fraud warning created Refunded, subscriptions canceled: "+strings.Join(subscriptionIDs, ", ")+". Email: "+email+", "+detail)

	return nil
}

func h05CheckoutCompleted(ctx context.Context, event stripe.H05Event) error {
	data, err := stripe.H05Object[stripe.H05CheckoutSession](event)
	if err != nil {
		return err
	}
	if data.ClientReferenceID == nil {
		return nil
	}

	userID, teamID, err := h05ClientReference(*data.ClientReferenceID)
	if err != nil {
		return err
	}
	team, err := h05FindTeam(ctx, teamID)
	if err != nil {
		return err
	}
	if team == nil {
		return fmt.Errorf("team %d not found", teamID)
	}

	customerID := h05Deref(data.Customer)
	subscriptionID := h05Deref(data.Subscription)
	role, err := stripe.TeamMemberRole(ctx, teamID, userID)
	if err != nil {
		return err
	}
	if !role.IsAdmin() {
		return fmt.Errorf("User %d is not an admin or owner of team %d, customerid: %s, subscriptionid: %s.", userID, teamID, customerID, subscriptionID)
	}

	subscription, _, err := model.UpdateOrCreate[models.Subscription](ctx,
		db.Values{"team_id": teamID},
		db.Values{
			"stripe_subscription_id": h05Nullable(subscriptionID),
			"stripe_customer_id":     h05Nullable(customerID),
			"stripe_invoice_paid":    true,
			"stripe_past_due":        false,
		})
	if err != nil {
		return fmt.Errorf("save the subscription of team %d: %w", teamID, err)
	}

	slog.InfoContext(ctx, "Stripe subscription checkout completed.",
		"team_id", teamID,
		"stripe_customer_id", customerID,
		"stripe_checkout_session_id", data.ID,
		"stripe_subscription_id", h05Deref(subscription.StripeSubscriptionID),
	)

	return nil
}

func h05CheckoutExpired(ctx context.Context, billing *stripe.Billing, event stripe.H05Event) error {
	if !billing.IsCloud() {
		return nil
	}

	data, err := stripe.H05Object[stripe.H05CheckoutSession](event)
	if err != nil {
		return err
	}
	if data.Mode != "subscription" || data.ClientReferenceID == nil {
		return nil
	}

	userID, teamID, err := h05ClientReference(*data.ClientReferenceID)
	if err != nil {
		return err
	}
	team, err := h05FindTeam(ctx, teamID)
	if err != nil {
		return err
	}
	if team == nil {
		return nil
	}
	role, err := stripe.TeamMemberRole(ctx, teamID, userID)
	if err != nil {
		return err
	}
	if !role.IsAdmin() {
		return nil
	}

	// One reminder per team per seven days, even when Stripe delivers several
	// expired sessions at once.
	now := date.Now(ctx)
	claimed, err := db.Table("subscriptions").
		WhereEq("team_id", teamID).
		WhereEq("stripe_invoice_paid", false).
		WhereGroup(func(query *db.Query) *db.Query {
			return query.WhereNull("stripe_checkout_reminder_sent_at").
				OrWhereLt("stripe_checkout_reminder_sent_at", now.AddDate(0, 0, -7))
		}).
		Update(ctx, db.Values{"stripe_checkout_reminder_sent_at": now})
	if err != nil {
		return fmt.Errorf("claim the checkout reminder of team %d: %w", teamID, err)
	}
	if claimed == 0 {
		return nil
	}

	recoveryURL := data.AfterExpiration.Recovery.URL
	if recoveryURL == "" {
		recoveryURL = config.From(ctx).App.URL + "/subscription/new"
	}
	if _, err := queue.Dispatch(ctx, SubscriptionCheckoutReminder{UserID: userID, CheckoutURL: recoveryURL}); err != nil {
		return fmt.Errorf("dispatch the checkout reminder of team %d: %w", teamID, err)
	}

	slog.InfoContext(ctx, "Stripe subscription checkout reminder queued.",
		"team_id", teamID,
		"stripe_checkout_session_id", data.ID,
	)

	return nil
}

func h05InvoicePaid(ctx context.Context, billing *stripe.Billing, event stripe.H05Event) error {
	data, err := stripe.H05Object[stripe.H05Invoice](event)
	if err != nil {
		return err
	}
	if h05ExcludedPlan(billing.Settings.ExcludedPlans, data.PlanID()) {
		return nil
	}

	subscription, err := h05SubscriptionByCustomer(ctx, data.Customer)
	if err != nil {
		return err
	}
	if subscription == nil {
		return nil
	}

	if subscription.StripeSubscriptionID == nil {
		return h05DispatchVerify(ctx, subscription, 20*time.Second)
	}

	var remote stripe.Subscription
	err = billing.Client.Get(ctx, "/v1/subscriptions/"+url.PathEscape(*subscription.StripeSubscriptionID), nil, &remote)
	if err != nil {
		if dispatchErr := h05DispatchVerify(ctx, subscription, 20*time.Second); dispatchErr != nil {
			return dispatchErr
		}
		x02InternalNotification(ctx, "Failed to verify subscription status in invoice.paid: "+err.Error())

		return nil
	}

	switch remote.Status {
	case stripe.StatusActive:
		return h05UpdateSubscription(ctx, subscription, db.Values{
			"stripe_invoice_paid": true,
			"stripe_past_due":     false,
		})
	case stripe.StatusPastDue:
		return h05UpdateSubscription(ctx, subscription, db.Values{
			"stripe_invoice_paid": true,
			"stripe_past_due":     true,
		})
	case stripe.StatusCanceled, stripe.StatusIncompleteExpired, stripe.StatusUnpaid:
		x02InternalNotification(ctx, fmt.Sprintf("Invoice paid for %s subscription. Customer: %s, Amount: $%d", remote.Status, data.Customer, data.AmountPaid))
	default:
		return h05DispatchVerify(ctx, subscription, 20*time.Second)
	}

	return nil
}

func h05InvoicePaymentFailed(ctx context.Context, billing *stripe.Billing, event stripe.H05Event) error {
	data, err := stripe.H05Object[stripe.H05Invoice](event)
	if err != nil {
		return err
	}

	subscription, err := h05SubscriptionByCustomer(ctx, data.Customer)
	if err != nil {
		return err
	}
	if subscription == nil {
		return nil
	}

	team, err := h05FindTeam(ctx, subscription.TeamID)
	if err != nil {
		return err
	}
	if team == nil {
		return fmt.Errorf("No team found in Coolify for customer: %s", data.Customer)
	}

	// Verify the payment with Stripe before the failure notification.
	if data.PaymentIntent != "" {
		var intent stripe.PaymentIntent
		if err := billing.Client.Get(ctx, "/v1/payment_intents/"+url.PathEscape(data.PaymentIntent), nil, &intent); err == nil {
			switch intent.Status {
			case "processing", "succeeded", "requires_action", "requires_confirmation":
				return nil
			}

			if !subscription.StripeInvoicePaid && subscription.CreatedAt != nil && date.Now(ctx).Sub(*subscription.CreatedAt).Minutes() < 5 {
				if _, err := queue.Delay(60*time.Second).Dispatch(ctx, SubscriptionInvoiceFailed{TeamID: team.ID}); err != nil {
					return fmt.Errorf("dispatch the invoice failure of team %d: %w", team.ID, err)
				}

				return nil
			}
		}
	}

	if !subscription.StripeInvoicePaid {
		if _, err := queue.Dispatch(ctx, SubscriptionInvoiceFailed{TeamID: team.ID}); err != nil {
			return fmt.Errorf("dispatch the invoice failure of team %d: %w", team.ID, err)
		}
	}

	return nil
}

func h05PaymentIntentFailed(ctx context.Context, event stripe.H05Event) error {
	data, err := stripe.H05Object[stripe.PaymentIntent](event)
	if err != nil {
		return err
	}

	subscription, err := h05SubscriptionByCustomer(ctx, data.Customer)
	if err != nil || subscription == nil || subscription.StripeInvoicePaid {
		return err
	}

	return nil
}

func h05SubscriptionCreated(ctx context.Context, event stripe.H05Event) error {
	data, err := stripe.H05Object[stripe.Subscription](event)
	if err != nil {
		return err
	}

	customerID := data.Customer
	subscriptionID := data.ID
	teamRaw := data.Metadata["team_id"]
	userRaw := data.Metadata["user_id"]

	if teamRaw == "" || userRaw == "" {
		existing, err := h05SubscriptionByCustomer(ctx, customerID)
		if err != nil {
			return err
		}
		if existing != nil {
			return fmt.Errorf("Subscription already exists for customer: %s", customerID)
		}

		return errors.New("No team id or user id found")
	}

	teamID, err := strconv.ParseInt(teamRaw, 10, 64)
	if err != nil {
		return fmt.Errorf("parse the team id of Stripe subscription %s: %w", subscriptionID, err)
	}
	userID, err := strconv.ParseInt(userRaw, 10, 64)
	if err != nil {
		return fmt.Errorf("parse the user id of Stripe subscription %s: %w", subscriptionID, err)
	}

	team, err := h05FindTeam(ctx, teamID)
	if err != nil {
		return err
	}
	if team == nil {
		return fmt.Errorf("team %d not found", teamID)
	}
	role, err := stripe.TeamMemberRole(ctx, teamID, userID)
	if err != nil {
		return err
	}
	if !role.IsAdmin() {
		return fmt.Errorf("User %d is not an admin or owner of team %d, customerid: %s.", userID, teamID, customerID)
	}

	subscription, _, err := model.FirstOrCreate[models.Subscription](ctx,
		db.Values{"team_id": teamID},
		db.Values{
			"stripe_subscription_id": h05Nullable(subscriptionID),
			"stripe_customer_id":     h05Nullable(customerID),
			"stripe_invoice_paid":    false,
		})
	if err != nil {
		return fmt.Errorf("save the subscription of team %d: %w", teamID, err)
	}

	storedSubscriptionID := h05Deref(subscription.StripeSubscriptionID)
	storedCustomerID := h05Deref(subscription.StripeCustomerID)
	switch {
	case storedSubscriptionID == "" && storedCustomerID == customerID:
		return h05UpdateSubscription(ctx, &subscription, db.Values{"stripe_subscription_id": subscriptionID})
	case storedCustomerID != customerID:
		return fmt.Errorf("Stripe customer ID mismatch for team %d: stored %s, event %s.", teamID, storedCustomerID, customerID)
	}

	return nil
}

func h05SubscriptionUpdated(ctx context.Context, event stripe.H05Event) error {
	data, err := stripe.H05Object[stripe.Subscription](event)
	if err != nil {
		return err
	}

	teamRaw := data.Metadata["team_id"]
	customerID := data.Customer
	status := data.Status

	subscriptionID := data.ID
	planID := ""
	lookupKey := ""
	quantity := int64(2)
	if len(data.Items.Data) > 0 {
		item := data.Items.Data[0]
		if item.Subscription != "" {
			subscriptionID = item.Subscription
		}
		planID = item.Plan.ID
		lookupKey = item.Price.LookupKey
		if item.Quantity > 0 {
			quantity = item.Quantity
		}
	}
	if planID == "" && data.Plan != nil {
		planID = data.Plan.ID
	}

	billing := services.From(ctx).Billing
	if h05ExcludedPlan(billing.Settings.ExcludedPlans, planID) {
		return nil
	}

	subscription, err := h05SubscriptionByCustomer(ctx, customerID)
	if err != nil {
		return err
	}
	if subscription == nil {
		if status == stripe.StatusIncompleteExpired {
			return errors.New("Subscription incomplete expired")
		}
		if teamRaw == "" {
			return errors.New("No subscription and team id found")
		}
		teamID, err := strconv.ParseInt(teamRaw, 10, 64)
		if err != nil {
			return fmt.Errorf("parse the team id of Stripe subscription %s: %w", subscriptionID, err)
		}
		created, _, err := model.FirstOrCreate[models.Subscription](ctx,
			db.Values{"team_id": teamID},
			db.Values{
				"stripe_subscription_id": h05Nullable(subscriptionID),
				"stripe_customer_id":     h05Nullable(customerID),
				"stripe_invoice_paid":    false,
			})
		if err != nil {
			return fmt.Errorf("save the subscription of team %d: %w", teamID, err)
		}
		subscription = &created
	}

	if strings.Contains(lookupKey, "dynamic") {
		limit := max(stripe.MinServerLimit, min(quantity, stripe.MaxServerLimit))
		if _, err := db.Table("teams").WhereEq("id", subscription.TeamID).Update(ctx, db.Values{"custom_server_limit": int32(limit)}); err != nil {
			return fmt.Errorf("set the server limit of team %d: %w", subscription.TeamID, err)
		}
		// ServerLimitCheckJob is ported with the server checks (E-16).
		slog.InfoContext(ctx, "server limit updated from Stripe", "team_id", subscription.TeamID, "limit", limit)
	}

	if err := h05UpdateSubscription(ctx, subscription, db.Values{
		"stripe_feedback":             h05Nullable(data.CancellationDetail.Feedback),
		"stripe_comment":              h05Nullable(data.CancellationDetail.Comment),
		"stripe_plan_id":              h05Nullable(planID),
		"stripe_cancel_at_period_end": data.CancelAtPeriodEnd,
	}); err != nil {
		return err
	}

	if subscription.StripeSubscriptionID == nil && subscription.StripeInvoicePaid {
		if err := h05DispatchVerify(ctx, subscription, 0); err != nil {
			return err
		}
	}

	storedSubscriptionID := h05Deref(subscription.StripeSubscriptionID)
	switch status {
	case stripe.StatusPaused, stripe.StatusIncompleteExpired:
		if storedSubscriptionID == subscriptionID {
			if err := h05UpdateSubscription(ctx, subscription, db.Values{"stripe_invoice_paid": false}); err != nil {
				return err
			}
		}
	case stripe.StatusPastDue:
		if storedSubscriptionID == subscriptionID {
			if err := h05UpdateSubscription(ctx, subscription, db.Values{"stripe_past_due": true}); err != nil {
				return err
			}
		}
	case stripe.StatusUnpaid:
		if storedSubscriptionID == subscriptionID {
			if err := h05UpdateSubscription(ctx, subscription, db.Values{"stripe_invoice_paid": false}); err != nil {
				return err
			}
			team, err := h05FindTeam(ctx, subscription.TeamID)
			if err != nil {
				return err
			}
			if team == nil {
				return fmt.Errorf("No team found in Coolify for customer: %s", customerID)
			}
			if err := stripe.EndTeamSubscription(ctx, subscription); err != nil {
				return err
			}
		}
	case stripe.StatusActive:
		if storedSubscriptionID == subscriptionID {
			if err := h05UpdateSubscription(ctx, subscription, db.Values{
				"stripe_past_due":     false,
				"stripe_invoice_paid": true,
			}); err != nil {
				return err
			}
		}
	}

	return nil
}

func h05SubscriptionDeleted(ctx context.Context, event stripe.H05Event) error {
	data, err := stripe.H05Object[stripe.Subscription](event)
	if err != nil {
		return err
	}

	subscription, err := db.Table("subscriptions").
		WhereEq("stripe_customer_id", data.Customer).
		WhereEq("stripe_subscription_id", data.ID).
		OrderBy("id").
		First[models.Subscription](ctx)
	if err != nil {
		if !db.IsNotFound(err) {
			return fmt.Errorf("load subscription %s of Stripe customer %s: %w", data.ID, data.Customer, err)
		}

		return h05VerifyUnlinkedPaidSubscription(ctx, data.Customer)
	}

	team, err := h05FindTeam(ctx, subscription.TeamID)
	if err != nil {
		return err
	}
	if team == nil {
		return fmt.Errorf("No team found in Coolify for customer: %s", data.Customer)
	}

	return stripe.EndTeamSubscription(ctx, &subscription)
}

// h05VerifyUnlinkedPaidSubscription checks a paid row without a Stripe
// subscription id, which no webhook matches by id.
func h05VerifyUnlinkedPaidSubscription(ctx context.Context, customerID string) error {
	if customerID == "" {
		return nil
	}

	subscription, err := db.Table("subscriptions").
		WhereEq("stripe_customer_id", customerID).
		WhereNull("stripe_subscription_id").
		WhereEq("stripe_invoice_paid", true).
		OrderBy("id").
		First[models.Subscription](ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return nil
		}

		return fmt.Errorf("load the unlinked subscription of Stripe customer %s: %w", customerID, err)
	}

	return h05DispatchVerify(ctx, &subscription, 0)
}

func h05DispatchVerify(ctx context.Context, subscription *models.Subscription, delay time.Duration) error {
	job := VerifyStripeSubscriptionStatus{Subscription: *subscription}

	var err error
	if delay > 0 {
		_, err = queue.Delay(delay).Dispatch(ctx, job)
	} else {
		_, err = queue.Dispatch(ctx, job)
	}
	if err != nil {
		return fmt.Errorf("dispatch the verification of subscription %d: %w", subscription.ID, err)
	}

	return nil
}

func h05FindTeam(ctx context.Context, id int64) (*models.Team, error) {
	team, err := model.Find[models.Team](ctx, id)
	if err != nil {
		if db.IsNotFound(err) {
			return nil, nil
		}

		return nil, fmt.Errorf("load team %d: %w", id, err)
	}

	return &team, nil
}

func h05SubscriptionByCustomer(ctx context.Context, customerID string) (*models.Subscription, error) {
	query := db.Table("subscriptions")
	if customerID == "" {
		query = query.WhereNull("stripe_customer_id")
	} else {
		query = query.WhereEq("stripe_customer_id", customerID)
	}

	subscription, err := query.OrderBy("id").First[models.Subscription](ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return nil, nil
		}

		return nil, fmt.Errorf("load the subscription of Stripe customer %q: %w", customerID, err)
	}

	return &subscription, nil
}

func h05UpdateSubscription(ctx context.Context, subscription *models.Subscription, values db.Values) error {
	if err := model.Update(ctx, subscription, values); err != nil {
		return fmt.Errorf("update subscription %d: %w", subscription.ID, err)
	}

	return nil
}

// h05ExcludedPlan ports Str::contains of the excluded-plan setting: an empty
// plan id matches nothing.
func h05ExcludedPlan(excludedPlans, planID string) bool {
	if planID == "" {
		return false
	}

	return strings.Contains(excludedPlans, planID)
}

// h05ClientReference splits "<user id>:<team id>" the way Str::before and
// Str::after do: without a colon, both parts are the whole value.
func h05ClientReference(value string) (int64, int64, error) {
	userPart, teamPart, found := strings.Cut(value, ":")
	if !found {
		teamPart = value
	}

	userID, err := strconv.ParseInt(userPart, 10, 64)
	if err != nil {
		return 0, 0, fmt.Errorf("parse the user id of Stripe client reference %q: %w", value, err)
	}
	teamID, err := strconv.ParseInt(teamPart, 10, 64)
	if err != nil {
		return 0, 0, fmt.Errorf("parse the team id of Stripe client reference %q: %w", value, err)
	}

	return userID, teamID, nil
}

func h05Unique(values []string) []string {
	seen := make(map[string]bool, len(values))
	unique := make([]string, 0, len(values))
	for _, value := range values {
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		unique = append(unique, value)
	}

	return unique
}

func h05Nullable(value string) *string {
	if value == "" {
		return nil
	}

	return &value
}

func h05Deref(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}
