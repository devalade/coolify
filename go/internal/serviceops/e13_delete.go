package serviceops

import (
	"context"
	"fmt"
	"strings"

	"app/internal/docker"
)

// DeleteOptions select what a delete removes from the server.
type DeleteOptions struct {
	DeleteVolumes           bool
	DeleteConnectedNetworks bool
	DeleteConfigurations    bool
}

// Delete removes the remote resources of a service stack: the containers, the
// volumes, the stack network and the configuration directory. The rows are
// deleted by the caller.
func Delete(ctx context.Context, transport Transport, service *Service, options DeleteOptions) error {
	if !service.Server.IsFunctional {
		return ErrServerNotFunctionalForDelete
	}

	if err := e13RemoveContainers(ctx, transport, service); err != nil {
		return err
	}

	failedVolumes := map[string]string{}
	if options.DeleteVolumes {
		failedVolumes = e13RemoveVolumes(ctx, transport, service)
	}

	if options.DeleteConnectedNetworks {
		if err := e13DeleteConnectedNetworks(ctx, transport, service); err != nil {
			return err
		}
	}
	// The configuration directory holds the .env file with plaintext secrets, so
	// it goes also when a volume could not be removed.
	if options.DeleteConfigurations {
		if _, err := transport.Run(ctx, []string{"rm -rf " + service.Workdir()}); err != nil {
			return fmt.Errorf("remove the configuration of service %s: %w", service.UUID, err)
		}
	}

	if len(failedVolumes) > 0 {
		entries := make([]string, 0, len(failedVolumes))
		for name, reason := range failedVolumes {
			entries = append(entries, name+" ("+reason+")")
		}

		return fmt.Errorf("Could not remove these volumes: %s", strings.Join(entries, ", "))
	}

	return nil
}

// e13RemoveContainers removes every container of the service by its owner
// labels, including the containers from before the UUID labels.
func e13RemoveContainers(ctx context.Context, transport Transport, service *Service) error {
	scan := e13ContainerIDsScript(service.UUID)
	script := scan + "; [ -z \"$container_ids\" ] || docker rm -f $container_ids"
	if _, err := transport.Run(ctx, []string{e13ShellScript(script)}); err != nil {
		return fmt.Errorf("remove the containers of service %s: %w", service.UUID, err)
	}

	return nil
}

// e13RemoveVolumes removes every volume of the service parts and returns the
// error of each volume that could not be removed.
func e13RemoveVolumes(ctx context.Context, transport Transport, service *Service) map[string]string {
	failed := map[string]string{}
	for _, name := range e13StorageNames(service) {
		if _, err := transport.Run(ctx, []string{"docker volume rm -f " + docker.EscapeShellValue(name)}); err != nil {
			failed[name] = err.Error()
		}
	}

	return failed
}
