package scheduledjobs

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"app/internal/docker"
)

// Run executes one user cron task: it finds the container the task names (or
// the one serving the application), runs the command there, and returns its
// output. It is the Go port of ScheduledTaskJob::handle() without the database,
// notifications, or queue bookkeeping.
func Run(ctx context.Context, transport Transport, spec Spec) (Result, error) {
	containers, err := runningContainers(ctx, transport, spec)
	if err != nil {
		return Result{}, err
	}

	result := Result{Containers: containers}
	if len(containers) == 0 {
		result.Skipped = true

		return result, nil
	}

	if len(containers) > 1 && strings.TrimSpace(spec.Task.Container) == "" {
		return result, ErrMultipleContainers
	}

	for _, container := range containers {
		if len(containers) == 1 || j02ContainerMatches(container, spec.Task.Container, spec.Resource.UUID) {
			output, err := runInContainer(ctx, transport, spec, container)
			if err != nil {
				return result, err
			}
			result.Output = spec.Secrets.Redact(output)

			return result, nil
		}
	}

	return result, &NonReportableError{
		Message: "ScheduledTaskJob failed: No valid container was found. Is the container name correct?",
	}
}

// runningContainers lists the containers of the resource that are running.
func runningContainers(ctx context.Context, transport Transport, spec Spec) ([]string, error) {
	switch spec.Resource.Kind {
	case ResourceService:
		names := make([]string, 0, len(spec.Resource.Containers))
		for _, name := range spec.Resource.Containers {
			if strings.TrimSpace(name) != "" {
				names = append(names, name)
			}
		}

		return names, nil
	case ResourceApplication:
		return applicationContainers(ctx, transport, spec)
	}

	return nil, fmt.Errorf("ScheduledTaskJob failed: the resource kind %q is not supported.", spec.Resource.Kind)
}

// applicationContainers is getCurrentApplicationContainerStatus() with pull
// request 0: the running base containers of an application, then the one that
// serves traffic for a build pack with a single container.
func applicationContainers(ctx context.Context, transport Transport, spec Spec) ([]string, error) {
	commands := docker.DockerPsByOwnerCommands(ResourceApplication, spec.Resource.UUID, nil, "{{json .}}", true, nil)
	output, err := transport.Run(ctx, commands, ExecOptions{})
	if err != nil {
		return nil, fmt.Errorf("list the containers of application %s: %w", spec.Resource.UUID, err)
	}

	containers := j02DockerContainers(output)
	running := make([]map[string]any, 0, len(containers))
	for _, container := range containers {
		if j02String(container["State"]) == "running" {
			running = append(running, container)
		}
	}

	names := j02ContainerNames(running)
	namesExactly := strings.TrimSpace(spec.Task.Container) != "" && j02ContainsString(names, spec.Task.Container)
	if spec.Resource.BuildPack != DockerComposeBuildPack && !namesExactly {
		// Compose runs one container per service and the task names which
		// one; any other build pack serves from a single container, even
		// while a rolling update keeps two running.
		serving := docker.SelectServingContainer(running)
		if serving == nil {
			return nil, nil
		}
		names = j02ContainerNames([]map[string]any{serving})
	}

	return names, nil
}

// runInContainer runs the task command in one container. The wrapper limits the
// output like boundedTaskCommand() does in PHP, so a command that prints
// without end cannot fill the disk or the execution row.
func runInContainer(ctx context.Context, transport Transport, spec Spec, container string) (string, error) {
	dockerCommand := "docker"
	if spec.Server.NonRoot() {
		dockerCommand = "sudo docker"
	}
	command := dockerCommand + " exec " + docker.EscapeShellValue(container) + " " + spec.Task.Command

	return transport.Run(ctx, []string{j02BoundedCommand(command)}, ExecOptions{
		Timeout:             spec.Task.Timeout,
		NoSudo:              true,
		DisableMultiplexing: true,
	})
}

// j02BoundedCommand is ScheduledTaskJob::boundedTaskCommand().
func j02BoundedCommand(command string) string {
	readLimit := MaxOutputSizeBytes + 1

	return fmt.Sprintf(
		"output_file=$(mktemp); trap 'rm -f \"$output_file\"' EXIT; set +e; set -o pipefail; %s 2>&1 | { head -c %d > \"$output_file\"; cat > /dev/null; }; exit_code=${PIPESTATUS[0]}; if [ \"$(wc -c < \"$output_file\")\" -gt %d ]; then truncate -s %d \"$output_file\"; printf '\n\n[... Output truncated at 5MB limit ...]' >> \"$output_file\"; fi; if [ \"$exit_code\" -eq 0 ]; then cat \"$output_file\"; else cat \"$output_file\" >&2; fi; exit $exit_code",
		command,
		readLimit,
		MaxOutputSizeBytes,
		MaxOutputSizeBytes,
	)
}

// j02DockerContainers is format_docker_command_output_to_json(): one JSON
// object per line, each container once, and an empty list when a line does not
// parse.
func j02DockerContainers(output string) []map[string]any {
	containers := []map[string]any{}
	seen := map[string]bool{}
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r\n", "\n"), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var container map[string]any
		if err := json.Unmarshal([]byte(line), &container); err != nil {
			return []map[string]any{}
		}
		if !j02BaseContainer(container) {
			continue
		}
		id := j02String(container["ID"])
		if id != "" && seen[id] {
			continue
		}
		seen[id] = true
		containers = append(containers, container)
	}

	return containers
}

// j02BaseContainer keeps a container of the base deployment: pull request 0 or
// no pull request label. The task runs against the base deployment only.
func j02BaseContainer(container map[string]any) bool {
	labels := j02String(container["Labels"])
	index := strings.Index(labels, "coolify.pullRequestId=")
	if index < 0 {
		return true
	}
	rest := labels[index+len("coolify.pullRequestId="):]
	for _, char := range rest {
		if char < '0' || char > '9' {
			break
		}
		if char != '0' {
			return false
		}
	}

	return true
}

func j02ContainerNames(containers []map[string]any) []string {
	names := make([]string, 0, len(containers))
	for _, container := range containers {
		name := strings.ReplaceAll(j02String(container["Names"]), "/", "")
		if name != "" {
			names = append(names, name)
		}
	}

	return names
}

func j02ContainerMatches(name, wanted, resourceUUID string) bool {
	if wanted == "" {
		return false
	}

	return name == wanted || strings.HasPrefix(name, wanted+"-"+resourceUUID)
}

func j02ContainsString(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}

	return false
}

func j02String(value any) string {
	text, _ := value.(string)

	return text
}
