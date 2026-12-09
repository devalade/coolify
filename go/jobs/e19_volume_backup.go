package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/events"
	backupops "app/internal/backup"
	"app/internal/containerfiles"
	"app/internal/volumeops"
	"app/models"
	"app/notifications"
)

// e19ExecutionColumns are the execution columns that the jobs read. The
// stop_container_ids column is left out: M-10 types it as a list of integers,
// while the jobs store container id strings, so it is written through the
// query builder and never scanned.
var e19ExecutionColumns = []string{
	"id", "uuid", "scheduled_volume_backup_id", "s3_storage_id", "status", "message",
	"size", "filename", "stop_recovery_pending", "s3_cleanup_pending", "finished_at",
	"local_storage_deleted", "s3_storage_deleted", "s3_uploaded", "recovery_last_attempt_at",
	"recovery_error", "recovery_needs_attention", "created_at", "updated_at",
}

// e19LoadExecution reads one execution row without its container id column.
func e19LoadExecution(ctx context.Context, id int64) (models.ScheduledVolumeBackupExecution, error) {
	return db.Table("scheduled_volume_backup_executions").Select(e19ExecutionColumns...).
		WhereEq("id", id).First[models.ScheduledVolumeBackupExecution](ctx)
}

// e19StoreExecution writes the state that an operation returned.
func e19StoreExecution(ctx context.Context, id int64, state volumeops.ExecutionState) error {
	var containerIDs any
	if len(state.StopContainerIDs) > 0 {
		containerIDs = db.NewJSON(state.StopContainerIDs)
	}

	_, err := db.Table("scheduled_volume_backup_executions").WhereEq("id", id).Update(ctx, db.Values{
		"status":                   state.Status,
		"message":                  state.Message,
		"size":                     state.Size,
		"filename":                 state.Filename,
		"stop_container_ids":       containerIDs,
		"stop_recovery_pending":    state.StopRecoveryPending,
		"s3_cleanup_pending":       state.S3CleanupPending,
		"local_storage_deleted":    state.LocalStorageDeleted,
		"recovery_error":           state.RecoveryError,
		"recovery_needs_attention": state.RecoveryNeedsAttention,
	})
	if err != nil {
		return fmt.Errorf("store volume backup execution %d: %w", id, err)
	}

	return nil
}

// VolumeBackup archives a volume or directory and uploads it. It is the Go
// port of VolumeBackupJob.
type VolumeBackup struct {
	BackupID int64
}

// JobOptions matches the PHP job: one attempt and the timeout of the schedule.
func (VolumeBackup) JobOptions() queue.Options {
	return queue.Options{Queue: "go-high", Tries: 1, Timeout: models.DefaultVolumeBackupTimeout * time.Second}
}

func (j VolumeBackup) Handle(ctx context.Context) error {
	backup, err := model.Find[models.ScheduledVolumeBackup](ctx, j.BackupID)
	if err != nil {
		return fmt.Errorf("load volume backup %d: %w", j.BackupID, err)
	}
	if err := model.LoadMissing(ctx, &backup, "Team"); err != nil {
		return fmt.Errorf("load the team of volume backup %d: %w", backup.ID, err)
	}

	target, err := e19LoadBackupTarget(ctx, &backup)
	if err != nil {
		return fmt.Errorf("resolve volume backup %d: %w", backup.ID, err)
	}
	if backup.Team == nil || target.ServerID == nil {
		return errors.New("The storage backup resource, team, or server no longer exists.")
	}

	server, err := e19Server(ctx, *target.ServerID)
	if err != nil {
		return err
	}
	executor, err := e19ExecutorFor(server, time.Duration(backup.Timeout)*time.Second)
	if err != nil {
		return fmt.Errorf("open the server of volume backup %d: %w", backup.ID, err)
	}

	execution := models.ScheduledVolumeBackupExecution{
		ScheduledVolumeBackupID: backup.ID,
		S3StorageID:             backup.S3StorageID,
	}
	if err := model.Create(ctx, &execution); err != nil {
		return fmt.Errorf("create the execution of volume backup %d: %w", backup.ID, err)
	}
	teamID := backup.TeamID
	e19BackupCreated(ctx, teamID)
	spec, err := e19StoredBackupSpec(ctx, &backup, target, *server, executor, execution)
	if err != nil {
		return err
	}

	// The S3 destinations of a storage backup wait for the S3 upload port of
	// E-18; the local archive is still made and a warning says so.
	unportedUploads := backup.SaveS3
	spec.SaveS3 = false

	result, runErr := volumeops.Backup(ctx, spec)
	if runErr != nil {
		state := volumeops.BackupFailed(ctx, spec, result.State, runErr)
		if err := e19StoreExecution(ctx, execution.ID, state); err != nil {
			return err
		}
		e19BackupCreated(ctx, teamID)
		e19NotifyBackupFailure(ctx, &backup, target, runErr.Error())

		return runErr
	}

	state := result.State
	if unportedUploads {
		warning := "Storage upload failed: the S3 destinations of a storage backup are not available yet."
		state.Message = &warning
	}
	if err := e19StoreExecution(ctx, execution.ID, state); err != nil {
		return err
	}
	if err := e19MarkExpiredExecutions(ctx, backup.ID, result.ExpiredArchiveIDs); err != nil {
		slog.WarnContext(ctx, "volume backup retention cleanup failed", "backup_id", backup.ID, "error", err)
	}
	if err := e19DeleteExpiredExecutionRows(ctx, backup.ID); err != nil {
		slog.WarnContext(ctx, "volume backup retention cleanup failed", "backup_id", backup.ID, "error", err)
	}
	e19BackupCreated(ctx, teamID)

	warning := ""
	if state.Message != nil {
		warning = *state.Message
	}
	e19NotifyBackupSuccess(ctx, &backup, target, warning, unportedUploads)
	if warning == "" {
		e19NotifyIfRecovered(ctx, &backup, target)
	}

	return nil
}

// e19StoredBackupSpec builds the engine input of a schedule.
func e19StoredBackupSpec(ctx context.Context, backup *models.ScheduledVolumeBackup, target e19BackupTarget, server models.Server, executor volumeops.Executor, execution models.ScheduledVolumeBackupExecution) (volumeops.BackupSpec, error) {
	prior, err := e19LocalArchives(ctx, backup.ID)
	if err != nil {
		return volumeops.BackupSpec{}, err
	}

	helperImage := containerfiles.HelperImage() + ":" + containerfiles.HelperVersion(ctx)

	spec := volumeops.BackupSpec{
		Server: volumeops.Server{
			Name:      server.Name,
			User:      server.User,
			Available: true,
		},
		Executor:                 executor,
		Now:                      time.Now(),
		Timeout:                  time.Duration(backup.Timeout) * time.Second,
		BackupRoot:               "/data/coolify/backups",
		TeamName:                 backup.Team.Name,
		TeamID:                   backup.TeamID,
		HelperImage:              helperImage,
		CompressionCPUPercentage: e19CompressionPercentage(server),
		Resource:                 target.Resource,
		ExecutionUUID:            execution.UUID,
		StopDuringBackup:         backup.StopDuringBackup,
		SaveS3:                   backup.SaveS3,
		DisableLocalBackup:       backup.DisableLocalBackup,
		PriorArchives:            prior,
		Retention: volumeops.Retention{
			Amount:       int(backup.RetentionAmountLocally),
			Days:         int(backup.RetentionDaysLocally),
			MaxStorageGB: backup.RetentionMaxStorageLocally.Float64(),
		},
	}

	return spec, nil
}

// e19LocalArchives lists the successful executions that still have a local
// file, newest first, for the retention cleanup.
func e19LocalArchives(ctx context.Context, backupID int64) ([]volumeops.Archive, error) {
	rows, err := model.Query[models.ScheduledVolumeBackupExecution]().
		WhereEq("scheduled_volume_backup_id", backupID).
		WhereEq("status", "success").
		WhereEq("local_storage_deleted", false).
		OrderByDesc("created_at").
		OrderByDesc("id").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the local archives of schedule %d: %w", backupID, err)
	}

	archives := make([]volumeops.Archive, 0, len(rows))
	for _, row := range rows {
		created := time.Time{}
		if row.CreatedAt != nil {
			created = *row.CreatedAt
		}
		archives = append(archives, volumeops.Archive{
			ID:        row.ID,
			Filename:  row.Filename,
			CreatedAt: created,
			Size:      row.Size,
		})
	}

	return archives, nil
}

// e19MarkExpiredExecutions records that retention deleted the local file of
// the executions.
func e19MarkExpiredExecutions(ctx context.Context, backupID int64, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}

	_, err := db.Table("scheduled_volume_backup_executions").
		WhereEq("scheduled_volume_backup_id", backupID).
		WhereIn("id", ids).
		Update(ctx, db.Values{"local_storage_deleted": true})

	return err
}

// e19DeleteExpiredExecutionRows drops the executions whose local file is gone
// and that keep no live S3 copy, as the PHP job does at the end of a run.
func e19DeleteExpiredExecutionRows(ctx context.Context, backupID int64) error {
	rows, err := model.Query[models.ScheduledVolumeBackupExecution]().
		WhereEq("scheduled_volume_backup_id", backupID).
		WhereEq("local_storage_deleted", true).
		WhereEq("stop_recovery_pending", false).
		WhereEq("s3_cleanup_pending", false).
		Get(ctx)
	if err != nil {
		return err
	}

	for _, row := range rows {
		live, err := model.Query[models.VolumeBackupS3Replica]().
			WhereEq("execution_id", row.ID).
			WhereEq("s3_uploaded", true).
			WhereEq("s3_storage_deleted", false).
			Exists(ctx)
		if err != nil {
			return err
		}
		if live {
			continue
		}
		if _, err := model.Query[models.VolumeBackupS3Replica]().WhereEq("execution_id", row.ID).Delete(ctx); err != nil {
			return err
		}
		if _, err := model.Query[models.ScheduledVolumeBackupExecution]().WhereEq("id", row.ID).Delete(ctx); err != nil {
			return err
		}
	}

	return nil
}

// e19BackupInfo is what a volume backup notification shows.
func e19BackupInfo(ctx context.Context, backup *models.ScheduledVolumeBackup, target e19BackupTarget) notifications.VolumeBackupInfo {
	return notifications.VolumeBackupInfo{
		ID:                            backup.ID,
		UUID:                          backup.UUID,
		Frequency:                     backup.Frequency,
		MissingBackupNotificationDays: int(backup.MissingBackupNotificationDays),
		ResourceName:                  target.ResourceName,
		TargetType:                    target.Resource.TargetType,
		TargetName:                    target.Resource.TargetName,
		URL:                           notifications.E19ResourceURL(ctx, target.URLPath),
	}
}

// e19CompressionPercentage is the compressor share of the backup setting.
func e19CompressionPercentage(server models.Server) int {
	if server.Settings == nil {
		return backupops.CPUPercentage(0)
	}

	return backupops.CPUPercentage(int(server.Settings.BackupCompressionCPUPercentage))
}

// e19NotifyBackupSuccess tells the team that the run finished, with its
// warning when there is one.
func e19NotifyBackupSuccess(ctx context.Context, backup *models.ScheduledVolumeBackup, target e19BackupTarget, warning string, uploadFailed bool) {
	if backup.Team == nil {
		return
	}
	info := e19BackupInfo(ctx, backup, target)
	if err := notifications.Queue(ctx, backup.Team, notifications.VolumeBackupSucceeded{
		Backup:       info,
		Warning:      warning,
		UploadFailed: uploadFailed,
	}); err != nil {
		slog.ErrorContext(ctx, "send the volume backup result", "backup_id", backup.ID, "error", err)
	}
}

// e19NotifyBackupFailure tells the team that the run failed.
func e19NotifyBackupFailure(ctx context.Context, backup *models.ScheduledVolumeBackup, target e19BackupTarget, output string) {
	if backup.Team == nil {
		return
	}
	info := e19BackupInfo(ctx, backup, target)
	if err := notifications.Queue(ctx, backup.Team, notifications.VolumeBackupFailed{
		Backup: info,
		Output: output,
	}); err != nil {
		slog.ErrorContext(ctx, "send the volume backup failure", "backup_id", backup.ID, "error", err)
	}
}

// e19NotifyIfRecovered tells the team once that a backup that failed before
// works again.
func e19NotifyIfRecovered(ctx context.Context, backup *models.ScheduledVolumeBackup, target e19BackupTarget) {
	if backup.Team == nil {
		return
	}

	wasFailing, err := models.ReleaseNotification(ctx, `App\Models\ScheduledVolumeBackup`, backup.ID, notifications.VolumeBackupFailed{}.ThrottleName())
	if err != nil {
		slog.ErrorContext(ctx, "release the volume backup failure throttle", "backup_id", backup.ID, "error", err)
	}
	hadWarning, err := models.ReleaseNotification(ctx, `App\Models\ScheduledVolumeBackup`, backup.ID, notifications.VolumeBackupSucceeded{}.ThrottleName())
	if err != nil {
		slog.ErrorContext(ctx, "release the volume backup warning throttle", "backup_id", backup.ID, "error", err)
	}
	if !wasFailing && !hadWarning {
		return
	}

	if err := notifications.Queue(ctx, backup.Team, notifications.ScheduledJobRecovered{
		FailureEvent: "backup_failure",
		Title:        "Storage backup of " + target.Resource.TargetType + " " + target.Resource.TargetName + " works again.",
		WebhookEvent: "volume_backup_recovered",
		URL:          notifications.E19ResourceURL(ctx, target.URLPath),
		WebhookData:  map[string]any{"backup_uuid": backup.UUID},
	}); err != nil {
		slog.ErrorContext(ctx, "send the volume backup recovery notice", "backup_id", backup.ID, "error", err)
	}
}

// e19BackupCreated tells the team pages that a backup finished.
func e19BackupCreated(ctx context.Context, teamID int64) {
	if err := event.Dispatch(ctx, events.BackupCreated{TeamID: &teamID}); err != nil {
		slog.WarnContext(ctx, "broadcast the backup event", "team_id", teamID, "error", err)
	}
}
