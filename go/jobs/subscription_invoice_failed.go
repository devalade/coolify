package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/mail"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/internal/stripe"
	"app/mails"
	"app/models"
	"app/services"
)

// SubscriptionInvoiceFailed emails a team's admins that the last invoice was
// not paid, after checking with Stripe that the payment really failed.
type SubscriptionInvoiceFailed struct {
	TeamID int64
}

func (SubscriptionInvoiceFailed) JobOptions() queue.Options {
	return queue.Options{Queue: "go-high", Tries: 3, Timeout: time.Minute}
}

func (j SubscriptionInvoiceFailed) Handle(ctx context.Context) error {
	billing := services.From(ctx).Billing

	subscription, err := stripe.TeamSubscription(ctx, j.TeamID)
	if err != nil {
		return err
	}

	if subscription != nil && subscription.StripeCustomerID != nil {
		paid, err := j.stillPaid(ctx, billing, subscription)
		if err != nil {
			x02InternalNotification(ctx, "SubscriptionInvoiceFailedJob failed to read Stripe: "+err.Error())
		}
		if paid {
			return nil
		}
	}

	portal, err := billing.CustomerPortalSession(ctx, j.TeamID, "")
	if err != nil {
		x02InternalNotification(ctx, "SubscriptionInvoiceFailedJob failed with: "+err.Error())

		return err
	}
	if portal == nil {
		return fmt.Errorf("team %d has no Stripe customer portal", j.TeamID)
	}

	emails, err := stripe.AdminEmails(ctx, j.TeamID)
	if err != nil {
		return err
	}

	var firstErr error
	for _, email := range emails {
		if err := mail.To(mail.Addr(email)).Send(ctx, mails.SubscriptionInvoiceFailed{StripeCustomerPortal: portal.URL}); err != nil && firstErr == nil {
			firstErr = err
		}
	}

	return firstErr
}

// stillPaid reports whether Stripe shows the subscription active, or an
// invoice of this subscription was paid within the last hour. An invoice of an
// older subscription of the same customer does not count.
func (j SubscriptionInvoiceFailed) stillPaid(ctx context.Context, billing *stripe.Billing, subscription *models.Subscription) (bool, error) {
	if subscription.StripeSubscriptionID != nil {
		var remote stripe.Subscription
		if err := billing.Client.Get(ctx, "/v1/subscriptions/"+url.PathEscape(*subscription.StripeSubscriptionID), nil, &remote); err != nil {
			return false, err
		}

		if remote.Status == stripe.StatusActive || remote.Status == stripe.StatusTrialing {
			if !subscription.StripeInvoicePaid {
				if err := x02StripeMarkPaid(ctx, subscription); err != nil {
					return false, err
				}
			}

			return true, nil
		}

		var invoices struct {
			Data []stripe.Invoice `json:"data"`
		}
		if err := billing.Client.Get(ctx, "/v1/invoices", url.Values{
			"customer":     {x02DerefString(subscription.StripeCustomerID)},
			"subscription": {*subscription.StripeSubscriptionID},
			"limit":        {"3"},
		}, &invoices); err != nil {
			return false, err
		}

		cutoff := date.Now(ctx).Add(-time.Hour).Unix()
		for _, invoice := range invoices.Data {
			if invoice.Paid && invoice.Created > cutoff {
				if err := x02StripeMarkPaid(ctx, subscription); err != nil {
					return false, err
				}

				return true, nil
			}
		}
	}

	return false, nil
}

func x02InternalNotification(ctx context.Context, message string) {
	slog.ErrorContext(ctx, "internal notification", "message", message)
}

func x02StripeMarkPaid(ctx context.Context, subscription *models.Subscription) error {
	return model.Update(ctx, subscription, db.Values{
		"stripe_invoice_paid": true,
		"stripe_past_due":     false,
	})
}
