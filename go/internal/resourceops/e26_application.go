package resourceops

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"app/internal/docker"
)

// DeleteRemote is DeleteResourceJob's application branch: cancel (outside),
// stop the containers of the application and its previews, then remove the
// configuration folders, the volumes and the proxy network. A server that does
// not answer does not stop the delete, as PHP logs the failure and continues.
func (t *ApplicationTarget) DeleteRemote(ctx context.Context, transport Transport, options Options) error {
	if t.Preview != nil {
		t.deletePreview(ctx, transport)

		return nil
	}
	if transport == nil {
		return nil
	}

	servers := make([]Server, 0, 1+len(t.AdditionalServers))
	servers = append(servers, t.Server)
	servers = append(servers, t.AdditionalServers...)
	for _, server := range servers {
		if !server.IsFunctional {
			continue
		}
		if server.IsSwarm {
			// A swarm server removes the stack instead of listing containers.
			_, _ = transport.Run(ctx, []string{"docker stack rm " + docker.EscapeShellValue(t.UUID)})

			continue
		}
		containers, err := e26ApplicationContainers(ctx, transport, server, t.UUID, 0, true)
		if err != nil {
			continue
		}
		for _, container := range containers {
			lines := []string{docker.DockerStopCommand(t.gracePeriod(), docker.EscapeShellValue(container), server.DockerVersion)}
			lines = append(lines, "docker rm -f "+docker.EscapeShellValue(container))
			_, _ = transport.Run(ctx, lines)
		}
		// StopApplication removes the networks of a Compose application before
		// the delete removes them again.
		if t.BuildPack == string(BuildPackDockerCompose) {
			_ = e26DeleteConnectedNetworks(ctx, transport, t.UUID)
		}
	}

	if options.DeleteConfigurations {
		_ = t.deleteConfigurations(ctx, transport)
	}
	if options.DeleteVolumes {
		_ = t.deleteVolumes(ctx, transport)
	}
	if options.DeleteConnectedNetworks {
		_ = e26DeleteConnectedNetworks(ctx, transport, t.UUID)
	}

	return nil
}

// BuildPackDockerCompose is the build pack whose stop removes the networks.
const BuildPackDockerCompose = "dockercompose"

func (t *ApplicationTarget) gracePeriod() int {
	if t.StopGracePeriodSeconds < 1 || t.StopGracePeriodSeconds > 3600 {
		return 30
	}

	return t.StopGracePeriodSeconds
}

// deleteConfigurations removes the folder of the application and of every
// preview, including the trashed ones.
func (t *ApplicationTarget) deleteConfigurations(ctx context.Context, transport Transport) error {
	// A uuid such as ".." would point the folder at its parent.
	if !e26UUIDPattern.MatchString(t.UUID) {
		return nil
	}

	workdirs := make([]string, 0, 1+len(t.Previews))
	workdirs = append(workdirs, ApplicationWorkdir(t.UUID))
	for _, preview := range t.Previews {
		workdirs = append(workdirs, ApplicationDeploymentWorkdir(t.UUID, preview.PullRequestID))
	}
	_, err := transport.Run(ctx, []string{"rm -rf " + e26Quoted(workdirs)})

	return err
}

// deleteVolumes removes every volume of the application that another resource
// does not share.
func (t *ApplicationTarget) deleteVolumes(ctx context.Context, transport Transport) error {
	for _, storage := range t.PersistentStorages {
		if storage.SharedWithAnotherResource {
			continue
		}
		if _, err := transport.Run(ctx, []string{"docker volume rm -f " + docker.EscapeShellValue(storage.Name)}); err != nil {
			return err
		}
	}

	return nil
}

// deletePreview is DeleteResourceJob::deleteApplicationPreview() and the remote
// half of ApplicationPreview::forceDeleting(): stop the containers of the pull
// request, remove its folder, then its volumes.
func (t *ApplicationTarget) deletePreview(ctx context.Context, transport Transport) {
	preview := t.Preview
	if transport == nil {
		return
	}
	server := t.Server
	if !server.IsFunctional {
		return
	}

	if server.IsSwarm {
		_, _ = transport.Run(ctx, []string{"docker stack rm " + docker.EscapeShellValue(e26PreviewStackName(t.UUID, preview.PullRequestID))})
	} else {
		containers, err := e26ApplicationContainers(ctx, transport, server, t.UUID, preview.PullRequestID, false)
		if err == nil && len(containers) > 0 {
			names := make([]string, 0, len(containers))
			for _, container := range containers {
				names = append(names, strings.ReplaceAll(container, "/", ""))
			}
			quoted := e26Quoted(names)
			lines := []string{
				docker.DockerStopCommand(30, quoted, server.DockerVersion),
				"docker rm -f " + quoted,
			}
			_, _ = transport.Run(ctx, lines)
		}
	}

	if preview.PullRequestID != 0 {
		// Older versions wrote the Compose file of a preview to the folder of
		// the application.
		lines := []string{
			"rm -rf " + docker.EscapeShellValue(ApplicationDeploymentWorkdir(t.UUID, preview.PullRequestID)),
			"rm -f " + docker.EscapeShellValue(ApplicationWorkdir(t.UUID)+"/docker-compose-pr-"+strconv.Itoa(preview.PullRequestID)+".yaml"),
		}
		_, _ = transport.Run(ctx, lines)
	}

	if t.BuildPack == BuildPackDockerCompose {
		e26DeletePreviewComposeNetwork(ctx, transport, t.UUID, preview)
	} else {
		for _, storage := range t.PersistentStorages {
			if storage.HostPath != nil || !storage.IsPreviewSuffixEnabled {
				continue
			}
			volume := storage.Name + "-pr-" + strconv.Itoa(preview.PullRequestID)
			if _, err := transport.Run(ctx, []string{"docker volume rm -f " + docker.EscapeShellValue(volume)}); err != nil {
				// A volume that Docker does not know is already gone.
				if !strings.Contains(strings.ToLower(err.Error()), "not found") {
					return
				}
			}
		}
	}
}

func e26PreviewStackName(uuid string, pullRequestID int) string {
	return uuid + "-" + strconv.Itoa(pullRequestID)
}

// e26DeletePreviewComposeNetwork removes the network of a Compose preview when
// only the proxy still uses it.
func e26DeletePreviewComposeNetwork(ctx context.Context, transport Transport, uuid string, preview *Preview) {
	for _, volume := range preview.ComposeVolumeNames {
		_, _ = transport.Run(ctx, []string{"docker volume rm -f " + docker.EscapeShellValue(volume)})
	}
	network := e26PreviewStackName(uuid, preview.PullRequestID)
	output, err := transport.Run(ctx, []string{"docker network inspect --format '{{json .Containers}}' " + docker.EscapeShellValue(network)})
	if err != nil {
		// The network does not exist or its state is not known.
		return
	}
	containers := map[string]struct {
		Name string `json:"Name"`
	}{}
	if err := json.Unmarshal([]byte(output), &containers); err != nil {
		return
	}
	for _, container := range containers {
		if container.Name != "coolify-proxy" {
			return
		}
	}
	_, _ = transport.Run(ctx, []string{"docker network disconnect " + network + " coolify-proxy"})
	_, _ = transport.Run(ctx, []string{"docker network rm " + network})
}

// e26DeleteConnectedNetworks is Application::deleteConnectedNetworks() and
// Service::deleteConnectedNetworks().
func e26DeleteConnectedNetworks(ctx context.Context, transport Transport, uuid string) error {
	if _, err := transport.Run(ctx, []string{"docker network disconnect " + uuid + " coolify-proxy"}); err != nil {
		return err
	}
	_, err := transport.Run(ctx, []string{"docker network rm " + uuid})

	return err
}

// e26ApplicationContainers is getCurrentApplicationContainerStatus(): the
// containers of the application, filtered by pull request. pullRequestID 0 with
// includePullRequests keeps the base deployment and every preview; another id
// keeps only the containers of that preview. Each container appears once.
func e26ApplicationContainers(ctx context.Context, transport Transport, server Server, uuid string, pullRequestID int, includePullRequests bool) ([]string, error) {
	commands := docker.DockerPsByOwnerCommands("application", uuid, nil, "{{json .}}", true, nil)
	output, err := transport.Run(ctx, commands)
	if err != nil {
		return nil, err
	}

	seen := map[string]bool{}
	names := []string{}
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r\n", "\n"), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		container := map[string]any{}
		if err := json.Unmarshal([]byte(line), &container); err != nil {
			return nil, nil
		}
		labels := e26ContainerLabels(container["Labels"])
		rawPullRequest, hasPullRequest := labels["coolify.pullRequestId"]
		pullRequest, _ := strconv.Atoi(rawPullRequest)
		isBase := !hasPullRequest || pullRequest == 0

		if pullRequestID != 0 && isBase {
			continue
		}
		if !isBase && !includePullRequests && pullRequest != pullRequestID {
			continue
		}

		id, _ := container["ID"].(string)
		if id != "" && seen[id] {
			continue
		}
		seen[id] = true
		if name, ok := container["Names"].(string); ok {
			names = append(names, name)
		}
	}

	return names, nil
}

func e26ContainerLabels(raw any) map[string]string {
	text, ok := raw.(string)
	if !ok {
		return nil
	}
	labels := map[string]string{}
	for _, entry := range strings.Split(text, ",") {
		parts := strings.SplitN(entry, "=", 2)
		if len(parts) != 2 {
			continue
		}
		labels[parts[0]] = parts[1]
	}

	return labels
}
