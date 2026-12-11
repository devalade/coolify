package database

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"app/internal/backup"
	"app/internal/docker"
)

// DatabaseImportMaxBytes is the largest backup that an import accepts (10 GiB).
const DatabaseImportMaxBytes = 10 * 1024 * 1024 * 1024

// DatabaseImportLockSeconds is how long the import lock lives (30 minutes).
const DatabaseImportLockSeconds = 1800

// DatabaseImportOwnBackupsOnly is the refusal of a source outside the backups of
// this database, for a user without write access on the whole team.
const DatabaseImportOwnBackupsOnly = "You can import only backups of this database. Importing other files needs write access on the whole team."

// DatabaseImportLockKey is the cache lock of one database import.
func DatabaseImportLockKey(resourceUUID string) string {
	return "database-import:" + resourceUUID
}

// DatabaseImportJobTimeoutSeconds is the CoolifyTask timeout of an import: the
// SSH command timeout plus a margin, kept below the queue worker timeout.
func DatabaseImportJobTimeoutSeconds(sshTimeout, workerTimeout int) int {
	const margin = 300
	timeout := sshTimeout + margin
	if workerTimeout <= 0 {
		return timeout
	}

	return min(timeout, workerTimeout-margin)
}

// DatabaseImportContainerPath is where the restore script sees the backup.
func DatabaseImportContainerPath(operationID string) string {
	return "/tmp/restore_" + operationID
}

// DatabaseImportScriptPath is the restore script on the server and in the container.
func DatabaseImportScriptPath(operationID string) string {
	return "/tmp/restore_" + operationID + ".sh"
}

// DatabaseImportServerPath is the uploaded backup on the server.
func DatabaseImportServerPath(operationID string) string {
	return "/tmp/database-import-" + operationID
}

// ImportError is a refusal that the caller shows to the user and maps to an
// HTTP status.
type ImportError struct {
	Message string
	Status  int
	// DiscardUpload marks a refusal that makes the staged upload useless: the
	// caller deletes the file instead of keeping it for a retry.
	DiscardUpload bool
}

func (e ImportError) Error() string {
	return e.Message
}

// NewImportError refuses an import with the status that the API returns.
func NewImportError(message string, status int) ImportError {
	if status == 0 {
		status = 422
	}

	return ImportError{Message: message, Status: status}
}

// ImportSource is where the backup comes from, as the form and the API fill it.
type ImportSource struct {
	// Type is "server", "upload" or "s3".
	Type              string
	UploadID          string
	Path              string
	S3StorageUUID     string
	DumpAll           bool
	ReplaceExisting   bool
	KeepOwners        bool
	SQLiteDatabase    string
	RestoreMySQLUsers bool
}

// Validate refuses a source type that the import does not know.
func (s ImportSource) Validate() error {
	switch s.Type {
	case "server", "upload", "s3":
		return nil
	}

	return NewImportError("Invalid database import source.", 400)
}

// ImportResource is the database that a backup is restored into.
type ImportResource struct {
	// Type is the morph name without the namespace, for example
	// "standalone-postgresql".
	Type string
	// DatabaseType is the engine of a service database ("postgresql", "mysql",
	// ...). A standalone database names its engine in Type.
	DatabaseType      string
	IsServiceDatabase bool

	UUID     string
	Name     string
	Image    string
	Status   string
	ServerID int64
	Server   Server
	Network  string
	// ServiceUUID is the uuid of the service stack of a service database. It
	// names the backup folder of the database.
	ServiceUUID string
	// Container is the container name: the uuid of a standalone database or
	// "<name>-<service uuid>" of a service database.
	Container string
	// SQLiteFiles are the database files of a SQLite database.
	SQLiteFiles []string
}

// ImportOptions are the host-side inputs of an import.
type ImportOptions struct {
	// OperationID names the temporary paths. The caller generates it.
	OperationID string
	// HelperImage is the Coolify helper with its version, for compressed
	// backups and for an S3 storage. Empty keeps the plain `docker cp` path only.
	HelperImage string
	// RcloneImage is the rclone image with its version, for an SFTP, FTPS or
	// WebDAV storage.
	RcloneImage string
	// UploadPath is the staged local file of a completed upload. The caller
	// removes the staged upload after the import.
	UploadPath string

	// TeamID is the team of the database. An import without write access on the
	// whole team may read only the backups of the database.
	TeamID int64
	// AllowAnySourcePath reports that the caller allowed any path, from the
	// useTeamCredentials gate.
	AllowAnySourcePath bool
	// Network is the Docker network of the database. Empty means "coolify".
	Network string
	// Now is the clock of the presigned URL of a curl transfer.
	Now time.Time
	// S3Storage is the storage that serves an s3 source. Nil means that no
	// usable storage of the team has the uuid of the source.
	S3Storage *E12bS3Storage
	// S3Objects reads the object of an s3 source. Nil uses S3Storage over HTTP.
	S3Objects E12bS3Objects
}

// ImportCleanup is the data that the finish event needs to remove the helper
// containers and the temporary files of an import. It has no credentials.
type ImportCleanup struct {
	Container         string
	ContainerTmpPath  string
	ScriptPath        string
	ServerID          int64
	OperationUUID     string
	ContainerName     string
	ServerTmpPath     string
	CredentialTmpPath string
}

// ImportResult is what the caller stores on the import activity.
type ImportResult struct {
	OperationID string
	Cleanup     ImportCleanup
	// ContainerPath is where the backup landed in the database container.
	ContainerPath string
}

// ImportTransport runs commands on the server and copies a local file to it.
// Transport already runs the commands; Copy records an upload.
type ImportTransport interface {
	Run(ctx context.Context, lines []string) (string, error)
	Copy(ctx context.Context, localPath, remotePath string) error
}

// ImportDatabase restores a backup into a running database. The caller checks
// that the user may read the source path and that no other operation of the
// database runs; the engine checks the format and the paths that it sends.
func ImportDatabase(ctx context.Context, transport ImportTransport, resource ImportResource, source ImportSource, options ImportOptions) (ImportResult, error) {
	if err := source.Validate(); err != nil {
		return ImportResult{}, err
	}
	if !SupportsDatabaseImport(resource) {
		return ImportResult{}, NewImportError("Database imports are not supported for this database type.", 422)
	}
	if !strings.HasPrefix(resource.Status, "running") {
		return ImportResult{}, NewImportError("The database must be running before an import can start.", 422)
	}
	if !resource.Server.IsFunctional {
		return ImportResult{}, NewImportError("The database server is not reachable.", 400)
	}
	if resource.Container == "" || !e12ValidContainerName(resource.Container) {
		return ImportResult{}, NewImportError("The database server or container is invalid.", 400)
	}
	sqliteFile, err := e12SQLiteRestoreTarget(resource, source)
	if err != nil {
		return ImportResult{}, err
	}

	operationID := options.OperationID
	if operationID == "" {
		return ImportResult{}, errors.New("database import needs an operation id")
	}
	containerPath := DatabaseImportContainerPath(operationID)
	scriptPath := DatabaseImportScriptPath(operationID)
	cleanup := ImportCleanup{
		Container:        resource.Container,
		ContainerTmpPath: containerPath,
		ScriptPath:       scriptPath,
		ServerID:         resource.ServerID,
		OperationUUID:    operationID,
	}

	commands := []string{}
	switch source.Type {
	case "upload":
		if options.UploadPath == "" {
			return ImportResult{}, NewImportError("The completed upload was not found.", 422)
		}
		if DatabaseImportType(resource) == "postgresql" && backup.FileContainsPostgresProgramExecution(options.UploadPath) {
			refusal := NewImportError("The uploaded backup contains disallowed PostgreSQL restore directives.", 422)
			refusal.DiscardUpload = true

			return ImportResult{}, refusal
		}
		serverPath := DatabaseImportServerPath(operationID)
		magic, err := e12FileMagic(options.UploadPath)
		if err != nil {
			return ImportResult{}, fmt.Errorf("read the uploaded backup: %w", err)
		}
		// scp gives the file on the server the mode of the local file. Mode 0600
		// keeps it private in the shared /tmp.
		if err := os.Chmod(options.UploadPath, 0o600); err != nil {
			return ImportResult{}, NewImportError("Could not protect the uploaded backup before the copy to the server.", 422)
		}
		// The copy creates the file before its first byte arrives, so a copy
		// that fails or is canceled leaves a partial file: it is part of the
		// cleanup from here on.
		cleanup.ServerTmpPath = serverPath
		if err := transport.Copy(ctx, options.UploadPath, serverPath); err != nil {
			e12CleanUp(ctx, transport, cleanup)

			return ImportResult{}, fmt.Errorf("copy the uploaded backup to the server: %w", err)
		}
		var copyErr error
		commands, copyErr = e12CopyIntoContainer(ctx, transport, serverPath, magic, resource, operationID, containerPath, options, &cleanup)
		if copyErr != nil {
			e12CleanUp(ctx, transport, cleanup)

			return ImportResult{}, copyErr
		}
		commands = append(commands, "rm -f "+docker.EscapeShellValue(serverPath))
	case "server":
		if err := e12AssertServerPath(source.Path); err != nil {
			return ImportResult{}, err
		}
		sizeOutput, err := transport.Run(ctx, []string{"stat -c %s -- " + docker.EscapeShellValue(source.Path)})
		if err != nil {
			return ImportResult{}, fmt.Errorf("read the size of the backup: %w", err)
		}
		size, err := strconv.ParseInt(strings.TrimSpace(sizeOutput), 10, 64)
		if err != nil || size < 1 || size > DatabaseImportMaxBytes {
			return ImportResult{}, NewImportError("The backup file is empty or exceeds the 10 GiB limit.", 422)
		}
		magic, err := transport.Run(ctx, []string{"head -c 6 -- " + docker.EscapeShellValue(source.Path) + " | od -An -tx1"})
		if err != nil {
			return ImportResult{}, fmt.Errorf("read the format of the backup: %w", err)
		}
		commands, err = e12CopyIntoContainer(ctx, transport, source.Path, magic, resource, operationID, containerPath, options, &cleanup)
		if err != nil {
			return ImportResult{}, err
		}
	case "s3":
		var storageErr error
		commands, storageErr = e12bStorageCommands(ctx, transport, resource, source, options, &cleanup)
		if storageErr != nil {
			return ImportResult{}, storageErr
		}
	}

	if safety := BuildPostgresSafetyCommand(resource, resource.Container, containerPath); safety != nil {
		commands = append(commands, *safety)
	}
	restore, err := BuildRestoreCommand(resource, containerPath, ImportRestoreOptions{
		DumpAll:           source.DumpAll,
		ReplaceExisting:   source.ReplaceExisting,
		KeepOwners:        source.KeepOwners,
		SQLiteDatabase:    sqliteFile,
		RestoreMySQLUsers: source.RestoreMySQLUsers,
	})
	if err != nil {
		return ImportResult{}, err
	}
	encoded := base64.StdEncoding.EncodeToString([]byte(restore))
	commands = append(commands,
		"echo '"+encoded+"' | base64 -d > "+docker.EscapeShellValue(scriptPath),
		"chmod +x "+docker.EscapeShellValue(scriptPath),
		"docker cp "+docker.EscapeShellValue(scriptPath)+" "+docker.EscapeShellValue(resource.Container+":"+scriptPath),
		"rm -f "+docker.EscapeShellValue(scriptPath),
		// The restore reports its own 124 and 255 as 1: Coolify reads those exit
		// codes of the SSH command as a local timeout or a lost connection.
		"docker exec "+docker.EscapeShellValue(resource.Container)+" sh -c "+docker.EscapeShellValue(`"$0"; status=$?; [ "$status" -ne 124 ] && [ "$status" -ne 255 ] || status=1; exit "$status"`)+" "+docker.EscapeShellValue(scriptPath),
	)

	result := ImportResult{OperationID: operationID, Cleanup: cleanup, ContainerPath: containerPath}
	_, restoreErr := transport.Run(ctx, commands)

	// The finish listener removes the temporary files, also when the restore
	// failed, so a failed import does not leave them on the server or in the
	// container.
	if err := e12CleanUp(ctx, transport, cleanup); err != nil && restoreErr == nil {
		return result, fmt.Errorf("clean up after the database import: %w", err)
	}
	if restoreErr != nil {
		return result, restoreErr
	}

	return result, nil
}

// e12CleanUpTimeout is how long the cleanup of a failed or canceled import may
// take.
const e12CleanUpTimeout = 2 * time.Minute

// e12CleanUp removes the temporary files and helper containers of an import.
// It runs on a context that the caller's cancellation does not reach: a
// canceled import is the case that leaves files behind. After a cancellation
// the SSH session is gone and its restore can still run, so the cleanup also
// stops it.
func e12CleanUp(ctx context.Context, transport ImportTransport, cleanup ImportCleanup) error {
	commands := ImportCleanupCommands(cleanup, ctx.Err() != nil)
	if len(commands) == 0 {
		return nil
	}
	detached, cancel := context.WithTimeout(context.WithoutCancel(ctx), e12CleanUpTimeout)
	defer cancel()
	_, err := transport.Run(detached, commands)

	return err
}

// e12CopyIntoContainer copies a backup into the database container. bz2, xz and
// zip backups go through the Coolify helper image, because database images do
// not ship those tools.
func e12CopyIntoContainer(ctx context.Context, transport ImportTransport, path, magic string, resource ImportResource, operationID, containerPath string, options ImportOptions, cleanup *ImportCleanup) ([]string, error) {
	magic = e12HexOnly(strings.ToLower(magic))
	if !e12CompressedMagic.MatchString(magic) {
		return []string{"docker cp " + docker.EscapeShellValue(path) + " " + docker.EscapeShellValue(resource.Container+":"+containerPath)}, nil
	}
	if options.HelperImage == "" {
		return nil, errors.New("a compressed database backup needs the helper image")
	}

	helper := "backup-decompress-" + operationID
	start := []string{
		"docker rm -f " + docker.EscapeShellValue(helper) + " 2>/dev/null || true",
		"docker run -d --network none --name " + docker.EscapeShellValue(helper) + " " + docker.EscapeShellValue(options.HelperImage) + " sleep 86400",
	}
	if _, err := transport.Run(ctx, start); err != nil {
		_, _ = transport.Run(ctx, []string{"docker rm -f " + docker.EscapeShellValue(helper) + " 2>/dev/null || true"})
		return nil, NewImportError("Unable to start the backup decompression helper.", 422)
	}
	cleanup.ContainerName = helper

	commands := []string{"docker cp " + docker.EscapeShellValue(path) + " " + docker.EscapeShellValue(helper+":/tmp/restore")}
	commands = append(commands, e12StreamFromHelper(helper, resource.Container, containerPath)...)
	commands = append(commands, "docker rm -f "+docker.EscapeShellValue(helper)+" 2>/dev/null || true")

	return commands, nil
}

// e12StreamFromHelper prepares /tmp/restore in a helper container, then streams
// it into the database container. Preparing first keeps decompression failures
// from being lost in a pipe.
func e12StreamFromHelper(helper, container, containerPath string) []string {
	target := docker.EscapeShellValue(containerPath)
	writer := `cat > ` + target + ` && [ -s ` + target + ` ] || { echo 'The backup is empty or could not be read.' >&2; exit 1; }`

	return []string{
		"docker exec " + docker.EscapeShellValue(helper) + " sh -c " + docker.EscapeShellValue(BuildNormalizeScript("/tmp/restore", "/tmp/restore.prepared")),
		"docker exec " + docker.EscapeShellValue(helper) + " cat /tmp/restore.prepared | docker exec -i " + docker.EscapeShellValue(container) + " sh -c " + docker.EscapeShellValue(writer),
	}
}

// ImportCleanupCommands removes the helper containers and the temporary files
// of an import. The stop variant also stops a restore that still runs after its
// SSH session ended.
func ImportCleanupCommands(cleanup ImportCleanup, stopRestore bool) []string {
	commands := []string{}
	if stopRestore && cleanup.Container != "" && e12UUID.MatchString(cleanup.OperationUUID) {
		commands = append(commands, e12StopRestoreCommand(cleanup.Container, cleanup.OperationUUID))
	}
	if cleanup.ContainerName != "" {
		commands = append(commands, "docker rm -f "+docker.EscapeShellValue(cleanup.ContainerName)+" 2>/dev/null || true")
	}
	if e12SafeTmpPath(cleanup.ServerTmpPath) {
		commands = append(commands, "rm -f "+docker.EscapeShellValue(cleanup.ServerTmpPath)+" 2>/dev/null || true")
	}
	if e12SafeTmpPath(cleanup.CredentialTmpPath) {
		commands = append(commands, "rm -f "+docker.EscapeShellValue(cleanup.CredentialTmpPath)+" 2>/dev/null || true")
	}
	if cleanup.Container != "" {
		for _, path := range []string{cleanup.ContainerTmpPath, cleanup.ScriptPath} {
			if e12SafeTmpPath(path) {
				commands = append(commands, "docker exec "+docker.EscapeShellValue(cleanup.Container)+" rm -f "+docker.EscapeShellValue(path)+" 2>/dev/null || true")
			}
		}
	}

	return commands
}

// e12StopRestoreCommand stops a restore that still runs in the database container
// after its SSH session ended. It selects the processes with the unique
// operation path and all their child processes, then stops them from the bottom
// up: SIGTERM for the first rounds, SIGKILL after.
func e12StopRestoreCommand(container, operationUUID string) string {
	script := strings.NewReplacer(
		"__OPERATION_PATH__", docker.EscapeShellValue("/tmp/restore_"+operationUUID),
		"__ROUNDS__", "1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20 21 22 23 24 25 26 27 28 29 30",
		"__TERM_ROUNDS__", "10",
	).Replace(e12StopRestoreScript)

	return "docker exec " + docker.EscapeShellValue(container) + " sh -c " + docker.EscapeShellValue(script) + " 2>/dev/null || true"
}

// e12StopRestoreScript has no command substitution, so the non-root sudo parser
// does not change it.
const e12StopRestoreScript = `op=__OPERATION_PATH__
info() {
  pp=; st=
  while read -r k v rest; do
    case "$k" in PPid:) pp=$v ;; State:) st=$v ;; esac
  done 2>/dev/null < "/proc/$1/status"
}
skip=" $$ "
p=$$
while [ "$p" -gt 1 ] 2>/dev/null; do
  info "$p"
  [ -n "$pp" ] || break
  skip="$skip$pp "
  p=$pp
done
scan() {
  all=; zombies=; pids=
  for d in /proc/[0-9]*; do
    p=${d#/proc/}
    case "$skip" in *" $p "*) continue ;; esac
    info "$p"
    [ -n "$pp" ] || continue
    all="$all $p:$pp"
    if [ "$st" = Z ]; then zombies="$zombies $p"; continue; fi
    if tr '\000' ' ' < "$d/cmdline" 2>/dev/null | grep -qF -- "$op"; then pids="$pids $p"; fi
  done
  found=1
  while [ -n "$found" ]; do
    found=
    for e in $all; do
      p=${e%%:*}
      case "$pids " in *" $p "*) continue ;; esac
      case "$pids " in *" ${e#*:} "*) pids="$pids $p"; found=1 ;; esac
    done
  done
}
roots=
for round in __ROUNDS__; do
  scan
  [ -n "$pids" ] || exit 0
  sig=TERM
  [ "$round" -le __TERM_ROUNDS__ ] || sig=KILL
  previous=$roots; roots=; targets=
  for e in $all; do
    p=${e%%:*}; pp=${e#*:}
    case "$pids " in *" $p "*) ;; *) continue ;; esac
    case "$zombies " in *" $p "*) continue ;; esac
    case "$all " in *":$p "*) continue ;; esac
    [ "$pp" != 1 ] || continue
    case "$pids " in
      *" $pp "*) targets="$targets $p" ;;
      *) roots="$roots $p"; case "$previous " in *" $p "*) targets="$targets $p" ;; esac ;;
    esac
  done
  if [ -n "$targets" ]; then
    echo "Stopping the database import processes ($sig):$targets"
    kill -$sig $targets 2>/dev/null
  fi
  sleep 1
done
echo "Some database import processes still run:$pids" >&2
exit 0
`

// e12SQLiteRestoreTarget is the file of the database that a SQLite backup is
// restored into.
func e12SQLiteRestoreTarget(resource ImportResource, source ImportSource) (string, error) {
	if DatabaseImportType(resource) != "sqlite" {
		return "", nil
	}
	file := source.SQLiteDatabase
	if file == "" {
		file = e12DefaultRestoreFile(resource.SQLiteFiles, source.Path)
	}
	if file == "" || !e12ContainsString(resource.SQLiteFiles, file) {
		return "", NewImportError("The SQLite database file is not one of the files of this database.", 422)
	}

	return file, nil
}

// e12DefaultRestoreFile is the file whose name appears in the backup name, else
// the first file.
func e12DefaultRestoreFile(files []string, backupName string) string {
	name := e12BaseName(backupName)
	matches := make([]string, 0, len(files))
	for _, file := range files {
		if name == file || strings.HasPrefix(name, file+".") || strings.HasPrefix(name, "sqlite-backup-"+file+"-") {
			matches = append(matches, file)
		}
	}
	longest := ""
	for _, match := range matches {
		if len(match) > len(longest) {
			longest = match
		}
	}
	if longest != "" {
		return longest
	}
	if len(files) > 0 {
		return files[0]
	}

	return ""
}

// e12AssertServerPath refuses a path that is not absolute or that a shell could
// read as more than a file name.
func e12AssertServerPath(path string) error {
	if path == "" || !strings.HasPrefix(path, "/") || e12UnsafeServerPath.MatchString(path) {
		return NewImportError("The server path is invalid.", 422)
	}

	return nil
}

var (
	e12UnsafeServerPath = regexp.MustCompile("(\\.\\.|[$()`|;&><\r\n\x00'\"\\\\])")
	e12CompressedMagic  = regexp.MustCompile(`^(425a68|fd377a585a00|504b0304)`)
	e12ContainerName    = regexp.MustCompile(`\A[a-zA-Z0-9][a-zA-Z0-9._-]*\z`)
	e12HexCharacters    = regexp.MustCompile(`[^0-9a-f]`)
	e12UUID             = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
)

// e12ValidContainerName mirrors ValidationPatterns::isValidContainerName.
func e12ValidContainerName(name string) bool {
	return e12ContainerName.MatchString(name)
}

// e12FileMagic is the first six bytes of a local file, hex encoded.
func e12FileMagic(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	buffer := make([]byte, 6)
	read, err := file.Read(buffer)
	if err != nil && read == 0 {
		return "", err
	}

	return hex.EncodeToString(buffer[:read]), nil
}

func e12HexOnly(value string) string {
	return e12HexCharacters.ReplaceAllString(value, "")
}

// e12SafeTmpPath mirrors isSafeTmpPath: a decoded path under /tmp without a
// traversal.
func e12SafeTmpPath(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	decoded, err := url.QueryUnescape(path)
	if err != nil {
		decoded = path
	}
	if len(decoded) < 6 || !strings.HasPrefix(decoded, "/tmp/") || strings.Contains(decoded, "..") || strings.ContainsRune(decoded, '\x00') {
		return false
	}

	return true
}

func e12BaseName(path string) string {
	if index := strings.LastIndexByte(path, '/'); index >= 0 {
		return path[index+1:]
	}

	return path
}

func e12ContainsString(values []string, value string) bool {
	for _, item := range values {
		if item == value {
			return true
		}
	}

	return false
}
