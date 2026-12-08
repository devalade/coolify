package notifications

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strings"

	"app/models"
)

// ErrBlockedWebhookURL reports a webhook URL the instance refuses to post to.
var ErrBlockedWebhookURL = errors.New("the webhook URL is not allowed")

// n03BlockedPrefixes are the address ranges a webhook never reaches, even when
// the instance allowlists a hostname that resolves to them. They mirror the
// special-use ranges of App\Rules\SafeWebhookUrl.
var n03BlockedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("100::/64"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
}

// n03LookupHost resolves a webhook hostname. A test replaces it through
// SetWebhookLookupForTest so the suite never asks DNS.
var n03LookupHost = n03SystemLookup

// n03SystemLookup is the system resolver.
func n03SystemLookup(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

// n03CheckWebhookURL reports whether a notification job may post to rawURL. It
// blocks loopback, private, link-local, and reserved targets unless the
// instance operator allowlisted the hostname or address, as SafeWebhookUrl
// does before PHP sends the same message. The caller must resolve the host
// again for the request itself; this check does not pin the address.
func n03CheckWebhookURL(ctx context.Context, rawURL string) error {
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Host == "" {
		return fmt.Errorf("%w: it must be a valid URL", ErrBlockedWebhookURL)
	}

	switch strings.ToLower(parsed.Scheme) {
	case "http", "https":
	default:
		return fmt.Errorf("%w: it must use the http or https scheme", ErrBlockedWebhookURL)
	}

	host := strings.ToLower(parsed.Hostname())
	if host == "" {
		return fmt.Errorf("%w: it must contain a host", ErrBlockedWebhookURL)
	}
	if strings.HasSuffix(host, ".") {
		return fmt.Errorf("%w: its host must not end with a trailing dot", ErrBlockedWebhookURL)
	}

	settings := n03InstanceSettings(ctx)
	if n03AllowedHost(host, settings) {
		return nil
	}

	if host == "localhost" {
		if settings != nil && settings.WebhookAllowLocalhost {
			return nil
		}

		return fmt.Errorf("%w: it points to localhost", ErrBlockedWebhookURL)
	}

	if addr, err := netip.ParseAddr(host); err == nil {
		if n03AllowedAddr(addr, settings) || n03PublicAddr(addr) {
			return nil
		}

		return fmt.Errorf("%w: it points to %s", ErrBlockedWebhookURL, addr)
	}

	addresses, err := n03LookupHost(ctx, host)
	if err != nil || len(addresses) == 0 {
		return fmt.Errorf("%w: its host could not be resolved", ErrBlockedWebhookURL)
	}

	for _, addr := range addresses {
		addr = addr.Unmap()
		if n03AllowedAddr(addr, settings) || n03PublicAddr(addr) {
			continue
		}

		return fmt.Errorf("%w: it resolves to %s", ErrBlockedWebhookURL, addr)
	}

	return nil
}

// n03PublicAddr reports whether addr is routable on the public internet.
func n03PublicAddr(addr netip.Addr) bool {
	if !addr.IsValid() || !addr.IsGlobalUnicast() || addr.IsPrivate() {
		return false
	}

	for _, prefix := range n03BlockedPrefixes {
		if prefix.Contains(addr) {
			return false
		}
	}

	return true
}

// n03AllowedHost reports whether the instance allowlisted the hostname.
func n03AllowedHost(host string, settings *models.InstanceSettings) bool {
	for _, entry := range n03Allowlist(settings) {
		if strings.Contains(entry, "/") {
			continue
		}
		if _, err := netip.ParseAddr(entry); err == nil {
			// An address entry matches in n03AllowedAddr, not by name.
			continue
		}
		if entry == host {
			return true
		}
	}

	return false
}

// n03AllowedAddr reports whether the instance allowlisted the address or its
// range.
func n03AllowedAddr(addr netip.Addr, settings *models.InstanceSettings) bool {
	addr = addr.Unmap()
	for _, entry := range n03Allowlist(settings) {
		if strings.Contains(entry, "/") {
			if prefix, err := netip.ParsePrefix(entry); err == nil && prefix.Contains(addr) {
				return true
			}

			continue
		}

		if allowed, err := netip.ParseAddr(entry); err == nil && allowed.Unmap() == addr {
			return true
		}
	}

	return false
}

// n03Allowlist is the instance's trusted internal hosts and ranges.
func n03Allowlist(settings *models.InstanceSettings) []string {
	if settings == nil || settings.WebhookAllowedInternalHosts == nil {
		return nil
	}

	entries := make([]string, 0, len(settings.WebhookAllowedInternalHosts.V))
	for _, entry := range settings.WebhookAllowedInternalHosts.V {
		entry = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(entry)), ".")
		if entry != "" {
			entries = append(entries, entry)
		}
	}

	return entries
}

// n03InstanceSettings reads the instance row, which holds the webhook
// allowlist. A missing row leaves every target subject to the default rule.
func n03InstanceSettings(ctx context.Context) *models.InstanceSettings {
	settings, err := models.InstanceSettingsFor(ctx)
	if err != nil {
		return nil
	}

	return settings
}

// n03RedactURL names a webhook in a log without its secret path or token.
func n03RedactURL(rawURL string) string {
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "[invalid-url]"
	}

	return strings.ToLower(parsed.Scheme) + "://" + strings.ToLower(parsed.Host)
}
