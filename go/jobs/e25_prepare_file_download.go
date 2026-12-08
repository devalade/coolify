package jobs

import (
	"context"
	"log/slog"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/internal/containerfiles"
	"app/internal/filedownload"
	"app/models"
)

// e25RemoteFor opens the transport of a server. A test replaces it to record
// the remote calls without a server.
var e25RemoteFor = containerfiles.RemoteForServer

// FileDownloadCacheKey is where the file browser reads the result of a download
// preparation.
func FileDownloadCacheKey(downloadID string) string {
	return "file-browser-s3-download:" + downloadID
}

// FileDownloadResult is the state of one prepared download.
type FileDownloadResult struct {
	UserID  int64  `json:"user_id"`
	Status  string `json:"status"`
	URL     string `json:"url,omitempty"`
	Message string `json:"message,omitempty"`
}

// PrepareFileDownload uploads a download from the managed server to the
// instance download storage and stores a presigned link for the file browser.
// The source is a path in Container, or a file on the server host (for example
// a backup) when Container is nil.
type PrepareFileDownload struct {
	DownloadID   string
	UserID       int64
	ServerID     int64
	Container    *string
	Path         string
	IsDir        bool
	DownloadName string
	S3StorageID  int64
	UseHelper    bool
}

// JobOptions matches the PHP job: one attempt and a timeout longer than the
// longest upload.
func (PrepareFileDownload) JobOptions() queue.Options {
	return queue.Options{Queue: "go-default", Tries: 1, Timeout: 3700 * time.Second}
}

// Handle prepares the download. A failure is stored for the file browser, so it
// is not retried.
func (j PrepareFileDownload) Handle(ctx context.Context) error {
	result := FileDownloadResult{
		UserID:  j.UserID,
		Status:  "failed",
		Message: "Download failed. The file could not be uploaded to the download storage. Try again, or ask your administrator to check the storage settings.",
	}

	storage, err := model.Find[models.S3Storage](ctx, j.S3StorageID)
	if err != nil || storage.TeamID != 0 || !storage.IsS3() || !storage.IsUsable {
		// The message can contain the S3 endpoint or a presigned URL; keep it in the log only.
		j.store(ctx, result, "the file download storage is not available")

		return nil
	}

	server, err := model.Find[models.Server](ctx, j.ServerID)
	if err != nil {
		j.store(ctx, result, err.Error())

		return nil
	}

	key, err := filedownload.ObjectKey()
	if err != nil {
		j.store(ctx, result, err.Error())

		return nil
	}
	// Queue the delete first, so a partial upload is removed as well.
	if _, err := queue.Delay(filedownload.ObjectTTLHours*time.Hour).Dispatch(ctx, DeleteFileDownload{
		S3StorageID: storage.ID,
		Key:         key,
	}); err != nil {
		j.store(ctx, result, err.Error())

		return nil
	}

	now := time.Now()
	uploadURL, headers, err := filedownload.UploadURL(&storage, key, j.DownloadName, now)
	if err == nil {
		if j.Container == nil {
			command, buildErr := filedownload.BuildHostFileUploadCommand(j.Path, uploadURL, headers)
			if buildErr != nil {
				err = buildErr
			} else {
				remote, remoteErr := e25RemoteFor(ctx, &server)
				if remoteErr != nil {
					err = remoteErr
				} else {
					_, err = remote.RunLines(ctx, []string{command}, containerfiles.RemoteOptions{Timeout: time.Hour})
				}
			}
		} else {
			remote, remoteErr := e25RemoteFor(ctx, &server)
			if remoteErr != nil {
				err = remoteErr
			} else {
				service := &containerfiles.Service{
					Container:     *j.Container,
					UseHelper:     j.UseHelper,
					Remote:        remote,
					HelperImage:   containerfiles.HelperImage(),
					HelperVersion: containerfiles.HelperVersion(ctx),
				}
				err = service.UploadToS3(ctx, j.Path, j.IsDir, uploadURL, headers)
			}
		}
	}

	if err != nil {
		j.store(ctx, result, err.Error())

		return nil
	}

	downloadURL, err := filedownload.DownloadURL(&storage, key, time.Now())
	if err != nil {
		j.store(ctx, result, err.Error())

		return nil
	}
	result.Status = "ready"
	result.URL = downloadURL
	result.Message = ""
	_ = cache.Put(ctx, FileDownloadCacheKey(j.DownloadID), result, filedownload.LinkTTLMinutes*time.Minute)

	return nil
}

func (j PrepareFileDownload) store(ctx context.Context, result FileDownloadResult, reason string) {
	slog.WarnContext(ctx, "S3 download failed", "download_id", j.DownloadID, "error", reason)
	_ = cache.Put(ctx, FileDownloadCacheKey(j.DownloadID), result, filedownload.LinkTTLMinutes*time.Minute)
}
