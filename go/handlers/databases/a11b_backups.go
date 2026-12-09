package databases

// A-11b: the backup configurations that GET /api/v1/databases returns with each
// database.

import (
	"context"
	"fmt"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

// a11bBackupConfigs lists the backup schedules of one database, each with its
// latest execution and its S3 destinations.
func a11bBackupConfigs(ctx context.Context, teamID int64, database a11bDatabase, secrets bool) ([]any, error) {
	backups, err := model.Query[models.ScheduledDatabaseBackup]().
		WhereEq("team_id", teamID).
		WhereEq("database_type", database.Morph).
		WhereEq("database_id", database.ID).
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the backup schedules of database %s: %w", database.Row.UUID, err)
	}
	body := make([]any, 0, len(backups))
	for index := range backups {
		array, err := a11bBackupConfigArray(ctx, &backups[index], secrets)
		if err != nil {
			return nil, err
		}
		body = append(body, array)
	}

	return body, nil
}

// a11bBackupConfigArray is one schedule as the list endpoint reports it: the
// row, its latest execution, and the uuids of its S3 destinations.
func a11bBackupConfigArray(ctx context.Context, backup *models.ScheduledDatabaseBackup, secrets bool) (map[string]any, error) {
	array, err := a10PHPArray(backup)
	if err != nil {
		return nil, err
	}
	for _, key := range []string{"s3", "s3_storages", "latest_log", "team", "executions"} {
		delete(array, key)
	}
	array["database_backup_retention_max_storage_locally"] = backup.DatabaseBackupRetentionMaxStorageLocally.Float64()
	array["database_backup_retention_max_storage_s3"] = backup.DatabaseBackupRetentionMaxStorageS3.Float64()

	latest, err := a11bLatestExecution(ctx, backup.ID)
	if err != nil {
		return nil, err
	}
	if latest == nil {
		array["latest_log"] = nil
	} else {
		execution, err := a10PHPArray(latest)
		if err != nil {
			return nil, err
		}
		if !secrets {
			execution["message"] = nil
		}
		array["latest_log"] = execution
	}

	storages, err := backup.SelectedS3Storages(ctx)
	if err != nil {
		return nil, err
	}
	uuids := make([]string, 0, len(storages))
	for _, storage := range storages {
		uuids = append(uuids, storage.UUID)
	}
	array["s3_storage_uuids"] = uuids
	if backup.S3StorageID == nil {
		array["s3_storage_uuid"] = nil
	} else {
		storage, err := model.Find[models.S3Storage](ctx, *backup.S3StorageID)
		if db.IsNotFound(err) {
			array["s3_storage_uuid"] = nil
		} else if err != nil {
			return nil, fmt.Errorf("load S3 storage %d: %w", *backup.S3StorageID, err)
		} else {
			array["s3_storage_uuid"] = storage.UUID
		}
	}

	return array, nil
}

// a11bLatestExecution is the newest execution of a schedule.
func a11bLatestExecution(ctx context.Context, backupID int64) (*models.ScheduledDatabaseBackupExecution, error) {
	executions, err := model.Query[models.ScheduledDatabaseBackupExecution]().
		WhereEq("scheduled_database_backup_id", backupID).
		OrderByDesc("created_at").
		OrderByDesc("id").
		Limit(1).
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the latest execution of backup %d: %w", backupID, err)
	}
	if len(executions) == 0 {
		return nil, nil
	}

	return &executions[0], nil
}
