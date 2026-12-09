package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/internal/volumeops"
	"app/models"
	"app/notifications"
)

// VolumeBackupRecovery restarts the containers that an interrupted archive
// stopped and deletes a partial upload. It is the Go port of
// VolumeBackupRecoveryJob.
type VolumeBackupRecovery struct {
	ExecutionID int64
}

// JobOptions matches the PHP job: one attempt; the manager dispatches a retry
// once an unreachable server works again.
func (VolumeBackupRecovery) JobOptions() queue.Options {
	return queue.Options{Queue: "go-high", Tries: 1, Timeout: 120 * time.Second}
}

func (j VolumeBackupRecovery) Handle(ctx context.Context) error {
	execution, err := e19LoadExecution(ctx, j.ExecutionID)
	if err != nil {
		return fmt.Errorf("load volume backup execution %d: %w", j.ExecutionID, err)
	}

	backup, err := model.Find[models.ScheduledVolumeBackup](ctx, execution.ScheduledVolumeBackupID)
	if err != nil {
		return fmt.Errorf("load volume backup %d: %w", execution.ScheduledVolumeBackupID, err)
	}
	if backup.TeamID != 0 {
		if team, teamErr := model.Find[models.Team](ctx, backup.TeamID); teamErr == nil {
			backup.Team = &team
		}
	}

	state := volumeops.ExecutionState{
		Status:                 execution.Status,
		Message:                execution.Message,
		Size:                   execution.Size,
		Filename:               execution.Filename,
		StopRecoveryPending:    execution.StopRecoveryPending,
		S3CleanupPending:       execution.S3CleanupPending,
		LocalStorageDeleted:    execution.LocalStorageDeleted,
		RecoveryError:          execution.RecoveryError,
		RecoveryNeedsAttention: execution.RecoveryNeedsAttention,
	}
	engineExecution := volumeops.Execution{
		ID:                     execution.ID,
		UUID:                   execution.UUID,
		Filename:               execution.Filename,
		StopRecoveryPending:    execution.StopRecoveryPending,
		S3CleanupPending:       execution.S3CleanupPending,
		LocalStorageDeleted:    execution.LocalStorageDeleted,
		RecoveryError:          execution.RecoveryError,
		RecoveryNeedsAttention: execution.RecoveryNeedsAttention,
	}

	target, targetErr := e19LoadBackupTarget(ctx, &backup)
	if targetErr != nil {
		target = e19BackupTarget{ResourceName: "Unknown resource"}
	}

	replicas, err := e19ExecutionReplicas(ctx, execution.ID)
	if err != nil {
		return err
	}
	engineExecution.Replicas = replicas

	recovery := volumeops.RecoverySpec{
		Execution: &engineExecution,
		// The S3 copy is deleted by the storage port of E-18; until then the
		// cleanup keeps pending instead of claiming the copy is gone.
		DeleteS3: func(context.Context, volumeops.Execution, volumeops.Replica, string) error {
			return fmt.Errorf("the S3 destinations of a storage backup are not available yet")
		},
	}
	if target.ServerID != nil {
		server, serverErr := e19Server(ctx, *target.ServerID)
		if serverErr == nil {
			executor, execErr := e19ExecutorFor(server, 120*time.Second)
			if execErr == nil {
				recovery.Server = volumeops.Server{Name: server.Name, User: server.User, Available: true}
				recovery.Executor = executor
			}
		}
	}

	outcome := volumeops.RecoverWithBounds(ctx, recovery)
	state = outcome.State
	if err := e19StoreExecution(ctx, execution.ID, state); err != nil {
		return err
	}
	if err := e19MarkDeletedReplicas(ctx, outcome.DeletedReplicaIDs); err != nil {
		return err
	}

	if outcome.Notify && backup.Team != nil {
		info := notifications.VolumeBackupRecoveryFailed{
			ExecutionUUID:     execution.UUID,
			Reason:            notifications.VolumeBackupRecoveryFailureReason(outcome.FailedCategory),
			ResourceName:      target.ResourceName,
			TargetType:        target.Resource.TargetType,
			TargetName:        target.Resource.TargetName,
			URL:               notifications.E19ResourceURL(ctx, target.URLPath),
			ContainersStopped: state.StopRecoveryPending,
		}
		if err := notifications.Queue(ctx, backup.Team, info); err != nil {
			slog.ErrorContext(ctx, "send the volume backup recovery failure", "execution_id", execution.ID, "error", err)
		}
	}

	return nil
}

// e19ExecutionReplicas lists the S3 copies of an execution.
func e19ExecutionReplicas(ctx context.Context, executionID int64) ([]volumeops.Replica, error) {
	rows, err := model.Query[models.VolumeBackupS3Replica]().WhereEq("execution_id", executionID).Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the S3 copies of execution %d: %w", executionID, err)
	}

	replicas := make([]volumeops.Replica, 0, len(rows))
	for _, row := range rows {
		replica := volumeops.Replica{
			ID:               row.ID,
			S3Uploaded:       row.S3Uploaded,
			S3StorageDeleted: row.S3StorageDeleted,
		}
		if row.S3StorageID != nil {
			replica.S3StorageID = *row.S3StorageID
		}
		replicas = append(replicas, replica)
	}

	return replicas, nil
}

// e19MarkDeletedReplicas records that the cleanup removed the copy of the
// given replicas.
func e19MarkDeletedReplicas(ctx context.Context, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	if _, err := db.Table("volume_backup_s3_replicas").WhereIn("id", ids).
		Update(ctx, db.Values{"s3_storage_deleted": true}); err != nil {
		return fmt.Errorf("mark the deleted S3 copies: %w", err)
	}

	return nil
}
