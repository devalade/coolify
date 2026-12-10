package databases

// X-04c: the database import endpoints, which the MCP table calls through
// manage_database's import action and get_database_import.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/queue"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/database"
	"app/jobs"
	"app/models"
	"app/policies"
)

// x04cImportPayload is one import request.
type x04cImportPayload struct {
	Source            string
	UploadID          string
	S3StorageUUID     string
	Path              string
	DumpAll           bool
	ReplaceExisting   bool
	KeepOwners        bool
	RestoreMySQLUsers bool
	SQLiteDatabase    string
}

// X04cImportCreate answers POST /api/v1/databases/{uuid}/imports.
func X04cImportCreate(r *web.Request) *web.Response {
	return a11bOf(r, func(row a11bDatabase, teamID int64) *web.Response {
		resource, _ := row.Row.Model.(models.Resource)
		if resource == nil {
			return a11Message(http.StatusInternalServerError, "The database is not readable.")
		}
		if err := auth.Authorize(r.Context(), policies.UpdateDatabase(resource)); err != nil {
			return web.Fail(err)
		}

		payload, failure := x04cImportPayloadFrom(r)
		if failure != nil {
			return failure
		}
		if !a11TokenCanDeploy(r) {
			return a11Message(http.StatusForbidden, "Missing required permissions: deploy")
		}

		engineResource := x04cImportResource(row)
		if !database.SupportsDatabaseImport(engineResource) {
			return a11Message(http.StatusUnprocessableEntity, "Database imports are not supported for this database type.")
		}
		_, status, _ := x04cRowFields(row.Row)
		if !strings.HasPrefix(strings.ToLower(status), "running") {
			return a11Message(http.StatusUnprocessableEntity, "The database must be running before an import can start.")
		}

		activityID, failure := x04cQueueImport(r, "database", row.Row.UUID, x04cNameOf(row.Row), payload, teamID)
		if failure != nil {
			return failure
		}

		audit.LogRequest(r, "api.database.import_started", map[string]any{
			"team_id":             teamID,
			"database_uuid":       row.Row.UUID,
			"database_name":       x04cNameOf(row.Row),
			"source":              payload.Source,
			"replace_existing":    payload.ReplaceExisting,
			"keep_owners":         payload.KeepOwners,
			"restore_mysql_users": payload.RestoreMySQLUsers,
			"activity_id":         activityID,
		}, "info")

		statusURL := "/api/v1/databases/" + row.Row.UUID + "/imports/" + strconv.FormatInt(activityID, 10)

		return web.JSON(map[string]any{
			"id":         activityID,
			"status":     "queued",
			"message":    "Database import queued.",
			"status_url": statusURL,
		}).WithStatus(http.StatusAccepted)
	})
}

// X04cImportShow answers GET /api/v1/databases/{uuid}/imports/{activity_id}.
func X04cImportShow(r *web.Request) *web.Response {
	return a11bOf(r, func(row a11bDatabase, teamID int64) *web.Response {
		resource, _ := row.Row.Model.(models.Resource)
		if resource == nil {
			return a11Message(http.StatusInternalServerError, "The database is not readable.")
		}
		if err := auth.Authorize(r.Context(), policies.ViewDatabase(resource)); err != nil {
			return web.Fail(err)
		}

		return x04cImportStatus(r, "database", row.Row.UUID, teamID)
	})
}

// x04cImportPayloadFrom validates a body, with the messages of the PHP rules.
func x04cImportPayloadFrom(r *web.Request) (x04cImportPayload, *web.Response) {
	contentType := strings.ToLower(r.Header.Get("Content-Type"))
	if !strings.Contains(contentType, "/json") {
		return x04cImportPayload{}, a11Message(http.StatusUnprocessableEntity, "Content-Type must be application/json.")
	}
	raw, err := r.PeekBody(1 << 20)
	if err != nil {
		return x04cImportPayload{}, a11Message(http.StatusUnprocessableEntity, "Invalid JSON.")
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil || len(body) == 0 {
		return x04cImportPayload{}, a11Message(http.StatusUnprocessableEntity, "Invalid JSON.")
	}

	errors := map[string][]string{}
	allowed := []string{"source", "upload_id", "s3_storage_uuid", "path", "dump_all", "replace_existing", "keep_owners", "restore_mysql_users", "sqlite_database"}
	for field := range body {
		known := false
		for _, candidate := range allowed {
			if field == candidate {
				known = true
				break
			}
		}
		if !known {
			errors[field] = []string{"This field is not allowed."}
		}
	}

	source, _ := body["source"].(string)
	if source == "" {
		errors["source"] = []string{"The source field is required."}
	} else if source != "upload" && source != "s3" && source != "server" {
		errors["source"] = []string{"The selected source is invalid."}
	}
	if source == "upload" {
		if value, ok := body["upload_id"].(string); !ok || value == "" {
			errors["upload_id"] = []string{"The upload id field is required when source is upload."}
		}
	} else if value, present := body["upload_id"]; present && value != nil {
		errors["upload_id"] = []string{"The upload id field is prohibited unless source is upload."}
	}
	if source == "s3" {
		if value, ok := body["s3_storage_uuid"].(string); !ok || value == "" {
			errors["s3_storage_uuid"] = []string{"The s3 storage uuid field is required when source is s3."}
		}
	} else if value, present := body["s3_storage_uuid"]; present && value != nil {
		errors["s3_storage_uuid"] = []string{"The s3 storage uuid field is prohibited unless source is s3."}
	}
	if source == "s3" || source == "server" {
		if value, ok := body["path"].(string); !ok || value == "" {
			errors["path"] = []string{"The path field is required when source is s3 or server."}
		}
	}
	if source == "upload" {
		if value, present := body["path"]; present && value != nil {
			errors["path"] = []string{"The path field is prohibited when source is upload."}
		}
	}
	for _, field := range []string{"dump_all", "replace_existing", "keep_owners", "restore_mysql_users"} {
		if value, present := body[field]; present {
			if _, ok := value.(bool); !ok {
				errors[field] = []string{"The " + strings.ReplaceAll(field, "_", " ") + " field must be true or false."}
			}
		}
	}
	if value, present := body["path"]; present && value != nil {
		if text, ok := value.(string); ok && len(text) > 4096 {
			errors["path"] = []string{"The path field must not be greater than 4096 characters."}
		}
	}
	if value, present := body["sqlite_database"]; present && value != nil {
		if text, ok := value.(string); !ok || len(text) > 255 {
			errors["sqlite_database"] = []string{"The sqlite database field must not be greater than 255 characters."}
		}
	}
	if len(errors) > 0 {
		return x04cImportPayload{}, a11Validation(x04cStringErrors(errors))
	}
	if source == "upload" {
		return x04cImportPayload{}, a11Message(http.StatusUnprocessableEntity, "Uploads are not supported over this API route yet.")
	}

	payload := x04cImportPayload{Source: source}
	payload.Path, _ = body["path"].(string)
	payload.S3StorageUUID, _ = body["s3_storage_uuid"].(string)
	payload.SQLiteDatabase, _ = body["sqlite_database"].(string)
	payload.DumpAll, _ = body["dump_all"].(bool)
	payload.ReplaceExisting, _ = body["replace_existing"].(bool)
	payload.KeepOwners, _ = body["keep_owners"].(bool)
	payload.RestoreMySQLUsers, _ = body["restore_mysql_users"].(bool)

	return payload, nil
}

// x04cImportResource builds the engine resource of a resolved database row.
func x04cImportResource(row a11bDatabase) database.ImportResource {
	name, status, image := x04cRowFields(row.Row)

	return database.ImportResource{
		Type:      row.Row.DatabaseType,
		UUID:      row.Row.UUID,
		Name:      name,
		Image:     image,
		Status:    status,
		Container: row.Row.UUID,
	}
}

// x04cRowFields reads the name, status, and image of a standalone database.
func x04cRowFields(row a10Row) (string, string, string) {
	switch database := row.Model.(type) {
	case *models.StandalonePostgresql:
		return database.Name, database.Status, database.Image
	case *models.StandaloneMysql:
		return database.Name, database.Status, database.Image
	case *models.StandaloneMariadb:
		return database.Name, database.Status, database.Image
	case *models.StandaloneMongodb:
		return database.Name, database.Status, database.Image
	case *models.StandaloneRedis:
		return database.Name, database.Status, database.Image
	case *models.StandaloneKeydb:
		return database.Name, database.Status, database.Image
	case *models.StandaloneDragonfly:
		return database.Name, database.Status, database.Image
	case *models.StandaloneClickhouse:
		return database.Name, database.Status, database.Image
	case *models.StandaloneSqlite:
		return database.Name, database.Status, database.Image
	}

	return "", "", ""
}

// x04cQueueImport stores the activity row and dispatches the import job.
func x04cQueueImport(r *web.Request, kind, uuid, name string, payload x04cImportPayload, teamID int64) (int64, *web.Response) {
	properties := map[string]any{
		"operation":           "database_import",
		"status":              "queued",
		"team_id":             teamID,
		"type_uuid":           uuid,
		"database_name":       name,
		"source":              payload.Source,
		"s3_storage_uuid":     payload.S3StorageUUID,
		"path":                payload.Path,
		"dump_all":            payload.DumpAll,
		"replace_existing":    payload.ReplaceExisting,
		"keep_owners":         payload.KeepOwners,
		"restore_mysql_users": payload.RestoreMySQLUsers,
		"sqlite_database":     payload.SQLiteDatabase,
	}
	activityID, err := db.Table("activity_log").InsertGetID(r.Context(), db.Values{
		"log_name":    "default",
		"description": "Database import",
		"properties":  &db.JSON[map[string]any]{V: properties},
		"created_at":  date.Now(r.Context()),
		"updated_at":  date.Now(r.Context()),
	})
	if err != nil {
		return 0, web.Fail(fmt.Errorf("record the import of %s: %w", uuid, err))
	}

	job := jobs.X04cDatabaseImport{
		ResourceKind:      kind,
		ResourceUUID:      uuid,
		ActivityID:        activityID,
		TeamID:            teamID,
		Source:            payload.Source,
		Path:              payload.Path,
		S3StorageUUID:     payload.S3StorageUUID,
		DumpAll:           payload.DumpAll,
		ReplaceExisting:   payload.ReplaceExisting,
		KeepOwners:        payload.KeepOwners,
		RestoreMySQLUsers: payload.RestoreMySQLUsers,
		SQLiteDatabase:    payload.SQLiteDatabase,
	}
	if _, err := queue.Dispatch(r, job); err != nil {
		if _, updateErr := db.Table("activity_log").WhereEq("id", activityID).Update(r.Context(), db.Values{
			"properties": &db.JSON[map[string]any]{V: x04cImportProperties(properties, "error", "The import job could not be queued.")},
		}); updateErr != nil {
			return 0, web.Fail(fmt.Errorf("mark the import of %s failed: %w", uuid, updateErr))
		}

		return 0, web.Fail(fmt.Errorf("queue the import of %s: %w", uuid, err))
	}

	return activityID, nil
}

// x04cImportStatus reads one import activity of a resource.
func x04cImportStatus(r *web.Request, kind, uuid string, teamID int64) *web.Response {
	activityID, err := strconv.ParseInt(r.PathValue("activity_id"), 10, 64)
	if err != nil || activityID <= 0 {
		return a11Message(http.StatusNotFound, "Not found.")
	}
	row, err := db.Table("activity_log").WhereEq("id", activityID).First[struct {
		ID         int64                    `db:"id"`
		Properties *db.JSON[map[string]any] `db:"properties"`
		CreatedAt  *string                  `db:"created_at"`
		UpdatedAt  *string                  `db:"updated_at"`
	}](r.Context())
	if db.IsNotFound(err) {
		return a11Message(http.StatusNotFound, "Database import not found.")
	}
	if err != nil {
		return web.Fail(fmt.Errorf("load import %d: %w", activityID, err))
	}
	properties := map[string]any{}
	if row.Properties != nil {
		properties = row.Properties.V
	}
	if operation, _ := properties["operation"].(string); operation != "database_import" {
		return a11Message(http.StatusNotFound, "Database import not found.")
	}
	if storedTeam, _ := properties["team_id"].(float64); int64(storedTeam) != teamID {
		return a11Message(http.StatusNotFound, "Database import not found.")
	}
	if storedUUID, _ := properties["type_uuid"].(string); storedUUID != uuid {
		return a11Message(http.StatusNotFound, "Database import not found.")
	}
	status, _ := properties["status"].(string)
	terminal := status == "finished" || status == "error" || status == "killed" || status == "cancelled" || status == "closed"
	body := map[string]any{
		"id":          activityID,
		"status":      status,
		"exit_code":   properties["exitCode"],
		"output":      nil,
		"created_at":  row.CreatedAt,
		"updated_at":  row.UpdatedAt,
		"finished_at": nil,
	}
	if terminal {
		body["finished_at"] = row.UpdatedAt
	}

	return web.JSON(body)
}

func x04cNameOf(row a10Row) string {
	name, _, _ := x04cRowFields(row)
	return name
}

// x04cStringErrors widens a validation map for a11Validation.
func x04cStringErrors(errors map[string][]string) map[string]any {
	out := make(map[string]any, len(errors))
	for field, messages := range errors {
		out[field] = messages
	}

	return out
}

// x04cImportProperties returns a copy of the import properties with a new
// status and message.
func x04cImportProperties(properties map[string]any, status, message string) map[string]any {
	copied := make(map[string]any, len(properties)+2)
	for key, value := range properties {
		copied[key] = value
	}
	copied["status"] = status
	if message != "" {
		copied["message"] = message
	}

	return copied
}
