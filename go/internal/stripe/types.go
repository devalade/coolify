package stripe

// The object types below carry only the fields Coolify reads. Stripe sends
// many more; encoding/json ignores them.

// Customer is a Stripe customer.
type Customer struct {
	ID       string            `json:"id"`
	Email    string            `json:"email"`
	Metadata map[string]string `json:"metadata"`
}

// Subscription is a Stripe subscription.
type Subscription struct {
	ID                 string             `json:"id"`
	Status             string             `json:"status"`
	Customer           string             `json:"customer"`
	CancelAtPeriodEnd  bool               `json:"cancel_at_period_end"`
	StartDate          int64              `json:"start_date"`
	CurrentPeriodEnd   int64              `json:"current_period_end"`
	Metadata           map[string]string  `json:"metadata"`
	Items              SubscriptionItems  `json:"items"`
	Plan               *Plan              `json:"plan"`
	LatestInvoice      *Invoice           `json:"latest_invoice"`
	CancellationDetail CancellationDetail `json:"cancellation_details"`
}

// SubscriptionStatus values the billing code branches on.
const (
	StatusActive            = "active"
	StatusTrialing          = "trialing"
	StatusPastDue           = "past_due"
	StatusCanceled          = "canceled"
	StatusIncomplete        = "incomplete"
	StatusIncompleteExpired = "incomplete_expired"
	StatusPaused            = "paused"
	StatusUnpaid            = "unpaid"
)

// CancellationDetail is the feedback a customer leaves when cancelling.
type CancellationDetail struct {
	Feedback string `json:"feedback"`
	Comment  string `json:"comment"`
}

// SubscriptionItems is the item list of a subscription.
type SubscriptionItems struct {
	Data []SubscriptionItem `json:"data"`
}

// SubscriptionItem is one line of a subscription.
type SubscriptionItem struct {
	ID           string `json:"id"`
	Quantity     int64  `json:"quantity"`
	Subscription string `json:"subscription"`
	Price        Plan   `json:"price"`
	Plan         Plan   `json:"plan"`
}

// Plan is a Stripe plan or price.
type Plan struct {
	ID        string `json:"id"`
	Currency  string `json:"currency"`
	LookupKey string `json:"lookup_key"`
	Recurring struct {
		Interval string `json:"interval"`
	} `json:"recurring"`
}

// Invoice is a Stripe invoice.
type Invoice struct {
	ID              string           `json:"id"`
	Status          string           `json:"status"`
	AmountDue       int64            `json:"amount_due"`
	AmountPaid      int64            `json:"amount_paid"`
	Total           int64            `json:"total"`
	Subtotal        int64            `json:"subtotal"`
	Tax             int64            `json:"tax"`
	Paid            bool             `json:"paid"`
	Created         int64            `json:"created"`
	Customer        string           `json:"customer"`
	Subscription    string           `json:"subscription"`
	PaymentIntent   string           `json:"payment_intent"`
	Lines           InvoiceLines     `json:"lines"`
	TotalTaxAmounts []InvoiceTaxItem `json:"total_tax_amounts"`
}

// InvoiceLines is the line list of an invoice.
type InvoiceLines struct {
	Data []InvoiceLine `json:"data"`
}

// InvoiceLine is one invoice line.
type InvoiceLine struct {
	Amount    int64 `json:"amount"`
	Proration bool  `json:"proration"`
}

// InvoiceTaxItem is one tax amount of an invoice.
type InvoiceTaxItem struct {
	Amount  int64  `json:"amount"`
	TaxRate string `json:"tax_rate"`
}

// CheckoutSession is a Stripe Checkout session.
type CheckoutSession struct {
	ID                string `json:"id"`
	Mode              string `json:"mode"`
	Status            string `json:"status"`
	URL               string `json:"url"`
	Customer          string `json:"customer"`
	Subscription      string `json:"subscription"`
	ClientReferenceID string `json:"client_reference_id"`
	ExpiresAt         int64  `json:"expires_at"`
	AfterExpiration   struct {
		Recovery struct {
			URL string `json:"url"`
		} `json:"recovery"`
	} `json:"after_expiration"`
}

// LineItem is a Checkout session line item.
type LineItem struct {
	ID       string `json:"id"`
	Quantity int64  `json:"quantity"`
	Price    Plan   `json:"price"`
}

// PortalSession is a Stripe billing portal session.
type PortalSession struct {
	ID  string `json:"id"`
	URL string `json:"url"`
}

// Refund is a Stripe refund.
type Refund struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}

// PaymentIntent is a Stripe payment intent.
type PaymentIntent struct {
	ID       string `json:"id"`
	Status   string `json:"status"`
	Customer string `json:"customer"`
}

// TaxRate is a Stripe tax rate.
type TaxRate struct {
	ID           string  `json:"id"`
	DisplayName  string  `json:"display_name"`
	Jurisdiction string  `json:"jurisdiction"`
	Percentage   float64 `json:"percentage"`
}

// list is any Stripe list response.
type list[T any] struct {
	Data    []T  `json:"data"`
	HasMore bool `json:"has_more"`
}

// priceIDs is the yearly price id list of the configured plans.
func (b *Billing) yearlyPriceIDs() []string {
	if b.Settings.PriceIDYearly == "" {
		return nil
	}

	return []string{b.Settings.PriceIDYearly}
}

// planNamesByPriceID maps a configured price id to its plan name, the way the
// PHP accessor reads `stripe_price_id_<plan>_<interval>` config keys.
func (b *Billing) planNamesByPriceID() map[string]string {
	names := map[string]string{}
	if b.Settings.PriceIDMonthly != "" {
		names[b.Settings.PriceIDMonthly] = "dynamic"
	}
	if b.Settings.PriceIDYearly != "" {
		names[b.Settings.PriceIDYearly] = "dynamic"
	}

	return names
}
