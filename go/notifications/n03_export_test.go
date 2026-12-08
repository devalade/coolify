package notifications

import (
	"context"
	"net/netip"
)

// SetWebhookLookupForTest replaces the DNS lookup the webhook safety check
// uses, so a test never asks DNS, as SafeWebhookUrl::resolveHostsUsing does in
// PHP. Pass nil to restore the system resolver. It exists only in the test
// binary.
func SetWebhookLookupForTest(lookup func(ctx context.Context, host string) ([]netip.Addr, error)) {
	if lookup == nil {
		lookup = n03SystemLookup
	}

	n03LookupHost = lookup
}
