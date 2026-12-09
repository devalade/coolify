// Package webhook receives the webhooks that the source integrations and the
// billing provider send.
package webhook

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"go.laravel.com/date"
	"go.laravel.com/queue"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/stripe"
	"app/jobs"
	"app/services"
)

// H05StripeEvents receives a Stripe event, verifies its signature, and
// dispatches it to the Stripe processor, as Webhook\Stripe::events does.
func H05StripeEvents(r *web.Request) *web.Response {
	billing := services.From(r).Billing
	if strings.TrimSpace(billing.Settings.APIKey) == "" || strings.TrimSpace(billing.Settings.WebhookSecret) == "" {
		audit.LogWebhookFailure(r, "stripe", "stripe_not_configured", nil)

		return web.Text("Invalid signature.").WithStatus(http.StatusBadRequest)
	}

	payload, err := io.ReadAll(r.Body)
	if err != nil {
		audit.LogWebhookFailure(r, "stripe", "invalid_payload", nil)

		return web.Text("Invalid webhook.").WithStatus(http.StatusBadRequest)
	}

	if err := stripe.H05VerifyWebhookSignature(payload, r.Header.Get("Stripe-Signature"), billing.Settings.WebhookSecret, date.Now(r)); err != nil {
		audit.LogWebhookFailure(r, "stripe", "invalid_signature", nil)

		return web.Text("Invalid signature.").WithStatus(http.StatusBadRequest)
	}

	var event stripe.H05Event
	if err := json.Unmarshal(payload, &event); err != nil {
		audit.LogWebhookFailure(r, "stripe", "invalid_payload", nil)

		return web.Text("Invalid webhook.").WithStatus(http.StatusBadRequest)
	}

	// On cloud, webhooks run on their own queue, so a burst of them cannot use
	// the workers of the other queues; self-hosted keeps them on the shared one.
	pending := queue.OnQueue("go-high")
	if billing.IsCloud() {
		pending = queue.OnQueue("go-webhooks")
	}
	if _, err := pending.Dispatch(r, jobs.H05StripeProcess{Event: event}); err != nil {
		audit.LogWebhookFailure(r, "stripe", "invalid_payload", nil)

		return web.Text("Invalid webhook.").WithStatus(http.StatusBadRequest)
	}

	return web.Text("Webhook received. Cool cool cool cool cool.")
}
