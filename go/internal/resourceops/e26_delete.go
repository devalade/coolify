package resourceops

import (
	"context"
	"errors"
	"strings"

	"app/internal/database"
	"app/internal/docker"
	"app/internal/serviceops"
)

// DeleteRemote is DeleteResourceJob's service branch: StopService then
// DeleteService::cleanupRemote. The stop's error message is not a failure: the
// cleanup still runs, as PHP does.
func (t *ServiceTarget) DeleteRemote(ctx context.Context, transport Transport, options Options) error {
	if transport == nil {
		return ErrNoTransport
	}
	_ = serviceops.Stop(ctx, transport, &t.Service, serviceops.StopOptions{
		DeleteConnectedNetworks: options.DeleteConnectedNetworks,
	})

	return serviceops.Delete(ctx, transport, &t.Service, serviceops.DeleteOptions{
		DeleteVolumes:           options.DeleteVolumes,
		DeleteConnectedNetworks: options.DeleteConnectedNetworks,
		DeleteConfigurations:    options.DeleteConfigurations,
	})
}

// ErrNoTransport reports a job that has no remote transport.
var ErrNoTransport = errors.New("resource delete: no remote transport")

// DeleteRemote is DeleteResourceJob's standalone database branch:
// StopDatabase with the anonymous data volume cleared, then the configuration
// folder and the volumes. A server that does not answer does not stop the row
// delete, as PHP logs the failure and continues.
func (t *DatabaseTarget) DeleteRemote(ctx context.Context, transport Transport, options Options) error {
	if transport == nil {
		return nil
	}
	databaseTarget := t.Database
	if databaseTarget.Server.IsFunctional {
		_, _ = database.StopDatabase(ctx, transport, databaseTarget, database.StopOptions{
			RemoveContainer:         true,
			ResetRestartCount:       true,
			KeepAnonymousDataVolume: false,
		})
	}

	if options.DeleteConfigurations {
		workdir := databaseTarget.Workdir()
		if strings.HasSuffix(workdir, databaseTarget.UUID) {
			_, _ = transport.Run(ctx, []string{"rm -rf " + workdir})
		}
	}
	if options.DeleteVolumes {
		for _, storage := range databaseTarget.PersistentStorages {
			_, _ = transport.Run(ctx, []string{"docker volume rm -f " + docker.EscapeShellValue(storage.Name)})
		}
	}

	return nil
}
