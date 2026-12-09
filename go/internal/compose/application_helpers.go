package compose

import (
	"sort"
	"strconv"
	"strings"

	"app/internal/domains"
)

// p07DomainsFindComposeServiceName is domains.FindComposeServiceName.
func p07DomainsFindComposeServiceName(candidate string, serviceNames []string) (string, bool) {
	return domains.FindComposeServiceName(candidate, serviceNames)
}

// p07DomainsPreferredComposeServiceNames is
// domains.PreferredComposeServiceNamesFromDomainKeys.
func p07DomainsPreferredComposeServiceNames(keys []string) []string {
	return domains.PreferredComposeServiceNamesFromDomainKeys(keys)
}

// p07DomainsRekey is domains.RekeyComposeDomainsToServiceNames.
func p07DomainsRekey(values map[string]any, serviceNames []string) map[string]any {
	return domains.RekeyComposeDomainsToServiceNames(values, serviceNames)
}

// copyMap returns a shallow copy of a mapping, so a parser mutation does not
// change the decoded compose file.
func p07CopyMap(values map[string]any) map[string]any {
	copied := make(map[string]any, len(values))
	for key, value := range values {
		copied[key] = value
	}

	return copied
}

// p07MapKeys lists the keys of a mapping in order.
func p07MapKeys(values map[string]any) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	return keys
}

// p07StringPointerValue returns a pointer to a value, for an optional string.
func p07StringPointerValue(value string) *string {
	return &value
}

// p07Slug is Laravel's Str::slug(): an underscore is a separator and every
// other non-alphanumeric character is removed.
func p07Slug(value string) string {
	var builder strings.Builder
	pendingSeparator := false
	for _, char := range strings.ToLower(value) {
		switch {
		case char >= 'a' && char <= 'z', char >= '0' && char <= '9':
			if pendingSeparator && builder.Len() > 0 {
				builder.WriteByte('-')
			}
			pendingSeparator = false
			builder.WriteRune(char)
		case char == '_' || char == ' ' || char == '-' || char == '\t' || char == '\n':
			pendingSeparator = true
		}
	}

	return builder.String()
}

// p07ApplicationDefaultLabels are the labels that every container of a compose
// application carries, as defaultLabels() calls them for an application.
func p07ApplicationDefaultLabels(uuid string, containerName string, projectName string, resourceName string, environment string, pullRequestID int) []string {
	return []string{
		"coolify.managed=true",
		"coolify.version=" + CoolifyVersion,
		"coolify.applicationUuid=" + uuid,
		"coolify.type=application",
		"coolify.name=" + p07Slug(containerName),
		"coolify.resourceName=" + p07Slug(resourceName),
		"coolify.projectName=" + p07Slug(projectName),
		"coolify.serviceName=" + p07Slug(resourceName),
		"coolify.environmentName=" + p07Slug(environment),
		"coolify.pullRequestId=" + strconv.Itoa(pullRequestID),
	}
}

// putComposeDomain stores a compose service domain and records the order of the
// entries, which the preview FQDN follows.
func (p *ApplicationParser) putComposeDomain(serviceName string, domainValue *string, serviceNames []string) {
	storageKey := serviceName
	if resolved, ok := domains.FindComposeServiceName(serviceName, serviceNames); ok {
		storageKey = resolved
	}
	found := false
	for _, key := range p.DomainOrder {
		if key == storageKey {
			found = true

			break
		}
	}
	if !found {
		p.DomainOrder = append(p.DomainOrder, storageKey)
	}
	p.DockerComposeDomains = domains.PutComposeServiceDomain(p.DockerComposeDomains, serviceName, domainValue, serviceNames)
}

// domainKeysInOrder lists the recorded domain keys that the map still has.
func (p *ApplicationParser) domainKeysInOrder() []string {
	keys := make([]string, 0, len(p.DockerComposeDomains))
	for _, key := range p.DomainOrder {
		if _, exists := p.DockerComposeDomains[key]; exists {
			keys = append(keys, key)
		}
	}

	return keys
}

// SetDockerComposeDomains replaces the domain map and keeps the order of the
// keys it already has, appending a new key.
func (p *ApplicationParser) SetDockerComposeDomains(values map[string]any) {
	order := make([]string, 0, len(values))
	for _, key := range p.DomainOrder {
		if _, exists := values[key]; exists {
			order = append(order, key)
		}
	}
	for _, key := range p07MapKeys(values) {
		found := false
		for _, existing := range order {
			if existing == key {
				found = true

				break
			}
		}
		if !found {
			order = append(order, key)
		}
	}
	p.DockerComposeDomains = values
	p.DomainOrder = order
}
