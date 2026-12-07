package domains

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// PortOverride is one stored public port for a URL without a port.
type PortOverride struct {
	Domain string `json:"domain"`
	Port   int    `json:"port"`
}

// NormalizedDomains is the stored form of an FQDN list: portless domains, with
// the container ports kept in a separate map.
type NormalizedDomains struct {
	FQDN      *string        `json:"fqdn"`
	Overrides map[string]int `json:"overrides"`
}

var (
	exposedPortsList = regexp.MustCompile(`^(\d+)(,\d+)*$`)
	portMappings     = regexp.MustCompile(`^(?:(?:\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}|\[[\da-fA-F:]+\]):)?(?:\d+(?:-\d+)?(?:\/(?:tcp|udp|sctp))?)?:(?:(?:\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}|\[[\da-fA-F:]+\]):)?\d+(?:-\d+)?(?:\/(?:tcp|udp|sctp))?(?:,(?:(?:\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}|\[[\da-fA-F:]+\]):)?(?:\d+(?:-\d+)?(?:\/(?:tcp|udp|sctp))?):(?:(?:\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}|\[[\da-fA-F:]+\]):)?\d+(?:-\d+)?(?:\/(?:tcp|udp|sctp))?)*$`)
)

// SortPortOverrides returns the overrides ordered by domain, the shape the
// configuration snapshot shows.
func SortPortOverrides(overrides map[string]int) []PortOverride {
	sorted := make([]PortOverride, 0, len(overrides))
	for domain, port := range overrides {
		sorted = append(sorted, PortOverride{Domain: domain, Port: port})
	}
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Domain < sorted[j].Domain })

	return sorted
}

// WithoutPort returns the URL without its port, or the input unchanged when it
// has no host.
func WithoutPort(raw string) string {
	parts := SplitDomainURL(raw)

	return Compose(parts.Scheme, parts.Host, "", parts.Path)
}

// NormalizePortOverrides stores an FQDN list without ports and copies a port
// override to the automatically paired www (or non-www) domain.
func NormalizePortOverrides(fqdn string, existing map[string]int) NormalizedDomains {
	if strings.TrimSpace(fqdn) == "" {
		return NormalizedDomains{}
	}

	type entry struct {
		domain string
		port   *int
	}

	var entries []entry
	for _, raw := range strings.Split(fqdn, ",") {
		domain := strings.TrimSpace(raw)
		if domain == "" || !IsValidDomainURL(domain) {
			continue
		}

		portless := WithoutPort(domain)
		var port *int
		if parts, ok := parseURL(domain); ok && parts.portSet {
			value, err := strconv.Atoi(parts.port)
			if err == nil {
				port = &value
			}
		} else if value, ok := existing[portless]; ok {
			port = &value
		}

		entries = append(entries, entry{domain: portless, port: port})
	}

	// The same domain twice keeps its first position and its last port.
	positions := map[string]int{}
	unique := make([]entry, 0, len(entries))
	for _, item := range entries {
		if index, ok := positions[item.domain]; ok {
			unique[index] = item
			continue
		}
		positions[item.domain] = len(unique)
		unique = append(unique, item)
	}

	filled := map[string]int{}
	for _, item := range unique {
		if item.port != nil {
			filled[item.domain] = *item.port
		}
	}

	for i := range unique {
		if unique[i].port != nil {
			continue
		}
		counterpart, ok := wwwCounterpart(unique[i].domain)
		if !ok {
			continue
		}
		if port, ok := filled[counterpart]; ok {
			unique[i].port = &port
		}
	}

	domains := make([]string, 0, len(unique))
	overrides := map[string]int{}
	for _, item := range unique {
		domains = append(domains, item.domain)
		if item.port != nil {
			overrides[item.domain] = *item.port
		}
	}

	normalized := strings.Join(domains, ",")
	result := NormalizedDomains{Overrides: overrides}
	if normalized != "" {
		result.FQDN = &normalized
	}
	if len(overrides) == 0 {
		result.Overrides = nil
	}

	return result
}

func wwwCounterpart(raw string) (string, bool) {
	parts := SplitDomainURL(raw)
	if parts.Host == "" {
		return "", false
	}

	counterpart := "www." + parts.Host
	if strings.HasPrefix(strings.ToLower(parts.Host), "www.") {
		counterpart = parts.Host[4:]
	}

	return Compose(parts.Scheme, counterpart, "", parts.Path), true
}

// IsValidPortMapping accepts a comma-separated list of [ip:]port:[ip:]port
// pairs, optionally with ranges and tcp/udp/sctp.
func IsValidPortMapping(value string) bool {
	return portMappings.MatchString(value)
}

// IsValidExposedPorts accepts a comma-separated list of ports from 1 to 65535.
func IsValidExposedPorts(value string) bool {
	if !exposedPortsList.MatchString(value) {
		return false
	}

	for _, port := range strings.Split(value, ",") {
		number, err := strconv.Atoi(port)
		if err != nil || number < 1 || number > 65535 {
			return false
		}
	}

	return true
}
