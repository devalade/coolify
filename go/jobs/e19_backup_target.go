package jobs

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"go.laravel.com/model"

	"app/internal/volumeops"
	"app/models"
)

// e19BackupTarget is the storage of a schedule, with the resource that owns it
// and the server that runs it.
type e19BackupTarget struct {
	Resource     volumeops.Resource
	ResourceName string
	// URLPath is the page of the resource, empty when it has none.
	URLPath string
	// Workdir is the configuration directory of the resource on its server.
	Workdir string
	// ServerID is the server of the resource, nil when it no longer exists.
	ServerID *int64
}

// e19LoadBackupTarget resolves the storage that a schedule copies. The morph
// relations of the storage wait for M-16, so the type and id of the owner are
// read here.
func e19LoadBackupTarget(ctx context.Context, backup *models.ScheduledVolumeBackup) (e19BackupTarget, error) {
	switch backup.BackupableType {
	case `App\Models\LocalPersistentVolume`:
		volume, err := model.Find[models.LocalPersistentVolume](ctx, backup.BackupableID)
		if err != nil {
			return e19BackupTarget{}, fmt.Errorf("load the volume of schedule %d: %w", backup.ID, err)
		}

		source := volume.Name
		named := true
		if volume.HostPath != nil && *volume.HostPath != "" {
			source = *volume.HostPath
			named = false
		}

		target := e19BackupTarget{Resource: volumeops.Resource{
			TargetType:  "Volume",
			TargetName:  volume.Name,
			TargetUUID:  volume.UUID,
			SourcePath:  source,
			NamedVolume: named,
		}}
		if err := e19ResolveOwner(ctx, volume.ResourceType, volume.ResourceID, &target); err != nil {
			return e19BackupTarget{}, err
		}

		return target, nil

	case `App\Models\LocalFileVolume`:
		file, err := model.Find[models.LocalFileVolume](ctx, backup.BackupableID)
		if err != nil {
			return e19BackupTarget{}, fmt.Errorf("load the directory of schedule %d: %w", backup.ID, err)
		}
		if !file.IsDirectory || file.IsHostFile {
			return e19BackupTarget{}, errors.New("the backup target is not a directory or persistent volume")
		}

		target := e19BackupTarget{Resource: volumeops.Resource{
			TargetType: "Directory",
			TargetName: file.FsPath,
			TargetUUID: file.UUID,
		}}
		if err := e19ResolveOwner(ctx, file.ResourceType, file.ResourceID, &target); err != nil {
			return e19BackupTarget{}, err
		}
		if strings.HasPrefix(file.FsPath, ".") {
			if target.Workdir == "" {
				return e19BackupTarget{}, errors.New("the directory backup workdir is unavailable")
			}
			target.Resource.SourcePath = target.Workdir + strings.TrimPrefix(file.FsPath, ".")
		} else {
			target.Resource.SourcePath = file.FsPath
		}

		return target, nil
	}

	return e19BackupTarget{}, fmt.Errorf("the backup target type %q waits for the morph map (M-16)", backup.BackupableType)
}

// e19ResolveOwner fills the resource name, page, workdir and server of the
// storage owner. Standalone databases and services wait for M-16.
func e19ResolveOwner(ctx context.Context, resourceType *string, resourceID *int64, target *e19BackupTarget) error {
	if resourceType == nil || resourceID == nil {
		return errors.New("the storage has no owner")
	}

	switch *resourceType {
	case models.ApplicationMorphName:
		application, err := model.Find[models.Application](ctx, *resourceID)
		if err != nil {
			return fmt.Errorf("load the application of the storage: %w", err)
		}
		target.ResourceName = application.Name
		target.Workdir = "/data/coolify/applications/" + application.UUID
		target.URLPath = e19ApplicationURLPath(ctx, &application)
		server, err := application.DestinationServer(ctx)
		if err != nil {
			return fmt.Errorf("load the server of application %d: %w", application.ID, err)
		}
		target.ServerID = &server.ID

		return nil

	case models.ServiceApplicationMorphName, models.ServiceDatabaseMorphName:
		service, name, err := e19ServiceOf(ctx, *resourceType, *resourceID)
		if err != nil {
			return err
		}
		target.ResourceName = name
		target.Workdir = "/data/coolify/services/" + service.UUID
		target.URLPath = e19ServiceURLPath(ctx, service)
		server, err := e19ServiceServer(ctx, service)
		if err != nil {
			return err
		}
		target.ServerID = server

		return nil

	case `App\Models\StandalonePostgresql`, `App\Models\StandaloneMysql`, `App\Models\StandaloneMariadb`,
		`App\Models\StandaloneMongodb`, `App\Models\StandaloneRedis`, `App\Models\StandaloneKeydb`,
		`App\Models\StandaloneDragonfly`, `App\Models\StandaloneClickhouse`, `App\Models\StandaloneSqlite`:
		return e19ResolveDatabaseOwner(ctx, *resourceType, *resourceID, target)

	case `App\Models\Service`:
		service, err := model.Find[models.Service](ctx, *resourceID)
		if err != nil {
			return fmt.Errorf("load the service of the storage: %w", err)
		}
		target.ResourceName = e19ServiceName(&service)
		target.Workdir = "/data/coolify/services/" + service.UUID
		target.URLPath = e19ServiceURLPath(ctx, &service)
		server, err := e19ServiceServer(ctx, &service)
		if err != nil {
			return err
		}
		target.ServerID = server

		return nil
	}

	return fmt.Errorf("the owner type %q waits for the morph map (M-16)", *resourceType)
}

// e19ResolveDatabaseOwner fills the target of a storage that a standalone
// database owns.
func e19ResolveDatabaseOwner(ctx context.Context, morph string, id int64, target *e19BackupTarget) error {
	row := e19DatabaseRow{}
	var err error

	switch morph {
	case `App\Models\StandalonePostgresql`:
		var database models.StandalonePostgresql
		database, err = model.Find[models.StandalonePostgresql](ctx, id)
		row = e19DatabaseRowOf(database.Name, database.UUID, database.EnvironmentID, database.DestinationType, database.DestinationID)
	case `App\Models\StandaloneMysql`:
		var database models.StandaloneMysql
		database, err = model.Find[models.StandaloneMysql](ctx, id)
		row = e19DatabaseRowOf(database.Name, database.UUID, database.EnvironmentID, database.DestinationType, database.DestinationID)
	case `App\Models\StandaloneMariadb`:
		var database models.StandaloneMariadb
		database, err = model.Find[models.StandaloneMariadb](ctx, id)
		row = e19DatabaseRowOf(database.Name, database.UUID, database.EnvironmentID, database.DestinationType, database.DestinationID)
	case `App\Models\StandaloneMongodb`:
		var database models.StandaloneMongodb
		database, err = model.Find[models.StandaloneMongodb](ctx, id)
		row = e19DatabaseRowOf(database.Name, database.UUID, database.EnvironmentID, database.DestinationType, database.DestinationID)
	case `App\Models\StandaloneRedis`:
		var database models.StandaloneRedis
		database, err = model.Find[models.StandaloneRedis](ctx, id)
		row = e19DatabaseRowOf(database.Name, database.UUID, database.EnvironmentID, database.DestinationType, database.DestinationID)
	case `App\Models\StandaloneKeydb`:
		var database models.StandaloneKeydb
		database, err = model.Find[models.StandaloneKeydb](ctx, id)
		row = e19DatabaseRowOf(database.Name, database.UUID, database.EnvironmentID, database.DestinationType, database.DestinationID)
	case `App\Models\StandaloneDragonfly`:
		var database models.StandaloneDragonfly
		database, err = model.Find[models.StandaloneDragonfly](ctx, id)
		row = e19DatabaseRowOf(database.Name, database.UUID, database.EnvironmentID, database.DestinationType, database.DestinationID)
	case `App\Models\StandaloneClickhouse`:
		var database models.StandaloneClickhouse
		database, err = model.Find[models.StandaloneClickhouse](ctx, id)
		row = e19DatabaseRowOf(database.Name, database.UUID, database.EnvironmentID, database.DestinationType, database.DestinationID)
	case `App\Models\StandaloneSqlite`:
		var database models.StandaloneSqlite
		database, err = model.Find[models.StandaloneSqlite](ctx, id)
		row = e19DatabaseRowOf(database.Name, database.UUID, database.EnvironmentID, database.DestinationType, database.DestinationID)
	}
	if err != nil {
		return fmt.Errorf("load the database of the storage: %w", err)
	}

	target.ResourceName = row.Name
	target.URLPath = e19DatabaseURLPath(ctx, row)
	serverID, err := e19DestinationServerID(ctx, row.DestinationType, row.DestinationID)
	if err != nil {
		return err
	}
	target.ServerID = serverID

	return nil
}

// e19DatabaseRow is the part of a standalone database that a storage needs.
type e19DatabaseRow struct {
	Name            string
	UUID            string
	EnvironmentID   *int64
	DestinationType string
	DestinationID   int64
}

func e19DatabaseRowOf(name, uuid string, environmentID *int64, destinationType string, destinationID int64) e19DatabaseRow {
	return e19DatabaseRow{
		Name:            name,
		UUID:            uuid,
		EnvironmentID:   environmentID,
		DestinationType: destinationType,
		DestinationID:   destinationID,
	}
}

// e19DatabaseURLPath is the page of a standalone database.
func e19DatabaseURLPath(ctx context.Context, row e19DatabaseRow) string {
	if row.EnvironmentID == nil {
		return ""
	}
	environment, err := model.Find[models.Environment](ctx, *row.EnvironmentID)
	if err != nil {
		return ""
	}
	project, err := model.Find[models.Project](ctx, environment.ProjectID)
	if err != nil || project.UUID == "" {
		return ""
	}

	return "/project/" + project.UUID + "/environment/" + environment.UUID + "/database/" + row.UUID
}

// e19DestinationServerID resolves a polymorphic destination until M-16.
func e19DestinationServerID(ctx context.Context, destinationType string, destinationID int64) (*int64, error) {
	var serverID int64
	switch destinationType {
	case `App\Models\StandaloneDocker`:
		destination, err := model.Find[models.StandaloneDocker](ctx, destinationID)
		if err != nil {
			return nil, fmt.Errorf("load destination %d: %w", destinationID, err)
		}
		serverID = destination.ServerID
	case `App\Models\SwarmDocker`:
		destination, err := model.Find[models.SwarmDocker](ctx, destinationID)
		if err != nil {
			return nil, fmt.Errorf("load swarm destination %d: %w", destinationID, err)
		}
		serverID = destination.ServerID
	default:
		return nil, nil
	}

	return &serverID, nil
}

// e19ServiceOf loads the service of a service application or database.
func e19ServiceOf(ctx context.Context, resourceType string, resourceID int64) (*models.Service, string, error) {
	if resourceType == models.ServiceApplicationMorphName {
		application, err := model.Find[models.ServiceApplication](ctx, resourceID)
		if err != nil {
			return nil, "", fmt.Errorf("load the service application of the storage: %w", err)
		}
		service, err := model.Find[models.Service](ctx, application.ServiceID)
		if err != nil {
			return nil, "", fmt.Errorf("load the service of application %d: %w", application.ID, err)
		}

		return &service, application.Name, nil
	}

	database, err := model.Find[models.ServiceDatabase](ctx, resourceID)
	if err != nil {
		return nil, "", fmt.Errorf("load the service database of the storage: %w", err)
	}
	service, err := model.Find[models.Service](ctx, database.ServiceID)
	if err != nil {
		return nil, "", fmt.Errorf("load the service of database %d: %w", database.ID, err)
	}

	return &service, database.Name, nil
}

// e19ServiceServer resolves the server of a service, by its direct server or
// its destination.
func e19ServiceServer(ctx context.Context, service *models.Service) (*int64, error) {
	if service.ServerID != nil && *service.ServerID != 0 {
		return service.ServerID, nil
	}
	if service.DestinationID == nil {
		return nil, nil
	}
	destination, err := model.Find[models.StandaloneDocker](ctx, *service.DestinationID)
	if err != nil {
		return nil, fmt.Errorf("load the destination of service %d: %w", service.ID, err)
	}

	return &destination.ServerID, nil
}

// e19ServiceName is the name the UI shows for a service.
func e19ServiceName(service *models.Service) string {
	if service.Name != "" {
		return service.Name
	}

	return "Unknown resource"
}

// e19ApplicationURLPath is the page of an application.
func e19ApplicationURLPath(ctx context.Context, application *models.Application) string {
	environment, err := model.Find[models.Environment](ctx, application.EnvironmentID)
	if err != nil {
		return ""
	}
	project, err := model.Find[models.Project](ctx, environment.ProjectID)
	if err != nil || project.UUID == "" {
		return ""
	}

	return "/project/" + project.UUID + "/environment/" + environment.UUID + "/application/" + application.UUID
}

// e19ServiceURLPath is the page of a service.
func e19ServiceURLPath(ctx context.Context, service *models.Service) string {
	environment, err := model.Find[models.Environment](ctx, service.EnvironmentID)
	if err != nil {
		return ""
	}
	project, err := model.Find[models.Project](ctx, environment.ProjectID)
	if err != nil || project.UUID == "" {
		return ""
	}

	return "/project/" + project.UUID + "/environment/" + environment.UUID + "/service/" + service.UUID
}
