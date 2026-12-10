package serviceui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/serverchecks"
	"app/jobs"
	"app/models"
	"app/policies"
)

// U08VolumeBackupView is one storage backup schedule of the service.
type U08VolumeBackupView struct {
	UUID       string `json:"uuid"`
	Target     string `json:"target"`
	TargetType string `json:"targetType"`
	Part       string `json:"part"`
	Frequency  string `json:"frequency"`
	Enabled    bool   `json:"enabled"`
	LastStatus string `json:"lastStatus"`
	LastRun    string `json:"lastRun"`
	Executions int    `json:"executions"`
	CanRun     bool   `json:"canRun"`
}

// U08DatabaseBackupView is one database backup schedule of the service.
type U08DatabaseBackupView struct {
	UUID       string `json:"uuid"`
	Database   string `json:"database"`
	Frequency  string `json:"frequency"`
	Enabled    bool   `json:"enabled"`
	LastStatus string `json:"lastStatus"`
	LastRun    string `json:"lastRun"`
	Executions int    `json:"executions"`
	CanRun     bool   `json:"canRun"`
	Running    bool   `json:"running"`
}

// U08BackupTarget is one volume or directory that can get a schedule.
type U08BackupTarget struct {
	Key       string `json:"key"`
	Label     string `json:"label"`
	Type      string `json:"type"`
	Part      string `json:"part"`
	Frequency string `json:"frequency"`
	Scheduled bool   `json:"scheduled"`
}

// U08BackupsProps are the props of the backups screen.
type U08BackupsProps struct {
	Project         U08Project              `json:"project"`
	Environment     U08Environment          `json:"environment"`
	Service         U08Service              `json:"service"`
	VolumeBackups   []U08VolumeBackupView   `json:"volumeBackups"`
	DatabaseBackups []U08DatabaseBackupView `json:"databaseBackups"`
	Targets         []U08BackupTarget       `json:"targets"`
	ScheduleCount   int                     `json:"scheduleCount"`
	EnabledCount    int                     `json:"enabledCount"`
	ExecutionCount  int                     `json:"executionCount"`
}

// U08Backups answers GET .../service/{service}/backups: the storage and
// database backup schedules of the stack.
func U08Backups(r *web.Request) *web.Response {
	page, failure := u08Load(r)
	if failure != nil {
		return failure
	}
	applications, databases, err := u08Parts(r, page.Service)
	if err != nil {
		return web.Fail(err)
	}
	service, err := u08ServiceView(r, page, applications, databases)
	if err != nil {
		return web.Fail(err)
	}

	volumeBackups, targets, err := u08VolumeBackups(r, page, applications, databases)
	if err != nil {
		return web.Fail(err)
	}
	databaseBackups, err := u08DatabaseBackups(r, page, databases)
	if err != nil {
		return web.Fail(err)
	}

	props := U08BackupsProps{
		Project:         u08ProjectView(page.Project),
		Environment:     u08EnvironmentView(page.Environment),
		Service:         service,
		VolumeBackups:   volumeBackups,
		DatabaseBackups: databaseBackups,
		Targets:         targets,
	}
	props.ScheduleCount = len(volumeBackups) + len(databaseBackups)
	for _, backup := range volumeBackups {
		if backup.Enabled {
			props.EnabledCount++
		}
		props.ExecutionCount += backup.Executions
	}
	for _, backup := range databaseBackups {
		if backup.Enabled {
			props.EnabledCount++
		}
		props.ExecutionCount += backup.Executions
	}

	return inertia.Render("Service/Backups", inertia.Props{
		"project":         props.Project,
		"environment":     props.Environment,
		"service":         props.Service,
		"volumeBackups":   props.VolumeBackups,
		"databaseBackups": props.DatabaseBackups,
		"targets":         props.Targets,
		"scheduleCount":   props.ScheduleCount,
		"enabledCount":    props.EnabledCount,
		"executionCount":  props.ExecutionCount,
	})
}

// U08VolumeBackupSchedule answers POST .../service/{service}/backups: create or
// update the schedule of one volume or directory.
func U08VolumeBackupSchedule(r *web.Request) *web.Response {
	page, failure := u08Load(r)
	if failure != nil {
		return failure
	}
	if failure := u08RequireUpdate(r, page); failure != nil {
		return failure
	}

	var form struct {
		Target    string `json:"target"`
		Frequency string `json:"frequency"`
	}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	frequency := strings.TrimSpace(form.Frequency)
	if frequency == "" {
		frequency = "daily"
	}
	if !u08ValidFrequency(frequency) {
		return u08Invalid("frequency", "The frequency must be a valid cron or human expression.")
	}
	morph, id, name, failure := u08BackupTarget(r, page, form.Target)
	if failure != nil {
		return failure
	}

	backup, err := model.Query[models.ScheduledVolumeBackup]().
		WhereEq("backupable_type", morph).
		WhereEq("backupable_id", id).
		First(r)
	created := false
	if db.IsNotFound(err) {
		backup = models.ScheduledVolumeBackup{
			BackupableType: morph,
			BackupableID:   id,
			TeamID:         page.Project.TeamID,
			Frequency:      frequency,
			Enabled:        true,
		}
		if err := model.Create(r.Context(), &backup); err != nil {
			return web.Fail(fmt.Errorf("create the backup of %s: %w", name, err))
		}
		created = true
	} else if err != nil {
		return web.Fail(fmt.Errorf("load the backup of %s: %w", name, err))
	} else {
		if err := model.Update(r.Context(), &backup, db.Values{"frequency": frequency, "enabled": true}); err != nil {
			return web.Fail(fmt.Errorf("save the backup of %s: %w", name, err))
		}
	}
	audit.LogRequest(r, "ui.volume_backup.schedule_set", map[string]any{
		"team_id":       page.Project.TeamID,
		"resource_type": "service",
		"resource_uuid": page.Service.UUID,
		"resource_name": page.Service.Name,
		"storage_uuid":  name,
		"backup_uuid":   backup.UUID,
		"created":       created,
	}, "info")
	if created {
		u08FlashToast(r, "success", "Scheduled storage backup created.")
	} else {
		u08FlashToast(r, "success", "Scheduled storage backup updated.")
	}

	return web.Redirect(u08TabHref(page.Project.UUID, page.Environment.UUID, page.Service.UUID, "backups"))
}

// U08VolumeBackupRun answers POST .../service/{service}/backups/run: queue one
// storage backup now.
func U08VolumeBackupRun(r *web.Request) *web.Response {
	page, failure := u08Load(r)
	if failure != nil {
		return failure
	}
	if failure := u08RequireUpdate(r, page); failure != nil {
		return failure
	}
	var form struct {
		Backup string `json:"backup"`
	}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	backup, failure := u08VolumeBackupOf(r, page, form.Backup)
	if failure != nil {
		return failure
	}
	if _, err := queue.Dispatch(r, jobs.VolumeBackup{BackupID: backup.ID}); err != nil {
		return web.Fail(fmt.Errorf("queue storage backup %s: %w", backup.UUID, err))
	}
	u08FlashToast(r, "success", "Backup queued.")

	return web.Redirect(u08TabHref(page.Project.UUID, page.Environment.UUID, page.Service.UUID, "backups"))
}

// U08VolumeBackupDelete answers POST .../service/{service}/backups/delete:
// remove a storage backup schedule.
func U08VolumeBackupDelete(r *web.Request) *web.Response {
	page, failure := u08Load(r)
	if failure != nil {
		return failure
	}
	if failure := u08RequireUpdate(r, page); failure != nil {
		return failure
	}
	var form struct {
		Backup string `json:"backup"`
	}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	backup, failure := u08VolumeBackupOf(r, page, form.Backup)
	if failure != nil {
		return failure
	}
	if err := model.Delete(r.Context(), backup); err != nil {
		return web.Fail(fmt.Errorf("delete storage backup %s: %w", backup.UUID, err))
	}
	u08FlashToast(r, "success", "Scheduled storage backup deleted.")

	return web.Redirect(u08TabHref(page.Project.UUID, page.Environment.UUID, page.Service.UUID, "backups"))
}

// U08VolumeBackupToggle answers POST .../service/{service}/backups/toggle:
// enable or disable a storage backup schedule.
func U08VolumeBackupToggle(r *web.Request) *web.Response {
	page, failure := u08Load(r)
	if failure != nil {
		return failure
	}
	if failure := u08RequireUpdate(r, page); failure != nil {
		return failure
	}
	var form struct {
		Backup string `json:"backup"`
		Enable string `json:"enable"`
	}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	backup, failure := u08VolumeBackupOf(r, page, form.Backup)
	if failure != nil {
		return failure
	}
	if err := model.Update(r.Context(), backup, db.Values{"enabled": u08Bool(form.Enable)}); err != nil {
		return web.Fail(fmt.Errorf("save storage backup %s: %w", backup.UUID, err))
	}
	if u08Bool(form.Enable) {
		u08FlashToast(r, "success", "Scheduled storage backup enabled.")
	} else {
		u08FlashToast(r, "success", "Scheduled storage backup disabled.")
	}

	return web.Redirect(u08TabHref(page.Project.UUID, page.Environment.UUID, page.Service.UUID, "backups"))
}

// U08DatabaseBackupRun answers POST .../service/{service}/backups/database-run:
// queue one database backup now.
func U08DatabaseBackupRun(r *web.Request) *web.Response {
	page, failure := u08Load(r)
	if failure != nil {
		return failure
	}
	var form struct {
		Backup string `json:"backup"`
	}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	backup, failure := u08DatabaseBackupOf(r, page, form.Backup)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.ManageServiceDatabaseBackups(backup.database)); err != nil {
		return web.Fail(err)
	}
	if !strings.HasPrefix(strings.ToLower(backup.database.Status), "running") {
		u08FlashToast(r, "error", "The database must be running to start a backup.")

		return web.Back()
	}
	if _, err := queue.Dispatch(r, jobs.NewDatabaseBackup(backup.schedule, "")); err != nil {
		return web.Fail(fmt.Errorf("queue database backup %s: %w", backup.schedule.UUID, err))
	}
	u08FlashToast(r, "success", "Backup queued.")

	return web.Redirect(u08TabHref(page.Project.UUID, page.Environment.UUID, page.Service.UUID, "backups"))
}

// u08VolumeBackups lists the storage schedules of the service and the targets
// that can get one.
func u08VolumeBackups(r *web.Request, page *u08Page, applications []models.ServiceApplication, databases []models.ServiceDatabase) ([]U08VolumeBackupView, []U08BackupTarget, error) {
	views := []U08VolumeBackupView{}
	targets := []U08BackupTarget{}

	type part struct {
		morph string
		id    int64
		name  string
	}
	parts := make([]part, 0, len(applications)+len(databases))
	for index := range applications {
		parts = append(parts, part{morph: models.ServiceApplicationMorphName, id: applications[index].ID, name: u08PartDisplayName(applications[index].HumanName, applications[index].Name)})
	}
	for index := range databases {
		parts = append(parts, part{morph: models.ServiceDatabaseMorphName, id: databases[index].ID, name: u08PartDisplayName(databases[index].HumanName, databases[index].Name)})
	}

	for _, item := range parts {
		volumes, err := model.Query[models.LocalPersistentVolume]().
			WhereEq("resource_type", item.morph).
			WhereEq("resource_id", item.id).
			OrderBy("name").
			Get(r)
		if err != nil {
			return nil, nil, fmt.Errorf("list the volumes of %s: %w", item.name, err)
		}
		for index := range volumes {
			volume := &volumes[index]
			label := strings.TrimPrefix(volume.Name, page.Service.UUID+"_")
			targets = append(targets, U08BackupTarget{Key: "volume:" + strconv.FormatInt(volume.ID, 10), Label: label, Type: "Volume", Part: item.name})
			schedule, err := u08ScheduleOf(r, models.LocalPersistentVolumeMorphName, volume.ID)
			if err != nil {
				return nil, nil, err
			}
			if schedule == nil {
				continue
			}
			targets[len(targets)-1].Scheduled = true
			targets[len(targets)-1].Frequency = schedule.Frequency
			views = append(views, u08VolumeBackupView(r, schedule, label, "Volume", item.name))
		}

		files, err := model.Query[models.LocalFileVolume]().
			WhereEq("resource_type", item.morph).
			WhereEq("resource_id", item.id).
			WhereEq("is_directory", true).
			WhereEq("is_host_file", false).
			OrderBy("fs_path").
			Get(r)
		if err != nil {
			return nil, nil, fmt.Errorf("list the directories of %s: %w", item.name, err)
		}
		for index := range files {
			file := &files[index]
			targets = append(targets, U08BackupTarget{Key: "directory:" + strconv.FormatInt(file.ID, 10), Label: file.FsPath + " (directory)", Type: "Directory", Part: item.name})
			schedule, err := u08ScheduleOf(r, models.LocalFileVolumeMorphName, file.ID)
			if err != nil {
				return nil, nil, err
			}
			if schedule == nil {
				continue
			}
			targets[len(targets)-1].Scheduled = true
			targets[len(targets)-1].Frequency = schedule.Frequency
			views = append(views, u08VolumeBackupView(r, schedule, file.FsPath+" (directory)", "Directory", item.name))
		}
	}

	return views, targets, nil
}

func u08ScheduleOf(r *web.Request, morph string, id int64) (*models.ScheduledVolumeBackup, error) {
	schedule, err := model.Query[models.ScheduledVolumeBackup]().
		WhereEq("backupable_type", morph).
		WhereEq("backupable_id", id).
		First(r)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load the backup of %s %d: %w", morph, id, err)
	}

	return &schedule, nil
}

func u08VolumeBackupView(r *web.Request, schedule *models.ScheduledVolumeBackup, target, targetType, part string) U08VolumeBackupView {
	executions, _ := model.Query[models.ScheduledVolumeBackupExecution]().
		WhereEq("scheduled_volume_backup_id", schedule.ID).
		Count(r)
	latest, _ := model.Query[models.ScheduledVolumeBackupExecution]().
		WhereEq("scheduled_volume_backup_id", schedule.ID).
		OrderByDesc("id").
		First(r)

	view := U08VolumeBackupView{
		UUID:       schedule.UUID,
		Target:     target,
		TargetType: targetType,
		Part:       part,
		Frequency:  schedule.Frequency,
		Enabled:    schedule.Enabled,
		Executions: executions,
		CanRun:     true,
	}
	if latest.ID != 0 {
		view.LastStatus = latest.Status
		view.LastRun = u08Time(latest.FinishedAt)
	}

	return view
}

// u08DatabaseBackups lists the database schedules of the service.
func u08DatabaseBackups(r *web.Request, page *u08Page, databases []models.ServiceDatabase) ([]U08DatabaseBackupView, error) {
	views := []U08DatabaseBackupView{}
	for index := range databases {
		database := &databases[index]
		schedules, err := model.Query[models.ScheduledDatabaseBackup]().
			WhereEq("database_type", models.ServiceDatabaseMorphName).
			WhereEq("database_id", database.ID).
			OrderByDesc("id").
			Get(r)
		if err != nil {
			return nil, fmt.Errorf("list the backups of service database %s: %w", database.UUID, err)
		}
		for _, schedule := range schedules {
			executions, _ := model.Query[models.ScheduledDatabaseBackupExecution]().
				WhereEq("scheduled_database_backup_id", schedule.ID).
				Count(r)
			latest, _ := model.Query[models.ScheduledDatabaseBackupExecution]().
				WhereEq("scheduled_database_backup_id", schedule.ID).
				OrderByDesc("id").
				First(r)
			view := U08DatabaseBackupView{
				UUID:       schedule.UUID,
				Database:   u08PartDisplayName(database.HumanName, database.Name),
				Frequency:  schedule.Frequency,
				Enabled:    schedule.Enabled,
				Executions: executions,
				CanRun:     true,
				Running:    strings.HasPrefix(strings.ToLower(database.Status), "running"),
			}
			if latest.ID != 0 {
				view.LastStatus = latest.Status
				view.LastRun = u08Time(latest.FinishedAt)
			}
			views = append(views, view)
		}
	}

	return views, nil
}

// u08BackupTarget resolves the "volume:<id>" or "directory:<id>" form value
// and checks that the row belongs to the service.
func u08BackupTarget(r *web.Request, page *u08Page, key string) (morph string, id int64, label string, failure *web.Response) {
	kind, rawID, found := strings.Cut(strings.TrimSpace(key), ":")
	if !found {
		return "", 0, "", u08Invalid("target", "Select a volume or directory owned by this service.")
	}
	parsed, err := strconv.ParseInt(rawID, 10, 64)
	if err != nil || parsed < 1 {
		return "", 0, "", u08Invalid("target", "Select a volume or directory owned by this service.")
	}
	applications, databases, err := u08Parts(r, page.Service)
	if err != nil {
		return "", 0, "", web.Fail(err)
	}
	partIDs := map[string]map[int64]bool{}
	partIDs[models.ServiceApplicationMorphName] = map[int64]bool{}
	partIDs[models.ServiceDatabaseMorphName] = map[int64]bool{}
	for index := range applications {
		partIDs[models.ServiceApplicationMorphName][applications[index].ID] = true
	}
	for index := range databases {
		partIDs[models.ServiceDatabaseMorphName][databases[index].ID] = true
	}

	switch kind {
	case "volume":
		volume, err := model.Find[models.LocalPersistentVolume](r.Context(), parsed)
		if err != nil || volume.ResourceType == nil || volume.ResourceID == nil || !partIDs[*volume.ResourceType][*volume.ResourceID] {
			return "", 0, "", u08Invalid("target", "Select a volume or directory owned by this service.")
		}

		return models.LocalPersistentVolumeMorphName, volume.ID, volume.Name, nil
	case "directory":
		file, err := model.Find[models.LocalFileVolume](r.Context(), parsed)
		if err != nil || !file.IsDirectory || file.IsHostFile || file.ResourceType == nil || file.ResourceID == nil || !partIDs[*file.ResourceType][*file.ResourceID] {
			return "", 0, "", u08Invalid("target", "Select a volume or directory owned by this service.")
		}

		return models.LocalFileVolumeMorphName, file.ID, file.FsPath, nil
	}

	return "", 0, "", u08Invalid("target", "Select a volume or directory owned by this service.")
}

// u08VolumeBackupOf loads a storage backup of the service.
func u08VolumeBackupOf(r *web.Request, page *u08Page, uuid string) (*models.ScheduledVolumeBackup, *web.Response) {
	backup, err := model.Query[models.ScheduledVolumeBackup]().
		WhereEq("uuid", uuid).
		WhereEq("team_id", page.Project.TeamID).
		First(r)
	if db.IsNotFound(err) {
		return nil, web.Abort(404)
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("load storage backup %q: %w", uuid, err))
	}
	if _, _, _, failure := u08TargetOfBackup(r, page, &backup); failure != nil {
		return nil, failure
	}

	return &backup, nil
}

func u08TargetOfBackup(r *web.Request, page *u08Page, backup *models.ScheduledVolumeBackup) (string, int64, string, *web.Response) {
	applications, databases, err := u08Parts(r, page.Service)
	if err != nil {
		return "", 0, "", web.Fail(err)
	}
	partIDs := map[int64]bool{}
	for index := range applications {
		partIDs[applications[index].ID] = true
	}
	for index := range databases {
		partIDs[databases[index].ID] = true
	}
	switch backup.BackupableType {
	case models.LocalPersistentVolumeMorphName:
		volume, err := model.Find[models.LocalPersistentVolume](r.Context(), backup.BackupableID)
		if err != nil || volume.ResourceID == nil || !partIDs[*volume.ResourceID] {
			return "", 0, "", web.Abort(404)
		}

		return volume.Name, volume.ID, "volume", nil
	case models.LocalFileVolumeMorphName:
		file, err := model.Find[models.LocalFileVolume](r.Context(), backup.BackupableID)
		if err != nil || file.ResourceID == nil || !partIDs[*file.ResourceID] {
			return "", 0, "", web.Abort(404)
		}

		return file.FsPath, file.ID, "directory", nil
	}

	return "", 0, "", web.Abort(404)
}

type u08DatabaseBackup struct {
	schedule *models.ScheduledDatabaseBackup
	database *models.ServiceDatabase
}

// u08DatabaseBackupOf loads a database backup of the service.
func u08DatabaseBackupOf(r *web.Request, page *u08Page, uuid string) (*u08DatabaseBackup, *web.Response) {
	schedule, err := model.Query[models.ScheduledDatabaseBackup]().
		WhereEq("uuid", uuid).
		WhereEq("team_id", page.Project.TeamID).
		WhereEq("database_type", models.ServiceDatabaseMorphName).
		First(r)
	if db.IsNotFound(err) {
		return nil, web.Abort(404)
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("load database backup %q: %w", uuid, err))
	}
	database, err := model.Query[models.ServiceDatabase]().
		WhereEq("service_id", page.Service.ID).
		WhereEq("id", schedule.DatabaseID).
		WhereNull("deleted_at").
		First(r)
	if db.IsNotFound(err) {
		return nil, web.Abort(404)
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("load the database of backup %s: %w", schedule.UUID, err))
	}

	return &u08DatabaseBackup{schedule: &schedule, database: &database}, nil
}

func u08ValidFrequency(frequency string) bool {
	expression := serverchecks.TranslateCron(strings.TrimSpace(frequency))
	if expression == "" {
		return false
	}
	_, err := serverchecks.ParseCron(expression)

	return err == nil
}

func u08Time(value *time.Time) string {
	if value == nil {
		return ""
	}

	return value.Format("Jan 2, 15:04")
}
