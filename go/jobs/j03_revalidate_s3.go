package jobs

// J-03: RevalidateUnusableS3Storages retests the backup storages that failed
// validation, so a storage that is reachable again becomes usable without an
// admin visiting every one of them.

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/internal/filedownload"
	"app/internal/remotefs"
	"app/models"
)

const (
	// j03S3TimeBudgetSeconds is TIME_BUDGET_SECONDS: each run stops before the
	// queue timeout, so a slow endpoint does not fail the whole run.
	j03S3TimeBudgetSeconds = 1200
	// j03S3CursorKey is CURSOR_CACHE_KEY: the last id tested, so the next run
	// continues after it.
	j03S3CursorKey = "revalidate-unusable-s3-storages:last-id"
	// j03S3CursorTTL stands for Cache::forever.
	j03S3CursorTTL = 100 * 365 * 24 * time.Hour
)

// RevalidateUnusableS3Storages retests the unusable storages in id order.
type RevalidateUnusableS3Storages struct {
	// Test proves that a storage answers. A worker leaves it nil and gets the
	// connection test of a saved storage.
	Test func(ctx context.Context, storage *models.S3Storage) error `json:"-"`
	// Budget bounds one run. Zero uses j03S3TimeBudgetSeconds.
	Budget time.Duration `json:"-"`
	// Now is the clock. Nil uses the job clock.
	Now func() time.Time `json:"-"`
}

// JobOptions matches the PHP job: one try and a half hour timeout.
func (RevalidateUnusableS3Storages) JobOptions() queue.Options {
	return queue.Options{Queue: "go-maintenance", Tries: 1, Timeout: 30 * time.Minute}
}

// Handle stops at the deadline and keeps the cursor, so the next hourly run
// continues instead of retesting the slow storages from the start.
func (j RevalidateUnusableS3Storages) Handle(ctx context.Context) error {
	now := time.Now
	if j.Now != nil {
		now = j.Now
	}
	budget := j.Budget
	if budget <= 0 {
		budget = j03S3TimeBudgetSeconds * time.Second
	}
	deadline := now().Add(budget)
	test := j.Test
	if test == nil {
		test = j03ProbeStorage
	}

	lastID, hasLastID, err := cache.Get[int64](ctx, j03S3CursorKey)
	if err != nil {
		return fmt.Errorf("read the S3 revalidation cursor: %w", err)
	}

	query := model.Query[models.S3Storage]().WhereEq("is_usable", false)
	if hasLastID {
		query = query.WhereGt("id", lastID)
	}

	completed := true
	for chunk, chunkErr := range query.ChunkByID(ctx, 100) {
		if chunkErr != nil {
			return fmt.Errorf("list the unusable storages: %w", chunkErr)
		}
		for index := range chunk {
			storage := &chunk[index]
			if !now().Before(deadline) {
				completed = false

				break
			}

			// A storage that still fails stays unusable; the next run retests it.
			if testErr := j03SaveStorageTest(ctx, storage, test); testErr != nil {
				slog.WarnContext(ctx, "the backup storage is still unusable", "storage_id", storage.ID, "error", testErr)
			}
			if err := cache.Put(ctx, j03S3CursorKey, storage.ID, j03S3CursorTTL); err != nil {
				return fmt.Errorf("save the S3 revalidation cursor: %w", err)
			}
		}
		if !completed {
			break
		}
	}

	if completed {
		if err := cache.Forget(ctx, j03S3CursorKey); err != nil {
			return fmt.Errorf("clear the S3 revalidation cursor: %w", err)
		}
	}

	return nil
}

// j03SaveStorageTest proves that a saved storage answers and stores the
// result, as S3Storage::testConnection(shouldSave: true) does. The PHP method
// also asks a transactional email to the admins once; that template is not
// ported yet, so unusable_email_sent stays as it is here.
func j03SaveStorageTest(ctx context.Context, storage *models.S3Storage, test func(context.Context, *models.S3Storage) error) error {
	err := test(ctx, storage)
	values := db.Values{"is_usable": err == nil}
	if err == nil {
		values["unusable_email_sent"] = false
	}
	if updateErr := model.Update(ctx, storage, values); updateErr != nil {
		return fmt.Errorf("save the connection test of storage %d: %w", storage.ID, updateErr)
	}

	return err
}

// j03ProbeStorage lists the root of the storage with its saved settings.
func j03ProbeStorage(ctx context.Context, storage *models.S3Storage) error {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()

	basePath, err := storage.BasePath()
	if err != nil {
		return err
	}
	host, port := j03StorageEndpointHost(storage)

	switch storage.StorageType() {
	case models.BackupStorageSftp:
		privateKey := ""
		key, err := storage.SftpPrivateKey(ctx)
		if err != nil {
			return err
		}
		if key != nil && key.PrivateKey != nil {
			privateKey = key.PrivateKey.Value
		}
		filesystem := remotefs.NewSFTP(remotefs.SFTPOptions{
			Host:           host,
			Port:           port,
			Username:       storage.Key.Value,
			Password:       storage.Secret.Value,
			PrivateKey:     privateKey,
			PinnedHostKey:  strings.TrimSpace(j03StringValue(storage.SftpHostKey)),
			Root:           basePath,
			ConnectTimeout: 15 * time.Second,
			StallTimeout:   15 * time.Second,
		})
		defer func() { _ = filesystem.Close() }()
		if _, err := filesystem.List(ctx, "", false); err != nil {
			return err
		}
		if strings.TrimSpace(j03StringValue(storage.SftpHostKey)) == "" {
			if presented := filesystem.PresentedHostKey(); presented != "" {
				storage.SftpHostKey = &presented
				if err := model.Update(ctx, storage, db.Values{"sftp_host_key": presented}); err != nil {
					return err
				}
			}
		}

		return nil
	case models.BackupStorageFtps:
		filesystem, err := remotefs.NewFTPS(remotefs.FTPSOptions{
			Host:           host,
			Port:           port,
			Username:       storage.Key.Value,
			Password:       storage.Secret.Value,
			Root:           basePath,
			ConnectTimeout: 15 * time.Second,
			RequestTimeout: 15 * time.Second,
			StallTimeout:   15 * time.Second,
		})
		if err != nil {
			return err
		}
		_, err = filesystem.List(ctx, "", false)

		return err
	case models.BackupStorageWebdav:
		baseURL := j03StringValue(storage.Endpoint)
		if storage.Key.Value != "" {
			if parsed, parseErr := url.Parse(baseURL); parseErr == nil {
				parsed.User = url.UserPassword(storage.Key.Value, storage.Secret.Value)
				baseURL = parsed.String()
			}
		}
		filesystem, err := remotefs.NewWebDAV(remotefs.WebDAVOptions{BaseURL: baseURL})
		if err != nil {
			return err
		}
		_, err = filesystem.List(ctx, "", false)

		return err
	default:
		return filedownload.A16ListBucket(ctx, filedownload.HTTPClient(storage), storage)
	}
}

func j03StorageEndpointHost(storage *models.S3Storage) (string, int) {
	host := ""
	if parsed, err := url.Parse(strings.TrimSpace(j03StringValue(storage.Endpoint))); err == nil {
		host = strings.Trim(parsed.Hostname(), "[]")
	}
	port := storage.EndpointPort()
	if port == 0 {
		port = 22
	}

	return host, port
}

func j03StringValue(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}
