package database

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"app/internal/docker"
	"app/models"
)

// ClickhouseResource is one standalone ClickHouse database as the start engine
// sees it. The embedded Resource holds what every engine shares; this struct
// adds the ClickHouse fields.
type ClickhouseResource struct {
	Resource

	ClickhouseUser     string
	ClickhousePassword string
	ClickhouseDatabase string
}

// StartClickhouse starts a standalone ClickHouse database: it refuses a
// database whose current data is in an unnamed volume, writes the Compose file
// and the README, pulls the image, recreates the container, and refreshes the
// stored status. A public database then gets its TCP proxy.
func StartClickhouse(ctx context.Context, transport Transport, resource ClickhouseResource) (StartResult, error) {
	if !resource.Server.IsFunctional {
		return StartResult{}, errors.New("server is not functional")
	}
	if err := e10AssertClickhouseDataVolumeNamed(ctx, transport, resource); err != nil {
		return StartResult{}, err
	}

	now := resource.Now
	if now.IsZero() {
		now = time.Now()
	}
	workdir := resource.ConfigurationDir()

	commands := []string{
		"echo 'Starting database.'",
		"mkdir -p " + workdir,
	}

	echoCommands, err := e08EnsureContentFiles(ctx, transport, workdir, resource.FileStorages)
	if err != nil {
		return StartResult{}, err
	}
	commands = append(commands, echoCommands...)

	environment, user, password := e10ClickhouseEnvironment(resource)
	compose, err := ClickhouseComposeFile(resource, environment, user, password)
	if err != nil {
		return StartResult{}, fmt.Errorf("build the compose file of database %s: %w", resource.UUID, err)
	}

	commands = append(commands,
		"echo '"+e08Base64(compose)+"' | base64 -d | tee "+workdir+"/docker-compose.yml > /dev/null",
		"echo '"+e08Readme(resource.Name, now)+"' | tee "+workdir+"/README.md > /dev/null",
		"echo "+e08EscapeShellValue("Pulling "+resource.Image+" image."),
		e08DockerConfigPrefix(resource.Server)+"docker compose -f "+workdir+"/docker-compose.yml pull",
		docker.DockerStopCommand(30, resource.UUID, resource.Server.DockerVersion)+" 2>/dev/null || true",
		"docker rm -f "+resource.UUID+" 2>/dev/null || true",
		"docker compose -f "+workdir+"/docker-compose.yml up -d",
		"echo 'Database started.'",
	)

	if _, err := transport.Run(ctx, commands); err != nil {
		return StartResult{}, err
	}

	result := StartResult{}
	inspect := "docker container inspect " + e08EscapeShellValue(resource.UUID) + " --format '{{json .}}'"
	if output, inspectErr := transport.Run(ctx, []string{inspect}); inspectErr == nil {
		result.ContainerInspect = strings.TrimSpace(output)
	}

	if resource.IsPublic && resource.PublicPort != nil && *resource.PublicPort != 0 {
		if err := StartDatabaseProxy(ctx, transport, resource.Resource); err != nil {
			return result, err
		}
		result.ProxyStarted = true
	}

	return result, nil
}

// e10AssertClickhouseDataVolumeNamed refuses a start when the running container
// keeps its data in an unnamed Docker volume: recreating it would start on the
// configured data volume and the current data would seem lost. The PHP
// prerequisite of StartDatabase refuses that start before it is queued.
func e10AssertClickhouseDataVolumeNamed(ctx context.Context, transport Transport, resource ClickhouseResource) error {
	if !resource.Server.IsFunctional {
		return nil
	}

	format := `{{range .Mounts}}{{if eq .Destination "` + models.StandaloneClickhouseDataDirectory + `"}}{{.Type}} {{.Name}}{{end}}{{end}}`
	command := "docker inspect --format " + e08EscapeShellValue(format) + " " +
		e08EscapeShellValue(resource.UUID) + " 2>/dev/null || true"
	output, err := transport.Run(ctx, []string{command})
	if err != nil {
		return nil
	}

	fields := strings.Fields(strings.TrimSpace(output))
	if len(fields) == 0 || fields[0] != "volume" || len(fields) < 2 || fields[1] == "" {
		return nil
	}
	name := fields[1]
	for _, storage := range resource.PersistentStorages {
		if storage.Name == name {
			return nil
		}
	}

	return fmt.Errorf("This ClickHouse database keeps its current data in the unnamed Docker volume %s, not in its data volume. "+
		"A start or restart would use the data volume, and the current data would seem lost. "+
		"On the database's General page, click \"Keep current data\" first.", name)
}

// e10ClickhouseEnvironment builds the `KEY=value` list of the Compose file: the
// variables of the resource, then the ClickHouse variables, then the Coolify
// defaults. A key that the user defines wins. It also returns the credentials
// of the health check, which go directly into the Compose file.
func e10ClickhouseEnvironment(r ClickhouseResource) ([]string, string, string) {
	user := r.ClickhouseUser
	password := r.ClickhousePassword
	variables := make([]string, 0, len(r.EnvironmentVariables)+9)
	for _, variable := range r.EnvironmentVariables {
		variables = append(variables, variable.Key+"="+e08FormatVariable(variable))
		switch variable.Key {
		case "CLICKHOUSE_USER":
			user = e08FormatComposeCommandValue(variable)
		case "CLICKHOUSE_PASSWORD":
			password = e08FormatComposeCommandValue(variable)
		}
	}

	if !e08HasKey(variables, "CLICKHOUSE_USER") {
		variables = append(variables, "CLICKHOUSE_USER="+r.ClickhouseUser)
	}
	if !e08HasKey(variables, "CLICKHOUSE_PASSWORD") {
		variables = append(variables, "CLICKHOUSE_PASSWORD="+r.ClickhousePassword)
	}
	if !e08HasKey(variables, "CLICKHOUSE_DB") {
		variables = append(variables, "CLICKHOUSE_DB="+r.ClickhouseDatabase)
	}

	return append(variables, r.e08CoolifyVariables(variables)...), user, password
}
