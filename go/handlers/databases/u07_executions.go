package databases

// U-07: the execution history actions of a database: delete one execution,
// clean failed or locally deleted rows, and download a backup archive.

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/containerfiles"
	"app/internal/filedownload"
	"app/models"
	"app/policies"
)

// U07RemoteFor opens the SSH transport of the backup server.
var U07RemoteFor = containerfiles.RemoteForServer

// u07ExecutionDeleteForm is the delete form of one execution.
type u07ExecutionDeleteForm struct {
	Execution      string  `json:"execution"`
	Password       string  `json:"password"`
	DeleteBackupS3 *string `json:"delete_backup_s3"`
}

// U07ExecutionDelete answers POST .../backups/executions/delete.
func U07ExecutionDelete(r *web.Request) *web.Response {
	database, failure := u07FindForDelete(r)
	if failure != nil {
		return failure
	}
	form, err := r.Bind[u07ExecutionDeleteForm]()
	if err != nil {
		return web.Fail(err)
	}
	if !u07PasswordConfirmed(r, form.Password) {
		return u07Invalid(map[string]any{"password": []string{"The provided password is incorrect."}})
	}
	execution, failure := u07ExecutionOf(r, database, form.Execution)
	if failure != nil {
		return failure
	}
	if execution.Filename != nil && *execution.Filename != "" && !execution.LocalStorageDeleted {
		if err := u07DeleteLocalFiles(r, database, []string{*execution.Filename}); err != nil {
			u06FlashToast(r, "error", "Failed to delete backup: "+err.Error())

			return u07RedirectToBackups(r)
		}
	}
	if u07Bool(form.DeleteBackupS3) {
		replicas, err := model.Query[models.DatabaseBackupS3Replica]().
			WhereEq("execution_id", execution.ID).
			With("s3").
			Get(r)
		if err != nil {
			return web.Fail(fmt.Errorf("load the S3 copies of execution %s: %w", execution.UUID, err))
		}
		execution.S3Replicas = replicas
		if err := u07DeleteExecutionS3(r, execution); err != nil {
			u06FlashToast(r, "error", "Failed to delete backup: "+err.Error())

			return u07RedirectToBackups(r)
		}
	}
	if _, err := db.Table("database_backup_s3_replicas").Where("execution_id", "=", execution.ID).Delete(r); err != nil {
		return web.Fail(fmt.Errorf("delete the S3 copies of execution %s: %w", execution.UUID, err))
	}
	if err := model.Delete(r.Context(), execution); err != nil {
		return web.Fail(fmt.Errorf("delete backup execution %s: %w", execution.UUID, err))
	}
	audit.LogRequest(r, "ui.database.backup_deleted", map[string]any{
		"team_id":        u07TeamIDOf(r.Context(), database),
		"database_uuid":  database.UUID,
		"database_name":  database.Name,
		"execution_uuid": execution.UUID,
	}, "info")
	u06FlashToast(r, "success", "Backup deleted.")

	return u07RedirectToBackups(r)
}

// U07ExecutionCleanup answers POST .../backups/executions/cleanup with the
// failed or the locally deleted rows.
func U07ExecutionCleanup(r *web.Request) *web.Response {
	database, failure := u07FindForDelete(r)
	if failure != nil {
		return failure
	}
	var form struct {
		Mode string `json:"mode"`
	}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	query, err := u07ExecutionsOfDatabase(r.Context(), database)
	if err != nil {
		return web.Fail(err)
	}

	switch form.Mode {
	case "failed":
		deleted, err := u07DeleteExecutionRows(r, query.WhereEq("status", "failed"))
		if err != nil {
			return web.Fail(fmt.Errorf("delete the failed executions of database %s: %w", database.UUID, err))
		}
		u06FlashToast(r, "success", fmt.Sprintf("Cleaned up %d failed backup entries.", deleted))
	case "deleted":
		deleted, err := u07DeleteExecutionRows(r, query.WhereEq("local_storage_deleted", true))
		if err != nil {
			return web.Fail(fmt.Errorf("delete the removed executions of database %s: %w", database.UUID, err))
		}
		if deleted == 0 {
			u06FlashToast(r, "info", "No backup entries found that are deleted from local storage.")
		} else {
			u06FlashToast(r, "success", fmt.Sprintf("Cleaned up %d backup entries deleted from local storage.", deleted))
		}
	default:
		return u07Invalid(map[string]any{"mode": []string{"The selected cleanup mode is invalid."}})
	}

	return u07RedirectToBackups(r)
}

// u07DeleteExecutionRows removes executions and their S3 copy rows.
func u07DeleteExecutionRows(r *web.Request, query *model.Builder[models.ScheduledDatabaseBackupExecution]) (int64, error) {
	executions, err := query.Get(r)
	if err != nil {
		return 0, err
	}
	for index := range executions {
		if _, err := db.Table("database_backup_s3_replicas").Where("execution_id", "=", executions[index].ID).Delete(r); err != nil {
			return 0, err
		}
	}
	if len(executions) == 0 {
		return 0, nil
	}
	deleted, err := model.Query[models.ScheduledDatabaseBackupExecution]().
		WhereIn("id", u07ExecutionIDs(executions)).
		Delete(r)

	return deleted, err
}

// u07ExecutionIDs lists the ids of the executions.
func u07ExecutionIDs(executions []models.ScheduledDatabaseBackupExecution) []int64 {
	ids := make([]int64, 0, len(executions))
	for index := range executions {
		ids = append(ids, executions[index].ID)
	}

	return ids
}

// U07BackupDownload answers GET /download/backup/{executionId}, the route that
// both stacks expose.
func U07BackupDownload(r *web.Request) *web.Response {
	id, ok := u07ParseID(r.PathValue("executionId"))
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	execution, err := model.Query[models.ScheduledDatabaseBackupExecution]().
		WhereEq("id", id).
		With("scheduled_database_backup").
		First(r)
	if db.IsNotFound(err) || execution.ScheduledDatabaseBackup == nil {
		return web.Abort(http.StatusNotFound)
	}
	if err != nil {
		return web.Fail(fmt.Errorf("load backup execution %d: %w", id, err))
	}
	schedule := execution.ScheduledDatabaseBackup
	resource, err := u07ResourceOf(r.Context(), schedule.DatabaseType, schedule.DatabaseID)
	if err != nil {
		return web.Fail(err)
	}
	if resource == nil {
		return web.Abort(http.StatusNotFound)
	}
	if err := auth.Authorize(r.Context(), policies.ManageDatabaseBackups(resource)); err != nil {
		return web.Fail(err)
	}
	database := u07DatabaseFromResource(resource)
	if database == nil {
		return web.Abort(http.StatusNotFound)
	}
	filename := u06StringValue(execution.Filename)

	if filename != "" && !execution.LocalStorageDeleted {
		if response, ok := u07StreamLocalBackup(r, database, &execution, filename); ok {
			return response
		}
	}

	if response, ok := u07StorageBackupCopy(r, schedule, &execution); ok {
		return response
	}

	return web.Abort(http.StatusNotFound)
}

// u07StreamLocalBackup streams the file from the database server when it is
// still there.
func u07StreamLocalBackup(r *web.Request, database *u06Database, execution *models.ScheduledDatabaseBackupExecution, filename string) (*web.Response, bool) {
	if err := containerfiles.ValidatePath(filename, "backup path"); err != nil {
		return nil, false
	}
	server, err := u06Server(r.Context(), database)
	if err != nil || server == nil {
		return nil, false
	}
	remote, err := U07RemoteFor(r.Context(), server)
	if err != nil {
		return nil, false
	}
	check, err := remote.RunLines(r, []string{"test -f " + u07ShellArgument(filename) + " && echo present || echo missing"}, u07RemoteOptions())
	if err != nil || strings.TrimSpace(check) != "present" {
		return nil, false
	}
	name := filename
	if index := strings.LastIndexByte(name, '/'); index >= 0 {
		name = name[index+1:]
	}
	response := web.StreamDownload(name, func(w io.Writer) error {
		return remote.Stream(r, []string{"cat " + u07ShellArgument(filename)}, func(chunk []byte) error {
			_, err := w.Write(chunk)
			return err
		}, u07RemoteOptions())
	})
	response.Header.Set("Content-Type", "application/octet-stream")

	return response, true
}

// u07StorageBackupCopy serves the first live copy in a usable storage of the
// team, the primary storage first, as HasS3Replicas::s3Download() does: a
// redirect to a short-lived presigned URL for S3, a stream through Coolify for
// SFTP, FTPS and WebDAV. A storage that is unreachable or has no such file
// passes to the next copy.
func u07StorageBackupCopy(r *web.Request, schedule *models.ScheduledDatabaseBackup, execution *models.ScheduledDatabaseBackupExecution) (*web.Response, bool) {
	if execution.Filename == nil || *execution.Filename == "" {
		return nil, false
	}
	teamID := u07TeamIDOf(r.Context(), u07DatabaseFromMorph(r.Context(), schedule))
	replicas, err := model.Query[models.DatabaseBackupS3Replica]().
		WhereEq("execution_id", execution.ID).
		WhereEq("s3_uploaded", true).
		WhereEq("s3_storage_deleted", false).
		With("s3").
		OrderBy("id").
		Get(r)
	if err != nil {
		return nil, false
	}
	primary := derefID(schedule.S3StorageID)
	slices.SortStableFunc(replicas, func(a, b models.DatabaseBackupS3Replica) int {
		return u07BoolRank(derefID(b.S3StorageID) == primary) - u07BoolRank(derefID(a.S3StorageID) == primary)
	})
	for index := range replicas {
		storage := replicas[index].S3
		if storage == nil || storage.TeamID != teamID || !storage.IsUsable {
			continue
		}
		if !storage.IsS3() {
			if response, ok := u07StreamStorageCopy(r, storage, *execution.Filename); ok {
				return response, true
			}

			continue
		}
		url, err := filedownload.DownloadURL(storage, strings.TrimLeft(*execution.Filename, "/"), time.Now())
		if err != nil {
			continue
		}

		return web.Redirect(url), true
	}

	return nil, false
}

func u07BoolRank(value bool) int {
	if value {
		return 1
	}

	return 0
}

// u07StreamStorageCopy streams a copy from an SFTP, FTPS or WebDAV storage.
// The response announces the size that the storage reported, so a browser sees
// a cut-off download as failed.
func u07StreamStorageCopy(r *web.Request, storage *models.S3Storage, filename string) (*web.Response, bool) {
	file := filedownload.U07bOpenBackup(r.Context(), storage, filename)
	if file == nil {
		return nil, false
	}
	response := web.StreamDownload(file.Name(), func(w io.Writer) error {
		defer file.Close()

		return file.WriteTo(r.Context(), w)
	})
	response.Header.Set("Content-Type", "application/octet-stream")
	response.Header.Set("Content-Length", strconv.FormatInt(file.Size, 10))

	return response, true
}

// u07ResourceOf resolves the database that a schedule points at.
func u07ResourceOf(ctx context.Context, morph string, id int64) (models.Resource, error) {
	switch morph {
	case models.StandalonePostgresqlMorphName:
		row, err := model.Find[models.StandalonePostgresql](ctx, id)
		return u07ResourceResult(&row, err)
	case models.StandaloneMysqlMorphName:
		row, err := model.Find[models.StandaloneMysql](ctx, id)
		return u07ResourceResult(&row, err)
	case models.StandaloneMariadbMorphName:
		row, err := model.Find[models.StandaloneMariadb](ctx, id)
		return u07ResourceResult(&row, err)
	case models.StandaloneMongodbMorphName:
		row, err := model.Find[models.StandaloneMongodb](ctx, id)
		return u07ResourceResult(&row, err)
	case models.StandaloneRedisMorphName:
		row, err := model.Find[models.StandaloneRedis](ctx, id)
		return u07ResourceResult(&row, err)
	case models.StandaloneKeydbMorphName:
		row, err := model.Find[models.StandaloneKeydb](ctx, id)
		return u07ResourceResult(&row, err)
	case models.StandaloneDragonflyMorphName:
		row, err := model.Find[models.StandaloneDragonfly](ctx, id)
		return u07ResourceResult(&row, err)
	case models.StandaloneClickhouseMorphName:
		row, err := model.Find[models.StandaloneClickhouse](ctx, id)
		return u07ResourceResult(&row, err)
	case models.StandaloneSqliteMorphName:
		row, err := model.Find[models.StandaloneSqlite](ctx, id)
		return u07ResourceResult(&row, err)
	}

	return nil, nil
}

func u07ResourceResult(row models.Resource, err error) (models.Resource, error) {
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	return row, nil
}

// u07DatabaseFromResource wraps a resource in the loader shape that u06Server
// reads.
func u07DatabaseFromResource(resource models.Resource) *u06Database {
	database := &u06Database{
		Model:         resource,
		Type:          resource.Type(),
		ID:            resource.ResourceKey(),
		UUID:          resource.ResourceUUID(),
		Name:          resource.ResourceName(),
		Status:        resource.ResourceStatus(),
		EnvironmentID: resource.ResourceEnvironmentID(),
	}
	switch typed := resource.(type) {
	case *models.StandalonePostgresql:
		database.DestinationType, database.DestinationID = typed.DestinationType, typed.DestinationID
	case *models.StandaloneMysql:
		database.DestinationType, database.DestinationID = typed.DestinationType, typed.DestinationID
	case *models.StandaloneMariadb:
		database.DestinationType, database.DestinationID = typed.DestinationType, typed.DestinationID
	case *models.StandaloneMongodb:
		database.DestinationType, database.DestinationID = typed.DestinationType, typed.DestinationID
	case *models.StandaloneRedis:
		database.DestinationType, database.DestinationID = typed.DestinationType, typed.DestinationID
	case *models.StandaloneKeydb:
		database.DestinationType, database.DestinationID = typed.DestinationType, typed.DestinationID
	case *models.StandaloneDragonfly:
		database.DestinationType, database.DestinationID = typed.DestinationType, typed.DestinationID
	case *models.StandaloneClickhouse:
		database.DestinationType, database.DestinationID = typed.DestinationType, typed.DestinationID
	case *models.StandaloneSqlite:
		database.DestinationType, database.DestinationID = typed.DestinationType, typed.DestinationID
	default:
		return nil
	}

	return database
}

// u07DatabaseFromMorph loads the database of a schedule type and id.
func u07DatabaseFromMorph(ctx context.Context, schedule *models.ScheduledDatabaseBackup) *u06Database {
	resource, err := u07ResourceOf(ctx, schedule.DatabaseType, schedule.DatabaseID)
	if err != nil || resource == nil {
		return &u06Database{}
	}

	return u07DatabaseFromResource(resource)
}

// u07FindForDelete loads the database and checks the delete permission that
// deleting executions needs.
func u07FindForDelete(r *web.Request) (*u06Database, *web.Response) {
	database, failure := u06Find(r)
	if failure != nil {
		return nil, failure
	}
	if err := auth.Authorize(r.Context(), policies.DeleteDatabase(database.resource())); err != nil {
		return nil, web.Fail(err)
	}

	return database, nil
}

// u07RedirectToBackups answers the backups page.
func u07RedirectToBackups(r *web.Request) *web.Response {
	return web.Redirect(u07BackupsHref(r))
}

// u07RemoteOptions are the limits of a backup remote call.
func u07RemoteOptions() containerfiles.RemoteOptions {
	return containerfiles.RemoteOptions{Timeout: 10 * time.Minute}
}

// u07ShellArgument quotes one shell argument.
func u07ShellArgument(value string) string {
	return containerfiles.ShellArgument(value)
}

func derefID(value *int64) int64 {
	if value == nil {
		return 0
	}

	return *value
}
