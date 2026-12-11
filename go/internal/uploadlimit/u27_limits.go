// Package uploadlimit holds the disk and byte budgets of uploads: the hourly
// byte quota of database backup uploads (App\Support\DatabaseImport\UploadByteQuota)
// and the budget of the temporary uploads that the Livewire upload endpoint
// accepted (App\Http\Middleware\LimitLivewireUploads).
package uploadlimit

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/config"
)

const (
	// MinFreeBytes is what must stay free on the disk for the database, Redis
	// and Docker (LimitLivewireUploads::MIN_FREE_BYTES).
	MinFreeBytes int64 = 2 * 1024 * 1024 * 1024

	// BackupBytesPerHour is one full upload and one retry of it
	// (UploadByteQuota::BYTES_PER_HOUR, twice StartDatabaseImport::MAX_BYTES).
	BackupBytesPerHour int64 = 2 * 10 * 1024 * 1024 * 1024

	// TemporaryUserBytesPerHour is what one user may upload in one hour after
	// the last upload (LimitLivewireUploads::USER_BYTES_PER_HOUR).
	TemporaryUserBytesPerHour int64 = 1024 * 1024 * 1024

	// TemporaryDirectoryBytes is what all temporary uploads together may use
	// (LimitLivewireUploads::MAX_DIRECTORY_BYTES).
	TemporaryDirectoryBytes int64 = 2 * 1024 * 1024 * 1024

	backupDecay        = time.Hour
	temporaryLockTTL   = 30 * time.Second
	temporaryLockWait  = 10 * time.Second
	temporaryReserved  = "livewire-uploads:reserved"
	temporaryUserKey   = "livewire-uploads:user:"
	backupKeyPrefix    = "database-import-upload-bytes:"
	temporaryBudgetTTL = time.Hour
)

// Error is a refusal with the HTTP status that PHP answers with.
type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string { return e.Message }

// FreeBytes reports the free space of the disk that holds path.
var FreeBytes = freeBytes

// ConsumeBackupBytes counts the bytes of one received backup chunk for the
// user, as UploadByteQuota::consume() does. It refuses with 507 when the disk
// under storageRoot would drop below MinFreeBytes, and with 429 when the user
// would go over the hourly quota; the bytes are not counted then.
func ConsumeBackupBytes(ctx context.Context, userID, bytes int64, storageRoot string) error {
	bytes = max(0, bytes)

	if free, ok := FreeBytes(storageRoot); ok && free-bytes < MinFreeBytes {
		return &Error{Status: http.StatusInsufficientStorage, Message: "Not enough free disk space for uploads."}
	}

	key := backupKeyPrefix + strconv.FormatInt(userID, 10)
	total, err := cache.IncrementOrAdd(ctx, key, bytes, backupDecay)
	if err != nil {
		return fmt.Errorf("count the upload bytes of user %d: %w", userID, err)
	}
	if total > BackupBytesPerHour {
		if _, _, err := cache.Increment(ctx, key, -bytes); err != nil {
			return fmt.Errorf("return the upload bytes of user %d: %w", userID, err)
		}

		return &Error{Status: http.StatusTooManyRequests, Message: "Upload limit reached. Please try again in an hour."}
	}

	return nil
}

// ReserveTemporary checks the limits of a temporary upload and reserves its
// bytes in one locked step, so concurrent uploads see each other. The caller
// runs the upload and then calls the returned function with whether it
// succeeded: the reservation always ends, and the bytes of a failed upload
// also go back to the user's hourly budget. directory is the folder of the
// temporary files and uploadWindow is the longest time one upload may take.
func ReserveTemporary(ctx context.Context, userID, incoming int64, directory string, uploadWindow time.Duration) (func(successful bool), error) {
	incoming = max(0, incoming)
	budgetKey := temporaryUserKey + strconv.FormatInt(userID, 10)

	err := cache.Lock(temporaryReserved+":lock", temporaryLockTTL).BlockRun(ctx, temporaryLockWait, func(ctx context.Context) error {
		userBytes, err := counter(ctx, budgetKey)
		if err != nil {
			return err
		}
		if userBytes+incoming > TemporaryUserBytesPerHour {
			return &Error{Status: http.StatusTooManyRequests, Message: "Upload limit reached. Try again later."}
		}

		reserved, err := counter(ctx, temporaryReserved)
		if err != nil {
			return err
		}
		room, err := hasRoomFor(directory, reserved+incoming)
		if err != nil {
			return err
		}
		if !room {
			return &Error{Status: http.StatusInsufficientStorage, Message: "Not enough free disk space for uploads."}
		}

		// Put also sets the expiry again and clears a negative value that a late release left behind.
		if err := cache.Put(ctx, budgetKey, userBytes+incoming, temporaryBudgetTTL); err != nil {
			return fmt.Errorf("reserve the upload budget of user %d: %w", userID, err)
		}
		if err := cache.Put(ctx, temporaryReserved, reserved+incoming, uploadWindow); err != nil {
			return fmt.Errorf("reserve the upload bytes: %w", err)
		}

		return nil
	})
	var timeout *cache.LockTimeoutError
	switch {
	case errors.As(err, &timeout):
		return nil, &Error{Status: http.StatusTooManyRequests, Message: "Too many uploads at the same time. Try again later."}
	case err != nil:
		return nil, err
	}

	return func(successful bool) {
		// The release must run even when the request context is canceled.
		release := context.WithoutCancel(ctx)
		_, _, _ = cache.Increment(release, temporaryReserved, -incoming)
		if !successful {
			_, _, _ = cache.Increment(release, budgetKey, -incoming)
		}
	}, nil
}

// TemporaryUploadWindow is the longest time one temporary upload may take
// (FileUploadConfiguration::maxUploadTime(), 5 minutes).
const TemporaryUploadWindow = 5 * time.Minute

// ReserveUpload is ReserveTemporary for an upload that a handler receives in one
// request, such as an icon or an avatar, with the temporary directory and the
// window of the Livewire upload endpoint. The caller calls the returned
// function with whether the upload succeeded.
func ReserveUpload(ctx context.Context, userID, incoming int64) (func(successful bool), error) {
	return ReserveTemporary(ctx, userID, incoming, config.From(ctx).App.StoragePath("app", "livewire-tmp"), TemporaryUploadWindow)
}

func counter(ctx context.Context, key string) (int64, error) {
	value, found, err := cache.Get[int64](ctx, key)
	if err != nil {
		return 0, fmt.Errorf("read the upload counter %s: %w", key, err)
	}
	if !found {
		return 0, nil
	}

	return max(0, value), nil
}

// hasRoomFor reports whether the temporary directory may grow by incoming
// bytes: its files plus the incoming bytes stay under TemporaryDirectoryBytes,
// and the disk keeps MinFreeBytes free.
func hasRoomFor(directory string, incoming int64) (bool, error) {
	var used int64
	err := filepath.WalkDir(directory, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}

			return err
		}
		if entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			// The cleanup job can delete a file after the listing; only a missing file counts as zero.
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}

			return err
		}
		used += info.Size()

		return nil
	})
	if err != nil {
		return false, fmt.Errorf("measure the temporary uploads: %w", err)
	}
	if used+incoming > TemporaryDirectoryBytes {
		return false, nil
	}

	probe := directory
	for {
		if _, err := os.Stat(probe); err == nil {
			break
		}
		parent := filepath.Dir(probe)
		if parent == probe {
			return true, nil
		}
		probe = parent
	}
	if free, ok := FreeBytes(probe); ok && free-incoming < MinFreeBytes {
		return false, nil
	}

	return true, nil
}
