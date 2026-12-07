// Package domains holds the domain, URL, FQDN and port rules Coolify applies
// before a hostname is stored, routed or put into a container environment.
package domains

import (
	"net"
	"regexp"
	"strconv"
	"strings"
)

// URLParts is a domain split into the pieces the UI edits separately.
type URLParts struct {
	Scheme string `json:"scheme"`
	Host   string `json:"host"`
	Port   string `json:"port"`
	Path   string `json:"path"`
}

// urlParts mirrors what PHP's parse_url returns, including which optional
// components were present at all (an empty query is still a query).
type urlParts struct {
	scheme      string
	host        string
	port        string
	portSet     bool
	user        string
	userSet     bool
	pass        string
	passSet     bool
	path        string
	query       string
	querySet    bool
	fragment    string
	fragmentSet bool
}

var (
	schemeHostPort  = regexp.MustCompile(`^([^/:\[]+|\[[^\]]+\]):\d+`)
	schemeStrip     = regexp.MustCompile(`(?i)^https?://`)
	plainHostChars  = regexp.MustCompile(`^[A-Za-z0-9.-]+$`)
	bracketHostBody = regexp.MustCompile(`^[0-9a-fA-F:.]+$`)
	hostOnly        = regexp.MustCompile(`^[a-zA-Z0-9.\-_]+$`)
	ipv6Literal     = regexp.MustCompile(`^(?:\[[0-9a-fA-F:.]+\]|[0-9a-fA-F:.]+)$`)
)

// Compose builds a URL from the parts the UI edits. An unknown scheme becomes
// https, an empty port is left out, and a bare path gets its slash.
func Compose(scheme, host, port, path string) string {
	if strings.ToLower(strings.TrimSpace(scheme)) != "http" {
		scheme = "https"
	} else {
		scheme = "http"
	}
	host = strings.TrimSpace(host)
	port = strings.TrimSpace(port)
	path = strings.TrimSpace(path)

	if path != "" && !strings.HasPrefix(path, "/") && !strings.HasPrefix(path, "?") && !strings.HasPrefix(path, "#") {
		path = "/" + path
	}

	b := scheme + "://" + host
	if port != "" {
		b += ":" + port
	}
	return b + path
}

// SplitDomainURL splits a stored URL. Anything the parser cannot read with a
// host returns the empty parts with the default https scheme.
func SplitDomainURL(raw string) URLParts {
	parts, ok := parseURL(raw)
	if !ok || parts.host == "" {
		return URLParts{Scheme: "https"}
	}

	scheme := "https"
	if strings.ToLower(parts.scheme) == "http" {
		scheme = "http"
	}

	path := parts.path
	if parts.querySet {
		path += "?" + parts.query
	}
	if parts.fragmentSet {
		path += "#" + parts.fragment
	}

	return URLParts{Scheme: scheme, Host: parts.host, Port: parts.port, Path: path}
}

// EmptyURLParts is the blank state of the domain editor.
func EmptyURLParts() URLParts {
	return URLParts{Scheme: "https"}
}

// HasDNSRelevantChange reports whether a domain edit needs DNS work: only the
// scheme or the host counts, not the port, path or case of the path.
func HasDNSRelevantChange(oldURL, newURL string) bool {
	oldParts := SplitDomainURL(oldURL)
	newParts := SplitDomainURL(newURL)

	return oldParts.Scheme != newParts.Scheme || strings.ToLower(oldParts.Host) != strings.ToLower(newParts.Host)
}

// IsValidDomainURL accepts an http(s) URL whose host survives validation.
// Underscores in the host are allowed because Docker service names use them;
// PHP rewrote a copy of the host with hyphens before validating, and so does
// this function.
func IsValidDomainURL(raw string) bool {
	parts, ok := parseURL(raw)
	if !ok {
		return false
	}

	scheme := strings.ToLower(parts.scheme)
	if scheme != "http" && scheme != "https" {
		return false
	}
	if parts.host == "" {
		return false
	}
	if !hasPrintableURLChars(parts.user) || !hasPrintableURLChars(parts.pass) ||
		!hasPrintableURLChars(parts.path) || !hasPrintableURLChars(parts.query) ||
		!hasPrintableURLChars(parts.fragment) {
		return false
	}

	return isValidHost(parts.host)
}

// hasPrintableURLChars blocks the characters PHP's FILTER_VALIDATE_URL rejects
// outside the host: spaces and anything above ASCII.
func hasPrintableURLChars(value string) bool {
	for i := 0; i < len(value); i++ {
		if value[i] == ' ' || value[i] >= 0x80 {
			return false
		}
	}
	return true
}

func isValidHost(host string) bool {
	if strings.HasPrefix(host, "[") {
		inner := strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
		return bracketHostBody.MatchString(inner)
	}

	host = strings.ReplaceAll(host, "_", "-")
	if !plainHostChars.MatchString(host) {
		return false
	}

	labels := strings.Split(host, ".")
	for i, label := range labels {
		if label == "" {
			// A single trailing dot is a valid absolute name.
			if i == len(labels)-1 {
				continue
			}
			return false
		}
		if strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return false
		}
	}

	return true
}

// IsValidHealthCheckHost accepts a hostname, an IPv4 address or an IPv6
// address with or without brackets.
func IsValidHealthCheckHost(value string) bool {
	if hostOnly.MatchString(value) {
		return true
	}
	if !ipv6Literal.MatchString(value) {
		return false
	}

	return net.ParseIP(strings.Trim(value, "[]")) != nil
}

// CountDomains counts the non-empty entries of a comma-separated FQDN list.
func CountDomains(fqdn string) int {
	if strings.TrimSpace(fqdn) == "" {
		return 0
	}

	count := 0
	for _, domain := range strings.Split(fqdn, ",") {
		if strings.TrimSpace(domain) != "" {
			count++
		}
	}
	return count
}

// ConflictKey reduces a domain to the part two resources can collide on: no
// scheme, no trailing slash, no port. The port of a stored domain is the
// container port, not part of the public address.
func ConflictKey(domain string) string {
	if strings.HasSuffix(domain, "/") {
		domain = domain[:strings.LastIndex(domain, "/")]
	}
	domain = schemeStrip.ReplaceAllString(domain, "")

	return schemeHostPort.ReplaceAllString(domain, "$1")
}

// FqdnWithoutPort is the COOLIFY_URL / SERVICE_URL form: scheme, host and path
// without the port, credentials, query or fragment.
func FqdnWithoutPort(raw string) string {
	parts, ok := parseURL(raw)
	if !ok || parts.host == "" || parts.scheme == "" {
		return raw
	}

	path := parts.path
	if path == "/" {
		path = ""
	}
	return parts.scheme + "://" + parts.host + path
}

// HostWithoutPort is the COOLIFY_FQDN / SERVICE_FQDN form: host and path
// without the scheme or port.
func HostWithoutPort(raw string) string {
	parts, ok := parseURL(raw)
	if !ok || parts.host == "" {
		return raw
	}

	path := parts.path
	if path == "/" {
		path = ""
	}
	return parts.host + path
}

// FirstDomainFromList returns the first entry of a comma-separated FQDN list.
func FirstDomainFromList(fqdns string) string {
	first, _, _ := strings.Cut(fqdns, ",")

	return strings.TrimSpace(first)
}

func parseURL(raw string) (urlParts, bool) {
	var parts urlParts

	scheme, rest, hasScheme := splitScheme(raw)
	switch {
	case hasScheme:
		parts.scheme = scheme
		if strings.HasPrefix(rest, "//") {
			return parseAuthority(parts, rest[2:])
		}
		parts.path, parts.query, parts.fragment, parts.querySet, parts.fragmentSet = splitPath(rest)
		return parts, true
	case strings.HasPrefix(raw, "//"):
		return parseAuthority(parts, raw[2:])
	case looksLikeHostPort(raw):
		return parseAuthority(parts, raw)
	default:
		parts.path = raw
		return parts, true
	}
}

func splitScheme(raw string) (scheme, rest string, ok bool) {
	for i := 0; i < len(raw); i++ {
		switch raw[i] {
		case ':':
			if i == 0 || !validSchemeChars(raw[:i]) {
				return "", "", false
			}
			// "host:80" is an address, not a scheme: PHP reads a digit after
			// the colon as the start of a port.
			if i+1 < len(raw) && raw[i+1] >= '0' && raw[i+1] <= '9' {
				return "", "", false
			}
			return raw[:i], raw[i+1:], true
		case '/', '?', '#':
			return "", "", false
		}
	}
	return "", "", false
}

func validSchemeChars(value string) bool {
	if value == "" || !isAlpha(value[0]) {
		return false
	}
	for i := 1; i < len(value); i++ {
		c := value[i]
		if !isAlpha(c) && (c < '0' || c > '9') && c != '+' && c != '-' && c != '.' {
			return false
		}
	}
	return true
}

func looksLikeHostPort(raw string) bool {
	segment := raw
	if i := strings.IndexAny(raw, "/?#"); i >= 0 {
		segment = raw[:i]
	}
	if strings.Contains(segment, "[") {
		return false
	}

	colon := strings.LastIndex(segment, ":")
	if colon <= 0 || colon == len(segment)-1 {
		return false
	}
	for i := colon + 1; i < len(segment); i++ {
		if segment[i] < '0' || segment[i] > '9' {
			return false
		}
	}
	return !strings.Contains(segment[:colon], ":")
}

func parseAuthority(parts urlParts, raw string) (urlParts, bool) {
	authority := raw
	remainder := ""
	if i := strings.IndexAny(raw, "/?#"); i >= 0 {
		authority, remainder = raw[:i], raw[i:]
	}

	hostPort := authority
	if at := strings.LastIndex(hostPort, "@"); at >= 0 {
		userinfo := hostPort[:at]
		hostPort = hostPort[at+1:]
		if colon := strings.Index(userinfo, ":"); colon >= 0 {
			parts.user = userinfo[:colon]
			parts.pass = userinfo[colon+1:]
			parts.passSet = true
		} else {
			parts.user = userinfo
		}
		parts.userSet = true
	}

	if hostPort == "" {
		parts.path, parts.query, parts.fragment, parts.querySet, parts.fragmentSet = splitPath(remainder)
		return parts, true
	}

	if strings.HasPrefix(hostPort, "[") {
		end := strings.Index(hostPort, "]")
		if end < 0 {
			return parts, false
		}
		parts.host = hostPort[:end+1]
		rest := hostPort[end+1:]
		if rest != "" {
			if !strings.HasPrefix(rest, ":") {
				return parts, false
			}
			if rest == ":" {
				// A trailing colon is not a port.
			} else {
				port, ok := parsePort(rest[1:])
				if !ok {
					return parts, false
				}
				parts.port = port
				parts.portSet = true
			}
		}
	} else if colon := strings.LastIndex(hostPort, ":"); colon >= 0 {
		parts.host = hostPort[:colon]
		if parts.host == "" || strings.Contains(parts.host, ":") {
			return parts, false
		}
		if port := hostPort[colon+1:]; port != "" {
			parsed, ok := parsePort(port)
			if !ok {
				return parts, false
			}
			parts.port = parsed
			parts.portSet = true
		}
	} else {
		parts.host = hostPort
	}

	parts.path, parts.query, parts.fragment, parts.querySet, parts.fragmentSet = splitPath(remainder)

	return parts, true
}

func parsePort(value string) (string, bool) {
	for i := 0; i < len(value); i++ {
		if value[i] < '0' || value[i] > '9' {
			return "", false
		}
	}

	port, err := strconv.Atoi(value)
	if err != nil || port < 0 || port > 65535 {
		return "", false
	}
	return strconv.Itoa(port), true
}

func splitPath(value string) (path, query, fragment string, querySet, fragmentSet bool) {
	if i := strings.IndexByte(value, '#'); i >= 0 {
		fragment = value[i+1:]
		fragmentSet = true
		value = value[:i]
	}
	if i := strings.IndexByte(value, '?'); i >= 0 {
		query = value[i+1:]
		querySet = true
		value = value[:i]
	}

	return value, query, fragment, querySet, fragmentSet
}

func isAlpha(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// NormalizeDomainURL lowercases the scheme and host of a URL while leaving the
// path, query and fragment untouched.
func NormalizeDomainURL(raw string) string {
	parts, ok := parseURL(raw)
	if !ok {
		return raw
	}

	var b strings.Builder
	if parts.scheme != "" {
		b.WriteString(strings.ToLower(parts.scheme))
		b.WriteString("://")
	}
	if parts.userSet {
		b.WriteString(parts.user)
		if parts.passSet {
			b.WriteString(":")
			b.WriteString(parts.pass)
		}
		b.WriteString("@")
	}
	b.WriteString(strings.ToLower(parts.host))
	if parts.portSet {
		b.WriteString(":")
		b.WriteString(parts.port)
	}
	b.WriteString(parts.path)
	if parts.querySet {
		b.WriteString("?")
		b.WriteString(parts.query)
	}
	if parts.fragmentSet {
		b.WriteString("#")
		b.WriteString(parts.fragment)
	}

	return b.String()
}
