package domains

import (
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
)

// applicationDomainForbidden rejects characters that are legal in a URL but
// unsafe once the value is reused in a shell assignment.
var applicationDomainForbidden = regexp.MustCompile("[`$;&|<>()" + `\\` + `\r\n` + "]")

// ApplicationDomainList splits a comma-separated URL field into trimmed,
// non-empty entries. Leading and trailing commas are dropped.
func ApplicationDomainList(value string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}

	value = strings.TrimPrefix(value, ",")
	value = strings.TrimSuffix(value, ",")
	value = strings.TrimSpace(value)

	urls := make([]string, 0, 1)
	for _, entry := range strings.Split(value, ",") {
		if entry = strings.TrimSpace(entry); entry != "" {
			urls = append(urls, entry)
		}
	}

	return urls
}

// ValidateApplicationDomains returns one message per rejected URL in a
// comma-separated field.
func ValidateApplicationDomains(value any) []string {
	if value == nil {
		return nil
	}

	field, ok := value.(string)
	if !ok {
		return []string{"The domains field must be a string."}
	}
	if strings.TrimSpace(field) == "" {
		return nil
	}

	var errors []string
	for _, raw := range ApplicationDomainList(field) {
		if applicationDomainForbidden.MatchString(raw) {
			errors = append(errors, "Invalid URL: "+raw)
			continue
		}

		parts, parsed := parseURL(raw)
		if !parsed || !IsValidDomainURL(raw) {
			errors = append(errors, "Invalid URL: "+raw)
			continue
		}

		scheme := strings.ToLower(parts.scheme)
		if scheme != "http" && scheme != "https" {
			errors = append(errors, fmt.Sprintf("Invalid URL scheme: %s for URL: %s. Only http and https are supported.", parts.scheme, raw))
			continue
		}

		if parts.portSet {
			port, err := strconv.Atoi(parts.port)
			if err != nil || port < 1 || port > 65535 {
				errors = append(errors, fmt.Sprintf("Invalid port for URL: %s. The port must be between 1 and 65535.", raw))
				continue
			}
		}

		unwrapped := strings.Trim(parts.host, "[]")
		if !strings.Contains(unwrapped, ".") && net.ParseIP(unwrapped) == nil {
			errors = append(errors, fmt.Sprintf("Invalid URL: %s. The hostname must be a fully qualified domain name.", raw))
		}
	}

	return errors
}

// NormalizeApplicationDomains stores its domains lowercased in scheme and host
// and joined by commas, or nil when nothing remains.
func NormalizeApplicationDomains(value string) *string {
	urls := ApplicationDomainList(value)
	if len(urls) == 0 {
		return nil
	}

	for i := range urls {
		urls[i] = NormalizeDomainURL(urls[i])
	}
	normalized := strings.Join(urls, ",")

	return &normalized
}
