package commands

// J-06: CleanupDatabaseImportUploads is the Go port of
// cleanup:database-import-uploads. It deletes the staged uploads that nobody
// imported within a day, under the import lock of their database.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"go.laravel.com/cache"
	laravelconfig "go.laravel.com/config"
	"go.laravel.com/console"
	"go.laravel.com/storage"
)

// j06ImportUploadMaxAge is CleanupDatabaseImportUploads::MAX_AGE_HOURS.
const j06ImportUploadMaxAge = 24 * time.Hour

// j06ImportLockSeconds is StartDatabaseImport::LOCK_SECONDS.
const j06ImportLockSeconds = 60

// CleanupDatabaseImportUploads removes the staged database import uploads that
// were not imported within a day.
type CleanupDatabaseImportUploads struct {
	// Root overrides the local disk root. Empty uses the configured disk.
	Root string
}

func (*CleanupDatabaseImportUploads) Name() string { return "cleanup:database-import-uploads" }

func (*CleanupDatabaseImportUploads) Description() string {
	return "Delete staged database import uploads that were not imported within a day"
}

func (c *CleanupDatabaseImportUploads) Run(ctx context.Context, con *console.Console) error {
	disk, root, err := j06UploadsDisk(ctx, c.Root)
	if err != nil {
		return err
	}

	deleted := 0
	cutoff := time.Now().Add(-j06ImportUploadMaxAge)

	teams, err := j06Directories(ctx, disk, "upload/imports")
	if err != nil {
		return err
	}
	for _, teamDirectory := range teams {
		databases, err := j06Directories(ctx, disk, teamDirectory)
		if err != nil {
			return err
		}
		for _, databaseDirectory := range databases {
			uploads, err := j06Directories(ctx, disk, databaseDirectory)
			if err != nil {
				return err
			}
			for _, uploadDirectory := range uploads {
				old, err := j06UploadDirectoryIsOld(ctx, disk, root, uploadDirectory, cutoff)
				if err != nil {
					return err
				}
				if !old {
					continue
				}
				removed, err := j06DeleteUnlessImporting(ctx, disk, uploadDirectory, filepath.Base(databaseDirectory))
				if err != nil {
					return err
				}
				if removed {
					deleted++
				}
			}
			if err := j06DeleteIfEmpty(ctx, disk, databaseDirectory); err != nil {
				return err
			}
		}
		if err := j06DeleteIfEmpty(ctx, disk, teamDirectory); err != nil {
			return err
		}
	}

	uploads, err := j06Directories(ctx, disk, "upload")
	if err != nil {
		return err
	}
	for _, uploadDirectory := range uploads {
		if uploadDirectory == "upload/imports" {
			continue
		}
		old, err := j06UploadDirectoryIsOld(ctx, disk, root, uploadDirectory, cutoff)
		if err != nil {
			return err
		}
		if !old {
			continue
		}
		removed, err := j06DeleteUnlessImporting(ctx, disk, uploadDirectory, filepath.Base(uploadDirectory))
		if err != nil {
			return err
		}
		if removed {
			deleted++
		}
	}

	con.Infof("Deleted %d staged database import upload(s).", deleted)

	return nil
}

// j06UploadsDisk returns the disk the uploads are staged on and its local root
// when it has one. Coolify's own local disk is storage_path('app'), not the
// framework's storage/app/private default.
func j06UploadsDisk(ctx context.Context, override string) (*storage.Disk, string, error) {
	root := override
	if root == "" {
		filesystems := laravelconfig.From(ctx).Filesystems
		if filesystems.Default != "" && filesystems.Default != "local" {
			return storage.From(ctx), "", nil
		}
		root = "storage/app"
	}

	built, err := storage.From(ctx).Build(laravelconfig.LocalDisk{Root: root})
	if err != nil {
		return nil, "", fmt.Errorf("open the upload disk: %w", err)
	}

	return built, root, nil
}

// j06Directories lists the direct subdirectories of a directory on disk.
func j06Directories(ctx context.Context, disk *storage.Disk, directory string) ([]string, error) {
	directories := []string{}
	for path, err := range disk.Directories(ctx, directory) {
		if err != nil {
			return nil, fmt.Errorf("list the directories of %s: %w", directory, err)
		}
		directories = append(directories, path)
	}

	return directories, nil
}

// j06UploadDirectoryIsOld reports whether every file in the directory was
// written before the cutoff. A directory without files uses its own time.
func j06UploadDirectoryIsOld(ctx context.Context, disk *storage.Disk, root, directory string, cutoff time.Time) (bool, error) {
	latest := time.Time{}
	for path, err := range disk.AllFiles(ctx, directory) {
		if err != nil {
			return false, fmt.Errorf("list the files of %s: %w", directory, err)
		}
		modified, err := disk.LastModified(ctx, path)
		if err != nil {
			return false, fmt.Errorf("read the time of %s: %w", path, err)
		}
		if modified.After(latest) {
			latest = modified
		}
	}

	if latest.IsZero() {
		// Without files the directory's own time decides. A disk without a
		// local root cannot read it, so the directory counts as fresh; the
		// empty-directory pass still removes it.
		if root == "" {
			return false, nil
		}
		info, err := os.Stat(filepath.Join(root, directory))
		if err != nil {
			return true, nil
		}
		latest = info.ModTime()
	}

	return latest.Before(cutoff), nil
}

// j06DeleteUnlessImporting deletes the directory while it holds the lock of
// its database, so an upload that a running import copies is never removed.
func j06DeleteUnlessImporting(ctx context.Context, disk *storage.Disk, directory, databaseUUID string) (bool, error) {
	lock := cache.Lock("database-import:"+databaseUUID, j06ImportLockSeconds*time.Second)

	acquired, err := lock.Acquire(ctx)
	if err != nil {
		return false, fmt.Errorf("lock the import of %s: %w", databaseUUID, err)
	}
	if !acquired {
		return false, nil
	}
	defer func() { _, _ = lock.Release(ctx) }()

	if err := disk.DeleteDirectory(ctx, directory); err != nil {
		return false, fmt.Errorf("delete %s: %w", directory, err)
	}

	return true, nil
}

// j06DeleteIfEmpty removes a directory that holds no file and no directory.
func j06DeleteIfEmpty(ctx context.Context, disk *storage.Disk, directory string) error {
	files, err := j06List(ctx, disk, directory, false)
	if err != nil {
		return err
	}
	directories, err := j06List(ctx, disk, directory, true)
	if err != nil {
		return err
	}
	if len(files) > 0 || len(directories) > 0 {
		return nil
	}

	if err := disk.DeleteDirectory(ctx, directory); err != nil {
		return fmt.Errorf("delete the empty directory %s: %w", directory, err)
	}

	return nil
}

// j06List lists every file, or every directory, below directory.
func j06List(ctx context.Context, disk *storage.Disk, directory string, directories bool) ([]string, error) {
	paths := []string{}
	sequence := disk.AllFiles(ctx, directory)
	if directories {
		sequence = disk.AllDirectories(ctx, directory)
	}

	for path, err := range sequence {
		if err != nil {
			return nil, fmt.Errorf("list %s: %w", directory, err)
		}
		paths = append(paths, path)
	}

	return paths, nil
}
