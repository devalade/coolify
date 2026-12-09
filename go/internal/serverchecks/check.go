package serverchecks

import (
	"context"
	"encoding/json"
	"strings"
)

// Log drain container check of ServerCheckJob.
const (
	// LogDrainConfigVersion is the configuration version of the running Fluent
	// Bit container. An older label means the container needs a restart.
	LogDrainConfigVersion = "4"
	// LogDrainConfigVersionLabel is the label that holds it.
	LogDrainConfigVersionLabel = "coolify.logDrainConfigVersion"
	// LogDrainContainerName is the container that ships the logs.
	LogDrainContainerName = "/coolify-log-drain"
	// ProxyContainerName is the proxy container of a standalone server.
	ProxyContainerName = "/coolify-proxy"
	// SwarmProxyContainerName is the proxy service of a Swarm manager.
	SwarmProxyContainerName = "coolify-proxy_traefik"
)

// ContainerHealth is the health of a container.
type ContainerHealth struct {
	Status string `json:"Status"`
}

// ContainerState is the state block of a container.
type ContainerState struct {
	Status string           `json:"Status"`
	Health *ContainerHealth `json:"Health"`
}

// ContainerConfig is the config block of a container.
type ContainerConfig struct {
	Labels map[string]string `json:"Labels"`
}

// ContainerSpec is the spec block of a Swarm service.
type ContainerSpec struct {
	Name   string            `json:"Name"`
	Labels map[string]string `json:"Labels"`
}

// Container is the part of `docker container inspect` that the checks read.
type Container struct {
	Name         string           `json:"Name"`
	RestartCount int              `json:"RestartCount"`
	State        *ContainerState  `json:"State"`
	Config       *ContainerConfig `json:"Config"`
	Spec         *ContainerSpec   `json:"Spec"`
}

// Status is the container state, or an empty string when Docker printed none.
func (c Container) Status() string {
	if c.State == nil {
		return ""
	}

	return c.State.Status
}

// Labels are the labels of the container, from the place each mode stores them.
func (c Container) Labels(swarm bool) map[string]string {
	if swarm && c.Spec != nil {
		return c.Spec.Labels
	}
	if c.Config != nil {
		return c.Config.Labels
	}

	return nil
}

// ContainersCommands read every container of the server as one JSON object per
// line, bounded like getContainers(). A Swarm manager needs the service list
// as a second call for the replica counts.
func ContainersCommands(swarm bool) []string {
	if swarm {
		return []string{
			remoteCommandWithTimeout(`docker service inspect $(`+remoteCommandWithTimeout("docker service ls -q", 10)+`) --format '{{json .}}'`, 15),
			remoteCommandWithTimeout(`docker service ls --format '{{json .}}'`, 20),
		}
	}

	return []string{remoteCommandWithTimeout(`docker container inspect $(`+remoteCommandWithTimeout("docker container ls -aq", 10)+`) --format '{{json .}}'`, 15)}
}

// ParseContainers reads the output of ContainersCommand. One unreadable line
// makes the whole snapshot unusable, as format_docker_command_output_to_json
// returns an empty collection then.
func ParseContainers(output string) ([]Container, error) {
	containers := []Container{}
	for _, line := range strings.Split(output, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var container Container
		if err := json.Unmarshal([]byte(line), &container); err != nil {
			return nil, err
		}
		containers = append(containers, container)
	}

	return containers, nil
}

// CheckOptions are the stored flags of a server that the check reads.
type CheckOptions struct {
	ServerUUID                string
	IsSwarm                   bool
	IsSwarmWorker             bool
	IsBuildServer             bool
	CanDeploy                 bool
	SentinelEnabled           bool
	FluentBitLogDrainEnabled  bool
	ProxyType                 string
	ProxyForceStop            bool
	ProxyTransitionInProgress bool
	// ProxyShouldStart is CheckProxy, which owns the proxy configuration and
	// belongs to E-14. A nil value never starts the proxy here.
	ProxyShouldStart func(ctx context.Context) (bool, error)
	// LogDrainOutdated reports whether a running log drain container has an old
	// configuration version and no other check claimed its refresh.
	LogDrainOutdated func(serverUUID string, labels map[string]string) bool
}

// CheckPlan is what ServerCheckJob found and what the caller must do.
type CheckPlan struct {
	Containers     []Container
	ProxyContainer *Container
	ProxyStatus    string
	StartSentinel  bool
	StartLogDrain  bool
	StartProxy     bool
}

// ShouldCheckContainers reports whether the server has containers to sync. A
// build server and a Swarm worker have none.
func ShouldCheckContainers(isSwarmWorker, isBuildServer bool) bool {
	return !isBuildServer && !isSwarmWorker
}

// ShouldMarkResourcesExited reports whether a failed functional check must mark
// the resources exited. The connection check owns reachability, so only a
// server that is already stored as unreachable is marked here.
func ShouldMarkResourcesExited(isFunctional, isReachable bool) bool {
	return !isFunctional && !isReachable
}

// CheckContainers runs the container part of ServerCheckJob and returns what
// the caller must do.
func CheckContainers(ctx context.Context, exec Executor, options CheckOptions) (CheckPlan, error) {
	plan := CheckPlan{}
	commands := ContainersCommands(options.IsSwarm)
	output, err := exec.Execute(ctx, commands[:1], ExecOptions{})
	if err != nil {
		// The PHP helper ignores a failed inspect and continues with an empty
		// snapshot, so the rest of the check (Sentinel, log drain, proxy) still
		// runs.
		output = ""
	}
	containers, err := ParseContainers(output)
	if err != nil {
		containers = []Container{}
	}
	if options.IsSwarm && len(commands) > 1 {
		replicas, replicaErr := exec.Execute(ctx, commands[1:], ExecOptions{})
		if replicaErr == nil {
			applySwarmReplicas(containers, replicas)
		}
	}
	plan.Containers = containers

	if options.SentinelEnabled {
		plan.StartSentinel = true
	}

	if options.FluentBitLogDrainEnabled {
		plan.StartLogDrain = logDrainNeedsStart(containers, options)
	}

	if options.ProxyType != "" && options.ProxyType != "NONE" && !options.ProxyForceStop && !options.ProxyTransitionInProgress && options.CanDeploy {
		plan.ProxyContainer = findProxyContainer(containers, options.IsSwarm)
		if plan.ProxyContainer == nil {
			if options.ProxyShouldStart != nil {
				shouldStart, startErr := options.ProxyShouldStart(ctx)
				if startErr != nil {
					return plan, startErr
				}
				plan.StartProxy = shouldStart
			}
		} else {
			plan.ProxyStatus = plan.ProxyContainer.Status()
		}
	}

	return plan, nil
}

func findProxyContainer(containers []Container, swarm bool) *Container {
	for index := range containers {
		container := &containers[index]
		if swarm {
			if container.Spec != nil && container.Spec.Name == SwarmProxyContainerName {
				return container
			}

			continue
		}
		if container.Name == ProxyContainerName {
			return container
		}
	}

	return nil
}

func logDrainNeedsStart(containers []Container, options CheckOptions) bool {
	for index := range containers {
		container := containers[index]
		if container.Name != LogDrainContainerName {
			continue
		}
		if container.Status() != "running" {
			return true
		}
		if options.LogDrainOutdated != nil {
			return options.LogDrainOutdated(options.ServerUUID, container.Labels(false))
		}

		return false
	}

	return true
}

// swarmService is the part of `docker service ls` that adjusts the state of a
// service container.
type swarmService struct {
	Name     string `json:"Name"`
	Replicas string `json:"Replicas"`
}

// applySwarmReplicas marks a service container running only when all its
// replicas run, as getContainers does for a Swarm manager.
func applySwarmReplicas(containers []Container, output string) {
	services, err := ParseSwarmServices(output)
	if err != nil {
		return
	}
	for index := range containers {
		container := &containers[index]
		if container.Spec == nil {
			continue
		}
		for _, service := range services {
			if container.Spec.Name != service.Name {
				continue
			}
			running, total, ok := strings.Cut(service.Replicas, "/")
			status := "starting"
			health := "unhealthy"
			if ok && running == total {
				status = "running"
				health = "healthy"
			}
			container.State = &ContainerState{
				Status: status,
				Health: &ContainerHealth{Status: health},
			}
		}
	}
}

// ParseSwarmServices reads the JSON lines of `docker service ls`.
func ParseSwarmServices(output string) ([]swarmService, error) {
	services := []swarmService{}
	for _, line := range strings.Split(output, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var service swarmService
		if err := json.Unmarshal([]byte(line), &service); err != nil {
			return nil, err
		}
		services = append(services, service)
	}

	return services, nil
}
