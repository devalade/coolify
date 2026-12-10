// Package netpolicy decides which network addresses the server may connect to
// for a URL a user configured, as App\Rules\SafeWebhookUrl does in PHP: public
// addresses, plus the private and loopback targets the instance allows. It
// checks every resolved address and dials only an address that passed, so a DNS
// answer that changes after a check cannot reach a blocked target.
package netpolicy

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"strings"
	"time"

	"app/models"
)

var (
	// ErrPrivate reports a host that is, or resolves to, a loopback, private,
	// or reserved address the instance does not allow.
	ErrPrivate = errors.New("points to a local or private address that is not allowed")
	// ErrLinkLocal reports a link-local address, the cloud metadata range. It
	// is never allowed.
	ErrLinkLocal = errors.New("must not point to link-local addresses")
	// ErrUnresolved reports a host with no address.
	ErrUnresolved = errors.New("host could not be resolved")
)

// Policy is the rule one check applies. The zero value allows public addresses
// only.
type Policy struct {
	// AllowPrivate allows private networks (RFC 1918, unique local, CGNAT) and
	// internal host name suffixes: a self-hosted instance. Coolify Cloud blocks
	// them.
	AllowPrivate bool
	// AllowLocalhost allows loopback targets that the Allowlist names.
	AllowLocalhost bool
	// Allowlist holds the host names, addresses, and CIDR ranges the instance
	// operator trusts, lower case without a trailing dot.
	Allowlist []string
}

// Load builds the policy of the instance: private networks are allowed unless
// the instance is Coolify Cloud (SELF_HOSTED=false), and the operator's
// loopback switch and allowlist come from the instance settings. A context that
// cannot read the settings gets no loopback and an empty allowlist.
func Load(ctx context.Context) Policy {
	policy := Policy{AllowPrivate: !isCloud()}

	settings := instanceSettings(ctx)
	if settings == nil {
		return policy
	}

	policy.AllowLocalhost = settings.WebhookAllowLocalhost
	if settings.WebhookAllowedInternalHosts != nil {
		for _, entry := range settings.WebhookAllowedInternalHosts.V {
			entry = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(entry)), ".")
			if entry != "" {
				policy.Allowlist = append(policy.Allowlist, entry)
			}
		}
	}

	return policy
}

func isCloud() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("SELF_HOSTED"))) {
	case "false", "0":
		return true
	}

	return false
}

// instanceSettings reads the settings row. The database panics on a context
// without an application scope, such as context.Background in a unit test; that
// context has no settings, so the default policy applies.
func instanceSettings(ctx context.Context) (settings *models.InstanceSettings) {
	defer func() {
		if recover() != nil {
			settings = nil
		}
	}()

	settings, err := models.InstanceSettingsFor(ctx)
	if err != nil {
		return nil
	}

	return settings
}

// Lookup resolves a host name to its addresses.
type Lookup func(ctx context.Context, host string) ([]netip.Addr, error)

func systemLookup(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

// NormalizeHost lower-cases a host and strips the brackets of an IPv6 literal.
func NormalizeHost(host string) string {
	host = strings.ToLower(host)
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}

	return host
}

// BlockedHostname reports a host name that names its own network. A name on the
// allowlist is still allowed, and its addresses are still checked.
func (p Policy) BlockedHostname(host string) bool {
	if host == "localhost" {
		return true
	}
	if p.AllowPrivate {
		return false
	}

	return strings.HasSuffix(host, ".local") ||
		strings.HasSuffix(host, ".internal") ||
		strings.HasSuffix(host, ".cluster.local")
}

// AllowedHostname reports whether the allowlist names host.
func (p Policy) AllowedHostname(host string) bool {
	for _, entry := range p.Allowlist {
		if !strings.Contains(entry, "/") && entry == host {
			return true
		}
	}

	return false
}

func (p Policy) allowlistedAddr(addr netip.Addr) bool {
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

// Check reports why a connection to addr, reached through host, is refused. It
// returns nil when the address is allowed.
func (p Policy) Check(addr netip.Addr, host string) error {
	addr = addr.Unmap()
	if linkLocal(addr) {
		return ErrLinkLocal
	}

	// A NAT64 or 6to4 address carries an IPv4 address that a gateway connects
	// to, so the address it carries must pass as well.
	embedded, hasEmbedded := embeddedIPv4(addr)
	if hasEmbedded && linkLocal(embedded) {
		return ErrLinkLocal
	}
	if !p.allows(addr, host) || hasEmbedded && !p.allows(embedded, host) {
		return ErrPrivate
	}

	return nil
}

// allows is SafeWebhookUrl::isAllowedIp.
func (p Policy) allows(addr netip.Addr, host string) bool {
	switch {
	case linkLocal(addr):
		return false
	case public(addr):
		return true
	case addr.IsLoopback():
		return p.AllowLocalhost && (p.AllowedHostname(host) || p.allowlistedAddr(addr))
	case addr.IsPrivate():
		return p.AllowPrivate || p.AllowedHostname(host) || p.allowlistedAddr(addr)
	case p.AllowPrivate && cgnat.Contains(addr):
		return true
	}

	return p.allowlistedAddr(addr)
}

// Resolve checks host and returns the addresses a connection may use: the
// address itself for an IP literal, otherwise every answer of lookup. One
// refused address refuses the host. A nil lookup asks the system resolver.
func (p Policy) Resolve(ctx context.Context, host string, lookup Lookup) ([]netip.Addr, error) {
	host = strings.TrimSuffix(NormalizeHost(host), ".")
	if host == "" {
		return nil, ErrUnresolved
	}
	if p.BlockedHostname(host) && !p.AllowedHostname(host) {
		return nil, ErrPrivate
	}

	if addr, err := netip.ParseAddr(host); err == nil {
		if err := p.Check(addr, host); err != nil {
			return nil, err
		}

		return []netip.Addr{addr.Unmap()}, nil
	}

	if lookup == nil {
		lookup = systemLookup
	}
	addresses, err := lookup(ctx, host)
	if err != nil || len(addresses) == 0 {
		return nil, ErrUnresolved
	}

	checked := make([]netip.Addr, 0, len(addresses))
	for _, addr := range addresses {
		if err := p.Check(addr, host); err != nil {
			return nil, err
		}
		checked = append(checked, addr.Unmap())
	}

	return checked, nil
}

// DialContext returns a net.Dialer.DialContext replacement that checks the
// target at every connection. It loads the policy from the request context,
// resolves the host, and dials only an address that passed, IPv4 first, so the
// connection cannot reach an address the check did not see. A nil lookup asks
// the system resolver.
func DialContext(dialer *net.Dialer, lookup Lookup) func(ctx context.Context, network, address string) (net.Conn, error) {
	if dialer == nil {
		dialer = &net.Dialer{Timeout: 10 * time.Second}
	}

	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, fmt.Errorf("split the address %q: %w", address, err)
		}

		addresses, err := Load(ctx).Resolve(ctx, host, lookup)
		if err != nil {
			return nil, fmt.Errorf("refused a connection to %s: %w", host, err)
		}

		var lastErr error
		for _, addr := range orderIPv4First(addresses) {
			conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(addr.String(), port))
			if err == nil {
				return conn, nil
			}
			lastErr = err
		}

		return nil, lastErr
	}
}

func orderIPv4First(addresses []netip.Addr) []netip.Addr {
	ordered := make([]netip.Addr, 0, len(addresses))
	for _, addr := range addresses {
		if addr.Is4() {
			ordered = append(ordered, addr)
		}
	}
	for _, addr := range addresses {
		if !addr.Is4() {
			ordered = append(ordered, addr)
		}
	}

	return ordered
}

var (
	linkLocalV4 = netip.MustParsePrefix("169.254.0.0/16")
	linkLocalV6 = netip.MustParsePrefix("fe80::/10")
	cgnat       = netip.MustParsePrefix("100.64.0.0/10")
	nat64       = netip.MustParsePrefix("64:ff9b::/96")
	sixToFour   = netip.MustParsePrefix("2002::/16")
)

func linkLocal(addr netip.Addr) bool {
	return linkLocalV4.Contains(addr) || linkLocalV6.Contains(addr)
}

// embeddedIPv4 returns the IPv4 address that a NAT64 (64:ff9b::/96) or 6to4
// (2002::/16) address carries.
func embeddedIPv4(addr netip.Addr) (netip.Addr, bool) {
	if !addr.Is6() {
		return netip.Addr{}, false
	}
	bytes := addr.As16()
	switch {
	case nat64.Contains(addr):
		return netip.AddrFrom4([4]byte(bytes[12:16])), true
	case sixToFour.Contains(addr):
		return netip.AddrFrom4([4]byte(bytes[2:6])), true
	}

	return netip.Addr{}, false
}

// specialUse are the ranges that are never a public destination, the lists of
// SafeWebhookUrl::isSpecialUseIpv4 and isSpecialUseIpv6.
var specialUse = mustPrefixes(
	"0.0.0.0/8",
	"100.64.0.0/10",
	"127.0.0.0/8",
	"169.254.0.0/16",
	"192.0.0.0/24",
	"192.0.2.0/24",
	"198.18.0.0/15",
	"198.51.100.0/24",
	"203.0.113.0/24",
	"224.0.0.0/4",
	"240.0.0.0/4",
	"255.255.255.255/32",
	"::/128",
	"::1/128",
	"::ffff:0:0/96",
	"64:ff9b::/96",
	"64:ff9b:1::/48",
	"100::/64",
	"2001::/23",
	"2001:2::/48",
	"2001:db8::/32",
	"2002::/16",
	"fc00::/7",
	"fe80::/10",
	"ff00::/8",
)

func mustPrefixes(values ...string) []netip.Prefix {
	prefixes := make([]netip.Prefix, 0, len(values))
	for _, value := range values {
		prefixes = append(prefixes, netip.MustParsePrefix(value))
	}

	return prefixes
}

// public is a global unicast address outside the private and special-use
// ranges.
func public(addr netip.Addr) bool {
	if !addr.IsValid() || addr.IsPrivate() {
		return false
	}
	for _, prefix := range specialUse {
		if prefix.Contains(addr) {
			return false
		}
	}

	return true
}
