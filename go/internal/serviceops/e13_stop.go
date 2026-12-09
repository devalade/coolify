package serviceops

import (
	"context"
	"fmt"
)

// StopOptions select the stop behavior of the UI.
type StopOptions struct {
	// DeleteConnectedNetworks removes the stack network after the stop.
	DeleteConnectedNetworks bool
}

// Stop stops the containers of a service stack and removes them.
func Stop(ctx context.Context, transport Transport, service *Service, options StopOptions) error {
	if !service.Server.IsFunctional {
		return ErrServerNotFunctional
	}

	containers := e13Containers(service)
	if len(containers) > 0 {
		if _, err := transport.Run(ctx, e13StopContainersCommands(containers, service.Server)); err != nil {
			return fmt.Errorf("stop service %s: %w", service.UUID, err)
		}
	}

	if options.DeleteConnectedNetworks {
		if err := e13DeleteConnectedNetworks(ctx, transport, service); err != nil {
			return err
		}
	}

	return nil
}

// e13DeleteConnectedNetworks is Service::deleteConnectedNetworks().
func e13DeleteConnectedNetworks(ctx context.Context, transport Transport, service *Service) error {
	if _, err := transport.Run(ctx, []string{"docker network disconnect " + service.UUID + " coolify-proxy"}); err != nil {
		return fmt.Errorf("disconnect the network of service %s: %w", service.UUID, err)
	}
	if _, err := transport.Run(ctx, []string{"docker network rm " + service.UUID}); err != nil {
		return fmt.Errorf("remove the network of service %s: %w", service.UUID, err)
	}

	return nil
}
