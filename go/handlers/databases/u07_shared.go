package databases

// U-07: the backups and import screens of a standalone database. The loader
// reads the schedule list, the execution history, and the restore form of one
// database, as the Livewire components of App\Livewire\Project\Database do.

import (
	"context"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/models"
)

// U07ScheduleView is one backup schedule of the page.
type U07ScheduleView struct {
	UUID              string   `json:"uuid"`
	Frequency         string   `json:"frequency"`
	Enabled           bool     `json:"enabled"`
	SaveS3            bool     `json:"saveS3"`
	DisableLocal      bool     `json:"disableLocal"`
	DumpAll           bool     `json:"dumpAll"`
	DatabasesToBackup string   `json:"databasesToBackup"`
	Timeout           int32    `json:"timeout"`
	MissingDays       int32    `json:"missingDays"`
	AmountLocal       int32    `json:"amountLocal"`
	DaysLocal         int32    `json:"daysLocal"`
	MaxLocal          float64  `json:"maxLocal"`
	AmountS3          int32    `json:"amountS3"`
	DaysS3            int32    `json:"daysS3"`
	MaxS3             float64  `json:"maxS3"`
	S3StorageIDs      []int64  `json:"s3StorageIds"`
	S3Names           []string `json:"s3Names"`
	LatestStatus      string   `json:"latestStatus"`
	LatestRun         string   `json:"latestRun"`
	Executions        int      `json:"executions"`
	CanRun            bool     `json:"canRun"`
}

// U07Stats is the summary row of the page.
type U07Stats struct {
	Schedules  int `json:"schedules"`
	Enabled    int `json:"enabled"`
	Executions int `json:"executions"`
}

// U07ExecutionView is one backup execution in the history table.
type U07ExecutionView struct {
	ID           int64    `json:"id"`
	UUID         string   `json:"uuid"`
	Schedule     string   `json:"schedule"`
	DatabaseName string   `json:"databaseName"`
	Status       string   `json:"status"`
	Size         int64    `json:"size"`
	StartedAt    string   `json:"startedAt"`
	FinishedAt   string   `json:"finishedAt"`
	Message      string   `json:"message"`
	Filename     string   `json:"filename"`
	LocalDeleted bool     `json:"localDeleted"`
	S3Names      []string `json:"s3Names"`
	S3Tooltip    string   `json:"s3Tooltip"`
	HasLiveS3    bool     `json:"hasLiveS3"`
	Downloadable bool     `json:"downloadable"`
}

// U07ExecutionPage is the paginated history of one database.
type U07ExecutionPage struct {
	Items    []U07ExecutionView `json:"items"`
	Total    int                `json:"total"`
	PerPage  int                `json:"perPage"`
	Page     int                `json:"page"`
	LastPage int                `json:"lastPage"`
	Sort     string             `json:"sort"`
}

// U07StorageOption is one S3 storage of the schedule editor.
type U07StorageOption struct {
	ID     int64  `json:"id"`
	UUID   string `json:"uuid"`
	Name   string `json:"name"`
	Usable bool   `json:"usable"`
}

// U07ImportView is the restore form of the page.
type U07ImportView struct {
	Supported      bool     `json:"supported"`
	Running        bool     `json:"running"`
	DatabaseType   string   `json:"databaseType"`
	SQLiteFiles    []string `json:"sqliteFiles"`
	RestoreCommand string   `json:"restoreCommand"`
}

// U07PageProps are the props of the backups page.
type U07PageProps struct {
	Project     U06Project         `json:"project"`
	Environment U06Environment     `json:"environment"`
	Database    U06DatabaseSummary `json:"database"`
	Stats       U07Stats           `json:"stats"`
	Schedules   []U07ScheduleView  `json:"schedules"`
	Executions  U07ExecutionPage   `json:"executions"`
	Selected    *U07ScheduleView   `json:"selected"`
	Storages    []U07StorageOption `json:"storages"`
	Import      U07ImportView      `json:"import"`
	CanUpdate   bool               `json:"canUpdate"`
	CanManage   bool               `json:"canManage"`
	CanDelete   bool               `json:"canDelete"`
	Status      string             `json:"status"`
}

// u07BackupAvailable reports whether an engine has scheduled backups, as
// isBackupSolutionAvailable() does.
func u07BackupAvailable(database *u06Database) bool {
	return a11BackupSolutionAvailable(database.Type)
}

// u07Schedules lists the schedules of the database, newest first, with their
// latest run and execution count.
func u07Schedules(ctx context.Context, database *u06Database) ([]U07ScheduleView, error) {
	schedules, err := model.Query[models.ScheduledDatabaseBackup]().
		WhereEq("database_type", u06MorphOf(database.Type)).
		WhereEq("database_id", database.ID).
		OrderByDesc("created_at").
		OrderByDesc("id").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the backup schedules of database %s: %w", database.UUID, err)
	}

	views := make([]U07ScheduleView, 0, len(schedules))
	for index := range schedules {
		view, err := u07ScheduleView(ctx, &schedules[index])
		if err != nil {
			return nil, err
		}
		views = append(views, view)
	}

	return views, nil
}

// u07ScheduleView builds one row of the schedule table.
func u07ScheduleView(ctx context.Context, schedule *models.ScheduledDatabaseBackup) (U07ScheduleView, error) {
	executions, err := model.Query[models.ScheduledDatabaseBackupExecution]().
		WhereEq("scheduled_database_backup_id", schedule.ID).
		Count(ctx)
	if err != nil {
		return U07ScheduleView{}, fmt.Errorf("count the executions of schedule %d: %w", schedule.ID, err)
	}
	latest, err := model.Query[models.ScheduledDatabaseBackupExecution]().
		WhereEq("scheduled_database_backup_id", schedule.ID).
		OrderByDesc("created_at").
		OrderByDesc("id").
		First(ctx)
	latestStatus := ""
	latestRun := ""
	if db.IsNotFound(err) {
		latest = models.ScheduledDatabaseBackupExecution{}
	} else if err != nil {
		return U07ScheduleView{}, fmt.Errorf("load the latest execution of schedule %d: %w", schedule.ID, err)
	} else {
		latestStatus = latest.Status
		latestRun = u07Time(latest.FinishedAt)
	}

	storages, err := schedule.SelectedS3Storages(ctx)
	if err != nil {
		return U07ScheduleView{}, err
	}
	ids := make([]int64, 0, len(storages))
	names := make([]string, 0, len(storages))
	for _, storage := range storages {
		ids = append(ids, storage.ID)
		names = append(names, storage.Name)
	}

	return U07ScheduleView{
		UUID:              schedule.UUID,
		Frequency:         schedule.Frequency,
		Enabled:           schedule.Enabled,
		SaveS3:            schedule.SaveS3,
		DisableLocal:      schedule.DisableLocalBackup,
		DumpAll:           schedule.DumpAll,
		DatabasesToBackup: u06StringValue(schedule.DatabasesToBackup),
		Timeout:           schedule.Timeout,
		MissingDays:       schedule.MissingBackupNotificationDays,
		AmountLocal:       schedule.DatabaseBackupRetentionAmountLocally,
		DaysLocal:         schedule.DatabaseBackupRetentionDaysLocally,
		MaxLocal:          schedule.DatabaseBackupRetentionMaxStorageLocally.Float64(),
		AmountS3:          schedule.DatabaseBackupRetentionAmountS3,
		DaysS3:            schedule.DatabaseBackupRetentionDaysS3,
		MaxS3:             schedule.DatabaseBackupRetentionMaxStorageS3.Float64(),
		S3StorageIDs:      ids,
		S3Names:           names,
		LatestStatus:      latestStatus,
		LatestRun:         latestRun,
		Executions:        executions,
		CanRun:            true,
	}, nil
}

// u07Stats summarizes the schedules of the database.
func u07Stats(schedules []U07ScheduleView) U07Stats {
	stats := U07Stats{Schedules: len(schedules)}
	for _, schedule := range schedules {
		if schedule.Enabled {
			stats.Enabled++
		}
		stats.Executions += schedule.Executions
	}

	return stats
}

// u07ScheduleOf loads one schedule of the database by uuid.
func u07ScheduleOf(r *web.Request, database *u06Database, uuid string) (*models.ScheduledDatabaseBackup, *web.Response) {
	schedule, err := model.Query[models.ScheduledDatabaseBackup]().
		WhereEq("uuid", uuid).
		WhereEq("database_type", u06MorphOf(database.Type)).
		WhereEq("database_id", database.ID).
		First(r)
	if db.IsNotFound(err) {
		return nil, web.Abort(404)
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("load backup schedule %q: %w", uuid, err))
	}

	return &schedule, nil
}

// u07ExecutionsOfDatabase is the history of every schedule of the database.
func u07ExecutionsOfDatabase(ctx context.Context, database *u06Database) (*model.Builder[models.ScheduledDatabaseBackupExecution], error) {
	ids, err := model.Query[models.ScheduledDatabaseBackup]().
		WhereEq("database_type", u06MorphOf(database.Type)).
		WhereEq("database_id", database.ID).
		Pluck[int64](ctx, "id")
	if err != nil {
		return nil, fmt.Errorf("load the schedule ids of database %s: %w", database.UUID, err)
	}
	query := model.Query[models.ScheduledDatabaseBackupExecution]()
	if len(ids) == 0 {
		return query.WhereEq("id", -1), nil
	}

	return query.WhereIn("scheduled_database_backup_id", ids), nil
}

// u07ExecutionHistory returns one page of the executions of the database.
func u07ExecutionHistory(ctx context.Context, database *u06Database, page, perPage int, sort string) (U07ExecutionPage, error) {
	if perPage < 1 || perPage > 100 {
		perPage = 10
	}
	column, direction := u07Sort(sort)
	query, err := u07ExecutionsOfDatabase(ctx, database)
	if err != nil {
		return U07ExecutionPage{}, err
	}
	total, err := query.Count(ctx)
	if err != nil {
		return U07ExecutionPage{}, fmt.Errorf("count the executions of database %s: %w", database.UUID, err)
	}
	lastPage := max(1, (total+perPage-1)/perPage)
	if page < 1 {
		page = 1
	}
	if page > lastPage {
		page = lastPage
	}

	query, err = u07ExecutionsOfDatabase(ctx, database)
	if err != nil {
		return U07ExecutionPage{}, err
	}
	query = query.With("scheduled_database_backup").With("s3_replicas.s3")
	switch column {
	case "status":
		if direction == "asc" {
			query = query.OrderBy("status")
		} else {
			query = query.OrderByDesc("status")
		}
	case "size":
		query = query.OrderByRaw("CAST(NULLIF(size, '') AS BIGINT) " + direction)
	case "schedule":
		query = query.OrderByRaw("(select frequency from scheduled_database_backups where scheduled_database_backups.id = scheduled_database_backup_executions.scheduled_database_backup_id) " + direction)
	default:
		if direction == "asc" {
			query = query.OrderBy("created_at")
		} else {
			query = query.OrderByDesc("created_at")
		}
	}
	executions, err := query.OrderByDesc("id").Offset((page - 1) * perPage).Limit(perPage).Get(ctx)
	if err != nil {
		return U07ExecutionPage{}, fmt.Errorf("list the executions of database %s: %w", database.UUID, err)
	}

	teamID := u07TeamIDOf(ctx, database)
	items := make([]U07ExecutionView, 0, len(executions))
	for index := range executions {
		view, err := u07ExecutionView(ctx, &executions[index], teamID)
		if err != nil {
			return U07ExecutionPage{}, err
		}
		items = append(items, view)
	}

	return U07ExecutionPage{
		Items:    items,
		Total:    total,
		PerPage:  perPage,
		Page:     page,
		LastPage: lastPage,
		Sort:     column + "_" + direction,
	}, nil
}

// u07ExecutionView formats one execution.
func u07ExecutionView(ctx context.Context, execution *models.ScheduledDatabaseBackupExecution, teamID int64) (U07ExecutionView, error) {
	names := []string{}
	tooltipParts := []string{}
	hasLiveS3 := false
	for index := range execution.S3Replicas {
		replica := &execution.S3Replicas[index]
		if replica.S3 == nil || replica.S3.TeamID != teamID {
			names = append(names, "Unavailable")
			continue
		}
		names = append(names, replica.S3.Name)
		label := replica.S3.Name
		if replica.S3.IsS3() && replica.S3.Bucket != nil {
			label += " (bucket: " + *replica.S3.Bucket + ")"
		}
		tooltipParts = append(tooltipParts, label)
		if replica.S3Uploaded != nil && *replica.S3Uploaded && !replica.S3StorageDeleted {
			hasLiveS3 = true
		}
	}
	schedule := ""
	if execution.ScheduledDatabaseBackup != nil {
		schedule = execution.ScheduledDatabaseBackup.Frequency
	}
	file := u06StringValue(execution.Filename)
	tooltip := ""
	if len(tooltipParts) > 0 {
		tooltip = "S3 storage: " + strings.Join(tooltipParts, ", ")
	}
	size := int64(0)
	if execution.Size != nil {
		size = *execution.Size
	}

	return U07ExecutionView{
		ID:           execution.ID,
		UUID:         execution.UUID,
		Schedule:     schedule,
		DatabaseName: u06StringValue(execution.DatabaseName),
		Status:       execution.Status,
		Size:         size,
		StartedAt:    u07Time(execution.CreatedAt),
		FinishedAt:   u07Time(u07FinishedAt(execution)),
		Message:      u06StringValue(execution.Message),
		Filename:     file,
		LocalDeleted: execution.LocalStorageDeleted,
		S3Names:      names,
		S3Tooltip:    tooltip,
		HasLiveS3:    hasLiveS3,
		Downloadable: execution.Status == "success" && (!execution.LocalStorageDeleted || hasLiveS3),
	}, nil
}

// u07ExecutionOf loads one execution that belongs to the database.
func u07ExecutionOf(r *web.Request, database *u06Database, uuid string) (*models.ScheduledDatabaseBackupExecution, *web.Response) {
	ids, err := model.Query[models.ScheduledDatabaseBackup]().
		WhereEq("database_type", u06MorphOf(database.Type)).
		WhereEq("database_id", database.ID).
		Pluck[int64](r, "id")
	if err != nil {
		return nil, web.Fail(fmt.Errorf("load the schedule ids of database %s: %w", database.UUID, err))
	}
	if len(ids) == 0 {
		return nil, web.Abort(404)
	}
	execution, err := model.Query[models.ScheduledDatabaseBackupExecution]().
		WhereEq("uuid", uuid).
		WhereIn("scheduled_database_backup_id", ids).
		First(r)
	if db.IsNotFound(err) {
		return nil, web.Abort(404)
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("load backup execution %q: %w", uuid, err))
	}

	return &execution, nil
}

// u07Storages lists the S3 storages of the team, including the current
// destinations that are no longer usable.
func u07Storages(ctx context.Context, database *u06Database) ([]U07StorageOption, []models.S3Storage, error) {
	selected, err := model.Query[models.S3Storage]().
		WhereEq("team_id", u07TeamIDOf(ctx, database)).
		OrderBy("name").
		Get(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("list the S3 storages of database %s: %w", database.UUID, err)
	}

	options := make([]U07StorageOption, 0, len(selected))
	storages := make([]models.S3Storage, 0, len(selected))
	for index := range selected {
		storage := selected[index]
		if !storage.IsUsable && !u07UsedStorage(ctx, database, storage.ID) {
			continue
		}
		options = append(options, U07StorageOption{
			ID:     storage.ID,
			UUID:   storage.UUID,
			Name:   storage.Name,
			Usable: storage.IsUsable,
		})
		storages = append(storages, storage)
	}

	return options, storages, nil
}

// u07UsedStorage reports whether an existing schedule of the database already
// uses the storage.
func u07UsedStorage(ctx context.Context, database *u06Database, storageID int64) bool {
	ids, err := model.Query[models.ScheduledDatabaseBackup]().
		WhereEq("database_type", u06MorphOf(database.Type)).
		WhereEq("database_id", database.ID).
		Pluck[int64](ctx, "id")
	if err != nil || len(ids) == 0 {
		return false
	}
	exists, err := db.Table("scheduled_database_backup_s3_storage").
		Where("s3_storage_id", "=", storageID).
		WhereIn("scheduled_database_backup_id", ids).
		Exists(ctx)

	return err == nil && exists
}

// u07TeamIDOf is the team of the database, read through the environment and
// project.
func u07TeamIDOf(ctx context.Context, database *u06Database) int64 {
	environment, err := model.Query[models.Environment]().WhereEq("id", database.EnvironmentID).First(ctx)
	if err != nil {
		return 0
	}
	project, err := model.Query[models.Project]().WhereEq("id", environment.ProjectID).First(ctx)
	if err != nil {
		return 0
	}

	return project.TeamID
}

// u07Sort validates the sort parameter of the history table.
func u07Sort(sort string) (string, string) {
	column, direction, found := strings.Cut(sort, "_")
	if !found || (direction != "asc" && direction != "desc") {
		return "created_at", "desc"
	}
	switch column {
	case "schedule", "status", "size", "started":
		if column == "started" {
			column = "created_at"
		}

		return column, direction
	}

	return "created_at", "desc"
}

// u07Time formats an optional timestamp for the page.
func u07Time(value *time.Time) string {
	if value == nil {
		return ""
	}

	return value.Format("Jan 2, 2006 15:04")
}

func u07FinishedAt(execution *models.ScheduledDatabaseBackupExecution) *time.Time {
	if execution.FinishedAt != nil {
		return execution.FinishedAt
	}

	return execution.UpdatedAt
}
