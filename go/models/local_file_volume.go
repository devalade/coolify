package models

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
)

// Local file volume limits and the placeholders that a read stores instead of
// content it cannot show.
const (
	LocalFileVolumeMaxContentSize      = 5_242_880
	LocalFileVolumeBinaryPlaceholder   = "[binary file]"
	LocalFileVolumeTooLargePlaceholder = "[file too large to display]"
)

// ServiceApplicationMorphName is the resource_type of a service application.
// The morph map itself arrives with M-16.
const ServiceApplicationMorphName = `App\Models\ServiceApplication`

// ServiceDatabaseMorphName is the resource_type of a service database.
const ServiceDatabaseMorphName = `App\Models\ServiceDatabase`

// ErrLocalFileVolumeHasBackups is returned when a directory backup schedule
// still points at the file.
var ErrLocalFileVolumeHasBackups = errors.New("delete this directory backup schedule and its archives before deleting the directory")

// LocalFileVolume is a file or directory that Coolify writes next to a
// resource on its server. Its content is stored encrypted and written when the
// resource is deployed or started.
type LocalFileVolume struct {
	ID                     int64                    `json:"id"`
	UUID                   string                   `json:"uuid"`
	FsPath                 string                   `json:"fs_path"`
	MountPath              *string                  `json:"mount_path"`
	Content                *crypt.Encrypted[string] `json:"-" db:"content"`
	ResourceType           *string                  `json:"resource_type"`
	ResourceID             *int64                   `json:"resource_id"`
	CreatedAt              *time.Time               `json:"created_at"`
	UpdatedAt              *time.Time               `json:"updated_at"`
	IsDirectory            bool                     `json:"is_directory" db:"is_directory,default"`
	Chown                  *string                  `json:"chown"`
	Chmod                  *string                  `json:"chmod"`
	IsBasedOnGit           bool                     `json:"is_based_on_git" db:"is_based_on_git,default"`
	IsPreviewSuffixEnabled bool                     `json:"is_preview_suffix_enabled" db:"is_preview_suffix_enabled,default"`
	IsHostFile             bool                     `json:"is_host_file" db:"is_host_file,default"`
	FsPathHash             string                   `json:"fs_path_hash" db:"fs_path_hash"`
	VariableFsPath         *string                  `json:"variable_fs_path"`

	// PreviewPullRequestID is the pull request whose preview path a copy
	// writes. It is never saved: the row keeps the path of the application.
	PreviewPullRequestID int64 `json:"-" db:"-"`
}

// Creating gives the row its public id and the hash of its host path.
func (v *LocalFileVolume) Creating(_ context.Context) error {
	v.UUID = ensurePublicID(v.UUID)
	v.FsPathHash = localFileVolumePathHash(v.FsPath)

	return nil
}

// Updating keeps the path hash in step with a changed host path.
func (v *LocalFileVolume) Updating(_ context.Context, values db.Values) error {
	if raw, changed := values["fs_path"]; changed {
		path, ok := raw.(string)
		if !ok {
			return fmt.Errorf("fs_path holds %T, not a path", raw)
		}
		values["fs_path_hash"] = localFileVolumePathHash(path)
	}

	return nil
}

// Deleting refuses to delete a directory that a backup schedule still uses.
func (v *LocalFileVolume) Deleting(ctx context.Context) error {
	exists, err := db.Table("scheduled_volume_backups").
		WhereEq("backupable_type", `App\Models\LocalFileVolume`).
		WhereEq("backupable_id", v.ID).
		Exists(ctx)
	if err != nil {
		return fmt.Errorf("check the backup schedules of local file volume %d: %w", v.ID, err)
	}
	if exists {
		return ErrLocalFileVolumeHasBackups
	}

	return nil
}

// Service returns the service that owns the volume, or nil when the owner is
// not a service application or database. The morph owner itself waits for
// M-16.
func (v *LocalFileVolume) Service(ctx context.Context) (*Service, error) {
	if !v.IsServiceResource() || v.ResourceID == nil {
		return nil, nil
	}
	switch *v.ResourceType {
	case ServiceApplicationMorphName:
		application, err := model.Find[ServiceApplication](ctx, *v.ResourceID)
		if err != nil {
			return nil, fmt.Errorf("load the service application %d: %w", *v.ResourceID, err)
		}

		service, err := model.Find[Service](ctx, application.ServiceID)
		if err != nil {
			return nil, fmt.Errorf("load the service %d: %w", application.ServiceID, err)
		}

		return &service, nil
	case ServiceDatabaseMorphName:
		database, err := model.Find[ServiceDatabase](ctx, *v.ResourceID)
		if err != nil {
			return nil, fmt.Errorf("load the service database %d: %w", *v.ResourceID, err)
		}

		service, err := model.Find[Service](ctx, database.ServiceID)
		if err != nil {
			return nil, fmt.Errorf("load the service %d: %w", database.ServiceID, err)
		}

		return &service, nil
	}

	return nil, nil
}

// IsBinary reports whether the stored content is the binary placeholder.
func (v *LocalFileVolume) IsBinary() bool {
	return m06PlainString(v.Content) == LocalFileVolumeBinaryPlaceholder
}

// IsTooLarge reports whether the stored content is the too-large placeholder.
func (v *LocalFileVolume) IsTooLarge() bool {
	return m06PlainString(v.Content) == LocalFileVolumeTooLargePlaceholder
}

// IsServiceResource reports whether a service application or database owns the
// volume.
func (v *LocalFileVolume) IsServiceResource() bool {
	if v.ResourceType == nil {
		return false
	}

	return *v.ResourceType == ServiceApplicationMorphName || *v.ResourceType == ServiceDatabaseMorphName
}

// IsForPullRequest reports whether the copy writes the path of a preview.
func (v *LocalFileVolume) IsForPullRequest() bool {
	return v.PreviewPullRequestID != 0
}

// ForPullRequest returns a copy that appends the pull request suffix to its
// path, unless the storage turns the suffix off. The row itself keeps the path
// of the application.
func (v LocalFileVolume) ForPullRequest(pullRequestID int64) LocalFileVolume {
	if pullRequestID != 0 && !v.IsPreviewSuffixEnabled {
		pullRequestID = 0
	}
	v.PreviewPullRequestID = pullRequestID

	return v
}

// ResolvedFsPath is the host path that the volume writes to. A relative path
// is inside the resource directory, and a preview copy appends its suffix.
func (v LocalFileVolume) ResolvedFsPath(workdir string) string {
	path := strings.TrimSpace(v.FsPath)
	if !strings.HasPrefix(path, "/") && !strings.HasPrefix(path, "~") {
		if strings.HasPrefix(path, ".") {
			path = path[1:]
		}
		path = strings.TrimLeft(path, "/")
		if path == "" {
			path = strings.TrimRight(workdir, "/")
		} else {
			path = strings.TrimRight(workdir, "/") + "/" + path
		}
	}

	return m06AddPreviewDeploymentSuffix(path, v.PreviewPullRequestID)
}

// HasContentToWrite reports whether Coolify writes the file from its content
// when the file is missing on the server. Files from Git, host files, and the
// binary or large placeholders are not written.
func (v *LocalFileVolume) HasContentToWrite() bool {
	return !v.IsDirectory &&
		!v.IsHostFile &&
		!v.IsBasedOnGit &&
		!v.IsBinary() &&
		!v.IsTooLarge()
}

// LocalFileVolumeContentFromBoundedRead turns a bounded read into its content,
// or the too-large placeholder when the read reached the limit.
func LocalFileVolumeContentFromBoundedRead(content *string) string {
	if content == nil {
		return ""
	}
	if len(*content) > LocalFileVolumeMaxContentSize {
		return LocalFileVolumeTooLargePlaceholder
	}

	return *content
}

// m06AddPreviewDeploymentSuffix appends -pr-<id> to a name of a preview.
func m06AddPreviewDeploymentSuffix(name string, pullRequestID int64) string {
	if pullRequestID == 0 {
		return name
	}

	return fmt.Sprintf("%s-pr-%d", name, pullRequestID)
}

func localFileVolumePathHash(path string) string {
	sum := sha256.Sum256([]byte(path))

	return hex.EncodeToString(sum[:])
}
