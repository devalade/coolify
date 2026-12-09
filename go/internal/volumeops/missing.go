package volumeops

import "time"

// MissingBackup is what CheckMissingVolumeBackupsJob reads for one schedule.
type MissingBackup struct {
	ID          int64
	UUID        string
	Enabled     bool
	MissingDays int
	// CreatedAt is when the schedule was created; it counts as activity when
	// the schedule never ran.
	CreatedAt time.Time
	// LastExecutionAt is the creation time of the latest execution.
	LastExecutionAt *time.Time
	// TeamAvailable is false when the team row no longer exists.
	TeamAvailable bool
	// Channels are the notification channels the team enabled for
	// backup_failure.
	Channels []string
	// ServerTransferredAway is true when another Coolify instance backs up the
	// volumes of a transferred server.
	ServerTransferredAway bool
}

// MissingActivity returns the latest activity of the schedule: its newest
// execution, or its creation when it never ran.
func (b MissingBackup) MissingActivity() *time.Time {
	if b.LastExecutionAt != nil {
		activity := *b.LastExecutionAt

		return &activity
	}
	if b.CreatedAt.IsZero() {
		return nil
	}
	created := b.CreatedAt

	return &created
}

// ShouldNotifyMissing reports whether the schedule stayed silent for longer
// than its missing-backup window and the team can hear about it. It also
// returns the activity that the throttle uses as its period.
func ShouldNotifyMissing(backup MissingBackup, now time.Time) (time.Time, bool) {
	if !backup.Enabled || backup.MissingDays <= 0 || !backup.TeamAvailable {
		return time.Time{}, false
	}

	activity := backup.MissingActivity()
	if activity == nil {
		return time.Time{}, false
	}
	if activity.After(now.AddDate(0, 0, -backup.MissingDays)) {
		return time.Time{}, false
	}
	if len(backup.Channels) == 0 || backup.ServerTransferredAway {
		return time.Time{}, false
	}

	return *activity, true
}
