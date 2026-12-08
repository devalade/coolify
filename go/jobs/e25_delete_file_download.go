package jobs

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/internal/filedownload"
	"app/models"
)

// DeleteFileDownload removes a file browser download from S3 when its link
// expires. The bucket lifecycle rule removes anything this job misses after one
// day.
type DeleteFileDownload struct {
	S3StorageID int64
	Key         string
}

// JobOptions matches the PHP job.
func (DeleteFileDownload) JobOptions() queue.Options {
	return queue.Options{Queue: "go-default", Tries: 1, Timeout: 120 * time.Second}
}

// Handle deletes the object. A storage that is gone leaves nothing to delete.
func (j DeleteFileDownload) Handle(ctx context.Context) error {
	storage, err := model.Find[models.S3Storage](ctx, j.S3StorageID)
	if err != nil || !strings.HasPrefix(j.Key, filedownload.Prefix) {
		return nil
	}
	if err := filedownload.Delete(ctx, filedownload.HTTPClient(&storage), &storage, j.Key); err != nil {
		slog.WarnContext(ctx, "could not delete a file download object", "storage_id", j.S3StorageID, "key", j.Key, "error", err)
	}

	return nil
}
