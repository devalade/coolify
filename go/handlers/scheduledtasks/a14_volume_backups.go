package scheduledtasks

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
	"go.laravel.com/queue"
	"go.laravel.com/web"

	"app/internal/apiresponse"
	"app/internal/containerfiles"
	"app/internal/ssh"
	"app/internal/volumeops"
	"app/jobs"
	"app/models"
	"app/policies"
)

// The morph names that the storage columns store.
const (
	a14PersistentVolumeMorph = `App\Models\LocalPersistentVolume`
	a14FileVolumeMorph       = `App\Models\LocalFileVolume`
	a14ApplicationMorph      = `App\Models\Application`
	a14ServiceMorph          = `App\Models\Service`
	a14StandaloneDockerMorph = `App\Models\StandaloneDocker`
	a14SwarmDockerMorph      = `App\Models\SwarmDocker`
)

// a14BackupFields are the body keys that a storage backup schedule accepts.
var a14BackupFields = []string{
	"frequency",
	"enabled",
	"save_s3",
	"disable_local_backup",
	"stop_during_backup",
	"s3_storage_uuid",
	"s3_storage_uuids",
	"retention_amount_locally",
	"retention_days_locally",
	"retention_max_storage_locally",
	"retention_amount_s3",
	"retention_days_s3",
	"retention_max_storage_s3",
	"timeout",
	"missing_backup_notification_days",
}

// a14Storage is a persistent volume or a mounted directory of a resource.
type a14Storage struct {
	morph       string
	id          int64
	uuid        string
	isDirectory bool
	isHostFile  bool
}

// Type is the value of the storage_type field of a response.
func (s *a14Storage) Type() string {
	if s.morph == a14FileVolumeMorph {
		return "directory"
	}

	return "persistent"
}

// ApplicationBackupUpsert answers PUT
// /applications/{uuid}/storages/{storage_uuid}/backups.
func ApplicationBackupUpsert(r *web.Request) *web.Response { return a14BackupUpsert(r, "application") }

// ServiceBackupUpsert answers PUT /services/{uuid}/storages/{storage_uuid}/backups.
func ServiceBackupUpsert(r *web.Request) *web.Response { return a14BackupUpsert(r, "service") }

// DatabaseBackupUpsert answers PUT /databases/{uuid}/storages/{storage_uuid}/backups.
func DatabaseBackupUpsert(r *web.Request) *web.Response { return a14BackupUpsert(r, "database") }

// ApplicationBackupRun answers POST
// /applications/{uuid}/storages/{storage_uuid}/backups/run.
func ApplicationBackupRun(r *web.Request) *web.Response { return a14BackupRun(r, "application") }

// ServiceBackupRun answers POST /services/{uuid}/storages/{storage_uuid}/backups/run.
func ServiceBackupRun(r *web.Request) *web.Response { return a14BackupRun(r, "service") }

// DatabaseBackupRun answers POST /databases/{uuid}/storages/{storage_uuid}/backups/run.
func DatabaseBackupRun(r *web.Request) *web.Response { return a14BackupRun(r, "database") }

// ApplicationBackupDestroy answers DELETE
// /applications/{uuid}/storages/{storage_uuid}/backups.
func ApplicationBackupDestroy(r *web.Request) *web.Response {
	return a14BackupDestroy(r, "application")
}

// ServiceBackupDestroy answers DELETE /services/{uuid}/storages/{storage_uuid}/backups.
func ServiceBackupDestroy(r *web.Request) *web.Response { return a14BackupDestroy(r, "service") }

// DatabaseBackupDestroy answers DELETE /databases/{uuid}/storages/{storage_uuid}/backups.
func DatabaseBackupDestroy(r *web.Request) *web.Response { return a14BackupDestroy(r, "database") }

func a14BackupUpsert(r *web.Request, kind string) *web.Response {
	teamID, failure := a14TeamID(r)
	if failure != nil {
		return failure
	}
	body, invalid := apiresponse.A13Body(r)
	if invalid != nil {
		return invalid
	}
	res, failure := a14FindResource(r, kind, teamID, "")
	if failure != nil {
		return failure
	}
	if failure := a14AuthorizeUpdate(r, res, policies.LevelWrite); failure != nil {
		return failure
	}

	if a14Boolean(body["stop_during_backup"]) && !a14HasDeployAbility(r) {
		return a14DeployForbidden("A backup that stops the containers needs a token with the deploy permission.")
	}

	storage, failure := a14FindStorage(r, res, r.PathValue("storage_uuid"))
	if failure != nil {
		return failure
	}

	errors, storages, saveToS3 := a14ValidateBackup(r, body, storage, teamID)
	if len(errors) > 0 {
		return a14ValidationFailed(errors)
	}

	return a14PersistBackup(r, res, storage, teamID, storages, saveToS3, body)
}

func a14BackupRun(r *web.Request, kind string) *web.Response {
	teamID, failure := a14TeamID(r)
	if failure != nil {
		return failure
	}
	res, failure := a14FindResource(r, kind, teamID, "")
	if failure != nil {
		return failure
	}
	if failure := a14AuthorizeUpdate(r, res, policies.LevelWrite); failure != nil {
		return failure
	}

	storage, failure := a14FindStorage(r, res, r.PathValue("storage_uuid"))
	if failure != nil {
		return failure
	}
	backup, failure := a14FindBackup(r, storage)
	if failure != nil {
		return failure
	}

	if _, err := queue.Dispatch(r, jobs.VolumeBackup{BackupID: backup.ID}); err != nil {
		return web.Fail(fmt.Errorf("queue volume backup %s: %w", backup.UUID, err))
	}

	a14Audit(r, "api.volume_backup.run", map[string]any{
		"team_id":       teamID,
		"resource_type": kind,
		"resource_uuid": res.resource.ResourceUUID(),
		"storage_uuid":  storage.uuid,
		"backup_uuid":   backup.UUID,
	})

	return web.JSON(map[string]any{
		"message": "Storage backup queued.",
		"uuid":    backup.UUID,
	})
}

func a14BackupDestroy(r *web.Request, kind string) *web.Response {
	teamID, failure := a14TeamID(r)
	if failure != nil {
		return failure
	}
	res, failure := a14FindResource(r, kind, teamID, "Resource not found.")
	if failure != nil {
		return failure
	}
	if failure := a14AuthorizeUpdate(r, res, policies.LevelDelete); failure != nil {
		return failure
	}

	storage, failure := a14FindStorage(r, res, r.PathValue("storage_uuid"))
	if failure != nil {
		return failure
	}
	backup, failure := a14FindBackup(r, storage)
	if failure != nil {
		return failure
	}

	if failure := a14DeleteBackup(r, backup); failure != nil {
		return failure
	}

	a14Audit(r, "api.volume_backup.schedule_deleted", map[string]any{
		"team_id":       teamID,
		"resource_type": kind,
		"resource_uuid": res.resource.ResourceUUID(),
		"storage_uuid":  storage.uuid,
		"backup_uuid":   backup.UUID,
	})

	return a14Message(http.StatusOK, "Storage backup schedule and archives deleted.")
}

// a14FindStorage loads the persistent volume or mounted directory of a resource,
// as VolumeBackupsController::findStorage() resolves it. A service resolves the
// storages of its containers.
func a14FindStorage(r *web.Request, res *a14Resource, uuid string) (*a14Storage, *web.Response) {
	if uuid == "" {
		return nil, a14Message(http.StatusNotFound, "Storage not found.")
	}

	if res.service != nil {
		applications, err := model.Query[models.ServiceApplication]().
			WhereEq("service_id", res.service.ID).
			OrderBy("id").
			Get(r)
		if err != nil {
			return nil, web.Fail(fmt.Errorf("list the containers of service %s: %w", res.service.UUID, err))
		}
		for index := range applications {
			storage, failure := a14FindStorageOf(r, models.ServiceApplicationMorphName, applications[index].ID, uuid)
			if failure != nil {
				return nil, failure
			}
			if storage != nil {
				return storage, nil
			}
		}
		databases, err := model.Query[models.ServiceDatabase]().
			WhereEq("service_id", res.service.ID).
			OrderBy("id").
			Get(r)
		if err != nil {
			return nil, web.Fail(fmt.Errorf("list the databases of service %s: %w", res.service.UUID, err))
		}
		for index := range databases {
			storage, failure := a14FindStorageOf(r, models.ServiceDatabaseMorphName, databases[index].ID, uuid)
			if failure != nil {
				return nil, failure
			}
			if storage != nil {
				return storage, nil
			}
		}

		return nil, a14Message(http.StatusNotFound, "Storage not found.")
	}

	storage, failure := a14FindStorageOf(r, res.resource.MorphName(), res.resource.ResourceKey(), uuid)
	if failure != nil {
		return nil, failure
	}
	if storage == nil {
		return nil, a14Message(http.StatusNotFound, "Storage not found.")
	}

	return storage, nil
}

// a14FindStorageOf loads one storage of an owner by its uuid.
func a14FindStorageOf(r *web.Request, morph string, owner int64, uuid string) (*a14Storage, *web.Response) {
	volume, err := model.Query[models.LocalPersistentVolume]().
		WhereEq("resource_type", morph).
		WhereEq("resource_id", owner).
		WhereEq("uuid", uuid).
		OrderBy("id").
		First(r)
	if err == nil {
		return &a14Storage{morph: a14PersistentVolumeMorph, id: volume.ID, uuid: volume.UUID}, nil
	}
	if !db.IsNotFound(err) {
		return nil, web.Fail(fmt.Errorf("load the volume %s: %w", uuid, err))
	}

	file, err := model.Query[models.LocalFileVolume]().
		WhereEq("resource_type", morph).
		WhereEq("resource_id", owner).
		WhereEq("uuid", uuid).
		OrderBy("id").
		First(r)
	if err == nil {
		return &a14Storage{
			morph:       a14FileVolumeMorph,
			id:          file.ID,
			uuid:        file.UUID,
			isDirectory: file.IsDirectory,
			isHostFile:  file.IsHostFile,
		}, nil
	}
	if !db.IsNotFound(err) {
		return nil, web.Fail(fmt.Errorf("load the directory %s: %w", uuid, err))
	}

	return nil, nil
}

// a14FindBackup loads the schedule of a storage, or answers 404.
func a14FindBackup(r *web.Request, storage *a14Storage) (*models.ScheduledVolumeBackup, *web.Response) {
	backup, err := model.Query[models.ScheduledVolumeBackup]().
		WhereEq("backupable_type", storage.morph).
		WhereEq("backupable_id", storage.id).
		OrderBy("id").
		First(r)
	if db.IsNotFound(err) {
		return nil, a14Message(http.StatusNotFound, "Storage backup schedule not found.")
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("load the backup schedule of storage %s: %w", storage.uuid, err))
	}

	return &backup, nil
}

// a14ValidateBackup applies the rules of validateUpsertRequest(). It returns
// the messages, the selected S3 storages, and whether the backup goes to S3.
func a14ValidateBackup(r *web.Request, body map[string]any, storage *a14Storage, teamID int64) (map[string][]string, []models.S3Storage, bool) {
	errors := map[string][]string{}

	a14ValidateString(errors, body, "frequency", true, false, 255)
	a14ValidateBoolean(errors, body, "enabled")
	a14ValidateBoolean(errors, body, "save_s3")
	a14ValidateBoolean(errors, body, "disable_local_backup")
	a14ValidateBoolean(errors, body, "stop_during_backup")
	a14ValidateString(errors, body, "s3_storage_uuid", false, true, 0)
	a14ValidateInteger(errors, body, "retention_amount_locally", 0, 10000)
	a14ValidateInteger(errors, body, "retention_days_locally", 0, 2147483647)
	a14ValidateNumeric(errors, body, "retention_max_storage_locally", 0, 9999999999)
	a14ValidateInteger(errors, body, "retention_amount_s3", 0, 10000)
	a14ValidateInteger(errors, body, "retention_days_s3", 0, 2147483647)
	a14ValidateNumeric(errors, body, "retention_max_storage_s3", 0, 9999999999)
	a14ValidateInteger(errors, body, "timeout", 60, 36000)
	a14ValidateInteger(errors, body, "missing_backup_notification_days", 0, 365)

	rawList, hasList := body["s3_storage_uuids"]
	if hasList {
		list, ok := rawList.([]any)
		if !ok {
			a14AddError(errors, "s3_storage_uuids", a14ValidationMessage("s3_storage_uuids", "array"))
		} else {
			seen := map[string]bool{}
			for index, item := range list {
				field := fmt.Sprintf("s3_storage_uuids.%d", index)
				text, ok := item.(string)
				if !ok {
					a14AddError(errors, field, a14ValidationMessage(field, "string"))

					continue
				}
				if seen[text] {
					a14AddError(errors, field, "The "+a14FieldName(field)+" field has a duplicate value.")

					continue
				}
				seen[text] = true
			}
		}
	}

	a14MergeErrors(errors, a14UnknownFields(body, a14BackupFields))

	if frequency, present := body["frequency"]; present && len(errors["frequency"]) == 0 {
		if text, ok := frequency.(string); !ok || !a14CronValid(text) {
			a14AddError(errors, "frequency", "The frequency must be a valid cron or human expression.")
		}
	}

	saveToS3 := a14Boolean(body["save_s3"])
	if a14Boolean(body["disable_local_backup"]) && !saveToS3 {
		a14AddError(errors, "disable_local_backup", "Local backups can only be disabled when S3 backups are enabled.")
	}

	var storages []models.S3Storage
	if saveToS3 && !a14HasS3ListError(errors) {
		storages = a14ResolveS3Storages(r, body, hasList, teamID, errors)
	}

	if storage.morph == a14FileVolumeMorph && (!storage.isDirectory || storage.isHostFile) {
		a14AddError(errors, "storage_uuid", "Only directory file storages can be backed up.")
	}

	return errors, storages, saveToS3
}

// a14HasS3ListError reports whether the S3 destination fields already failed.
func a14HasS3ListError(errors map[string][]string) bool {
	if len(errors["s3_storage_uuid"]) > 0 || len(errors["s3_storage_uuids"]) > 0 {
		return true
	}
	for field := range errors {
		if strings.HasPrefix(field, "s3_storage_uuids.") {
			return true
		}
	}

	return false
}

// a14ResolveS3Storages applies the destination rules of validateUpsertRequest().
func a14ResolveS3Storages(r *web.Request, body map[string]any, hasList bool, teamID int64, errors map[string][]string) []models.S3Storage {
	var candidates []string
	if hasList {
		if list, ok := body["s3_storage_uuids"].([]any); ok {
			for _, item := range list {
				if text, ok := item.(string); ok && strings.TrimSpace(text) != "" {
					candidates = append(candidates, text)
				}
			}
		}
	} else if value, present := body["s3_storage_uuid"]; present && value != nil {
		if text, ok := value.(string); ok && strings.TrimSpace(text) != "" {
			candidates = append(candidates, text)
		}
	}
	candidates = a14UniqueStrings(candidates)
	if len(candidates) == 0 {
		return nil
	}

	primary := ""
	if value, present := body["s3_storage_uuid"]; present && value != nil {
		if text, ok := value.(string); ok {
			primary = strings.TrimSpace(text)
		}
	}
	if primary == "" && len(candidates) > 0 {
		primary = candidates[0]
	}

	storages, err := model.Query[models.S3Storage]().
		WhereEq("team_id", teamID).
		WhereEq("is_usable", true).
		WhereIn("uuid", candidates).
		OrderBy("id").
		Get(r)
	if err != nil {
		a14AddError(errors, "s3_storage_uuid", "Select a usable S3 storage owned by your team.")

		return nil
	}
	storages = a14PrimaryFirst(storages, primary)

	switch {
	case hasList && primary != "" && !a14ContainsString(candidates, primary):
		a14AddError(errors, "s3_storage_uuid", "The s3_storage_uuid must be one of the s3_storage_uuids.")
	case len(candidates) == 0 || len(storages) != len(candidates):
		field := "s3_storage_uuid"
		if hasList {
			field = "s3_storage_uuids"
		}
		a14AddError(errors, field, "Select a usable S3 storage owned by your team.")
	}

	return storages
}

// a14BackupInput is the typed form of a backup schedule body.
type a14BackupInput struct {
	Frequency                     string
	Enabled                       bool
	SaveS3                        bool
	DisableLocalBackup            bool
	StopDuringBackup              bool
	S3StorageID                   *int64
	RetentionAmountLocally        int32
	RetentionDaysLocally          int32
	RetentionMaxStorageLocally    numeric.Decimal
	RetentionAmountS3             int32
	RetentionDaysS3               int32
	RetentionMaxStorageS3         numeric.Decimal
	Timeout                       *int32
	MissingBackupNotificationDays *int32
}

// a14BackupInputFrom reads the typed fields of a request body.
func a14BackupInputFrom(body map[string]any, storages []models.S3Storage, saveToS3 bool) (a14BackupInput, error) {
	input := a14BackupInput{
		Frequency:          fmt.Sprint(body["frequency"]),
		Enabled:            a14BooleanDefault(body, "enabled", true),
		SaveS3:             saveToS3,
		DisableLocalBackup: saveToS3 && a14Boolean(body["disable_local_backup"]),
		StopDuringBackup:   a14Boolean(body["stop_during_backup"]),
	}
	if len(storages) > 0 {
		id := storages[0].ID
		input.S3StorageID = &id
	}

	amountLocally := a14IntegerDefault(body, "retention_amount_locally", 7)
	input.RetentionAmountLocally = int32(amountLocally)
	input.RetentionDaysLocally = int32(a14IntegerDefault(body, "retention_days_locally", 0))
	locally, err := a14DecimalDefault(body, "retention_max_storage_locally")
	if err != nil {
		return input, err
	}
	input.RetentionMaxStorageLocally = locally
	input.RetentionAmountS3 = int32(a14IntegerDefault(body, "retention_amount_s3", 7))
	input.RetentionDaysS3 = int32(a14IntegerDefault(body, "retention_days_s3", 0))
	s3, err := a14DecimalDefault(body, "retention_max_storage_s3")
	if err != nil {
		return input, err
	}
	input.RetentionMaxStorageS3 = s3
	if value, present := body["timeout"]; present {
		timeout := int32(a14Integer(value))
		input.Timeout = &timeout
	}
	if value, present := body["missing_backup_notification_days"]; present {
		days := int32(a14Integer(value))
		input.MissingBackupNotificationDays = &days
	}

	return input, nil
}

// Values is the update of an existing schedule.
func (i a14BackupInput) Values() db.Values {
	values := db.Values{
		"frequency":                     i.Frequency,
		"enabled":                       i.Enabled,
		"save_s3":                       i.SaveS3,
		"disable_local_backup":          i.DisableLocalBackup,
		"stop_during_backup":            i.StopDuringBackup,
		"s3_storage_id":                 i.S3StorageID,
		"retention_amount_locally":      i.RetentionAmountLocally,
		"retention_days_locally":        i.RetentionDaysLocally,
		"retention_max_storage_locally": i.RetentionMaxStorageLocally,
		"retention_amount_s3":           i.RetentionAmountS3,
		"retention_days_s3":             i.RetentionDaysS3,
		"retention_max_storage_s3":      i.RetentionMaxStorageS3,
	}
	if i.Timeout != nil {
		values["timeout"] = *i.Timeout
	}
	if i.MissingBackupNotificationDays != nil {
		values["missing_backup_notification_days"] = *i.MissingBackupNotificationDays
	}

	return values
}

// a14PersistBackup creates or replaces the schedule of a storage.
func a14PersistBackup(r *web.Request, res *a14Resource, storage *a14Storage, teamID int64, storages []models.S3Storage, saveToS3 bool, body map[string]any) *web.Response {
	input, err := a14BackupInputFrom(body, storages, saveToS3)
	if err != nil {
		return a14ValidationFailed(map[string][]string{
			"retention_max_storage_locally": {a14ValidationMessage("retention_max_storage_locally", "numeric")},
		})
	}

	existing, err := model.Query[models.ScheduledVolumeBackup]().
		WhereEq("backupable_type", storage.morph).
		WhereEq("backupable_id", storage.id).
		OrderBy("id").
		First(r)
	hasExisting := err == nil
	if err != nil && !db.IsNotFound(err) {
		return web.Fail(fmt.Errorf("load the backup schedule of storage %s: %w", storage.uuid, err))
	}

	ids := make([]int64, 0, len(storages))
	for index := range storages {
		ids = append(ids, storages[index].ID)
	}
	newIDs := ids
	if hasExisting {
		newIDs, err = existing.NewS3StorageIDs(r.Context(), ids)
		if err != nil {
			return web.Fail(err)
		}
	}
	if len(newIDs) > 0 {
		allowed, err := a14AllowsTeamWideWrite(r, teamID)
		if err != nil {
			return web.Fail(err)
		}
		if !allowed {
			return a14Message(http.StatusForbidden, "You need write access on the whole team to use team credentials, such as private keys, git sources, and S3 storages.")
		}
	}

	var backup models.ScheduledVolumeBackup
	created := false
	if hasExisting {
		if err := model.Update(r, &existing, input.Values()); err != nil {
			return web.Fail(fmt.Errorf("store the backup schedule of storage %s: %w", storage.uuid, err))
		}
		backup = existing
	} else {
		backup = models.ScheduledVolumeBackup{
			BackupableType:                storage.morph,
			BackupableID:                  storage.id,
			TeamID:                        teamID,
			S3StorageID:                   input.S3StorageID,
			Frequency:                     input.Frequency,
			Enabled:                       input.Enabled,
			SaveS3:                        input.SaveS3,
			DisableLocalBackup:            input.DisableLocalBackup,
			StopDuringBackup:              input.StopDuringBackup,
			RetentionAmountLocally:        input.RetentionAmountLocally,
			RetentionDaysLocally:          input.RetentionDaysLocally,
			RetentionMaxStorageLocally:    input.RetentionMaxStorageLocally,
			RetentionAmountS3:             input.RetentionAmountS3,
			RetentionDaysS3:               input.RetentionDaysS3,
			RetentionMaxStorageS3:         input.RetentionMaxStorageS3,
			MissingBackupNotificationDays: a14Int32Or(input.MissingBackupNotificationDays, 0),
		}
		if input.Timeout != nil {
			backup.Timeout = *input.Timeout
		}
		if err := model.Create(r, &backup); err != nil {
			return web.Fail(fmt.Errorf("create the backup schedule of storage %s: %w", storage.uuid, err))
		}
		// A zero value of a column with a database default is left out of the
		// insert, so read the row back and write every submitted value.
		if err := model.Refresh(r, &backup); err != nil {
			return web.Fail(fmt.Errorf("reload the backup schedule of storage %s: %w", storage.uuid, err))
		}
		if err := model.Update(r, &backup, input.Values()); err != nil {
			return web.Fail(fmt.Errorf("store the backup schedule of storage %s: %w", storage.uuid, err))
		}
		created = true
	}

	if err := backup.SyncS3Storages(r.Context(), ids); err != nil {
		return web.Fail(err)
	}

	a14Audit(r, "api.volume_backup.schedule_set", map[string]any{
		"team_id":       teamID,
		"resource_type": res.resource.Type(),
		"resource_uuid": res.resource.ResourceUUID(),
		"storage_uuid":  storage.uuid,
		"backup_uuid":   backup.UUID,
	})

	timeout := any(backup.Timeout)
	if created && input.Timeout == nil {
		// PHP has not read the database default of a row it just inserted.
		timeout = nil
	}

	uuids := make([]string, 0, len(storages))
	for index := range storages {
		uuids = append(uuids, storages[index].UUID)
	}
	var s3StorageUUID any
	if len(storages) > 0 {
		s3StorageUUID = storages[0].UUID
	}

	return web.JSON(map[string]any{
		"uuid":                             backup.UUID,
		"message":                          a14BackupMessage(created),
		"storage_uuid":                     storage.uuid,
		"storage_type":                     storage.Type(),
		"frequency":                        backup.Frequency,
		"enabled":                          backup.Enabled,
		"save_s3":                          backup.SaveS3,
		"disable_local_backup":             backup.DisableLocalBackup,
		"stop_during_backup":               backup.StopDuringBackup,
		"s3_storage_uuid":                  s3StorageUUID,
		"s3_storage_uuids":                 uuids,
		"retention_amount_locally":         backup.RetentionAmountLocally,
		"retention_days_locally":           backup.RetentionDaysLocally,
		"retention_max_storage_locally":    backup.RetentionMaxStorageLocally.Float64(),
		"retention_amount_s3":              backup.RetentionAmountS3,
		"retention_days_s3":                backup.RetentionDaysS3,
		"retention_max_storage_s3":         backup.RetentionMaxStorageS3.Float64(),
		"timeout":                          timeout,
		"missing_backup_notification_days": backup.MissingBackupNotificationDays,
	}).WithStatus(a14BackupStatus(created))
}

func a14BackupMessage(created bool) string {
	if created {
		return "Storage backup schedule created."
	}

	return "Storage backup schedule updated."
}

func a14BackupStatus(created bool) int {
	if created {
		return http.StatusCreated
	}

	return http.StatusOK
}

// a14DeleteBackup removes the schedule and its archives, as
// DeleteScheduledVolumeBackup does.
func a14DeleteBackup(r *web.Request, backup *models.ScheduledVolumeBackup) *web.Response {
	pending, err := model.Query[models.ScheduledVolumeBackupExecution]().
		WhereEq("scheduled_volume_backup_id", backup.ID).
		WhereGroup(func(group *model.Builder[models.ScheduledVolumeBackupExecution]) *model.Builder[models.ScheduledVolumeBackupExecution] {
			return group.WhereEq("status", "running").
				OrWhereEq("stop_recovery_pending", true).
				OrWhereEq("s3_cleanup_pending", true)
		}).
		Exists(r)
	if err != nil {
		return web.Fail(fmt.Errorf("check the running executions of volume backup %s: %w", backup.UUID, err))
	}
	if pending {
		return a14Message(http.StatusConflict, "Wait for the running storage backup and recovery operations to finish before deleting this schedule.")
	}

	local, err := model.Query[models.ScheduledVolumeBackupExecution]().
		WhereEq("scheduled_volume_backup_id", backup.ID).
		WhereEq("local_storage_deleted", false).
		Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("list the local archives of volume backup %s: %w", backup.UUID, err))
	}
	filenames := make([]string, 0, len(local))
	for _, execution := range local {
		if execution.Filename != nil && *execution.Filename != "" {
			filenames = append(filenames, *execution.Filename)
		}
	}
	if len(filenames) > 0 {
		if failure := a14DeleteLocalArchives(r, backup, filenames); failure != nil {
			return failure
		}
	}

	liveCopies, err := model.Query[models.VolumeBackupS3Replica]().
		WhereEq("s3_uploaded", true).
		WhereEq("s3_storage_deleted", false).
		WhereHas("execution", func(related *model.Builder[models.ScheduledVolumeBackupExecution]) *model.Builder[models.ScheduledVolumeBackupExecution] {
			return related.WhereEq("scheduled_volume_backup_id", backup.ID)
		}).
		Exists(r)
	if err != nil {
		return web.Fail(fmt.Errorf("check the S3 copies of volume backup %s: %w", backup.UUID, err))
	}
	if liveCopies {
		return a14Message(http.StatusConflict, "The S3 copies of this storage backup must be removed before the schedule can be deleted: the S3 archive cleanup of a storage backup is not available yet.")
	}

	if err := model.Delete(r, backup); err != nil {
		return web.Fail(fmt.Errorf("delete volume backup %s: %w", backup.UUID, err))
	}

	return nil
}

// a14DeleteLocalArchives removes the archives of a schedule from its server.
func a14DeleteLocalArchives(r *web.Request, backup *models.ScheduledVolumeBackup, filenames []string) *web.Response {
	server, err := a14BackupServer(r.Context(), backup)
	if err != nil {
		return web.Fail(err)
	}
	if server == nil {
		return a14Message(http.StatusConflict, "The server is unavailable, so local backup archives cannot be deleted.")
	}
	target, err := containerfiles.TargetForServer(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	executor := a14SSHExecutor{
		runner:  ssh.NewRunner(ssh.DefaultOptions()),
		target:  target,
		timeout: time.Duration(backup.Timeout) * time.Second,
	}
	if err := volumeops.DeleteLocalBackups(r.Context(), executor, filenames); err != nil {
		return web.Fail(fmt.Errorf("delete the local archives of volume backup %s: %w", backup.UUID, err))
	}

	return nil
}

// a14BackupServer resolves the server that holds the archives of a schedule.
func a14BackupServer(ctx context.Context, backup *models.ScheduledVolumeBackup) (*models.Server, error) {
	var resourceType *string
	var resourceID *int64
	switch backup.BackupableType {
	case a14PersistentVolumeMorph:
		volume, err := model.Find[models.LocalPersistentVolume](ctx, backup.BackupableID)
		if err != nil {
			return nil, fmt.Errorf("load the volume %d of volume backup %s: %w", backup.BackupableID, backup.UUID, err)
		}
		resourceType, resourceID = volume.ResourceType, volume.ResourceID
	case a14FileVolumeMorph:
		file, err := model.Find[models.LocalFileVolume](ctx, backup.BackupableID)
		if err != nil {
			return nil, fmt.Errorf("load the directory %d of volume backup %s: %w", backup.BackupableID, backup.UUID, err)
		}
		resourceType, resourceID = file.ResourceType, file.ResourceID
	default:
		return nil, nil
	}
	if resourceType == nil || resourceID == nil {
		return nil, nil
	}

	switch *resourceType {
	case models.ServiceApplicationMorphName:
		application, err := model.Find[models.ServiceApplication](ctx, *resourceID)
		if err != nil {
			return nil, fmt.Errorf("load the service container %d: %w", *resourceID, err)
		}

		return a14ServiceServer(ctx, application.ServiceID)
	case models.ServiceDatabaseMorphName:
		database, err := model.Find[models.ServiceDatabase](ctx, *resourceID)
		if err != nil {
			return nil, fmt.Errorf("load the service database %d: %w", *resourceID, err)
		}

		return a14ServiceServer(ctx, database.ServiceID)
	}

	destinationID, destinationType := a14ResourceDestination(ctx, *resourceType, *resourceID)
	if destinationID == nil || destinationType == nil {
		return nil, nil
	}
	switch *destinationType {
	case a14StandaloneDockerMorph:
		destination, err := model.Find[models.StandaloneDocker](ctx, *destinationID)
		if err != nil {
			return nil, fmt.Errorf("load destination %d: %w", *destinationID, err)
		}

		return a14ServerByID(ctx, destination.ServerID)
	case a14SwarmDockerMorph:
		destination, err := model.Find[models.SwarmDocker](ctx, *destinationID)
		if err != nil {
			return nil, fmt.Errorf("load swarm destination %d: %w", *destinationID, err)
		}

		return a14ServerByID(ctx, destination.ServerID)
	}

	return nil, nil
}

// a14ServiceServer resolves the server of a service.
func a14ServiceServer(ctx context.Context, serviceID int64) (*models.Server, error) {
	service, err := model.Find[models.Service](ctx, serviceID)
	if err != nil {
		return nil, fmt.Errorf("load service %d: %w", serviceID, err)
	}
	if service.ServerID == nil {
		return nil, nil
	}

	return a14ServerByID(ctx, *service.ServerID)
}

// a14ResourceDestination reads the destination columns of a standalone database.
func a14ResourceDestination(ctx context.Context, morph string, id int64) (*int64, *string) {
	switch morph {
	case a14ApplicationMorph:
		application, err := model.Find[models.Application](ctx, id)
		if err != nil {
			return nil, nil
		}

		return application.DestinationID, application.DestinationType
	case a14ServiceMorph:
		service, err := model.Find[models.Service](ctx, id)
		if err != nil {
			return nil, nil
		}

		return service.DestinationID, service.DestinationType
	}

	table := map[string]string{
		`App\Models\StandalonePostgresql`: "standalone_postgresqls",
		`App\Models\StandaloneMysql`:      "standalone_mysqls",
		`App\Models\StandaloneMariadb`:    "standalone_mariadbs",
		`App\Models\StandaloneMongodb`:    "standalone_mongodbs",
		`App\Models\StandaloneRedis`:      "standalone_redis",
		`App\Models\StandaloneKeydb`:      "standalone_keydbs",
		`App\Models\StandaloneDragonfly`:  "standalone_dragonflies",
		`App\Models\StandaloneClickhouse`: "standalone_clickhouses",
		`App\Models\StandaloneSqlite`:     "standalone_sqlites",
	}[morph]
	if table == "" {
		return nil, nil
	}
	row, err := db.Table(table).WhereEq("id", id).First[a14DestinationRow](ctx)
	if err != nil {
		return nil, nil
	}

	return row.DestinationID, row.DestinationType
}

// a14DestinationRow is the two destination columns of a resource.
type a14DestinationRow struct {
	DestinationID   *int64  `db:"destination_id"`
	DestinationType *string `db:"destination_type"`
}

func a14ServerByID(ctx context.Context, id int64) (*models.Server, error) {
	server, err := model.Find[models.Server](ctx, id)
	if err != nil {
		return nil, fmt.Errorf("load server %d: %w", id, err)
	}

	return &server, nil
}

// a14SSHExecutor runs the command batches of the volume engine over SSH.
type a14SSHExecutor struct {
	runner  *ssh.Runner
	target  ssh.Target
	timeout time.Duration
}

func (e a14SSHExecutor) Run(ctx context.Context, lines []string) (string, error) {
	result, err := e.runner.Run(ctx, e.target, lines, ssh.RunOptions{Timeout: e.timeout, DisableMultiplexing: true})

	return a14SSHResult(result, err)
}

func (e a14SSHExecutor) RunInput(ctx context.Context, command, input string) (string, error) {
	result, err := e.runner.RunCommand(ctx, e.target, command, input, ssh.RunOptions{Timeout: e.timeout, DisableMultiplexing: true})

	return a14SSHResult(result, err)
}

func a14SSHResult(result ssh.Result, err error) (string, error) {
	if err != nil {
		if result.ExitCode != 0 {
			return result.Stdout, &ssh.CommandError{ExitCode: result.ExitCode, Stderr: result.Stderr}
		}

		return result.Stdout, err
	}

	return result.Stdout, nil
}

// a14BooleanDefault reads a boolean with the default of a missing field.
func a14BooleanDefault(body map[string]any, field string, fallback bool) bool {
	value, present := body[field]
	if !present || value == nil {
		return fallback
	}

	return a14Boolean(value)
}

func a14IntegerDefault(body map[string]any, field string, fallback int64) int64 {
	value, present := body[field]
	if !present || value == nil {
		return fallback
	}

	return a14Integer(value)
}

// a14DecimalDefault reads a numeric field as a decimal, 0 when absent.
func a14DecimalDefault(body map[string]any, field string) (numeric.Decimal, error) {
	value, present := body[field]
	if !present || value == nil {
		return numeric.FromInt(0), nil
	}

	return numeric.Parse(strconv.FormatFloat(a14Float(value), 'f', -1, 64))
}

func a14Int32Or(value *int32, fallback int32) int32 {
	if value == nil {
		return fallback
	}

	return *value
}

// a14UniqueStrings keeps the first occurrence of each value.
func a14UniqueStrings(values []string) []string {
	seen := map[string]bool{}
	result := make([]string, 0, len(values))
	for _, value := range values {
		if seen[value] {
			continue
		}
		seen[value] = true
		result = append(result, value)
	}

	return result
}

// a14PrimaryFirst puts the primary storage first, keeping the order of the
// others, as sortBy of the controller does.
func a14PrimaryFirst(storages []models.S3Storage, primary string) []models.S3Storage {
	result := make([]models.S3Storage, 0, len(storages))
	rest := make([]models.S3Storage, 0, len(storages))
	for _, storage := range storages {
		if storage.UUID == primary {
			result = append(result, storage)

			continue
		}
		rest = append(rest, storage)
	}

	return append(result, rest...)
}

func a14ContainsString(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}

	return false
}
