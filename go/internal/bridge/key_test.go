package bridge_test

import (
	"errors"
	"testing"
	"time"

	"app/internal/bridge"
)

func TestCanonicalMatchesThePHPFormat(t *testing.T) {
	// sha256("hello") is fixed, so the whole string can be pinned. PHP builds
	// it in App\Support\GoJobBridge::canonical.
	got := bridge.Canonical(1_700_000_000, []byte("hello"))
	want := "v1\n1700000000\n2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824"

	if got != want {
		t.Fatalf("Canonical = %q, want %q", got, want)
	}
}

func TestVerifyAcceptsItsOwnSignatureAndRejectsATamper(t *testing.T) {
	key := newKey(t)
	now := time.Unix(1_700_000_000, 0)
	body := []byte(`{"id":"abc"}`)
	signature := key.Sign(now.Unix(), body)

	if err := key.Verify(now.Unix(), body, signature, now, 0); err != nil {
		t.Fatalf("verify own signature: %v", err)
	}
	if err := key.Verify(now.Unix(), []byte(`{"id":"abd"}`), signature, now, 0); !errors.Is(err, bridge.ErrSignature) {
		t.Fatalf("verify a tampered body: %v, want ErrSignature", err)
	}
}

func TestVerifyRejectsAnOldTimestamp(t *testing.T) {
	key := newKey(t)
	signedAt := time.Unix(1_700_000_000, 0)
	body := []byte(`{"id":"abc"}`)

	err := key.Verify(signedAt.Unix(), body, key.Sign(signedAt.Unix(), body), signedAt.Add(time.Hour), 0)
	if !errors.Is(err, bridge.ErrClockSkew) {
		t.Fatalf("verify an hour later: %v, want ErrClockSkew", err)
	}
}

func TestVerifyRejectsAnotherKey(t *testing.T) {
	key := newKey(t)
	now := time.Unix(1_700_000_000, 0)
	body := []byte(`{"id":"abc"}`)
	signature := key.Sign(now.Unix(), body)

	other, err := bridge.NewKey("a-different-application-key")
	if err != nil {
		t.Fatalf("new other key: %v", err)
	}

	if err := other.Verify(now.Unix(), body, signature, now, 0); !errors.Is(err, bridge.ErrSignature) {
		t.Fatalf("verify with another key: %v, want ErrSignature", err)
	}
}

func TestNewKeyNeedsAnAppKey(t *testing.T) {
	if _, err := bridge.NewKey(""); err == nil {
		t.Fatal("NewKey(\"\") succeeded, want an error")
	}
	if _, err := bridge.NewKey("base64:not base64"); err == nil {
		t.Fatal("NewKey with invalid base64 succeeded, want an error")
	}
}
