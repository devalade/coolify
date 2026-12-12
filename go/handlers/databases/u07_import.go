package databases

// U-07: the restore form of a standalone database. A file on the server or an
// archive that U-27 staged after a chunked upload is restored into the running database through the import
// engine of E-12, as App\Livewire\Project\Database\ImportForm starts it.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/cache"
	laravelconfig "go.laravel.com/config"
	"go.laravel.com/model"
	"go.laravel.com/str"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/auth/hash"
	"app/internal/backup"
	"app/internal/chunkupload"
	"app/internal/containerfiles"
	dbimport "app/internal/database"
	"app/models"
	"app/policies"
)

// U07ImportTimeout is how long a restore request may run. The route default of
// 30 seconds would cancel the copy of a staged backup of up to 10 GiB to the
// server; the restore itself is capped at 30 minutes by its transport and the
// copy of 10 GiB takes about 20 minutes at 10 MB/s.
const U07ImportTimeout = time.Hour

// U07ImportOptions are the restore choices of the form.
type U07ImportOptions struct {
	DumpAll           bool
	ReplaceExisting   bool
	KeepOwners        bool
	RestoreMySQLUsers bool
	SQLiteDatabase    string
}

// u07ImportForm is the restore form.
type u07ImportForm struct {
	Source            string  `json:"source"`
	Path              string  `json:"path"`
	S3StorageUUID     string  `json:"s3_storage_uuid"`
	Password          string  `json:"password"`
	DumpAll           *string `json:"dump_all"`
	ReplaceExisting   *string `json:"replace_existing"`
	KeepOwners        *string `json:"keep_owners"`
	RestoreMySQLUsers *string `json:"restore_mysql_users"`
	SQLiteDatabase    string  `json:"sqlite_database"`
}

// U07Import answers POST .../backups/import: restore a backup.
func U07Import(r *web.Request) *web.Response {
	database, failure := u06Find(r)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.UpdateDatabase(database.resource())); err != nil {
		return web.Fail(err)
	}
	form, err := r.Bind[u07ImportForm]()
	if err != nil {
		return web.Fail(err)
	}
	if !u07PasswordConfirmed(r, form.Password) {
		return u07Invalid(map[string]any{"password": []string{"The provided password is incorrect."}})
	}

	resource := u07ImportResource(r.Context(), database)
	if !dbimport.SupportsDatabaseImport(resource) {
		return u07Invalid(map[string]any{"import": []string{"Restore is not supported for this database type."}})
	}
	if !strings.HasPrefix(database.Status, "running") {
		return u07Invalid(map[string]any{"import": []string{"The database must be running before Coolify can restore a backup."}})
	}
	options := U07ImportOptions{
		DumpAll:           u07Bool(form.DumpAll),
		ReplaceExisting:   u07Bool(form.ReplaceExisting),
		KeepOwners:        u07Bool(form.KeepOwners),
		RestoreMySQLUsers: u07Bool(form.RestoreMySQLUsers),
		SQLiteDatabase:    strings.TrimSpace(form.SQLiteDatabase),
	}

	source := dbimport.ImportSource{
		Type:              form.Source,
		Path:              strings.TrimSpace(form.Path),
		DumpAll:           options.DumpAll,
		ReplaceExisting:   options.ReplaceExisting,
		KeepOwners:        options.KeepOwners,
		SQLiteDatabase:    options.SQLiteDatabase,
		RestoreMySQLUsers: options.RestoreMySQLUsers,
	}
	uploadPath := ""
	var s3Storage *dbimport.E12bS3Storage
	var s3Objects dbimport.E12bS3Objects
	switch form.Source {
	case "server":
		if source.Path == "" {
			return u07Invalid(map[string]any{"path": []string{"The File path on the server field is required."}})
		}
		if !u07ValidServerPath(source.Path) {
			return u07Invalid(map[string]any{"path": []string{"Invalid file path. Path must be absolute and contain only safe characters."}})
		}
		if !u07AllowsSourcePath(r.Context(), database, source.Path) {
			return u07Invalid(map[string]any{"path": []string{dbimport.DatabaseImportOwnBackupsOnly}})
		}
	case "upload":
		// The browser sent the file in chunks to POST /upload/backup/{uuid}
		// (U-27), which staged the merged file for this database.
		staged, ok := chunkupload.StagedFile(laravelconfig.From(r).App.StoragePath("app"), database.UUID)
		if !ok {
			return u07Invalid(map[string]any{"import": []string{"The completed upload was not found."}})
		}
		if info, err := os.Stat(staged); err != nil || !info.Mode().IsRegular() {
			return u07Invalid(map[string]any{"import": []string{"The completed upload was not found."}})
		}
		uploadPath = staged
	case "s3":
		if source.Path == "" {
			return u07Invalid(map[string]any{"path": []string{"Please provide a file path."}})
		}
		storage, objects, err := u07ImportStorage(r.Context(), database, form.S3StorageUUID)
		if err != nil {
			return u07ImportFailure(database, err)
		}
		source.S3StorageUUID = strings.TrimSpace(form.S3StorageUUID)
		s3Storage, s3Objects = storage, objects
	default:
		return u07Invalid(map[string]any{"source": []string{"Please select a file to import."}})
	}

	lock := cache.Lock(dbimport.DatabaseImportLockKey(database.UUID), time.Duration(dbimport.DatabaseImportLockSeconds)*time.Second)
	acquired, err := lock.Acquire(r.Context())
	if err != nil {
		return web.Fail(fmt.Errorf("lock the import of database %s: %w", database.UUID, err))
	}
	if !acquired {
		return u07Invalid(map[string]any{"import": []string{"A database import is already running."}})
	}
	defer func() {
		// A cancelled request must still free the lock, or the next import waits
		// for it to expire.
		releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Second)
		defer cancel()
		_, _ = lock.Release(releaseCtx)
	}()
	if form.Source == "server" {
		// A file on the server replaces an upload that was not imported, as
		// discardStagedUpload() does under the same lock.
		if staged, ok := chunkupload.StagedFile(laravelconfig.From(r).App.StoragePath("app"), database.UUID); ok {
			_ = os.Remove(staged)
		}
	}

	server, err := u06Server(r.Context(), database)
	if err != nil {
		return web.Fail(err)
	}
	if server == nil {
		return u07Invalid(map[string]any{"import": []string{"The database server is invalid."}})
	}
	remote, err := U07RemoteFor(r.Context(), server)
	if err != nil {
		return web.Fail(fmt.Errorf("connect to the database server: %w", err))
	}

	importOptions := dbimport.ImportOptions{
		OperationID:        str.Random(40),
		HelperImage:        containerfiles.HelperImage() + ":" + containerfiles.HelperVersion(r.Context()),
		RcloneImage:        containerfiles.HelperImage() + ":" + containerfiles.HelperVersion(r.Context()),
		UploadPath:         uploadPath,
		S3Storage:          s3Storage,
		S3Objects:          s3Objects,
		TeamID:             u07TeamIDOf(r.Context(), database),
		AllowAnySourcePath: u07TeamWideWrite(r, database),
		Network:            "coolify",
		Now:                time.Now(),
	}
	transport := u07ImportTransport{remote: remote}
	result, err := dbimport.ImportDatabase(r, transport, resource, source, importOptions)
	if uploadPath != "" && u07DiscardsStagedUpload(r.Context(), err) {
		_ = os.Remove(uploadPath)
	}
	if err != nil {
		if refusal, ok := err.(dbimport.ImportError); ok {
			return u07Invalid(map[string]any{"import": []string{refusal.Message}})
		}

		return web.Fail(fmt.Errorf("restore database %s: %w", database.UUID, err))
	}
	if commands := dbimport.ImportCleanupCommands(result.Cleanup, true); len(commands) > 0 {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 2*time.Minute)
		defer cancel()
		if _, err := transport.Run(cleanup, commands); err != nil {
			// The restore succeeded; a stray temporary file is not worth failing it.
			slog.WarnContext(r.Context(), "clean up a database import failed", "database", database.UUID, "error", err)
		}
	}

	audit.LogRequest(r, "ui.database.import_started", map[string]any{
		"team_id":          u07TeamIDOf(r.Context(), database),
		"database_uuid":    database.UUID,
		"database_name":    database.Name,
		"source":           form.Source,
		"replace_existing": options.ReplaceExisting,
	}, "info")
	u06FlashToast(r, "success", "Database restore finished.")

	return u07RedirectToBackups(r)
}

// u07ImportCheckForm is the "Check file" request of the storage source.
type u07ImportCheckForm struct {
	S3StorageUUID string `json:"s3_storage_uuid"`
	Path          string `json:"path"`
}

// U07ImportCheck answers POST .../backups/import/check: whether the file of a
// storage source exists and fits the import limit, and the SQLite file that it
// restores into.
func U07ImportCheck(r *web.Request) *web.Response {
	database, failure := u06Find(r)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.UpdateDatabase(database.resource())); err != nil {
		return web.Fail(err)
	}
	form, err := r.Bind[u07ImportCheckForm]()
	if err != nil {
		return web.Fail(err)
	}
	path := strings.TrimSpace(form.Path)
	if path == "" {
		return u07CheckRefusal("Please provide a file path.")
	}
	_, objects, err := u07ImportStorage(r.Context(), database, form.S3StorageUUID)
	if err == nil {
		var size int64
		size, err = dbimport.U07bCheckImportFile(r.Context(), u07ImportResource(r.Context(), database), path,
			u07TeamIDOf(r.Context(), database), u07TeamWideWrite(r, database), objects)
		if err == nil {
			sqliteFile := ""
			if sqlite, ok := database.Model.(*models.StandaloneSqlite); ok {
				if file := sqlite.DefaultRestoreFile(&path); file != nil {
					sqliteFile = *file
				}
			}

			return web.JSON(map[string]any{"size": size, "sqliteDatabase": sqliteFile})
		}
	}
	var refusal dbimport.ImportError
	if errors.As(err, &refusal) {
		return u07CheckRefusal(refusal.Message)
	}
	slog.WarnContext(r.Context(), "check a database import file failed", "database", database.UUID, "error", err)

	return u07CheckRefusal("The storage could not be read. Check its settings and try again.")
}

func u07CheckRefusal(message string) *web.Response {
	return web.JSON(map[string]any{"message": message}).WithStatus(http.StatusUnprocessableEntity)
}

// u07ImportStorage resolves the storage of an s3 source for this database: it
// must belong to the team and be usable, and its endpoint must pass the address
// policy of the instance.
func u07ImportStorage(ctx context.Context, database *u06Database, reference string) (*dbimport.E12bS3Storage, dbimport.E12bS3Objects, error) {
	if strings.TrimSpace(reference) == "" {
		return nil, nil, dbimport.NewImportError("Please select a storage.", 422)
	}
	storage, err := dbimport.U07bFindImportStorage(ctx, u07TeamIDOf(ctx, database), reference)
	if err != nil {
		return nil, nil, err
	}

	return dbimport.U07bPrepareImportStorage(ctx, storage)
}

// u07ImportFailure shows a refusal of the import engine and reports any other
// error.
func u07ImportFailure(database *u06Database, err error) *web.Response {
	var refusal dbimport.ImportError
	if errors.As(err, &refusal) {
		return u07Invalid(map[string]any{"import": []string{refusal.Message}})
	}

	return web.Fail(fmt.Errorf("prepare the import of database %s: %w", database.UUID, err))
}

// u07DiscardsStagedUpload reports whether the staged upload is deleted after an
// import. It is kept when the request stopped (the route timeout, a shutdown or
// a client that left), because the backup was not restored and the user can
// retry, and after a refusal before the copy. It is deleted after a restore,
// after a failure past the copy, and after a refusal that marks the file as
// unsafe.
func u07DiscardsStagedUpload(ctx context.Context, err error) bool {
	if err == nil {
		return true
	}
	if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, web.ErrShutdown) {
		return false
	}
	var refusal dbimport.ImportError
	if errors.As(err, &refusal) {
		return refusal.DiscardUpload
	}

	return true
}

// u07ImportTransport runs import commands on the database server.
type u07ImportTransport struct {
	remote containerfiles.Remote
}

func (t u07ImportTransport) Run(ctx context.Context, lines []string) (string, error) {
	return t.remote.RunLines(ctx, lines, containerfiles.RemoteOptions{Timeout: 30 * time.Minute})
}

// RunWithInput passes the storage credentials on the stdin of the SSH process,
// so they are in the arguments of no process.
func (t u07ImportTransport) RunWithInput(ctx context.Context, lines []string, input string) (string, error) {
	if len(lines) != 1 {
		return "", fmt.Errorf("run a stdin command: %d lines, want one", len(lines))
	}

	return t.remote.RunCommand(ctx, lines[0], input, containerfiles.RemoteOptions{Timeout: 5 * time.Minute, NoSudo: true})
}

func (t u07ImportTransport) Copy(ctx context.Context, localPath, remotePath string) error {
	return t.remote.Upload(ctx, localPath, remotePath)
}

// u07ImportResource describes the database to the import engine.
func u07ImportResource(ctx context.Context, database *u06Database) dbimport.ImportResource {
	resource := dbimport.ImportResource{
		Type:         database.Type,
		DatabaseType: database.Type,
		UUID:         database.UUID,
		Name:         database.Name,
		Image:        database.Image,
		Status:       database.Status,
		Container:    database.UUID,
		SQLiteFiles:  u07SQLiteFiles(database),
	}
	server, err := u06Server(ctx, database)
	if err != nil || server == nil {
		return resource
	}
	resource.ServerID = server.ID
	resource.Server = dbimport.Server{
		UUID:         server.UUID,
		Name:         server.Name,
		IP:           server.IP,
		User:         server.User,
		IsFunctional: server.IsFunctional(),
	}

	return resource
}

// databaseImportSupported reports whether the engine can restore this database.
func databaseImportSupported(resource dbimport.ImportResource) bool {
	return dbimport.SupportsDatabaseImport(resource)
}

// databaseRestoreCommand is the preview of the restore script.
func databaseRestoreCommand(resource dbimport.ImportResource, options U07ImportOptions) string {
	command, err := dbimport.BuildRestoreCommand(resource, "<temp_backup_file>", dbimport.ImportRestoreOptions{
		DumpAll:           options.DumpAll,
		ReplaceExisting:   options.ReplaceExisting,
		KeepOwners:        options.KeepOwners,
		SQLiteDatabase:    options.SQLiteDatabase,
		RestoreMySQLUsers: options.RestoreMySQLUsers,
	})
	if err != nil {
		return ""
	}

	return command
}

// u07ValidServerPath is validateServerPath(): an absolute path without shell
// metacharacters.
func u07ValidServerPath(path string) bool {
	if !strings.HasPrefix(path, "/") {
		return false
	}
	for _, forbidden := range []string{"..", "$(", "`", "|", ";", "&", ">", "<", "\n", "\r", "\x00", "'", `"`, `\`} {
		if strings.Contains(path, forbidden) {
			return false
		}
	}

	return u07ServerPathPattern.MatchString(path)
}

var u07ServerPathPattern = regexp.MustCompile(`^[a-zA-Z0-9.\-_/\s]+$`)

// u07AllowsSourcePath reports whether the path is one of the backups of this
// database, for a user without write access on the whole team.
func u07AllowsSourcePath(ctx context.Context, database *u06Database, path string) bool {
	if u07TeamWideWrite(ctx, database) {
		return true
	}
	teamID := u07TeamIDOf(ctx, database)
	pattern := `^` + regexp.QuoteMeta(backup.E18BackupRoot+"/databases/") + `[^/]*-` + regexp.QuoteMeta(fmt.Sprint(teamID)) +
		`/[^/]*-` + regexp.QuoteMeta(database.UUID) + `/[^/]+$`
	matcher, err := regexp.Compile(pattern)
	if err != nil {
		return false
	}

	return matcher.MatchString("/" + strings.TrimLeft(path, "/"))
}

// u07PasswordConfirmed is verifyPasswordConfirmation(): the two-step dialog of
// a destructive action can be skipped for a confirmed session, an OAuth-only
// user, or an instance that turns it off.
func u07PasswordConfirmed(r *web.Request, password string) bool {
	settings, err := models.InstanceSettingsFor(r.Context())
	if err == nil && settings.DisableTwoStepConfirmation {
		return true
	}
	user := models.CurrentUser(r.Context())
	if user == nil || !user.HasPassword() {
		return true
	}
	identities, err := model.Query[models.OauthIdentity]().WhereEq("user_id", user.ID).Count(r)
	if err == nil && identities > 0 {
		return true
	}
	if confirmed, ok := r.Session().Get("auth.password_confirmed_at").(int64); ok {
		if time.Since(time.Unix(confirmed, 0)) < 10800*time.Second {
			return true
		}
	}
	if password == "" || user.Password == nil {
		return false
	}

	return hash.Verify(password, *user.Password)
}
