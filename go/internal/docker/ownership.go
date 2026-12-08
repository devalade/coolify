package docker

import (
	"sort"
	"strings"
	"time"
)

// ContainerOwnerUUID returns the resource UUID that owns a container. New
// containers carry a UUID label; older ones are resolved from the Compose
// project, which is the resource UUID for deployments since mid-2024.
func ContainerOwnerUUID(labels map[string]string, resourceType string) *string {
	uuid := labels["coolify."+resourceType+"Uuid"]
	if p03Filled(uuid) {
		return &uuid
	}

	if _, ok := labels["coolify."+resourceType+"Id"]; !ok {
		return nil
	}

	legacy := labels["com.docker.compose.project"]
	if legacy == "" {
		legacy = labels["com.docker.stack.namespace"]
	}
	if !p03Filled(legacy) {
		return nil
	}

	return &legacy
}

// IsContainerOfType reports whether a container carries a label of the type.
func IsContainerOfType(labels map[string]string, resourceType string) bool {
	return p03Filled(labels["coolify."+resourceType+"Uuid"]) || p03Filled(labels["coolify."+resourceType+"Id"])
}

// DockerPsByOwnerCommands lists the `docker ps` commands that find the
// containers of a resource. legacyExtraFilters nil reuses extraFilters; an empty
// slice adds no legacy filters.
func DockerPsByOwnerCommands(resourceType, uuid string, extraFilters []string, format string, all bool, legacyExtraFilters []string) []string {
	base := "docker ps"
	if all {
		base += " -a"
	}
	formatArgument := "--format " + EscapeShellValue(format)
	legacyFilters := legacyExtraFilters
	if legacyFilters == nil {
		legacyFilters = extraFilters
	}

	commands := []string{
		base + " " + p03DockerFilters(append([]string{"label=coolify." + resourceType + "Uuid=" + uuid}, extraFilters...)) + " " + formatArgument,
		base + " " + p03DockerFilters(append([]string{"label=coolify." + resourceType + "Id", "label=com.docker.compose.project=" + uuid}, legacyFilters...)) + " " + formatArgument,
	}
	if resourceType == "application" {
		commands = append(commands, base+" "+p03DockerFilters(append([]string{"label=coolify.applicationId", "name=" + uuid}, legacyFilters...))+" "+formatArgument)
	}

	return commands
}

// ContainerIDsByOwnerScript is one shell line that sets container_ids to the
// containers of a resource.
func ContainerIDsByOwnerScript(resourceType, uuid string, extraFilters []string, all bool, legacyExtraFilters []string) string {
	commands := DockerPsByOwnerCommands(resourceType, uuid, extraFilters, "{{.ID}}", all, legacyExtraFilters)

	return "container_ids=$({ " + strings.Join(commands, "; ") + "; } | sort -u)"
}

// FilterServiceSubContainersByName keeps the containers whose coolify.name label matches.
func FilterServiceSubContainersByName(containers []map[string]any, name string) []map[string]any {
	filtered := []map[string]any{}
	for _, container := range containers {
		labels := p03ContainerLabels(container["Labels"])
		if labels["coolify.name"] == name {
			filtered = append(filtered, container)
		}
	}

	return filtered
}

// SelectServingContainer picks the container that the proxy routes to: running
// and ready over starting or unhealthy, then the newest.
func SelectServingContainer(containers []map[string]any) map[string]any {
	running := []map[string]any{}
	for _, container := range containers {
		if container["State"] == "running" {
			running = append(running, container)
		}
	}

	ready := []map[string]any{}
	for _, container := range running {
		status := p03String(container["Status"])
		if strings.Contains(status, "(health: starting)") || strings.Contains(status, "(unhealthy)") {
			continue
		}
		ready = append(ready, container)
	}

	candidates := ready
	if len(candidates) == 0 {
		candidates = running
	}
	sort.SliceStable(candidates, func(left, right int) bool {
		return p03Strtotime(p03String(candidates[left]["CreatedAt"])) > p03Strtotime(p03String(candidates[right]["CreatedAt"]))
	})
	if len(candidates) == 0 {
		return nil
	}

	return candidates[0]
}

func p03DockerFilters(values []string) string {
	filters := make([]string, 0, len(values))
	for _, value := range values {
		filters = append(filters, "--filter "+EscapeShellValue(value))
	}

	return strings.Join(filters, " ")
}

func p03ContainerLabels(raw any) map[string]string {
	switch typed := raw.(type) {
	case string:
		return ParseLabels(typed)
	case map[string]string:
		return typed
	case map[string]any:
		labels := map[string]string{}
		for key, value := range typed {
			labels[key] = p03String(value)
		}

		return labels
	}

	return nil
}

func p03Filled(value string) bool {
	return strings.TrimSpace(value) != ""
}

func p03Strtotime(value string) int64 {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	for _, layout := range []string{
		"2006-01-02 15:04:05 -0700 MST",
		"2006-01-02 15:04:05 -0700",
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05",
		"2006-01-02",
	} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed.Unix()
		}
	}

	return 0
}
