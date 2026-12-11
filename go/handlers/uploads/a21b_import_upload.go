package uploads

// A-21b: POST /api/v1/databases/{uuid}/imports/uploads and
// POST /api/v1/services/{uuid}/databases/{database_uuid}/imports/uploads. Both
// receive a backup in chunks, as the dashboard upload does, and keep the merged
// file where the import API picks it up by its upload id: HandlesDatabaseImportsApi::
// uploadDatabaseImport().

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/handlers/api/shared"
	"app/internal/backup"
	"app/internal/chunkupload"
	"app/internal/uploadlimit"
	"app/models"
	"app/policies"
)

var a21bUUID = regexp.MustCompile(`(?i)\A[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\z`)

// a21bUploadForm is what Dropzone sends with a chunk, and the two fields that
// the API adds. PHP reads the total size under its camel-case name only.
type a21bUploadForm struct {
	File       *web.Upload `json:"file"`
	UploadID   *string     `json:"upload_id"`
	DzUUID     *string     `json:"dzuuid"`
	ChunkIndex *string     `json:"dzchunkindex"`
	ChunkTotal *string     `json:"dztotalchunkcount"`
	TotalSize  *string     `json:"dzTotalFilesize"`
}

// A21bDatabaseUpload answers POST /api/v1/databases/{uuid}/imports/uploads.
func A21bDatabaseUpload(r *web.Request) *web.Response {
	teamID, ok := shared.A01TokenTeam(r)
	if !ok {
		return shared.A01InvalidToken()
	}
	target, err := u27FindDatabase(r.Context(), r.PathValue("uuid"), teamID)
	if err != nil {
		return web.Fail(err)
	}
	if target == nil {
		return shared.A01Message(http.StatusNotFound, "Database not found.")
	}

	return a21bUpload(r, teamID, target)
}

// A21bServiceDatabaseUpload answers POST
// /api/v1/services/{uuid}/databases/{database_uuid}/imports/uploads.
func A21bServiceDatabaseUpload(r *web.Request) *web.Response {
	teamID, ok := shared.A01TokenTeam(r)
	if !ok {
		return shared.A01InvalidToken()
	}
	notFound := shared.A01Message(http.StatusNotFound, "Service database not found.")

	service, err := model.Query[models.Service]().Scope(models.ServicesOfTeam(teamID)).WhereEq("uuid", r.PathValue("uuid")).First(r)
	if db.IsNotFound(err) {
		return notFound
	}
	if err != nil {
		return web.Fail(fmt.Errorf("find service %s: %w", r.PathValue("uuid"), err))
	}
	database, err := model.Query[models.ServiceDatabase]().
		WhereEq("service_id", service.ID).
		WhereEq("uuid", r.PathValue("database_uuid")).
		WhereNull("deleted_at").
		First(r)
	if db.IsNotFound(err) {
		return notFound
	}
	if err != nil {
		return web.Fail(fmt.Errorf("find service database %s: %w", r.PathValue("database_uuid"), err))
	}

	return a21bUpload(r, teamID, &u27Target{UUID: database.UUID, Authorize: policies.UploadServiceDatabaseBackup(&database)})
}

// a21bUpload receives one chunk of a backup for a resource that the token team
// owns.
func a21bUpload(r *web.Request, teamID int64, target *u27Target) *web.Response {
	if err := auth.Authorize(r.Context(), target.Authorize); err != nil {
		return web.Fail(err)
	}

	form, err := r.Bind[a21bUploadForm]()
	if err != nil {
		return web.Fail(err)
	}
	errs := map[string][]string{}
	switch {
	case form.UploadID == nil || *form.UploadID == "":
		errs["upload_id"] = []string{"The upload id field is required."}
	case !a21bUUID.MatchString(*form.UploadID):
		errs["upload_id"] = []string{"The upload id field must be a valid UUID."}
	}
	if form.File == nil {
		errs["file"] = []string{"The file field is required."}
	}
	if len(errs) > 0 {
		return shared.A01ValidationFailed(errs)
	}
	uploadID := *form.UploadID

	if strings.TrimSpace(form.File.Name) == "" || !backup.HasAllowedExtension(form.File.Name) {
		return shared.A01ValidationFailed(map[string][]string{"file": {"Unsupported backup file extension."}})
	}
	if declared, ok := u27Integer(form.TotalSize); ok && declared > U27MaxBytes {
		return shared.A01ValidationFailed(map[string][]string{"file": {"The backup exceeds the 10 GiB limit."}})
	}

	user := models.CurrentUser(r.Context())
	if user == nil {
		return shared.A01InvalidToken()
	}
	appRoot := config.From(r).App.StoragePath("app")
	if err := uploadlimit.ConsumeBackupBytes(r.Context(), user.ID, form.File.Size, appRoot); err != nil {
		var refusal *uploadlimit.Error
		if errors.As(err, &refusal) {
			return shared.A01Message(refusal.Status, refusal.Message)
		}

		return web.Fail(err)
	}

	// The chunk id is the one the client chose, or else the upload id.
	chunk := u27ChunkForm{File: form.File, UploadID: form.DzUUID, ChunkIndex: form.ChunkIndex, ChunkTotal: form.ChunkTotal}
	if chunk.UploadID == nil {
		chunk.UploadID = form.UploadID
	}
	id, index, total, valid := u27ChunkOf(chunk)
	if !valid {
		return shared.A01ValidationFailed(map[string][]string{"file": {"The upload chunk is not valid."}})
	}

	body, err := form.File.Open()
	if err != nil {
		return web.Fail(fmt.Errorf("open the uploaded chunk: %w", err))
	}
	defer func() { _ = body.Close() }()

	owner := strconv.FormatInt(user.ID, 10) + "\x00" + target.UUID
	mime := ""
	var size int64
	store := u27Store(r)
	result, err := store.Receive(chunkupload.Upload{Owner: owner, ID: id, Name: form.File.Name}, index, total, body, U27Limits,
		func(path string, merged int64) error {
			if !backup.IsUploadAllowed(backup.Upload{OriginalName: form.File.Name, Size: merged, Path: path}, U27MaxBytes) {
				return u27ErrFailedValidation
			}
			mime = u27DetectedMimeType(path)
			size = merged

			return chunkupload.StageImport(appRoot, teamID, target.UUID, uploadID, path)
		})
	switch {
	case errors.Is(err, u27ErrFailedValidation):
		return shared.A01ValidationFailed(map[string][]string{"file": {"Uploaded file failed validation."}})
	case errors.Is(err, chunkupload.ErrInvalidChunk):
		return shared.A01ValidationFailed(map[string][]string{"file": {"The upload chunk is not valid."}})
	case errors.Is(err, chunkupload.ErrChunkTooLarge):
		return shared.A01Message(http.StatusRequestEntityTooLarge, "The upload chunk is too large.")
	case errors.Is(err, chunkupload.ErrUploadTooLarge):
		return shared.A01ValidationFailed(map[string][]string{"file": {"The backup exceeds the 10 GiB limit."}})
	case err != nil:
		return web.Fail(fmt.Errorf("receive an upload chunk for %s: %w", target.UUID, err))
	}

	if !result.Finished {
		return web.JSON(map[string]any{"upload_id": uploadID, "done": result.Percent(), "status": true})
	}

	return web.JSON(map[string]any{
		"upload_id": uploadID,
		"filename":  form.File.Name,
		"mime_type": mime,
		"size":      size,
	}).WithStatus(http.StatusCreated)
}
