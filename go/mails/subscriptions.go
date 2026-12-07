// Package mails holds the application's mailables.
package mails

import "go.laravel.com/mail"

// SubscriptionCheckoutReminder asks a user to finish a subscription checkout.
type SubscriptionCheckoutReminder struct {
	CheckoutURL string
}

func (m SubscriptionCheckoutReminder) Build() mail.Message {
	return mail.Message{
		Subject: "Coolify: Finish subscribing to Coolify Cloud",
		View:    "mails.subscription-checkout-reminder",
		Data:    m,
	}
}

// SubscriptionInvoiceFailed tells a team's admins that the last invoice was
// not paid.
type SubscriptionInvoiceFailed struct {
	StripeCustomerPortal string
}

func (m SubscriptionInvoiceFailed) Build() mail.Message {
	return mail.Message{
		Subject: "Your last payment was failed for Coolify Cloud.",
		View:    "mails.subscription-invoice-failed",
		Data:    m,
	}
}
