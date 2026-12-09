package deploy

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// E-05: starting a Compose project. `docker compose up` would give a recreated
// container the volume of the old container at each path that the image
// declares with VOLUME, so a volume that the user deleted in Coolify comes
// back. Those containers are removed first.

// e05StartComposeServices is start_docker_compose_services() for the default
// start command without a preserved repository.
func (e *Engine) e05StartComposeServices(ctx context.Context) error {
	if err := e.e05RemoveContainersWithRemovedVolumes(ctx); err != nil {
		return err
	}

	command := e.coolifyVariables + " docker compose"
	command += " --env-file " + e.workdir + "/.env"
	command += " --project-name " + e.e05ProjectName() + " --project-directory " + e.workdir +
		" -f " + e.e05ComposePath() + " up -d"
	if _, err := e.runOne(ctx, e01ExecuteInDocker(e.Deployment.UUID, command)); err != nil {
		return fmt.Errorf("start the Compose services: %w", err)
	}

	return e.writeDeploymentConfigurations(ctx)
}

// e05RemoveContainersWithRemovedVolumes is remove_containers_with_removed_volumes().
func (e *Engine) e05RemoveContainersWithRemovedVolumes(ctx context.Context) error {
	output, err := e.runOne(ctx, e05ComposeProjectMountsCommand(e.e05ProjectName()))
	if err != nil {
		return nil
	}
	services, _ := e.e05State().parsed["services"].(map[string]any)
	containers := e05ContainersWithRemovedVolumes(output, services, e.App.UUID, e.e05State().storageNames)
	names := make([]string, 0, len(containers))
	for name := range containers {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, containerName := range names {
		volumeName := containers[containerName]
		e.log("Removing container " + containerName + ", so that it does not keep the deleted volume " + volumeName + ".")
		if _, err := e.runOne(ctx, "docker stop "+e01EscapeShellValue(containerName)); err != nil {
			continue
		}
		if err := e.removeContainerWithTimeout(ctx, containerName); err != nil {
			return err
		}
	}

	return nil
}

// e05ComposeProjectMountsCommand is composeProjectMountsCommand().
func e05ComposeProjectMountsCommand(projectName string) string {
	format := `{"name":{{json .Name}},"service":{{json (index .Config.Labels "com.docker.compose.service")}},"imageVolumes":{{json .Config.Volumes}},"mounts":{{json .Mounts}}}`

	return "docker ps -aq --filter " + e01EscapeShellValue("label=com.docker.compose.project="+projectName) +
		" | xargs -r docker inspect --format " + e01EscapeShellValue(format) + " 2>/dev/null || true"
}

// e05ContainersWithRemovedVolumes is composeContainersWithRemovedVolumes():
// containers that would get a volume the resource no longer has.
func e05ContainersWithRemovedVolumes(projectMounts string, composeServices map[string]any, uuid string, storageNames []string) map[string]string {
	normalize := func(path string) string {
		trimmed := strings.TrimRight(path, "/")
		if trimmed == "" {
			return "/"
		}

		return trimmed
	}
	containers := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(projectMounts), "\n") {
		var container map[string]any
		if json.Unmarshal([]byte(strings.TrimSpace(line)), &container) != nil {
			continue
		}
		service, _ := container["service"].(string)
		definition, _ := composeServices[service].(map[string]any)
		if service == "" || definition == nil {
			continue
		}
		targets, usable := e05ServiceVolumeTargets(definition["volumes"])
		if !usable {
			continue
		}
		imageVolumes := []string{}
		if volumes, ok := container["imageVolumes"].(map[string]any); ok {
			for path := range volumes {
				imageVolumes = append(imageVolumes, normalize(path))
			}
		}
		mounts, _ := container["mounts"].([]any)
		for _, entry := range mounts {
			mount, _ := entry.(map[string]any)
			name, _ := mount["Name"].(string)
			path := normalize(e05String(mount["Destination"]))
			if mount["Type"] != "volume" || !strings.HasPrefix(name, uuid+"_") ||
				e01ContainsString(storageNames, name) || !e01ContainsString(imageVolumes, path) ||
				e01ContainsString(targets, path) {
				continue
			}
			containerName := strings.TrimLeft(e05String(container["name"]), "/")
			if containerName == "" {
				continue
			}
			if _, exists := containers[containerName]; !exists {
				containers[containerName] = name
			}
		}
	}

	return containers
}

// e05ServiceVolumeTargets is composeServiceVolumeTargets(): the container paths
// of the volumes of a service, or false when one is not literal.
func e05ServiceVolumeTargets(volumes any) ([]string, bool) {
	list, _ := volumes.([]any)
	targets := []string{}
	for _, entry := range list {
		target := ""
		if mapping, ok := entry.(map[string]any); ok {
			target, _ = mapping["target"].(string)
		} else {
			text, _ := entry.(string)
			parts := strings.Split(text, ":")
			if len(parts) > 1 && e05IsVolumeMode(parts[len(parts)-1]) {
				parts = parts[:len(parts)-1]
			}
			if len(parts) > 0 {
				target = parts[len(parts)-1]
			}
		}
		if !strings.HasPrefix(target, "/") {
			return nil, false
		}
		trimmed := strings.TrimRight(target, "/")
		if trimmed == "" {
			trimmed = "/"
		}
		targets = append(targets, trimmed)
	}

	return targets, true
}

func e05IsVolumeMode(value string) bool {
	if value == "" {
		return false
	}
	for _, char := range value {
		switch {
		case char >= 'a' && char <= 'z':
		case char >= 'A' && char <= 'Z':
		case char == ',':
		default:
			return false
		}
	}

	return true
}

func e05String(value any) string {
	text, _ := value.(string)

	return text
}

// e05CreateProjectNetwork is the network command of deploy_docker_compose_buildpack():
// the Compose project gets its own attachable network, and the proxy joins it.
func (e *Engine) e05CreateProjectNetwork(ctx context.Context) error {
	network := e.e05ProjectName()
	safe := e01EscapeShellValue(network)
	if _, err := e.runOne(ctx, "docker network inspect "+safe+" >/dev/null 2>&1 || docker network create --attachable "+safe+" >/dev/null || true"); err != nil {
		return fmt.Errorf("create the network %s: %w", network, err)
	}
	if _, err := e.runOne(ctx, e01ProxyConnectCommand(network)); err != nil {
		return fmt.Errorf("connect the proxy to the network %s: %w", network, err)
	}

	return nil
}
