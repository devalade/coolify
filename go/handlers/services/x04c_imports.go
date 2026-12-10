package services

// X-04c: the import endpoints of a service database, which the MCP table calls
// through manage_service's import_database action.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/database"
	"app/jobs"
	"app/models"
)

// x04cServiceImport is one service database import request.
type x04cServiceImport struct {
	Source            string
	S3StorageUUID     string
	Path              string
	DumpAll           bool
	ReplaceExisting   bool
	KeepOwners        bool
	RestoreMySQLUsers bool
	SQLiteDatabase    string
}

// X04cServiceImportCreate answers POST
// /api/v1/services/{uuid}/databases/{database_uuid}/imports.
func X04cServiceImportCreate(r *web.Request) *web.Response {
	teamID, service, failure := a12bLifecycleService(r)
	if failure != nil {
		return failure
	}
	part, failure := x04cServiceDatabasePart(r, service, r.PathValue("database_uuid"))
	if failure != nil {
		return failure
	}

	payload, failure := x04cServiceImportPayload(r)
	if failure != nil {
		return failure
	}
	if !x04cServiceTokenCan(r, "deploy") {
		return x04cServiceMessage(http.StatusForbidden, "Missing required permissions: deploy")
	}
	resource := database.ImportResource{
		Type:              models.ServiceDatabaseMorphName,
		DatabaseType:      strings.TrimPrefix(part.DatabaseType(), "standalone-"),
		IsServiceDatabase: true,
		UUID:              part.UUID,
		Name:              part.Name,
		Status:            part.Status,
	}
	if part.Image != nil {
		resource.Image = *part.Image
	}
	if !database.SupportsDatabaseImport(resource) {
		return x04cServiceMessage(http.StatusUnprocessableEntity, "Database imports are not supported for this database type.")
	}
	if !strings.HasPrefix(strings.ToLower(part.Status), "running") {
		return x04cServiceMessage(http.StatusUnprocessableEntity, "The database must be running before an import can start.")
	}

	properties := map[string]any{
		"operation":           "database_import",
		"status":              "queued",
		"team_id":             teamID,
		"type_uuid":           part.UUID,
		"database_name":       part.Name,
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
		return web.Fail(fmt.Errorf("record the import of %s: %w", part.UUID, err))
	}

	job := jobs.X04cDatabaseImport{
		ResourceKind:      "service_database",
		ResourceUUID:      part.UUID,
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
		return web.Fail(fmt.Errorf("queue the import of %s: %w", part.UUID, err))
	}

	audit.LogRequest(r, "api.database.import_started", map[string]any{
		"team_id":       teamID,
		"service_uuid":  service.UUID,
		"database_uuid": part.UUID,
		"activity_id":   activityID,
	}, "info")

	statusURL := "/api/v1/services/" + service.UUID + "/databases/" + part.UUID + "/imports/" + strconv.FormatInt(activityID, 10)

	return web.JSON(map[string]any{
		"id":         activityID,
		"status":     "queued",
		"message":    "Database import queued.",
		"status_url": statusURL,
	}).WithStatus(http.StatusAccepted)
}

// X04cServiceImportShow answers GET
// /api/v1/services/{uuid}/databases/{database_uuid}/imports/{activity_id}.
func X04cServiceImportShow(r *web.Request) *web.Response {
	teamID, service, failure := a12bLifecycleService(r)
	if failure != nil {
		return failure
	}
	part, failure := x04cServiceDatabasePart(r, service, r.PathValue("database_uuid"))
	if failure != nil {
		return failure
	}

	activityID, err := strconv.ParseInt(r.PathValue("activity_id"), 10, 64)
	if err != nil || activityID <= 0 {
		return x04cServiceMessage(http.StatusNotFound, "Not found.")
	}
	row, err := db.Table("activity_log").WhereEq("id", activityID).First[struct {
		ID         int64                    `db:"id"`
		Properties *db.JSON[map[string]any] `db:"properties"`
		CreatedAt  *string                  `db:"created_at"`
		UpdatedAt  *string                  `db:"updated_at"`
	}](r.Context())
	if db.IsNotFound(err) {
		return x04cServiceMessage(http.StatusNotFound, "Database import not found.")
	}
	if err != nil {
		return web.Fail(fmt.Errorf("load import %d: %w", activityID, err))
	}
	properties := map[string]any{}
	if row.Properties != nil {
		properties = row.Properties.V
	}
	if operation, _ := properties["operation"].(string); operation != "database_import" {
		return x04cServiceMessage(http.StatusNotFound, "Database import not found.")
	}
	if storedTeam, _ := properties["team_id"].(float64); int64(storedTeam) != teamID {
		return x04cServiceMessage(http.StatusNotFound, "Database import not found.")
	}
	if storedUUID, _ := properties["type_uuid"].(string); storedUUID != part.UUID {
		return x04cServiceMessage(http.StatusNotFound, "Database import not found.")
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

// x04cServiceDatabasePart finds one database of the service.
func x04cServiceDatabasePart(r *web.Request, service *models.Service, uuid string) (*models.ServiceDatabase, *web.Response) {
	part, err := model.Query[models.ServiceDatabase]().
		WhereEq("service_id", service.ID).
		WhereEq("uuid", uuid).
		First(r)
	if db.IsNotFound(err) {
		return nil, x04cServiceMessage(http.StatusNotFound, "Service database not found.")
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("load service database %s: %w", uuid, err))
	}

	return &part, nil
}

// x04cServiceImportPayload validates the import body.
func x04cServiceImportPayload(r *web.Request) (x04cServiceImport, *web.Response) {
	contentType := strings.ToLower(r.Header.Get("Content-Type"))
	if !strings.Contains(contentType, "/json") {
		return x04cServiceImport{}, x04cServiceMessage(http.StatusUnprocessableEntity, "Content-Type must be application/json.")
	}
	raw, err := r.PeekBody(1 << 20)
	if err != nil {
		return x04cServiceImport{}, x04cServiceMessage(http.StatusUnprocessableEntity, "Invalid JSON.")
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil || len(body) == 0 {
		return x04cServiceImport{}, x04cServiceMessage(http.StatusUnprocessableEntity, "Invalid JSON.")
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
	}
	if source == "s3" {
		if value, ok := body["s3_storage_uuid"].(string); !ok || value == "" {
			errors["s3_storage_uuid"] = []string{"The s3 storage uuid field is required when source is s3."}
		}
	}
	if source == "s3" || source == "server" {
		if value, ok := body["path"].(string); !ok || value == "" {
			errors["path"] = []string{"The path field is required when source is s3 or server."}
		}
	}
	for _, field := range []string{"dump_all", "replace_existing", "keep_owners", "restore_mysql_users"} {
		if value, present := body[field]; present {
			if _, ok := value.(bool); !ok {
				errors[field] = []string{"The " + strings.ReplaceAll(field, "_", " ") + " field must be true or false."}
			}
		}
	}
	if len(errors) > 0 {
		return x04cServiceImport{}, x04cServiceValidation(errors)
	}
	if source == "upload" {
		return x04cServiceImport{}, x04cServiceMessage(http.StatusUnprocessableEntity, "Uploads are not supported over this API route yet.")
	}

	payload := x04cServiceImport{Source: source}
	payload.Path, _ = body["path"].(string)
	payload.S3StorageUUID, _ = body["s3_storage_uuid"].(string)
	payload.SQLiteDatabase, _ = body["sqlite_database"].(string)
	payload.DumpAll, _ = body["dump_all"].(bool)
	payload.ReplaceExisting, _ = body["replace_existing"].(bool)
	payload.KeepOwners, _ = body["keep_owners"].(bool)
	payload.RestoreMySQLUsers, _ = body["restore_mysql_users"].(bool)

	return payload, nil
}
