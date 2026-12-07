package parser

import (
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Patterns of the environment variables whose values the parser generates fresh on every run.
// The recorded snapshot replaces those values with <generated:KEY:length>.
var (
	// ServiceGeneratedSecret covers the secret prefixes of a service parse.
	ServiceGeneratedSecret = regexp.MustCompile(`^SERVICE_(PASSWORD|BASE64|REALBASE64|HEX|USER|LOWERCASEUSER|SUPABASEANON|SUPABASESERVICE)`)
	// ApplicationGeneratedSecret covers the secret prefixes of an application parse.
	ApplicationGeneratedSecret = regexp.MustCompile(`^SERVICE_(PASSWORD|BASE64|REALBASE64|HEX|USER|LOWERCASEUSER)`)
)

// Normalizer rewrites the values that change on every run (generated secrets, generated row
// uuids, the Coolify version) so a parse can be compared with the recorded snapshot.
type Normalizer struct {
	replacements map[string]string
}

// NewNormalizer returns a normalizer with no replacements.
func NewNormalizer() *Normalizer {
	return &Normalizer{replacements: map[string]string{}}
}

// Add rewrites every occurrence of value with replacement, ignoring an empty value.
func (n *Normalizer) Add(value, replacement string) *Normalizer {
	if value == "" {
		return n
	}
	n.replacements[value] = replacement

	return n
}

// Version replaces the Coolify version with <coolify-version>.
func (n *Normalizer) Version(version string) *Normalizer {
	return n.Add(version, "<coolify-version>")
}

// Generated replaces each generated secret value, for example SERVICE_PASSWORD_DB, with
// <generated:KEY:length>. Keys the pattern does not match are left alone.
func (n *Normalizer) Generated(pattern *regexp.Regexp, variables map[string]string) *Normalizer {
	for key, value := range variables {
		if !pattern.MatchString(key) {
			continue
		}
		n.Add(value, "<generated:"+key+":"+strconv.Itoa(len(value))+">")
	}

	return n
}

// ResourceUUIDs replaces the generated uuid of each application or database with <uuid:name>,
// the name being the service key.
func (n *Normalizer) ResourceUUIDs(nameToUUID map[string]string) *Normalizer {
	for name, uuid := range nameToUUID {
		n.Add(uuid, "<uuid:"+name+">")
	}

	return n
}

// Apply rewrites a canonical snapshot tree in place. It does nothing for a nil normalizer, and
// longest values are tried first, as the PHP suite does.
func (n *Normalizer) Apply(tree any) any {
	if n == nil || len(n.replacements) == 0 {
		return tree
	}

	replacer := n.replacer()

	return n.rewrite(tree, replacer)
}

func (n *Normalizer) replacer() *strings.Replacer {
	values := make([]string, 0, len(n.replacements))
	for value := range n.replacements {
		values = append(values, value)
	}
	sort.Slice(values, func(i, j int) bool {
		if len(values[i]) != len(values[j]) {
			return len(values[i]) > len(values[j])
		}

		return values[i] < values[j]
	})

	pairs := make([]string, 0, len(values)*2)
	for _, value := range values {
		pairs = append(pairs, value, n.replacements[value])
	}

	return strings.NewReplacer(pairs...)
}

func (n *Normalizer) rewrite(tree any, replacer *strings.Replacer) any {
	switch value := tree.(type) {
	case string:
		return replacer.Replace(value)
	case map[string]any:
		for key, item := range value {
			value[key] = n.rewrite(item, replacer)
		}

		return value
	case []any:
		for i, item := range value {
			value[i] = n.rewrite(item, replacer)
		}

		return value
	default:
		return tree
	}
}

// CustomDomains rewrites every host of a recorded fqdn list to <name>.example.com, keeping the
// port and the path, the way the recorded 2_custom_domains step does.
func CustomDomains(fqdns string) string {
	parts := strings.Split(fqdns, ",")
	for i, fqdn := range parts {
		parts[i] = customDomain(fqdn)
	}

	return strings.Join(parts, ",")
}

func customDomain(fqdn string) string {
	trimmed := strings.TrimSpace(fqdn)

	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Host == "" {
		return trimmed
	}

	name := cutBefore(parsed.Hostname(), "-"+ServiceFixtureUUID)
	name = cutBefore(name, "-"+ApplicationFixtureUUID)
	name = cutBefore(name, ".")

	var domain strings.Builder
	domain.WriteString("https://")
	domain.WriteString(name)
	domain.WriteString(".example.com")
	if port := parsed.Port(); port != "" {
		domain.WriteString(":" + port)
	}
	domain.WriteString(parsed.EscapedPath())

	return domain.String()
}

func cutBefore(value, separator string) string {
	before, _, found := strings.Cut(value, separator)
	if !found {
		return value
	}

	return before
}
