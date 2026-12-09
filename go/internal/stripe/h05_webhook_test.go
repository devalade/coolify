package stripe_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"testing"
	"time"

	"app/internal/stripe"
)

func TestH05VerifyWebhookSignatureAcceptsAnyMatchingV1Signature(t *testing.T) {
	payload := []byte(`{"id":"evt_h05","type":"customer.subscription.updated"}`)
	now := time.Unix(1_800_000_000, 0)
	header := fmt.Sprintf("t=%d,v1=%s,v1=%s", now.Unix(), h05MAC("old-secret", now, payload), h05MAC("whsec_h05", now, payload))

	if err := stripe.H05VerifyWebhookSignature(payload, header, "whsec_h05", now); err != nil {
		t.Fatalf("verify = %v", err)
	}
}

func TestH05VerifyWebhookSignatureRejectsABadTimestampOrSecret(t *testing.T) {
	payload := []byte(`{"id":"evt_h05"}`)
	now := time.Unix(1_800_000_000, 0)

	cases := map[string]struct {
		header string
		secret string
		at     time.Time
	}{
		"non-numeric timestamp": {header: "t=abc,v1=deadbeef", secret: "whsec_h05", at: now},
		"wrong secret":          {header: fmt.Sprintf("t=%d,v1=%s", now.Unix(), h05MAC("other", now, payload)), secret: "whsec_h05", at: now},
		"outside tolerance":     {header: fmt.Sprintf("t=%d,v1=%s", now.Unix(), h05MAC("whsec_h05", now, payload)), secret: "whsec_h05", at: now.Add(301 * time.Second)},
	}

	for name, c := range cases {
		if err := stripe.H05VerifyWebhookSignature(payload, c.header, c.secret, c.at); err == nil {
			t.Errorf("%s: the signature verified", name)
		}
	}
}

func h05MAC(secret string, at time.Time, payload []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	fmt.Fprintf(mac, "%d.%s", at.Unix(), payload)

	return hex.EncodeToString(mac.Sum(nil))
}
