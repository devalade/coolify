package databases

// U-07: the actions of the backup schedules. They create, update, enable,
// disable, run, and delete a schedule, as the Livewire backup editor and its
// buttons do.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/filedownload"
	"app/jobs"
	"app/models"
	"app/policies"
)

// u07ScheduleForm is the form of the schedule editor.
type u07ScheduleForm struct {
	Backup             string  `json:"backup"`
	Frequency          string  `json:"frequency"`
	Enabled            *string `json:"enabled"`
	DumpAll            *string `json:"dump_all"`
	DatabasesToBackup  *string `json:"databases_to_backup"`
	Timeout            string  `json:"timeout"`
	MissingDays        string  `json:"missing_backup_notification_days"`
	AmountLocal        string  `json:"database_backup_retention_amount_locally"`
	DaysLocal          string  `json:"database_backup_retention_days_locally"`
	MaxLocal           string  `json:"database_backup_retention_max_storage_locally"`
	AmountS3           string  `json:"database_backup_retention_amount_s3"`
	DaysS3             string  `json:"database_backup_retention_days_s3"`
	MaxS3              string  `json:"database_backup_retention_max_storage_s3"`
	SaveS3             *string `json:"save_s3"`
	DisableLocalBackup *string `json:"disable_local_backup"`
	S3StorageIDs       string  `json:"s3_storage_ids_csv"`
}

// U07ScheduleCreate answers POST .../backups: add a schedule.
func U07ScheduleCreate(r *web.Request) *web.Response {
	database, failure := u07FindForManage(r)
	if failure != nil {
		return failure
	}
	form, err := r.Bind[u07ScheduleForm]()
	if err != nil {
		return web.Fail(err)
	}

	if !u07BackupAvailable(database) {
		u06FlashToast(r, "error", "Scheduled backups are not supported for this database type.")

		return web.Redirect(u07BackupsHref(r))
	}
	frequency := strings.TrimSpace(form.Frequency)
	if frequency == "" {
		return u07Invalid(map[string]any{"frequency": []string{"The Frequency field is required."}})
	}
	if !a11ValidCron(frequency) {
		return u07Invalid(map[string]any{"frequency": []string{"Invalid Cron / Human expression."}})
	}

	teamID := u07TeamIDOf(r.Context(), database)
	defaults := a11DefaultDatabasesToBackup(a10Row{Model: database.Model})
	backup := &models.ScheduledDatabaseBackup{
		TeamID:             teamID,
		DatabaseType:       u06MorphOf(database.Type),
		DatabaseID:         database.ID,
		Frequency:          frequency,
		Enabled:            true,
		SaveS3:             false,
		DatabasesToBackup:  defaults,
		Timeout:            3600,
		DisableLocalBackup: false,
	}
	if err := model.Create(r.Context(), backup); err != nil {
		return web.Fail(fmt.Errorf("create a backup schedule of database %s: %w", database.UUID, err))
	}
	// save_s3 has a database default of true, so the false of a new schedule is
	// left out of the insert. Write it after the insert.
	if _, err := db.Table("scheduled_database_backups").WhereEq("id", backup.ID).Update(r.Context(), db.Values{"save_s3": false}); err != nil {
		return web.Fail(fmt.Errorf("store save_s3 of backup %s: %w", backup.UUID, err))
	}
	backup.SaveS3 = false

	audit.LogRequest(r, "ui.database.backup_schedule_created", map[string]any{
		"team_id":       teamID,
		"database_uuid": database.UUID,
		"database_name": database.Name,
		"backup_uuid":   backup.UUID,
		"frequency":     backup.Frequency,
		"save_s3":       backup.SaveS3,
	}, "info")
	u06FlashToast(r, "success", "Scheduled backup created.")

	return web.Redirect(u07BackupsHref(r) + "?schedule=" + backup.UUID)
}

// U07ScheduleUpdate answers POST .../backups/update: save the schedule editor.
func U07ScheduleUpdate(r *web.Request) *web.Response {
	database, failure := u07FindForManage(r)
	if failure != nil {
		return failure
	}
	form, err := r.Bind[u07ScheduleForm]()
	if err != nil {
		return web.Fail(err)
	}
	schedule, failure := u07ScheduleOf(r, database, form.Backup)
	if failure != nil {
		return failure
	}

	input, failure := u07ScheduleInput(r, database, &form)
	if failure != nil {
		return failure
	}

	if !u07BackupAvailable(database) {
		u06FlashToast(r, "error", "Scheduled backups are not supported for this database type.")

		return web.Redirect(u07BackupsHref(r))
	}
	frequency := strings.TrimSpace(form.Frequency)
	if frequency == "" {
		return u07Invalid(map[string]any{"frequency": []string{"The Frequency field is required."}})
	}
	if !a11ValidCron(frequency) {
		return u07Invalid(map[string]any{"frequency": []string{"Invalid Cron / Human expression."}})
	}
	if errors := a11BackupCommonErrors(r.Context(), input); len(errors) > 0 {
		return u07Invalid(errors)
	}

	storages, failure := u07RequestedStorages(r, database, &form, input)
	if failure != nil {
		return failure
	}
	saveS3 := u07Bool(form.SaveS3)
	if saveS3 && len(storages) == 0 {
		return u07Invalid(map[string]any{"s3_storage_ids": []string{"Select at least one usable S3 storage."}})
	}
	if u07Bool(form.DisableLocalBackup) && !saveS3 {
		input["disable_local_backup"] = "0"
	}
	if saveS3 && !u07TeamWideWrite(r.Context(), database) {
		previous, err := schedule.SelectedS3Storages(r.Context())
		if err != nil {
			return web.Fail(err)
		}
		previousIDs := map[int64]bool{}
		for _, storage := range previous {
			previousIDs[storage.ID] = true
		}
		for _, storage := range storages {
			if !previousIDs[storage.ID] {
				return web.Fail(authFailure("You need write access on the whole team to add an S3 storage to this backup."))
			}
		}
	}

	values := a11BackupValues(input)
	if len(values) > 0 {
		if err := model.Update(r.Context(), schedule, values); err != nil {
			return web.Fail(fmt.Errorf("save backup schedule %s: %w", schedule.UUID, err))
		}
	}
	ids := make([]int64, 0, len(storages))
	for _, storage := range storages {
		ids = append(ids, storage.ID)
	}
	if err := schedule.SyncS3Storages(r.Context(), ids); err != nil {
		return web.Fail(err)
	}

	audit.LogRequest(r, "ui.database.backup_schedule_updated", map[string]any{
		"team_id":        u07TeamIDOf(r.Context(), database),
		"database_uuid":  database.UUID,
		"database_name":  database.Name,
		"backup_uuid":    schedule.UUID,
		"changed_fields": u07ChangedFields(schedule, values),
	}, "info")
	u06FlashToast(r, "success", "Backup updated successfully.")

	return web.Redirect(u07BackupsHref(r) + "?schedule=" + schedule.UUID)
}

// U07ScheduleToggle answers POST .../backups/toggle.
func U07ScheduleToggle(r *web.Request) *web.Response {
	database, failure := u07FindForManage(r)
	if failure != nil {
		return failure
	}
	var form struct {
		Backup string `json:"backup"`
	}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	schedule, failure := u07ScheduleOf(r, database, form.Backup)
	if failure != nil {
		return failure
	}
	enabled := !schedule.Enabled
	if err := model.Update(r.Context(), schedule, db.Values{"enabled": enabled}); err != nil {
		return web.Fail(fmt.Errorf("toggle backup schedule %s: %w", schedule.UUID, err))
	}
	audit.LogRequest(r, "ui.database.backup_schedule_updated", map[string]any{
		"team_id":        u07TeamIDOf(r.Context(), database),
		"database_uuid":  database.UUID,
		"database_name":  database.Name,
		"backup_uuid":    schedule.UUID,
		"changed_fields": []string{"enabled"},
	}, "info")
	if enabled {
		u06FlashToast(r, "success", "Backup enabled.")
	} else {
		u06FlashToast(r, "success", "Backup disabled.")
	}

	return web.Redirect(u07BackupsHref(r))
}

// U07ScheduleRun answers POST .../backups/run: queue one run now.
func U07ScheduleRun(r *web.Request) *web.Response {
	database, failure := u07FindForManage(r)
	if failure != nil {
		return failure
	}
	var form struct {
		Backup string `json:"backup"`
	}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	schedule, failure := u07ScheduleOf(r, database, form.Backup)
	if failure != nil {
		return failure
	}
	if database.ID != 0 && !strings.HasPrefix(database.Status, "running") {
		u06FlashToast(r, "error", "The database must be running to start a backup.")

		return web.Redirect(u07BackupsHref(r))
	}
	if _, err := queue.Dispatch(r, jobs.NewDatabaseBackup(schedule, "")); err != nil {
		return web.Fail(fmt.Errorf("queue database backup %s: %w", schedule.UUID, err))
	}
	audit.LogRequest(r, "ui.database.backup_started", map[string]any{
		"team_id":       u07TeamIDOf(r.Context(), database),
		"database_uuid": database.UUID,
		"database_name": database.Name,
		"backup_uuid":   schedule.UUID,
	}, "info")
	u06FlashToast(r, "success", "Backup queued. It will be available in a few minutes.")

	return web.Redirect(u07BackupsHref(r))
}

// u07DeleteForm is the danger form of a schedule.
type u07DeleteForm struct {
	Backup      string  `json:"backup"`
	Password    string  `json:"password"`
	DeleteLocal *string `json:"delete_associated_backups_locally"`
	DeleteS3    *string `json:"delete_associated_backups_s3"`
}

// U07ScheduleDelete answers POST .../backups/delete.
func U07ScheduleDelete(r *web.Request) *web.Response {
	database, failure := u07FindForManage(r)
	if failure != nil {
		return failure
	}
	form, err := r.Bind[u07DeleteForm]()
	if err != nil {
		return web.Fail(err)
	}
	if err := auth.Authorize(r.Context(), policies.DeleteDatabase(database.resource())); err != nil {
		return web.Fail(err)
	}
	if !u07PasswordConfirmed(r, form.Password) {
		return u07Invalid(map[string]any{"password": []string{"The provided password is incorrect."}})
	}
	schedule, failure := u07ScheduleOf(r, database, form.Backup)
	if failure != nil {
		return failure
	}

	deleteLocal := u07Bool(form.DeleteLocal)
	deleteS3 := u07Bool(form.DeleteS3)
	if err := u07DeleteSchedule(r, database, schedule, deleteLocal, deleteS3); err != nil {
		var refusal u07CopyDeleteError
		if errors.As(err, &refusal) {
			u06FlashToast(r, "error", "Failed to delete backup: "+refusal.Error())

			return web.Redirect(u07BackupsHref(r))
		}

		return web.Fail(err)
	}
	audit.LogRequest(r, "ui.database.backup_schedule_deleted", map[string]any{
		"team_id":       u07TeamIDOf(r.Context(), database),
		"database_uuid": database.UUID,
		"database_name": database.Name,
		"backup_uuid":   schedule.UUID,
	}, "info")
	u06FlashToast(r, "success", "Scheduled backup deleted.")

	return web.Redirect(u07BackupsHref(r))
}

// u07FindForManage loads the database of the route and checks the backup
// permission that every schedule action needs.
func u07FindForManage(r *web.Request) (*u06Database, *web.Response) {
	database, failure := u06Find(r)
	if failure != nil {
		return nil, failure
	}
	if err := auth.Authorize(r.Context(), policies.ManageDatabaseBackups(database.resource())); err != nil {
		return nil, web.Fail(err)
	}

	return database, nil
}

// u07ScheduleInput converts the editor form to the request map that the shared
// backup validators and value helpers read.
func u07ScheduleInput(r *web.Request, database *u06Database, form *u07ScheduleForm) (map[string]any, *web.Response) {
	input := map[string]any{
		"frequency":                        strings.TrimSpace(form.Frequency),
		"enabled":                          u07BoolText(form.Enabled),
		"save_s3":                          u07BoolText(form.SaveS3),
		"disable_local_backup":             u07BoolText(form.DisableLocalBackup),
		"dump_all":                         u07BoolText(form.DumpAll),
		"timeout":                          strings.TrimSpace(form.Timeout),
		"missing_backup_notification_days": strings.TrimSpace(form.MissingDays),
	}
	for field, value := range map[string]string{
		"database_backup_retention_amount_locally":      form.AmountLocal,
		"database_backup_retention_days_locally":        form.DaysLocal,
		"database_backup_retention_max_storage_locally": form.MaxLocal,
		"database_backup_retention_amount_s3":           form.AmountS3,
		"database_backup_retention_days_s3":             form.DaysS3,
		"database_backup_retention_max_storage_s3":      form.MaxS3,
	} {
		if strings.TrimSpace(value) != "" {
			input[field] = strings.TrimSpace(value)
		}
	}
	if form.DatabasesToBackup != nil {
		value := strings.TrimSpace(*form.DatabasesToBackup)
		if value == "" {
			input["databases_to_backup"] = nil
		} else {
			if message := a11DatabasesBackupInputError(value); message != "" {
				return nil, u07Invalid(map[string]any{"databases_to_backup": []string{message}})
			}
			input["databases_to_backup"] = value
		}
	}

	uuids, failure := u07StorageUUIDs(r, database, form)
	if failure != nil {
		return nil, failure
	}
	if len(uuids) > 0 {
		items := make([]any, 0, len(uuids))
		for _, uuid := range uuids {
			items = append(items, uuid)
		}
		input["s3_storage_uuids"] = items
	}

	return input, nil
}

// u07StorageUUIDs resolves the selected storage ids to uuids of the team.
func u07StorageUUIDs(r *web.Request, database *u06Database, form *u07ScheduleForm) ([]string, *web.Response) {
	selected := u07StringList(form.S3StorageIDs)
	if len(selected) == 0 {
		return []string{}, nil
	}
	storages, err := model.Query[models.S3Storage]().
		WhereEq("team_id", u07TeamIDOf(r.Context(), database)).
		OrderBy("name").
		Get(r)
	if err != nil {
		return nil, web.Fail(fmt.Errorf("list the S3 storages of database %s: %w", database.UUID, err))
	}
	byID := map[int64]models.S3Storage{}
	for _, storage := range storages {
		byID[storage.ID] = storage
	}
	uuids := []string{}
	seen := map[int64]bool{}
	for _, raw := range selected {
		id, ok := u07ParseID(raw)
		if !ok {
			return nil, u07Invalid(map[string]any{"s3_storage_ids": []string{"The selected S3 storage is invalid for this team."}})
		}
		storage, found := byID[id]
		if !found {
			return nil, u07Invalid(map[string]any{"s3_storage_ids": []string{"The selected S3 storage is invalid for this team."}})
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		uuids = append(uuids, storage.UUID)
	}

	return uuids, nil
}

// u07RequestedStorages returns the usable storages the form selected, plus the
// current destinations that are no longer usable.
func u07RequestedStorages(r *web.Request, database *u06Database, form *u07ScheduleForm, input map[string]any) ([]models.S3Storage, *web.Response) {
	storages, failure := a11RequestedS3Storages(r, input, u07TeamIDOf(r.Context(), database))
	if failure != nil {
		return nil, failure
	}
	for _, storage := range storages {
		if !storage.IsUsable && !u07UsedStorage(r.Context(), database, storage.ID) {
			return nil, u07Invalid(map[string]any{"s3_storage_ids": []string{"The selected S3 storage is not usable."}})
		}
	}

	return storages, nil
}

// u07DeleteSchedule deletes a schedule, its history, and the backup files the
// user selected.
func u07DeleteSchedule(r *web.Request, database *u06Database, schedule *models.ScheduledDatabaseBackup, deleteLocal, deleteS3 bool) error {
	executions, err := model.Query[models.ScheduledDatabaseBackupExecution]().
		WhereEq("scheduled_database_backup_id", schedule.ID).
		With("s3_replicas.s3").
		Get(r)
	if err != nil {
		return fmt.Errorf("load the executions of backup %s: %w", schedule.UUID, err)
	}
	filenames := []string{}
	for index := range executions {
		execution := &executions[index]
		if deleteLocal && !execution.LocalStorageDeleted && execution.Filename != nil && *execution.Filename != "" {
			filenames = append(filenames, *execution.Filename)
		}
	}
	if len(filenames) > 0 {
		if err := u07DeleteLocalFiles(r, database, filenames); err != nil {
			return err
		}
	}
	if deleteS3 {
		for index := range executions {
			if err := u07DeleteExecutionS3(r, &executions[index]); err != nil {
				return err
			}
		}
	}
	for index := range executions {
		if _, err := db.Table("database_backup_s3_replicas").
			Where("execution_id", "=", executions[index].ID).
			Delete(r); err != nil {
			return fmt.Errorf("delete the S3 copies of execution %d: %w", executions[index].ID, err)
		}
		if err := model.Delete(r.Context(), &executions[index]); err != nil {
			return fmt.Errorf("delete backup execution %d: %w", executions[index].ID, err)
		}
	}
	if _, err := db.Table("scheduled_database_backup_s3_storage").
		Where("scheduled_database_backup_id", "=", schedule.ID).
		Delete(r); err != nil {
		return fmt.Errorf("detach the storages of backup %s: %w", schedule.UUID, err)
	}
	if err := model.Delete(r.Context(), schedule); err != nil {
		return fmt.Errorf("delete backup %s: %w", schedule.UUID, err)
	}

	return nil
}

// u07DeleteLocalFiles removes backup files from the database server.
func u07DeleteLocalFiles(r *web.Request, database *u06Database, filenames []string) error {
	server, err := u06Server(r.Context(), database)
	if err != nil {
		return err
	}
	if server == nil {
		return fmt.Errorf("the backup server is unavailable")
	}
	remote, err := U07RemoteFor(r.Context(), server)
	if err != nil {
		return fmt.Errorf("connect to the backup server: %w", err)
	}
	quoted := make([]string, 0, len(filenames))
	for _, filename := range filenames {
		quoted = append(quoted, u07ShellArgument(filename))
	}
	if _, err := remote.RunLines(r, []string{"rm -f " + strings.Join(quoted, " ")}, u07RemoteOptions()); err != nil {
		return fmt.Errorf("delete the backup files: %w", err)
	}

	return nil
}

// u07CopyDeleteError is a backup copy that a storage did not delete. The
// schedule or execution stays, so a later delete tries again.
type u07CopyDeleteError struct{ message string }

func (e u07CopyDeleteError) Error() string { return e.message }

// u07DeleteExecutionS3 deletes the copies of one execution from every
// destination that still has one: S3 by request, SFTP, FTPS and WebDAV through
// their protocol, as deleteS3Copies() does. The first failure stops the
// delete, and the summary is refreshed either way.
func u07DeleteExecutionS3(r *web.Request, execution *models.ScheduledDatabaseBackupExecution) error {
	defer func() {
		if err := execution.RefreshS3Summary(r.Context()); err != nil {
			slog.WarnContext(r.Context(), "refresh the S3 summary of a backup failed", "execution", execution.UUID, "error", err)
		}
	}()
	for index := range execution.S3Replicas {
		replica := &execution.S3Replicas[index]
		if replica.S3Uploaded == nil || !*replica.S3Uploaded || replica.S3StorageDeleted {
			continue
		}
		if replica.S3 == nil {
			return u07CopyDeleteError{"The S3 storage used by an existing backup is unavailable."}
		}
		if execution.Filename != nil && *execution.Filename != "" {
			if err := u07DeleteCopy(r.Context(), replica.S3, *execution.Filename); err != nil {
				slog.WarnContext(r.Context(), "delete a stored backup failed", "execution", execution.UUID, "storage", replica.S3.Name, "error", err)

				return u07CopyDeleteError{"One or more backup files could not be deleted from the " + replica.S3.Name + " storage."}
			}
		}
		if err := model.Update(r.Context(), replica, db.Values{"s3_storage_deleted": true}); err != nil {
			return fmt.Errorf("mark a backup copy of execution %s deleted: %w", execution.UUID, err)
		}
	}

	return nil
}

// u07DeleteCopy removes one backup file from its storage.
func u07DeleteCopy(ctx context.Context, storage *models.S3Storage, filename string) error {
	if storage.IsS3() {
		return filedownload.Delete(ctx, http.DefaultClient, storage, strings.TrimLeft(filename, "/"))
	}

	return filedownload.U07bDeleteBackup(ctx, storage, filename)
}

// u07ChangedFields lists the columns that the save changed.
func u07ChangedFields(schedule *models.ScheduledDatabaseBackup, values db.Values) []string {
	fields := make([]string, 0, len(values))
	for key := range values {
		fields = append(fields, key)
	}
	sort.Strings(fields)

	return fields
}

// u07TeamWideWrite reports whether the user may write on the whole team, which
// adding a new S3 destination needs.
func u07TeamWideWrite(ctx context.Context, database *u06Database) bool {
	user := models.CurrentUser(ctx)
	if user == nil {
		return false
	}
	allowed, err := policies.NewResolver(ctx).AllowsTeamWide(ctx, user, policies.LevelWrite, u07TeamIDOf(ctx, database))

	return err == nil && allowed
}

// u07Bool reads a checkbox value.
func u07Bool(value *string) bool {
	if value == nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(*value)) {
	case "1", "true", "on", "yes":
		return true
	}

	return false
}

// u07BoolText is the text that a11BoolValue reads.
func u07BoolText(value *string) string {
	if u07Bool(value) {
		return "1"
	}

	return "0"
}

// u07StringList reads a repeated form value, a single value, or an array.
func u07StringList(value any) []string {
	switch typed := value.(type) {
	case nil:
		return nil
	case string:
		if strings.TrimSpace(typed) == "" {
			return nil
		}
		parts := strings.Split(typed, ",")
		items := make([]string, 0, len(parts))
		for _, part := range parts {
			if trimmed := strings.TrimSpace(part); trimmed != "" {
				items = append(items, trimmed)
			}
		}

		return items
	case []string:
		return typed
	case []any:
		items := make([]string, 0, len(typed))
		for _, item := range typed {
			if text, ok := item.(string); ok && text != "" {
				items = append(items, text)
			}
		}

		return items
	}

	return nil
}

// u07ParseID reads a numeric form value.
func u07ParseID(value string) (int64, bool) {
	var id int64
	for _, char := range strings.TrimSpace(value) {
		if char < '0' || char > '9' {
			return 0, false
		}
		id = id*10 + int64(char-'0')
	}

	return id, id > 0
}

// u07Invalid answers a form with its field errors.
func u07Invalid(errors map[string]any) *web.Response {
	fields := make([]string, 0, len(errors))
	for field := range errors {
		fields = append(fields, field)
	}
	sort.Strings(fields)
	problems := validation.Errors{}
	for _, field := range fields {
		messages := []string{}
		switch typed := errors[field].(type) {
		case []string:
			messages = typed
		case string:
			messages = []string{typed}
		}
		problems = append(problems, validation.FieldError{Field: field, Messages: messages})
	}

	return web.InvalidErrors(problems)
}

// authFailure turns a refusal into the error that web.Fail renders.
func authFailure(message string) error {
	return auth.Deny(message)
}
