// Package dns ports Coolify's managed DNS records: the Cloudflare provider
// that writes records for resource domains, the cleanup that releases them,
// the per-hostname lock, the server address rules the records point to, and
// the small resolver the domain checks use.
package dns

import (
	"context"
	"fmt"
	"net"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

// NoPublicAddressMessage is what a caller shows when the server has no address
// that a public DNS record may hold.
const NoPublicAddressMessage = "The server has no public IP address; add the DNS record manually."

// TeamWideAccessMessage explains the permission a change needs when a
// hostname is shared or a record was not created by Coolify.
const TeamWideAccessMessage = "You need write access on the whole team to change a DNS record that Coolify did not create or that other resources use."

// IsPublicAddress reports whether an address may be published as a public
// A/AAAA record. It mirrors DnsRecordHints::isPublicAddress: private, reserved,
// loopback, link-local, unique-local, CGNAT (100.64.0.0/10), and multicast
// addresses are rejected.
func IsPublicAddress(address string) bool {
	ip := net.ParseIP(strings.TrimSpace(address))
	if ip == nil {
		return false
	}

	if v4 := ip.To4(); v4 != nil {
		first := v4[0]
		if first == 10 || first == 127 || first == 0 {
			return false
		}
		if first == 172 && v4[1]&0xF0 == 16 {
			return false
		}
		if first == 192 && v4[1] == 168 {
			return false
		}
		if first == 169 && v4[1] == 254 {
			return false
		}
		if first == 100 && v4[1]&0xC0 == 64 {
			return false
		}
		if first&0xF0 == 224 || first&0xF0 == 240 {
			return false
		}

		return true
	}

	v6 := ip.To16()
	if v6 == nil || isUnspecified(v6) || isLoopback(v6) {
		return false
	}
	if v6[0]&0xFE == 0xFC {
		return false
	}
	if v6[0] == 0xFE && v6[1]&0xC0 == 0x80 {
		return false
	}

	return v6[0]&0xE0 == 0x20
}

// SameAddress reports whether two values name the same address. IP addresses
// compare in binary form, so equivalent IPv6 spellings match; any other values
// compare exactly.
func SameAddress(first, second *string) bool {
	if first == nil || second == nil {
		return false
	}

	firstIP := net.ParseIP(strings.TrimSpace(*first))
	secondIP := net.ParseIP(strings.TrimSpace(*second))
	if firstIP != nil && secondIP != nil {
		return firstIP.Equal(secondIP)
	}

	return *first == *second
}

// RecordType returns the DNS record type for a value, as the provider picks it.
func RecordType(content string) string {
	ip := net.ParseIP(strings.TrimSpace(content))
	if ip == nil {
		return "CNAME"
	}
	if ip.To4() != nil {
		return "A"
	}

	return "AAAA"
}

// ServerAddresses is the address set of a server that DNS records of its
// resources point to. The public address wins over the SSH address, because
// Coolify can reach a server over a private network while DNS points to its
// public address.
type ServerAddresses struct {
	Address    *string
	Configured *string
	PublicIPv4 *string
	PublicIPv6 *string
}

// AddressesForServer reads the addresses of server. A nil server has none.
func AddressesForServer(ctx context.Context, server *models.Server) (*ServerAddresses, error) {
	if server == nil {
		return &ServerAddresses{}, nil
	}

	ipv4, ipv6, err := publicIPs(ctx, server)
	if err != nil {
		return nil, err
	}

	configured := ipv4
	if configured == nil {
		configured = ipv6
	}
	if configured == nil && server.IP != "" {
		configured = &server.IP
	}

	resolved, err := resolveServerIP(configured)
	if err != nil {
		return nil, err
	}

	addresses := &ServerAddresses{Configured: resolved.Configured, PublicIPv4: ipv4, PublicIPv6: ipv6}
	if resolved.IP != nil {
		addresses.Address = resolved.IP
	} else {
		addresses.Address = resolved.Configured
	}

	byFamily4, byFamily6, err := ipsByFamily(ctx, server, ipv4, ipv6)
	if err != nil {
		return nil, err
	}
	addresses.PublicIPv4 = byFamily4
	addresses.PublicIPv6 = byFamily6

	return addresses, nil
}

// publicIPs reads the public IPv4 and IPv6 of a server. The server that runs
// Coolify (id 0) uses the instance settings.
func publicIPs(ctx context.Context, server *models.Server) (*string, *string, error) {
	if server.ID == 0 {
		instance, err := models.InstanceSettingsFor(ctx)
		if err != nil {
			return nil, nil, fmt.Errorf("load instance settings for server %d: %w", server.ID, err)
		}
		if instance == nil {
			return nil, nil, nil
		}

		return filledAddress(instance.PublicIpv4), filledAddress(instance.PublicIpv6), nil
	}

	if server.Settings == nil {
		settings, err := model.Query[models.ServerSetting]().WhereEq("server_id", server.ID).First(ctx)
		if err != nil && !db.IsNotFound(err) {
			return nil, nil, fmt.Errorf("load settings of server %d: %w", server.ID, err)
		}
		if err == nil {
			server.Settings = &settings
		}
	}
	if server.Settings == nil {
		return nil, nil, nil
	}

	return filledAddress(server.Settings.PublicIpv4), filledAddress(server.Settings.PublicIpv6), nil
}

// ipsByFamily gives the IPv4 and IPv6 for DNS records: the public address of
// each family, or else the server IP when it is of that family. A public IPv6
// alone must not hide the server's IPv4, and the other way around.
func ipsByFamily(ctx context.Context, server *models.Server, ipv4, ipv6 *string) (*string, *string, error) {
	if server == nil || (ipv4 != nil && ipv6 != nil) {
		return ipv4, ipv6, nil
	}

	serverIP := (*string)(nil)
	if server.IP != "" {
		serverIP = &server.IP
	}
	resolved, err := resolveServerIP(serverIP)
	if err != nil {
		return nil, nil, err
	}
	ip := resolved.IP
	if ip == nil {
		return ipv4, ipv6, nil
	}

	parsed := net.ParseIP(*ip)
	if parsed != nil {
		if ipv4 == nil && parsed.To4() != nil {
			ipv4 = ip
		}
		if ipv6 == nil && parsed.To4() == nil {
			ipv6 = ip
		}
	}

	return ipv4, ipv6, nil
}

// Addresses returns the IPv4 and IPv6 the server answers on.
func (s *ServerAddresses) Addresses() []string {
	var ipv4, ipv6 *string

	if s.Address != nil && *s.Address != "" {
		ip := net.ParseIP(*s.Address)
		if ip != nil {
			if ip.To4() != nil {
				ipv4 = s.Address
			} else {
				ipv6 = s.Address
			}
		}
	}
	if ipv4 == nil && s.PublicIPv4 != nil && net.ParseIP(*s.PublicIPv4) != nil && net.ParseIP(*s.PublicIPv4).To4() != nil {
		ipv4 = s.PublicIPv4
	}
	if ipv6 == nil && s.PublicIPv6 != nil && net.ParseIP(*s.PublicIPv6) != nil && net.ParseIP(*s.PublicIPv6).To4() == nil {
		ipv6 = s.PublicIPv6
	}

	addresses := make([]string, 0, 2)
	if ipv4 != nil {
		addresses = append(addresses, *ipv4)
	}
	if ipv6 != nil {
		addresses = append(addresses, *ipv6)
	}

	return addresses
}

// PublicAddresses returns the addresses a provider may publish, IPv4 first.
func (s *ServerAddresses) PublicAddresses() []string {
	public := make([]string, 0, 2)
	for _, address := range s.Addresses() {
		if IsPublicAddress(address) {
			public = append(public, address)
		}
	}

	return public
}

// RecordContent returns one of the public addresses, the first one when
// requested is nil. An address that is not public is rejected with nil.
func (s *ServerAddresses) RecordContent(requested *string) *string {
	addresses := s.PublicAddresses()
	if len(addresses) == 0 {
		return nil
	}
	if requested == nil {
		return &addresses[0]
	}
	for _, address := range addresses {
		if SameAddress(&address, requested) {
			return &address
		}
	}

	return nil
}

type resolvedServerIP struct {
	IP         *string
	Configured *string
}

// resolveServerIP turns a configured address or hostname into an IP address,
// keeping the configured value when it does not resolve.
func resolveServerIP(configured *string) (resolvedServerIP, error) {
	if configured == nil || strings.TrimSpace(*configured) == "" {
		return resolvedServerIP{}, nil
	}

	value := strings.TrimSpace(*configured)
	candidate := strings.Trim(value, "[]")
	if net.ParseIP(candidate) != nil {
		return resolvedServerIP{IP: &candidate, Configured: configured}, nil
	}

	addresses, err := net.LookupHost(candidate)
	if err == nil {
		var ipv4, ipv6 *string
		for _, address := range addresses {
			parsed := net.ParseIP(address)
			if parsed == nil {
				continue
			}
			if parsed.To4() != nil && ipv4 == nil {
				ipv4 = &address
			}
			if parsed.To4() == nil && ipv6 == nil {
				ipv6 = &address
			}
		}
		if ipv4 != nil {
			return resolvedServerIP{IP: ipv4, Configured: configured}, nil
		}
		if ipv6 != nil {
			return resolvedServerIP{IP: ipv6, Configured: configured}, nil
		}
	}

	return resolvedServerIP{Configured: configured}, nil
}

func filledAddress(address *string) *string {
	if address == nil || strings.TrimSpace(*address) == "" {
		return nil
	}

	return address
}

func isUnspecified(ip net.IP) bool {
	for _, octet := range ip {
		if octet != 0 {
			return false
		}
	}

	return true
}

func isLoopback(ip net.IP) bool {
	return ip.Equal(net.IPv6loopback)
}
