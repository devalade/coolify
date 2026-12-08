package notifications

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"strings"

	transport "app/internal/mail"
	"app/models"
	"app/services"
)

// errSMTPHostNotAllowed reports a host that fails on every send: an invalid
// name, or one that points to a local or private address the instance does not
// allow. It matches App\Rules\SafeSmtpHost::HOST_NOT_ALLOWED.
var errSMTPHostNotAllowed = errors.New("the SMTP host is not allowed")

// errSMTPHostUnresolved reports a host that did not resolve. It can be a
// temporary DNS failure, so the send is retried.
var errSMTPHostUnresolved = errors.New("the SMTP host could not be resolved")

// n02LookupIP resolves a host. Tests replace it so they never query DNS.
var n02LookupIP = net.DefaultResolver.LookupIPAddr

// n02SMTPConnectAddress checks a team's SMTP host just before the connection
// and returns the address to connect to, so a DNS change after the settings
// were saved cannot point the connection at a blocked address. As in
// App\Rules\SafeSmtpHost, loopback and link-local addresses stay blocked, and
// a self-hosted instance may reach a private network.
func n02SMTPConnectAddress(ctx context.Context, host string) (string, error) {
	host = transport.NormalizeHost(host)
	if !n02ValidSMTPHost(host) {
		return "", fmt.Errorf("%w: it is not a valid hostname or IP address", errSMTPHostNotAllowed)
	}

	settings, err := models.InstanceSettingsFor(ctx)
	if err != nil {
		return "", fmt.Errorf("load the instance settings for the SMTP host check: %w", err)
	}

	policy := n02HostPolicy{
		allowPrivate:   !services.From(ctx).Billing.IsCloud(),
		allowLocalhost: settings.WebhookAllowLocalhost,
		allowlist:      n02AllowlistEntries(settings),
	}

	ip, err := netip.ParseAddr(host)
	if err == nil {
		if !policy.allows(ip, host) {
			return "", fmt.Errorf("%w: it points to a local or private address", errSMTPHostNotAllowed)
		}

		return host, nil
	}

	if policy.blockedName(host) && !policy.allowedName(host) {
		return "", fmt.Errorf("%w: it is an internal host name", errSMTPHostNotAllowed)
	}

	addresses, err := n02LookupIP(ctx, host)
	if err != nil || len(addresses) == 0 {
		return "", fmt.Errorf("%w: %s", errSMTPHostUnresolved, host)
	}

	firstIPv4 := ""
	for _, address := range addresses {
		ip, ok := netip.AddrFromSlice(address.IP)
		if !ok || !policy.allows(ip.Unmap(), host) {
			return "", fmt.Errorf("%w: %s resolves to a local or private address", errSMTPHostNotAllowed, host)
		}
		if firstIPv4 == "" && ip.Unmap().Is4() {
			firstIPv4 = ip.Unmap().String()
		}
	}
	if firstIPv4 != "" {
		return firstIPv4, nil
	}

	ip, _ = netip.AddrFromSlice(addresses[0].IP)

	return ip.Unmap().String(), nil
}

// n02HostPolicy is the subset of App\Rules\SafeWebhookUrl that an SMTP host
// check uses.
type n02HostPolicy struct {
	allowPrivate   bool
	allowLocalhost bool
	allowlist      []string
}

func (p n02HostPolicy) blockedName(host string) bool {
	if host == "localhost" {
		return true
	}
	if p.allowPrivate {
		return false
	}

	return strings.HasSuffix(host, ".local") ||
		strings.HasSuffix(host, ".internal") ||
		strings.HasSuffix(host, ".cluster.local")
}

func (p n02HostPolicy) allowedName(host string) bool {
	for _, entry := range p.allowlist {
		if !strings.Contains(entry, "/") && entry == host {
			return true
		}
	}

	return false
}

func (p n02HostPolicy) allows(ip netip.Addr, host string) bool {
	switch {
	case ip.IsLinkLocalUnicast(), ip.IsLinkLocalMulticast():
		return false
	case n02PublicIP(ip):
		return true
	case ip.IsLoopback():
		return p.allowLocalhost && (p.allowedName(host) || p.allowlistedIP(ip))
	case n02PrivateIP(ip):
		return p.allowPrivate || p.allowedName(host) || p.allowlistedIP(ip)
	case n02CGNATIP(ip):
		return p.allowPrivate
	default:
		return p.allowlistedIP(ip)
	}
}

func (p n02HostPolicy) allowlistedIP(ip netip.Addr) bool {
	for _, entry := range p.allowlist {
		prefix, err := netip.ParsePrefix(entry)
		if err == nil && prefix.Contains(ip) {
			return true
		}
	}

	return false
}

var n02PrivatePrefixes = []netip.Prefix{
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("fc00::/7"),
}

var n02SpecialPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("224.0.0.0/4"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("::1/128"),
	netip.MustParsePrefix("fe80::/10"),
	netip.MustParsePrefix("ff00::/8"),
}

func n02PrivateIP(ip netip.Addr) bool {
	return n02InPrefixes(ip, n02PrivatePrefixes)
}

var n02CGNATPrefix = netip.MustParsePrefix("100.64.0.0/10")

func n02CGNATIP(ip netip.Addr) bool {
	return n02CGNATPrefix.Contains(ip)
}

func n02SpecialIP(ip netip.Addr) bool {
	return n02InPrefixes(ip, n02SpecialPrefixes)
}

func n02PublicIP(ip netip.Addr) bool {
	return !n02PrivateIP(ip) && !n02SpecialIP(ip)
}

func n02InPrefixes(ip netip.Addr, prefixes []netip.Prefix) bool {
	for _, prefix := range prefixes {
		if prefix.Contains(ip) {
			return true
		}
	}

	return false
}

var n02HostLabel = regexp.MustCompile(`^[a-z0-9_](?:[a-z0-9_-]{0,61}[a-z0-9_])?$`)

func n02ValidSMTPHost(host string) bool {
	if _, err := netip.ParseAddr(host); err == nil {
		return true
	}
	if host == "" || len(host) > 253 {
		return false
	}

	for _, label := range strings.Split(host, ".") {
		if !n02HostLabel.MatchString(label) {
			return false
		}
	}

	return true
}

func n02AllowlistEntries(settings *models.InstanceSettings) []string {
	if settings.WebhookAllowedInternalHosts == nil {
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
