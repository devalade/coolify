package databases

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/numeric"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/middleware"
	"app/models"
)

// a11BackupConfigFields are the request fields a backup configuration accepts.
var a11BackupConfigFields = []string{
	"save_s3", "enabled", "dump_all", "frequency", "databases_to_backup",
	"database_backup_retention_amount_locally", "database_backup_retention_days_locally",
	"database_backup_retention_max_storage_locally", "database_backup_retention_amount_s3",
	"database_backup_retention_days_s3", "database_backup_retention_max_storage_s3",
	"s3_storage_uuid", "s3_storage_uuids", "timeout", "missing_backup_notification_days",
	"disable_local_backup",
}

// a11BackupDatabase is the database resolved for the backup endpoints.
type a11BackupDatabase struct {
	Row   a10Row
	Morph string
}

// A11BackupList answers GET /api/v1/databases/{uuid}/backups.
func A11BackupList(r *web.Request) *web.Response {
	teamID, err := a10TeamID(r)
	if err != nil {
		return web.Fail(err)
	}
	database, failure := a11BackupDatabaseOf(r, teamID)
	if failure != nil {
		return failure
	}

	backups, err := a11BackupsOf(r.Context(), teamID, database)
	if err != nil {
		return web.Fail(err)
	}
	secrets := a11CanReadSecrets(r.Context())
	body := make([]any, 0, len(backups))
	for index := range backups {
		array, err := a11BackupArray(r.Context(), &backups[index], secrets)
		if err != nil {
			return web.Fail(err)
		}
		body = append(body, array)
	}

	return web.JSON(body)
}

// A11BackupCreate answers POST /api/v1/databases/{uuid}/backups.
func A11BackupCreate(r *web.Request) *web.Response {
	teamID, err := a10TeamID(r)
	if err != nil {
		return web.Fail(err)
	}
	input, problem := a10Input(r)
	if problem != nil {
		return problem
	}
	if errors := a11CreateBackupErrors(r.Context(), input); len(errors) > 0 {
		return a11Validation(errors)
	}

	database, failure := a11BackupDatabaseOf(r, teamID)
	if failure != nil {
		return failure
	}

	backupNow, _ := a11BoolValue(input, "backup_now")
	if backupNow && !a11TokenCanDeploy(r) {
		return a11DeployForbidden("A backup that runs now copies the database on the server, so it needs a token with the deploy permission.")
	}
	if !a11BackupSolutionAvailable(database.Row.DatabaseType) {
		return a11Message(http.StatusUnprocessableEntity, "Scheduled backups are not supported for this database type.")
	}
	frequency := a11StringValue(input, "frequency", "")
	if !a11ValidCron(frequency) {
		return a11Validation(map[string]any{
			"frequency": []string{"Invalid cron expression or frequency format."},
		})
	}

	storages, failure := a11RequestedS3Storages(r, input, teamID)
	if failure != nil {
		return failure
	}
	saveS3 := a11BackupBool(input, "save_s3")
	if saveS3 && len(storages) == 0 {
		return a11S3StorageRequired()
	}
	if a11BackupBool(input, "disable_local_backup") && !saveS3 {
		return a11DisableLocalBackupWithoutS3()
	}
	if extra := a11ExtraFields(a11WithoutBackup(a11RequestFields(input), "backup_now"), a11BackupConfigFields); len(extra) > 0 {
		errors := map[string]any{}
		for field := range extra {
			errors[field] = []string{"This field is not allowed."}
		}

		return a11Validation(errors)
	}

	databasesToBackup := a11PtrString(input, "databases_to_backup")
	if databasesToBackup == nil || *databasesToBackup == "" {
		databasesToBackup = a11DefaultDatabasesToBackup(database.Row)
	}
	if databasesToBackup != nil && *databasesToBackup != "" {
		if message := a11DatabasesBackupInputError(*databasesToBackup); message != "" {
			return a11Validation(map[string]any{"databases_to_backup": []string{message}})
		}
	}

	backup := &models.ScheduledDatabaseBackup{
		TeamID:             teamID,
		DatabaseType:       database.Morph,
		DatabaseID:         a10IDOf(database.Row.Model),
		Frequency:          frequency,
		Enabled:            a11BackupBoolDefault(input, "enabled", true),
		SaveS3:             saveS3,
		DatabasesToBackup:  databasesToBackup,
		DumpAll:            a11BackupBool(input, "dump_all"),
		Timeout:            3600,
		DisableLocalBackup: a11BackupBool(input, "disable_local_backup"),
	}
	a11ApplyBackupNumbers(backup, input)
	if value, present := input["timeout"]; present {
		if number, ok := a11IntegerValue(value); ok {
			backup.Timeout = int32(number)
		}
	}
	if len(storages) > 0 {
		primary := storages[0].ID
		backup.S3StorageID = &primary
	}
	if err := model.Create(r.Context(), backup); err != nil {
		return web.Fail(fmt.Errorf("create a backup schedule of database %s: %w", database.Row.UUID, err))
	}
	if !saveS3 {
		// save_s3 has a database default of true, so a zero value is left out of
		// the insert. Write the false this request asked for.
		if _, err := db.Table("scheduled_database_backups").WhereEq("id", backup.ID).Update(r.Context(), db.Values{"save_s3": false}); err != nil {
			return web.Fail(fmt.Errorf("store save_s3 of backup %s: %w", backup.UUID, err))
		}
		backup.SaveS3 = false
	}
	if storages != nil {
		ids := make([]int64, 0, len(storages))
		for _, storage := range storages {
			ids = append(ids, storage.ID)
		}
		if err := backup.SyncS3Storages(r.Context(), ids); err != nil {
			return web.Fail(err)
		}
	}

	audit.LogRequest(r, "api.database.backup_created", map[string]any{
		"team_id":       teamID,
		"database_uuid": database.Row.UUID,
		"backup_uuid":   backup.UUID,
		"frequency":     backup.Frequency,
		"save_s3":       backup.SaveS3,
		"backup_now":    backupNow,
	}, "info")

	return web.JSON(map[string]any{
		"uuid":    backup.UUID,
		"message": "Backup configuration created successfully.",
	}).WithStatus(http.StatusCreated)
}

// A11BackupUpdate answers PATCH /api/v1/databases/{uuid}/backups/{scheduled_backup_uuid}.
func A11BackupUpdate(r *web.Request) *web.Response {
	teamID, err := a10TeamID(r)
	if err != nil {
		return web.Fail(err)
	}
	input, problem := a10Input(r)
	if problem != nil {
		return problem
	}
	if errors := a11UpdateBackupErrors(r.Context(), input); len(errors) > 0 {
		return a11Validation(errors)
	}

	database, failure := a11BackupDatabaseOf(r, teamID)
	if failure != nil {
		return failure
	}
	backupNow, _ := a11BoolValue(input, "backup_now")
	if backupNow && !a11TokenCanDeploy(r) {
		return a11DeployForbidden("A backup that runs now copies the database on the server, so it needs a token with the deploy permission.")
	}
	if frequency, present := input["frequency"].(string); present && frequency != "" && !a11ValidCron(frequency) {
		return a11Validation(map[string]any{
			"frequency": []string{"Invalid cron expression or frequency format."},
		})
	}

	storages, failure := a11RequestedS3Storages(r, input, teamID)
	if failure != nil {
		return failure
	}

	backup, found, err := a11FindBackup(r.Context(), teamID, database, r.PathValue("scheduled_backup_uuid"))
	if err != nil {
		return web.Fail(err)
	}
	if !found {
		return a11Message(http.StatusNotFound, "Backup config not found.")
	}

	saveS3 := backup.SaveS3
	if value, present := a11BoolValue(input, "save_s3"); present {
		saveS3 = value
	}
	requestedSaveS3, saveS3Present := a11BoolValue(input, "save_s3")
	if (saveS3Present && requestedSaveS3 && storages == nil) || (saveS3 && storages != nil && len(storages) == 0) {
		return a11S3StorageRequired()
	}
	if extra := a11ExtraFields(a11WithoutBackup(a11RequestFields(input), "backup_now"), a11BackupConfigFields); len(extra) > 0 {
		errors := map[string]any{}
		for field := range extra {
			errors[field] = []string{"This field is not allowed."}
		}

		return a11Validation(errors)
	}
	if a11BackupBool(input, "disable_local_backup") && !saveS3 {
		return a11DisableLocalBackupWithoutS3()
	}

	values := a11BackupValues(input)
	if !saveS3 {
		values["disable_local_backup"] = false
	}
	if databases, present := input["databases_to_backup"]; present && databases != nil {
		if text, ok := databases.(string); ok && text != "" {
			if message := a11DatabasesBackupInputError(text); message != "" {
				return a11Validation(map[string]any{"databases_to_backup": []string{message}})
			}
		}
	}

	var storageIDs []int64
	if storages != nil {
		for _, storage := range storages {
			storageIDs = append(storageIDs, storage.ID)
		}
		values["s3_storage_id"] = storages[0].ID
		if _, hasList := input["s3_storage_uuids"]; !hasList {
			current, err := backup.SelectedS3Storages(r.Context())
			if err != nil {
				return web.Fail(err)
			}
			currentIDs := make([]int64, 0, len(current))
			for _, storage := range current {
				currentIDs = append(currentIDs, storage.ID)
			}
			if a11ContainsID(currentIDs, storages[0].ID) {
				storageIDs = currentIDs
			}
		}
	}

	if len(values) > 0 {
		if err := model.Update(r.Context(), backup, values); err != nil {
			return web.Fail(fmt.Errorf("update backup %s: %w", backup.UUID, err))
		}
	}
	if storageIDs != nil {
		primary := storageIDs[0]
		backup.S3StorageID = &primary
		if err := backup.SyncS3Storages(r.Context(), storageIDs); err != nil {
			return web.Fail(err)
		}
	}

	audit.LogRequest(r, "api.database.backup_updated", map[string]any{
		"team_id":        teamID,
		"backup_uuid":    backup.UUID,
		"database_id":    backup.DatabaseID,
		"changed_fields": a11KeysOf(input),
		"backup_now":     backupNow,
	}, "info")

	return web.JSON(map[string]any{"message": "Database backup configuration updated"})
}

// A11BackupDelete answers DELETE /api/v1/databases/{uuid}/backups/{scheduled_backup_uuid}.
func A11BackupDelete(r *web.Request) *web.Response {
	teamID, err := a10TeamID(r)
	if err != nil {
		return web.Fail(err)
	}
	database, failure := a11BackupDatabaseOf(r, teamID)
	if failure != nil {
		return failure
	}
	backup, found, err := a11FindBackup(r.Context(), teamID, database, r.PathValue("scheduled_backup_uuid"))
	if err != nil {
		return web.Fail(err)
	}
	if !found {
		return a11Message(http.StatusNotFound, "Backup configuration not found.")
	}

	if _, err := db.Table("scheduled_database_backup_executions").
		WhereEq("scheduled_database_backup_id", backup.ID).
		Delete(r.Context()); err != nil {
		return web.Fail(fmt.Errorf("delete the executions of backup %s: %w", backup.UUID, err))
	}
	if err := model.Delete(r.Context(), backup); err != nil {
		return web.Fail(fmt.Errorf("delete backup %s: %w", backup.UUID, err))
	}

	audit.LogRequest(r, "api.database.backup_deleted", map[string]any{
		"team_id":       teamID,
		"database_uuid": database.Row.UUID,
		"backup_uuid":   backup.UUID,
		"delete_s3":     a11QueryBool(r, "delete_s3"),
	}, "info")

	return web.JSON(map[string]any{"message": "Backup configuration and all executions deleted."})
}

// A11BackupExecutionList answers
// GET /api/v1/databases/{uuid}/backups/{scheduled_backup_uuid}/executions.
func A11BackupExecutionList(r *web.Request) *web.Response {
	teamID, err := a10TeamID(r)
	if err != nil {
		return web.Fail(err)
	}
	database, failure := a11BackupDatabaseOf(r, teamID)
	if failure != nil {
		return failure
	}
	backup, found, err := a11FindBackup(r.Context(), teamID, database, r.PathValue("scheduled_backup_uuid"))
	if err != nil {
		return web.Fail(err)
	}
	if !found {
		return a11Message(http.StatusNotFound, "Backup configuration not found.")
	}

	executions, err := a11ExecutionsOf(r.Context(), backup.ID)
	if err != nil {
		return web.Fail(err)
	}
	secrets := a11CanReadSecrets(r.Context())
	body := make([]any, 0, len(executions))
	for index := range executions {
		execution := executions[index]
		message := any(nil)
		if secrets && execution.Message != nil {
			message = *execution.Message
		}
		createdAt := any(nil)
		if execution.CreatedAt != nil {
			createdAt = execution.CreatedAt.Format(time.RFC3339)
		}
		body = append(body, map[string]any{
			"uuid":       execution.UUID,
			"filename":   execution.Filename,
			"size":       execution.Size,
			"created_at": createdAt,
			"message":    message,
			"status":     execution.Status,
		})
	}

	return web.JSON(map[string]any{"executions": body})
}

// A11BackupExecutionDelete answers
// DELETE /api/v1/databases/{uuid}/backups/{scheduled_backup_uuid}/executions/{execution_uuid}.
func A11BackupExecutionDelete(r *web.Request) *web.Response {
	teamID, err := a10TeamID(r)
	if err != nil {
		return web.Fail(err)
	}
	database, failure := a11BackupDatabaseOf(r, teamID)
	if failure != nil {
		return failure
	}
	backup, found, err := a11FindBackup(r.Context(), teamID, database, r.PathValue("scheduled_backup_uuid"))
	if err != nil {
		return web.Fail(err)
	}
	if !found {
		return a11Message(http.StatusNotFound, "Backup configuration not found.")
	}
	execution, err := model.Query[models.ScheduledDatabaseBackupExecution]().
		WhereEq("scheduled_database_backup_id", backup.ID).
		WhereEq("uuid", r.PathValue("execution_uuid")).
		First(r)
	if db.IsNotFound(err) {
		return a11Message(http.StatusNotFound, "Backup execution not found.")
	}
	if err != nil {
		return web.Fail(fmt.Errorf("load the execution %s: %w", r.PathValue("execution_uuid"), err))
	}
	if err := model.Delete(r.Context(), &execution); err != nil {
		return web.Fail(fmt.Errorf("delete execution %s: %w", execution.UUID, err))
	}

	audit.LogRequest(r, "api.database.backup_execution_deleted", map[string]any{
		"team_id":        teamID,
		"database_uuid":  database.Row.UUID,
		"backup_uuid":    backup.UUID,
		"execution_uuid": execution.UUID,
	}, "info")

	return web.JSON(map[string]any{"message": "Backup execution deleted."})
}

// a11BackupDatabaseOf finds the database of the route, or answers 404.
func a11BackupDatabaseOf(r *web.Request, teamID int64) (a11BackupDatabase, *web.Response) {
	row, found, err := a10DatabaseByUUID(r, r.PathValue("uuid"), teamID)
	if err != nil {
		return a11BackupDatabase{}, web.Fail(err)
	}
	if !found {
		return a11BackupDatabase{}, a11Message(http.StatusNotFound, "Database not found.")
	}

	return a11BackupDatabase{Row: row, Morph: a10MorphOf(row.DatabaseType)}, nil
}

// a11BackupsOf lists the backup schedules of a database, newest first.
func a11BackupsOf(ctx context.Context, teamID int64, database a11BackupDatabase) ([]models.ScheduledDatabaseBackup, error) {
	backups, err := model.Query[models.ScheduledDatabaseBackup]().
		WhereEq("team_id", teamID).
		WhereEq("database_id", a10IDOf(database.Row.Model)).
		WhereEq("database_type", database.Morph).
		OrderByDesc("created_at").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the backups of database %s: %w", database.Row.UUID, err)
	}

	return backups, nil
}

// a11FindBackup finds one backup schedule of the database.
func a11FindBackup(ctx context.Context, teamID int64, database a11BackupDatabase, uuid string) (*models.ScheduledDatabaseBackup, bool, error) {
	backup, err := model.Query[models.ScheduledDatabaseBackup]().
		WhereEq("team_id", teamID).
		WhereEq("database_id", a10IDOf(database.Row.Model)).
		WhereEq("database_type", database.Morph).
		WhereEq("uuid", uuid).
		First(ctx)
	if db.IsNotFound(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("load backup %s: %w", uuid, err)
	}

	return &backup, true, nil
}

// a11ExecutionsOf lists the executions of a backup, newest first.
func a11ExecutionsOf(ctx context.Context, backupID int64) ([]models.ScheduledDatabaseBackupExecution, error) {
	executions, err := model.Query[models.ScheduledDatabaseBackupExecution]().
		WhereEq("scheduled_database_backup_id", backupID).
		OrderByDesc("created_at").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the executions of backup %d: %w", backupID, err)
	}

	return executions, nil
}

// a11BackupArray serializes one backup with its executions and S3 destination
// attributes, without the storages themselves.
func a11BackupArray(ctx context.Context, backup *models.ScheduledDatabaseBackup, secrets bool) (map[string]any, error) {
	array, err := a10PHPArray(backup)
	if err != nil {
		return nil, err
	}
	for _, key := range []string{"s3", "s3_storages", "latest_log", "team", "executions"} {
		delete(array, key)
	}
	array["database_backup_retention_max_storage_locally"] = backup.DatabaseBackupRetentionMaxStorageLocally.Float64()
	array["database_backup_retention_max_storage_s3"] = backup.DatabaseBackupRetentionMaxStorageS3.Float64()

	executions, err := a11ExecutionsOf(ctx, backup.ID)
	if err != nil {
		return nil, err
	}
	rows := make([]any, 0, len(executions))
	for index := range executions {
		execution := executions[index]
		executionArray, err := a10PHPArray(&execution)
		if err != nil {
			return nil, err
		}
		if !secrets {
			executionArray["message"] = nil
		}
		rows = append(rows, executionArray)
	}
	array["executions"] = rows

	storages, err := backup.SelectedS3Storages(ctx)
	if err != nil {
		return nil, err
	}
	uuids := make([]string, 0, len(storages))
	for _, storage := range storages {
		uuids = append(uuids, storage.UUID)
	}
	array["s3_storage_uuids"] = uuids
	if backup.S3StorageID == nil || len(storages) == 0 {
		array["s3_storage_uuid"] = nil
	} else {
		array["s3_storage_uuid"] = storages[0].UUID
	}

	return array, nil
}

// a11RequestedS3Storages resolves the S3 destinations of a backup request,
// primary first. It answers 422 when a destination is invalid.
func a11RequestedS3Storages(r *web.Request, input map[string]any, teamID int64) ([]models.S3Storage, *web.Response) {
	list, hasList := input["s3_storage_uuids"]
	primary, hasPrimary := input["s3_storage_uuid"].(string)
	hasPrimary = hasPrimary && primary != ""
	if !hasList && !hasPrimary {
		return nil, nil
	}

	uuids := make([]string, 0, 4)
	seen := map[string]bool{}
	add := func(uuid string) {
		if uuid == "" || seen[uuid] {
			return
		}
		seen[uuid] = true
		uuids = append(uuids, uuid)
	}
	if hasList {
		items, ok := list.([]any)
		if !ok {
			return nil, a11Validation(map[string]any{"s3_storage_uuids": []string{"The s3 storage uuids field must be an array."}})
		}
		for _, item := range items {
			uuid, ok := item.(string)
			if !ok {
				return nil, a11Validation(map[string]any{"s3_storage_uuids": []string{"Each s3 storage uuid must be a string."}})
			}
			add(uuid)
		}
	} else {
		add(primary)
	}

	primaryUUID := primary
	if primaryUUID == "" && len(uuids) > 0 {
		primaryUUID = uuids[0]
	}
	errorField := "s3_storage_uuid"
	if hasList {
		errorField = "s3_storage_uuids"
	}
	if primaryUUID != "" && !a11ContainsString(uuids, primaryUUID) {
		return nil, a11Validation(map[string]any{
			"s3_storage_uuid": []string{"The s3_storage_uuid must be one of the s3_storage_uuids."},
		})
	}
	if len(uuids) == 0 {
		return []models.S3Storage{}, nil
	}

	storages, err := model.Query[models.S3Storage]().
		WhereEq("team_id", teamID).
		WhereIn("uuid", uuids).
		OrderBy("name").
		Get(r)
	if err != nil {
		return nil, web.Fail(fmt.Errorf("load the S3 storages of the request: %w", err))
	}
	if len(storages) != len(uuids) {
		return nil, a11Validation(map[string]any{
			errorField: []string{"The selected S3 storage is invalid for this team."},
		})
	}

	sorted := make([]models.S3Storage, 0, len(storages))
	for _, storage := range storages {
		if storage.UUID == primaryUUID {
			sorted = append(sorted, storage)
		}
	}
	for _, storage := range storages {
		if storage.UUID != primaryUUID {
			sorted = append(sorted, storage)
		}
	}

	return sorted, nil
}

// a11CreateBackupErrors is the create backup validator.
func a11CreateBackupErrors(ctx context.Context, input map[string]any) map[string]any {
	errors := a11BackupCommonErrors(ctx, input)
	if value, present := input["frequency"]; !present || value == nil {
		errors["frequency"] = []string{"This field is required."}
	} else if _, ok := value.(string); !ok {
		errors["frequency"] = []string{"The frequency field must be a string."}
	}

	return errors
}

// a11UpdateBackupErrors is the update backup validator.
func a11UpdateBackupErrors(ctx context.Context, input map[string]any) map[string]any {
	return a11BackupCommonErrors(ctx, input)
}

// a11BackupCommonErrors validates the fields both backup endpoints share.
func a11BackupCommonErrors(ctx context.Context, input map[string]any) map[string]any {
	errors := map[string]any{}
	for _, field := range []string{"enabled", "save_s3", "disable_local_backup", "dump_all", "backup_now"} {
		if value, present := input[field]; present && value != nil && !a11IsBool(value) {
			errors[field] = []string{"The " + a11FieldName(field) + " field must be true or false."}
		}
	}
	if value, present := input["s3_storage_uuid"]; present && value != nil {
		uuid, ok := value.(string)
		if !ok {
			errors["s3_storage_uuid"] = []string{"The s3 storage uuid field must be a string."}
		} else if uuid != "" {
			exists, err := db.Table("s3_storages").WhereEq("uuid", uuid).Exists(ctx)
			if err != nil {
				return map[string]any{"s3_storage_uuid": []string{"The selected s3 storage uuid is invalid."}}
			}
			if !exists {
				errors["s3_storage_uuid"] = []string{"The selected s3 storage uuid is invalid."}
			}
		}
	}
	if value, present := input["s3_storage_uuids"]; present && value != nil {
		items, ok := value.([]any)
		if !ok {
			errors["s3_storage_uuids"] = []string{"The s3 storage uuids field must be an array."}
		} else {
			seen := map[string]bool{}
			for index, item := range items {
				uuid, ok := item.(string)
				field := "s3_storage_uuids." + strconv.Itoa(index)
				switch {
				case !ok:
					errors[field] = []string{"The " + field + " field must be a string."}
				case seen[uuid]:
					errors[field] = []string{"The " + field + " field has a duplicate value."}
				default:
					seen[uuid] = true
				}
			}
		}
	}
	if value, present := input["databases_to_backup"]; present && value != nil {
		if _, ok := value.(string); !ok {
			errors["databases_to_backup"] = []string{"The databases to backup field must be a string."}
		}
	}
	for _, field := range []string{"database_backup_retention_amount_locally", "database_backup_retention_days_locally", "database_backup_retention_amount_s3", "database_backup_retention_days_s3"} {
		if value, present := input[field]; present {
			number, ok := a11IntegerValue(value)
			switch {
			case !ok:
				errors[field] = []string{"The " + a11FieldName(field) + " field must be an integer."}
			case number < 0:
				errors[field] = []string{"The " + a11FieldName(field) + " field must be at least 0."}
			}
		}
	}
	for _, field := range []string{"database_backup_retention_max_storage_locally", "database_backup_retention_max_storage_s3"} {
		if value, present := input[field]; present {
			number, ok := a11NumberValue(value)
			switch {
			case !ok:
				errors[field] = []string{"The " + a11FieldName(field) + " field must be a number."}
			case number < 0:
				errors[field] = []string{"The " + a11FieldName(field) + " field must be at least 0."}
			}
		}
	}
	if value, present := input["timeout"]; present {
		number, ok := a11IntegerValue(value)
		switch {
		case !ok:
			errors["timeout"] = []string{"The timeout field must be an integer."}
		case number < 60:
			errors["timeout"] = []string{"The timeout field must be at least 60."}
		case number > 36000:
			errors["timeout"] = []string{"The timeout field must not be greater than 36000."}
		}
	}
	if value, present := input["missing_backup_notification_days"]; present {
		number, ok := a11IntegerValue(value)
		switch {
		case !ok:
			errors["missing_backup_notification_days"] = []string{"The missing backup notification days field must be an integer."}
		case number < 0:
			errors["missing_backup_notification_days"] = []string{"The missing backup notification days field must be at least 0."}
		case number > 365:
			errors["missing_backup_notification_days"] = []string{"The missing backup notification days field must not be greater than 365."}
		}
	}
	if value, present := input["frequency"]; present && value != nil {
		if _, ok := value.(string); !ok {
			errors["frequency"] = []string{"The frequency field must be a string."}
		}
	}

	return errors
}

// a11BackupValues converts the backup configuration fields of a request into
// column values.
func a11BackupValues(input map[string]any) db.Values {
	values := db.Values{}
	if value, present := input["frequency"]; present {
		if text, ok := value.(string); ok {
			values["frequency"] = text
		}
	}
	for _, field := range []string{"enabled", "save_s3", "dump_all", "disable_local_backup"} {
		if value, present := input[field]; present {
			if flag, ok := a11BoolValue(input, field); ok {
				values[field] = flag
			} else if value == nil {
				values[field] = false
			}
		}
	}
	if value, present := input["databases_to_backup"]; present {
		if value == nil {
			values["databases_to_backup"] = nil
		} else if text, ok := value.(string); ok {
			values["databases_to_backup"] = text
		}
	}
	for _, field := range []string{
		"database_backup_retention_amount_locally", "database_backup_retention_days_locally",
		"database_backup_retention_amount_s3", "database_backup_retention_days_s3",
		"timeout", "missing_backup_notification_days",
	} {
		if value, present := input[field]; present {
			if number, ok := a11IntegerValue(value); ok {
				values[field] = int32(number)
			}
		}
	}
	for _, field := range []string{"database_backup_retention_max_storage_locally", "database_backup_retention_max_storage_s3"} {
		if value, present := input[field]; present {
			if number, ok := a11NumberValue(value); ok {
				values[field] = numeric.MustParse(strconv.FormatFloat(number, 'f', -1, 64))
			}
		}
	}

	return values
}

// a11ApplyBackupNumbers writes the numeric fields of a new schedule.
func a11ApplyBackupNumbers(backup *models.ScheduledDatabaseBackup, input map[string]any) {
	if value, present := input["database_backup_retention_amount_locally"]; present {
		if number, ok := a11IntegerValue(value); ok {
			backup.DatabaseBackupRetentionAmountLocally = int32(number)
		}
	}
	if value, present := input["database_backup_retention_days_locally"]; present {
		if number, ok := a11IntegerValue(value); ok {
			backup.DatabaseBackupRetentionDaysLocally = int32(number)
		}
	}
	if value, present := input["database_backup_retention_amount_s3"]; present {
		if number, ok := a11IntegerValue(value); ok {
			backup.DatabaseBackupRetentionAmountS3 = int32(number)
		}
	}
	if value, present := input["database_backup_retention_days_s3"]; present {
		if number, ok := a11IntegerValue(value); ok {
			backup.DatabaseBackupRetentionDaysS3 = int32(number)
		}
	}
	if value, present := input["database_backup_retention_max_storage_locally"]; present {
		if number, ok := a11NumberValue(value); ok {
			backup.DatabaseBackupRetentionMaxStorageLocally = numeric.MustParse(strconv.FormatFloat(number, 'f', -1, 64))
		}
	}
	if value, present := input["database_backup_retention_max_storage_s3"]; present {
		if number, ok := a11NumberValue(value); ok {
			backup.DatabaseBackupRetentionMaxStorageS3 = numeric.MustParse(strconv.FormatFloat(number, 'f', -1, 64))
		}
	}
	if value, present := input["missing_backup_notification_days"]; present {
		if number, ok := a11IntegerValue(value); ok {
			backup.MissingBackupNotificationDays = int32(number)
		}
	}
}

// a11DefaultDatabasesToBackup is the PHP default of the field for a database
// type, or nil when the type has none.
func a11DefaultDatabasesToBackup(row a10Row) *string {
	switch database := row.Model.(type) {
	case *models.StandalonePostgresql:
		value := database.PostgresDb

		return &value
	case *models.StandaloneMysql:
		value := database.MysqlDatabase

		return &value
	case *models.StandaloneMariadb:
		value := database.MariadbDatabase

		return &value
	case *models.StandaloneClickhouse:
		value := database.ClickhouseDb

		return &value
	}

	return nil
}

// a11BackupSolutionAvailable reports whether an engine supports scheduled
// backups.
func a11BackupSolutionAvailable(databaseType string) bool {
	switch databaseType {
	case "standalone-redis", "standalone-keydb", "standalone-dragonfly":
		return false
	}

	return true
}

// a11DatabasesBackupInputError is validateDatabasesBackupInput: the message of
// the first database or collection name with a shell metacharacter.
func a11DatabasesBackupInputError(input string) string {
	for _, entry := range strings.Split(input, "|") {
		entry = strings.TrimSpace(entry)
		if entry == "" || entry == "all" || entry == "*" {
			continue
		}
		names := strings.Split(entry, ",")
		if before, after, found := strings.Cut(entry, ":"); found {
			if message := a11ShellSafePathError(before, "database name"); message != "" {
				return message
			}
			names = strings.Split(after, ",")
			for _, name := range names {
				if message := a11ShellSafePathError(strings.TrimSpace(name), "collection name"); message != "" {
					return message
				}
			}
			continue
		}
		for _, name := range names {
			name = strings.TrimSpace(name)
			if name == "" || name == "all" || name == "*" {
				continue
			}
			if message := a11ShellSafePathError(name, "database name"); message != "" {
				return message
			}
		}
	}

	return ""
}

// a11ShellSafePathError is validateShellSafePath: the message for the first
// forbidden shell metacharacter.
func a11ShellSafePathError(input, contextName string) string {
	for _, forbidden := range []string{"`", "$(", "${", "|", "&", ";", "\n", "\r", "\t", ">", "<"} {
		if strings.Contains(input, forbidden) {
			return "Invalid " + contextName + ": contains forbidden character '" + forbidden +
				"'. Shell metacharacters are not allowed for security reasons."
		}
	}

	return ""
}

// a11S3StorageRequired is the 422 of save_s3 without a destination.
func a11S3StorageRequired() *web.Response {
	return a11Validation(map[string]any{
		"s3_storage_uuid": []string{"The s3_storage_uuid or s3_storage_uuids field is required when save_s3 is true."},
	})
}

// a11DisableLocalBackupWithoutS3 is the 422 of disable_local_backup without S3.
func a11DisableLocalBackupWithoutS3() *web.Response {
	return a11Validation(map[string]any{
		"disable_local_backup": []string{"Local backups can only be disabled when save_s3 is true."},
	})
}

// a11BackupBool reads a boolean backup field.
func a11BackupBool(input map[string]any, key string) bool {
	value, _ := a11BoolValue(input, key)

	return value
}

// a11BackupBoolDefault reads a boolean backup field with a default.
func a11BackupBoolDefault(input map[string]any, key string, fallback bool) bool {
	value, present := a11BoolValue(input, key)
	if !present {
		return fallback
	}

	return value
}

// a11WithoutBackup copies a key set without one key, so the extra field check
// can allow backup_now.
func a11WithoutBackup(keys map[string]any, skip string) map[string]any {
	copied := make(map[string]any, len(keys))
	for key := range keys {
		if key != skip {
			copied[key] = true
		}
	}

	return copied
}

// a11RequestFields maps the keys of a request body.
func a11RequestFields(input map[string]any) map[string]any {
	keys := make(map[string]any, len(input))
	for key := range input {
		keys[key] = true
	}

	return keys
}

// a11KeysOf lists the keys of a body.
func a11KeysOf(input map[string]any) []string {
	keys := make([]string, 0, len(input))
	for key := range input {
		keys = append(keys, key)
	}

	return keys
}

// a11CanReadSecrets reports whether the token may read the secrets of a
// resource, as canReadResourceSecretsFromApi does.
func a11CanReadSecrets(ctx context.Context) bool {
	flags, _ := middleware.SensitiveFlagsFrom(ctx)

	return flags.CanReadSensitive
}

// a11ContainsString reports whether values holds value.
func a11ContainsString(values []string, value string) bool {
	for _, item := range values {
		if item == value {
			return true
		}
	}

	return false
}

// a11ContainsID reports whether values holds id.
func a11ContainsID(values []int64, id int64) bool {
	for _, item := range values {
		if item == id {
			return true
		}
	}

	return false
}

// a11QueryBool reads a boolean query parameter.
func a11QueryBool(r *web.Request, key string) bool {
	value := r.URL.Query().Get(key)

	return value == "1" || value == "true" || value == "on"
}
