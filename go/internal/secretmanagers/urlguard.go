package secretmanagers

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

// ErrURLNotAllowed reports an outbound URL that Coolify refuses to call. It
// mirrors App\Rules\SafeExternalUrl, which is App\Rules\SafeWebhookUrl with
// its default options.
var ErrURLNotAllowed = errors.New("the URL is not allowed")

// URLPolicy is the instance rule for an outbound URL: the trusted internal
// hosts and ranges an operator allowlisted, and whether loopback is allowed.
type URLPolicy struct {
	Allowlist      []string
	AllowLocalhost bool
}

// Resolver resolves a host to the addresses a connection could reach.
type Resolver func(ctx context.Context, host string) ([]netip.Addr, error)

// InstanceURLPolicy reads the allowlist of the instance settings row. A
// missing row leaves every target subject to the default rule.
func InstanceURLPolicy(ctx context.Context) URLPolicy {
	settings, err := models.InstanceSettingsFor(ctx)
	if err != nil || settings == nil {
		return URLPolicy{}
	}

	policy := URLPolicy{AllowLocalhost: settings.WebhookAllowLocalhost}
	if settings.WebhookAllowedInternalHosts == nil {
		return policy
	}
	for _, entry := range settings.WebhookAllowedInternalHosts.V {
		entry = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(entry)), ".")
		if entry != "" {
			policy.Allowlist = append(policy.Allowlist, entry)
		}
	}

	return policy
}

// SystemResolver is the resolver a request uses outside a test.
func SystemResolver(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

var (
	linkLocalIPv4 = netip.MustParsePrefix("169.254.0.0/16")
	linkLocalIPv6 = netip.MustParsePrefix("fe80::/10")
)

// specialPrefixes are addresses that are never a public destination, matching
// the special-use ranges of SafeWebhookUrl.
var specialPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("224.0.0.0/4"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("255.255.255.255/32"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("100::/64"),
	netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:2::/48"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
}

// Pin is the address a validated URL may connect to. Addressing the IP that
// the check saw keeps a DNS change after validation from sending the request
// somewhere else, as PHP's CURLOPT_RESOLVE pin does.
type Pin struct {
	Host      string
	Addresses []netip.Addr
}

// ValidateExternalURL checks a self-hosted secret manager URL before Coolify
// calls it: it blocks loopback, link-local (cloud metadata), private, and
// reserved targets unless the instance operator allowlisted the host or the
// address.
func ValidateExternalURL(ctx context.Context, rawURL string, policy URLPolicy, resolve Resolver) error {
	_, err := ResolveExternalURL(ctx, rawURL, policy, resolve)

	return err
}

// ResolveExternalURL validates rawURL and returns the addresses a request must
// use. An IP literal needs no pin; a hostname returns the addresses the check
// approved.
func ResolveExternalURL(ctx context.Context, rawURL string, policy URLPolicy, resolve Resolver) (Pin, error) {
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return Pin{}, fmt.Errorf("%w: it must be a valid URL", ErrURLNotAllowed)
	}

	switch strings.ToLower(parsed.Scheme) {
	case "http", "https":
	default:
		return Pin{}, fmt.Errorf("%w: it must use the http or https scheme", ErrURLNotAllowed)
	}

	host := strings.ToLower(parsed.Hostname())
	if host == "" {
		return Pin{}, fmt.Errorf("%w: it must contain a valid host", ErrURLNotAllowed)
	}
	if strings.HasSuffix(host, ".") {
		return Pin{}, fmt.Errorf("%w: its host must not end with a trailing dot", ErrURLNotAllowed)
	}

	if policy.blockedHostname(host) && !policy.allowedHostname(host) {
		return Pin{}, fmt.Errorf("%w: it points to a local or private address", ErrURLNotAllowed)
	}

	if addr, err := netip.ParseAddr(host); err == nil {
		if err := policy.checkAddr(addr, host); err != nil {
			return Pin{}, err
		}

		return Pin{Host: host}, nil
	}

	if resolve == nil {
		resolve = SystemResolver
	}
	addresses, err := resolve(ctx, host)
	if err != nil || len(addresses) == 0 {
		return Pin{}, fmt.Errorf("%w: its host could not be resolved", ErrURLNotAllowed)
	}

	for _, addr := range addresses {
		if err := policy.checkAddr(addr, host); err != nil {
			return Pin{}, err
		}
	}

	return Pin{Host: host, Addresses: addresses}, nil
}

func (p URLPolicy) checkAddr(addr netip.Addr, host string) error {
	addr = addr.Unmap()
	if isLinkLocalAddr(addr) {
		return fmt.Errorf("%w: it must not point to link-local addresses", ErrURLNotAllowed)
	}
	if p.allowsAddr(addr, host) {
		return nil
	}

	return fmt.Errorf("%w: it points to a local or private address", ErrURLNotAllowed)
}

// allowsAddr ports SafeWebhookUrl::isAllowedIp with private networks off.
func (p URLPolicy) allowsAddr(addr netip.Addr, host string) bool {
	if isLinkLocalAddr(addr) {
		return false
	}
	if isPublicAddr(addr) {
		return true
	}
	if addr.IsLoopback() {
		return p.AllowLocalhost && (p.allowedHostname(host) || p.allowedAddr(addr))
	}
	if addr.IsPrivate() {
		return p.allowedHostname(host) || p.allowedAddr(addr)
	}

	return p.allowedAddr(addr)
}

func isPublicAddr(addr netip.Addr) bool {
	if !addr.IsValid() || !addr.IsGlobalUnicast() || addr.IsPrivate() || addr.IsLoopback() ||
		addr.IsLinkLocalUnicast() || addr.IsUnspecified() || addr.IsMulticast() {
		return false
	}

	for _, prefix := range specialPrefixes {
		if prefix.Contains(addr) {
			return false
		}
	}

	return true
}

func isLinkLocalAddr(addr netip.Addr) bool {
	if addr.Is4() {
		return linkLocalIPv4.Contains(addr)
	}

	return linkLocalIPv6.Contains(addr)
}

// blockedHostname reports a name that never reaches a request, even when it
// resolves to a public address.
func (p URLPolicy) blockedHostname(host string) bool {
	if host == "localhost" {
		return true
	}

	return strings.HasSuffix(host, ".local") ||
		strings.HasSuffix(host, ".internal") ||
		strings.HasSuffix(host, ".cluster.local")
}

func (p URLPolicy) allowedHostname(host string) bool {
	for _, entry := range p.Allowlist {
		if !strings.Contains(entry, "/") && entry == host {
			return true
		}
	}

	return false
}

func (p URLPolicy) allowedAddr(addr netip.Addr) bool {
	addr = addr.Unmap()
	for _, entry := range p.Allowlist {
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
