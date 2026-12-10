// Package stripe ports Coolify's Stripe billing: the billing actions, the
// subscription helpers, and the state changes the subscription jobs apply.
//
// Cloud only. A self-hosted instance leaves Settings.Provider empty and every
// entry point reports that billing does not apply.
package stripe

import (
	"context"
	"fmt"
	"net/url"

	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

// ServerMorphClass is the morph class the PHP application stores for a Server.
const ServerMorphClass = `App\Models\Server`

// UnreachableNotification is the notification key the PHP application records
// when a team stops paying and its servers become unusable.
const UnreachableNotification = `App\Notifications\Server\Unreachable`

// Settings is the billing configuration of config/subscription.php.
type Settings struct {
	Provider       string
	APIKey         string
	WebhookSecret  string
	ExcludedPlans  string
	PriceIDMonthly string
	PriceIDYearly  string
	SelfHosted     bool
}

// Billing is the application's Stripe client and billing settings.
type Billing struct {
	Settings Settings
	Client   *Client
}

// NewBilling builds the billing client. An empty API key makes each call fail
// with an error instead of reaching Stripe, so startup never fails on a fresh
// clone.
func NewBilling(settings Settings) *Billing {
	return &Billing{Settings: settings, Client: NewClient(settings.APIKey)}
}

// Provider returns the configured subscription provider.
func (b *Billing) Provider() string { return b.Settings.Provider }

// IsCloud reports whether this instance sells subscriptions. isCloud() in PHP
// is the inverse of the self-hosted constant.
func (b *Billing) IsCloud() bool { return !b.Settings.SelfHosted }

// IsStripe reports whether the provider is Stripe.
func (b *Billing) IsStripe() bool { return b.Settings.Provider == "stripe" }

// TeamSubscription returns the team's hasOne Subscription row.
func TeamSubscription(ctx context.Context, teamID int64) (*models.Subscription, error) {
	subscription, err := db.Table("subscriptions").
		WhereEq("team_id", teamID).
		OrderBy("id").
		First[models.Subscription](ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return nil, nil
		}

		return nil, fmt.Errorf("load the subscription of team %d: %w", teamID, err)
	}

	return &subscription, nil
}

// IsSubscriptionActive ports isSubscriptionActive: the root team always passes,
// and any other team needs a paid Stripe invoice.
func (b *Billing) IsSubscriptionActive(ctx context.Context, teamID int64) (bool, error) {
	if !b.IsCloud() {
		return false, nil
	}
	if teamID == models.RootTeamID {
		return true, nil
	}

	subscription, err := TeamSubscription(ctx, teamID)
	if err != nil || subscription == nil {
		return false, err
	}
	if b.IsStripe() {
		return subscription.StripeInvoicePaid, nil
	}

	return false, nil
}

// IsSubscriptionOnGracePeriod ports isSubscriptionOnGracePeriod.
func (b *Billing) IsSubscriptionOnGracePeriod(ctx context.Context, teamID int64) (bool, error) {
	subscription, err := TeamSubscription(ctx, teamID)
	if err != nil || subscription == nil {
		return false, err
	}
	if b.IsStripe() {
		return subscription.StripeCancelAtPeriodEnd, nil
	}

	return false, nil
}

// CustomerPortalSession opens the Stripe billing portal of a team's customer.
// It returns nil when the team has no Stripe customer. An empty returnURL
// points back to the subscription page.
func (b *Billing) CustomerPortalSession(ctx context.Context, teamID int64, returnURL string) (*PortalSession, error) {
	subscription, err := TeamSubscription(ctx, teamID)
	if err != nil || subscription == nil || subscription.StripeCustomerID == nil || *subscription.StripeCustomerID == "" {
		return nil, err
	}
	if returnURL == "" {
		returnURL = config.From(ctx).App.URL + "/subscription"
	}

	var session PortalSession
	err = b.Client.Post(ctx, "/v1/billing_portal/sessions", url.Values{
		"customer":   {*subscription.StripeCustomerID},
		"return_url": {returnURL},
	}, "", &session)
	if err != nil {
		return nil, fmt.Errorf("open the billing portal of customer %s: %w", *subscription.StripeCustomerID, err)
	}

	return &session, nil
}

// TeamMemberRole returns a user's role in a team, or "" when the user is not a
// member.
func TeamMemberRole(ctx context.Context, teamID, userID int64) (models.Role, error) {
	role, err := db.Table("team_user").
		WhereEq("team_id", teamID).
		WhereEq("user_id", userID).
		Value[string](ctx, "role")
	if err != nil {
		if db.IsNotFound(err) {
			return "", nil
		}

		return "", fmt.Errorf("load the role of user %d in team %d: %w", userID, teamID, err)
	}

	return models.Role(role), nil
}

// AdminEmails returns the email addresses of a team's admins and owners.
func AdminEmails(ctx context.Context, teamID int64) ([]string, error) {
	ids, err := db.Table("team_user").
		WhereEq("team_id", teamID).
		WhereIn("role", []string{string(models.RoleAdmin), string(models.RoleOwner)}).
		Pluck[int64](ctx, "user_id")
	if err != nil {
		return nil, fmt.Errorf("load the admins of team %d: %w", teamID, err)
	}
	if len(ids) == 0 {
		return nil, nil
	}

	emails, err := db.Table("users").WhereIn("id", ids).OrderBy("id").Pluck[string](ctx, "email")
	if err != nil {
		return nil, fmt.Errorf("load the admin emails of team %d: %w", teamID, err)
	}

	return emails, nil
}

// EndTeamSubscription ports Team::subscriptionEnded: it ends the subscription
// row, and when the team has no other paying subscription, marks its servers
// unusable and records the unreachable notification throttle.
func EndTeamSubscription(ctx context.Context, subscription *models.Subscription) error {
	if subscription == nil {
		return nil
	}

	if err := model.Update(ctx, subscription, db.Values{
		"stripe_subscription_id":      nil,
		"stripe_cancel_at_period_end": false,
		"stripe_invoice_paid":         false,
		"stripe_trial_already_ended":  false,
		"stripe_past_due":             false,
	}); err != nil && !db.IsNotFound(err) {
		return fmt.Errorf("end subscription %d: %w", subscription.ID, err)
	}

	others, err := db.Table("subscriptions").
		WhereEq("team_id", subscription.TeamID).
		Get[models.Subscription](ctx)
	if err != nil {
		return fmt.Errorf("load the subscriptions of team %d: %w", subscription.TeamID, err)
	}
	for _, other := range others {
		if other.IsPaying() {
			return nil
		}
	}

	servers, err := db.Table("servers").WhereEq("team_id", subscription.TeamID).Get[models.Server](ctx)
	if err != nil {
		return fmt.Errorf("load the servers of team %d: %w", subscription.TeamID, err)
	}
	for i := range servers {
		server := servers[i]
		if _, err := db.Table("server_settings").WhereEq("server_id", server.ID).Update(ctx, db.Values{
			"is_usable":    false,
			"is_reachable": false,
		}); err != nil {
			return fmt.Errorf("mark server %d unreachable: %w", server.ID, err)
		}
		if err := models.F14Update(ctx, &server, db.Values{"unreachable_count": 3}); err != nil && !db.IsNotFound(err) {
			return fmt.Errorf("set the unreachable count of server %d: %w", server.ID, err)
		}
		if err := models.RecordNotificationSent(ctx, ServerMorphClass, server.ID, UnreachableNotification); err != nil {
			return err
		}
	}

	return nil
}

// CheckoutError is a checkout that cannot start, with the optional billing
// portal URL that lets the customer fix it.
type CheckoutError struct {
	Message   string
	PortalURL string
}

func (e *CheckoutError) Error() string { return e.Message }

// AllowedPathsForUnsubscribedAccounts lists the pages a team without a paid
// plan may still open. Account basics stay available.
func AllowedPathsForUnsubscribedAccounts() []string {
	paths := []string{
		"subscription/new",
		"login",
		"logout",
		"force-password-reset",
		"two-factor-challenge",
		"livewire/update",
		"admin",
		"profile",
		"profile/appearance",
		"profile/passkeys/confirm",
		"user/confirm-password",
		"user/passkeys",
		"user/passkeys/options",
		"passkeys/confirm",
		"passkeys/confirm/options",
	}

	return append(paths, AllowedPathsForTwoFactorSetup()...)
}

// AllowedPathsForBoardingAccounts adds onboarding.
func AllowedPathsForBoardingAccounts() []string {
	return append(AllowedPathsForUnsubscribedAccounts(), "onboarding", "livewire/update")
}

// AllowedPathsForInvalidAccounts lists the pages an account that must verify or
// reset its password may open.
func AllowedPathsForInvalidAccounts() []string {
	paths := []string{
		"logout",
		"verify",
		"force-password-reset",
		"two-factor-challenge",
		"livewire/update",
	}

	return append(paths, AllowedPathsForTwoFactorSetup()...)
}

// AllowedPathsForTwoFactorSetup lists the pages a user needs to configure 2FA.
func AllowedPathsForTwoFactorSetup() []string {
	return []string{
		"two-factor-required",
		"two-factor-required/switch-team",
		"two-factor-challenge",
		"logout",
		"user/confirm-password",
		"user/confirmed-password-status",
		"passkeys/confirm",
		"passkeys/confirm/options",
		"user/two-factor-authentication",
		"user/confirmed-two-factor-authentication",
		"user/two-factor-qr-code",
		"user/two-factor-secret-key",
		"user/two-factor-recovery-codes",
	}
}

// BillingInterval returns "yearly" for a yearly plan and "monthly" otherwise.
func (b *Billing) BillingInterval(subscription models.Subscription) string {
	return subscription.BillingInterval(b.yearlyPriceIDs())
}

// PlanType returns the paid plan name of a subscription, such as "dynamic",
// or "zero" when there is no paid plan.
func (b *Billing) PlanType(subscription models.Subscription) string {
	return subscription.PlanType(b.IsStripe(), b.planNamesByPriceID())
}
