package cloud

import (
	"net/netip"
	"strings"
)

// NormalizeIPAddress is the one stored form of an address: no spaces, no
// brackets, and IPv6 in its short lower-case form. IPv4 addresses and
// hostnames stay as they are.
func NormalizeIPAddress(value string) string {
	trimmed := strings.TrimSpace(value)
	trimmed = strings.Trim(trimmed, "[]")
	if address, err := netip.ParseAddr(trimmed); err == nil && address.Is6() {
		return address.String()
	}

	return strings.TrimSpace(value)
}

// IPMatch reports whether the address is inside one of the CIDRs, and returns
// the matching CIDR.
func IPMatch(ip string, cidrs []string) (string, bool) {
	address, err := netip.ParseAddr(NormalizeIPAddress(ip))
	if err != nil {
		return "", false
	}

	for _, cidr := range cidrs {
		prefix, err := netip.ParsePrefix(cidr)
		if err != nil {
			continue
		}
		if prefix.Contains(address) {
			return cidr, true
		}
	}

	return "", false
}

// HetznerIPv6Address reads the address of a Hetzner IPv6 network, which the
// API reports as a /64. The server uses the first address of the network.
func HetznerIPv6Address(network *string) *string {
	if network == nil || strings.TrimSpace(*network) == "" {
		return nil
	}

	raw := *network
	if strings.Contains(raw, "/") {
		prefix, err := netip.ParsePrefix(raw)
		if err != nil || !prefix.Addr().Is6() {
			return nil
		}

		bytes := prefix.Masked().Addr().As16()
		bytes[15] |= 1
		address := netip.AddrFrom16(bytes).String()

		return &address
	}

	address, err := netip.ParseAddr(raw)
	if err != nil || !address.Is6() {
		return nil
	}
	normalized := address.String()

	return &normalized
}

// usableIP reports whether an instance address is set and routable.
func usableIP(ip *string) bool {
	if ip == nil || strings.TrimSpace(*ip) == "" {
		return false
	}

	return *ip != "0.0.0.0" && *ip != "::"
}
