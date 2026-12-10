package avatar

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/internal/filedownload"
	"app/models"
)

// Kind says whose picture it is.
type Kind string

const (
	// KindUser is the profile picture of a user, stored at avatars/<id>/avatar.jpg.
	KindUser Kind = "user"
	// KindTeam is the picture of a team, stored at team-avatars/<id>/avatar.jpg.
	KindTeam Kind = "team"
)

func (k Kind) path(id int64) string {
	if k == KindTeam {
		return fmt.Sprintf("team-avatars/%d/avatar.jpg", id)
	}

	return fmt.Sprintf("avatars/%d/avatar.jpg", id)
}

// ErrStorageUnavailable means the S3 storage of a picture is gone or unusable.
var ErrStorageUnavailable = errors.New("the configured S3 storage is not available")

// Target is the row a picture belongs to and the columns that describe it.
// Update writes columns of that row; the owner of the row supplies it so a row
// with id 0 goes through its F-14 helper.
type Target struct {
	Kind        Kind
	ID          int64
	Path        *string
	StorageType *string
	S3StorageID *int64
	Update      func(ctx context.Context, values db.Values) error
}

// Store saves contents as the picture of target on the disk the instance
// settings pick, points the row at it, and removes the old file when the
// picture moved to another disk.
func Store(ctx context.Context, target Target, contents []byte) error {
	settings, err := models.InstanceSettingsFor(ctx)
	if err != nil {
		return fmt.Errorf("load the instance settings: %w", err)
	}

	storageType := "local"
	var s3ID *int64
	if settings.AvatarStorageType == "s3" && settings.AvatarS3StorageID != nil && *settings.AvatarS3StorageID != 0 {
		storageType = "s3"
		s3ID = settings.AvatarS3StorageID
	}

	disk, err := diskFor(ctx, storageType, s3ID)
	if err != nil {
		return err
	}
	storedPath := target.Kind.path(target.ID)
	if err := disk.put(ctx, storedPath, contents); err != nil {
		return fmt.Errorf("store the picture: %w", err)
	}

	oldType := valueOr(target.StorageType, "local")
	moved := oldType != storageType || !sameID(target.S3StorageID, s3ID)

	// updated_at moves even when the path stays the same: it is the cache buster
	// of the picture's URL, as the touch() of the PHP service.
	if err := target.Update(ctx, db.Values{
		"avatar_path":          storedPath,
		"avatar_storage_type":  storageType,
		"avatar_s3_storage_id": s3ID,
		"updated_at":           date.Now(ctx),
	}); err != nil {
		return fmt.Errorf("point the row at the picture: %w", err)
	}

	if target.Path != nil && *target.Path != "" && moved {
		if old, err := diskFor(ctx, oldType, target.S3StorageID); err == nil {
			// The old copy is already unreachable; a failed delete only leaves a stray file.
			_ = old.delete(ctx, *target.Path)
		}
	}

	return nil
}

// Contents returns the stored picture, or false when the row has none, its
// disk is unavailable, or the file is gone.
func Contents(ctx context.Context, target Target) ([]byte, bool) {
	if target.Path == nil || *target.Path == "" {
		return nil, false
	}
	disk, err := diskFor(ctx, valueOr(target.StorageType, "local"), target.S3StorageID)
	if err != nil {
		return nil, false
	}
	contents, found, err := disk.get(ctx, *target.Path)
	if err != nil || !found {
		return nil, false
	}

	return contents, true
}

// Delete removes the file of the picture and clears the columns.
func Delete(ctx context.Context, target Target) error {
	if target.Path != nil && *target.Path != "" {
		disk, err := diskFor(ctx, valueOr(target.StorageType, "local"), target.S3StorageID)
		if err != nil {
			return err
		}
		if err := disk.delete(ctx, *target.Path); err != nil {
			return fmt.Errorf("delete the picture: %w", err)
		}
	}

	return target.Update(ctx, db.Values{
		"avatar_path":          nil,
		"avatar_storage_type":  nil,
		"avatar_s3_storage_id": nil,
	})
}

// RemoveFile deletes the file of the picture and leaves the row alone, for a row that is
// about to be deleted. A missing disk is ignored.
func RemoveFile(ctx context.Context, target Target) {
	if target.Path == nil || *target.Path == "" {
		return
	}
	if disk, err := diskFor(ctx, valueOr(target.StorageType, "local"), target.S3StorageID); err == nil {
		_ = disk.delete(ctx, *target.Path)
	}
}

type disk interface {
	put(ctx context.Context, name string, contents []byte) error
	get(ctx context.Context, name string) ([]byte, bool, error)
	delete(ctx context.Context, name string) error
}

func diskFor(ctx context.Context, storageType string, s3ID *int64) (disk, error) {
	if storageType != "s3" {
		return localDisk{root: config.From(ctx).App.StoragePath("app", "images")}, nil
	}
	if s3ID == nil {
		return nil, ErrStorageUnavailable
	}

	storage, err := models.S3StoragesOnly(model.Query[models.S3Storage]().
		WhereEq("id", *s3ID).
		WhereEq("is_usable", true)).First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return nil, ErrStorageUnavailable
		}

		return nil, fmt.Errorf("load S3 storage %d: %w", *s3ID, err)
	}

	return s3Disk{storage: &storage}, nil
}

// localDisk is the "images" disk: files under storage/app/images.
type localDisk struct{ root string }

// resolve joins name under the root and refuses a name that leaves it, so a
// stored avatar_path can never read or delete a file elsewhere.
func (d localDisk) resolve(name string) (string, error) {
	cleaned := path.Clean("/" + name)
	if cleaned == "/" || strings.Contains(name, "\x00") {
		return "", fmt.Errorf("invalid picture path %q", name)
	}

	return filepath.Join(d.root, filepath.FromSlash(cleaned)), nil
}

func (d localDisk) put(_ context.Context, name string, contents []byte) error {
	full, err := d.resolve(name)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
		return fmt.Errorf("create %s: %w", filepath.Dir(full), err)
	}
	temporary, err := os.CreateTemp(filepath.Dir(full), ".avatar-*")
	if err != nil {
		return fmt.Errorf("create a temporary file: %w", err)
	}
	defer func() { _ = os.Remove(temporary.Name()) }()

	if _, err := temporary.Write(contents); err != nil {
		_ = temporary.Close()

		return fmt.Errorf("write the picture: %w", err)
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("write the picture: %w", err)
	}
	if err := os.Chmod(temporary.Name(), 0o640); err != nil {
		return fmt.Errorf("set the picture mode: %w", err)
	}

	return os.Rename(temporary.Name(), full)
}

func (d localDisk) get(_ context.Context, name string) ([]byte, bool, error) {
	full, err := d.resolve(name)
	if err != nil {
		return nil, false, nil
	}
	contents, err := os.ReadFile(full)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("read the picture: %w", err)
	}

	return contents, true, nil
}

func (d localDisk) delete(_ context.Context, name string) error {
	full, err := d.resolve(name)
	if err != nil {
		return nil
	}
	if err := os.Remove(full); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("delete the picture: %w", err)
	}

	return nil
}

// s3Disk reaches the picture through presigned requests of the storage.
type s3Disk struct{ storage *models.S3Storage }

func (d s3Disk) put(ctx context.Context, name string, contents []byte) error {
	address, headers, err := filedownload.UploadURL(d.storage, name, "avatar.jpg", date.Now(ctx))
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPut, address, bytes.NewReader(contents))
	if err != nil {
		return err
	}
	for _, header := range headers {
		request.Header.Set(header[0], header[1])
	}
	request.Header.Set("Content-Type", ContentType)

	response, err := d.send(request)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode >= 300 {
		return fmt.Errorf("S3 answered %d to the upload", response.StatusCode)
	}

	return nil
}

func (d s3Disk) get(ctx context.Context, name string) ([]byte, bool, error) {
	address, err := filedownload.DownloadURL(d.storage, name, date.Now(ctx))
	if err != nil {
		return nil, false, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, false, err
	}
	response, err := d.send(request)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode == http.StatusNotFound {
		return nil, false, nil
	}
	if response.StatusCode >= 300 {
		return nil, false, fmt.Errorf("S3 answered %d to the download", response.StatusCode)
	}
	contents, err := io.ReadAll(io.LimitReader(response.Body, MaxKilobytes*1024))
	if err != nil {
		return nil, false, err
	}

	return contents, true, nil
}

func (d s3Disk) delete(ctx context.Context, name string) error {
	return filedownload.Delete(ctx, filedownload.HTTPClient(d.storage), d.storage, name)
}

func (d s3Disk) send(request *http.Request) (*http.Response, error) {
	client := filedownload.HTTPClient(d.storage)
	client.Timeout = 30 * time.Second

	return client.Do(request)
}

func valueOr(value *string, fallback string) string {
	if value == nil || *value == "" {
		return fallback
	}

	return *value
}

func sameID(a, b *int64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}

	return *a == *b
}
