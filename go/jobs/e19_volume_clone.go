package jobs

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/internal/volumeops"
	"app/models"
)

// VolumeClone copies the data of one Docker volume into another volume, on the
// same server or on another one. It is the Go port of VolumeCloneJob.
type VolumeClone struct {
	SourceVolume       string
	TargetVolume       string
	SourceServerID     int64
	TargetServerID     *int64
	PersistentVolumeID int64
}

func (VolumeClone) JobOptions() queue.Options {
	return queue.Options{Queue: "go-high", Tries: 1, Timeout: time.Hour}
}

func (j VolumeClone) Handle(ctx context.Context) error {
	sourceServer, err := e19Server(ctx, j.SourceServerID)
	if err != nil {
		return err
	}
	source, err := e19ExecutorFor(sourceServer, time.Hour)
	if err != nil {
		return fmt.Errorf("open the source server of the volume clone: %w", err)
	}

	volume, err := model.Find[models.LocalPersistentVolume](ctx, j.PersistentVolumeID)
	if err != nil {
		return fmt.Errorf("load the storage of the volume clone: %w", err)
	}

	spec := volumeops.CloneSpec{
		SourceVolume:                j.SourceVolume,
		TargetVolume:                j.TargetVolume,
		SameServer:                  j.TargetServerID == nil || *j.TargetServerID == j.SourceServerID,
		PersistentVolumeName:        volume.Name,
		IgnoresComposeDriverOptions: volume.IgnoresComposeDriverOptions,
		ComposeProject:              e19StorageProject(ctx, &volume),
		SourceNonRoot:               sourceServer.IsNonRoot(),
		SourceUser:                  sourceServer.User,
	}

	var target volumeops.Executor
	var transfer volumeops.Transfer
	if !spec.SameServer {
		targetServer, serverErr := e19Server(ctx, *j.TargetServerID)
		if serverErr != nil {
			return serverErr
		}
		target, err = e19ExecutorFor(targetServer, time.Hour)
		if err != nil {
			return fmt.Errorf("open the target server of the volume clone: %w", err)
		}
		spec.TargetNonRoot = targetServer.IsNonRoot()
		spec.TargetUser = targetServer.User
		transfer = e19CloneTransfer{source: sourceServer, target: targetServer}

		directory, err := os.MkdirTemp("", "coolify-volume-clone-")
		if err != nil {
			return fmt.Errorf("create the local clone directory: %w", err)
		}
		defer os.RemoveAll(directory)
		spec.LocalTempDir = directory
	}

	result, err := volumeops.CloneVolume(ctx, source, target, transfer, spec)
	if err != nil {
		return fmt.Errorf("clone volume %s: %w", j.SourceVolume, err)
	}
	if result.RememberDriverOptions {
		if _, err := db.Table("local_persistent_volumes").WhereEq("id", volume.ID).
			Update(ctx, db.Values{"ignores_compose_driver_options": true}); err != nil {
			return fmt.Errorf("remember the Compose declaration of volume %d: %w", volume.ID, err)
		}
	}

	return nil
}

// HostPathClone copies a bind-mount host path into another path, on the same
// server or on another one. It is the Go port of HostPathCloneJob.
type HostPathClone struct {
	SourcePath     string
	TargetPath     string
	SourceServerID int64
	TargetServerID int64
}

func (HostPathClone) JobOptions() queue.Options {
	return queue.Options{Queue: "go-high", Tries: 1, Timeout: time.Hour}
}

func (j HostPathClone) Handle(ctx context.Context) error {
	sourceServer, err := e19Server(ctx, j.SourceServerID)
	if err != nil {
		return err
	}
	source, err := e19ExecutorFor(sourceServer, time.Hour)
	if err != nil {
		return fmt.Errorf("open the source server of the host path clone: %w", err)
	}

	spec := volumeops.CloneSpec{
		SourcePath:    j.SourcePath,
		TargetPath:    j.TargetPath,
		SameServer:    j.SourceServerID == j.TargetServerID,
		SourceNonRoot: sourceServer.IsNonRoot(),
		SourceUser:    sourceServer.User,
	}

	var target volumeops.Executor
	var transfer volumeops.Transfer
	if !spec.SameServer {
		targetServer, serverErr := e19Server(ctx, j.TargetServerID)
		if serverErr != nil {
			return serverErr
		}
		target, err = e19ExecutorFor(targetServer, time.Hour)
		if err != nil {
			return fmt.Errorf("open the target server of the host path clone: %w", err)
		}
		spec.TargetNonRoot = targetServer.IsNonRoot()
		spec.TargetUser = targetServer.User
		spec.Token = e19CloneToken()
		transfer = e19CloneTransfer{source: sourceServer, target: targetServer}

		directory, err := os.MkdirTemp("", "coolify-hostpath-clone-")
		if err != nil {
			return fmt.Errorf("create the local clone directory: %w", err)
		}
		defer os.RemoveAll(directory)
		spec.LocalTempDir = directory
	}

	if err := volumeops.CloneHostPath(ctx, source, target, transfer, spec); err != nil {
		return fmt.Errorf("clone host path %s: %w", j.SourcePath, err)
	}

	return nil
}

// e19CloneTransfer downloads the archive from the source server and uploads it
// to the target server.
type e19CloneTransfer struct {
	source *models.Server
	target *models.Server
}

func (t e19CloneTransfer) Download(ctx context.Context, remotePath, localPath string) error {
	return e19SFTPTransfer{server: t.source}.Download(ctx, remotePath, localPath)
}

func (t e19CloneTransfer) Upload(ctx context.Context, localPath, remotePath string) error {
	return e19SFTPTransfer{server: t.target}.Upload(ctx, localPath, remotePath)
}

// e19StorageProject is the Compose project of a storage: the service UUID for
// a service container, else the UUID of the resource.
func e19StorageProject(ctx context.Context, volume *models.LocalPersistentVolume) string {
	if volume.ResourceType == nil || volume.ResourceID == nil {
		return ""
	}

	switch *volume.ResourceType {
	case models.ApplicationMorphName:
		application, err := model.Find[models.Application](ctx, *volume.ResourceID)
		if err != nil {
			return ""
		}

		return application.UUID

	case models.ServiceApplicationMorphName:
		application, err := model.Find[models.ServiceApplication](ctx, *volume.ResourceID)
		if err != nil {
			return ""
		}
		service, err := model.Find[models.Service](ctx, application.ServiceID)
		if err != nil {
			return ""
		}

		return service.UUID

	case models.ServiceDatabaseMorphName:
		database, err := model.Find[models.ServiceDatabase](ctx, *volume.ResourceID)
		if err != nil {
			return ""
		}
		service, err := model.Find[models.Service](ctx, database.ServiceID)
		if err != nil {
			return ""
		}

		return service.UUID

	case `App\Models\Service`:
		service, err := model.Find[models.Service](ctx, *volume.ResourceID)
		if err != nil {
			return ""
		}

		return service.UUID
	}

	return ""
}

// e19CloneToken names a temporary clone directory on a server.
func e19CloneToken() string {
	buffer := make([]byte, 8)
	if _, err := rand.Read(buffer); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}

	return hex.EncodeToString(buffer)
}
