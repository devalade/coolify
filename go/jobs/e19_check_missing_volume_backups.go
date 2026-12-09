package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/internal/volumeops"
	"app/models"
	"app/notifications"
)

// CheckMissingVolumeBackups tells a team when an enabled storage backup has
// produced no execution within its window. It is the Go port of
// CheckMissingVolumeBackupsJob.
type CheckMissingVolumeBackups struct{}

func (CheckMissingVolumeBackups) JobOptions() queue.Options {
	return queue.Options{Queue: "go-high", Tries: 1, Timeout: 1800 * time.Second}
}

func (j CheckMissingVolumeBackups) Handle(ctx context.Context) error {
	backups, err := model.Query[models.ScheduledVolumeBackup]().
		WhereEq("enabled", true).
		Where("missing_backup_notification_days", ">", 0).
		OrderBy("id").
		Get(ctx)
	if err != nil {
		return fmt.Errorf("load the enabled volume backups: %w", err)
	}

	for i := range backups {
		if err := j.e19NotifyIfMissing(ctx, &backups[i]); err != nil {
			slog.WarnContext(ctx, "check the missing volume backup", "backup_id", backups[i].ID, "error", err)
		}
	}

	return nil
}

func (j CheckMissingVolumeBackups) e19NotifyIfMissing(ctx context.Context, backup *models.ScheduledVolumeBackup) error {
	record := volumeops.MissingBackup{
		ID:            backup.ID,
		UUID:          backup.UUID,
		Enabled:       backup.Enabled,
		MissingDays:   int(backup.MissingBackupNotificationDays),
		TeamAvailable: true,
	}
	if backup.CreatedAt != nil {
		record.CreatedAt = *backup.CreatedAt
	}

	latest, err := model.Query[models.ScheduledVolumeBackupExecution]().
		WhereEq("scheduled_volume_backup_id", backup.ID).
		OrderByDesc("created_at").
		OrderByDesc("id").
		First(ctx)
	if err == nil && latest.CreatedAt != nil {
		record.LastExecutionAt = latest.CreatedAt
	}

	// Another Coolify instance backs up the volumes of a transferred server.
	if target, targetErr := e19LoadBackupTarget(ctx, backup); targetErr == nil && target.ServerID != nil {
		if server, serverErr := e19Server(ctx, *target.ServerID); serverErr == nil && server.IsTransferredAway() {
			return nil
		}
	}

	team, err := model.Find[models.Team](ctx, backup.TeamID)
	if err != nil {
		slog.WarnContext(ctx, "cannot send the missing volume backup notification", "backup_id", backup.ID, "error", err)

		return nil
	}

	settings, err := models.LoadTeamNotificationSettings(ctx, team.ID)
	if err != nil {
		return err
	}
	for _, channel := range settings.EnabledChannels("backup_failure") {
		record.Channels = append(record.Channels, string(channel))
	}

	activity, missing := volumeops.ShouldNotifyMissing(record, time.Now())
	if !missing {
		return nil
	}

	target, targetErr := e19LoadBackupTarget(ctx, backup)
	if targetErr != nil {
		target = e19BackupTarget{ResourceName: "Unknown resource"}
	}

	var lastExecutionAt *time.Time
	if record.LastExecutionAt != nil {
		value := *record.LastExecutionAt
		lastExecutionAt = &value
	}

	_, err = models.SendNotificationOnce(ctx, `App\Models\ScheduledVolumeBackup`, backup.ID,
		`App\Notifications\VolumeBackup\BackupMissing`, &activity, func() error {
			return notifications.Queue(ctx, &team, notifications.VolumeBackupMissing{
				Backup:          e19BackupInfo(ctx, backup, target),
				LastExecutionAt: lastExecutionAt,
			})
		})

	return err
}
