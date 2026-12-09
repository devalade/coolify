package serviceops

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"app/internal/docker"
	"app/internal/proxy"
)

// StartOptions select the start behavior of the UI.
type StartOptions struct {
	// PullLatestImages runs `docker compose pull` before the containers start.
	PullLatestImages bool
	// StopBeforeStart stops the running containers after Compose has every
	// image, so a failed pull leaves the service running. A restart sets it.
	StopBeforeStart bool
}

// StartResult reports what a start read back or changed on the server.
type StartResult struct {
	// Containers is the container status output that the status refresh read
	// back, empty when the server returned no container.
	Containers string
	// PartUUIDs are the uuids of the service parts after the parse. The golden
	// test normalizes the uuids of a first parse.
	PartUUIDs []string
}

// Start starts a service stack: it parses the compose file, writes the
// configuration files, pulls when asked, creates the stack network, recreates
// the containers and refreshes their status.
func Start(ctx context.Context, transport Transport, service *Service, options StartOptions) (StartResult, error) {
	if service.Server.Swarm {
		return StartResult{}, fmt.Errorf("service %s runs on a Swarm server", service.UUID)
	}

	prepared, err := e13Parse(service)
	if err != nil {
		return StartResult{}, err
	}

	if err := e13SaveComposeConfigs(ctx, transport, service, prepared); err != nil {
		return StartResult{}, err
	}

	workdir := service.Workdir()
	commands := []string{
		"echo 'Saved configuration files to " + workdir + ".'",
		"touch " + workdir + "/.env",
	}
	prefix := e13ProxyPrefix(service.Server)

	composeCommand := e13ComposeCommand(service, prefix)
	if options.PullLatestImages {
		commands = append(commands, "echo 'Pulling images.'", composeCommand+" pull < /dev/null")
	}

	if e13HasNetworks(prepared) {
		commands = append(commands,
			"echo 'Creating Docker network.'",
			"docker network inspect "+service.UUID+" >/dev/null 2>&1 || docker network create --attachable "+service.UUID,
		)
	}

	if options.StopBeforeStart && !options.PullLatestImages {
		commands = append(commands, e13StopAfterImageCheckCommands(service, prepared, composeCommand)...)
	} else {
		removedVolumes, err := e13RemovedVolumeCommands(ctx, transport, service, prepared)
		if err != nil {
			return StartResult{}, err
		}
		commands = append(commands, removedVolumes...)
	}

	commands = append(commands, "echo Starting service.")
	if service.ConnectToDockerNetwork {
		commands = append(commands, composeCommand+" up -d --remove-orphans --force-recreate --build --no-start < /dev/null")
		commands = append(commands, e13PredefinedNetworkConnectCommands(service, prepared)...)
		commands = append(commands, composeCommand+" start < /dev/null")
	} else {
		commands = append(commands, composeCommand+" up -d --remove-orphans --force-recreate --build < /dev/null")
	}
	commands = append(commands, e13ProxyNetworkConnect(service.UUID))
	commands = append(commands, e13LogDrainNetworkConnectCommands(service)...)

	if _, err := transport.Run(ctx, commands); err != nil {
		return StartResult{}, fmt.Errorf("start service %s: %w", service.UUID, err)
	}

	result, err := e13RefreshStatus(ctx, transport, service)
	if err != nil {
		return StartResult{}, err
	}
	result.PartUUIDs = prepared.partUUIDs

	return result, nil
}

// e13SaveComposeConfigs writes the Compose file and the .env file into the
// configuration directory, as saveComposeConfigs() does.
func e13SaveComposeConfigs(ctx context.Context, transport Transport, service *Service, prepared *prepared) error {
	workdir := service.Workdir()
	if _, err := transport.Run(ctx, []string{"mkdir -p " + workdir}); err != nil {
		return fmt.Errorf("create the configuration directory of service %s: %w", service.UUID, err)
	}

	if err := transport.WriteFile(ctx, workdir+"/docker-compose.yml", prepared.compose); err != nil {
		return fmt.Errorf("write the compose file of service %s: %w", service.UUID, err)
	}

	tempName, err := e13NewEnvTempName()
	if err != nil {
		return err
	}
	environmentFile := workdir + "/" + tempName + ".env.tmp"
	if err := transport.WriteFile(ctx, environmentFile, e13EnvironmentFile(service, prepared.env)); err != nil {
		return fmt.Errorf("write the environment file of service %s: %w", service.UUID, err)
	}

	if _, err := transport.Run(ctx, []string{"mv " + environmentFile + " " + workdir + "/.env"}); err != nil {
		return fmt.Errorf("write the environment file of service %s: %w", service.UUID, err)
	}

	return nil
}

// e13StopAfterImageCheckCommands stops the containers only after Compose has
// every image on the server.
func e13StopAfterImageCheckCommands(service *Service, prepared *prepared, composeCommand string) []string {
	containers := make([]string, 0, len(prepared.parts))
	for _, part := range prepared.parts {
		containers = append(containers, service.ContainerName(part))
	}
	if len(containers) == 0 {
		return nil
	}

	commands := []string{
		"echo 'Checking that all images are on the server.'",
		composeCommand + " up --no-start --no-recreate < /dev/null",
		"echo 'Stopping service.'",
	}
	for _, command := range e13StopContainersCommands(containers, service.Server) {
		commands = append(commands, command+" || true")
	}

	return commands
}

// e13RemovedVolumeCommands removes the containers that would keep a volume that
// the user deleted in Coolify.
func e13RemovedVolumeCommands(ctx context.Context, transport Transport, service *Service, prepared *prepared) ([]string, error) {
	projectMounts, err := transport.Run(ctx, []string{docker.ComposeProjectMountsCommand(service.UUID)})
	if err != nil {
		return nil, fmt.Errorf("read the containers of service %s: %w", service.UUID, err)
	}
	if strings.TrimSpace(projectMounts) == "" {
		return nil, nil
	}

	services, _ := prepared.parsed["services"].(map[string]any)
	storageNames := e13StorageNames(service)
	commands := []string{}
	for container, volume := range docker.ComposeContainersWithRemovedVolumes(projectMounts, services, service.UUID, storageNames) {
		commands = append(commands,
			"echo "+docker.EscapeShellValue("Removing container "+container+", so that it does not keep the deleted volume "+volume+"."),
			"docker stop "+docker.EscapeShellValue(container)+" || true",
			docker.RemoveContainerCommand(container),
		)
	}

	// The map has no order; the transcript needs one, so the commands are
	// sorted by the container they act on.
	if len(commands) > 3 {
		commands = e13SortedContainerCommands(commands)
	}

	return commands, nil
}

// e13SortedContainerCommands orders the per-container command groups by name.
func e13SortedContainerCommands(commands []string) []string {
	groups := make([][]string, 0, len(commands)/3)
	for index := 0; index+2 < len(commands); index += 3 {
		groups = append(groups, commands[index:index+3])
	}
	sort.Slice(groups, func(i, j int) bool { return groups[i][0] < groups[j][0] })
	sorted := make([]string, 0, len(commands))
	for _, group := range groups {
		sorted = append(sorted, group...)
	}

	return sorted
}

// e13StorageNames lists the volume names of the service parts.
func e13StorageNames(service *Service) []string {
	names := []string{}
	for _, application := range service.Applications {
		for _, storage := range application.PersistentStorages {
			names = append(names, storage.Name)
		}
	}
	for _, databasePart := range service.Databases {
		for _, storage := range databasePart.PersistentStorages {
			names = append(names, storage.Name)
		}
	}

	return names
}

// e13PredefinedNetworkConnectCommands connects each container to the
// destination network before it starts, as predefinedNetworkConnectCommand().
func e13PredefinedNetworkConnectCommands(service *Service, prepared *prepared) []string {
	network := service.Network
	if network == "" {
		network = "coolify"
	}

	commands := []string{}
	payload, _ := prepared.parsed["services"].(map[string]any)
	for _, name := range prepared.document.ServiceKeys {
		entry, _ := payload[name].(map[string]any)
		if entry["network_mode"] != nil {
			continue
		}
		container := docker.EscapeShellValue(service.ContainerName(name))
		quotedNetwork := proxy.ShellQuote(network)
		warning := docker.EscapeShellValue("Warning: Could not connect " + name + " to the " + network + " network.")
		inspect := "docker container inspect --format '{{range $name, $_ := .NetworkSettings.Networks}}{{println $name}}{{end}}' " + container

		commands = append(commands, inspect+" | grep -qxF "+quotedNetwork+" || docker network connect --alias "+container+" "+quotedNetwork+" "+container+" || echo "+warning)
	}

	return commands
}

// e13LogDrainNetworkConnectCommands connects the containers to the log drain
// network when the server sends their logs through Fluent Bit.
func e13LogDrainNetworkConnectCommands(service *Service) []string {
	if !service.ConnectToDockerNetwork || !service.Server.IsFluentBitLogDrainEnabled() {
		return nil
	}
	network := service.Network
	if network == "" {
		return nil
	}

	return []string{"docker network connect " + docker.EscapeShellValue(network) + " coolify-log-drain >/dev/null 2>&1 || true"}
}

// e13RefreshStatus refreshes the stored status of the service containers, as the
// ServiceStartFinished listener does in the task that started the service.
func e13RefreshStatus(ctx context.Context, transport Transport, service *Service) (StartResult, error) {
	if !service.Server.IsFunctional || service.Server.Swarm {
		return StartResult{}, nil
	}

	output, err := transport.Run(ctx, []string{e13ShellScript(e13StatusScript(service))})
	if err != nil {
		return StartResult{}, fmt.Errorf("refresh the status of service %s: %w", service.UUID, err)
	}

	return StartResult{Containers: output}, nil
}

// e13StatusScript inspects the containers of the service.
func e13StatusScript(service *Service) string {
	return e13ContainerIDsScript(service.UUID) + "; [ -z \"$container_ids\" ] || docker container inspect $container_ids --format '{{json .}}'"
}

// e13ContainerIDsScript is containerIdsByOwnerScript('service', uuid): one shell
// line that sets $container_ids to the containers of the service.
func e13ContainerIDsScript(uuid string) string {
	commands := []string{
		"docker ps -a --filter " + docker.EscapeShellValue("label=coolify.serviceUuid="+uuid) + " --format " + docker.EscapeShellValue("{{.ID}}"),
		"docker ps -a --filter " + docker.EscapeShellValue("label=coolify.serviceId") + " --filter " + docker.EscapeShellValue("label=com.docker.compose.project="+uuid) + " --format " + docker.EscapeShellValue("{{.ID}}"),
	}

	return "container_ids=$({ " + strings.Join(commands, "; ") + "; } | sort -u)"
}

// e13ShellScript wraps one script in sh -c, so a non-root server runs all of it
// with one sudo.
func e13ShellScript(script string) string {
	return "sh -c " + docker.EscapeShellValue(script)
}
