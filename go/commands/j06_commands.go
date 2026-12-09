package commands

// J-06: the cleanup commands, services:delete, and dns:release-orphaned-records.
// The schedule of J-01 names several of them; j06_schedule.go attaches their
// runners.

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/internal/serveractions"
	"app/internal/ssh"
	"app/jobs"
	"app/models"
	"app/services"
)

func init() {
	All = append(All,
		&CleanupApplicationDeploymentQueue{},
		&CleanupDatabase{},
		&CleanupDatabaseImportUploads{},
		&CleanupNames{},
		&CleanupRedis{},
		&CleanupStuckedResources{},
		&CleanupUnreachableServers{},
		&ReleaseOrphanedManagedDnsRecords{},
		&ServicesDelete{},
	)
}

// j06DeleteResource dispatches DeleteResourceJob for one resource. E-26 owns
// that job; until it lands this seam logs and skips, so an orphaned row is
// never removed while its containers stay on a server.
var j06DeleteResource = func(ctx context.Context, kind string, id int64) error {
	slog.WarnContext(ctx, "resource deletion waits for DeleteResourceJob (E-26)", "resource_type", kind, "resource_id", id)

	return nil
}

// j06DispatchHelperCleanup queues CleanupHelperContainersJob for one server.
var j06DispatchHelperCleanup = func(ctx context.Context, serverID int64) error {
	_, err := queue.Dispatch(ctx, jobs.CleanupHelperContainers{Server: models.Server{ID: serverID}})

	return err
}

func j06IsCloud(ctx context.Context) bool {
	return services.From(ctx).Billing.IsCloud()
}

// j06DestinationServer resolves the server of a polymorphic destination, or
// nil when the destination row is gone.
func j06DestinationServer(ctx context.Context, destinationType *string, destinationID *int64) (*models.Server, error) {
	if destinationType == nil || destinationID == nil {
		return nil, nil
	}

	var serverID int64
	switch *destinationType {
	case models.StandaloneDockerMorphName:
		destination, err := model.Find[models.StandaloneDocker](ctx, *destinationID)
		if err != nil {
			if db.IsNotFound(err) {
				return nil, nil
			}

			return nil, fmt.Errorf("load destination %d: %w", *destinationID, err)
		}
		serverID = destination.ServerID
	case models.SwarmDockerMorphName:
		destination, err := model.Find[models.SwarmDocker](ctx, *destinationID)
		if err != nil {
			if db.IsNotFound(err) {
				return nil, nil
			}

			return nil, fmt.Errorf("load swarm destination %d: %w", *destinationID, err)
		}
		serverID = destination.ServerID
	default:
		return nil, nil
	}

	server, err := model.Find[models.Server](ctx, serverID)
	if err != nil {
		if db.IsNotFound(err) {
			return nil, nil
		}

		return nil, fmt.Errorf("load destination server %d: %w", serverID, err)
	}

	return &server, nil
}

// j06ServerTarget builds the SSH target of a server, with its key on disk.
func j06ServerTarget(ctx context.Context, server *models.Server) (ssh.Target, error) {
	if err := model.LoadMissing(ctx, server, "settings", "private_key"); err != nil {
		return ssh.Target{}, fmt.Errorf("load server %d: %w", server.ID, err)
	}

	keyPath := filepath.Join(ssh.DefaultKeysDir, strconv.FormatInt(server.PrivateKeyID, 10))
	if server.PrivateKey != nil && server.PrivateKey.PrivateKey != nil && server.PrivateKey.PrivateKey.Value != "" {
		if err := j06WriteKeyFile(keyPath, server.PrivateKey.PrivateKey.Value); err != nil {
			return ssh.Target{}, err
		}
	}

	target := ssh.Target{
		UUID:    server.UUID,
		Host:    server.IP,
		Port:    int(server.Port),
		User:    server.User,
		KeyPath: keyPath,
	}
	if server.Settings != nil {
		if server.Settings.SSHHostKey != nil {
			target.HostKey = *server.Settings.SSHHostKey
		}
		target.CloudflareTunnel = server.Settings.IsCloudflareTunnel
		target.HostKeyCheckDisabled = server.Settings.IsSSHHostKeyCheckDisabled
		target.HostKeyCheckEnforced = server.Settings.IsSSHHostKeyCheckEnforced
		target.ForceDisabled = server.Settings.ForceDisabled
	}

	return target, nil
}

// j06ServerResources lists the resources of a server, as DeleteServer removes
// them before the server row.
func j06ServerResources(ctx context.Context, serverID int64) ([]serveractions.E17bServerResource, error) {
	resources := make([]serveractions.E17bServerResource, 0, 8)

	applications, err := model.Query[models.Application]().Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the applications: %w", err)
	}
	for index := range applications {
		application := &applications[index]
		destinationServer, err := application.DestinationServer(ctx)
		if err != nil {
			return nil, err
		}
		if destinationServer != nil && destinationServer.ID == serverID {
			resources = append(resources, serveractions.E17bServerResource{
				Kind: "application", ID: application.ID, UUID: application.UUID, Name: application.Name,
			})
		}
	}

	services, err := model.Query[models.Service]().Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the services: %w", err)
	}
	for index := range services {
		service := &services[index]
		if service.ServerID != nil && *service.ServerID == serverID {
			resources = append(resources, serveractions.E17bServerResource{
				Kind: "service", ID: service.ID, UUID: service.UUID, Name: service.Name,
			})
		}
	}

	for _, entry := range j06DatabaseTables {
		databases, err := db.Table(entry.Table).
			Select("id", "uuid", "name", "destination_type", "destination_id").
			Get[struct {
			ID              int64  `db:"id"`
			UUID            string `db:"uuid"`
			Name            string `db:"name"`
			DestinationType string `db:"destination_type"`
			DestinationID   int64  `db:"destination_id"`
		}](ctx)
		if err != nil {
			return nil, fmt.Errorf("list the %s databases: %w", entry.Kind, err)
		}
		for _, database := range databases {
			destinationServer, err := j06DestinationServer(ctx, &database.DestinationType, &database.DestinationID)
			if err != nil {
				return nil, err
			}
			if destinationServer != nil && destinationServer.ID == serverID {
				resources = append(resources, serveractions.E17bServerResource{
					Kind: entry.Kind, ID: database.ID, UUID: database.UUID, Name: database.Name,
				})
			}
		}
	}

	return resources, nil
}

// j06BackupTarget is where the database of a backup schedule lives. Found is
// false when the database row itself is gone.
type j06BackupTarget struct {
	Found           bool
	ServiceID       int64
	HasService      bool
	DestinationType *string
	DestinationID   *int64
}

// j06BackupServer is ScheduledDatabaseBackup::server(): the server that runs
// the backup, or nil when the database or its destination is gone.
func j06BackupServer(ctx context.Context, backup *models.ScheduledDatabaseBackup) (*models.Server, error) {
	target, err := j06BackupTargetFor(ctx, backup.DatabaseType, backup.DatabaseID)
	if err != nil {
		return nil, err
	}
	if !target.Found {
		return nil, nil
	}

	if target.HasService {
		service, err := model.Find[models.Service](ctx, target.ServiceID)
		if err != nil {
			if db.IsNotFound(err) {
				return nil, nil
			}

			return nil, fmt.Errorf("load the service of database backup %d: %w", backup.ID, err)
		}

		return j06DestinationServer(ctx, service.DestinationType, service.DestinationID)
	}

	return j06DestinationServer(ctx, target.DestinationType, target.DestinationID)
}

// j06BackupTargetFor loads the database that a backup schedule names.
func j06BackupTargetFor(ctx context.Context, morphName string, id int64) (j06BackupTarget, error) {
	switch morphName {
	case models.StandalonePostgresqlMorphName:
		return j06StandaloneTarget(ctx, id, func(m *models.StandalonePostgresql) (*string, *int64) {
			return &m.DestinationType, &m.DestinationID
		})
	case models.StandaloneMysqlMorphName:
		return j06StandaloneTarget(ctx, id, func(m *models.StandaloneMysql) (*string, *int64) {
			return &m.DestinationType, &m.DestinationID
		})
	case models.StandaloneMariadbMorphName:
		return j06StandaloneTarget(ctx, id, func(m *models.StandaloneMariadb) (*string, *int64) {
			return &m.DestinationType, &m.DestinationID
		})
	case models.StandaloneMongodbMorphName:
		return j06StandaloneTarget(ctx, id, func(m *models.StandaloneMongodb) (*string, *int64) {
			return &m.DestinationType, &m.DestinationID
		})
	case models.StandaloneRedisMorphName:
		return j06StandaloneTarget(ctx, id, func(m *models.StandaloneRedis) (*string, *int64) {
			return &m.DestinationType, &m.DestinationID
		})
	case models.StandaloneKeydbMorphName:
		return j06StandaloneTarget(ctx, id, func(m *models.StandaloneKeydb) (*string, *int64) {
			return &m.DestinationType, &m.DestinationID
		})
	case models.StandaloneDragonflyMorphName:
		return j06StandaloneTarget(ctx, id, func(m *models.StandaloneDragonfly) (*string, *int64) {
			return &m.DestinationType, &m.DestinationID
		})
	case models.StandaloneClickhouseMorphName:
		return j06StandaloneTarget(ctx, id, func(m *models.StandaloneClickhouse) (*string, *int64) {
			return &m.DestinationType, &m.DestinationID
		})
	case models.StandaloneSqliteMorphName:
		return j06StandaloneTarget(ctx, id, func(m *models.StandaloneSqlite) (*string, *int64) {
			return &m.DestinationType, &m.DestinationID
		})
	case models.ServiceDatabaseMorphName:
		database, err := model.Find[models.ServiceDatabase](ctx, id)
		if err != nil {
			if db.IsNotFound(err) {
				return j06BackupTarget{}, nil
			}

			return j06BackupTarget{}, fmt.Errorf("load the service database %d: %w", id, err)
		}

		return j06BackupTarget{Found: true, HasService: true, ServiceID: database.ServiceID}, nil
	}

	return j06BackupTarget{}, nil
}

// j06StandaloneTarget loads one standalone database and its destination.
func j06StandaloneTarget[T any](ctx context.Context, id int64, destination func(*T) (*string, *int64)) (j06BackupTarget, error) {
	value, err := model.Find[T](ctx, id)
	if err != nil {
		if db.IsNotFound(err) {
			return j06BackupTarget{}, nil
		}

		return j06BackupTarget{}, err
	}

	destinationType, destinationID := destination(&value)

	return j06BackupTarget{Found: true, DestinationType: destinationType, DestinationID: destinationID}, nil
}

// j06WriteKeyFile writes the key of a server where ssh reads it, unless it is
// already there.
func j06WriteKeyFile(path, contents string) error {
	if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
		return nil
	}
	if err := os.MkdirAll(ssh.DefaultKeysDir, 0o700); err != nil {
		return fmt.Errorf("create the key directory: %w", err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		return fmt.Errorf("write the key file %s: %w", path, err)
	}

	return nil
}
