package instancesettings

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/numeric"
	"go.laravel.com/queue"
	"go.laravel.com/str"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/containerfiles"
	"app/internal/ssh"
	"app/jobs"
	"app/models"
)

var u20DatabasesToBackup = regexp.MustCompile(`^[A-Za-z0-9_.,|:*-]*$`)

// u20ScheduleRequest is the form of the schedule editor. The numbers arrive as
// text, like the inputs they come from.
type u20ScheduleRequest struct {
	Frequency         string  `json:"frequency"`
	Enabled           bool    `json:"enabled"`
	SaveS3            bool    `json:"saveS3"`
	DisableLocal      bool    `json:"disableLocal"`
	DumpAll           bool    `json:"dumpAll"`
	DatabasesToBackup *string `json:"databasesToBackup"`
	Timeout           string  `json:"timeout"`
	MissingDays       string  `json:"missingDays"`
	AmountLocal       string  `json:"amountLocal"`
	DaysLocal         string  `json:"daysLocal"`
	MaxLocal          string  `json:"maxLocal"`
	AmountS3          string  `json:"amountS3"`
	DaysS3            string  `json:"daysS3"`
	MaxS3             string  `json:"maxS3"`
	S3StorageIDs      []int64 `json:"s3StorageIds"`
}

// u20InspectCoolifyDB reads the environment of the coolify-db container on the
// localhost server. The tests replace it to stay off SSH.
var u20InspectCoolifyDB = func(ctx context.Context, server *models.Server) (string, error) {
	target, err := containerfiles.TargetForServer(ctx, server)
	if err != nil {
		return "", err
	}
	result, err := ssh.NewRunner(ssh.DefaultOptions()).Run(ctx, target, []string{"docker inspect coolify-db"}, ssh.RunOptions{})
	if err != nil {
		return "", err
	}

	return result.Stdout, nil
}

// u20Instance is what the backup page works on: the localhost server, the
// instance database at id 0, and its schedule.
type u20Instance struct {
	server   models.Server
	database *models.StandalonePostgresql
	schedule *models.ScheduledDatabaseBackup
}

func u20LoadInstance(ctx context.Context) (*u20Instance, error) {
	server, err := model.Query[models.Server]().WhereEq("id", models.LocalhostServerID).With("settings").First(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the localhost server: %w", err)
	}
	instance := &u20Instance{server: server}

	database, err := model.Query[models.StandalonePostgresql]().WhereEq("id", 0).First(ctx)
	if db.IsNotFound(err) {
		return instance, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load the instance database: %w", err)
	}
	instance.database = &database

	schedule, err := model.Query[models.ScheduledDatabaseBackup]().
		WhereEq("database_type", models.StandalonePostgresqlMorphName).
		WhereEq("database_id", 0).
		OrderBy("id").
		First(ctx)
	if err != nil && !db.IsNotFound(err) {
		return nil, fmt.Errorf("load the instance backup schedule: %w", err)
	}
	if err == nil {
		instance.schedule = &schedule
	}

	return instance, nil
}

// U20Backup answers GET /settings/backup.
func U20Backup(r *web.Request) *web.Response {
	page, failure := u20Load(r)
	if failure != nil {
		return failure
	}
	instance, err := u20LoadInstance(r)
	if err != nil {
		return web.Fail(err)
	}

	// The instance database has no status checks of its own, so the page keeps
	// it running, and a schedule on a server that cannot run it stays off.
	if instance.database != nil && instance.database.Status != "running" {
		if err := models.F14Update(r, instance.database, db.Values{"status": "running"}); err != nil {
			return web.Fail(fmt.Errorf("mark the instance database running: %w", err))
		}
	}
	if instance.schedule != nil && instance.schedule.Enabled && !instance.server.IsFunctional() {
		if err := model.Update(r, instance.schedule, db.Values{"enabled": false}); err != nil {
			return web.Fail(fmt.Errorf("turn off the instance backup schedule: %w", err))
		}
	}

	return u20RenderBackup(r, page.settings, instance)
}

func u20RenderBackup(r *web.Request, settings *models.InstanceSettings, instance *u20Instance) *web.Response {
	props := inertia.Props{
		"server": map[string]any{
			"uuid":       instance.server.UUID,
			"functional": instance.server.IsFunctional(),
		},
		"database":                    nil,
		"schedule":                    nil,
		"storages":                    []map[string]any{},
		"executions":                  []map[string]any{},
		"isBackupBeforeUpdateEnabled": settings.IsBackupBeforeUpdateEnabled,
	}

	storages, err := model.Query[models.S3Storage]().WhereEq("team_id", 0).OrderBy("name").Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("list the instance storages: %w", err))
	}
	options := make([]map[string]any, 0, len(storages))
	for _, storage := range storages {
		options = append(options, map[string]any{"id": storage.ID, "name": storage.Name, "usable": storage.IsUsable})
	}
	props["storages"] = options

	if instance.database != nil {
		props["database"] = map[string]any{
			"name":         instance.database.Name,
			"description":  u20Text(instance.database.Description),
			"uuid":         instance.database.UUID,
			"postgresUser": instance.database.PostgresUser,
		}
	}
	if instance.schedule != nil {
		view, err := u20ScheduleView(r, instance.schedule)
		if err != nil {
			return web.Fail(err)
		}
		props["schedule"] = view

		executions, err := model.Query[models.ScheduledDatabaseBackupExecution]().
			WhereEq("scheduled_database_backup_id", instance.schedule.ID).
			OrderByDesc("created_at").
			OrderByDesc("id").
			Limit(25).
			Get(r)
		if err != nil {
			return web.Fail(fmt.Errorf("list the instance backups: %w", err))
		}
		rows := make([]map[string]any, 0, len(executions))
		for index := range executions {
			rows = append(rows, u20ExecutionRow(&executions[index]))
		}
		props["executions"] = rows
	}

	return inertia.Render("Settings/Backup", props)
}

func u20ScheduleView(ctx context.Context, schedule *models.ScheduledDatabaseBackup) (map[string]any, error) {
	selected, err := schedule.SelectedS3Storages(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the storages of the instance backup: %w", err)
	}
	ids := make([]int64, 0, len(selected))
	for _, storage := range selected {
		ids = append(ids, storage.ID)
	}

	return map[string]any{
		"uuid":              schedule.UUID,
		"frequency":         schedule.Frequency,
		"enabled":           schedule.Enabled,
		"saveS3":            schedule.SaveS3,
		"disableLocal":      schedule.DisableLocalBackup,
		"dumpAll":           schedule.DumpAll,
		"databasesToBackup": u20Text(schedule.DatabasesToBackup),
		"timeout":           strconv.Itoa(int(schedule.Timeout)),
		"missingDays":       strconv.Itoa(int(schedule.MissingBackupNotificationDays)),
		"amountLocal":       strconv.Itoa(int(schedule.DatabaseBackupRetentionAmountLocally)),
		"daysLocal":         strconv.Itoa(int(schedule.DatabaseBackupRetentionDaysLocally)),
		"maxLocal":          strconv.FormatFloat(schedule.DatabaseBackupRetentionMaxStorageLocally.Float64(), 'f', -1, 64),
		"amountS3":          strconv.Itoa(int(schedule.DatabaseBackupRetentionAmountS3)),
		"daysS3":            strconv.Itoa(int(schedule.DatabaseBackupRetentionDaysS3)),
		"maxS3":             strconv.FormatFloat(schedule.DatabaseBackupRetentionMaxStorageS3.Float64(), 'f', -1, 64),
		"s3StorageIds":      ids,
	}, nil
}

func u20ExecutionRow(execution *models.ScheduledDatabaseBackupExecution) map[string]any {
	size := int64(0)
	if execution.Size != nil {
		size = *execution.Size
	}
	finished := execution.FinishedAt
	if finished == nil {
		finished = execution.UpdatedAt
	}

	return map[string]any{
		"id":           execution.ID,
		"status":       execution.Status,
		"size":         size,
		"startedAt":    u20Time(execution.CreatedAt),
		"finishedAt":   u20Time(finished),
		"message":      u20Text(execution.Message),
		"filename":     u20Text(execution.Filename),
		"downloadable": execution.Status == "success" && !execution.LocalStorageDeleted,
	}
}

func u20Time(value *time.Time) string {
	if value == nil {
		return ""
	}

	return value.Format("Jan 2, 2006 15:04")
}

// U20ConfigureBackup answers POST /settings/backup/configure: add the Coolify
// database as a resource and give it a daily backup.
func U20ConfigureBackup(r *web.Request) *web.Response {
	if _, failure := u20Load(r); failure != nil {
		return failure
	}
	instance, err := u20LoadInstance(r)
	if err != nil {
		return web.Fail(err)
	}

	if instance.database == nil {
		output, err := u20InspectCoolifyDB(r, &instance.server)
		if err != nil {
			u20Toast(r, "error", "Could not read the coolify-db container: "+err.Error())

			return web.Back()
		}
		env := u20DockerEnv(output)
		if env["POSTGRES_USER"] == "" || env["POSTGRES_DB"] == "" {
			u20Toast(r, "error", "Could not read the coolify-db container settings.")

			return web.Back()
		}
		if err := u20InsertInstanceDatabase(r, env); err != nil {
			return web.Fail(err)
		}
	}

	exists, err := model.Query[models.ScheduledDatabaseBackup]().
		WhereEq("database_type", models.StandalonePostgresqlMorphName).
		WhereEq("database_id", 0).
		Exists(r)
	if err != nil {
		return web.Fail(fmt.Errorf("look for the instance backup: %w", err))
	}
	if !exists {
		backup := &models.ScheduledDatabaseBackup{
			Enabled:      true,
			Frequency:    "0 0 * * *",
			DatabaseID:   0,
			DatabaseType: models.StandalonePostgresqlMorphName,
			TeamID:       0,
		}
		if err := model.Create(r, backup); err != nil {
			return web.Fail(fmt.Errorf("create the instance backup schedule: %w", err))
		}
		// save_s3 defaults to true in the schema, so write the false after the insert.
		if _, err := db.Table("scheduled_database_backups").WhereEq("id", backup.ID).Update(r, db.Values{"save_s3": false}); err != nil {
			return web.Fail(fmt.Errorf("store save_s3 of backup %s: %w", backup.UUID, err))
		}
		audit.LogRequest(r, "ui.database.backup_schedule_created", map[string]any{
			"team_id":       0,
			"database_uuid": nil,
			"database_name": "coolify-db",
			"backup_uuid":   backup.UUID,
			"frequency":     backup.Frequency,
			"save_s3":       false,
		}, "info")
	}

	return web.Back()
}

// u20DockerEnv is format_docker_envs_to_json(): the Config.Env of the first
// container of a docker inspect answer.
func u20DockerEnv(output string) map[string]string {
	var containers []struct {
		Config struct {
			Env []string `json:"Env"`
		} `json:"Config"`
	}
	env := map[string]string{}
	if err := json.Unmarshal([]byte(output), &containers); err != nil || len(containers) == 0 {
		return env
	}
	for _, entry := range containers[0].Config.Env {
		if key, value, found := strings.Cut(entry, "="); found {
			env[key] = value
		}
	}

	return env
}

// u20InsertInstanceDatabase adds the row at id 0. The model package reserves a
// zero key for unsaved rows, so the insert goes through the query builder.
func u20InsertInstanceDatabase(ctx context.Context, env map[string]string) error {
	password, err := crypt.EncryptString(ctx, env["POSTGRES_PASSWORD"])
	if err != nil {
		return fmt.Errorf("encrypt the instance database password: %w", err)
	}
	now := time.Now()
	err = db.Table("standalone_postgresqls").Insert(ctx, db.Values{
		"id":                0,
		"uuid":              strings.ToLower(str.Random(24)),
		"name":              "coolify-db",
		"description":       "Coolify database",
		"postgres_user":     env["POSTGRES_USER"],
		"postgres_password": password,
		"postgres_db":       env["POSTGRES_DB"],
		"status":            "running",
		"destination_type":  models.StandaloneDockerMorphName,
		"destination_id":    0,
		"created_at":        now,
		"updated_at":        now,
	})
	if err != nil {
		return fmt.Errorf("add the instance database: %w", err)
	}

	return nil
}

// U20UpdateBackupDatabase answers PATCH /settings/backup/database: only the
// description is saved, because the credentials come from the container.
func U20UpdateBackupDatabase(r *web.Request) *web.Response {
	if _, failure := u20Load(r); failure != nil {
		return failure
	}
	form, err := r.Bind[struct {
		Description *string `json:"description"`
	}]()
	if err != nil {
		return web.Fail(err)
	}
	instance, err := u20LoadInstance(r)
	if err != nil {
		return web.Fail(err)
	}
	if instance.database == nil {
		return web.Abort(404)
	}

	var description any
	if value := u20Text(form.Description); value != "" {
		description = value
	}
	if err := models.F14Update(r, instance.database, db.Values{"description": description}); err != nil {
		return web.Fail(fmt.Errorf("save the instance database description: %w", err))
	}
	u20Toast(r, "success", "Backup updated.")

	return web.Back()
}

// U20UpdateBackupBeforeUpdate answers PATCH /settings/backup/before-update.
func U20UpdateBackupBeforeUpdate(r *web.Request) *web.Response {
	page, failure := u20Load(r)
	if failure != nil {
		return failure
	}
	form, err := r.Bind[struct {
		Enabled bool `json:"enabled"`
	}]()
	if err != nil {
		return web.Fail(err)
	}

	change := newU20Change()
	change.bool("is_backup_before_update_enabled", page.settings.IsBackupBeforeUpdateEnabled, form.Enabled)
	if err := change.save(r, page.settings, "ui.instance.settings.updated", "backup"); err != nil {
		return web.Fail(fmt.Errorf("save the backup before update setting: %w", err))
	}
	u20Toast(r, "success", "Backup updated.")

	return web.Back()
}

// U20UpdateBackupSchedule answers PATCH /settings/backup/schedule.
func U20UpdateBackupSchedule(r *web.Request) *web.Response {
	if _, failure := u20Load(r); failure != nil {
		return failure
	}
	form, err := r.Bind[u20ScheduleRequest]()
	if err != nil {
		return web.Fail(err)
	}
	instance, err := u20LoadInstance(r)
	if err != nil {
		return web.Fail(err)
	}
	if instance.schedule == nil {
		return web.Abort(404)
	}

	values, invalid := u20ScheduleValues(r, &form)
	if len(invalid) > 0 {
		return web.InvalidErrors(invalid)
	}
	schedule := instance.schedule
	if err := model.Update(r, schedule, values); err != nil {
		return web.Fail(fmt.Errorf("save the instance backup schedule: %w", err))
	}
	if err := schedule.SyncS3Storages(r, form.S3StorageIDs); err != nil {
		return web.Fail(err)
	}

	changed := make([]string, 0, len(values))
	for column := range values {
		changed = append(changed, column)
	}
	slices.Sort(changed)
	audit.LogRequest(r, "ui.database.backup_schedule_updated", map[string]any{
		"team_id":        0,
		"database_name":  "coolify-db",
		"backup_uuid":    schedule.UUID,
		"changed_fields": changed,
	}, "info")
	u20Toast(r, "success", "Backup updated successfully.")

	return web.Back()
}

func u20ScheduleValues(ctx context.Context, form *u20ScheduleRequest) (db.Values, validation.Errors) {
	var invalid validation.Errors
	values := db.Values{}

	frequency := strings.TrimSpace(form.Frequency)
	switch {
	case frequency == "":
		invalid.Add("frequency", "The Frequency field is required.")
	case !u20CronValid(frequency):
		invalid.Add("frequency", "Invalid Cron / Human expression.")
	default:
		values["frequency"] = frequency
	}
	values["enabled"] = form.Enabled
	values["dump_all"] = form.DumpAll
	values["disable_local_backup"] = form.DisableLocal && form.SaveS3
	values["save_s3"] = form.SaveS3

	if databases := strings.TrimSpace(u20Text(form.DatabasesToBackup)); databases == "" {
		values["databases_to_backup"] = nil
	} else if !u20DatabasesToBackup.MatchString(databases) {
		invalid.Add("databasesToBackup", "The databases to backup contains invalid characters.")
	} else {
		values["databases_to_backup"] = databases
	}

	u20IntField(&invalid, values, "timeout", "timeout", form.Timeout, 60, 36000)
	u20IntField(&invalid, values, "missingDays", "missing_backup_notification_days", form.MissingDays, 0, 365)
	u20IntField(&invalid, values, "amountLocal", "database_backup_retention_amount_locally", form.AmountLocal, 0, 1<<30)
	u20IntField(&invalid, values, "daysLocal", "database_backup_retention_days_locally", form.DaysLocal, 0, 1<<30)
	u20IntField(&invalid, values, "amountS3", "database_backup_retention_amount_s3", form.AmountS3, 0, 1<<30)
	u20IntField(&invalid, values, "daysS3", "database_backup_retention_days_s3", form.DaysS3, 0, 1<<30)
	u20DecimalField(&invalid, values, "maxLocal", "database_backup_retention_max_storage_locally", form.MaxLocal)
	u20DecimalField(&invalid, values, "maxS3", "database_backup_retention_max_storage_s3", form.MaxS3)

	if len(form.S3StorageIDs) > 0 {
		usable, err := model.Query[models.S3Storage]().WhereEq("team_id", 0).WhereIn("id", form.S3StorageIDs).Pluck[int64](ctx, "id")
		if err != nil || len(usable) != len(slices.Compact(slices.Sorted(slices.Values(form.S3StorageIDs)))) {
			invalid.Add("s3StorageIds", "The selected S3 storage is invalid.")
		}
	}
	if form.SaveS3 && len(form.S3StorageIDs) == 0 {
		invalid.Add("s3StorageIds", "Select at least one usable S3 storage.")
	}

	return values, invalid
}

func u20IntField(invalid *validation.Errors, values db.Values, field, column, text string, low, high int) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	number, err := strconv.Atoi(text)
	switch {
	case err != nil:
		invalid.Add(field, "The value must be an integer.")
	case number < low:
		invalid.Add(field, fmt.Sprintf("The value must be at least %d.", low))
	case number > high:
		invalid.Add(field, fmt.Sprintf("The value must not be greater than %d.", high))
	default:
		values[column] = int32(number)
	}
}

func u20DecimalField(invalid *validation.Errors, values db.Values, field, column, text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	number, err := strconv.ParseFloat(text, 64)
	if err != nil || number < 0 {
		invalid.Add(field, "The value must be a number of at least 0.")

		return
	}
	values[column] = numeric.MustParse(strconv.FormatFloat(number, 'f', -1, 64))
}

// U20RunBackup answers POST /settings/backup/run: queue one backup now.
func U20RunBackup(r *web.Request) *web.Response {
	if _, failure := u20Load(r); failure != nil {
		return failure
	}
	instance, err := u20LoadInstance(r)
	if err != nil {
		return web.Fail(err)
	}
	if instance.schedule == nil {
		return web.Abort(404)
	}
	if _, err := queue.Dispatch(r, jobs.NewDatabaseBackup(instance.schedule, "")); err != nil {
		return web.Fail(fmt.Errorf("queue the instance backup: %w", err))
	}
	audit.LogRequest(r, "ui.database.backup_started", map[string]any{
		"team_id":       0,
		"database_name": "coolify-db",
		"backup_uuid":   instance.schedule.UUID,
	}, "info")
	u20Toast(r, "success", "Backup queued. It will be available in a few minutes.")

	return web.Back()
}
