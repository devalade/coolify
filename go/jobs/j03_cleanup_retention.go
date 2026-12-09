package jobs

// J-03: the backup retention of removeOldBackups(), which
// CleanupInstanceStuffsJob enforces for every enabled database backup schedule.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/internal/backup"
	"app/internal/filedownload"
	"app/internal/remotefs"
	"app/internal/ssh"
	"app/models"
)

// j03RemoveOldBackups deletes the local files and the S3 copies outside the
// retention of the schedule, then the execution rows that keep neither.
func j03RemoveOldBackups(ctx context.Context, schedule *models.ScheduledDatabaseBackup) error {
	database, err := j03BackupDatabase(ctx, schedule)
	if err != nil {
		return err
	}
	activeNames, err := schedule.ActiveDatabaseNames(ctx, database)
	if err != nil {
		return err
	}

	localErr := j03DeleteOldBackupsLocally(ctx, schedule, database, activeNames)
	if schedule.SaveS3 {
		j03DeleteOldBackupsFromS3(ctx, schedule, activeNames)
	}

	if _, err := model.Query[models.ScheduledDatabaseBackupExecution]().
		Scope(models.DatabaseBackupExecutionsWithoutLiveS3Copies).
		WhereEq("scheduled_database_backup_id", schedule.ID).
		WhereEq("local_storage_deleted", true).
		Delete(ctx); err != nil {
		return fmt.Errorf("delete the expired executions of schedule %d: %w", schedule.ID, err)
	}

	return localErr
}

// j03DeleteOldBackupsLocally applies the local retention and marks the rows
// whose file it deleted.
func j03DeleteOldBackupsLocally(ctx context.Context, schedule *models.ScheduledDatabaseBackup, database any, activeNames []string) error {
	query := model.Query[models.ScheduledDatabaseBackupExecution]().
		WhereEq("scheduled_database_backup_id", schedule.ID).
		WhereEq("status", "success").
		WhereEq("local_storage_deleted", false).
		OrderByDesc("created_at").
		OrderByDesc("id")
	if schedule.DisableLocalBackup {
		query = query.WhereHas("s3_replicas", func(related *model.Builder[models.DatabaseBackupS3Replica]) *model.Builder[models.DatabaseBackupS3Replica] {
			return related.WhereEq("s3_uploaded", true).WhereEq("s3_storage_deleted", false)
		})
	}

	executions, err := query.Get(ctx)
	if err != nil {
		return fmt.Errorf("list the local backups of schedule %d: %w", schedule.ID, err)
	}

	server, err := schedule.Server(ctx, database)
	if err != nil {
		return err
	}
	if server == nil {
		return nil
	}
	transport, err := j03BackupTransport(ctx, server)
	if err != nil {
		return err
	}

	ids, err := backup.E18RemoveExpiredBackups(ctx, transport, j03ExecutionRecords(executions),
		schedule.DatabaseBackupRetentionAmountLocally,
		schedule.DatabaseBackupRetentionDaysLocally,
		schedule.DatabaseBackupRetentionMaxStorageLocally.Float64(),
		activeNames)
	if err != nil {
		return fmt.Errorf("delete the old local backups of schedule %d: %w", schedule.ID, err)
	}
	if len(ids) == 0 {
		return nil
	}

	if _, err := model.Query[models.ScheduledDatabaseBackupExecution]().
		WhereIn("id", ids).
		Update(ctx, db.Values{"local_storage_deleted": true}); err != nil {
		return fmt.Errorf("mark the old local backups of schedule %d deleted: %w", schedule.ID, err)
	}

	return nil
}

// j03DeleteOldBackupsFromS3 applies the S3 retention of each destination, as
// deleteOldBackupsFromS3() does.
func j03DeleteOldBackupsFromS3(ctx context.Context, schedule *models.ScheduledDatabaseBackup, activeNames []string) {
	replicas, err := model.Query[models.DatabaseBackupS3Replica]().
		With("s3").
		WhereEq("s3_uploaded", true).
		WhereEq("s3_storage_deleted", false).
		WhereHas("execution", func(related *model.Builder[models.ScheduledDatabaseBackupExecution]) *model.Builder[models.ScheduledDatabaseBackupExecution] {
			return related.WhereEq("scheduled_database_backup_id", schedule.ID).WhereEq("status", "success")
		}).
		OrderBy("id").
		Get(ctx)
	if err != nil {
		slog.WarnContext(ctx, "Failed to list the S3 backup copies", "backup_id", schedule.ID, "error", err)

		return
	}

	groups := map[int64][]models.DatabaseBackupS3Replica{}
	order := []int64{}
	for _, replica := range replicas {
		storageID := int64(0)
		if replica.S3StorageID != nil {
			storageID = *replica.S3StorageID
		}
		if _, ok := groups[storageID]; !ok {
			order = append(order, storageID)
		}
		groups[storageID] = append(groups[storageID], replica)
	}

	for _, storageID := range order {
		group := groups[storageID]
		if group[0].S3 == nil {
			for index := range group {
				j03MarkReplicaDeleted(ctx, &group[index])
			}

			continue
		}
		if err := j03DeleteS3Group(ctx, group, schedule, activeNames); err != nil {
			slog.WarnContext(ctx, "Failed to delete the old S3 backups", "backup_id", schedule.ID, "storage_id", storageID, "error", err)
		}
	}
}

func j03DeleteS3Group(ctx context.Context, group []models.DatabaseBackupS3Replica, schedule *models.ScheduledDatabaseBackup, activeNames []string) error {
	executionIDs := make([]int64, 0, len(group))
	for _, replica := range group {
		executionIDs = append(executionIDs, replica.ExecutionID)
	}
	executions, err := model.Query[models.ScheduledDatabaseBackupExecution]().
		WhereIn("id", executionIDs).
		WhereEq("status", "success").
		OrderByDesc("created_at").
		OrderByDesc("id").
		Get(ctx)
	if err != nil {
		return fmt.Errorf("list the executions of the S3 copies: %w", err)
	}

	expired := backup.E18ExecutionsOutsideRetention(j03ExecutionRecords(executions),
		schedule.DatabaseBackupRetentionAmountS3,
		schedule.DatabaseBackupRetentionDaysS3,
		schedule.DatabaseBackupRetentionMaxStorageS3.Float64(),
		activeNames)
	if len(expired) == 0 {
		return nil
	}

	storage := group[0].S3
	for _, execution := range expired {
		if execution.Filename != nil && *execution.Filename != "" {
			if err := j03RemoveStoredFile(ctx, storage, *execution.Filename); err != nil {
				return err
			}
		}
	}

	for _, execution := range expired {
		marked := false
		for index := range group {
			if group[index].ExecutionID != execution.ID {
				continue
			}
			if err := j03MarkReplicaDeleted(ctx, &group[index]); err != nil {
				return err
			}
			marked = true
		}
		if !marked {
			continue
		}
		execution := &models.ScheduledDatabaseBackupExecution{ID: execution.ID}
		if err := execution.RefreshS3Summary(ctx); err != nil {
			return err
		}
	}

	return nil
}

// j03MarkReplicaDeleted marks one copy as gone from its storage.
func j03MarkReplicaDeleted(ctx context.Context, replica *models.DatabaseBackupS3Replica) error {
	if err := model.Update(ctx, replica, db.Values{"s3_storage_deleted": true}); err != nil {
		return fmt.Errorf("mark the S3 copy %d deleted: %w", replica.ID, err)
	}
	execution := &models.ScheduledDatabaseBackupExecution{ID: replica.ExecutionID}
	if err := execution.RefreshS3Summary(ctx); err != nil {
		return err
	}

	return nil
}

// j03ExecutionRecords is the input of the retention calculation.
func j03ExecutionRecords(executions []models.ScheduledDatabaseBackupExecution) []backup.E18ExecutionRecord {
	records := make([]backup.E18ExecutionRecord, 0, len(executions))
	for _, execution := range executions {
		name := ""
		if execution.DatabaseName != nil {
			name = *execution.DatabaseName
		}
		size := int64(0)
		if execution.Size != nil {
			size = *execution.Size
		}
		createdAt := time.Time{}
		if execution.CreatedAt != nil {
			createdAt = *execution.CreatedAt
		}
		records = append(records, backup.E18ExecutionRecord{
			ID:           execution.ID,
			DatabaseName: name,
			CreatedAt:    createdAt,
			Size:         size,
			Filename:     execution.Filename,
		})
	}

	return records
}

// j03BackupTransport is the SSH transport of the server of a schedule.
func j03BackupTransport(ctx context.Context, server *models.Server) (backup.E18Transport, error) {
	if err := model.LoadMissing(ctx, server, "private_key"); err != nil {
		return nil, fmt.Errorf("load the private key of server %d: %w", server.ID, err)
	}
	keyPath, err := e15EnsureKeyFile(server)
	if err != nil {
		return nil, err
	}

	return backup.E18SSHTransport{
		Runner:  ssh.NewRunner(ssh.DefaultOptions()),
		Target:  e15SSHTarget(server, keyPath),
		Timeout: 30 * time.Minute,
	}, nil
}

// j03BackupDatabase is the morph_to target of the schedule.
func j03BackupDatabase(ctx context.Context, schedule *models.ScheduledDatabaseBackup) (any, error) {
	return j03FindMorphedModel(ctx, schedule.DatabaseType, schedule.DatabaseID)
}

// j03FindMorphedModel loads the model that a morph class name and id name.
func j03FindMorphedModel(ctx context.Context, morphName string, id int64) (any, error) {
	var modelValue any
	switch morphName {
	case models.StandalonePostgresqlMorphName:
		modelValue = &models.StandalonePostgresql{}
	case models.StandaloneMysqlMorphName:
		modelValue = &models.StandaloneMysql{}
	case models.StandaloneMariadbMorphName:
		modelValue = &models.StandaloneMariadb{}
	case models.StandaloneMongodbMorphName:
		modelValue = &models.StandaloneMongodb{}
	case models.StandaloneRedisMorphName:
		modelValue = &models.StandaloneRedis{}
	case models.StandaloneKeydbMorphName:
		modelValue = &models.StandaloneKeydb{}
	case models.StandaloneDragonflyMorphName:
		modelValue = &models.StandaloneDragonfly{}
	case models.StandaloneClickhouseMorphName:
		modelValue = &models.StandaloneClickhouse{}
	case models.StandaloneSqliteMorphName:
		modelValue = &models.StandaloneSqlite{}
	case models.ServiceDatabaseMorphName:
		modelValue = &models.ServiceDatabase{}
	default:
		return nil, nil
	}

	if err := j03LoadModel(ctx, modelValue, id); err != nil {
		if db.IsNotFound(err) {
			return nil, nil
		}

		return nil, fmt.Errorf("load %s %d: %w", morphName, id, err)
	}

	return modelValue, nil
}

// j03LoadModel fills a model value from its primary key.
func j03LoadModel(ctx context.Context, target any, id int64) error {
	switch typed := target.(type) {
	case *models.StandalonePostgresql:
		value, err := model.Find[models.StandalonePostgresql](ctx, id)
		*typed = value

		return err
	case *models.StandaloneMysql:
		value, err := model.Find[models.StandaloneMysql](ctx, id)
		*typed = value

		return err
	case *models.StandaloneMariadb:
		value, err := model.Find[models.StandaloneMariadb](ctx, id)
		*typed = value

		return err
	case *models.StandaloneMongodb:
		value, err := model.Find[models.StandaloneMongodb](ctx, id)
		*typed = value

		return err
	case *models.StandaloneRedis:
		value, err := model.Find[models.StandaloneRedis](ctx, id)
		*typed = value

		return err
	case *models.StandaloneKeydb:
		value, err := model.Find[models.StandaloneKeydb](ctx, id)
		*typed = value

		return err
	case *models.StandaloneDragonfly:
		value, err := model.Find[models.StandaloneDragonfly](ctx, id)
		*typed = value

		return err
	case *models.StandaloneClickhouse:
		value, err := model.Find[models.StandaloneClickhouse](ctx, id)
		*typed = value

		return err
	case *models.StandaloneSqlite:
		value, err := model.Find[models.StandaloneSqlite](ctx, id)
		*typed = value

		return err
	case *models.ServiceDatabase:
		value, err := model.Find[models.ServiceDatabase](ctx, id)
		*typed = value

		return err
	default:
		return errors.New("unknown backup database")
	}
}

// j03RemoveStoredFile deletes one backup file from its destination.
func j03RemoveStoredFile(ctx context.Context, storage *models.S3Storage, filename string) error {
	key := strings.TrimLeft(filename, "/")

	if storage.IsS3() {
		return filedownload.Delete(ctx, filedownload.HTTPClient(storage), storage, key)
	}

	basePath, err := storage.BasePath()
	if err != nil {
		return err
	}
	host, port := j03StorageEndpointHost(storage)

	switch storage.StorageType() {
	case models.BackupStorageSftp:
		privateKey := ""
		keyValue, err := storage.SftpPrivateKey(ctx)
		if err != nil {
			return err
		}
		if keyValue != nil && keyValue.PrivateKey != nil {
			privateKey = keyValue.PrivateKey.Value
		}
		filesystem := remotefs.NewSFTP(remotefs.SFTPOptions{
			Host:           host,
			Port:           port,
			Username:       storage.Key.Value,
			Password:       storage.Secret.Value,
			PrivateKey:     privateKey,
			PinnedHostKey:  strings.TrimSpace(j03StringValue(storage.SftpHostKey)),
			Root:           basePath,
			ConnectTimeout: 15 * time.Second,
			StallTimeout:   15 * time.Second,
		})
		defer func() { _ = filesystem.Close() }()

		return filesystem.Delete(ctx, key)
	case models.BackupStorageFtps:
		filesystem, err := remotefs.NewFTPS(remotefs.FTPSOptions{
			Host:           host,
			Port:           port,
			Username:       storage.Key.Value,
			Password:       storage.Secret.Value,
			Root:           basePath,
			ConnectTimeout: 15 * time.Second,
			RequestTimeout: 15 * time.Second,
			StallTimeout:   15 * time.Second,
		})
		if err != nil {
			return err
		}

		return filesystem.Delete(ctx, key)
	case models.BackupStorageWebdav:
		baseURL := j03StringValue(storage.Endpoint)
		if storage.Key.Value != "" {
			if parsed, parseErr := url.Parse(baseURL); parseErr == nil {
				parsed.User = url.UserPassword(storage.Key.Value, storage.Secret.Value)
				baseURL = parsed.String()
			}
		}
		filesystem, err := remotefs.NewWebDAV(remotefs.WebDAVOptions{BaseURL: baseURL})
		if err != nil {
			return err
		}

		return filesystem.Delete(ctx, key)
	default:
		return fmt.Errorf("the storage type %q is not known", storage.StorageType())
	}
}
