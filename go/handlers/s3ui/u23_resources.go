package s3ui

import (
	"context"
	"fmt"
	"slices"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/models"
	"app/policies"
)

// u23ResourceRow is the part of a resource row that the schedule list needs.
// Tables without a column leave its field empty.
type u23ResourceRow struct {
	ID            int64
	UUID          string
	Name          string
	EnvironmentID *int64
	ServiceID     *int64
	FsPath        *string
	ResourceType  *string
	ResourceID    *int64
}

type u23EnvironmentRow struct {
	ID            int64  `db:"id"`
	UUID          string `db:"uuid"`
	Name          string `db:"name"`
	EnvironmentID *int64 `db:"environment_id"`
}

type u23ServiceChildRow struct {
	ID        int64  `db:"id"`
	UUID      string `db:"uuid"`
	Name      string `db:"name"`
	ServiceID int64  `db:"service_id"`
}

type u23PersistentVolumeRow struct {
	ID           int64   `db:"id"`
	UUID         string  `db:"uuid"`
	Name         string  `db:"name"`
	ResourceType *string `db:"resource_type"`
	ResourceID   *int64  `db:"resource_id"`
}

type u23FileVolumeRow struct {
	ID           int64   `db:"id"`
	UUID         string  `db:"uuid"`
	FsPath       string  `db:"fs_path"`
	ResourceType *string `db:"resource_type"`
	ResourceID   *int64  `db:"resource_id"`
}

// u23Ref is a resource that a schedule backs up, with its page.
type u23Ref struct {
	Kind string
	UUID string
	Name string
	Link string
}

func u23Row(ctx context.Context, morph string, id int64) (*u23ResourceRow, error) {
	table, ok := models.M16MorphTable(morph)
	if !ok {
		return nil, nil
	}
	query := db.Table(table).WhereEq("id", id)
	var row u23ResourceRow
	var err error
	switch morph {
	case models.ServiceApplicationMorphName, models.ServiceDatabaseMorphName:
		var found u23ServiceChildRow
		if found, err = query.First[u23ServiceChildRow](ctx); err == nil {
			row = u23ResourceRow{ID: found.ID, UUID: found.UUID, Name: found.Name, ServiceID: &found.ServiceID}
		}
	case models.LocalPersistentVolumeMorphName:
		var found u23PersistentVolumeRow
		if found, err = query.First[u23PersistentVolumeRow](ctx); err == nil {
			row = u23ResourceRow{ID: found.ID, UUID: found.UUID, Name: found.Name, ResourceType: found.ResourceType, ResourceID: found.ResourceID}
		}
	case models.LocalFileVolumeMorphName:
		var found u23FileVolumeRow
		if found, err = query.First[u23FileVolumeRow](ctx); err == nil {
			row = u23ResourceRow{ID: found.ID, UUID: found.UUID, Name: found.FsPath, FsPath: &found.FsPath, ResourceType: found.ResourceType, ResourceID: found.ResourceID}
		}
	default:
		var found u23EnvironmentRow
		if found, err = query.First[u23EnvironmentRow](ctx); err == nil {
			row = u23ResourceRow{ID: found.ID, UUID: found.UUID, Name: found.Name, EnvironmentID: found.EnvironmentID}
		}
	}
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load %s %d: %w", table, id, err)
	}

	return &row, nil
}

// u23ResourceRef resolves a resource of any kind to the page that shows it. A
// container of a service resolves to the service.
func u23ResourceRef(ctx context.Context, morph string, id int64) (*u23Ref, error) {
	row, err := u23Row(ctx, morph, id)
	if err != nil || row == nil {
		return nil, err
	}
	name := row.Name
	kind := "database"
	switch morph {
	case models.ApplicationMorphName:
		kind = "application"
	case models.ServiceMorphName:
		kind = "service"
	case models.ServiceApplicationMorphName, models.ServiceDatabaseMorphName:
		if row.ServiceID == nil {
			return nil, nil
		}
		service, err := u23Row(ctx, models.ServiceMorphName, *row.ServiceID)
		if err != nil || service == nil {
			return nil, err
		}
		row, kind = service, "service"
	}
	ref := &u23Ref{Kind: kind, UUID: row.UUID, Name: name}
	if kind == "service" {
		ref.Name = row.Name
	}
	if row.EnvironmentID != nil {
		environment, err := db.Table("environments").WhereEq("id", *row.EnvironmentID).First[struct {
			UUID      string `db:"uuid"`
			ProjectID int64  `db:"project_id"`
		}](ctx)
		if err == nil {
			project, err := db.Table("projects").WhereEq("id", environment.ProjectID).Value[string](ctx, "uuid")
			if err == nil {
				ref.Link = "/project/" + project + "/environment/" + environment.UUID + "/" + kind + "/" + row.UUID
			}
		}
	}

	return ref, nil
}

// U23DatabaseSchedule is a database backup schedule that writes to the storage.
type U23DatabaseSchedule struct {
	UUID         string `json:"uuid"`
	DatabaseName string `json:"databaseName"`
	Link         string `json:"link"`
	ScheduleLink string `json:"scheduleLink"`
	Frequency    string `json:"frequency"`
	Enabled      bool   `json:"enabled"`
}

// U23VolumeSchedule is a volume backup schedule that writes to the storage.
type U23VolumeSchedule struct {
	UUID         string `json:"uuid"`
	TargetName   string `json:"targetName"`
	TargetType   string `json:"targetType"`
	ResourceName string `json:"resourceName"`
	Frequency    string `json:"frequency"`
	Enabled      bool   `json:"enabled"`
}

// U23StorageOption is a storage that a schedule can move to.
type U23StorageOption struct {
	UUID     string `json:"uuid"`
	Name     string `json:"name"`
	IsUsable bool   `json:"isUsable"`
}

// U23Schedules is the resources tab: the schedules that write to the storage.
type U23Schedules struct {
	Databases []U23DatabaseSchedule `json:"databases"`
	Volumes   []U23VolumeSchedule   `json:"volumes"`
	Storages  []U23StorageOption    `json:"storages"`
}

func u23DatabaseBackups(ctx context.Context, storageID int64, onlyS3 bool) ([]models.ScheduledDatabaseBackup, error) {
	query := model.Query[models.ScheduledDatabaseBackup]().Scope(models.DatabaseBackupsUsingS3Storage(storageID))
	if onlyS3 {
		query = query.WhereEq("save_s3", true)
	}
	backups, err := query.OrderBy("id").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the database schedules of storage %d: %w", storageID, err)
	}

	return backups, nil
}

func u23VolumeBackups(ctx context.Context, storageID int64, onlyS3 bool) ([]models.ScheduledVolumeBackup, error) {
	query := model.Query[models.ScheduledVolumeBackup]().Scope(models.VolumeBackupsUsingS3Storage(storageID))
	if onlyS3 {
		query = query.WhereEq("save_s3", true)
	}
	backups, err := query.OrderBy("id").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the volume schedules of storage %d: %w", storageID, err)
	}

	return backups, nil
}

// u23BackupCount counts the schedules that use the storage.
func u23BackupCount(ctx context.Context, storageID int64) (int, error) {
	databases, err := u23DatabaseBackups(ctx, storageID, false)
	if err != nil {
		return 0, err
	}
	volumes, err := u23VolumeBackups(ctx, storageID, false)
	if err != nil {
		return 0, err
	}

	return len(databases) + len(volumes), nil
}

// u23ScheduleRows lists the schedules that write to the storage.
func u23ScheduleRows(ctx context.Context, storage *models.S3Storage) (U23Schedules, error) {
	result := U23Schedules{Databases: []U23DatabaseSchedule{}, Volumes: []U23VolumeSchedule{}, Storages: []U23StorageOption{}}

	databases, err := u23DatabaseBackups(ctx, storage.ID, true)
	if err != nil {
		return result, err
	}
	for index := range databases {
		backup := &databases[index]
		row := U23DatabaseSchedule{UUID: backup.UUID, DatabaseName: "Deleted database", Frequency: backup.Frequency, Enabled: backup.Enabled}
		if backup.DatabaseType == models.StandalonePostgresqlMorphName && backup.DatabaseID == 0 {
			row.DatabaseName = "Coolify instance database"
			row.Link = "/settings/backup"
			result.Databases = append(result.Databases, row)

			continue
		}
		ref, err := u23ResourceRef(ctx, backup.DatabaseType, backup.DatabaseID)
		if err != nil {
			return result, err
		}
		switch {
		case ref != nil:
			row.DatabaseName = ref.Name
			row.Link = ref.Link
			if ref.Kind == "database" && ref.Link != "" {
				row.ScheduleLink = ref.Link + "/backups?schedule=" + backup.UUID
			}
		}
		result.Databases = append(result.Databases, row)
	}

	volumes, err := u23VolumeBackups(ctx, storage.ID, true)
	if err != nil {
		return result, err
	}
	for index := range volumes {
		backup := &volumes[index]
		row := U23VolumeSchedule{UUID: backup.UUID, TargetName: "Unknown storage", TargetType: backup.TargetType(), Frequency: backup.Frequency, Enabled: backup.Enabled}
		target, err := u23VolumeTarget(ctx, backup)
		if err != nil {
			return result, err
		}
		if target != nil {
			row.TargetName = target.name
			if target.resource != nil {
				row.ResourceName = target.resource.Name
			}
		}
		result.Volumes = append(result.Volumes, row)
	}

	storages, err := model.Query[models.S3Storage]().WhereEq("team_id", storage.TeamID).OrderBy("name").Get(ctx)
	if err != nil {
		return result, fmt.Errorf("list the storages of team %d: %w", storage.TeamID, err)
	}
	for index := range storages {
		result.Storages = append(result.Storages, U23StorageOption{UUID: storages[index].UUID, Name: storages[index].Name, IsUsable: storages[index].IsUsable})
	}

	return result, nil
}

type u23VolumeTargetInfo struct {
	uuid     string
	name     string
	resource *u23Ref
}

// u23VolumeTarget resolves the volume or directory that a schedule archives and
// the resource that owns it.
func u23VolumeTarget(ctx context.Context, backup *models.ScheduledVolumeBackup) (*u23VolumeTargetInfo, error) {
	row, err := u23Row(ctx, backup.BackupableType, backup.BackupableID)
	if err != nil || row == nil {
		return nil, err
	}
	info := &u23VolumeTargetInfo{uuid: row.UUID, name: row.Name}
	if backup.BackupableType == models.LocalFileVolumeMorphName && row.FsPath != nil {
		info.name = *row.FsPath
	}
	if row.ResourceType != nil && row.ResourceID != nil {
		info.resource, err = u23ResourceRef(ctx, *row.ResourceType, *row.ResourceID)
		if err != nil {
			return nil, err
		}
	}

	return info, nil
}

// u23Schedule is what the move and disable actions need of both schedule kinds.
type u23Schedule struct {
	selected func(ctx context.Context) ([]models.S3Storage, error)
	sync     func(ctx context.Context, ids []int64) error
	primary  func() *int64
	saveS3   func() bool
	disable  func(ctx context.Context) error
}

// replace swaps the storage in the destinations of the schedule, or removes it
// when no replacement is given. S3 backups turn off when no destination
// remains. It returns the names of the fields that changed.
func (s u23Schedule) replace(ctx context.Context, storageID int64, replacement *int64) ([]string, error) {
	selected, err := s.selected(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(selected))
	for index := range selected {
		id := selected[index].ID
		if id == storageID {
			if replacement == nil {
				continue
			}
			id = *replacement
		}
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}

	previous := s.primary()
	if err := s.sync(ctx, ids); err != nil {
		return nil, err
	}
	changed := []string{"s3_storages"}
	if after := s.primary(); (previous == nil) != (after == nil) || previous != nil && after != nil && *previous != *after {
		changed = append(changed, "s3_storage_id")
	}
	if len(ids) == 0 && s.saveS3() {
		if err := s.disable(ctx); err != nil {
			return nil, err
		}
		changed = append(changed, "save_s3")
	}

	return changed, nil
}

// u23FindSchedule loads the schedule of the route that uses the storage.
func u23FindSchedule(ctx context.Context, storage *models.S3Storage, kind, uuid string) (u23Schedule, *models.ScheduledDatabaseBackup, *models.ScheduledVolumeBackup, error) {
	switch kind {
	case "database":
		backup, err := model.Query[models.ScheduledDatabaseBackup]().
			Scope(models.DatabaseBackupsUsingS3Storage(storage.ID)).
			WhereEq("uuid", uuid).
			First(ctx)
		if err != nil {
			return u23Schedule{}, nil, nil, err
		}

		return u23Schedule{
			selected: backup.SelectedS3Storages,
			sync:     backup.SyncS3Storages,
			primary:  func() *int64 { return backup.S3StorageID },
			saveS3:   func() bool { return backup.SaveS3 },
			disable: func(ctx context.Context) error {
				return model.Update(ctx, &backup, db.Values{"save_s3": false})
			},
		}, &backup, nil, nil
	case "volume":
		backup, err := model.Query[models.ScheduledVolumeBackup]().
			Scope(models.VolumeBackupsUsingS3Storage(storage.ID)).
			WhereEq("uuid", uuid).
			First(ctx)
		if err != nil {
			return u23Schedule{}, nil, nil, err
		}

		return u23Schedule{
			selected: backup.SelectedS3Storages,
			sync:     backup.SyncS3Storages,
			primary:  func() *int64 { return backup.S3StorageID },
			saveS3:   func() bool { return backup.SaveS3 },
			disable: func(ctx context.Context) error {
				return model.Update(ctx, &backup, db.Values{"save_s3": false})
			},
		}, nil, &backup, nil
	}

	return u23Schedule{}, nil, nil, &db.NotFoundError{}
}

type u23MoveForm struct {
	StorageUUID string `json:"storageUuid"`
}

// Rules has no rules: the handler checks the target storage itself.
func (f *u23MoveForm) Rules() validation.Rules {
	return validation.For(f)
}

// MoveSchedule answers POST /storages/{storage_uuid}/schedules/{kind}/{schedule_uuid}/move.
func MoveSchedule(r *web.Request) *web.Response {
	return u23ChangeSchedule(r, true)
}

// DisableSchedule answers POST /storages/{storage_uuid}/schedules/{kind}/{schedule_uuid}/disable.
func DisableSchedule(r *web.Request) *web.Response {
	return u23ChangeSchedule(r, false)
}

func u23ChangeSchedule(r *web.Request, move bool) *web.Response {
	teamID, failure := u23TeamID(r)
	if failure != nil {
		return failure
	}
	storage, failure := u23Find(r, teamID, r.PathValue("storage_uuid"))
	if failure != nil {
		return failure
	}
	if failure := u23Authorize(r, policies.UpdateS3Storage(storage)); failure != nil {
		return failure
	}

	var replacement *int64
	var target *models.S3Storage
	if move {
		form, err := r.Validate[u23MoveForm]()
		if err != nil {
			return web.Fail(err)
		}
		if form.StorageUUID == "" || form.StorageUUID == storage.UUID {
			u23Toast(r, u23ToastError, "No change. The backup is already using this storage.")

			return web.Back()
		}
		found, failure := u23Find(r, teamID, form.StorageUUID)
		if failure != nil {
			u23Toast(r, u23ToastError, "Storage not found.")

			return web.Back()
		}
		if failure := u23Authorize(r, policies.UpdateS3Storage(found)); failure != nil {
			return failure
		}
		target, replacement = found, &found.ID
	}

	kind := r.PathValue("kind")
	schedule, database, volume, err := u23FindSchedule(r, storage, kind, r.PathValue("schedule_uuid"))
	if db.IsNotFound(err) {
		return web.Abort(404)
	}
	if err != nil {
		return web.Fail(err)
	}
	changed, err := schedule.replace(r, storage.ID, replacement)
	if err != nil {
		return web.Fail(err)
	}

	if database != nil {
		attrs := map[string]any{"team_id": storage.TeamID, "backup_uuid": database.UUID, "changed_fields": changed}
		if ref, err := u23ResourceRef(r, database.DatabaseType, database.DatabaseID); err == nil && ref != nil {
			attrs["database_uuid"], attrs["database_name"] = ref.UUID, ref.Name
		}
		audit.LogRequest(r, "ui.database.backup_schedule_updated", attrs, "")
	}
	if volume != nil {
		attrs := map[string]any{"team_id": storage.TeamID, "backup_uuid": volume.UUID, "changed_fields": changed, "resource_type": "database"}
		if info, err := u23VolumeTarget(r, volume); err == nil && info != nil {
			attrs["storage_uuid"] = info.uuid
			if info.resource != nil {
				attrs["resource_type"], attrs["resource_uuid"], attrs["resource_name"] = info.resource.Kind, info.resource.UUID, info.resource.Name
			}
		}
		audit.LogRequest(r, "ui.volume_backup.schedule_set", attrs, "")
	}

	if move {
		u23Toast(r, u23ToastSuccess, "Backup moved to "+target.Name+".")
	} else {
		u23Toast(r, u23ToastSuccess, "Storage removed from the schedule.")
	}

	return web.Back()
}
