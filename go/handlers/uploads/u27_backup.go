// Package uploads receives the files that the dashboard uploads in chunks. It
// ports App\Http\Controllers\UploadController: a backup archive of a database
// is sent in pieces, merged on the server, checked, and staged at
// storage/app/upload/{uuid}/restore, where the restore form picks it up.
package uploads

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/str"
	"go.laravel.com/web"

	"app/internal/backup"
	"app/internal/chunkupload"
	dbimport "app/internal/database"
	"app/internal/teamscope"
	"app/internal/uploadlimit"
	"app/models"
)

const (
	// U27MaxBytes is UploadController::MAX_BYTES, the largest backup (10 GiB).
	U27MaxBytes int64 = dbimport.DatabaseImportMaxBytes

	// U27MaxChunkBytes is the largest chunk. The browser sends 10 MB chunks, and
	// the CSRF middleware spools a multipart body before it authenticates the
	// request, so the cap bounds what a request without a session can make the
	// server write.
	U27MaxChunkBytes int64 = 32 * 1024 * 1024

	// u27MaxChunks bounds the chunk count of one upload. The browser sends 10 MB
	// chunks, so a 10 GiB backup is about 1,100 chunks.
	u27MaxChunks = 4096

	// u27RequestOverhead is room for the form fields around the file.
	u27RequestOverhead int64 = 1024 * 1024
)

// U27UploadTimeout is the time one chunk request may take. The framework
// default of 30 seconds covers the body read, so a slow uplink could not send a
// 10 MB chunk, and the last chunk also merges up to 10 GiB under the upload lock.
const U27UploadTimeout = 10 * time.Minute

// U27RequestLimits is the body limit of the upload route: one chunk plus its
// form fields. The framework default of 16 MiB is too small for the chunks of
// a large backup.
var U27RequestLimits = web.Limits{Uploads: U27MaxChunkBytes + u27RequestOverhead}

var u27UploadID = regexp.MustCompile(`\A[A-Za-z0-9_-]{1,64}\z`)

// u27ChunkForm is what Dropzone sends with each chunk. The numbers are read as
// text, so a value that is not a plain integer is refused and not turned into 0.
type u27ChunkForm struct {
	File       *web.Upload `json:"file"`
	UploadID   *string     `json:"dzuuid"`
	ChunkIndex *string     `json:"dzchunkindex"`
	ChunkTotal *string     `json:"dztotalchunkcount"`
	TotalSize  *string     `json:"dztotalfilesize"`
}

var u27ErrFailedValidation = errors.New("the uploaded file failed validation")

// u27Store is the chunk store, under storage/app/chunks as config/chunk-upload.php
// puts it.
func u27Store(r *web.Request) chunkupload.Store {
	return chunkupload.Store{Root: config.From(r).App.StoragePath("app", "chunks")}
}

// U27Limits are the limits of one upload. A test lowers them to keep its files small.
var U27Limits = chunkupload.Limits{
	MaxChunkBytes: U27MaxChunkBytes,
	MaxTotalBytes: U27MaxBytes,
	MaxChunks:     u27MaxChunks,
}

// U27Backup answers POST /upload/backup/{databaseUuid}.
func U27Backup(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	teamID, hasTeam := teamscope.U006SessionTeamID(r)
	if user == nil || !hasTeam {
		return u27Error(http.StatusNotFound, "Database not found.")
	}

	identifier := r.PathValue("databaseUuid")
	target, err := u27Find(r.Context(), identifier, teamID)
	if err != nil {
		return web.Fail(err)
	}
	if target == nil {
		return u27Error(http.StatusNotFound, "Database not found.")
	}
	if err := auth.Authorize(r.Context(), target.Authorize); err != nil {
		return web.Fail(err)
	}

	form, err := r.Bind[u27ChunkForm]()
	if err != nil {
		return web.Fail(err)
	}
	if form.File == nil || strings.TrimSpace(form.File.Name) == "" || !backup.HasAllowedExtension(form.File.Name) {
		return u27Error(http.StatusUnprocessableEntity, "Unsupported file type. Allowed extensions: "+strings.Join(backup.AllowedExtensions, ", "))
	}

	if declared, ok := u27Integer(form.TotalSize); ok && declared > U27MaxBytes {
		return u27Error(http.StatusUnprocessableEntity, "File exceeds maximum allowed size of "+strconv.FormatInt(U27MaxBytes>>30, 10)+" GiB.")
	}

	id, index, total, valid := u27ChunkOf(form)
	if !valid {
		return u27Error(http.StatusUnprocessableEntity, "The upload chunk is not valid.")
	}

	appRoot := config.From(r).App.StoragePath("app")
	if err := uploadlimit.ConsumeBackupBytes(r.Context(), user.ID, form.File.Size, appRoot); err != nil {
		var refusal *uploadlimit.Error
		if errors.As(err, &refusal) {
			return u27Error(refusal.Status, refusal.Message)
		}

		return web.Fail(err)
	}

	body, err := form.File.Open()
	if err != nil {
		return web.Fail(fmt.Errorf("open the uploaded chunk: %w", err))
	}
	defer func() { _ = body.Close() }()

	store := u27Store(r)
	// The owner is the user, not the session: the session id changes when the
	// session is regenerated mid-upload, and another session of the same user is
	// the same principal. Another user cannot join the upload, since the user id
	// stays in the owner.
	owner := strconv.FormatInt(user.ID, 10) + "\x00" + target.UUID
	mime := ""
	result, err := store.Receive(chunkupload.Upload{Owner: owner, ID: id, Name: form.File.Name}, index, total, body, U27Limits,
		func(path string, size int64) error {
			if !backup.IsUploadAllowed(backup.Upload{OriginalName: form.File.Name, Size: size, Path: path}, U27MaxBytes) {
				return u27ErrFailedValidation
			}
			mime = u27MimeType(path)

			return chunkupload.Stage(appRoot, target.UUID, path)
		})
	switch {
	case errors.Is(err, u27ErrFailedValidation):
		return u27Error(http.StatusUnprocessableEntity, "Uploaded file failed validation.")
	case errors.Is(err, chunkupload.ErrInvalidChunk):
		return u27Error(http.StatusUnprocessableEntity, "The upload chunk is not valid.")
	case errors.Is(err, chunkupload.ErrChunkTooLarge):
		return u27Error(http.StatusRequestEntityTooLarge, "The upload chunk is too large.")
	case errors.Is(err, chunkupload.ErrUploadTooLarge):
		return u27Error(http.StatusUnprocessableEntity, "File exceeds maximum allowed size of "+strconv.FormatInt(U27MaxBytes>>30, 10)+" GiB.")
	case err != nil:
		return web.Fail(fmt.Errorf("receive an upload chunk for %s: %w", target.UUID, err))
	}

	if result.Finished {
		return web.JSON(map[string]any{"mime_type": mime})
	}

	return web.JSON(map[string]any{"done": result.Percent(), "status": true})
}

// u27ChunkOf reads the chunk numbers of the form. A request without all three
// Dropzone fields is one whole file, as the single-upload fallback of the PHP
// chunk package treats it.
func u27ChunkOf(form u27ChunkForm) (id string, index, total int, valid bool) {
	if form.UploadID == nil || form.ChunkIndex == nil || form.ChunkTotal == nil {
		return str.Random(40), 0, 1, true
	}
	if !u27UploadID.MatchString(*form.UploadID) {
		return "", 0, 0, false
	}
	parsedIndex, indexOK := u27Integer(form.ChunkIndex)
	parsedTotal, totalOK := u27Integer(form.ChunkTotal)
	if !indexOK || !totalOK || parsedTotal < 1 || parsedTotal > u27MaxChunks || parsedIndex < 0 || parsedIndex >= parsedTotal {
		return "", 0, 0, false
	}

	return *form.UploadID, int(parsedIndex), int(parsedTotal), true
}

// u27Integer reads a plain decimal integer.
func u27Integer(value *string) (int64, bool) {
	if value == nil {
		return 0, false
	}
	parsed, err := strconv.ParseInt(*value, 10, 64)
	if err != nil {
		return 0, false
	}

	return parsed, true
}

func u27Error(status int, message string) *web.Response {
	return web.JSON(map[string]string{"error": message}).WithStatus(status)
}

// u27MimeType is the file's type with the slash made safe for a file name, as
// the controller returns it: str_replace('/', '-', getMimeType()).
func u27MimeType(path string) string {
	return strings.ReplaceAll(u27DetectedMimeType(path), "/", "-")
}

// u27DetectedMimeType is the type of the file's first bytes, with the slash.
func u27DetectedMimeType(path string) string {
	file, err := os.Open(path)
	if err != nil {
		return "application/octet-stream"
	}
	defer func() { _ = file.Close() }()
	head := make([]byte, 512)
	count, _ := file.Read(head)
	detected, _, _ := strings.Cut(http.DetectContentType(head[:count]), ";")
	if detected == "application/x-gzip" {
		detected = "application/gzip"
	}

	return detected
}
