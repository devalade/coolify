package database

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"app/internal/docker"
)

// LifecycleTarget is one standalone database for its stop, restart, flush and
// delete operations.
type LifecycleTarget struct {
	// Type is the morph name without the namespace, for example
	// "standalone-postgresql".
	Type string
	UUID string
	Name string

	Server Server

	// EnableSSL turns on the TLS flags of the Dragonfly client.
	EnableSSL bool
	// IsPublic stops the public TCP proxy with the database.
	IsPublic bool
	// HasAnonymousDataVolume reports a ClickHouse database whose data lives in
	// an unnamed volume. A stop that keeps it cannot remove the container.
	HasAnonymousDataVolume bool
	// PersistentStorages are the volumes that a delete removes.
	PersistentStorages []PersistentStorage
}

// Workdir is the configuration directory of the database on the server.
func (t LifecycleTarget) Workdir() string {
	return DatabaseConfigurationDir + "/" + t.UUID
}

// StopOptions are the choices of a database stop.
type StopOptions struct {
	// DockerCleanup asks the caller to dispatch the Docker cleanup job after
	// the stop. The engine does not run that job.
	DockerCleanup bool
	// ResetRestartCount clears the restart tracking of a manual stop.
	ResetRestartCount bool
	RemoveContainer   bool
	// KeepAnonymousDataVolume keeps the container of a ClickHouse database
	// whose data is in an unnamed volume, because a new container would lose
	// the link to it.
	KeepAnonymousDataVolume bool
}

// StopResult reports what a stop produced.
type StopResult struct {
	// Status is the stored status of a stopped database.
	Status string
	// DockerCleanup reports whether the caller must dispatch the cleanup job.
	DockerCleanup bool
	// ProxyStopped reports whether the public TCP proxy was removed.
	ProxyStopped bool
}

// StopDatabase stops a standalone database and removes its container. A public
// database also loses its TCP proxy.
func StopDatabase(ctx context.Context, transport Transport, target LifecycleTarget, options StopOptions) (StopResult, error) {
	if !target.Server.IsFunctional {
		return StopResult{}, errors.New("Server is not functional")
	}

	removeContainer := options.RemoveContainer
	if removeContainer && options.KeepAnonymousDataVolume && target.Type == "standalone-clickhouse" && target.HasAnonymousDataVolume {
		removeContainer = false
	}

	commands := []string{docker.DockerStopCommand(30, target.UUID, target.Server.DockerVersion)}
	if removeContainer {
		commands = append(commands, "docker rm -f "+target.UUID)
	}
	// A stop that fails on the server still stores the stopped status, as the
	// PHP action does with throwError: false.
	_, _ = transport.Run(ctx, commands)

	result := StopResult{Status: "exited", DockerCleanup: options.DockerCleanup}
	if target.IsPublic {
		if err := StopDatabaseProxy(ctx, transport, target); err != nil {
			return result, fmt.Errorf("stop the proxy of database %s: %w", target.UUID, err)
		}
		result.ProxyStopped = true
	}

	return result, nil
}

// StopDatabaseProxy removes the public TCP proxy of a database. The container is
// deleted with `docker rm -f`, which treats a missing container as success.
func StopDatabaseProxy(ctx context.Context, transport Transport, target LifecycleTarget) error {
	_, err := transport.Run(ctx, []string{docker.RemoveContainerCommand(target.UUID + "-proxy")})
	if err != nil {
		return fmt.Errorf("remove the proxy of database %s: %w", target.UUID, err)
	}

	return nil
}

// RestartDatabase checks the server, then runs the engine start of the
// database. The start script pulls the image before it stops the container, so a
// failed pull keeps the database running.
func RestartDatabase(ctx context.Context, target LifecycleTarget, start func(context.Context) error) error {
	if !target.Server.IsFunctional {
		return errors.New("Server is not functional")
	}

	return start(ctx)
}

// FlushDatabase empties a Redis, KeyDB or Dragonfly database.
func FlushDatabase(ctx context.Context, transport Transport, target LifecycleTarget) error {
	var cli string
	switch target.Type {
	case "standalone-redis":
		cli = "redis-cli"
	case "standalone-keydb":
		cli = "keydb-cli"
	case "standalone-dragonfly":
		cli = "redis-cli"
		if target.EnableSSL {
			cli += " --tls --cacert /etc/dragonfly/certs/coolify-ca.crt --cert /etc/dragonfly/certs/server.crt --key /etc/dragonfly/certs/server.key"
		}
	default:
		return fmt.Errorf("database type %s cannot be flushed", target.Type)
	}

	command := "docker exec " + target.UUID + ` sh -c 'REDISCLI_AUTH="$REDIS_PASSWORD" ` + cli + ` FLUSHALL ASYNC'`
	output, err := transport.Run(ctx, []string{command})
	if err != nil {
		return err
	}
	if output = strings.TrimSpace(output); output != "OK" {
		if output == "" {
			output = "Failed to flush the database."
		}

		return errors.New(output)
	}

	return nil
}

// DeleteDatabase removes the container of a database, its configuration
// directory and its volumes. Deleting the rows of Coolify is the caller's work
// (DeleteResourceJob).
func DeleteDatabase(ctx context.Context, transport Transport, target LifecycleTarget) error {
	if _, err := StopDatabase(ctx, transport, target, StopOptions{
		RemoveContainer:         true,
		ResetRestartCount:       true,
		KeepAnonymousDataVolume: false,
	}); err != nil {
		return err
	}

	workdir := target.Workdir()
	if strings.HasSuffix(workdir, target.UUID) {
		_, _ = transport.Run(ctx, []string{"rm -rf " + workdir})
	}
	for _, storage := range target.PersistentStorages {
		_, _ = transport.Run(ctx, []string{"docker volume rm -f " + docker.EscapeShellValue(storage.Name)})
	}

	return nil
}
