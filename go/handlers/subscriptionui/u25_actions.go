package subscriptionui

import (
	"log/slog"
	"strconv"
	"strings"

	"go.laravel.com/inertia"
	"go.laravel.com/queue"
	"go.laravel.com/web"

	"app/handlers/profile"
	"app/internal/serverchecks"
	"app/internal/stripe"
	"app/jobs"
	"app/models"
)

// u25ErrorOr is the message of a failed billing action, or the fallback.
func u25ErrorOr(result stripe.Result, fallback string) string {
	if result.Error != "" {
		return result.Error
	}

	return fallback
}

// u25DispatchLimitCheck runs the server limit check of a team after its limit
// changed, as the PHP actions do.
func u25DispatchLimitCheck(r *web.Request, team models.Team) {
	if _, err := queue.Dispatch(r, jobs.ServerLimitCheck{Team: team}); err != nil {
		slog.ErrorContext(r, "The server limit check could not be queued", "team_id", team.ID, "error", err)
	}
}

// u25StatusResponse is the answer of the status check the pricing page makes
// when it opens.
type u25StatusResponse struct {
	// State is "none" (nothing to show), "unpaid", "cancelled", "active" or "error".
	State    string `json:"state"`
	Redirect string `json:"redirect,omitempty"`
	Error    string `json:"error,omitempty"`
}

// Status answers POST /subscription/status: it looks at Stripe for a team that
// is about to pay or lapsed (getStripeStatus), and sends a team whose plan is
// active to its plan page.
func Status(r *web.Request) *web.Response {
	page, failure := u25Load(r, false)
	if failure != nil {
		return failure
	}
	if denied := page.admin(); denied != nil {
		return denied
	}

	outcome, err := page.billing.RefreshStatus(r, *page.team)
	if err != nil {
		slog.ErrorContext(r, "Stripe API error", "team_id", page.team.ID, "error", err)

		return web.JSON(u25StatusResponse{State: "error", Error: "Could not retrieve subscription information. Please try again later."})
	}

	switch {
	case outcome.Active:
		if outcome.LimitChanged {
			u25DispatchLimitCheck(r, *page.team)
		}

		return web.JSON(u25StatusResponse{State: "active", Redirect: "/subscription"})
	case outcome.Unpaid:
		return web.JSON(u25StatusResponse{State: "unpaid"})
	case outcome.Cancelled:
		return web.JSON(u25StatusResponse{State: "cancelled"})
	}

	return web.JSON(u25StatusResponse{State: "none"})
}

// Portal answers POST /subscription/portal: the browser leaves for the Stripe
// billing portal of the team's customer.
func Portal(r *web.Request) *web.Response {
	page, failure := u25Load(r, false)
	if failure != nil {
		return failure
	}
	if denied := page.admin(); denied != nil {
		return denied
	}

	session, err := page.billing.CustomerPortalSession(r, page.team.ID, "")
	if err != nil {
		slog.ErrorContext(r, "Stripe billing portal error", "team_id", page.team.ID, "error", err)
		u25Toast(r, u25ToastError, "Could not open the billing portal. Please try again shortly.")

		return web.Back()
	}
	if session == nil || session.URL == "" {
		u25Toast(r, u25ToastError, "This team has no billing account yet.")

		return web.Back()
	}

	return inertia.Location(session.URL)
}

// u25CheckoutRequest names the plan to subscribe to.
type u25CheckoutRequest struct {
	Type string `json:"type"`
}

// Checkout answers POST /subscription/checkout: a Stripe Checkout session for
// the monthly or yearly plan, and the browser goes to it.
func Checkout(r *web.Request) *web.Response {
	page, failure := u25Load(r, false)
	if failure != nil {
		return failure
	}
	if denied := page.admin(); denied != nil {
		return denied
	}
	form, err := r.Bind[u25CheckoutRequest]()
	if err != nil {
		return web.Fail(err)
	}

	subscription, err := stripe.TeamSubscription(r, page.team.ID)
	if err != nil {
		return web.Fail(err)
	}
	if subscription != nil && subscription.StripeInvoicePaid {
		u25Toast(r, u25ToastError, "Team already has an active subscription.")

		return web.Back()
	}

	priceID := page.billing.Settings.PriceIDMonthly
	if form.Type == "dynamic-yearly" {
		priceID = page.billing.Settings.PriceIDYearly
	}
	if priceID == "" {
		u25Toast(r, u25ToastError, "Price ID not found! Please contact the administrator.")

		return web.Back()
	}

	session, err := page.billing.CreateCheckoutSession(r, *page.team, *page.user, priceID)
	if err != nil {
		if blocked, ok := stripe.IsCheckoutUnavailable(err); ok {
			u25Toast(r, u25ToastError, blocked.Message)
			if blocked.PortalURL != "" {
				inertia.Flash(r, "billingPortal", true)
			}

			return web.Back()
		}
		slog.ErrorContext(r, "Stripe checkout failed", "team_id", page.team.ID, "error", err)
		if stripe.IsAPIError(err) {
			u25Toast(r, u25ToastError, "Unable to confirm checkout with Stripe. Please try again shortly.")
		} else {
			u25Toast(r, u25ToastError, "Unable to start checkout. Please try again shortly.")
		}

		return web.Back()
	}

	return inertia.Location(session.URL)
}

// u25PreviewRequest asks for the price of a new server limit.
type u25PreviewRequest struct {
	TeamID   int64 `json:"teamId"`
	Quantity int64 `json:"quantity"`
}

// u25PreviewResponse is the price of a server limit change, in cents. The
// preview is null when Stripe could not compute one.
type u25PreviewResponse struct {
	Preview *u25Preview `json:"preview"`
	Error   string      `json:"error,omitempty"`
}

type u25Preview struct {
	DueNow            int64   `json:"dueNow"`
	RecurringSubtotal int64   `json:"recurringSubtotal"`
	RecurringTax      int64   `json:"recurringTax"`
	RecurringTotal    int64   `json:"recurringTotal"`
	UnitPrice         int64   `json:"unitPrice"`
	TaxDescription    *string `json:"taxDescription"`
	Quantity          int64   `json:"quantity"`
	Currency          string  `json:"currency"`
	BillingInterval   string  `json:"billingInterval"`
}

// Preview answers POST /subscription/preview (loadPricePreview): what a new
// server limit costs now and from the next billing cycle.
func Preview(r *web.Request) *web.Response {
	page, failure := u25Load(r, false)
	if failure != nil {
		return failure
	}
	form, err := r.Bind[u25PreviewRequest]()
	if err != nil {
		return web.Fail(err)
	}
	if denied := page.authorizeTeam(form.TeamID); denied != nil {
		return denied
	}
	if message := u25QuantityError(form.Quantity); message != "" {
		return web.JSON(u25PreviewResponse{Error: message})
	}

	result, err := page.billing.FetchPricePreview(r, *page.team, form.Quantity)
	if err != nil {
		return web.Fail(err)
	}
	if !result.Success || result.Preview == nil {
		return web.JSON(u25PreviewResponse{Error: u25ErrorOr(stripe.Result{Error: result.Error}, "Could not load price preview.")})
	}

	preview := result.Preview

	return web.JSON(u25PreviewResponse{Preview: &u25Preview{
		DueNow:            preview.DueNow,
		RecurringSubtotal: preview.RecurringSubtotal,
		RecurringTax:      preview.RecurringTax,
		RecurringTotal:    preview.RecurringTotal,
		UnitPrice:         preview.UnitPrice,
		TaxDescription:    preview.TaxDescription,
		Quantity:          preview.Quantity,
		Currency:          strings.ToUpper(preview.Currency),
		BillingInterval:   preview.BillingInterval,
	}})
}

func u25QuantityError(quantity int64) string {
	switch {
	case quantity < stripe.MinServerLimit:
		return "Minimum server limit is 2."
	case quantity > stripe.MaxServerLimit:
		return "Maximum server limit is 100."
	}

	return ""
}

// u25QuantityRequest is the new server limit.
type u25QuantityRequest struct {
	TeamID   int64 `json:"teamId"`
	Quantity int64 `json:"quantity"`
}

// UpdateQuantity answers POST /subscription/quantity: the paid server limit
// changes and Stripe charges the prorated amount. It asks for no password: it
// is a reversible adjustment.
func UpdateQuantity(r *web.Request) *web.Response {
	page, failure := u25Load(r, false)
	if failure != nil {
		return failure
	}
	form, err := r.Bind[u25QuantityRequest]()
	if err != nil {
		return web.Fail(err)
	}
	if denied := page.authorizeTeam(form.TeamID); denied != nil {
		return denied
	}

	if message := u25QuantityError(form.Quantity); message != "" {
		u25Toast(r, u25ToastError, message)

		return web.Back()
	}
	previous := int64(serverchecks.TeamServerLimit(false, page.team.ID, page.team.CustomServerLimit))
	if form.Quantity == previous {
		return web.Back()
	}

	result, err := page.billing.UpdateQuantity(r, *page.team, form.Quantity)
	if err != nil {
		return web.Fail(err)
	}
	if !result.Success {
		u25Toast(r, u25ToastError, u25ErrorOr(result, "Failed to update server limit."))

		return web.Back()
	}

	page.audit(r, "quantity_updated", map[string]any{
		"from_server_limit": previous,
		"to_server_limit":   form.Quantity,
	})
	u25DispatchLimitCheck(r, *page.team)
	u25Toast(r, u25ToastSuccess, "Server limit updated to "+strconv.FormatInt(form.Quantity, 10)+".")

	return web.Back()
}

// u25PasswordRequest is the body of the actions behind the password dialog.
type u25PasswordRequest struct {
	TeamID   int64  `json:"teamId"`
	Password string `json:"password"`
}

// CancelAtPeriodEnd answers POST /subscription/cancel.
func CancelAtPeriodEnd(r *web.Request) *web.Response {
	page, _, failure := u25LoadWithPassword(r)
	if failure != nil {
		return failure
	}

	result, err := page.billing.CancelAtPeriodEnd(r, *page.team)
	if err != nil {
		return web.Fail(err)
	}
	if !result.Success {
		u25Toast(r, u25ToastError, u25ContactMessage("cancellation"))

		return web.Back()
	}

	page.audit(r, "cancellation_scheduled", map[string]any{"cancel_at_period_end": true})
	u25Toast(r, u25ToastSuccess, "Subscription will be cancelled at the end of the billing period.")

	return web.Back()
}

// Resume answers POST /subscription/resume.
func Resume(r *web.Request) *web.Response {
	page, failure := u25Load(r, false)
	if failure != nil {
		return failure
	}
	form, err := r.Bind[u25TeamRequest]()
	if err != nil {
		return web.Fail(err)
	}
	if denied := page.authorizeTeam(form.TeamID); denied != nil {
		return denied
	}

	result, err := page.billing.ResumeSubscription(r, *page.team)
	if err != nil {
		return web.Fail(err)
	}
	if !result.Success {
		u25Toast(r, u25ToastError, u25ContactMessage("resuming the subscription"))

		return web.Back()
	}

	page.audit(r, "resumed", nil)
	u25Toast(r, u25ToastSuccess, "Subscription resumed successfully.")

	return web.Back()
}

// Refund answers POST /subscription/refund: the latest payment is refunded and
// the subscription ends.
func Refund(r *web.Request) *web.Response {
	page, _, failure := u25LoadWithPassword(r)
	if failure != nil {
		return failure
	}

	result, err := page.billing.Refund(r, *page.team)
	if err != nil {
		return web.Fail(err)
	}
	if !result.Success {
		u25Toast(r, u25ToastError, u25ContactMessage("refund"))

		return web.Back()
	}

	page.audit(r, "refunded", nil)
	u25Toast(r, u25ToastSuccess, "Subscription refunded successfully.")

	return web.RedirectRoute("subscription.index")
}

// u25CancelNowRequest is the cancel-immediately dialog. Deleting the account
// together with the cancellation is not offered yet.
type u25CancelNowRequest struct {
	TeamID        int64  `json:"teamId"`
	Password      string `json:"password"`
	RefundLatest  bool   `json:"refundLatestPayment"`
	DeleteAccount bool   `json:"deleteAccount"`
}

// CancelNow answers POST /subscription/cancel-now.
func CancelNow(r *web.Request) *web.Response {
	page, failure := u25Load(r, false)
	if failure != nil {
		return failure
	}
	form, err := r.Bind[u25CancelNowRequest]()
	if err != nil {
		return web.Fail(err)
	}
	if denied := page.authorizeTeam(form.TeamID); denied != nil {
		return denied
	}
	if wrong := profile.U25CheckPassword(r, page.user, form.Password); wrong != nil {
		return wrong
	}
	if form.DeleteAccount {
		return web.Invalid("deleteAccount", "Deleting the account together with the cancellation is not available yet. Cancel first, then delete the account from your profile.")
	}

	var result stripe.Result
	if form.RefundLatest {
		result, err = page.billing.Refund(r, *page.team)
	} else {
		result, err = page.billing.CancelNow(r, *page.team)
	}
	if err != nil {
		return web.Fail(err)
	}
	if !result.Success {
		what := "cancellation"
		if form.RefundLatest {
			what = "refund"
		}
		u25Toast(r, u25ToastError, u25ContactMessage(what))

		return web.Back()
	}

	if form.RefundLatest {
		page.audit(r, "refunded", nil)
		u25Toast(r, u25ToastSuccess, "Subscription refunded and cancelled successfully.")
	} else {
		page.audit(r, "cancelled", map[string]any{"cancel_at_period_end": false})
		u25Toast(r, u25ToastSuccess, "Subscription cancelled successfully.")
	}

	return web.RedirectRoute("subscription.index")
}

// u25LoadWithPassword loads the page, checks the team of the form and the
// account password.
func u25LoadWithPassword(r *web.Request) (*u25Page, u25PasswordRequest, *web.Response) {
	page, failure := u25Load(r, false)
	if failure != nil {
		return nil, u25PasswordRequest{}, failure
	}
	form, err := r.Bind[u25PasswordRequest]()
	if err != nil {
		return nil, form, web.Fail(err)
	}
	if denied := page.authorizeTeam(form.TeamID); denied != nil {
		return nil, form, denied
	}
	if wrong := profile.U25CheckPassword(r, page.user, form.Password); wrong != nil {
		return nil, form, wrong
	}

	return page, form, nil
}
