package status

import "strings"

// AggregateFromStrings aggregates status strings into one status.
//
// The state machine, highest priority first: degraded, restarting, running with
// an exited sibling, running with a starting sibling, running (by health), dead,
// paused, starting, exited.
//
// maxRestartCount is validated but not consulted: the PHP resolver never
// branches on it. Crash-loop detection lives in EvaluateRestartCount.
func AggregateFromStrings(containerStatuses []string, maxRestartCount int, preserveRestarting bool) string {
	if maxRestartCount < 0 {
		maxRestartCount = 0
	}

	if len(containerStatuses) == 0 {
		return "exited"
	}

	var flags p14Flags
	for _, status := range containerStatuses {
		switch {
		case strings.Contains(status, "degraded"):
			flags.degraded = true
			if strings.Contains(status, "unhealthy") {
				flags.unhealthy = true
			}
		case strings.Contains(status, "restarting"):
			flags.restarting = true
		case strings.Contains(status, "running"):
			flags.running = true
			if strings.Contains(status, "unhealthy") {
				flags.unhealthy = true
			}
			if strings.Contains(status, "unknown") {
				flags.unknown = true
			}
			if strings.Contains(status, "starting") {
				flags.healthStarting = true
			}
		case strings.Contains(status, "exited"):
			flags.exited = true
		case strings.Contains(status, "created") || strings.Contains(status, "starting"):
			flags.starting = true
		case strings.Contains(status, "paused"):
			flags.paused = true
		case strings.Contains(status, "dead") || strings.Contains(status, "removing"):
			flags.dead = true
		}
	}

	return p14ResolveStatus(flags, preserveRestarting)
}

// AggregateFromContainers aggregates inspected containers into one status.
// Unlike the string form it has no degraded state: the flag only exists for the
// statuses other resources already aggregated.
func AggregateFromContainers(containers []Container, maxRestartCount int, preserveRestarting bool) string {
	if maxRestartCount < 0 {
		maxRestartCount = 0
	}

	if len(containers) == 0 {
		return "exited"
	}

	var flags p14Flags
	for _, container := range containers {
		state := container.State.Status
		if state == "" {
			state = "exited"
		}

		var health string
		if container.State.Health != nil {
			health = container.State.Health.Status
		}

		switch {
		case state == "restarting":
			flags.restarting = true
		case state == "running":
			flags.running = true
			switch {
			case health == "unhealthy":
				flags.unhealthy = true
			case health == "starting":
				flags.healthStarting = true
			case health == "":
				flags.unknown = true
			}
		case state == "exited":
			flags.exited = true
		case state == "created" || state == "starting":
			flags.starting = true
		case state == "paused":
			flags.paused = true
		case state == "dead" || state == "removing":
			flags.dead = true
		}
	}

	return p14ResolveStatus(flags, preserveRestarting)
}

// AggregateForCompose aggregates the statuses of one Compose-based resource
// (an application, a service application, or a service database). Containers the
// Compose file excludes from health checks are ignored; when every container is
// excluded, the result keeps its state and gets the :excluded suffix.
//
// containerStatuses is keyed by Compose service name.
func AggregateForCompose(containerStatuses map[string]string, dockerComposeRaw *string, maxRestartCount int) string {
	excluded := ExcludedContainersFromDockerCompose(dockerComposeRaw)
	relevant := make([]string, 0, len(containerStatuses))
	for name, status := range containerStatuses {
		if p14Contains(excluded, name) {
			continue
		}
		relevant = append(relevant, status)
	}

	if len(relevant) == 0 {
		statuses := make([]string, 0, len(containerStatuses))
		for _, status := range containerStatuses {
			statuses = append(statuses, status)
		}

		return CalculateExcludedStatusFromStrings(statuses)
	}

	return AggregateFromStrings(relevant, maxRestartCount, true)
}

// p14Flags are the container states one aggregation observes.
type p14Flags struct {
	running        bool
	restarting     bool
	unhealthy      bool
	unknown        bool
	healthStarting bool
	exited         bool
	starting       bool
	paused         bool
	dead           bool
	degraded       bool
}

// p14ResolveStatus is the priority-based state machine. A restarting container
// is reported as "restarting:unknown" for one sub-resource, and as "degraded"
// for the whole stack.
func p14ResolveStatus(flags p14Flags, preserveRestarting bool) string {
	if flags.degraded {
		return "degraded:unhealthy"
	}

	if flags.restarting {
		if preserveRestarting {
			return "restarting:unknown"
		}

		return "degraded:unhealthy"
	}

	if flags.running && flags.exited {
		return "degraded:unhealthy"
	}

	if flags.running && flags.starting {
		return "starting:unknown"
	}

	if flags.running {
		switch {
		case flags.unhealthy:
			return "running:unhealthy"
		case flags.healthStarting:
			return "running:starting"
		case flags.unknown:
			return "running:unknown"
		default:
			return "running:healthy"
		}
	}

	if flags.dead {
		return "degraded:unhealthy"
	}

	if flags.paused {
		return "paused:unknown"
	}

	if flags.starting {
		return "starting:unknown"
	}

	return "exited"
}

func p14Contains(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}

	return false
}
