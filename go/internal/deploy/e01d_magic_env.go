package deploy

import (
	"encoding/json"
	"regexp"
	"strings"

	"app/internal/domains"
)

// E-01d: composeServiceUrlVariables(). The Compose parser stores a domain per
// service; every deployment turns those into the SERVICE_URL_<SERVICE> and
// SERVICE_FQDN_<SERVICE> variables, and gives a stored port-suffixed twin
// (SERVICE_URL_APP_3000) the same value with the port appended.

// e01dServicePortVariable matches the stored port-suffixed twin of a generated
// service variable.
var e01dServicePortVariable = regexp.MustCompile(`^SERVICE_(URL|FQDN)_(.+)_(\d+)$`)

// e01dComposeServiceURLVariables reads the domain JSON of the deployment and
// returns the generated variables in the order PHP adds them.
func (e *Engine) e01dComposeServiceURLVariables() []keyValue {
	domainsJSON := e.App.DockerComposeDomains
	if preview := e.e07Preview(); preview != nil {
		domainsJSON = preview.DockerComposeDomains
	}

	stored := make([]string, 0, len(e.App.EnvironmentVariables))
	for _, variable := range e.App.EnvironmentVariables {
		stored = append(stored, variable.Key)
	}

	return e01dServiceURLVariables(domainsJSON, stored)
}

// e01dServiceURLVariables is composeServiceUrlVariables() over one JSON
// document and the stored keys of the application.
func e01dServiceURLVariables(domainsJSON string, storedKeys []string) []keyValue {
	if strings.TrimSpace(domainsJSON) == "" {
		return nil
	}
	var entries map[string]any
	if err := json.Unmarshal([]byte(domainsJSON), &entries); err != nil {
		return nil
	}

	// JSON objects keep no order in Go, while PHP keeps the document order. A
	// sorted walk is deterministic; the variables of one service never depend
	// on the order of another.
	variables := []keyValue{}
	for _, serviceName := range sortedKeys(entries) {
		domain, ok := domains.ComposeDomainEntryString(entries[serviceName])
		if !ok || strings.TrimSpace(domain) == "" {
			continue
		}
		first := domains.FirstDomainFromList(domain)
		if first == "" {
			continue
		}
		url := domains.FqdnWithoutPort(first)
		host := domains.HostWithoutPort(first)
		serviceKey := strings.ToUpper(domains.NormalizeComposeServiceName(serviceName))
		variables = append(variables,
			keyValue{key: "SERVICE_URL_" + serviceKey, value: url},
			keyValue{key: "SERVICE_FQDN_" + serviceKey, value: host},
		)

		for _, key := range storedKeys {
			match := e01dServicePortVariable.FindStringSubmatch(key)
			if match == nil || match[2] != serviceKey {
				continue
			}
			value := url
			if match[1] == "FQDN" {
				value = host
			}
			variables = append(variables, keyValue{key: key, value: value + ":" + match[3]})
		}
	}

	return variables
}
