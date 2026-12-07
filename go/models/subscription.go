package models

import (
	"context"
	"slices"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
)

// Subscription is a team's billing state. ended_at marks when the team
// stopped paying, which starts the data retention period; a past-due
// subscription is still in dunning, so it counts as paying.
type Subscription struct {
	ID                           int64      `json:"id"`
	TeamID                       int64      `json:"team_id"`
	CreatedAt                    *time.Time `json:"created_at"`
	UpdatedAt                    *time.Time `json:"updated_at"`
	StripeInvoicePaid            bool       `json:"stripe_invoice_paid" db:",default"`
	StripeSubscriptionID         *string    `json:"stripe_subscription_id"`
	StripeCustomerID             *string    `json:"stripe_customer_id"`
	StripeCancelAtPeriodEnd      bool       `json:"stripe_cancel_at_period_end" db:",default"`
	StripePlanID                 *string    `json:"stripe_plan_id"`
	StripeFeedback               *string    `json:"stripe_feedback"`
	StripeComment                *string    `json:"stripe_comment"`
	StripeTrialAlreadyEnded      bool       `json:"stripe_trial_already_ended" db:",default"`
	StripePastDue                bool       `json:"stripe_past_due" db:",default"`
	StripeRefundedAt             *time.Time `json:"stripe_refunded_at"`
	EndedAt                      *time.Time `json:"ended_at"`
	StripeCheckoutReminderSentAt *time.Time `json:"stripe_checkout_reminder_sent_at"`

	Team *Team `json:"team,omitzero" model:"belongs_to"`
}

// Creating opens the data retention period of a subscription that is not
// paying, like the PHP model's saving hook.
func (s *Subscription) Creating(ctx context.Context) error {
	if s.IsPaying() {
		s.EndedAt = nil
	} else if s.EndedAt == nil {
		now := date.Now(ctx)
		s.EndedAt = &now
	}

	return nil
}

// Updating keeps ended_at in step with the payment state that the update
// writes: cleared while the team pays, set when it stops paying.
func (s *Subscription) Updating(ctx context.Context, values db.Values) error {
	paying := valueOr(values, "stripe_invoice_paid", s.StripeInvoicePaid) ||
		valueOr(values, "stripe_past_due", s.StripePastDue)

	ended := s.EndedAt
	if value, ok := values["ended_at"]; ok {
		switch value := value.(type) {
		case nil:
			ended = nil
		case *time.Time:
			ended = value
		case time.Time:
			ended = &value
		}
	}

	switch {
	case paying:
		values["ended_at"] = nil
	case ended == nil:
		now := date.Now(ctx)
		values["ended_at"] = &now
	}

	return nil
}

// IsPaying reports whether the team pays: an invoice was paid, or the
// subscription is in dunning.
func (s *Subscription) IsPaying() bool {
	return s.StripeInvoicePaid || s.StripePastDue
}

// BillingInterval returns "yearly" when the stored plan is one of the yearly
// price ids of the subscription config, and "monthly" otherwise.
func (s *Subscription) BillingInterval(yearlyPriceIDs []string) string {
	if s.StripePlanID != nil && slices.Contains(yearlyPriceIDs, *s.StripePlanID) {
		return "yearly"
	}

	return "monthly"
}

// PlanType returns the name of the plan the team paid for, such as "dynamic".
// It returns "zero" when there is no paid plan, and the empty string when the
// subscription has a plan but no paid invoice, which the PHP accessor reports
// as null. planNamesByPriceID maps a configured Stripe price id to its plan
// name.
func (s *Subscription) PlanType(stripe bool, planNamesByPriceID map[string]string) string {
	if !stripe || s.StripePlanID == nil || *s.StripePlanID == "" {
		return "zero"
	}
	if !s.StripeInvoicePaid {
		return ""
	}
	if name, ok := planNamesByPriceID[*s.StripePlanID]; ok {
		return name
	}

	return "zero"
}

// valueOr returns the boolean column that values sets, or current when the
// update leaves it alone.
func valueOr(values db.Values, column string, current bool) bool {
	if value, ok := values[column].(bool); ok {
		return value
	}

	return current
}
