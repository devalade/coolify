package databases

// U-07: the restore form of a standalone database. A file on the server or an
// uploaded archive is restored into the running database through the import
// engine of E-12, as App\Livewire\Project\Database\ImportForm starts it.

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"regexp"
	"strings"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/cache"
	"go.laravel.com/model"
	"go.laravel.com/str"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/auth/hash"
	"app/internal/backup"
	"app/internal/containerfiles"
	dbimport "app/internal/database"
	"app/models"
	"app/policies"
)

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
	Source            string      `json:"source"`
	Path              string      `json:"path"`
	Password          string      `json:"password"`
	DumpAll           *string     `json:"dump_all"`
	ReplaceExisting   *string     `json:"replace_existing"`
	KeepOwners        *string     `json:"keep_owners"`
	RestoreMySQLUsers *string     `json:"restore_mysql_users"`
	SQLiteDatabase    string      `json:"sqlite_database"`
	Backup            *web.Upload `json:"backup"`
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
		if form.Backup == nil {
			return u07Invalid(map[string]any{"backup": []string{"Please select a file to import."}})
		}
		path, err := u07StoreUpload(form.Backup)
		if err != nil {
			return web.Fail(err)
		}
		defer func() { _ = os.Remove(path) }()
		uploadPath = path
	case "s3":
		return u07Invalid(map[string]any{"source": []string{"Restoring from a backup storage is not available in this build yet."}})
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
	defer func() { _, _ = lock.Release(r.Context()) }()

	server, err := u06Server(r.Context(), database)
	if err != nil {
		return web.Fail(err)
	}
	if server == nil {
		return u07Invalid(map[string]any{"import": []string{"The database server is invalid."}})
	}
	remote, err := u07RemoteFor(r.Context(), server)
	if err != nil {
		return web.Fail(fmt.Errorf("connect to the database server: %w", err))
	}

	importOptions := dbimport.ImportOptions{
		OperationID:        str.Random(40),
		HelperImage:        containerfiles.HelperImage() + ":" + containerfiles.HelperVersion(r.Context()),
		UploadPath:         uploadPath,
		TeamID:             u07TeamIDOf(r.Context(), database),
		AllowAnySourcePath: u07TeamWideWrite(r, database),
		Network:            "coolify",
		Now:                time.Now(),
	}
	transport := u07ImportTransport{remote: remote}
	result, err := dbimport.ImportDatabase(r, transport, resource, source, importOptions)
	if err != nil {
		if refusal, ok := err.(dbimport.ImportError); ok {
			return u07Invalid(map[string]any{"import": []string{refusal.Message}})
		}

		return web.Fail(fmt.Errorf("restore database %s: %w", database.UUID, err))
	}
	if commands := dbimport.ImportCleanupCommands(result.Cleanup, true); len(commands) > 0 {
		if _, err := transport.Run(r, commands); err != nil {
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

// u07StoreUpload copies the uploaded backup to a temporary file that the
// import reads.
func u07StoreUpload(upload *web.Upload) (string, error) {
	source, err := upload.Open()
	if err != nil {
		return "", fmt.Errorf("open the uploaded backup: %w", err)
	}
	defer func() { _ = source.Close() }()
	target, err := os.CreateTemp("", "coolify-database-import-*")
	if err != nil {
		return "", fmt.Errorf("create the uploaded backup: %w", err)
	}
	if _, err := io.Copy(target, source); err != nil {
		_ = target.Close()
		_ = os.Remove(target.Name())

		return "", fmt.Errorf("write the uploaded backup: %w", err)
	}
	if err := target.Close(); err != nil {
		_ = os.Remove(target.Name())

		return "", fmt.Errorf("close the uploaded backup: %w", err)
	}

	return target.Name(), nil
}

// u07ImportTransport runs import commands on the database server.
type u07ImportTransport struct {
	remote containerfiles.Remote
}

func (t u07ImportTransport) Run(ctx context.Context, lines []string) (string, error) {
	return t.remote.RunLines(ctx, lines, containerfiles.RemoteOptions{Timeout: 30 * time.Minute})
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
