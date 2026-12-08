package models

import (
	"context"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
)

// LocalPersistentVolume is a named Docker volume that, or a host path that, a
// resource mounts at a container path.
type LocalPersistentVolume struct {
	ID                          int64      `json:"id"`
	Name                        string     `json:"name"`
	MountPath                   string     `json:"mount_path"`
	HostPath                    *string    `json:"host_path"`
	ContainerID                 *string    `json:"container_id"`
	ResourceType                *string    `json:"resource_type"`
	ResourceID                  *int64     `json:"resource_id"`
	CreatedAt                   *time.Time `json:"created_at"`
	UpdatedAt                   *time.Time `json:"updated_at"`
	IsPreviewSuffixEnabled      bool       `json:"is_preview_suffix_enabled" db:"is_preview_suffix_enabled,default"`
	UUID                        string     `json:"uuid"`
	StandaloneSqliteID          *int64     `json:"standalone_sqlite_id"`
	IgnoresComposeDriverOptions bool       `json:"ignores_compose_driver_options" db:"ignores_compose_driver_options,default"`
}

// Creating gives the row its public id and applies the PHP path setters. The
// name keeps its spaces: LocalPersistentVolume does not use the trait that
// calls its customizeName, so the PHP model stores the submitted name as it is.
func (v *LocalPersistentVolume) Creating(_ context.Context) error {
	v.UUID = ensurePublicID(v.UUID)
	v.MountPath = m06StartSlash(v.MountPath)
	if v.HostPath != nil {
		path := m06HostPath(*v.HostPath)
		v.HostPath = &path
	}

	return nil
}

// Updating applies the PHP path setters to a write.
func (v *LocalPersistentVolume) Updating(_ context.Context, values db.Values) error {
	if raw, changed := values["mount_path"]; changed {
		path, ok := raw.(string)
		if !ok {
			return fmt.Errorf("mount_path holds %T, not a path", raw)
		}
		values["mount_path"] = m06StartSlash(path)
	}
	if raw, changed := values["host_path"]; changed {
		switch path := raw.(type) {
		case nil:
			values["host_path"] = nil
		case string:
			values["host_path"] = m06HostPath(path)
		default:
			return fmt.Errorf("host_path holds %T, not a path", raw)
		}
	}

	return nil
}

// HasDuplicateName reports whether another volume of the same resource uses
// this name. The table has a unique index on name, resource id, and resource
// type.
func (v *LocalPersistentVolume) HasDuplicateName(ctx context.Context) (bool, error) {
	if v.ResourceType == nil || v.ResourceID == nil {
		return false, nil
	}
	query := model.Query[LocalPersistentVolume]().
		WhereEq("name", v.Name).
		WhereEq("resource_id", *v.ResourceID).
		WhereEq("resource_type", *v.ResourceType)
	if v.ID != 0 {
		query = query.Where("id", "<>", v.ID)
	}

	exists, err := query.Exists(ctx)
	if err != nil {
		return false, fmt.Errorf("check the volume name %s: %w", v.Name, err)
	}

	return exists, nil
}

// IsServiceResource reports whether a service application or database owns the
// volume.
func (v *LocalPersistentVolume) IsServiceResource() bool {
	if v.ResourceType == nil {
		return false
	}

	return *v.ResourceType == ServiceApplicationMorphName || *v.ResourceType == ServiceDatabaseMorphName
}

// IsDockerComposeResource reports whether a Docker Compose application owns the
// volume. It reads the application the caller loaded, since the morph owner
// waits for M-16.
func (v *LocalPersistentVolume) IsDockerComposeResource(application *Application) bool {
	if v.ResourceType == nil || *v.ResourceType != ApplicationMorphName || application == nil {
		return false
	}

	return application.BuildPack == BuildPackDockerCompose
}

// SetMountPath is the PHP mount_path setter for a value that a caller has not
// assigned to the struct yet.
func (v *LocalPersistentVolume) SetMountPath(value string) {
	v.MountPath = m06StartSlash(value)
}

// SetHostPath is the PHP host_path setter for a value that a caller has not
// assigned to the struct yet.
func (v *LocalPersistentVolume) SetHostPath(value *string) {
	if value == nil {
		v.HostPath = nil

		return
	}
	path := m06HostPath(*value)
	v.HostPath = &path
}

// m06StartSlash trims a path and gives it a leading slash, as the PHP
// ->trim()->start('/') setter does.
func m06StartSlash(value string) string {
	value = strings.TrimSpace(value)
	if strings.HasPrefix(value, "/") {
		return value
	}

	return "/" + value
}

// m06HostPath keeps an empty host path empty, and gives a path with a value a
// leading slash.
func m06HostPath(value string) string {
	if value == "" {
		return value
	}

	return m06StartSlash(value)
}
