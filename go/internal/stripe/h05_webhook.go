package stripe

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// This file holds the parts of the Stripe webhook that the billing code
// shares: the signed event envelope, the objects of the events the job reads,
// and the signature check of the Stripe SDK. The job that acts on an event is
// jobs.H05StripeProcess, because it dispatches the other billing jobs.

// H05TimestampTolerance is how far the timestamp of a signature header may be
// from now, the default of the Stripe SDK.
const H05TimestampTolerance = 300 * time.Second

// H05Event is a Stripe webhook event. It carries only the fields Coolify
// reads; Stripe sends many more, which json ignores.
type H05Event struct {
	ID   string       `json:"id"`
	Type string       `json:"type"`
	Data H05EventData `json:"data"`
}

// H05EventData holds the event's object as raw JSON, so each case can decode
// the shape it expects.
type H05EventData struct {
	Object json.RawMessage `json:"object"`
}

// H05CheckoutSession is the checkout session object of checkout.session.*.
type H05CheckoutSession struct {
	ID                string  `json:"id"`
	Mode              string  `json:"mode"`
	ClientReferenceID *string `json:"client_reference_id"`
	Customer          *string `json:"customer"`
	Subscription      *string `json:"subscription"`
	AfterExpiration   struct {
		Recovery struct {
			URL string `json:"url"`
		} `json:"recovery"`
	} `json:"after_expiration"`
}

// H05FraudWarning is the object of radar.early_fraud_warning.created.
type H05FraudWarning struct {
	ID            string `json:"id"`
	Charge        string `json:"charge"`
	PaymentIntent string `json:"payment_intent"`
}

// H05Invoice is the invoice object of invoice.*, with the plan of its first
// line, which the excluded-plan setting matches.
type H05Invoice struct {
	ID            string `json:"id"`
	Customer      string `json:"customer"`
	Subscription  string `json:"subscription"`
	PaymentIntent string `json:"payment_intent"`
	AmountPaid    int64  `json:"amount_paid"`
	Lines         struct {
		Data []struct {
			Plan Plan `json:"plan"`
		} `json:"data"`
	} `json:"lines"`
}

// PlanID returns the plan id of the invoice's first line, or "".
func (i H05Invoice) PlanID() string {
	if len(i.Lines.Data) == 0 {
		return ""
	}

	return i.Lines.Data[0].Plan.ID
}

// H05Object decodes the object of event into T. A missing object is the zero
// value, which the cases treat as the PHP code treats a null object.
func H05Object[T any](event H05Event) (T, error) {
	var object T
	if len(event.Data.Object) == 0 || string(event.Data.Object) == "null" {
		return object, nil
	}
	if err := json.Unmarshal(event.Data.Object, &object); err != nil {
		return object, fmt.Errorf("decode the object of Stripe event %s: %w", event.Type, err)
	}

	return object, nil
}

// H05SignatureError reports a Stripe signature header that does not verify.
type H05SignatureError struct {
	Reason string
}

func (e *H05SignatureError) Error() string { return e.Reason }

// H05VerifyWebhookSignature checks a Stripe-Signature header against the raw
// request body, the way Stripe\Webhook::constructEvent does: the header holds
// a timestamp and one or more HMAC-SHA256 signatures of "<timestamp>.<body>",
// and the timestamp must be within the tolerance of now.
func H05VerifyWebhookSignature(payload []byte, header, secret string, now time.Time) error {
	timestamp, signatures, ok := h05ParseSignatureHeader(header)
	if !ok {
		return &H05SignatureError{Reason: "Unable to extract timestamp and signatures from header"}
	}
	if len(signatures) == 0 {
		return &H05SignatureError{Reason: "No signatures found with expected scheme"}
	}

	signed := strconv.FormatInt(timestamp, 10) + "." + string(payload)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(signed))
	expected := hex.EncodeToString(mac.Sum(nil))

	found := false
	for _, signature := range signatures {
		if hmac.Equal([]byte(expected), []byte(signature)) {
			found = true

			break
		}
	}
	if !found {
		return &H05SignatureError{Reason: "No signatures found matching the expected signature for payload"}
	}

	drift := now.Sub(time.Unix(timestamp, 0))
	if drift < 0 {
		drift = -drift
	}
	if drift > H05TimestampTolerance {
		return &H05SignatureError{Reason: "Timestamp outside the tolerance zone"}
	}

	return nil
}

// h05ParseSignatureHeader reads the timestamp and every v1 signature of a
// Stripe-Signature header. ok is false when the header has no numeric
// timestamp.
func h05ParseSignatureHeader(header string) (int64, []string, bool) {
	var (
		timestamp  int64
		signatures []string
		found      bool
	)

	for item := range strings.SplitSeq(header, ",") {
		key, value, present := strings.Cut(item, "=")
		if !present {
			continue
		}
		switch strings.TrimSpace(key) {
		case "t":
			if found {
				continue
			}
			parsed, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
			if err != nil {
				return 0, nil, false
			}
			timestamp = parsed
			found = true
		case "v1":
			signatures = append(signatures, value)
		}
	}

	return timestamp, signatures, found
}
