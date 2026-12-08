package models

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/numeric"
)

// DefaultVolumeBackupTimeout is the timeout of a volume backup in seconds.
const DefaultVolumeBackupTimeout = 36000

// ScheduledVolumeBackup is a schedule that archives a persistent volume or a
// mounted directory. Its executions are the archives that ran.
type ScheduledVolumeBackup struct {
	ID                            int64           `json:"id"`
	UUID                          string          `json:"uuid"`
	BackupableType                string          `json:"backupable_type"`
	BackupableID                  int64           `json:"backupable_id"`
	TeamID                        int64           `json:"team_id"`
	S3StorageID                   *int64          `json:"s3_storage_id"`
	Frequency                     string          `json:"frequency"`
	Enabled                       bool            `json:"enabled" db:",default"`
	SaveS3                        bool            `json:"save_s3" db:",default"`
	DisableLocalBackup            bool            `json:"disable_local_backup" db:",default"`
	StopDuringBackup              bool            `json:"stop_during_backup" db:",default"`
	RetentionAmountLocally        int32           `json:"retention_amount_locally" db:",default"`
	RetentionDaysLocally          int32           `json:"retention_days_locally" db:",default"`
	RetentionMaxStorageLocally    numeric.Decimal `json:"retention_max_storage_locally" db:",default"`
	RetentionAmountS3             int32           `json:"retention_amount_s3" db:",default"`
	RetentionDaysS3               int32           `json:"retention_days_s3" db:",default"`
	RetentionMaxStorageS3         numeric.Decimal `json:"retention_max_storage_s3" db:",default"`
	Timeout                       int32           `json:"timeout" db:",default"`
	MissingBackupNotificationDays int32           `json:"missing_backup_notification_days" db:",default"`
	CreatedAt                     *time.Time      `json:"created_at"`
	UpdatedAt                     *time.Time      `json:"updated_at"`

	Team            *Team                            `json:"team,omitzero" model:"belongs_to"`
	S3              *S3Storage                       `json:"s3,omitzero" model:"belongs_to,foreign_key=s3_storage_id"`
	Executions      []ScheduledVolumeBackupExecution `json:"executions,omitzero" model:"has_many,scope=VolumeBackupExecutionsNewestFirst"`
	LatestExecution *ScheduledVolumeBackupExecution  `json:"latest_execution,omitzero" model:"has_one,of_many=latest"`
	S3Storages      []ScheduledVolumeBackupS3Storage `json:"s3_storages,omitzero" model:"belongs_to_many,table=scheduled_volume_backup_s3_storage,parent_column=scheduled_volume_backup_id,related_column=s3_storage_id"`
}

// ScheduledVolumeBackupS3Storage is one of the storages of a volume backup
// schedule, with its pivot row.
type ScheduledVolumeBackupS3Storage struct {
	S3Storage
	Join BackupS3StorageLink `json:"pivot" model:"join"`
}

// Creating gives the schedule its public id.
func (b *ScheduledVolumeBackup) Creating(_ context.Context) error {
	b.UUID = ensurePublicID(b.UUID)

	return nil
}

// ScheduledVolumeBackupsOfTeam lists the volume backups of a team.
func ScheduledVolumeBackupsOfTeam(teamID int64) func(*model.Builder[ScheduledVolumeBackup]) *model.Builder[ScheduledVolumeBackup] {
	return func(query *model.Builder[ScheduledVolumeBackup]) *model.Builder[ScheduledVolumeBackup] {
		return query.WhereEq("team_id", teamID).OrderByDesc("created_at")
	}
}

// VolumeBackupsUsingS3Storage keeps the schedules that send a copy to the
// given storage, as a primary or a stored destination.
func VolumeBackupsUsingS3Storage(storageID int64) func(*model.Builder[ScheduledVolumeBackup]) *model.Builder[ScheduledVolumeBackup] {
	return func(query *model.Builder[ScheduledVolumeBackup]) *model.Builder[ScheduledVolumeBackup] {
		return query.WhereGroup(func(group *model.Builder[ScheduledVolumeBackup]) *model.Builder[ScheduledVolumeBackup] {
			return group.WhereEq("s3_storage_id", storageID).
				OrWhereHas("s3_storages", func(related *model.Builder[ScheduledVolumeBackupS3Storage]) *model.Builder[ScheduledVolumeBackupS3Storage] {
					return related.WhereEq("id", storageID)
				})
		})
	}
}

// SelectedS3Storages are the destinations of the schedule, by name. The
// primary destination comes first.
func (b *ScheduledVolumeBackup) SelectedS3Storages(ctx context.Context) ([]S3Storage, error) {
	links, err := model.Related[ScheduledVolumeBackupS3Storage](b, "s3_storages").OrderBy("name").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the storages of volume schedule %d: %w", b.ID, err)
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

	return m10PrimaryS3StorageFirst(stores, b.S3StorageID), nil
}

// SyncS3Storages replaces the destinations of the schedule. The current
// primary destination stays primary when it remains selected.
func (b *ScheduledVolumeBackup) SyncS3Storages(ctx context.Context, storageIDs []int64) error {
	storageIDs = m10UniquePositive(storageIDs)
	if _, err := model.Sync(ctx, b, "s3_storages", storageIDs); err != nil {
		return fmt.Errorf("sync the storages of volume schedule %d: %w", b.ID, err)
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
func (b *ScheduledVolumeBackup) CopyS3StoragesTo(ctx context.Context, copy *ScheduledVolumeBackup) error {
	storageIDs, err := m10S3StorageIDsOfTeam(ctx, "scheduled_volume_backup_s3_storage", "scheduled_volume_backup_id", b.ID, copy.TeamID)
	if err != nil {
		return err
	}

	return copy.SyncS3Storages(ctx, storageIDs)
}

// NewS3StorageIDs are the given storages that are not a destination of the
// schedule yet.
func (b *ScheduledVolumeBackup) NewS3StorageIDs(ctx context.Context, storageIDs []int64) ([]int64, error) {
	current := []int64{}
	if b.ID != 0 {
		var err error
		current, err = m10S3StorageIDs(ctx, "scheduled_volume_backup_s3_storage", "scheduled_volume_backup_id", b.ID)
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

// TargetType is what the schedule backs up: a mounted directory or a
// persistent volume. It reads the stored morph name, which M-16 resolves to a
// LocalFileVolume or a LocalPersistentVolume.
func (b *ScheduledVolumeBackup) TargetType() string {
	if b.BackupableType == `App\Models\LocalFileVolume` {
		return "Directory"
	}

	return "Volume"
}

// ScheduledVolumeBackupExecution is one run of a volume backup schedule.
type ScheduledVolumeBackupExecution struct {
	ID                      int64             `json:"id"`
	UUID                    string            `json:"uuid"`
	ScheduledVolumeBackupID int64             `json:"scheduled_volume_backup_id"`
	S3StorageID             *int64            `json:"s3_storage_id"`
	Status                  string            `json:"status" db:",default"`
	Message                 *string           `json:"message"`
	Size                    int64             `json:"size" db:",default"`
	Filename                *string           `json:"filename"`
	StopContainerIDs        *db.JSON[[]int64] `json:"stop_container_ids" db:"stop_container_ids"`
	StopRecoveryPending     bool              `json:"stop_recovery_pending" db:",default"`
	S3CleanupPending        bool              `json:"s3_cleanup_pending" db:",default"`
	FinishedAt              *time.Time        `json:"finished_at"`
	LocalStorageDeleted     bool              `json:"local_storage_deleted" db:",default"`
	S3StorageDeleted        bool              `json:"s3_storage_deleted" db:",default"`
	S3Uploaded              *bool             `json:"s3_uploaded"`
	CreatedAt               *time.Time        `json:"created_at"`
	UpdatedAt               *time.Time        `json:"updated_at"`
	RecoveryLastAttemptAt   *time.Time        `json:"recovery_last_attempt_at"`
	RecoveryError           *string           `json:"recovery_error"`
	RecoveryNeedsAttention  bool              `json:"recovery_needs_attention" db:",default"`
	WorkerHost              *string           `json:"-"`

	ScheduledVolumeBackup *ScheduledVolumeBackup  `json:"scheduled_volume_backup,omitzero" model:"belongs_to"`
	S3                    *S3Storage              `json:"s3,omitzero" model:"belongs_to,foreign_key=s3_storage_id"`
	S3Replicas            []VolumeBackupS3Replica `json:"s3_replicas,omitzero" model:"has_many,foreign_key=execution_id"`
}

// Creating gives the execution its public id and records the host that runs
// it, as the PHP creating hook does.
func (e *ScheduledVolumeBackupExecution) Creating(_ context.Context) error {
	e.UUID = ensurePublicID(e.UUID)
	if e.WorkerHost == nil {
		host := m10Hostname()
		e.WorkerHost = &host
	}

	return nil
}

// VolumeBackupExecutionsNewestFirst orders the executions of a schedule.
func (ScheduledVolumeBackupExecution) VolumeBackupExecutionsNewestFirst(query *model.Builder[ScheduledVolumeBackupExecution]) *model.Builder[ScheduledVolumeBackupExecution] {
	return query.OrderByDesc("created_at")
}

// HasPendingRecovery reports whether a stopped container or an S3 cleanup
// still waits.
func (e *ScheduledVolumeBackupExecution) HasPendingRecovery() bool {
	return e.StopRecoveryPending || e.S3CleanupPending
}

// HasLiveS3Copies reports whether a destination still holds the file.
func (e *ScheduledVolumeBackupExecution) HasLiveS3Copies(ctx context.Context) (bool, error) {
	return model.Related[VolumeBackupS3Replica](e, "s3_replicas").
		WhereEq("s3_uploaded", true).
		WhereEq("s3_storage_deleted", false).
		Exists(ctx)
}

// IsDownloadable reports whether a local file or a live S3 copy is left.
func (e *ScheduledVolumeBackupExecution) IsDownloadable(ctx context.Context) (bool, error) {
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
func (e *ScheduledVolumeBackupExecution) DeleteS3Copies(ctx context.Context, remove func(*S3Storage, string) error) error {
	replicas, err := model.Related[VolumeBackupS3Replica](e, "s3_replicas").
		With("s3").
		WhereEq("s3_uploaded", true).
		WhereEq("s3_storage_deleted", false).
		Get(ctx)
	if err != nil {
		return fmt.Errorf("load the S3 copies of volume execution %d: %w", e.ID, err)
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

// RefreshS3Summary writes the replica states to the summary columns.
func (e *ScheduledVolumeBackupExecution) RefreshS3Summary(ctx context.Context) error {
	replicas, err := model.Related[VolumeBackupS3Replica](e, "s3_replicas").Get(ctx)
	if err != nil {
		return fmt.Errorf("load the S3 copies of volume execution %d: %w", e.ID, err)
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

// VolumeBackupExecutionsWithoutLiveS3Copies keeps the executions that have no
// S3 copy left to keep.
func VolumeBackupExecutionsWithoutLiveS3Copies(query *model.Builder[ScheduledVolumeBackupExecution]) *model.Builder[ScheduledVolumeBackupExecution] {
	return query.WhereDoesntHave("s3_replicas", func(related *model.Builder[VolumeBackupS3Replica]) *model.Builder[VolumeBackupS3Replica] {
		return related.WhereEq("s3_uploaded", true).WhereEq("s3_storage_deleted", false)
	})
}

// VolumeBackupS3Replica is the copy of one volume or directory backup
// execution in one S3 destination.
type VolumeBackupS3Replica struct {
	ID               int64      `json:"id"`
	ExecutionID      int64      `json:"execution_id"`
	S3StorageID      *int64     `json:"s3_storage_id"`
	S3Uploaded       *bool      `json:"s3_uploaded"`
	S3StorageDeleted bool       `json:"s3_storage_deleted" db:",default"`
	Message          *string    `json:"message"`
	CreatedAt        *time.Time `json:"created_at"`
	UpdatedAt        *time.Time `json:"updated_at"`

	Execution *ScheduledVolumeBackupExecution `json:"execution,omitzero" model:"belongs_to,foreign_key=execution_id"`
	S3        *S3Storage                      `json:"s3,omitzero" model:"belongs_to,foreign_key=s3_storage_id"`
}

func m10Now(ctx context.Context) time.Time {
	return date.Now(ctx).UTC().Truncate(time.Second)
}

// m10Hostname is the host that an execution records.
func m10Hostname() string {
	host, err := os.Hostname()
	if err != nil {
		return ""
	}

	return host
}
