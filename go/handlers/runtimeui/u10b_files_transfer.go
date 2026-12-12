package runtimeui

// U-10b: the upload and the download of the file browser.

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/queue"
	"go.laravel.com/web"

	"app/internal/containerfiles"
	"app/internal/filedownload"
	"app/internal/uploadlimit"
	"app/jobs"
	"app/models"
)

const (
	// U10bUploadTimeout is the time one upload may take, from the browser to the container.
	U10bUploadTimeout = 30 * time.Minute

	// u10bTokenTTL is how long a download link lives (FileBrowserDownloadController::TOKEN_TTL_SECONDS).
	u10bTokenTTL = 60 * time.Second

	// u10bMaxPendingS3Downloads and u10bS3DownloadsPerHour keep a user from holding
	// the queue workers with uploads to S3.
	u10bMaxPendingS3Downloads = 3
	u10bS3DownloadsPerHour    = 10

	u10bRequestOverhead = 1 << 20
)

// U10bUploadLimits is the body limit of the upload route: one file and its fields.
var U10bUploadLimits = web.Limits{Uploads: U10bMaxUploadKilobytes*1024 + u10bRequestOverhead, Files: 1}

// u10bUploadForm is the multipart body of an upload.
type u10bUploadForm struct {
	Container string      `json:"container"`
	Path      string      `json:"path"`
	Helper    string      `json:"helper"`
	File      *web.Upload `json:"file"`
}

// U10bUpload answers POST /files/upload: FileBrowser::uploadFile(). The upload
// takes its bytes from the budget of the user and the free space of the disk,
// as the Livewire upload endpoint does, and goes to the container through a
// staging directory on the server.
func U10bUpload(load U11Loader) func(*web.Request) *web.Response {
	return func(r *web.Request) *web.Response {
		var form u10bUploadForm
		if err := r.BindInto(&form); err != nil {
			return web.Fail(err)
		}
		files, failure := u10bOpen(load, r, form.Container)
		if failure != nil {
			return failure
		}
		if form.File == nil {
			return u11Error(http.StatusUnprocessableEntity, "Choose a file to upload.")
		}
		if form.File.Size > U10bMaxUploadKilobytes*1024 {
			return u11Error(http.StatusUnprocessableEntity, "The file must not be greater than 250 MB.")
		}
		folder, err := u10bFolder(form.Path)
		if err != nil {
			return files.fail(err)
		}
		name, err := u10bUploadName(form.File.Name)
		if err != nil {
			return files.fail(err)
		}
		target, err := u10bChild(folder, name)
		if err != nil {
			return files.fail(err)
		}

		release, err := uploadlimit.ReserveUpload(r.Context(), models.CurrentUser(r.Context()).ID, form.File.Size)
		if err != nil {
			var refusal *uploadlimit.Error
			if errors.As(err, &refusal) {
				return u11Error(refusal.Status, refusal.Message)
			}

			return web.Fail(err)
		}
		uploaded := false
		defer func() { release(uploaded) }()

		helper := form.Helper == "1" || form.Helper == "true"
		if err := files.service(form.Container, helper).Upload(r.Context(), form.File.Path(), target); err != nil {
			return files.fail(err)
		}
		uploaded = true

		return web.JSON(map[string]any{"message": "Uploaded."})
	}
}

// u10bDownload is what a one-time link remembers.
type u10bDownload struct {
	UserID       int64  `json:"user_id"`
	ResourceUUID string `json:"resource_uuid"`
	Container    string `json:"container"`
	Path         string `json:"path"`
	Name         string `json:"name"`
	IsDir        bool   `json:"is_dir"`
	Helper       bool   `json:"helper"`
}

func u10bTokenKey(token string) string { return "file-browser-download:" + token }

func u10bRandomHex(bytes int) (string, error) {
	raw := make([]byte, bytes)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("make a download token: %w", err)
	}

	return hex.EncodeToString(raw), nil
}

func u10bPendingKey(userID int64) string {
	return fmt.Sprintf("file-browser-s3-pending:%d", userID)
}

// U10bDownloadPrepare answers POST /files/download: FileBrowser::download().
// It checks the size, then either queues the upload to the download storage
// (answer {"status":"preparing"}) or issues a one-time token for the stream
// endpoint ({"status":"ready","token":...}).
func U10bDownloadPrepare(load U11Loader) func(*web.Request) *web.Response {
	return func(r *web.Request) *web.Response {
		var form u10bForm
		if err := r.BindInto(&form); err != nil {
			return web.Fail(err)
		}
		files, failure := u10bOpen(load, r, form.Container)
		if failure != nil {
			return failure
		}
		folder, err := u10bFolder(form.Path)
		if err != nil {
			return files.fail(err)
		}
		target, err := u10bChild(folder, form.Name)
		if err != nil {
			return files.fail(err)
		}
		symlink, err := files.isHelperSymlink(form.Container, folder, form.Name, form.Helper)
		if err != nil {
			return files.fail(err)
		}
		if symlink {
			return u11Error(http.StatusUnprocessableEntity, u10bHelperSymlinkMessage)
		}

		ctx := r.Context()
		service := files.service(form.Container, form.Helper)
		info, err := service.DownloadInfo(ctx, target)
		if err != nil {
			return files.fail(err)
		}
		downloadName := form.Name
		if info.IsDir {
			downloadName += ".tar.gz"
		}
		storage, err := filedownload.ConfiguredStorage(ctx)
		if err != nil {
			return web.Fail(err)
		}
		maxSize := int64(containerfiles.MaxDownloadSize)
		if storage != nil {
			maxSize = filedownload.MaxSize
		}
		if info.Size > maxSize {
			subject := "This file"
			if info.IsDir {
				subject = "This folder"
			}

			return u11Error(http.StatusUnprocessableEntity, subject+" is larger than "+formatBytes(maxSize)+" and cannot be downloaded here. Use the terminal or a volume backup instead.")
		}

		user := models.CurrentUser(ctx)
		if storage != nil {
			return files.prepareS3(user.ID, form, target, downloadName, info.IsDir, storage.ID)
		}

		token, err := u10bRandomHex(32)
		if err != nil {
			return web.Fail(err)
		}
		if err := cache.Put(ctx, u10bTokenKey(token), u10bDownload{
			UserID:       user.ID,
			ResourceUUID: files.subject.UUID,
			Container:    form.Container,
			Path:         target,
			Name:         downloadName,
			IsDir:        info.IsDir,
			Helper:       form.Helper,
		}, u10bTokenTTL); err != nil {
			return web.Fail(fmt.Errorf("store a download link: %w", err))
		}

		return web.JSON(map[string]any{"status": "ready", "token": token})
	}
}

// prepareS3 queues the upload of a download to the instance storage.
func (f *u10bFiles) prepareS3(userID int64, form u10bForm, target, downloadName string, isDir bool, storageID int64) *web.Response {
	ctx := f.r.Context()
	tooMany := u11Error(http.StatusTooManyRequests, "Too many downloads are in progress. Wait for them to finish, then try again.")

	hourly, err := cache.IncrementOrAdd(ctx, fmt.Sprintf("file-browser-s3-download:%d", userID), 1, time.Hour)
	if err != nil {
		return web.Fail(err)
	}
	if hourly > u10bS3DownloadsPerHour {
		return tooMany
	}
	pending, err := cache.IncrementOrAdd(ctx, u10bPendingKey(userID), 1, filedownload.LinkTTLMinutes*time.Minute+time.Hour)
	if err != nil {
		return web.Fail(err)
	}
	if pending > u10bMaxPendingS3Downloads {
		_, _, _ = cache.Increment(ctx, u10bPendingKey(userID), -1)

		return tooMany
	}

	downloadID, err := u10bRandomHex(16)
	if err != nil {
		return web.Fail(err)
	}
	container := form.Container
	if _, err := queue.Dispatch(ctx, jobs.PrepareFileDownload{
		DownloadID:   downloadID,
		UserID:       userID,
		ServerID:     f.server.ID,
		Container:    &container,
		Path:         target,
		IsDir:        isDir,
		DownloadName: downloadName,
		S3StorageID:  storageID,
		UseHelper:    form.Helper,
	}); err != nil {
		_, _, _ = cache.Increment(ctx, u10bPendingKey(userID), -1)

		return web.Fail(fmt.Errorf("queue a file download: %w", err))
	}

	return web.JSON(map[string]any{
		"status":  "preparing",
		"id":      downloadID,
		"message": "Preparing " + downloadName + ". The download starts when it is ready.",
	})
}

// U10bDownloadStatus answers GET /files/download-status/{id}: FileBrowser::checkDownloads().
// A finished download is handed out once.
func U10bDownloadStatus(load U11Loader) func(*web.Request) *web.Response {
	return func(r *web.Request) *web.Response {
		if _, failure := load(r); failure != nil {
			return failure
		}
		ctx := r.Context()
		user := models.CurrentUser(ctx)
		id := r.PathValue("id")
		result, found, err := cache.Get[jobs.FileDownloadResult](ctx, jobs.FileDownloadCacheKey(id))
		if err != nil {
			return web.Fail(err)
		}
		if !found || result.UserID != user.ID {
			return web.JSON(map[string]any{"status": "preparing"})
		}
		_ = cache.Forget(ctx, jobs.FileDownloadCacheKey(id))
		_, _, _ = cache.Increment(ctx, u10bPendingKey(user.ID), -1)
		if result.Status == "ready" {
			return web.JSON(map[string]any{"status": "ready", "url": result.URL})
		}

		return web.JSON(map[string]any{"status": "failed", "message": result.Message})
	}
}

// U10bDownloadStream answers GET /files/download/{token}: FileBrowserDownloadController.
// The link works once, for the user who asked for it, on the resource it was
// made for, and the file is piped from the container without a copy on disk.
func U10bDownloadStream(load U11Loader) func(*web.Request) *web.Response {
	return func(r *web.Request) *web.Response {
		subject, failure := load(r)
		if failure != nil {
			return failure
		}
		ctx := r.Context()
		download, found, err := cache.Pull[u10bDownload](ctx, u10bTokenKey(r.PathValue("token")))
		if err != nil {
			return web.Fail(err)
		}
		user := models.CurrentUser(ctx)
		if !found || download.UserID != user.ID || download.ResourceUUID != subject.UUID || !U11ValidContainerName(download.Container) {
			return web.Abort(http.StatusNotFound)
		}
		server := subject.PrimaryServer
		if server == nil || !server.IsFunctional() {
			return u11Error(http.StatusConflict, u10bNotRunning)
		}
		remote, err := U10bRemoteFor(ctx, server)
		if err != nil {
			return u11Error(http.StatusBadGateway, u11cPublicError(ctx, server, err))
		}
		service := &containerfiles.Service{
			Container:     download.Container,
			UseHelper:     download.Helper,
			Remote:        remote,
			HelperImage:   containerfiles.HelperImage(),
			HelperVersion: containerfiles.HelperVersion(ctx),
		}

		response := web.StreamDownload(download.Name, func(w io.Writer) error {
			err := service.StreamDownload(ctx, download.Path, download.IsDir, func(chunk []byte) error {
				_, err := w.Write(chunk)

				return err
			})
			if err != nil {
				slog.WarnContext(ctx, "file browser download failed", "server_id", server.ID, "error", err)
			}

			return err
		})
		response.Header.Set("Content-Type", "application/octet-stream")
		// Stop nginx from buffering the response to a temp file on the Coolify host.
		response.Header.Set("X-Accel-Buffering", "no")

		return response
	}
}

// formatBytes is the formatBytes() helper of PHP.
func formatBytes(bytes int64) string {
	if bytes <= 0 {
		return "0 B"
	}
	units := []string{"B", "KB", "MB", "GB", "TB", "PB"}
	value := float64(bytes)
	unit := 0
	for value >= 1024 && unit < len(units)-1 {
		value /= 1024
		unit++
	}

	return strconv.FormatFloat(math.Round(value*100)/100, 'f', -1, 64) + " " + units[unit]
}
