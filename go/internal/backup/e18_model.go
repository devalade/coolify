package backup

import (
	"context"
	"fmt"
	"strings"
	"time"

	"app/internal/docker"
)

// E18BackupRoot is backup_dir() of the PHP app.
const E18BackupRoot = "/data/coolify/backups"

// E18BatchShell is the remote shell that the SSH runner starts for a batch.
// The golden adapter records it as the command of every batch.
const E18BatchShell = `sh -c "if command -v bash >/dev/null 2>&1; then exec bash -se; else exec sh -se; fi"`

// E18Server is the SSH target that runs the database of a backup.
type E18Server struct {
	Name string
	IP   string
	User string
}

// IsNonRoot reports whether Coolify connects as a user other than root.
func (s E18Server) IsNonRoot() bool {
	return s.User != "" && s.User != "root"
}

// E18Storage is one destination of a schedule, with plain decrypted
// credentials. A caller builds it from models.S3Storage.
type E18Storage struct {
	Name                string
	Type                string // s3, sftp, ftps or webdav
	Bucket              string
	Endpoint            string
	Region              string
	Key                 string
	Secret              string
	SkipTLSVerification bool
	UsePathStyle        bool
	// PrivateKeyPEM logs an SFTP storage in with a key instead of a password.
	PrivateKeyPEM *string
	// HostKey is the saved SFTP host key that rclone must match.
	HostKey *string
}

// IsS3 reports whether the storage uses the MinIO client helper.
func (s E18Storage) IsS3() bool {
	return s.Type == "" || s.Type == string(E18StorageS3)
}

// E18StorageS3 is the only type this engine uploads without an external
// uploader. SFTP, FTPS and WebDAV go through E18RcloneUploader.
const (
	E18StorageS3     = "s3"
	E18StorageSftp   = "sftp"
	E18StorageFtps   = "ftps"
	E18StorageWebdav = "webdav"
)

// E18Target is one database as the backup engine sees it.
type E18Target struct {
	// Kind is postgresql, mysql, mariadb, mongodb, clickhouse or sqlite.
	Kind string
	// ContainerName is the container that holds the database. An empty value
	// means the UUID, as for a standalone database.
	ContainerName string
	// DirectoryName is the folder below the team folder. An empty value is
	// derived from the name and the UUID.
	DirectoryName string
	UUID          string
	Name          string
	Image         string

	// IsService marks a database of a service stack. Its credentials come from
	// the container environment instead of model columns.
	IsService   bool
	ServiceUUID string
	ServiceName string

	// Databases are the databases to dump, already resolved. An empty list
	// means the engine resolves them from the target.
	Databases  []string
	DumpAll    bool
	IsInstance bool

	PostgresUser     string
	PostgresPassword string

	MysqlRootPassword   string
	MariadbRootPassword string

	MongoInternalURL  string
	MongoRootUsername string
	MongoRootPassword string

	PostgresDatabase   string
	MysqlDatabase      string
	MariadbDatabase    string
	ClickhouseDatabase string
	SqliteDatabases    []string
}

// E18Run is one execution of a database backup schedule.
type E18Run struct {
	Now      time.Time
	TeamName string
	TeamID   int64
	Server   E18Server
	Target   E18Target
	// NewExecutionUUID returns the public id of one execution. The golden
	// adapter returns fixed values; the production caller returns
	// new_public_id.
	NewExecutionUUID func() string

	SaveS3             bool
	DisableLocalBackup bool
	// PreviousS3StorageID is the primary storage column before the run, for the
	// message of a schedule whose destinations are gone.
	PreviousS3StorageID *int64
	Storages            []E18Storage
	// Uploader uploads a non-S3 destination. An S3 destination always uses
	// the MinIO client helper of this engine.
	Uploader E18Uploader

	// HelperImage is the helper image with its tag, for example
	// docker.io/coollabsio/coolify-helper:1.0.0-golden.
	HelperImage string
	Network     string
	// CompressionPercentage is the CPU share of backup compression.
	CompressionPercentage int
	// TimeoutSeconds limits the complete run. Zero uses an hour.
	TimeoutSeconds int

	// ProbeS3 validates a destination before the upload. The caller wires the
	// S3Storage test of M-10. A nil probe skips the connection test.
	ProbeS3 func(ctx context.Context, storage E18Storage) error

	// mysqlAccount is the account that the service probe accepted for a MySQL
	// or MariaDB container.
	mysqlAccount   *e18MysqlAccount
	mariadbAccount *e18MysqlAccount

	// Sleep waits between upload attempts. Nil uses time.Sleep.
	Sleep func(time.Duration)
}

// E18Execution is the result of one database dump of a run.
type E18Execution struct {
	UUID           string
	DatabaseName   string
	Filename       *string
	Status         string
	Message        *string
	Size           int64
	S3Uploaded     *bool
	LocalDeleted   bool
	S3Replicas     []E18Replica
	BackupLocation string

	// s3ConfigurationMissing marks a run whose destinations are gone, so the
	// caller disables save_s3 for the schedule.
	s3ConfigurationMissing bool
}

// E18Replica is the state of one destination for one execution.
type E18Replica struct {
	StorageName string
	Uploaded    bool
	Message     *string
}

// E18Result is what a run produced.
type E18Result struct {
	Executions []E18Execution
	// BackupDir is the folder of the schedule on the server.
	BackupDir string
	// DatabaseNames are the databases the schedule backed up.
	DatabaseNames []string
	// Undetermined is set when a service container does not name its database,
	// so the run records a skipped backup instead of a dump.
	Undetermined bool
	// UndeterminedEnv is the environment variable that the message names.
	UndeterminedEnv string
	// DisableSaveS3 asks the caller to turn off save_s3 and clear s3_storage_id
	// for a schedule whose destinations are gone.
	DisableSaveS3 bool
	// Skipped is the reason the run took no backup, empty when it did.
	Skipped string
}

// E18Transport runs a batch of command lines on the server.
type E18Transport interface {
	Run(ctx context.Context, lines []string) (string, error)
}

// E18Uploader uploads a finished backup file to a non-S3 destination.
type E18Uploader interface {
	Upload(ctx context.Context, transport E18Transport, storage E18Storage, source, location string, timeoutSeconds int) error
}

// e18Escape is escapeshellarg.
func e18Escape(value string) string {
	return docker.EscapeShellValue(value)
}

// e18BackupFilenamePart is backupFilenamePart(): every character outside
// [A-Za-z0-9_.-] becomes a dash.
func e18BackupFilenamePart(database string) string {
	var name strings.Builder
	for _, char := range database {
		if (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') ||
			(char >= '0' && char <= '9') || char == '_' || char == '.' || char == '-' {
			name.WriteRune(char)

			continue
		}
		name.WriteByte('-')
	}

	return name.String()
}

// e18Slug mirrors Str::slug: lowercase ASCII letters and digits are kept,
// every other run of characters becomes one separator.
func e18Slug(value, separator string) string {
	var builder strings.Builder
	pending := false
	for _, char := range strings.ToLower(value) {
		if (char >= 'a' && char <= 'z') || (char >= '0' && char <= '9') || char > 0x7f {
			if pending && builder.Len() > 0 {
				builder.WriteString(separator)
			}
			pending = false
			builder.WriteRune(char)

			continue
		}
		pending = true
	}

	return builder.String()
}

// e18Blank mirrors PHP blank(): an empty or whitespace-only value is blank.
func e18Blank(value string) bool {
	return strings.TrimSpace(value) == ""
}

// e18StringPointer returns a pointer to value, or nil for an empty value.
func e18StringPointer(value string) *string {
	if value == "" {
		return nil
	}

	return &value
}

// e18ContainerName is the container that holds the target.
func (t E18Target) e18ContainerName() string {
	if t.IsInstance {
		return "coolify-db"
	}
	if t.ContainerName != "" {
		return t.ContainerName
	}
	if t.IsService {
		return t.Name + "-" + t.ServiceUUID
	}

	return t.UUID
}

// e18DirectoryName is the folder of the target below the team folder.
func (t E18Target) e18DirectoryName() string {
	if t.IsInstance {
		return "coolify-db"
	}
	if t.DirectoryName != "" {
		return t.DirectoryName
	}
	if t.IsService {
		return e18Slug(t.ServiceName, "-") + "-" + t.e18ContainerName()
	}

	return e18Slug(t.Name, "-") + "-" + t.UUID
}

// e18BackupDir is the folder of the schedule on the server.
func (r E18Run) e18BackupDir() string {
	if r.Target.IsInstance {
		return E18BackupRoot + "/coolify/coolify-db-" + e18Slug(r.Server.IP, "-")
	}

	return E18BackupRoot + "/databases/" + e18Slug(r.TeamName, "-") + "-" +
		fmt.Sprintf("%d", r.TeamID) + "/" + r.Target.e18DirectoryName()
}

// e18Timestamp is the Unix time of the run.
func (r E18Run) e18Timestamp() int64 {
	return r.Now.Unix()
}

// e18Timeout is the timeout of the run in seconds.
func (r E18Run) e18Timeout() int {
	if r.TimeoutSeconds > 0 {
		return r.TimeoutSeconds
	}

	return 3600
}
