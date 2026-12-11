package services

// A-21b: the container logs of a service, of one of its applications, and of
// one of its databases.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/handlers/api/shared"
	"app/handlers/runtimeui"
	"app/internal/containerfiles"
	"app/internal/docker"
	"app/internal/ssh"
	"app/models"
	"app/policies"
)

// Logs answers GET /api/v1/services/{uuid}/logs?sub_service_name=: the logs of
// the container that the compose service of that name runs.
func Logs(r *web.Request) *web.Response {
	teamID, failure := a12TeamID(r)
	if failure != nil {
		return failure
	}
	subServiceName := r.URL.Query().Get("sub_service_name")
	if subServiceName == "" {
		return a21bMessage(http.StatusBadRequest, "Sub service name is required.")
	}
	service, failure := a12FindService(r, teamID, r.PathValue("uuid"))
	if failure != nil {
		return failure
	}

	server, err := a21bServiceServer(r, service)
	if err != nil {
		return web.Fail(err)
	}
	// PHP lists no containers of a swarm server.
	if server == nil || server.IsSwarm() {
		return a21bMessage(http.StatusNotFound, "Container not found.")
	}

	target, err := containerfiles.TargetForServer(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	runner := ssh.NewRunner(ssh.DefaultOptions())
	output, err := runner.Run(r.Context(), target,
		docker.DockerPsByOwnerCommands("service", service.UUID, nil, "{{json .}}", true, nil), ssh.RunOptions{})
	if err != nil {
		return web.Fail(fmt.Errorf("list the containers of service %s: %w", service.UUID, err))
	}
	containers := docker.FilterServiceSubContainersByName(a21bContainers(output.Stdout), subServiceName+"-"+service.UUID)
	if len(containers) == 0 {
		return a21bMessage(http.StatusNotFound, "Container not found.")
	}

	id, _ := containers[0]["ID"].(string)

	return a21bLogs(r, runner, target, service, id, docker.ParseLogTimestampFlag(r.URL.Query().Get("show_timestamps")))
}

// ApplicationsLogs answers GET and POST
// /api/v1/services/{uuid}/applications/{app_uuid}/logs.
func ApplicationsLogs(r *web.Request) *web.Response {
	application, failure := a12FindApplication(r)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.ViewServiceApplication(application)); err != nil {
		return web.Fail(err)
	}

	server, failure := a21bContainerServer(r, application.ServiceID)
	if failure != nil {
		return failure
	}

	return a21bContainerLogs(r, server, application.ServiceID, application.Name, "Service application container is not running.")
}

// DatabasesLogs answers GET /api/v1/services/{uuid}/databases/{database_uuid}/logs.
func DatabasesLogs(r *web.Request) *web.Response {
	database, failure := a12FindDatabase(r)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.ViewServiceDatabase(database)); err != nil {
		return web.Fail(err)
	}

	server, failure := a21bContainerServer(r, database.ServiceID)
	if failure != nil {
		return failure
	}

	return a21bContainerLogs(r, server, database.ServiceID, database.Name, "Service database container is not running.")
}

// a21bContainerServer loads the server that runs a service and refuses a
// swarm manager (501) and a server that is not functional (400), as the PHP
// controllers do before they read a container.
func a21bContainerServer(r *web.Request, serviceID int64) (*models.Server, *web.Response) {
	service, err := model.Find[models.Service](r.Context(), serviceID)
	if err != nil {
		return nil, web.Fail(fmt.Errorf("load service %d: %w", serviceID, err))
	}
	server, err := a21bServiceServer(r, &service)
	if err != nil {
		return nil, web.Fail(err)
	}
	if server == nil {
		return nil, a21bMessage(http.StatusBadRequest, "Server is not functional.")
	}
	if server.IsSwarm() {
		return nil, a21bMessage(http.StatusNotImplemented, "This operation is not supported for Swarm servers yet.")
	}
	if !server.IsFunctional() {
		return nil, a21bMessage(http.StatusBadRequest, "Server is not functional.")
	}

	return server, nil
}

// a21bContainerLogs reads the logs of the container "{name}-{service uuid}" of
// a service application or database.
func a21bContainerLogs(r *web.Request, server *models.Server, serviceID int64, name, notRunning string) *web.Response {
	service, err := model.Find[models.Service](r.Context(), serviceID)
	if err != nil {
		return web.Fail(fmt.Errorf("load service %d: %w", serviceID, err))
	}
	container := name + "-" + service.UUID

	target, err := containerfiles.TargetForServer(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	runner := ssh.NewRunner(ssh.DefaultOptions())
	status, err := runner.Run(r.Context(), target, []string{docker.BuildContainerStatusCommand(false, container)}, ssh.RunOptions{})
	if err != nil {
		return web.Fail(fmt.Errorf("inspect container %s: %w", container, err))
	}
	if len(a21bContainers(status.Stdout)) == 0 {
		return a21bMessage(http.StatusBadRequest, notRunning)
	}

	return a21bLogs(r, runner, target, &service, container, false)
}

// a21bLogs runs docker logs for a container and hides the secrets of the
// service in the output. Only the service endpoint reads show_timestamps.
func a21bLogs(r *web.Request, runner *ssh.Runner, target ssh.Target, service *models.Service, container string, showTimestamps bool) *web.Response {
	lines := docker.NormalizeLogLines(r.URL.Query().Get("lines"), 100, 10000)
	result, err := runner.Run(r.Context(), target, []string{
		docker.ContainerLogsCommand(false, container, lines, showTimestamps),
	}, ssh.RunOptions{})
	if err != nil {
		return web.Fail(fmt.Errorf("read the logs of container %s: %w", container, err))
	}

	subject := runtimeui.U11Subject{
		Kind:      runtimeui.U11KindService,
		Morph:     models.ServiceMorphName,
		ID:        service.ID,
		UUID:      service.UUID,
		RedactAll: service.RedactsAllEnvValuesInLogs(),
	}
	secrets, err := subject.Secrets(r.Context(), false)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"logs": secrets.Redact(docker.RemoveAnsiColors(result.Stdout))})
}

// a21bServiceServer loads the server of the destination of a service.
func a21bServiceServer(r *web.Request, service *models.Service) (*models.Server, error) {
	destination := a12ServiceDestination(r.Context(), service)
	if destination == nil {
		return nil, nil
	}
	server, err := model.Query[models.Server]().With("settings").Find(r.Context(), destination.ServerID)
	if err != nil {
		return nil, fmt.Errorf("load server %d: %w", destination.ServerID, err)
	}

	return &server, nil
}

// a21bContainers reads the JSON lines of docker ps or docker inspect. Output
// that is not JSON is no container, as format_docker_command_output_to_json()
// answers an empty collection for it.
func a21bContainers(output string) []map[string]any {
	containers := []map[string]any{}
	seen := map[string]bool{}
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var container map[string]any
		if err := json.Unmarshal([]byte(line), &container); err != nil {
			return []map[string]any{}
		}
		if id, ok := container["ID"].(string); ok {
			if seen[id] {
				continue
			}
			seen[id] = true
		}
		containers = append(containers, container)
	}

	return containers
}

func a21bMessage(status int, message string) *web.Response {
	return web.JSON(map[string]any{"message": message}).WithStatus(status)
}

// Migrate answers POST /api/v1/services/{uuid}/migrate. Only a development
// instance migrates; any other answers 404 once the service is found and the
// token owner may update it.
func Migrate(r *web.Request) *web.Response {
	teamID, failure := a12TeamID(r)
	if failure != nil {
		return failure
	}
	service, failure := a12FindService(r, teamID, r.PathValue("uuid"))
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.UpdateService(service)); err != nil {
		return web.Fail(err)
	}
	if !shared.A21bMigrationEnabled(r) {
		return shared.A21bMigrationDisabled()
	}

	return shared.A21bMigrate(r)
}
