package backup

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// RunDatabaseBackup is DatabaseBackupJob::handle() without the queue and the
// execution rows: it resolves the databases of the schedule, writes one dump
// per database, uploads each dump to its destinations, and reports one
// execution per database. The caller persists the executions, sends the
// notifications and runs the retention.
func RunDatabaseBackup(ctx context.Context, transport E18Transport, run E18Run) (E18Result, error) {
	result := E18Result{BackupDir: run.e18BackupDir()}
	if run.NewExecutionUUID == nil {
		return result, fmt.Errorf("run the backup of %s: NewExecutionUUID is required", run.Target.Name)
	}
	if run.Network == "" {
		run.Network = "coolify"
	}

	databases, err := run.e18Databases(ctx, transport)
	if err != nil {
		var undetermined *E18UndeterminedError
		if errors.As(err, &undetermined) {
			result.Undetermined = true
			result.UndeterminedEnv = undetermined.EnvNames

			return result, nil
		}

		return result, err
	}
	if len(databases) == 0 {
		result.Skipped = "no_databases_selected"

		return result, nil
	}
	result.DatabaseNames = databases

	if run.Target.IsInstance {
		databases = []string{"coolify"}
	}

	for _, database := range databases {
		execution := run.e18BackUpDatabase(ctx, transport, database)
		if execution.s3ConfigurationMissing {
			result.DisableSaveS3 = true
		}
		result.Executions = append(result.Executions, execution)
	}

	return result, nil
}

// e18Databases resolves the databases of a run, including the environment of a
// service container.
func (r *E18Run) e18Databases(ctx context.Context, transport E18Transport) ([]string, error) {
	databases := append([]string(nil), r.Target.Databases...)
	if r.Target.IsInstance {
		return []string{"coolify"}, nil
	}

	if r.Target.IsService {
		envCommand := r.e18EnvCommand()
		envs := []string{}
		if envCommand != "" {
			output, err := transport.Run(ctx, []string{envCommand})
			if err != nil && r.Target.Kind != "mongodb" {
				return nil, fmt.Errorf("read the environment of service database %s: %w", r.Target.Name, err)
			}
			envs = e18EnvLines(output)
		}

		switch r.Target.Kind {
		case "postgresql":
			r.Target.PostgresUser = PostgresUserFromEnvLines(envs)
			if r.Target.PostgresUser == "" {
				r.Target.PostgresUser = PostgresDefaultUser
			}
			database := e18EnvValue(envs, "POSTGRES_DB")
			if len(databases) == 0 {
				if database != "" {
					databases = []string{database}
				} else {
					databases = []string{r.Target.PostgresUser}
				}
			}
			r.Target.PostgresPassword = e18EnvValue(envs, "POSTGRES_PASSWORD")
		case "mysql":
			r.mysqlAccount = r.e18ResolveServiceMysqlAccount(ctx, transport, envs, "mysql", []string{"MYSQL"})
			if len(databases) == 0 {
				if database := e18EnvValue(envs, "MYSQL_DATABASE"); database != "" {
					databases = []string{database}
				} else {
					return e18Undetermined("MYSQL_DATABASE")
				}
			}
		case "mariadb":
			r.mariadbAccount = r.e18ResolveServiceMysqlAccount(ctx, transport, envs, "mariadb", []string{"MARIADB", "MYSQL"})
			if len(databases) == 0 {
				database := e18EnvValue(envs, "MARIADB_DATABASE")
				if database == "" {
					database = e18EnvValue(envs, "MYSQL_DATABASE")
				}
				if database == "" {
					return e18Undetermined("MARIADB_DATABASE or MYSQL_DATABASE")
				}
				databases = []string{database}
			}
		case "mongodb":
			databases = []string{"*"}
			r.Target.MongoRootPassword = e18EnvValue(envs, "MONGO_INITDB_ROOT_PASSWORD")
			r.Target.MongoRootUsername = e18EnvValue(envs, "MONGO_INITDB_ROOT_USERNAME")
		}
	}

	if r.Target.DumpAll && (r.Target.Kind == "postgresql" || r.Target.Kind == "mysql" || r.Target.Kind == "mariadb") {
		return []string{"all"}, nil
	}

	if len(databases) == 0 {
		switch r.Target.Kind {
		case "postgresql":
			database := r.Target.PostgresDatabase
			if database == "" {
				database = r.Target.PostgresUser
			}
			databases = []string{database}
		case "mongodb":
			databases = []string{"*"}
		case "mysql":
			databases = []string{r.Target.MysqlDatabase}
		case "mariadb":
			databases = []string{r.Target.MariadbDatabase}
		case "clickhouse":
			databases = []string{r.Target.ClickhouseDatabase}
		case "sqlite":
			databases = append([]string(nil), r.Target.SqliteDatabases...)
		default:
			return nil, fmt.Errorf("unsupported database type %q", r.Target.Kind)
		}
	}
	if len(databases) == 1 && databases[0] == "" {
		return nil, nil
	}

	return databases, nil
}

// e18Undetermined records the message of a service container that does not
// name the database to dump.
func e18Undetermined(envNames string) ([]string, error) {
	return nil, &E18UndeterminedError{EnvNames: envNames}
}

// E18UndeterminedError reports a service database whose container does not
// name its database. The caller records a skipped backup with Message().
type E18UndeterminedError struct {
	EnvNames string
}

// Error implements error.
func (e *E18UndeterminedError) Error() string {
	return e.Message()
}

// Message is the text the user sees.
func (e *E18UndeterminedError) Message() string {
	return "No database to back up: the container does not set " + e.EnvNames +
		". Select \"All databases\" or enter the databases to back up in the backup settings."
}

// e18BackUpDatabase writes one dump and uploads it, as one iteration of the
// loop in handle().
func (r E18Run) e18BackUpDatabase(ctx context.Context, transport E18Transport, database string) E18Execution {
	if r.Target.Kind == "mongodb" && database == "*" {
		database = "all"
	}
	executionUUID := r.NewExecutionUUID()
	backupFile := r.e18BackupFilename(database, executionUUID)
	backupLocation := r.e18BackupDir() + backupFile
	execution := E18Execution{
		UUID:           executionUUID,
		DatabaseName:   r.e18ExecutionDatabaseName(database),
		BackupLocation: backupLocation,
		Status:         "failed",
	}

	commands, err := r.e18DumpCommands(database, backupLocation)
	if err == nil {
		_, err = transport.Run(ctx, commands)
	}
	if r.Target.Kind == "clickhouse" {
		if cleanup, cleanupErr := ClickhouseBackupCleanupCommand(r.Target.e18ContainerName(), strings.TrimPrefix(backupFile, "/")); cleanupErr == nil {
			_, _ = transport.Run(ctx, []string{cleanup})
		}
	}
	if err != nil {
		message := err.Error()
		execution.Message = &message
		_ = e18DeleteLocalFiles(ctx, transport, []string{backupLocation})

		return execution
	}

	sizeOutput, err := transport.Run(ctx, []string{e18SizeCommand(backupLocation)})
	size := int64(0)
	if err == nil {
		size, _ = strconv.ParseInt(strings.TrimSpace(sizeOutput), 10, 64)
	}
	execution.Size = size
	if err != nil || size <= 0 {
		message := "Local backup file is empty or was not created"
		if err != nil {
			message = err.Error()
		}
		execution.Message = &message
		_ = e18DeleteLocalFiles(ctx, transport, []string{backupLocation})

		return execution
	}

	execution.Status = "success"
	if !r.SaveS3 {
		return execution
	}
	if len(r.Storages) == 0 {
		previous := "null"
		if r.PreviousS3StorageID != nil {
			previous = strconv.FormatInt(*r.PreviousS3StorageID, 10)
		}
		message := "Backup storage configuration is missing or has been deleted (storage ID: " + previous +
			"). Uploads to a backup storage are disabled for this schedule."
		execution.Message = &message
		execution.s3ConfigurationMissing = true
		uploaded := false
		execution.S3Uploaded = &uploaded

		return execution
	}

	replicas, failure := r.e18UploadToS3Destinations(ctx, transport, executionUUID, backupLocation, size)
	execution.S3Replicas = replicas
	uploaded := failure == ""
	execution.S3Uploaded = &uploaded
	if failure != "" {
		message := "Warning: Storage upload failed: " + failure
		if execution.Message != nil {
			message = *execution.Message + "\n\n" + message
		}
		execution.Message = &message

		return execution
	}
	if r.DisableLocalBackup {
		if err := e18DeleteLocalFiles(ctx, transport, []string{backupLocation}); err == nil {
			execution.LocalDeleted = true
		}
	}
	execution.Filename = &backupLocation

	return execution
}

// e18ExecutionDatabaseName is the database_name of an execution row. Only a
// MongoDB target uses a "database:collections" value.
func (r E18Run) e18ExecutionDatabaseName(database string) string {
	if database == "*" {
		return "all"
	}
	if r.Target.Kind == "mongodb" {
		if index := strings.IndexByte(database, ':'); index >= 0 {
			return database[:index]
		}
	}

	return database
}

// E18SplitDatabases is databasesToBackup(): the databases of a schedule column,
// split the way the engine of the target reads it.
func E18SplitDatabases(kind, databases string) []string {
	if e18Blank(databases) {
		return nil
	}
	separator := ","
	if kind == "mongodb" {
		separator = "|"
	}
	if kind != "mongodb" && kind != "postgresql" && kind != "mysql" && kind != "mariadb" &&
		kind != "clickhouse" && kind != "sqlite" {
		return nil
	}
	parts := strings.Split(databases, separator)
	resolved := make([]string, 0, len(parts))
	for _, part := range parts {
		resolved = append(resolved, strings.TrimSpace(part))
	}

	return resolved
}

// e18ResolveServiceMysqlAccount is resolveServiceMysqlAccount(): the first
// account that the container accepts, else the first account.
func (r E18Run) e18ResolveServiceMysqlAccount(ctx context.Context, transport E18Transport, envs []string, client string, prefixes []string) *e18MysqlAccount {
	accounts := e18MysqlAccounts(envs, prefixes)
	if len(accounts) == 0 {
		return nil
	}
	for i := range accounts {
		check, err := transport.Run(ctx, []string{r.e18MysqlAccountProbe(client, accounts[i])})
		if err == nil && strings.TrimSpace(check) == "ok" {
			return &accounts[i]
		}
	}

	return &accounts[0]
}

// e18EnvLines splits `env` output into lines.
func e18EnvLines(output string) []string {
	if output == "" {
		return nil
	}

	return strings.Split(strings.TrimRight(output, "\n"), "\n")
}

// e18EnvValue reads one NAME=value line.
func e18EnvValue(envs []string, name string) string {
	prefix := name + "="
	for _, line := range envs {
		if strings.HasPrefix(line, prefix) {
			return strings.TrimPrefix(line, prefix)
		}
	}

	return ""
}
