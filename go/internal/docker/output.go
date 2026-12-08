package docker

import (
	"encoding/json"
	"strings"
)

// ParseContainerJSONLines decodes the JSON lines of `docker ps --format '{{json .}}'`.
// One invalid line discards the whole output, as the PHP helper does.
func ParseContainerJSONLines(raw string) []map[string]any {
	lines := strings.Split(raw, "\n")
	var containers []map[string]any
	for _, line := range lines {
		if line == "" || line == "0" {
			continue
		}
		var decoded map[string]any
		if json.Unmarshal([]byte(line), &decoded) != nil {
			return nil
		}
		containers = append(containers, decoded)
	}

	return containers
}

// ParseLabels decodes the first line of comma-separated Docker labels.
func ParseLabels(raw string) map[string]string {
	var labels map[string]string
	for _, line := range strings.Split(raw, "\n") {
		if line == "" || line == "0" {
			continue
		}
		labels = map[string]string{}
		for _, entry := range strings.Split(line, ",") {
			parts := strings.SplitN(entry, "=", 2)
			if len(parts) != 2 {
				continue
			}
			labels[parts[0]] = parts[1]
		}

		return labels
	}

	return nil
}

// ParseEnv decodes Config.Env of the first container in `docker inspect` output.
func ParseEnv(raw string) map[string]string {
	var containers []map[string]any
	if json.Unmarshal([]byte(raw), &containers) != nil || len(containers) == 0 {
		return nil
	}
	config, _ := containers[0]["Config"].(map[string]any)
	values, _ := config["Env"].([]any)
	envs := map[string]string{}
	for _, value := range values {
		text, ok := value.(string)
		if !ok {
			continue
		}
		parts := strings.SplitN(text, "=", 2)
		if len(parts) != 2 {
			continue
		}
		envs[parts[0]] = parts[1]
	}

	return envs
}
