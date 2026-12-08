// Package compose parses the Docker Compose file of a service stack into the
// compose file that Coolify deploys, together with the applications,
// databases, environment variables and storages that the parse creates.
//
// It ports the service half of bootstrap/helpers/parsers.php (serviceParser)
// and updateCompose() from bootstrap/helpers/services.php without the database:
// the caller keeps the state of a service and the parser works on it.
package compose

import (
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// str is PHP's string cast of a value that came out of YAML.
func str(value any) string {
	switch v := value.(type) {
	case nil:
		return ""
	case string:
		return v
	case bool:
		if v {
			return "1"
		}

		return ""
	case int:
		return strconv.Itoa(v)
	case int64:
		return strconv.FormatInt(v, 10)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	default:
		return fmt.Sprint(v)
	}
}

// truthy is PHP's truthiness of a value that came out of YAML.
func truthy(value any) bool {
	switch v := value.(type) {
	case nil:
		return false
	case bool:
		return v
	case string:
		return v != "" && v != "0"
	case int:
		return v != 0
	case int64:
		return v != 0
	case float64:
		return v != 0
	case []any:
		return len(v) > 0
	case map[string]any:
		return len(v) > 0
	default:
		return true
	}
}

// filled reports whether a value is present and not empty, as Laravel's
// filled() helper.
func filled(value any) bool {
	switch v := value.(type) {
	case nil:
		return false
	case string:
		return strings.TrimSpace(v) != ""
	case []any:
		return len(v) > 0
	case map[string]any:
		return len(v) > 0
	default:
		return truthy(value)
	}
}

// deepGet reads a nested mapping by key path, as data_get().
func deepGet(value any, path ...string) any {
	current := value
	for _, key := range path {
		mapping, ok := current.(map[string]any)
		if !ok {
			return nil
		}
		current = mapping[key]
	}

	return current
}

// deepGetString reads a nested mapping and casts the value to a string.
func deepGetString(value any, path ...string) string {
	return str(deepGet(value, path...))
}

// deepSet writes a nested mapping, creating the intermediate mappings, as
// data_set().
func deepSet(tree map[string]any, path []string, value any) {
	current := tree
	for _, key := range path[:len(path)-1] {
		next, ok := current[key].(map[string]any)
		if !ok {
			next = map[string]any{}
			current[key] = next
		}
		current = next
	}
	current[path[len(path)-1]] = value
}

// stringList turns a YAML list or a comma separated string into a list of
// strings, dropping empty entries.
func stringList(value any) []string {
	switch v := value.(type) {
	case nil:
		return nil
	case string:
		parts := strings.Split(v, ",")
		list := make([]string, 0, len(parts))
		for _, part := range parts {
			if trimmed := strings.TrimSpace(part); trimmed != "" {
				list = append(list, trimmed)
			}
		}

		return list
	case []any:
		list := make([]string, 0, len(v))
		for _, item := range v {
			if text := str(item); text != "" {
				list = append(list, text)
			}
		}

		return list
	case []string:
		return v
	default:
		return nil
	}
}

// asMap returns a mapping or an empty one.
func asMap(value any) map[string]any {
	if mapping, ok := value.(map[string]any); ok {
		return mapping
	}

	return map[string]any{}
}

// asList returns a YAML list as a list of values.
func asList(value any) []any {
	switch v := value.(type) {
	case []any:
		return v
	case nil:
		return nil
	default:
		return []any{v}
	}
}

// slug is Laravel's Str::slug for the ASCII names that a compose file and its
// project use: lowercase words joined by a separator.
func slug(value string, separator string) string {
	var builder strings.Builder
	pending := false
	for _, char := range strings.ToLower(value) {
		switch {
		case char >= 'a' && char <= 'z', char >= '0' && char <= '9':
			if pending && builder.Len() > 0 {
				builder.WriteString(separator)
			}
			pending = false
			builder.WriteRune(char)
		default:
			pending = true
		}
	}

	return builder.String()
}

// upperUnderscore is the compose name form of an env var suffix.
func upperUnderscore(value string) string {
	return strings.ToUpper(strings.NewReplacer("-", "_", ".", "_").Replace(value))
}

// firstDomain is the first entry of a comma separated domain list.
func firstDomain(fqdns *string) string {
	if fqdns == nil {
		return ""
	}
	first, _, _ := strings.Cut(*fqdns, ",")

	return strings.TrimSpace(first)
}

// urlParts are the parts of a domain that the proxy labels need.
type urlParts struct {
	Scheme string
	Host   string
	Path   string
	Port   string
}

// parseURL reads a domain the way the parser labels expect: a scheme-less
// value is a plain host, and a missing path is "/".
func parseURL(raw string) urlParts {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return urlParts{Path: "/"}
	}

	candidate := trimmed
	if !regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*://`).MatchString(candidate) {
		candidate = "http://" + candidate
	}

	parsed, err := url.Parse(candidate)
	if err != nil {
		return urlParts{Host: trimmed, Path: "/"}
	}

	path := parsed.Path
	if path == "" {
		path = "/"
	}

	return urlParts{
		Scheme: parsed.Scheme,
		Host:   parsed.Hostname(),
		Path:   path,
		Port:   parsed.Port(),
	}
}

// fqdnWithoutPort is an absolute domain without its port, as getFqdnWithoutPort().
func fqdnWithoutPort(raw string) string {
	parts := parseURL(raw)
	if parts.Scheme == "" {
		return raw
	}
	path := parts.Path
	if path == "/" {
		path = ""
	}

	return parts.Scheme + "://" + parts.Host + path
}

// hostWithoutPort is the host of a domain, with its path, as getHostWithoutPort().
func hostWithoutPort(raw string) string {
	parts := parseURL(raw)
	path := parts.Path
	if path == "/" {
		path = ""
	}

	return parts.Host + path
}

// isLocalVolumeSource tells if a bind source is a host path, as sourceIsLocal().
func isLocalVolumeSource(source string) bool {
	prefixes := []string{"./", "/", "~", "..", "~/", "../"}
	for _, prefix := range prefixes {
		if strings.HasPrefix(source, prefix) {
			return true
		}
	}

	return false
}

// phpTrim is PHP's trim() with its default character list.
func phpTrim(value string) string {
	return strings.Trim(value, " \t\n\r\x00\x0B")
}

// digitOnly reports whether every byte is a digit, as ctype_digit().
func digitOnly(value string) bool {
	if value == "" {
		return false
	}
	for i := 0; i < len(value); i++ {
		if value[i] < '0' || value[i] > '9' {
			return false
		}
	}

	return true
}
