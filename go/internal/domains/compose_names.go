package domains

import (
	"sort"
	"strings"
)

// NormalizeComposeServiceName is the historical env-var key form of a compose
// service name: hyphens and dots become underscores.
func NormalizeComposeServiceName(name string) string {
	name = strings.ReplaceAll(name, "-", "_")

	return strings.ReplaceAll(name, ".", "_")
}

// FindComposeServiceName resolves an exact or legacy-normalized name to the
// original compose service name. A name that normalizes ambiguously does not
// resolve.
func FindComposeServiceName(candidate string, serviceNames []string) (string, bool) {
	for _, name := range serviceNames {
		if name == candidate {
			return candidate, true
		}
	}

	normalized := NormalizeComposeServiceName(candidate)
	matches := make([]string, 0, 1)
	for _, name := range serviceNames {
		if NormalizeComposeServiceName(name) == normalized {
			matches = append(matches, name)
		}
	}

	if len(matches) == 1 {
		return matches[0], true
	}

	return "", false
}

// PreferredComposeServiceNamesFromDomainKeys collapses domain-map keys that
// only differ by hyphen/dot/underscore, preferring the key that still has a
// separator over a fully normalized twin.
func PreferredComposeServiceNamesFromDomainKeys(keys []string) []string {
	var order []string
	groups := map[string][]string{}
	for _, key := range keys {
		normalized := NormalizeComposeServiceName(key)
		if _, seen := groups[normalized]; !seen {
			order = append(order, normalized)
		}
		groups[normalized] = appendUnique(groups[normalized], key)
	}

	preferred := make([]string, 0, len(order))
	for _, normalized := range order {
		group := groups[normalized]
		choice := ""
		for _, key := range group {
			if key != normalized {
				choice = key
				break
			}
		}
		if choice == "" {
			choice = group[0]
		}
		preferred = append(preferred, choice)
	}

	return preferred
}

// ComposeServiceDomainString reads a compose service's domain string. A filled
// domain on the requested key wins; a filled legacy twin is the fallback. A nil
// result is an entry whose domain is null.
func ComposeServiceDomainString(domains map[string]any, serviceName string) (*string, bool) {
	normalized := NormalizeComposeServiceName(serviceName)

	type match struct {
		domain    *string
		requested bool
	}

	matches := make([]match, 0, 2)
	for _, key := range sortedKeys(domains) {
		if key != serviceName && key != normalized && NormalizeComposeServiceName(key) != normalized {
			continue
		}
		domain, present := ComposeDomainEntryString(domains[key])
		var entry *string
		if present {
			entry = &domain
		}
		matches = append(matches, match{domain: entry, requested: key == serviceName})
	}

	if len(matches) == 0 {
		return nil, false
	}

	filled := func(domain *string) bool { return domain != nil && *domain != "" }

	for _, item := range matches {
		if filled(item.domain) && item.requested {
			return item.domain, true
		}
	}
	for _, item := range matches {
		if filled(item.domain) {
			return item.domain, true
		}
	}
	for _, item := range matches {
		if item.requested {
			return item.domain, true
		}
	}

	return matches[0].domain, true
}

// HasComposeServiceDomainEntry reports whether a service has a domain-map
// entry, including an explicitly empty one.
func HasComposeServiceDomainEntry(domains map[string]any, serviceName string) bool {
	normalized := NormalizeComposeServiceName(serviceName)
	for key := range domains {
		if key == serviceName || NormalizeComposeServiceName(key) == normalized {
			return true
		}
	}

	return false
}

// ComposeDomainEntryString reads the domain out of a map entry or a plain
// string entry.
func ComposeDomainEntryString(entry any) (string, bool) {
	switch value := entry.(type) {
	case string:
		return value, true
	case map[string]any:
		domain, ok := value["domain"].(string)
		return domain, ok
	default:
		return "", false
	}
}

// PreferComposeDomainValue chooses the domain when two keys collapse into one.
// A filled value beats a blank one; two filled values prefer the canonical key.
func PreferComposeDomainValue(existing any, existingCanonical bool, incoming any, incomingCanonical bool) any {
	existingFilled := filledValue(existing)
	incomingFilled := filledValue(incoming)

	switch {
	case existingFilled && !incomingFilled:
		return existing
	case incomingFilled && !existingFilled:
		return incoming
	case existingFilled && incomingFilled:
		if incomingCanonical && !existingCanonical {
			return incoming
		}
		return existing
	case incomingCanonical:
		return incoming
	default:
		return existing
	}
}

// RekeyComposeDomainsToServiceNames migrates legacy underscore keys onto the
// original compose service names. An empty canonical key never wipes a filled
// legacy twin.
func RekeyComposeDomainsToServiceNames(domains map[string]any, serviceNames []string) map[string]any {
	rekeyed := make(map[string]any, len(domains))
	canonical := map[string]bool{}

	for _, key := range sortedKeys(domains) {
		original, ok := FindComposeServiceName(key, serviceNames)
		if !ok {
			original = key
		}
		isCanonical := key == original
		value := entryMap(domains[key])

		existingEntry, seen := rekeyed[original]
		if !seen {
			rekeyed[original] = value
			canonical[original] = isCanonical
			continue
		}

		existing := existingEntry.(map[string]any)
		merged := mergeMaps(existing, value)
		merged["domain"] = PreferComposeDomainValue(
			existing["domain"],
			canonical[original],
			value["domain"],
			isCanonical,
		)
		rekeyed[original] = merged
		canonical[original] = canonical[original] || isCanonical
	}

	return rekeyed
}

// PutComposeServiceDomain stores a domain under the original compose service
// name and drops legacy twin keys that resolve to the same service.
func PutComposeServiceDomain(domains map[string]any, serviceName string, domain *string, serviceNames []string) map[string]any {
	storageKey := serviceName
	if resolved, ok := FindComposeServiceName(serviceName, serviceNames); ok {
		storageKey = resolved
	}

	merged := map[string]any{"domain": nil}
	if domain != nil {
		merged["domain"] = *domain
	}

	result := make(map[string]any, len(domains)+1)
	for key, existing := range domains {
		matches := key == storageKey
		if !matches {
			if resolved, ok := FindComposeServiceName(key, serviceNames); ok && resolved == storageKey {
				matches = true
			}
		}
		if !matches {
			result[key] = existing
			continue
		}
		if entry, ok := existing.(map[string]any); ok {
			merged = mergeMaps(entry, merged)
		}
	}

	result[storageKey] = merged

	return result
}

func entryMap(entry any) map[string]any {
	switch value := entry.(type) {
	case map[string]any:
		return mergeMaps(nil, value)
	case string:
		return map[string]any{"domain": value}
	default:
		return map[string]any{"domain": nil}
	}
}

func filledValue(value any) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case string:
		return typed != ""
	default:
		return true
	}
}

func mergeMaps(base, override map[string]any) map[string]any {
	merged := make(map[string]any, len(base)+len(override))
	for key, value := range base {
		merged[key] = value
	}
	for key, value := range override {
		merged[key] = value
	}

	return merged
}

func sortedKeys(values map[string]any) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	return keys
}

func appendUnique(values []string, value string) []string {
	for _, existing := range values {
		if existing == value {
			return values
		}
	}

	return append(values, value)
}
