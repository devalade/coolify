package backup

import (
	"context"
	"time"
)

// E18ExecutionRecord is one row of a schedule's history that the retention
// reads. The caller passes only the successful executions that still have a
// local file.
type E18ExecutionRecord struct {
	ID           int64
	DatabaseName string
	CreatedAt    time.Time
	Size         int64
	Filename     *string
}

// E18ExecutionsOutsideRetention is backupExecutionsOutsideRetention(): the
// executions that the amount, the days or the storage limit lets expire. The
// slice is newest first. activeDatabaseNames nil means every database is still
// backed up; an empty non-nil slice means none is.
func E18ExecutionsOutsideRetention(executions []E18ExecutionRecord, amount, days int32, maxStorageGB float64, activeDatabaseNames []string) []E18ExecutionRecord {
	if len(executions) == 0 {
		return nil
	}
	isActive := func(name string) bool {
		if activeDatabaseNames == nil {
			return true
		}
		for _, active := range activeDatabaseNames {
			if active == name {
				return true
			}
		}

		return false
	}

	groupOrder := []string{}
	groups := map[string][]E18ExecutionRecord{}
	inactive := []E18ExecutionRecord{}
	for _, execution := range executions {
		if !isActive(execution.DatabaseName) {
			inactive = append(inactive, execution)

			continue
		}
		if _, ok := groups[execution.DatabaseName]; !ok {
			groupOrder = append(groupOrder, execution.DatabaseName)
		}
		groups[execution.DatabaseName] = append(groups[execution.DatabaseName], execution)
	}

	expired := []E18ExecutionRecord{}
	seen := map[int64]bool{}
	add := func(execution E18ExecutionRecord) {
		if seen[execution.ID] {
			return
		}
		seen[execution.ID] = true
		expired = append(expired, execution)
	}

	for _, name := range groupOrder {
		group := groups[name]
		if amount > 0 {
			for index := int(amount); index < len(group); index++ {
				add(group[index])
			}
		}
		if days > 0 {
			oldest := group[0].CreatedAt.UTC().AddDate(0, 0, -int(days))
			for _, execution := range group {
				if execution.CreatedAt.UTC().Before(oldest) {
					add(execution)
				}
			}
		}
	}

	if amount > 0 {
		for index := int(amount); index < len(executions); index++ {
			if !isActive(executions[index].DatabaseName) {
				add(executions[index])
			}
		}
	}
	if days > 0 {
		oldest := executions[0].CreatedAt.UTC().AddDate(0, 0, -int(days))
		for _, execution := range inactive {
			if execution.CreatedAt.UTC().Before(oldest) {
				add(execution)
			}
		}
	}

	if maxStorageGB > 0 {
		maxBytes := maxStorageGB * 1024 * 1024 * 1024
		newest := map[int64]bool{}
		for _, name := range groupOrder {
			newest[groups[name][0].ID] = true
		}
		total := int64(0)
		for _, execution := range executions {
			if newest[execution.ID] {
				continue
			}
			total += execution.Size
			if float64(total) > maxBytes {
				add(execution)
			}
		}
	}

	return expired
}

// E18RemoveExpiredBackups applies the local retention: it deletes the files of
// the expired executions and returns their ids, so the caller marks the rows.
func E18RemoveExpiredBackups(ctx context.Context, transport E18Transport, executions []E18ExecutionRecord, amount, days int32, maxStorageGB float64, activeDatabaseNames []string) ([]int64, error) {
	expired := E18ExecutionsOutsideRetention(executions, amount, days, maxStorageGB, activeDatabaseNames)
	files := make([]string, 0, len(expired))
	ids := make([]int64, 0, len(expired))
	for _, execution := range expired {
		if execution.Filename == nil || *execution.Filename == "" {
			continue
		}
		files = append(files, *execution.Filename)
		ids = append(ids, execution.ID)
	}
	if len(files) == 0 {
		return nil, nil
	}
	if err := e18DeleteLocalFiles(ctx, transport, files); err != nil {
		return nil, err
	}

	return ids, nil
}

// E18MissingSchedule is one enabled schedule that the missing-backup check
// considers. LastActivityAt is last_execution_at, else the newest execution,
// else the creation time.
type E18MissingSchedule struct {
	ID                            int64
	LastActivityAt                *time.Time
	CreatedAt                     *time.Time
	MissingBackupNotificationDays int32
	TeamExists                    bool
	HasBackupFailureChannels      bool
	ServerTransferredAway         bool
}

// E18MissingBackupSchedules is CheckMissingDatabaseBackupsJob without the
// query and the throttle: the schedules that have no backup activity for their
// configured number of days and should notify the team.
func E18MissingBackupSchedules(now time.Time, schedules []E18MissingSchedule) []E18MissingSchedule {
	due := []E18MissingSchedule{}
	for _, schedule := range schedules {
		if schedule.MissingBackupNotificationDays <= 0 {
			continue
		}
		lastActivity := schedule.LastActivityAt
		if lastActivity == nil {
			lastActivity = schedule.CreatedAt
		}
		if lastActivity == nil {
			continue
		}
		if lastActivity.After(now.AddDate(0, 0, -int(schedule.MissingBackupNotificationDays))) {
			continue
		}
		if !schedule.TeamExists {
			continue
		}
		if !schedule.HasBackupFailureChannels {
			continue
		}
		if schedule.ServerTransferredAway {
			continue
		}
		due = append(due, schedule)
	}

	return due
}
