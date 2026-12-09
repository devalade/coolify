// Package status aggregates the Docker container statuses of a Coolify
// resource into the colon-separated string the backend stores, for example
// "running:healthy" or "degraded:unhealthy" (PHP: ContainerStatusAggregator,
// RestartCountTracker, ResourceStatusRefresher).
package status

import (
	"encoding/json"
	"strings"
)

// Container is the part of a `docker container inspect` entry that the status
// code reads.
type Container struct {
	ID     string          `json:"Id"`
	Name   string          `json:"Name"`
	State  ContainerState  `json:"State"`
	Config ContainerConfig `json:"Config"`
}

// ContainerState is State of a container.
type ContainerState struct {
	Status string           `json:"Status"`
	Health *ContainerHealth `json:"Health"`
}

// ContainerHealth is State.Health of a container, present only when the
// container declares a health check.
type ContainerHealth struct {
	Status string `json:"Status"`
}

// ContainerConfig is Config of a container.
type ContainerConfig struct {
	Labels map[string]string `json:"Labels"`
}

// ContainerStatus is the status string of one container. An exited container
// carries no health part; every other state is paired with its health status,
// or "unknown" when the container has no health check.
func ContainerStatus(container Container) string {
	if container.State.Status == "exited" {
		return "exited"
	}

	health := "unknown"
	if container.State.Health != nil {
		health = container.State.Health.Status
	}

	return container.State.Status + ":" + health
}

// ParseInspectOutput decodes the JSON lines of a
// `docker container inspect ... --format '{{json .}}'` call. One line that is
// not an object discards the whole output, as the PHP helper does.
func ParseInspectOutput(raw string) []Container {
	var containers []Container
	for _, line := range strings.Split(raw, "\n") {
		if line == "" || line == "0" {
			continue
		}

		var container Container
		if err := json.Unmarshal([]byte(line), &container); err != nil {
			return nil
		}
		containers = append(containers, container)
	}

	return containers
}
