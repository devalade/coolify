package jobs

// E-18b: the queue job around internal/backup.RunDatabaseBackup. It is the Go
// port of DatabaseBackupJob: it resolves the schedule, its database and its
// server, runs the engine, and records one scheduled_database_backup_executions
// row per dump with its replicas and notifications.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/str"

	"app/events"
	backupops "app/internal/backup"
	"app/internal/containerfiles"
	"app/internal/scheduledjobs"
	"app/internal/ssh"
	"app/models"
	"app/notifications"
)

// e18bWorkerTimeoutMargin is DatabaseBackupJob::WORKER_TIMEOUT_MARGIN_SECONDS:
// the run fails inside Handle before the worker kills it.
const e18bWorkerTimeoutMargin = 120 * time.Second

// e18bBackupMorph is the class name that PHP stores as the subject of a
// database backup notification throttle.
const e18bBackupMorph = `App\Models\ScheduledDatabaseBackup`

// e18bContainerName is ValidationPatterns::isValidContainerName().
var e18bContainerName = regexp.MustCompile(`\A[a-zA-Z0-9][a-zA-Z0-9._-]*\z`)

// DatabaseBackup dumps the databases of one backup schedule and uploads each
// dump to the destinations of the schedule. It is the Go port of
// DatabaseBackupJob.
type DatabaseBackup struct {
	BackupID int64
	// Timeout is the timeout of the schedule in seconds, carried in the
	// payload because JobOptions cannot read the row.
	Timeout int32
	// OccurrenceUUID is the scheduled_job_deliveries row of this run, empty
	// when the schedule runs from the UI or a manual dispatch.
	OccurrenceUUID string
	// BeforeUpdate marks the backup that UpdateCoolify runs before an update.
	BeforeUpdate bool
	// Exec is the remote transport. A worker leaves it nil and gets SSH.
	Exec backupops.E18Transport `json:"-"`
}

// NewDatabaseBackup builds the job of one schedule run.
func NewDatabaseBackup(backup *models.ScheduledDatabaseBackup, occurrenceUUID string) DatabaseBackup {
	return DatabaseBackup{BackupID: backup.ID, Timeout: backup.Timeout, OccurrenceUUID: occurrenceUUID}
}

// JobOptions matches the PHP job: one attempt and the timeout of the schedule
// plus the worker margin.
func (j DatabaseBackup) JobOptions() queue.Options {
	return queue.Options{Queue: "go-high", Tries: 1, Timeout: j.timeout() + e18bWorkerTimeoutMargin}
}

// timeout is the timeout of the schedule, an hour when it has none.
func (j DatabaseBackup) timeout() time.Duration {
	if j.Timeout > 0 {
		return time.Duration(j.Timeout) * time.Second
	}

	return time.Hour
}

// e18bTransport opens the remote transport of a backup run. Tests replace it
// with a fake, so no server is needed to prove that a run writes its rows.
var e18bTransport = func(server *models.Server, timeout time.Duration) (backupops.E18Transport, error) {
	keyPath, err := e15EnsureKeyFile(server)
	if err != nil {
		return nil, err
	}

	return backupops.E18SSHTransport{
		Runner:  ssh.NewRunner(ssh.DefaultOptions()),
		Target:  e15SSHTarget(server, keyPath),
		Timeout: timeout,
	}, nil
}

// Handle runs the schedule while it holds the schedule's overlap lock.
func (j DatabaseBackup) Handle(ctx context.Context) error {
	service := e18bDeliveryService()
	ran, err := service.WithoutOverlapping(ctx, "database-backup-"+strconv.FormatInt(j.BackupID, 10), j.OccurrenceUUID, j.timeout()+300*time.Second, j.run)
	if !ran && err == nil {
		return nil
	}

	return err
}

func (j DatabaseBackup) run(ctx context.Context) (err error) {
	service := e18bDeliveryService()
	if j.OccurrenceUUID != "" {
		claimed, claimErr := service.Claim(ctx, j.OccurrenceUUID, j.OccurrenceUUID)
		if claimErr != nil {
			return claimErr
		}
		if !claimed {
			return nil
		}
	}

	failed := false
	defer func() {
		if err == nil && !failed && j.OccurrenceUUID != "" {
			if completeErr := service.Complete(ctx, j.OccurrenceUUID, j.OccurrenceUUID); completeErr != nil {
				slog.ErrorContext(ctx, "complete the database backup occurrence", "occurrence_uuid", j.OccurrenceUUID, "error", completeErr)
			}
		}
	}()

	backup, err := model.Find[models.ScheduledDatabaseBackup](ctx, j.BackupID)
	if err != nil {
		return fmt.Errorf("load database backup %d: %w", j.BackupID, err)
	}
	if err := model.LoadMissing(ctx, &backup, "team"); err != nil {
		return fmt.Errorf("load the team of database backup %d: %w", backup.ID, err)
	}
	if backup.Team == nil {
		e18bLogSkip(ctx, &backup, "team_not_found", nil)
		if deleteErr := model.Delete(ctx, &backup); deleteErr != nil {
			return fmt.Errorf("delete database backup %d without a team: %w", backup.ID, deleteErr)
		}

		return nil
	}
	team := backup.Team
	e18bBackupCreated(ctx, team.ID)

	resource, err := e18bResolve(ctx, &backup)
	if err != nil {
		return err
	}
	if resource.database == nil {
		return errors.New("Database not found?!")
	}
	if resource.server == nil {
		return errors.New("Server not found?!")
	}

	e18bMarkStaleExecutionsFailed(ctx, &backup)

	status := resource.status
	if !strings.HasPrefix(status, "running") && resource.databaseID != 0 {
		e18bLogSkip(ctx, &backup, "database_not_running", map[string]any{"database_status": status})

		return nil
	}

	target, targetErr := e18bTarget(&backup, resource)
	if targetErr != nil {
		return targetErr
	}
	storages, storageIDs, primaryUUID, storageErr := e18bStorages(ctx, &backup)
	if storageErr != nil {
		return storageErr
	}
	resource.storageUUID = primaryUUID

	transport := j.Exec
	if transport == nil {
		transport, err = e18bTransport(resource.server, e18bRunTimeout(&backup))
		if err != nil {
			return fmt.Errorf("open the server of database backup %d: %w", backup.ID, err)
		}
	}

	network := resource.network
	if network == "" {
		network = "coolify"
	}
	helperImage := containerfiles.HelperImage() + ":" + containerfiles.HelperVersion(ctx)
	server := backupops.E18Server{Name: resource.server.Name, IP: resource.server.IP, User: resource.server.User}
	run := backupops.E18Run{
		Now:                   time.Now().UTC(),
		TeamName:              team.Name,
		TeamID:                team.ID,
		Server:                server,
		Target:                target,
		NewExecutionUUID:      func() string { return strings.ToLower(str.Random(24)) },
		SaveS3:                backup.SaveS3,
		DisableLocalBackup:    backup.DisableLocalBackup,
		PreviousS3StorageID:   backup.S3StorageID,
		Storages:              storages,
		Uploader:              backupops.E18RcloneUploader{Image: helperImage, Server: server, Network: &network},
		HelperImage:           helperImage,
		Network:               network,
		CompressionPercentage: e18bCompressionPercentage(resource.server),
		TimeoutSeconds:        int(e18bRunTimeout(&backup) / time.Second),
	}

	result, runErr := backupops.RunDatabaseBackup(ctx, transport, run)
	if runErr != nil {
		failed = true
		e18bRecordFatal(ctx, &backup, resource, storages, storageIDs, result, runErr)
		return runErr
	}
	if result.DisableSaveS3 {
		if _, err := db.Table("scheduled_database_backups").WhereEq("id", backup.ID).Update(ctx, db.Values{
			"save_s3":       false,
			"s3_storage_id": nil,
		}); err != nil {
			slog.ErrorContext(ctx, "disable the missing backup storage", "backup_id", backup.ID, "error", err)
		}
	}
	if result.Undetermined {
		message := (&backupops.E18UndeterminedError{EnvNames: result.UndeterminedEnv}).Message()
		e18bRecordSkipped(ctx, &backup, message)
		e18bNotifyFailure(ctx, &backup, resource, message, j.trigger())
		e18bLogSkip(ctx, &backup, "no_databases_determined", nil)

		return nil
	}
	if result.Skipped != "" {
		e18bLogSkip(ctx, &backup, result.Skipped, nil)

		return nil
	}

	secrets := e18bSecrets(resource, storages)
	trigger := j.trigger()
	hadProblem := false
	anyLocal := false
	for _, execution := range result.Executions {
		if err := e18bStoreExecution(ctx, &backup, storages, storageIDs, secrets, execution, run.Now); err != nil {
			return err
		}
		if execution.Status == "success" {
			anyLocal = true
			e18bNotifySuccess(ctx, &backup, resource, execution, secrets, trigger)
		} else {
			hadProblem = true
			e18bNotifyExecutionFailure(ctx, &backup, resource, execution, secrets, trigger)
		}
	}
	if anyLocal {
		e18bRetention(ctx, &backup, resource, transport)
	}
	if !hadProblem {
		e18bNotifyIfRecovered(ctx, &backup, resource)
	}

	e18bBackupCreated(ctx, team.ID)

	return nil
}

// Failed records the permanent failure of the run.
func (j DatabaseBackup) Failed(ctx context.Context, jobErr error) error {
	if j.OccurrenceUUID != "" {
		if failErr := e18bDeliveryService().Fail(ctx, j.OccurrenceUUID, j.OccurrenceUUID); failErr != nil {
			slog.ErrorContext(ctx, "fail the database backup occurrence", "occurrence_uuid", j.OccurrenceUUID, "error", failErr)
		}
	}

	backup, err := model.Find[models.ScheduledDatabaseBackup](ctx, j.BackupID)
	if err != nil {
		return fmt.Errorf("load database backup %d: %w", j.BackupID, err)
	}
	if err := model.LoadMissing(ctx, &backup, "team"); err != nil {
		return fmt.Errorf("load the team of database backup %d: %w", backup.ID, err)
	}

	message := "Unknown error"
	if jobErr != nil {
		message = jobErr.Error()
	}
	slog.ErrorContext(ctx, "DatabaseBackup permanently failed", "backup_id", backup.ID, "error", message)

	unfinished, err := model.Query[models.ScheduledDatabaseBackupExecution]().
		WhereEq("scheduled_database_backup_id", backup.ID).
		WhereNotIn("status", []string{"success", "failed"}).
		Get(ctx)
	if err != nil {
		return fmt.Errorf("load the unfinished executions of backup %d: %w", backup.ID, err)
	}
	for i := range unfinished {
		if _, err := db.Table("scheduled_database_backup_executions").WhereEq("id", unfinished[i].ID).Update(ctx, db.Values{
			"status":      "failed",
			"message":     "Job permanently failed: " + message,
			"size":        "0",
			"filename":    nil,
			"finished_at": time.Now().UTC(),
		}); err != nil {
			slog.ErrorContext(ctx, "record the failed database backup execution", "execution_id", unfinished[i].ID, "error", err)
		}
	}
	if backup.Team != nil {
		if resource, resolveErr := e18bResolve(ctx, &backup); resolveErr == nil && resource.database != nil {
			e18bNotifyFailure(ctx, &backup, resource, message, j.trigger())
		}
	}

	return nil
}

// trigger is the trigger that the notifications of this run report.
func (j DatabaseBackup) trigger() notifications.BackupTrigger {
	if j.BeforeUpdate {
		return notifications.BackupTriggerBeforeUpdate
	}
	if j.OccurrenceUUID != "" {
		return notifications.BackupTriggerScheduled
	}

	return notifications.BackupTriggerManual
}

// e18bResource is the database of a schedule with the server that runs it.
type e18bResource struct {
	database    any
	databaseID  int64
	uuid        string
	name        string
	status      string
	server      *models.Server
	network     string
	linkPath    string
	isInstance  bool
	isService   bool
	storageUUID string
}

// e18bResolve loads the database of a schedule and the server that runs it.
// A database that is gone leaves database nil, as PHP's null check does.
func e18bResolve(ctx context.Context, backup *models.ScheduledDatabaseBackup) (e18bResource, error) {
	resource := e18bResource{databaseID: backup.DatabaseID}
	var err error

	switch backup.DatabaseType {
	case models.StandalonePostgresqlMorphName:
		row, findErr := model.Find[models.StandalonePostgresql](ctx, backup.DatabaseID)
		if findErr != nil {
			return resource, e18bMissingDatabase(backup, findErr)
		}
		resource.database = &row
		resource.uuid, resource.name, resource.status = row.UUID, row.Name, row.Status
		resource.isInstance = row.IsInstanceDatabase()
		if resource.isInstance {
			resource.linkPath = "/settings/backup"
			resource.server, err = e18bServer(ctx, 0)

			break
		}
		resource.linkPath = e18bDatabasePath(ctx, row.EnvironmentID, row.UUID)
		resource.server, resource.network, err = e18bDestination(ctx, row.DestinationType, row.DestinationID)
	case models.StandaloneMysqlMorphName:
		row, findErr := model.Find[models.StandaloneMysql](ctx, backup.DatabaseID)
		if findErr != nil {
			return resource, e18bMissingDatabase(backup, findErr)
		}
		resource.database = &row
		resource.uuid, resource.name, resource.status = row.UUID, row.Name, row.Status
		resource.linkPath = e18bDatabasePath(ctx, row.EnvironmentID, row.UUID)
		resource.server, resource.network, err = e18bDestination(ctx, row.DestinationType, row.DestinationID)
	case models.StandaloneMariadbMorphName:
		row, findErr := model.Find[models.StandaloneMariadb](ctx, backup.DatabaseID)
		if findErr != nil {
			return resource, e18bMissingDatabase(backup, findErr)
		}
		resource.database = &row
		resource.uuid, resource.name, resource.status = row.UUID, row.Name, row.Status
		resource.linkPath = e18bDatabasePath(ctx, row.EnvironmentID, row.UUID)
		resource.server, resource.network, err = e18bDestination(ctx, row.DestinationType, row.DestinationID)
	case models.StandaloneMongodbMorphName:
		row, findErr := model.Find[models.StandaloneMongodb](ctx, backup.DatabaseID)
		if findErr != nil {
			return resource, e18bMissingDatabase(backup, findErr)
		}
		resource.database = &row
		resource.uuid, resource.name, resource.status = row.UUID, row.Name, row.Status
		resource.linkPath = e18bDatabasePath(ctx, row.EnvironmentID, row.UUID)
		resource.server, resource.network, err = e18bDestination(ctx, row.DestinationType, row.DestinationID)
	case models.StandaloneClickhouseMorphName:
		row, findErr := model.Find[models.StandaloneClickhouse](ctx, backup.DatabaseID)
		if findErr != nil {
			return resource, e18bMissingDatabase(backup, findErr)
		}
		resource.database = &row
		resource.uuid, resource.name, resource.status = row.UUID, row.Name, row.Status
		resource.linkPath = e18bDatabasePath(ctx, row.EnvironmentID, row.UUID)
		resource.server, resource.network, err = e18bDestination(ctx, row.DestinationType, row.DestinationID)
	case models.StandaloneSqliteMorphName:
		row, findErr := model.Find[models.StandaloneSqlite](ctx, backup.DatabaseID)
		if findErr != nil {
			return resource, e18bMissingDatabase(backup, findErr)
		}
		resource.database = &row
		resource.uuid, resource.name, resource.status = row.UUID, row.Name, row.Status
		resource.linkPath = e18bDatabasePath(ctx, row.EnvironmentID, row.UUID)
		resource.server, resource.network, err = e18bDestination(ctx, row.DestinationType, row.DestinationID)
	case models.ServiceDatabaseMorphName:
		row, findErr := model.Query[models.ServiceDatabase]().
			WhereEq("id", backup.DatabaseID).
			With("service").
			First(ctx)
		if findErr != nil {
			return resource, e18bMissingDatabase(backup, findErr)
		}
		resource.database = &row
		resource.uuid, resource.name, resource.status = row.UUID, row.Name, row.Status
		resource.isService = true
		if row.Service != nil {
			resource.linkPath = e18bServicePath(ctx, row.Service)
			resource.server, resource.network, err = e18bServiceServer(ctx, row.Service)
		}
	default:
		return resource, fmt.Errorf("unsupported database type %q", backup.DatabaseType)
	}
	if err != nil {
		return resource, err
	}

	return resource, nil
}

func e18bMissingDatabase(backup *models.ScheduledDatabaseBackup, err error) error {
	var missing *db.NotFoundError
	if errors.As(err, &missing) {
		return nil
	}

	return fmt.Errorf("load the database of backup %d: %w", backup.ID, err)
}

// e18bServer loads a server with the rows that its SSH connection needs.
func e18bServer(ctx context.Context, id int64) (*models.Server, error) {
	server, err := model.Query[models.Server]().
		WhereEq("id", id).
		With("settings", "private_key").
		First(ctx)
	if err != nil {
		return nil, fmt.Errorf("load server %d: %w", id, err)
	}

	return &server, nil
}

// e18bDestination resolves the server and the Docker network of a destination
// column pair.
func e18bDestination(ctx context.Context, destinationType string, destinationID int64) (*models.Server, string, error) {
	var (
		serverID int64
		network  string
	)
	switch destinationType {
	case models.StandaloneDockerMorphName:
		destination, err := model.Find[models.StandaloneDocker](ctx, destinationID)
		if err != nil {
			return nil, "", fmt.Errorf("load destination %d: %w", destinationID, err)
		}
		serverID, network = destination.ServerID, destination.Network
	case models.SwarmDockerMorphName:
		destination, err := model.Find[models.SwarmDocker](ctx, destinationID)
		if err != nil {
			return nil, "", fmt.Errorf("load swarm destination %d: %w", destinationID, err)
		}
		serverID, network = destination.ServerID, destination.Network
	default:
		return nil, "", nil
	}
	server, err := e18bServer(ctx, serverID)
	if err != nil {
		return nil, "", err
	}

	return server, network, nil
}

// e18bServiceServer resolves the server of a service, from its own column or
// from its destination network.
func e18bServiceServer(ctx context.Context, service *models.Service) (*models.Server, string, error) {
	var (
		serverID *int64
		network  string
	)
	if service.ServerID != nil && *service.ServerID != 0 {
		serverID = service.ServerID
	} else if service.DestinationID != nil && service.DestinationType != nil {
		switch *service.DestinationType {
		case models.StandaloneDockerMorphName:
			destination, err := model.Find[models.StandaloneDocker](ctx, *service.DestinationID)
			if err != nil {
				return nil, "", fmt.Errorf("load the destination of service %d: %w", service.ID, err)
			}
			serverID, network = &destination.ServerID, destination.Network
		case models.SwarmDockerMorphName:
			destination, err := model.Find[models.SwarmDocker](ctx, *service.DestinationID)
			if err != nil {
				return nil, "", fmt.Errorf("load the swarm destination of service %d: %w", service.ID, err)
			}
			serverID, network = &destination.ServerID, destination.Network
		}
	}
	if serverID == nil {
		return nil, network, nil
	}
	server, err := e18bServer(ctx, *serverID)
	if err != nil {
		return nil, "", err
	}

	return server, network, nil
}

// e18bDatabasePath is the page of a standalone database.
func e18bDatabasePath(ctx context.Context, environmentID *int64, uuid string) string {
	if environmentID == nil || *environmentID == 0 {
		return ""
	}
	environment, err := model.Find[models.Environment](ctx, *environmentID)
	if err != nil {
		return ""
	}
	project, err := model.Find[models.Project](ctx, environment.ProjectID)
	if err != nil {
		return ""
	}

	return "/project/" + project.UUID + "/environment/" + environment.UUID + "/database/" + uuid
}

// e18bServicePath is the page of a service.
func e18bServicePath(ctx context.Context, service *models.Service) string {
	environment, err := model.Find[models.Environment](ctx, service.EnvironmentID)
	if err != nil {
		return ""
	}
	project, err := model.Find[models.Project](ctx, environment.ProjectID)
	if err != nil {
		return ""
	}

	return "/project/" + project.UUID + "/environment/" + environment.UUID + "/service/" + service.UUID
}

// e18bTarget builds the engine input of the database of a schedule.
func e18bTarget(backup *models.ScheduledDatabaseBackup, resource e18bResource) (backupops.E18Target, error) {
	databases := ""
	if backup.DatabasesToBackup != nil {
		databases = *backup.DatabasesToBackup
	}
	target := backupops.E18Target{IsInstance: resource.isInstance, IsService: resource.isService, DumpAll: backup.DumpAll}
	if resource.isInstance {
		target.Kind = "postgresql"
		target.UUID = resource.uuid

		return target, nil
	}

	switch row := resource.database.(type) {
	case *models.StandalonePostgresql:
		target.Kind = "postgresql"
		target.UUID, target.Name, target.Image = row.UUID, row.Name, row.Image
		target.PostgresUser, target.PostgresPassword = row.PostgresUser, row.PostgresPassword.Value
		target.PostgresDatabase = row.PostgresDb
	case *models.StandaloneMysql:
		target.Kind = "mysql"
		target.UUID, target.Name, target.Image = row.UUID, row.Name, row.Image
		target.MysqlRootPassword, target.MysqlDatabase = row.MysqlRootPassword.Value, row.MysqlDatabase
	case *models.StandaloneMariadb:
		target.Kind = "mariadb"
		target.UUID, target.Name, target.Image = row.UUID, row.Name, row.Image
		target.MariadbRootPassword, target.MariadbDatabase = row.MariadbRootPassword.Value, row.MariadbDatabase
	case *models.StandaloneMongodb:
		target.Kind = "mongodb"
		target.UUID, target.Name, target.Image = row.UUID, row.Name, row.Image
		target.MongoInternalURL = row.InternalDBURL()
		target.MongoRootUsername, target.MongoRootPassword = row.MongoInitdbRootUsername, row.MongoInitdbRootPassword.Value
	case *models.StandaloneClickhouse:
		target.Kind = "clickhouse"
		target.UUID, target.Name, target.Image = row.UUID, row.Name, row.Image
		target.ClickhouseDatabase = row.ClickhouseDb
	case *models.StandaloneSqlite:
		target.Kind = "sqlite"
		target.UUID, target.Name, target.Image = row.UUID, row.Name, row.Image
		target.SqliteDatabases = backupops.E18SplitDatabases("sqlite", row.SqliteDatabases)
	case *models.ServiceDatabase:
		kind, ok := e18bKind(row.DatabaseType())
		if !ok {
			return target, fmt.Errorf("unsupported database type %q", row.DatabaseType())
		}
		target.Kind = kind
		target.UUID, target.Name = row.UUID, row.Name
		if row.Service != nil {
			target.ServiceUUID, target.ServiceName = row.Service.UUID, row.Service.Name
		}
		target.ContainerName = row.Name + "-" + target.ServiceUUID
		if !e18bContainerName.MatchString(target.ContainerName) {
			return target, errors.New("Invalid database container name.")
		}
	default:
		return target, errors.New("Unsupported database type")
	}

	if databases != "" {
		target.Databases = backupops.E18SplitDatabases(target.Kind, databases)
	}

	return target, nil
}

// e18bKind maps a PHP database type to the engine's kind.
func e18bKind(databaseType string) (string, bool) {
	switch {
	case strings.Contains(databaseType, "postgres"):
		return "postgresql", true
	case strings.Contains(databaseType, "mongo"):
		return "mongodb", true
	case strings.Contains(databaseType, "mysql"):
		return "mysql", true
	case strings.Contains(databaseType, "mariadb"):
		return "mariadb", true
	case strings.Contains(databaseType, "clickhouse"):
		return "clickhouse", true
	case strings.Contains(databaseType, "sqlite"):
		return "sqlite", true
	default:
		return "", false
	}
}

// e18bStorages decrypts the destinations of the schedule for the engine. The
// ids stay in the same order, and primaryUUID is the page of the primary
// destination for the storage warning.
func e18bStorages(ctx context.Context, backup *models.ScheduledDatabaseBackup) ([]backupops.E18Storage, []int64, string, error) {
	stores, err := backup.SelectedS3Storages(ctx)
	if err != nil {
		return nil, nil, "", fmt.Errorf("load the storages of database backup %d: %w", backup.ID, err)
	}
	storages := make([]backupops.E18Storage, 0, len(stores))
	ids := make([]int64, 0, len(stores))
	primary := ""
	for _, store := range stores {
		bucket, endpoint := "", ""
		if store.Bucket != nil {
			bucket = *store.Bucket
		}
		if store.Endpoint != nil {
			endpoint = *store.Endpoint
		}
		storages = append(storages, backupops.E18Storage{
			Name:                store.Name,
			Type:                string(store.StorageType()),
			Bucket:              bucket,
			Endpoint:            endpoint,
			Region:              store.Region,
			Key:                 store.Key.Value,
			Secret:              store.Secret.Value,
			SkipTLSVerification: store.SkipTLSVerification,
			UsePathStyle:        store.UsePathStyleEndpoint,
			HostKey:             store.SftpHostKey,
		})
		ids = append(ids, store.ID)
		if primary == "" {
			primary = store.UUID
		}
	}

	return storages, ids, primary, nil
}

// e18bStoreExecution writes one dump of the run and its replicas.
func e18bStoreExecution(ctx context.Context, backup *models.ScheduledDatabaseBackup, storages []backupops.E18Storage, storageIDs []int64, secrets scheduledjobs.Secrets, execution backupops.E18Execution, runAt time.Time) error {
	status := execution.Status
	if status == "" {
		status = "failed"
	}
	databaseName := execution.DatabaseName
	store := models.ScheduledDatabaseBackupExecution{
		UUID:                      execution.UUID,
		Status:                    status,
		ScheduledDatabaseBackupID: backup.ID,
		DatabaseName:              &databaseName,
		LocalStorageDeleted:       execution.LocalDeleted,
		S3Uploaded:                execution.S3Uploaded,
		CreatedAt:                 &runAt,
	}
	if execution.Message != nil {
		message := secrets.Redact(*execution.Message)
		store.Message = &message
	}
	if status == "success" {
		location := execution.BackupLocation
		store.Filename = &location
	}
	finishedAt := time.Now().UTC()
	store.FinishedAt = &finishedAt

	if err := model.Create(ctx, &store); err != nil {
		return fmt.Errorf("create the execution of database backup %d: %w", backup.ID, err)
	}
	// The size column is text in the PHP schema while the model types it as an
	// integer, so the value is written as the text that PHP stores.
	if _, err := db.Table("scheduled_database_backup_executions").
		WhereEq("id", store.ID).
		Update(ctx, db.Values{"size": strconv.FormatInt(execution.Size, 10)}); err != nil {
		return fmt.Errorf("record the size of execution %d: %w", store.ID, err)
	}

	storageByName := map[string]int64{}
	for index, storage := range storages {
		if index < len(storageIDs) {
			storageByName[storage.Name] = storageIDs[index]
		}
	}
	for _, replica := range execution.S3Replicas {
		storageID, ok := storageByName[replica.StorageName]
		if !ok {
			continue
		}
		uploaded := replica.Uploaded
		row := models.DatabaseBackupS3Replica{
			ExecutionID: store.ID,
			S3StorageID: &storageID,
			S3Uploaded:  &uploaded,
			Message:     replica.Message,
		}
		if err := model.Create(ctx, &row); err != nil {
			return fmt.Errorf("create the S3 copy of execution %d: %w", store.ID, err)
		}
	}
	if len(execution.S3Replicas) > 0 {
		if err := store.RefreshS3Summary(ctx); err != nil {
			return err
		}
	}

	return nil
}

// e18bRecordFatal records the execution rows of a run that ended before its
// rows were written.
func e18bRecordFatal(ctx context.Context, backup *models.ScheduledDatabaseBackup, resource e18bResource, storages []backupops.E18Storage, storageIDs []int64, result backupops.E18Result, runErr error) {
	secrets := e18bSecrets(resource, storages)
	for _, execution := range result.Executions {
		if err := e18bStoreExecution(ctx, backup, storages, storageIDs, secrets, execution, time.Now().UTC()); err != nil {
			slog.ErrorContext(ctx, "record the failed database backup execution", "backup_id", backup.ID, "error", err)
		}
	}
	if len(result.Executions) > 0 {
		return
	}

	message := secrets.Redact(runErr.Error())
	e18bRecordSkipped(ctx, backup, message)
	e18bNotifyFailure(ctx, backup, resource, message, notifications.BackupTriggerScheduled)
}

// e18bRecordSkipped writes an execution row for a run that took no backup.
func e18bRecordSkipped(ctx context.Context, backup *models.ScheduledDatabaseBackup, message string) {
	now := time.Now().UTC()
	row := models.ScheduledDatabaseBackupExecution{
		Status:                    "failed",
		Message:                   &message,
		ScheduledDatabaseBackupID: backup.ID,
		FinishedAt:                &now,
		CreatedAt:                 &now,
	}
	if backup.DumpAll {
		name := "all"
		row.DatabaseName = &name
	} else if backup.DatabasesToBackup != nil && strings.TrimSpace(*backup.DatabasesToBackup) != "" {
		name := *backup.DatabasesToBackup
		if len(name) > 250 {
			name = name[:250]
		}
		row.DatabaseName = &name
	}
	if err := model.Create(ctx, &row); err != nil {
		slog.ErrorContext(ctx, "record the skipped database backup", "backup_id", backup.ID, "error", err)
	}
}

// e18bMarkStaleExecutionsFailed fails the runs that a killed worker left
// behind.
func e18bMarkStaleExecutionsFailed(ctx context.Context, backup *models.ScheduledDatabaseBackup) {
	timeout := int(e18bRunTimeout(backup) / time.Second)
	cutoff := time.Now().UTC().Add(-time.Duration(timeout*2) * time.Second)
	if _, err := db.Table("scheduled_database_backup_executions").
		WhereEq("scheduled_database_backup_id", backup.ID).
		WhereEq("status", "running").
		Where("created_at", "<", cutoff).
		Update(ctx, db.Values{
			"status":      "failed",
			"message":     "Marked as failed - backup execution exceeded maximum allowed time",
			"finished_at": time.Now().UTC(),
		}); err != nil {
		slog.WarnContext(ctx, "clean up the stale database backup executions", "backup_id", backup.ID, "error", err)
	}
}

// e18bRetention removes the local archives that the retention of the schedule
// lets expire and marks their rows.
func e18bRetention(ctx context.Context, backup *models.ScheduledDatabaseBackup, resource e18bResource, transport backupops.E18Transport) {
	rows, err := model.Query[models.ScheduledDatabaseBackupExecution]().
		WhereEq("scheduled_database_backup_id", backup.ID).
		WhereEq("status", "success").
		WhereEq("local_storage_deleted", false).
		OrderByDesc("created_at").
		OrderByDesc("id").
		Get(ctx)
	if err != nil {
		slog.WarnContext(ctx, "load the local archives of a database backup", "backup_id", backup.ID, "error", err)
		return
	}

	records := make([]backupops.E18ExecutionRecord, 0, len(rows))
	for _, row := range rows {
		record := backupops.E18ExecutionRecord{ID: row.ID, Filename: row.Filename}
		if row.DatabaseName != nil {
			record.DatabaseName = *row.DatabaseName
		}
		if row.Size != nil {
			record.Size = *row.Size
		}
		if row.CreatedAt != nil {
			record.CreatedAt = *row.CreatedAt
		}
		records = append(records, record)
	}

	active, err := backup.ActiveDatabaseNames(ctx, resource.database)
	if err != nil {
		slog.WarnContext(ctx, "load the active databases of a backup", "backup_id", backup.ID, "error", err)
		active = nil
	}
	ids, err := backupops.E18RemoveExpiredBackups(ctx, transport, records,
		backup.DatabaseBackupRetentionAmountLocally,
		backup.DatabaseBackupRetentionDaysLocally,
		backup.DatabaseBackupRetentionMaxStorageLocally.Float64(),
		active)
	if err != nil {
		slog.WarnContext(ctx, "database backup retention cleanup failed", "backup_id", backup.ID, "error", err)
		return
	}
	if len(ids) == 0 {
		return
	}
	if _, err := db.Table("scheduled_database_backup_executions").WhereIn("id", ids).Update(ctx, db.Values{
		"local_storage_deleted": true,
	}); err != nil {
		slog.WarnContext(ctx, "mark the expired database backups", "backup_id", backup.ID, "error", err)
	}
}

// e18bSecrets are the values that a message must hide: the credentials of the
// database and the keys of its destinations.
func e18bSecrets(resource e18bResource, storages []backupops.E18Storage) scheduledjobs.Secrets {
	secrets := scheduledjobs.Secrets{}
	for _, storage := range storages {
		secrets.Locked = append(secrets.Locked, storage.Key, storage.Secret)
	}
	switch row := resource.database.(type) {
	case *models.StandalonePostgresql:
		secrets.Locked = append(secrets.Locked, row.PostgresPassword.Value)
	case *models.StandaloneMysql:
		secrets.Locked = append(secrets.Locked, row.MysqlRootPassword.Value, row.MysqlPassword.Value)
	case *models.StandaloneMariadb:
		secrets.Locked = append(secrets.Locked, row.MariadbRootPassword.Value, row.MariadbPassword.Value)
	case *models.StandaloneMongodb:
		secrets.Locked = append(secrets.Locked, row.MongoInitdbRootPassword.Value)
	case *models.StandaloneClickhouse:
		secrets.Locked = append(secrets.Locked, row.ClickhouseAdminPassword.Value)
	}

	return secrets
}

// e18bCompressionPercentage is the compressor share of the backup setting.
func e18bCompressionPercentage(server *models.Server) int {
	if server == nil || server.Settings == nil {
		return backupops.CPUPercentage(0)
	}

	return backupops.CPUPercentage(int(server.Settings.BackupCompressionCPUPercentage))
}

// e18bRunTimeout is the timeout of the schedule, an hour when it has none.
func e18bRunTimeout(backup *models.ScheduledDatabaseBackup) time.Duration {
	if backup.Timeout > 0 {
		return time.Duration(backup.Timeout) * time.Second
	}

	return time.Hour
}

// e18bBackupInfo is what a notification shows about a schedule.
func e18bBackupInfo(ctx context.Context, backup *models.ScheduledDatabaseBackup, resource e18bResource) notifications.DatabaseBackupInfo {
	info := notifications.DatabaseBackupInfo{
		ID:                            backup.ID,
		UUID:                          backup.UUID,
		Frequency:                     backup.Frequency,
		MissingBackupNotificationDays: int(backup.MissingBackupNotificationDays),
		StorageUUID:                   resource.storageUUID,
		Database: notifications.DatabaseInfo{
			Name: resource.name,
			UUID: resource.uuid,
			Link: notifications.E19ResourceURL(ctx, resource.linkPath),
		},
		BaseURL: strings.TrimSuffix(notifications.E19ResourceURL(ctx, "/"), "/"),
	}
	if backup.Description != nil {
		info.Description = *backup.Description
	}

	return info
}

// e18bNotifySuccess tells the team about a dump that finished.
func e18bNotifySuccess(ctx context.Context, backup *models.ScheduledDatabaseBackup, resource e18bResource, execution backupops.E18Execution, secrets scheduledjobs.Secrets, trigger notifications.BackupTrigger) {
	if backup.Team == nil {
		return
	}
	info := e18bBackupInfo(ctx, backup, resource)
	const warningPrefix = "Warning: Storage upload failed: "
	if execution.Message != nil && strings.HasPrefix(*execution.Message, warningPrefix) {
		notification := notifications.DatabaseBackupS3Warning{
			Backup:       info,
			DatabaseType: execution.DatabaseName,
			S3Error:      secrets.Redact(strings.TrimPrefix(*execution.Message, warningPrefix)),
			Trigger:      trigger,
		}
		if err := notifications.Queue(ctx, backup.Team, notification); err != nil {
			slog.ErrorContext(ctx, "send the database backup storage warning", "backup_id", backup.ID, "error", err)
		}

		return
	}
	if err := notifications.Queue(ctx, backup.Team, notifications.DatabaseBackupSucceeded{
		Backup:       info,
		DatabaseType: execution.DatabaseName,
		Trigger:      trigger,
	}); err != nil {
		slog.ErrorContext(ctx, "send the database backup success", "backup_id", backup.ID, "error", err)
	}
}

// e18bNotifyExecutionFailure tells the team that a dump failed.
func e18bNotifyExecutionFailure(ctx context.Context, backup *models.ScheduledDatabaseBackup, resource e18bResource, execution backupops.E18Execution, secrets scheduledjobs.Secrets, trigger notifications.BackupTrigger) {
	if backup.Team == nil {
		return
	}
	output := ""
	if execution.Message != nil {
		output = secrets.Redact(*execution.Message)
	}
	if err := notifications.Queue(ctx, backup.Team, notifications.DatabaseBackupFailed{
		Backup:       e18bBackupInfo(ctx, backup, resource),
		DatabaseType: execution.DatabaseName,
		Output:       output,
		Trigger:      trigger,
	}); err != nil {
		slog.ErrorContext(ctx, "send the database backup failure", "backup_id", backup.ID, "error", err)
	}
}

// e18bNotifyFailure tells the team that a run could not start.
func e18bNotifyFailure(ctx context.Context, backup *models.ScheduledDatabaseBackup, resource e18bResource, message string, trigger notifications.BackupTrigger) {
	if backup.Team == nil {
		return
	}
	if err := notifications.Queue(ctx, backup.Team, notifications.DatabaseBackupFailed{
		Backup:       e18bBackupInfo(ctx, backup, resource),
		DatabaseType: resource.name,
		Output:       message,
		Trigger:      trigger,
	}); err != nil {
		slog.ErrorContext(ctx, "send the database backup failure", "backup_id", backup.ID, "error", err)
	}
}

// e18bNotifyIfRecovered tells the team once that a schedule that kept failing
// works again.
func e18bNotifyIfRecovered(ctx context.Context, backup *models.ScheduledDatabaseBackup, resource e18bResource) {
	if backup.Team == nil {
		return
	}
	wasFailing, err := models.ReleaseNotification(ctx, e18bBackupMorph, backup.ID, notifications.DatabaseBackupFailed{}.ThrottleName())
	if err != nil {
		slog.ErrorContext(ctx, "release the database backup failure throttle", "backup_id", backup.ID, "error", err)
	}
	hadWarning, err := models.ReleaseNotification(ctx, e18bBackupMorph, backup.ID, notifications.DatabaseBackupS3Warning{}.ThrottleName())
	if err != nil {
		slog.ErrorContext(ctx, "release the database backup warning throttle", "backup_id", backup.ID, "error", err)
	}
	if !wasFailing && !hadWarning {
		return
	}

	url := notifications.E19ResourceURL(ctx, resource.linkPath)
	if url == "" {
		url = strings.TrimSuffix(notifications.E19ResourceURL(ctx, "/"), "/")
	}
	if err := notifications.Queue(ctx, backup.Team, notifications.ScheduledJobRecovered{
		FailureEvent: "backup_failure",
		Title:        "Database backup for " + resource.name + " works again.",
		WebhookEvent: "backup_recovered",
		URL:          url,
		WebhookData: map[string]any{
			"database_name": resource.name,
			"database_uuid": resource.uuid,
			"backup_uuid":   backup.UUID,
		},
	}); err != nil {
		slog.ErrorContext(ctx, "send the database backup recovery notice", "backup_id", backup.ID, "error", err)
	}
}

// e18bLogSkip records a run that ended without an execution, so it does not
// look like a missed schedule.
func e18bLogSkip(ctx context.Context, backup *models.ScheduledDatabaseBackup, reason string, extra map[string]any) {
	args := []any{
		"skip_reason", reason,
		"backup_id", backup.ID,
		"database_id", backup.DatabaseID,
		"database_type", backup.DatabaseType,
		"team_id", backup.TeamID,
	}
	for key, value := range extra {
		args = append(args, key, value)
	}
	slog.WarnContext(ctx, "Database backup job ended without a backup", args...)
}

// e18bBackupCreated tells the team pages that a backup finished.
func e18bBackupCreated(ctx context.Context, teamID int64) {
	if err := event.Dispatch(ctx, events.BackupCreated{TeamID: &teamID}); err != nil {
		slog.WarnContext(ctx, "broadcast the backup event", "team_id", teamID, "error", err)
	}
}

// e18bDeliveryService wires the occurrence bookkeeping to the database backup
// publisher and missed reporter.
func e18bDeliveryService() *scheduledjobs.Service {
	return scheduledjobs.New(e18bPublishOccurrence, e18bReportMissedOccurrence)
}

// e18bPublishOccurrence dispatches the job of a pending occurrence.
func e18bPublishOccurrence(ctx context.Context, occurrence models.ScheduledJobDelivery) error {
	if occurrence.JobType != scheduledjobs.JobTypeDatabaseBackup {
		return fmt.Errorf("scheduledjobs: publishing a %s occurrence waits for its engine task", occurrence.JobType)
	}
	backup, err := model.Find[models.ScheduledDatabaseBackup](ctx, occurrence.ResourceID)
	if err != nil {
		var missing *db.NotFoundError
		if errors.As(err, &missing) {
			return scheduledjobs.ErrSkipOccurrence
		}

		return err
	}
	_, err = queue.Dispatch(ctx, NewDatabaseBackup(&backup, occurrence.UUID))

	return err
}

// e18bReportMissedOccurrence records a backup occurrence whose queued job was
// never claimed.
func e18bReportMissedOccurrence(ctx context.Context, occurrence models.ScheduledJobDelivery) error {
	if occurrence.JobType != scheduledjobs.JobTypeDatabaseBackup {
		return nil
	}
	if _, err := model.Find[models.ScheduledDatabaseBackup](ctx, occurrence.ResourceID); err != nil {
		var missing *db.NotFoundError
		if errors.As(err, &missing) {
			return nil
		}

		return err
	}
	slog.WarnContext(ctx, "Scheduled database backup occurrence was never queued",
		"occurrence_uuid", occurrence.UUID,
		"backup_id", occurrence.ResourceID)

	return nil
}

// e18binit registers the job without editing the shared job list that parallel
// tasks also own.
func init() {
	All = append(All, DatabaseBackup{})
}
