package deploy

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"app/internal/database"
)

// createWorkdir is create_workdir(): the repository checkout inside the helper
// and the configuration directory of the application on the server.
func (e *Engine) createWorkdir(ctx context.Context) error {
	if _, err := e.runOne(ctx, e01ExecuteInDocker(e.Deployment.UUID, "mkdir -p "+e.workdir)); err != nil {
		return fmt.Errorf("create the workdir in the helper: %w", err)
	}
	if _, err := e.runOne(ctx, "mkdir -p "+e.configurationDir); err != nil {
		return fmt.Errorf("create the configuration directory: %w", err)
	}

	return nil
}

// generateComposeFile is generate_compose_file() for the non-swarm path.
func (e *Engine) generateComposeFile(ctx context.Context) error {
	if err := e.checkForCancellation(); err != nil {
		return err
	}
	if err := e.createWorkdir(ctx); err != nil {
		return err
	}
	if e.App.BuildPack == "dockerfile" {
		// The PHP job reads the Dockerfile here to remember a HEALTHCHECK of the
		// image. An enabled Coolify healthcheck replaces it in the Compose file,
		// and a disabled one keeps the image instruction, so the file is read for
		// the transcript and its healthcheck settings only.
		path := e.workdir + e.App.DockerfileLocation
		if output, err := e.runOne(ctx, e01ExecuteInDocker(e.Deployment.UUID, "cat "+path)); err != nil {
			e.logHidden("Could not read the Dockerfile " + path + ": " + err.Error())
		} else {
			e.e02Dockerfile = output
		}
	}

	ports := e.mainPorts()
	labels := e.generateLabelsApplication()

	service := database.OrderedMap{
		{Key: "image", Value: e.productionImageName},
		{Key: "container_name", Value: e.containerName},
		{Key: "restart", Value: e01RestartMode},
	}
	if len(ports) > 0 {
		service = append(service, database.Entry{Key: "expose", Value: e01StringList(ports)})
	}
	service = append(service, database.Entry{
		Key: "networks",
		Value: database.OrderedMap{
			{Key: e.Destination.Network, Value: database.OrderedMap{
				{Key: "aliases", Value: e01StringList(append([]string{e.containerName}, e.customNetworkAliases()...))},
			}},
		},
	})
	service = append(service,
		database.Entry{Key: "mem_limit", Value: e.App.LimitsMemory},
		database.Entry{Key: "memswap_limit", Value: e.App.LimitsMemorySwap},
		database.Entry{Key: "mem_swappiness", Value: e.App.LimitsMemorySwappiness},
		database.Entry{Key: "mem_reservation", Value: e.App.LimitsMemoryReservation},
		database.Entry{Key: "cpus", Value: e01ParseFloat(e.App.LimitsCpus)},
		database.Entry{Key: "cpu_shares", Value: e.App.LimitsCpuShares},
	)
	service = append(service, database.Entry{Key: "env_file", Value: e01StringList([]string{".env"})})
	if e.App.HealthCheckEnabled {
		if healthcheck := e.e02Healthcheck(); healthcheck != nil {
			service = append(service, database.Entry{Key: "healthcheck", Value: healthcheck})
		}
	}
	service = append(service, database.Entry{Key: "labels", Value: e01StringList(labels)})
	if mappings := e.portsMappings(); len(mappings) > 0 && e.Deployment.PullRequestID == 0 {
		service = append(service, database.Entry{Key: "ports", Value: e01StringList(mappings)})
	}

	compose := database.OrderedMap{
		{Key: "services", Value: database.OrderedMap{{Key: e.containerName, Value: service}}},
		{Key: "networks", Value: database.OrderedMap{
			{Key: e.Destination.Network, Value: database.OrderedMap{
				{Key: "external", Value: true},
				{Key: "name", Value: e.Destination.Network},
				{Key: "attachable", Value: true},
			}},
		}},
	}

	dumped, err := database.DumpYAML(compose, 4, 10)
	if err != nil {
		return fmt.Errorf("render the Compose file: %w", err)
	}
	e.dockerCompose = dumped
	e.generatedDockerCompose = dumped

	return nil
}

// writeComposeFileToWorkdir is write_compose_file_to_workdir().
func (e *Engine) writeComposeFileToWorkdir(ctx context.Context) error {
	path := e.workdir + "/docker-compose.yaml"
	if _, err := e.runOne(ctx, "docker exec "+e.Deployment.UUID+" rm -f "+path); err != nil {
		return err
	}

	return e.writeHelperFile(ctx, path, e.dockerCompose)
}

// writeDeploymentConfigurations is write_deployment_configurations(): the
// Compose file and README that stay next to the containers on the server.
func (e *Engine) writeDeploymentConfigurations(ctx context.Context) error {
	if e.generatedDockerCompose == "" {
		return nil
	}
	readme := e01GenerateReadmeFile(e.App.Name, e.Deployment.UpdatedAt.Format("2006-01-02 15:04:05"))
	composeFile := "docker-compose"
	if e.Deployment.PullRequestID != 0 {
		composeFile = e01ApplyPreviewSuffix("docker-compose", e.Deployment.PullRequestID)
	}
	composeFileName := e.configurationDir + "/" + composeFile + ".yaml"

	if _, err := e.runOne(ctx, "mkdir -p "+e.configurationDir); err != nil {
		return err
	}
	if _, err := e.runOne(ctx, "rm -f "+composeFileName+" "+e.configurationDir+"/README.md"); err != nil {
		return err
	}
	if err := e.writeHostFile(ctx, composeFileName, e.generatedDockerCompose); err != nil {
		return err
	}
	if _, err := e.runOne(ctx, "echo '"+readme+"' | tee "+e.configurationDir+"/README.md > /dev/null"); err != nil {
		return err
	}

	return nil
}

func e01StringList(values []string) []any {
	list := make([]any, 0, len(values))
	for _, value := range values {
		list = append(list, value)
	}

	return list
}

func e01ParseFloat(value string) float64 {
	parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	if err != nil {
		return 0
	}

	return parsed
}

// e01DecodeDockerJSONList reads the newline separated JSON objects that
// `docker ps --format '{{json .}}'` prints.
func e01DecodeDockerJSONList(output string) ([]map[string]any, error) {
	containers := []map[string]any{}
	for _, line := range strings.Split(strings.TrimSpace(output), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var container map[string]any
		if err := json.Unmarshal([]byte(line), &container); err != nil {
			return nil, fmt.Errorf("decode a container line: %w", err)
		}
		containers = append(containers, container)
	}

	return containers, nil
}
