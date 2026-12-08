package proxy

import (
	"errors"
	"net"
	"regexp"
	"strconv"
	"strings"
)

// ErrInvalidPorts is the message the proxy form shows for a malformed port.
var ErrInvalidPorts = errors.New("Proxy ports must use Docker Compose port syntax with ports from 1 through 65535.")

// ErrInvalidProxyYAML is the message the proxy form shows for an unparsable file.
var ErrInvalidProxyYAML = errors.New("The proxy configuration must contain valid YAML.")

var (
	composeVariable = regexp.MustCompile(`\$(?:\{[A-Za-z_][A-Za-z0-9_]*(?::?[-?+][^${}]*)?\}|[A-Za-z_][A-Za-z0-9_]*)`)
	variableDefault = regexp.MustCompile(`\$\{[A-Za-z_][A-Za-z0-9_]*:?-([^${}]*)\}`)
	safeRemainder   = regexp.MustCompile(`^[0-9A-Za-z.:\[\]/-]*$`)
	bareInteger     = regexp.MustCompile(`^\d+$`)
	portRange       = regexp.MustCompile(`^(\d+)-(\d+)$`)
	bracketPort     = regexp.MustCompile(`^\[([^]]+)]:([^:]*):([^:]+)$`)
)

// PortsFromConfiguration validates the proxy ports like Docker Compose does and
// returns the fixed host ports.
//
// Ports that Docker publishes to a random host port or to a port range are
// validated but not returned: the caller checks each returned port over its own
// SSH connection.
//
// Docker Compose interpolates variables when it starts the proxy, so a variable
// never makes a port invalid: a variable with a default is checked as its
// default, and a port that still depends on a variable (or whose default is not
// a valid port) is accepted but not returned.
func PortsFromConfiguration(configuration string) ([]int, error) {
	addresses, err := HostAddressesByPort(configuration)
	if err != nil {
		return nil, err
	}

	ports := make([]int, 0, len(addresses))
	for port := range addresses {
		ports = append(ports, port)
	}
	sortInts(ports)

	return ports, nil
}

// HostAddressesByPort returns the host addresses of each port that
// PortsFromConfiguration returns. A nil list means all addresses (no host IP,
// 0.0.0.0, or ::). PortsFromConfiguration returns the ports in ascending order.
func HostAddressesByPort(configuration string) (map[int][]string, error) {
	configured, err := configuredPorts(configuration)
	if err != nil {
		return nil, err
	}

	addresses := map[int][]string{}
	for _, entry := range configured {
		published, hostIP, err := publishedPort(entry)
		if err != nil {
			return nil, err
		}
		if published == nil {
			continue
		}

		if hostIP != nil {
			normalized := net.ParseIP(*hostIP)
			if normalized == nil || normalized.Equal(net.IPv4zero) || normalized.Equal(net.IPv6unspecified) {
				hostIP = nil
			} else {
				text := normalized.String()
				hostIP = &text
			}
		}

		if hostIP == nil {
			addresses[*published] = nil
			continue
		}

		existing, seen := addresses[*published]
		if seen && (existing == nil || containsString(existing, *hostIP)) {
			continue
		}
		addresses[*published] = append(existing, *hostIP)
	}

	return addresses, nil
}

// PublishesOnlyUncheckedPorts reports a proxy whose published ports cannot be
// checked for conflicts, for example when every port uses a variable without a
// default.
func PublishesOnlyUncheckedPorts(configuration string) (bool, error) {
	configured, err := configuredPorts(configuration)
	if err != nil {
		return false, err
	}
	if len(configured) == 0 {
		return false, nil
	}
	ports, err := PortsFromConfiguration(configuration)
	if err != nil {
		return false, err
	}

	return len(ports) == 0, nil
}

func configuredPorts(configuration string) ([]any, error) {
	parsed, err := ParseYAML(configuration)
	if err != nil {
		return nil, ErrInvalidProxyYAML
	}
	parsed = WithoutTags(parsed)

	if _, ok := parsed.(map[string]any); !ok {
		return nil, nil
	}

	var ports []any
	for _, service := range []string{"traefik", "caddy"} {
		configured := dataGet(parsed, "services."+service+".ports", nil)
		if configured == nil {
			continue
		}

		list, ok := configured.([]any)
		if ok {
			ports = append(ports, list...)
			continue
		}
		// PHP parses an empty map as an empty array, so `ports: {}` is accepted.
		if emptyMap, ok := configured.(map[string]any); ok && len(emptyMap) == 0 {
			continue
		}

		return nil, ErrInvalidPorts
	}

	return ports, nil
}

// publishedPort returns the fixed host port, and the host IP when the entry
// names one. Both are nil for a random host port or a port range.
func publishedPort(configured any) (*int, *string, error) {
	if text, ok := configured.(string); ok && composeVariable.MatchString(text) {
		return publishedPortWithVariables(text)
	}

	if entry, ok := configured.(map[string]any); ok {
		if _, hasTarget := entry["target"]; !hasTarget {
			return nil, nil, ErrInvalidPorts
		}

		entry, hasUnresolved, err := resolveLongSyntaxVariables(entry)
		if err != nil {
			return nil, nil, err
		}
		if err := validateProtocol(entry["protocol"]); err != nil {
			return nil, nil, err
		}
		var hostIP *string
		if value, hasHostIP := entry["host_ip"]; hasHostIP {
			if err := validateHostIP(value); err != nil {
				return nil, nil, err
			}
			text := value.(string)
			hostIP = &text
		}
		target, err := portNumber(entry["target"])
		if err != nil {
			return nil, nil, err
		}
		var published *int
		if value, hasPublished := entry["published"]; hasPublished {
			published, err = portOrRange(value)
			if err != nil {
				return nil, nil, err
			}
		} else {
			published = &target
		}
		if hasUnresolved {
			return nil, hostIP, nil
		}

		return published, hostIP, nil
	}

	if _, ok := configured.(int); ok {
		port, err := portNumber(configured)
		if err != nil {
			return nil, nil, err
		}

		return &port, nil, nil
	}

	text, ok := configured.(string)
	if !ok {
		return nil, nil, ErrInvalidPorts
	}

	portDefinition := text
	if separator := strings.LastIndex(portDefinition, "/"); separator >= 0 {
		if err := validateProtocol(portDefinition[separator+1:]); err != nil {
			return nil, nil, err
		}
		portDefinition = portDefinition[:separator]
	}

	// [HOST_IP:][HOST_PORT:]CONTAINER_PORT, where each port may be a range and an
	// empty HOST_PORT after a host IP means a random host port.
	if strings.HasPrefix(portDefinition, "[") {
		matches := bracketPort.FindStringSubmatch(portDefinition)
		if matches == nil || net.ParseIP(matches[1]) == nil {
			return nil, nil, ErrInvalidPorts
		}
		hostIP := matches[1]

		return hostPort(matches[2], matches[3], &hostIP)
	}

	parts := strings.Split(portDefinition, ":")
	if len(parts) > 3 || (len(parts) > 1 && parts[0] == "") {
		return nil, nil, ErrInvalidPorts
	}

	var hostIP *string
	if len(parts) == 3 {
		if net.ParseIP(parts[0]) == nil {
			return nil, nil, ErrInvalidPorts
		}
		hostIP = &parts[0]
		parts = parts[1:]
	}

	if len(parts) == 1 {
		port, err := portOrRange(parts[0])
		if err != nil {
			return nil, nil, err
		}

		return port, nil, nil
	}

	return hostPort(parts[0], parts[1], hostIP)
}

func publishedPortWithVariables(configured string) (*int, *string, error) {
	resolved, ok, err := resolveDefaults(configured)
	if err != nil {
		return nil, nil, err
	}
	if !ok {
		return nil, nil, nil
	}

	// The variable may be set to a valid value when Docker Compose starts the
	// proxy, so a default that does not parse is accepted but not returned.
	port, hostIP, err := publishedPort(resolved)
	if err != nil {
		return nil, nil, nil
	}

	return port, hostIP, nil
}

// resolveDefaults rejects an entry with anything but variables and port syntax,
// then replaces each variable that has a default with the default. ok is false
// when a variable stays.
func resolveDefaults(value string) (string, bool, error) {
	if !safeRemainder.MatchString(composeVariable.ReplaceAllString(value, "")) {
		return "", false, ErrInvalidPorts
	}

	resolved := variableDefault.ReplaceAllString(value, "$1")
	if composeVariable.MatchString(resolved) {
		return "", false, nil
	}

	return resolved, true, nil
}

func resolveLongSyntaxVariables(entry map[string]any) (map[string]any, bool, error) {
	validators := map[string]func(string) error{
		"target":    func(value string) error { _, err := portOrRange(value); return err },
		"published": func(value string) error { _, err := portOrRange(value); return err },
		"host_ip":   func(value string) error { return validateHostIP(value) },
		"protocol":  func(value string) error { return validateProtocol(value) },
	}

	hasUnresolved := false
	for _, field := range []string{"target", "published", "host_ip", "protocol"} {
		value, ok := entry[field].(string)
		if !ok || !composeVariable.MatchString(value) {
			continue
		}

		resolved, ok, err := resolveDefaults(value)
		if err != nil {
			return entry, false, err
		}
		if ok && validators[field](resolved) == nil {
			entry[field] = resolved
			continue
		}

		hasUnresolved = true
		if field == "target" || field == "published" {
			entry[field] = 1
		} else {
			delete(entry, field)
		}
	}

	return entry, hasUnresolved, nil
}

func hostPort(host string, container string, hostIP *string) (*int, *string, error) {
	if _, err := portOrRange(container); err != nil {
		return nil, nil, err
	}
	if host == "" {
		return nil, nil, nil
	}
	port, err := portOrRange(host)
	if err != nil {
		return nil, nil, err
	}

	return port, hostIP, nil
}

// portOrRange returns the port, or nil for a valid port range such as
// 10000-10100.
func portOrRange(value any) (*int, error) {
	if text, ok := value.(string); ok {
		if matches := portRange.FindStringSubmatch(text); matches != nil {
			first, err := portNumber(matches[1])
			if err != nil {
				return nil, err
			}
			last, err := portNumber(matches[2])
			if err != nil {
				return nil, err
			}
			if first > last {
				return nil, ErrInvalidPorts
			}

			return nil, nil
		}
	}

	port, err := portNumber(value)
	if err != nil {
		return nil, err
	}

	return &port, nil
}

func portNumber(value any) (int, error) {
	switch typed := value.(type) {
	case int:
		if typed < 1 || typed > 65535 {
			return 0, ErrInvalidPorts
		}

		return typed, nil
	case string:
		if !bareInteger.MatchString(typed) {
			return 0, ErrInvalidPorts
		}
		number, err := strconv.Atoi(typed)
		if err != nil || number < 1 || number > 65535 {
			return 0, ErrInvalidPorts
		}

		return number, nil
	default:
		return 0, ErrInvalidPorts
	}
}

func validateProtocol(value any) error {
	if value == nil {
		return nil
	}
	text, ok := value.(string)
	if !ok {
		return ErrInvalidPorts
	}
	switch strings.ToLower(text) {
	case "tcp", "udp", "sctp":
		return nil
	default:
		return ErrInvalidPorts
	}
}

func validateHostIP(value any) error {
	text, ok := value.(string)
	if !ok || net.ParseIP(text) == nil {
		return ErrInvalidPorts
	}

	return nil
}

func containsString(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}

	return false
}

func sortInts(values []int) {
	for i := 1; i < len(values); i++ {
		for j := i; j > 0 && values[j] < values[j-1]; j-- {
			values[j], values[j-1] = values[j-1], values[j]
		}
	}
}
