// Package volumeops ports the storage backup, recovery and clone jobs
// (VolumeBackupJob, VolumeBackupRecoveryJob, VolumeCloneJob,
// HostPathCloneJob, CheckMissingVolumeBackupsJob) without their queue and
// database surroundings. The caller passes the rows it loaded and stores the
// state that an operation returns.
package volumeops

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode"

	"app/internal/docker"
	"app/internal/ssh"
)

// ExitCode returns the remote exit code of a command that ran and failed, or
// 0 when the error carries none.
func ExitCode(err error) int {
	var commandError *ssh.CommandError
	if errors.As(err, &commandError) {
		return commandError.ExitCode
	}

	return 0
}

// Executor runs batches of command lines on a managed server. The SSH runner
// of P-01 implements it; a test records the batches instead.
type Executor interface {
	// Run runs the lines as one batch and returns the standard output.
	Run(ctx context.Context, lines []string) (string, error)
	// RunInput runs one command with data on its stdin.
	RunInput(ctx context.Context, command, input string) (string, error)
}

// Transfer moves a local file to and from a server through scp.
type Transfer interface {
	Download(ctx context.Context, remotePath, localPath string) error
	Upload(ctx context.Context, localPath, remotePath string) error
}

// Server is the managed server that an operation addresses.
type Server struct {
	// Name is the server name used in logs and paths.
	Name string
	// User is the SSH user; a user other than root gets sudo.
	User string
	// Available is false when the server row no longer exists, so a recovery
	// that needs it is skipped.
	Available bool
}

// NonRoot reports whether commands run as a non-root SSH user.
func (s Server) NonRoot() bool {
	return s.User != "" && s.User != "root"
}

// Resource is the volume or directory that a backup copies.
type Resource struct {
	// TargetType is "Volume" or "Directory", as the UI shows it.
	TargetType string
	// TargetName is the Docker volume name or the directory path.
	TargetName string
	// TargetUUID is the UUID of the storage row; it is the last segment of the
	// backup directory.
	TargetUUID string
	// SourcePath is what the helper container mounts at /volume.
	SourcePath string
	// NamedVolume marks a Docker volume without a host path. Its existence is
	// checked with docker volume inspect instead of test -d.
	NamedVolume bool
}

// Retention is the retention policy of a schedule, for local archives and for
// each S3 destination.
type Retention struct {
	Amount       int
	Days         int
	MaxStorageGB float64
}

// HasLimits reports whether the policy deletes anything.
func (r Retention) HasLimits() bool {
	return r.Amount > 0 || r.Days > 0 || r.MaxStorageGB > 0
}

// Execution is one row of scheduled_volume_backup_executions as the backup,
// recovery and failed paths read and write it.
type Execution struct {
	ID                  int64
	UUID                string
	Status              string
	Message             *string
	Size                int64
	Filename            *string
	StopContainerIDs    []string
	StopRecoveryPending bool
	S3CleanupPending    bool
	LocalStorageDeleted bool
	// RecoveryLastAttemptAt, RecoveryError and RecoveryNeedsAttention belong to
	// the recovery job.
	RecoveryLastAttemptAt  *time.Time
	RecoveryError          *string
	RecoveryNeedsAttention bool
	// Replicas are the S3 destinations of the execution.
	Replicas []Replica
}

// Replica is one S3 destination of an execution.
type Replica struct {
	ID               int64
	S3StorageID      int64
	S3Uploaded       *bool
	S3StorageDeleted bool
	Size             int64
}

// Archive is one earlier execution of the schedule, for retention.
type Archive struct {
	ID        int64
	Filename  *string
	CreatedAt time.Time
	Size      int64
}

// Destination is one S3 destination of a backup run. The job supplies it, so
// this package does not need the storage attributes.
type Destination interface {
	// Name is the storage name shown in an upload error.
	Name() string
	// Upload copies the archive on the server to the destination.
	Upload(ctx context.Context, backup BackupInput) error
	// Delete removes an archive from the destination.
	Delete(ctx context.Context, filename string) error
	// ID is the id of the storage row.
	ID() int64
}

// BackupInput is what a destination needs to upload an archive.
type BackupInput struct {
	Server      Server
	Executor    Executor
	Execution   Execution
	Archive     string
	ArchiveSize int64
	Directory   string
	Timeout     time.Duration
}

// BackupSpec is one run of VolumeBackupJob::handle().
type BackupSpec struct {
	Server   Server
	Executor Executor
	// Now is the fixed time of the run; the archive name uses its Unix stamp.
	Now time.Time
	// Timeout bounds every remote call of the run.
	Timeout time.Duration
	// BackupRoot is backup_dir(), /data/coolify/backups.
	BackupRoot string
	// TeamName and TeamID build the volume directory of the team.
	TeamName string
	TeamID   int64
	// HelperImage is coolifyHelperImage():getHelperVersion().
	HelperImage string
	// CompressionCPUPercentage is the configured share for pigz/gzip.
	CompressionCPUPercentage int
	Resource                 Resource
	ExecutionUUID            string
	// StopDuringBackup stops the containers that mount the volume for the
	// archive and starts them again.
	StopDuringBackup bool
	// SaveS3 uploads the archive to every destination.
	SaveS3 bool
	// DisableLocalBackup deletes the local archive after a successful upload.
	DisableLocalBackup bool
	// Destinations are the S3 destinations of the schedule.
	Destinations []Destination
	// PriorArchives are the successful executions that still have a local file,
	// newest first, for the local retention cleanup.
	PriorArchives []Archive
	Retention     Retention
	// RedactedSecrets are the storage keys and secrets removed from a message.
	RedactedSecrets []string
}

// ArchivePath is the directory that holds the archives of one storage.
func (s BackupSpec) ArchivePath() string {
	return s.BackupRoot + "/volumes/" + slug(s.TeamName) + "-" + strconv.FormatInt(s.TeamID, 10) + "/" + s.Resource.TargetUUID
}

// ArchiveFile is the file of this run.
func (s BackupSpec) ArchiveFile() string {
	return s.ArchivePath() + "/" + s.archiveName()
}

func (s BackupSpec) archiveName() string {
	return strings.ToLower(s.Resource.TargetType) + "-" + slug(s.Resource.TargetName) + "-" +
		strconv.FormatInt(s.Now.Unix(), 10) + ".tar.gz"
}

// ExecutionState is the part of an execution row that an operation changes.
type ExecutionState struct {
	Status                 string
	Message                *string
	Size                   int64
	Filename               *string
	StopContainerIDs       []string
	StopRecoveryPending    bool
	S3CleanupPending       bool
	LocalStorageDeleted    bool
	RecoveryError          *string
	RecoveryNeedsAttention bool
}

// State returns the row fields that the operation wrote.
func (e Execution) State() ExecutionState {
	return ExecutionState{
		Status:                 e.Status,
		Message:                e.Message,
		Size:                   e.Size,
		Filename:               e.Filename,
		StopContainerIDs:       e.StopContainerIDs,
		StopRecoveryPending:    e.StopRecoveryPending,
		S3CleanupPending:       e.S3CleanupPending,
		LocalStorageDeleted:    e.LocalStorageDeleted,
		RecoveryError:          e.RecoveryError,
		RecoveryNeedsAttention: e.RecoveryNeedsAttention,
	}
}

// Apply copies a state back onto the execution row.
func (e *Execution) Apply(state ExecutionState) {
	e.Status = state.Status
	e.Message = state.Message
	e.Size = state.Size
	e.Filename = state.Filename
	e.StopContainerIDs = state.StopContainerIDs
	e.StopRecoveryPending = state.StopRecoveryPending
	e.S3CleanupPending = state.S3CleanupPending
	e.LocalStorageDeleted = state.LocalStorageDeleted
	e.RecoveryError = state.RecoveryError
	e.RecoveryNeedsAttention = state.RecoveryNeedsAttention
}

// shell quotes one value for the shell.
func shell(value string) string {
	return docker.EscapeShellValue(value)
}

// slug mirrors Str::slug for the ASCII names that a team and a storage use.
func slug(value string) string {
	var builder strings.Builder
	pending := false
	for _, char := range strings.ToLower(value) {
		if unicode.IsLetter(char) || unicode.IsDigit(char) {
			if char > unicode.MaxASCII {
				pending = true

				continue
			}
			if pending && builder.Len() > 0 {
				builder.WriteByte('-')
			}
			pending = false
			builder.WriteRune(char)

			continue
		}
		pending = true
	}

	return builder.String()
}

// trimOutput trims the trailing newline and spaces of a remote answer.
func trimOutput(output string) string {
	return strings.TrimSpace(output)
}

// int64Output parses the whole answer as an integer, as (int) does in PHP.
func int64Output(output string) int64 {
	number, err := strconv.ParseInt(trimOutput(output), 10, 64)
	if err != nil {
		return 0
	}

	return number
}

// stringPointer returns nil for an empty value.
func stringPointer(value string) *string {
	if value == "" {
		return nil
	}

	return &value
}
