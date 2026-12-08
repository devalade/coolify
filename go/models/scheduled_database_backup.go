package models

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/numeric"
)

// ScheduledDatabaseBackup is a schedule that dumps a database. Its executions
// are the dumps that ran, and its S3 storages are the destinations that keep
// a copy.
type ScheduledDatabaseBackup struct {
	ID                                       int64           `json:"id"`
	Description                              *string         `json:"description"`
	UUID                                     string          `json:"uuid"`
	Enabled                                  bool            `json:"enabled" db:",default"`
	SaveS3                                   bool            `json:"save_s3" db:",default"`
	Frequency                                string          `json:"frequency"`
	DatabaseBackupRetentionAmountLocally     int32           `json:"database_backup_retention_amount_locally" db:",default"`
	DatabaseType                             string          `json:"database_type"`
	DatabaseID                               int64           `json:"database_id"`
	S3StorageID                              *int64          `json:"s3_storage_id"`
	TeamID                                   int64           `json:"team_id"`
	CreatedAt                                *time.Time      `json:"created_at"`
	UpdatedAt                                *time.Time      `json:"updated_at"`
	DatabasesToBackup                        *string         `json:"databases_to_backup"`
	DumpAll                                  bool            `json:"dump_all" db:",default"`
	DatabaseBackupRetentionDaysLocally       int32           `json:"database_backup_retention_days_locally" db:",default"`
	DatabaseBackupRetentionMaxStorageLocally numeric.Decimal `json:"database_backup_retention_max_storage_locally" db:",default"`
	DatabaseBackupRetentionAmountS3          int32           `json:"database_backup_retention_amount_s3" db:",default"`
	DatabaseBackupRetentionDaysS3            int32           `json:"database_backup_retention_days_s3" db:",default"`
	DatabaseBackupRetentionMaxStorageS3      numeric.Decimal `json:"database_backup_retention_max_storage_s3" db:",default"`
	Timeout                                  int32           `json:"timeout" db:",default"`
	DisableLocalBackup                       bool            `json:"disable_local_backup" db:",default"`
	MissingBackupNotificationDays            int32           `json:"missing_backup_notification_days" db:",default"`
	LastExecutionAt                          *time.Time      `json:"last_execution_at"`

	Team       *Team                              `json:"team,omitzero" model:"belongs_to"`
	LatestLog  *ScheduledDatabaseBackupExecution  `json:"latest_log,omitzero" model:"has_one,of_many=latest"`
	Executions []ScheduledDatabaseBackupExecution `json:"executions,omitzero" model:"has_many,scope=DatabaseBackupExecutionsNewestFirst"`
	S3         *S3Storage                         `json:"s3,omitzero" model:"belongs_to,foreign_key=s3_storage_id"`
	S3Storages []ScheduledDatabaseBackupS3Storage `json:"s3_storages,omitzero" model:"belongs_to_many,table=scheduled_database_backup_s3_storage,parent_column=scheduled_database_backup_id,related_column=s3_storage_id"`
}

// BackupS3StorageLink is the row of a backup schedule's storage pivot.
type BackupS3StorageLink struct {
	S3StorageID int64      `json:"s3_storage_id"`
	CreatedAt   *time.Time `json:"created_at"`
	UpdatedAt   *time.Time `json:"updated_at"`
}

// ScheduledDatabaseBackupS3Storage is one of the storages of a database
// backup schedule, with its pivot row.
type ScheduledDatabaseBackupS3Storage struct {
	S3Storage
	Join BackupS3StorageLink `json:"pivot" model:"join"`
}

// Creating gives the schedule its public id.
func (b *ScheduledDatabaseBackup) Creating(_ context.Context) error {
	b.UUID = ensurePublicID(b.UUID)

	return nil
}

// ScheduledDatabaseBackupsOfTeam lists the database backups of a team,
// newest first.
func ScheduledDatabaseBackupsOfTeam(teamID int64) func(*model.Builder[ScheduledDatabaseBackup]) *model.Builder[ScheduledDatabaseBackup] {
	return func(query *model.Builder[ScheduledDatabaseBackup]) *model.Builder[ScheduledDatabaseBackup] {
		return query.WhereEq("team_id", teamID).OrderByDesc("created_at")
	}
}

// DatabaseBackupsUsingS3Storage keeps the schedules that send a copy to the
// given storage, as a primary or a stored destination.
func DatabaseBackupsUsingS3Storage(storageID int64) func(*model.Builder[ScheduledDatabaseBackup]) *model.Builder[ScheduledDatabaseBackup] {
	return func(query *model.Builder[ScheduledDatabaseBackup]) *model.Builder[ScheduledDatabaseBackup] {
		return query.WhereGroup(func(group *model.Builder[ScheduledDatabaseBackup]) *model.Builder[ScheduledDatabaseBackup] {
			return group.WhereEq("s3_storage_id", storageID).
				OrWhereHas("s3_storages", func(related *model.Builder[ScheduledDatabaseBackupS3Storage]) *model.Builder[ScheduledDatabaseBackupS3Storage] {
					return related.WhereEq("id", storageID)
				})
		})
	}
}

// SelectedS3Storages are the destinations of the schedule, by name. The
// primary destination comes first. A schedule without pivot rows falls back to
// its primary storage column, which older clients write.
func (b *ScheduledDatabaseBackup) SelectedS3Storages(ctx context.Context) ([]S3Storage, error) {
	links, err := model.Related[ScheduledDatabaseBackupS3Storage](b, "s3_storages").OrderBy("name").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the storages of schedule %d: %w", b.ID, err)
	}
	stores := make([]S3Storage, 0, len(links))
	for _, link := range links {
		stores = append(stores, link.S3Storage)
	}
	if len(stores) == 0 {
		if b.S3 == nil && b.S3StorageID != nil {
			if err := model.Load(ctx, b, "s3"); err != nil {
				return nil, err
			}
		}
		if b.S3 == nil {
			return nil, nil
		}

		return []S3Storage{*b.S3}, nil
	}
	slices.SortStableFunc(stores, func(left, right S3Storage) int {
		return strings.Compare(left.Name, right.Name)
	})

	return m10PrimaryS3StorageFirst(stores, b.S3StorageID), nil
}

// SyncS3Storages replaces the destinations of the schedule. The current
// primary destination stays primary when it remains selected.
func (b *ScheduledDatabaseBackup) SyncS3Storages(ctx context.Context, storageIDs []int64) error {
	storageIDs = m10UniquePositive(storageIDs)
	if _, err := model.Sync(ctx, b, "s3_storages", storageIDs); err != nil {
		return fmt.Errorf("sync the storages of schedule %d: %w", b.ID, err)
	}
	var primary *int64
	if b.S3StorageID != nil && slices.Contains(storageIDs, *b.S3StorageID) {
		primary = b.S3StorageID
	} else if len(storageIDs) > 0 {
		primary = &storageIDs[0]
	}
	if b.ID == 0 {
		b.S3StorageID = primary

		return nil
	}
	values := db.Values{}
	if primary == nil {
		values["s3_storage_id"] = nil
	} else {
		values["s3_storage_id"] = *primary
	}

	return model.Update(ctx, b, values)
}

// CopyS3StoragesTo gives a cloned schedule the destinations of this one that
// belong to the clone's team.
func (b *ScheduledDatabaseBackup) CopyS3StoragesTo(ctx context.Context, copy *ScheduledDatabaseBackup) error {
	storageIDs, err := m10S3StorageIDsOfTeam(ctx, "scheduled_database_backup_s3_storage", "scheduled_database_backup_id", b.ID, copy.TeamID)
	if err != nil {
		return err
	}

	return copy.SyncS3Storages(ctx, storageIDs)
}

// NewS3StorageIDs are the given storages that are not a destination of the
// schedule yet. It reads the saved state, so call it before the schedule
// changes.
func (b *ScheduledDatabaseBackup) NewS3StorageIDs(ctx context.Context, storageIDs []int64) ([]int64, error) {
	current := []int64{}
	if b.ID != 0 {
		var err error
		current, err = m10S3StorageIDs(ctx, "scheduled_database_backup_s3_storage", "scheduled_database_backup_id", b.ID)
		if err != nil {
			return nil, err
		}
		if b.S3StorageID != nil {
			current = append(current, *b.S3StorageID)
		}
	}
	fresh := make([]int64, 0, len(storageIDs))
	for _, storageID := range m10UniquePositive(storageIDs) {
		if !slices.Contains(current, storageID) {
			fresh = append(fresh, storageID)
		}
	}

	return fresh, nil
}

// ExecutionsPaginated returns one page of the executions of the schedule,
// newest first, and the number of all of them.
func (b *ScheduledDatabaseBackup) ExecutionsPaginated(ctx context.Context, skip, take int) (int, []ScheduledDatabaseBackupExecution, error) {
	query := model.Related[ScheduledDatabaseBackupExecution](b, "executions").
		With("s3_replicas.s3").
		OrderByDesc("created_at")
	count, err := query.Count(ctx)
	if err != nil {
		return 0, nil, fmt.Errorf("count the executions of schedule %d: %w", b.ID, err)
	}
	executions, err := query.Offset(skip).Limit(take).Get(ctx)
	if err != nil {
		return 0, nil, fmt.Errorf("load the executions of schedule %d: %w", b.ID, err)
	}

	return count, executions, nil
}

// ActiveDatabaseNames are the database_name values that the next run of this
// schedule writes. When the schedule backs up the default database, the name
// of the newest execution stands for it.
//
// The database is the morph_to target, which M-16 resolves. Pass a
// *StandalonePostgresql, *StandaloneMysql, *StandaloneMariadb,
// *StandaloneMongodb, *StandaloneRedis, *ServiceDatabase or a
// *StandaloneSqlite. A StandaloneSqlite implements M10SQLiteBackupDatabase.
func (b *ScheduledDatabaseBackup) ActiveDatabaseNames(ctx context.Context, database any) ([]string, error) {
	if postgres, ok := database.(*StandalonePostgresql); ok && postgres.IsInstanceDatabase() {
		return []string{"coolify"}, nil
	}

	databaseType := m10BackupDatabaseType(database)
	databases := ""
	if b.DatabasesToBackup != nil {
		databases = *b.DatabasesToBackup
	}

	if strings.Contains(databaseType, "mongo") {
		names := []string{"*"}
		if strings.TrimSpace(databases) != "" {
			names = strings.Split(databases, "|")
		}
		active := make([]string, 0, len(names))
		for _, name := range names {
			name = strings.TrimSpace(name)
			if name == "*" {
				active = append(active, "all")
				continue
			}
			if before, _, found := strings.Cut(name, ":"); found {
				name = strings.TrimSpace(before)
			}
			if name != "" {
				active = append(active, name)
			}
		}

		return active, nil
	}

	if b.DumpAll && (strings.Contains(databaseType, "postgres") ||
		strings.Contains(databaseType, "mysql") ||
		strings.Contains(databaseType, "mariadb")) {
		return []string{"all"}, nil
	}

	if strings.TrimSpace(databases) == "" {
		if sqlite, ok := database.(M10SQLiteBackupDatabase); ok {
			if names := sqlite.BackupSQLiteDatabases(); names != nil {
				databases = *names
			}
		}
	}

	if strings.TrimSpace(databases) == "" {
		latest, err := model.Related[ScheduledDatabaseBackupExecution](b, "executions").
			WhereNotNull("database_name").
			OrderByDesc("created_at").
			First(ctx)
		if err != nil && !errors.As(err, new(*db.NotFoundError)) {
			return nil, fmt.Errorf("load the newest execution of schedule %d: %w", b.ID, err)
		}
		if err != nil || latest.DatabaseName == nil {
			return nil, nil
		}

		return []string{*latest.DatabaseName}, nil
	}

	active := make([]string, 0, 4)
	for _, name := range strings.Split(databases, ",") {
		if name = strings.TrimSpace(name); name != "" {
			active = append(active, name)
		}
	}

	return active, nil
}

// M10SQLiteBackupDatabase is the part of a StandaloneSqlite that a backup
// schedule reads. M-08 adds this method to that model.
type M10SQLiteBackupDatabase interface {
	BackupSQLiteDatabases() *string
}

// Server is the server that runs the database of the schedule, or nil when the
// database or its destination is missing. Pass the morph_to target, which M-16
// resolves.
func (b *ScheduledDatabaseBackup) Server(ctx context.Context, database any) (*Server, error) {
	switch target := database.(type) {
	case *ServiceDatabase:
		service, err := model.Query[Service]().With("server").Find(ctx, target.ServiceID)
		if err != nil {
			if errors.As(err, new(*db.NotFoundError)) {
				return nil, nil
			}
			return nil, fmt.Errorf("load the service of a database backup: %w", err)
		}
		return service.Server, nil
	case *StandalonePostgresql:
		return m10DestinationServer(ctx, target.DestinationType, target.DestinationID)
	case *StandaloneMysql:
		return m10DestinationServer(ctx, target.DestinationType, target.DestinationID)
	case *StandaloneMariadb:
		return m10DestinationServer(ctx, target.DestinationType, target.DestinationID)
	case *StandaloneMongodb:
		return m10DestinationServer(ctx, target.DestinationType, target.DestinationID)
	case *StandaloneRedis:
		return m10DestinationServer(ctx, target.DestinationType, target.DestinationID)
	}

	return nil, nil
}

// ScheduledDatabaseBackupExecution is one run of a database backup schedule.
type ScheduledDatabaseBackupExecution struct {
	ID                        int64      `json:"id"`
	UUID                      string     `json:"uuid"`
	Status                    string     `json:"status" db:",default"`
	Message                   *string    `json:"message"`
	Size                      *int64     `json:"size"`
	Filename                  *string    `json:"filename"`
	ScheduledDatabaseBackupID int64      `json:"scheduled_database_backup_id"`
	CreatedAt                 *time.Time `json:"created_at"`
	UpdatedAt                 *time.Time `json:"updated_at"`
	DatabaseName              *string    `json:"database_name"`
	FinishedAt                *time.Time `json:"finished_at"`
	LocalStorageDeleted       bool       `json:"local_storage_deleted" db:",default"`
	S3StorageDeleted          bool       `json:"s3_storage_deleted" db:",default"`
	S3Uploaded                *bool      `json:"s3_uploaded"`
	WorkerHost                *string    `json:"-"`

	ScheduledDatabaseBackup *ScheduledDatabaseBackup  `json:"scheduled_database_backup,omitzero" model:"belongs_to"`
	S3Replicas              []DatabaseBackupS3Replica `json:"s3_replicas,omitzero" model:"has_many,foreign_key=execution_id"`
}

// Creating gives the execution its public id, records the host that runs it,
// and stamps the schedule with this run, as the PHP created hook does. The
// hook runs in the insert transaction, so a failed insert does not touch the
// schedule.
func (e *ScheduledDatabaseBackupExecution) Creating(ctx context.Context) error {
	e.UUID = ensurePublicID(e.UUID)
	if e.WorkerHost == nil {
		host := m10Hostname()
		e.WorkerHost = &host
	}
	now := m10Now(ctx)
	if e.CreatedAt == nil {
		e.CreatedAt = &now
	}
	if e.UpdatedAt == nil {
		e.UpdatedAt = &now
	}
	if e.ScheduledDatabaseBackupID != 0 {
		if _, err := model.Query[ScheduledDatabaseBackup]().
			WhereEq("id", e.ScheduledDatabaseBackupID).
			Update(ctx, db.Values{"last_execution_at": now}); err != nil {
			return fmt.Errorf("stamp schedule %d with execution: %w", e.ScheduledDatabaseBackupID, err)
		}
	}

	return nil
}

// DatabaseBackupExecutionsNewestFirst orders the executions of a schedule.
func (ScheduledDatabaseBackupExecution) DatabaseBackupExecutionsNewestFirst(query *model.Builder[ScheduledDatabaseBackupExecution]) *model.Builder[ScheduledDatabaseBackupExecution] {
	return query.OrderByDesc("created_at")
}

// HasLiveS3Copies reports whether a destination still holds the file.
func (e *ScheduledDatabaseBackupExecution) HasLiveS3Copies(ctx context.Context) (bool, error) {
	return model.Related[DatabaseBackupS3Replica](e, "s3_replicas").
		WhereEq("s3_uploaded", true).
		WhereEq("s3_storage_deleted", false).
		Exists(ctx)
}

// IsDownloadable reports whether a local file or a live S3 copy is left.
func (e *ScheduledDatabaseBackupExecution) IsDownloadable(ctx context.Context) (bool, error) {
	if !e.LocalStorageDeleted {
		return true, nil
	}
	if e.S3Replicas == nil {
		if err := model.Load(ctx, e, "s3_replicas"); err != nil {
			return false, err
		}
	}
	for _, replica := range e.S3Replicas {
		if replica.S3Uploaded != nil && *replica.S3Uploaded && !replica.S3StorageDeleted {
			return true, nil
		}
	}

	return false, nil
}

// DeleteS3Copies deletes the backup file from every destination that still
// has a copy and writes the summary columns. remove is the storage delete of
// P-15.
func (e *ScheduledDatabaseBackupExecution) DeleteS3Copies(ctx context.Context, remove func(*S3Storage, string) error) error {
	replicas, err := model.Related[DatabaseBackupS3Replica](e, "s3_replicas").
		With("s3").
		WhereEq("s3_uploaded", true).
		WhereEq("s3_storage_deleted", false).
		Get(ctx)
	if err != nil {
		return fmt.Errorf("load the S3 copies of execution %d: %w", e.ID, err)
	}

	var failure error
	for i := range replicas {
		if replicas[i].S3 == nil {
			failure = errors.New("the S3 storage used by an existing backup is unavailable")
			break
		}
		if e.Filename != nil && *e.Filename != "" && remove != nil {
			if err := remove(replicas[i].S3, *e.Filename); err != nil {
				failure = err
				break
			}
		}
		if err := model.Update(ctx, &replicas[i], db.Values{"s3_storage_deleted": true}); err != nil {
			failure = err
			break
		}
	}
	refreshErr := e.RefreshS3Summary(ctx)
	if failure != nil {
		return failure
	}

	return refreshErr
}

// RefreshS3Summary writes the replica states to the summary columns: uploaded
// when every copy uploaded, deleted when every uploaded copy is deleted.
func (e *ScheduledDatabaseBackupExecution) RefreshS3Summary(ctx context.Context) error {
	replicas, err := model.Related[DatabaseBackupS3Replica](e, "s3_replicas").Get(ctx)
	if err != nil {
		return fmt.Errorf("load the S3 copies of execution %d: %w", e.ID, err)
	}
	if len(replicas) == 0 {
		return nil
	}
	uploaded := true
	liveUploads := 0
	deleted := true
	for _, replica := range replicas {
		isUploaded := replica.S3Uploaded != nil && *replica.S3Uploaded
		if !isUploaded {
			uploaded = false
			continue
		}
		liveUploads++
		if !replica.S3StorageDeleted {
			deleted = false
		}
	}

	return model.Update(ctx, e, db.Values{
		"s3_uploaded":        uploaded,
		"s3_storage_deleted": liveUploads > 0 && deleted,
	})
}

// DatabaseBackupExecutionsWithoutLiveS3Copies keeps the executions that have
// no S3 copy left to keep.
func DatabaseBackupExecutionsWithoutLiveS3Copies(query *model.Builder[ScheduledDatabaseBackupExecution]) *model.Builder[ScheduledDatabaseBackupExecution] {
	return query.WhereDoesntHave("s3_replicas", func(related *model.Builder[DatabaseBackupS3Replica]) *model.Builder[DatabaseBackupS3Replica] {
		return related.WhereEq("s3_uploaded", true).WhereEq("s3_storage_deleted", false)
	})
}

// DatabaseBackupS3Replica is the copy of one database backup execution in one
// S3 destination.
type DatabaseBackupS3Replica struct {
	ID               int64      `json:"id"`
	ExecutionID      int64      `json:"execution_id"`
	S3StorageID      *int64     `json:"s3_storage_id"`
	S3Uploaded       *bool      `json:"s3_uploaded"`
	S3StorageDeleted bool       `json:"s3_storage_deleted" db:",default"`
	Message          *string    `json:"message"`
	CreatedAt        *time.Time `json:"created_at"`
	UpdatedAt        *time.Time `json:"updated_at"`

	Execution *ScheduledDatabaseBackupExecution `json:"execution,omitzero" model:"belongs_to,foreign_key=execution_id"`
	S3        *S3Storage                        `json:"s3,omitzero" model:"belongs_to,foreign_key=s3_storage_id"`
}

// m10BackupDatabaseType is the type that a backup schedule checks for mongo,
// postgres, and sqlite names.
func m10BackupDatabaseType(database any) string {
	if service, ok := database.(*ServiceDatabase); ok {
		return service.DatabaseType()
	}
	if typed, ok := database.(interface{ Type() string }); ok {
		return typed.Type()
	}

	return ""
}

// m10DestinationServer resolves the server of a polymorphic destination until
// the morph map of M-16.
func m10DestinationServer(ctx context.Context, destinationType string, destinationID int64) (*Server, error) {
	var serverID int64
	switch destinationType {
	case `App\Models\StandaloneDocker`:
		destination, err := model.Find[StandaloneDocker](ctx, destinationID)
		if err != nil {
			if errors.As(err, new(*db.NotFoundError)) {
				return nil, nil
			}
			return nil, err
		}
		serverID = destination.ServerID
	case `App\Models\SwarmDocker`:
		destination, err := model.Find[SwarmDocker](ctx, destinationID)
		if err != nil {
			if errors.As(err, new(*db.NotFoundError)) {
				return nil, nil
			}
			return nil, err
		}
		serverID = destination.ServerID
	default:
		return nil, nil
	}

	server, err := model.Find[Server](ctx, serverID)
	if err != nil {
		if errors.As(err, new(*db.NotFoundError)) {
			return nil, nil
		}
		return nil, fmt.Errorf("load destination server %d: %w", serverID, err)
	}

	return &server, nil
}

// m10S3StorageIDs are the saved destinations of a schedule.
func m10S3StorageIDs(ctx context.Context, table, parentColumn string, parentID int64) ([]int64, error) {
	ids, err := db.Select[int64](ctx, "select s3_storage_id from "+table+" where "+parentColumn+" = ? order by id", parentID)

	return ids, err
}

func m10S3StorageIDsOfTeam(ctx context.Context, table, parentColumn string, parentID, teamID int64) ([]int64, error) {
	return db.Select[int64](ctx, "select s3_storages.id from s3_storages join "+table+
		" on "+table+".s3_storage_id = s3_storages.id where "+table+"."+parentColumn+" = ? and s3_storages.team_id = ? order by s3_storages.id",
		parentID, teamID)
}

// m10PrimaryS3StorageValues moves a schedule off a deleted storage: the
// current primary stays primary when a destination remains, else the first
// remaining destination takes over and S3 backups stop.
func m10PrimaryS3StorageValues(current *int64, saveS3 bool, remaining []int64) db.Values {
	values := db.Values{}
	var primary *int64
	if current != nil && slices.Contains(remaining, *current) {
		primary = current
	} else if len(remaining) > 0 {
		primary = &remaining[0]
	}
	if primary == nil {
		values["s3_storage_id"] = nil
		if saveS3 {
			values["save_s3"] = false
		}

		return values
	}
	values["s3_storage_id"] = *primary

	return values
}

func m10UniquePositive(values []int64) []int64 {
	unique := make([]int64, 0, len(values))
	for _, value := range values {
		if value != 0 && !slices.Contains(unique, value) {
			unique = append(unique, value)
		}
	}

	return unique
}

// m10PrimaryS3StorageFirst moves the primary destination to the front of a
// name-ordered list.
func m10PrimaryS3StorageFirst(stores []S3Storage, primaryID *int64) []S3Storage {
	if primaryID == nil {
		return stores
	}
	index := slices.IndexFunc(stores, func(storage S3Storage) bool { return storage.ID == *primaryID })
	if index <= 0 {
		return stores
	}
	primary := stores[index]
	copy(stores[1:index+1], stores[0:index])
	stores[0] = primary

	return stores
}

// m10MarkS3ReplicasDeleted marks the copies in a deleted storage and rewrites
// the summary of their execution, as the PHP deleting hook does.
func m10MarkS3ReplicasDeleted(ctx context.Context, storageID int64) error {
	replicas, err := model.Query[DatabaseBackupS3Replica]().
		With("execution").
		WhereEq("s3_storage_id", storageID).
		WhereEq("s3_storage_deleted", false).
		OrderBy("id").
		Get(ctx)
	if err != nil {
		return fmt.Errorf("load the database backup copies of storage %d: %w", storageID, err)
	}
	for i := range replicas {
		if err := model.Update(ctx, &replicas[i], db.Values{"s3_storage_deleted": true}); err != nil {
			return fmt.Errorf("mark database copy %d deleted: %w", replicas[i].ID, err)
		}
		if replicas[i].Execution == nil {
			continue
		}
		if err := replicas[i].Execution.RefreshS3Summary(ctx); err != nil {
			return err
		}
	}

	volumeReplicas, err := model.Query[VolumeBackupS3Replica]().
		With("execution").
		WhereEq("s3_storage_id", storageID).
		WhereEq("s3_storage_deleted", false).
		OrderBy("id").
		Get(ctx)
	if err != nil {
		return fmt.Errorf("load the volume backup copies of storage %d: %w", storageID, err)
	}
	for i := range volumeReplicas {
		if err := model.Update(ctx, &volumeReplicas[i], db.Values{"s3_storage_deleted": true}); err != nil {
			return fmt.Errorf("mark volume copy %d deleted: %w", volumeReplicas[i].ID, err)
		}
		if volumeReplicas[i].Execution == nil {
			continue
		}
		if err := volumeReplicas[i].Execution.RefreshS3Summary(ctx); err != nil {
			return err
		}
	}

	_, err = model.Query[ScheduledVolumeBackupExecution]().
		WhereEq("s3_cleanup_pending", true).
		WhereHas("s3_replicas", func(related *model.Builder[VolumeBackupS3Replica]) *model.Builder[VolumeBackupS3Replica] {
			return related.WhereEq("s3_storage_id", storageID)
		}).
		WhereDoesntHave("s3_replicas", func(related *model.Builder[VolumeBackupS3Replica]) *model.Builder[VolumeBackupS3Replica] {
			return related.WhereEq("s3_storage_deleted", false).WhereGroup(func(group *model.Builder[VolumeBackupS3Replica]) *model.Builder[VolumeBackupS3Replica] {
				return group.WhereNull("s3_uploaded").OrWhereEq("s3_uploaded", false)
			})
		}).
		Update(ctx, db.Values{"s3_cleanup_pending": false})
	if err != nil {
		return fmt.Errorf("close the volume recoveries of storage %d: %w", storageID, err)
	}

	return nil
}
