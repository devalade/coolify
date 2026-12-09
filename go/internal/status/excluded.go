package status

import (
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// ExcludedContainersFromDockerCompose lists the Compose services that the
// Compose file keeps out of health checks: a service with a truthy
// `exclude_from_hc` label, or with the restart policy `no`.
func ExcludedContainersFromDockerCompose(dockerComposeRaw *string) []string {
	if dockerComposeRaw == nil {
		return nil
	}

	raw := *dockerComposeRaw
	// PHP skips an empty raw Compose file, and "0" is empty there too.
	if raw == "" || raw == "0" {
		return nil
	}

	var document yaml.Node
	if err := yaml.Unmarshal([]byte(raw), &document); err != nil {
		return nil
	}

	root := p14DocumentRoot(&document)
	if root == nil || root.Kind != yaml.MappingNode {
		return nil
	}

	services := p14MappingValue(root, "services")
	if services == nil {
		return nil
	}

	excluded := make([]string, 0, len(services.Content)/2)
	switch services.Kind {
	case yaml.MappingNode:
		for index := 0; index+1 < len(services.Content); index += 2 {
			if p14ServiceExcluded(services.Content[index+1]) {
				excluded = append(excluded, services.Content[index].Value)
			}
		}
	case yaml.SequenceNode:
		// A list of configs, as PHP iterates it: the key is the list index.
		for index, service := range services.Content {
			if p14ServiceExcluded(service) {
				excluded = append(excluded, strconv.Itoa(index))
			}
		}
	}

	return excluded
}

// CalculateExcludedStatusFromStrings is the status of a resource whose
// containers are all excluded from health checks: the same state machine, with
// the :excluded suffix.
func CalculateExcludedStatusFromStrings(containerStatuses []string) string {
	return AppendExcludedSuffix(AggregateFromStrings(containerStatuses, 0, false))
}

// AppendExcludedSuffix marks a status as excluded from health checks. Degraded,
// paused, and starting states collapse to their state, an exited container stays
// "exited", and a running container keeps its health part.
func AppendExcludedSuffix(status string) string {
	switch {
	case strings.HasPrefix(status, "degraded"):
		return "degraded:excluded"
	case strings.HasPrefix(status, "paused"):
		return "paused:excluded"
	case strings.HasPrefix(status, "starting"):
		return "starting:excluded"
	case strings.HasPrefix(status, "exited"):
		return "exited"
	}

	return status + ":excluded"
}

func p14DocumentRoot(document *yaml.Node) *yaml.Node {
	if document.Kind == yaml.DocumentNode {
		if len(document.Content) == 0 {
			return nil
		}

		return document.Content[0]
	}

	return document
}

func p14MappingValue(node *yaml.Node, key string) *yaml.Node {
	if node.Kind != yaml.MappingNode {
		return nil
	}

	for index := 0; index+1 < len(node.Content); index += 2 {
		if node.Content[index].Value == key {
			return node.Content[index+1]
		}
	}

	return nil
}

func p14ServiceExcluded(service *yaml.Node) bool {
	if service.Kind != yaml.MappingNode {
		return false
	}

	var value any
	if node := p14MappingValue(service, "exclude_from_hc"); node != nil {
		if node.Decode(&value) == nil && p14Truthy(value) {
			return true
		}
	}

	if node := p14MappingValue(service, "restart"); node != nil {
		if text, ok := p14ScalarString(node); ok && text == "no" {
			return true
		}
	}

	return false
}

// p14ScalarString reads a scalar as a string. PHP compares the decoded compose
// value strictly against "no", so a non-string never excludes a service.
func p14ScalarString(node *yaml.Node) (string, bool) {
	var value any
	if node.Decode(&value) != nil {
		return "", false
	}

	text, ok := value.(string)

	return text, ok
}

// p14Truthy is PHP's truthiness for a decoded YAML value.
func p14Truthy(value any) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case bool:
		return typed
	case int:
		return typed != 0
	case int64:
		return typed != 0
	case uint64:
		return typed != 0
	case float64:
		return typed != 0
	case string:
		return typed != "" && typed != "0"
	case []any:
		return len(typed) > 0
	case map[string]any:
		return len(typed) > 0
	}

	return true
}
