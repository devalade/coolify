// Package favicon builds the favicon URL a browser loads for a domain row.
//
// Domains on a private network get no favicon: loading one from a public
// Coolify page triggers the Chrome "access other devices on your local
// network" permission prompt.
package favicon

import (
	"net"
	"regexp"
	"strings"
)

var localSuffixes = []string{".localhost", ".local", ".lan", ".internal", ".home.arpa", ".test"}

var (
	ipv4EmbeddedHost = regexp.MustCompile(`(^|\.)(\d{1,3}([.-]\d{1,3}){3})\.(sslip|nip)\.io$`)
	ipv6EmbeddedHost = regexp.MustCompile(`(^|\.)([0-9a-f]*-[0-9a-f-]*)\.(sslip|nip)\.io$`)
)

// URL returns the favicon URL for a public URL, or an empty string when the
// host is not public. DNS status and expected IP are the row's values: a
// resolving host that points at a private address gets no favicon either.
func URL(publicURL, dnsStatus, expectedIP string) string {
	scheme, host, port, ok := parsePublicURL(publicURL)
	if !ok || isPrivateHost(host) {
		return ""
	}

	if dnsStatus == "ok" && strings.TrimSpace(expectedIP) != "" && !isPublicAddress(expectedIP) {
		return ""
	}

	if port != "" {
		port = ":" + port
	}

	return scheme + "://" + host + port + "/favicon.ico"
}

// parsePublicURL mirrors the parts of PHP parse_url this package reads: the
// scheme and host keep their original case, an IPv6 host keeps its brackets,
// and an explicit port is kept. PHP also takes the last colon of a bare host
// as the port separator, so "example.com:80:90" is host "example.com:80" port
// 90.
func parsePublicURL(publicURL string) (scheme, host, port string, ok bool) {
	colon := strings.IndexByte(publicURL, ':')
	if colon <= 0 {
		return "", "", "", false
	}
	scheme = publicURL[:colon]
	if strings.ContainsAny(scheme, "/?#") {
		return "", "", "", false
	}

	rest := publicURL[colon+1:]
	if !strings.HasPrefix(rest, "//") {
		return "", "", "", false
	}
	rest = rest[2:]
	if index := strings.IndexAny(rest, "/?#"); index >= 0 {
		rest = rest[:index]
	}
	if at := strings.LastIndexByte(rest, '@'); at >= 0 {
		rest = rest[at+1:]
	}
	if rest == "" {
		return "", "", "", false
	}

	if rest[0] == '[' {
		end := strings.IndexByte(rest, ']')
		if end < 0 {
			return "", "", "", false
		}
		host = rest[:end+1]
		tail := rest[end+1:]
		switch {
		case tail == "":
		case tail[0] == ':' && isPortNumber(tail[1:]):
			port = tail[1:]
		default:
			return "", "", "", false
		}
	} else if index := strings.LastIndexByte(rest, ':'); index >= 0 {
		candidate := rest[index+1:]
		switch {
		case candidate == "":
			host = rest[:index]
		case isPortNumber(candidate):
			host = rest[:index]
			port = candidate
		default:
			return "", "", "", false
		}
	} else {
		host = rest
	}

	if host == "" {
		return "", "", "", false
	}

	return scheme, host, port, true
}

func isPortNumber(value string) bool {
	if value == "" {
		return false
	}

	number := 0
	for i := 0; i < len(value); i++ {
		if value[i] < '0' || value[i] > '9' {
			return false
		}
		number = number*10 + int(value[i]-'0')
		if number > 65535 {
			return false
		}
	}

	return true
}

func isPrivateHost(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	host = strings.Trim(host, "[]")

	if net.ParseIP(host) != nil {
		return !isPublicAddress(host)
	}

	if host == "localhost" {
		return true
	}

	for _, suffix := range localSuffixes {
		if strings.HasSuffix(host, suffix) {
			return true
		}
	}

	if match := ipv4EmbeddedHost.FindStringSubmatch(host); match != nil {
		embedded := strings.ReplaceAll(match[2], "-", ".")

		return net.ParseIP(embedded) == nil || !isPublicAddress(embedded)
	}

	// sslip.io writes an IPv6 address with dashes: fd00--1.sslip.io is fd00::1.
	if match := ipv6EmbeddedHost.FindStringSubmatch(host); match != nil {
		embedded := strings.ReplaceAll(match[2], "-", ":")
		ip := net.ParseIP(embedded)

		return ip != nil && ip.To4() == nil && !isPublicAddress(embedded)
	}

	return false
}

// isPublicAddress ports DnsRecordHints::isPublicAddress: private, reserved,
// loopback, link-local, unique-local, CGNAT, and multicast addresses are not
// published as a public A/AAAA record.
func isPublicAddress(address string) bool {
	ip := net.ParseIP(address)
	if ip == nil {
		return false
	}

	if ipv4 := ip.To4(); ipv4 != nil {
		return isPublicIPv4(ipv4)
	}

	ipv6 := ip.To16()
	if ipv6 == nil {
		return false
	}

	switch {
	case ip.IsUnspecified(), ip.IsLoopback():
		return false
	case ipv6[0]&0xfe == 0xfc: // fc00::/7 unique local
		return false
	case ipv6[0] == 0xfe && ipv6[1]&0xc0 == 0x80: // fe80::/10 link-local
		return false
	case ipv6[0] == 0xff: // multicast
		return false
	}

	return true
}

func isPublicIPv4(address net.IP) bool {
	first, second := address[0], address[1]

	switch {
	case first == 0, first == 10, first == 127:
		return false
	case first == 169 && second == 254:
		return false
	case first == 172 && second&0xf0 == 0x10:
		return false
	case first == 192 && second == 168:
		return false
	case first >= 240:
		return false
	}

	if first == 100 && second&0xc0 == 0x40 { // 100.64.0.0/10, used by Tailscale
		return false
	}

	return first&0xf0 != 0xe0
}
