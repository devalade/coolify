package volumeops

import (
	"context"
	"errors"
	"strings"
	"time"
)

// Recovery categories, as the PHP job records them on the execution row.
const (
	CategoryS3Auth            = "s3_auth"
	CategoryS3Bucket          = "s3_bucket"
	CategoryServerUnreachable = "server_unreachable"
	CategoryRemoteCommand     = "remote_command"
	CategoryUnknown           = "unknown"
)

// unreachablePatterns are the messages that mean the server cannot be reached,
// so a recovery waits for the server instead of asking the team.
var unreachablePatterns = []string{
	"ssh connection failed",
	"connection refused",
	"connection timed out",
	"operation timed out",
	"no route to host",
	"network is unreachable",
	"could not resolve hostname",
	"permission denied (publickey",
	"host key verification failed",
}

// RecoverySpec is one run of VolumeBackupRecoveryJob.
type RecoverySpec struct {
	Server   Server
	Executor Executor
	// Execution is the row that is recovered; the operation writes the pending
	// flags and the container ids back onto it.
	Execution *Execution
	// DeleteS3 removes the archive of one replica from its storage, when the
	// port is available.
	DeleteS3 func(ctx context.Context, execution Execution, replica Replica, filename string) error
}

// RecoveryOutcome is what the caller stores after a bounded recovery attempt.
type RecoveryOutcome struct {
	State ExecutionState
	// FailedCategory is the category of a failure, empty when every step
	// succeeded.
	FailedCategory string
	// Notify reports that the execution entered "needs attention", so the team
	// hears about it once.
	Notify bool
	// DeletedReplicaIDs are the replicas whose archive the cleanup removed; the
	// caller marks them deleted.
	DeletedReplicaIDs []int64
}

// StateFile is the file that lists the containers that the archive stopped.
func StateFile(executionUUID string) string {
	return "/tmp/coolify-volume-backup-" + executionUUID + ".stopped"
}

// Recover runs every pending recovery step, as VolumeBackupRecoveryJob::recover()
// does, and returns the first failure after all steps ran.
func Recover(ctx context.Context, spec RecoverySpec) error {
	_, failure := runRecoverySteps(ctx, spec)
	if failure != nil {
		return failure
	}

	return nil
}

// RecoverWithBounds runs one recovery attempt and records its outcome instead
// of throwing: an unreachable server waits for the server to work again, any
// other failure needs attention and notifies the team.
func RecoverWithBounds(ctx context.Context, spec RecoverySpec) RecoveryOutcome {
	outcome := RecoveryOutcome{State: spec.Execution.State()}
	if !spec.Execution.StopRecoveryPending && !spec.Execution.S3CleanupPending {
		return outcome
	}
	if spec.Execution.RecoveryNeedsAttention {
		return outcome
	}

	deleted, failure := runRecoverySteps(ctx, spec)
	outcome.DeletedReplicaIDs = deleted
	if failure == nil {
		spec.Execution.RecoveryLastAttemptAt = nil
		spec.Execution.RecoveryError = nil
		spec.Execution.RecoveryNeedsAttention = false
		outcome.State = spec.Execution.State()

		return outcome
	}

	category := CategoryUnknown
	switch {
	case failure.step == "containers":
		category = CategorizeContainerFailure(failure.err)
	case failure.step == "s3":
		category = CategorizeS3Failure(failure.err)
	}

	now := time.Now()
	spec.Execution.RecoveryLastAttemptAt = &now
	spec.Execution.RecoveryError = stringPointer(category)
	needsAttention := category != CategoryServerUnreachable
	outcome.Notify = needsAttention && !spec.Execution.RecoveryNeedsAttention
	spec.Execution.RecoveryNeedsAttention = needsAttention
	outcome.FailedCategory = category
	outcome.State = spec.Execution.State()

	return outcome
}

// recoveryFailure is the first failed step of a recovery attempt.
type recoveryFailure struct {
	step string
	err  error
}

func (f recoveryFailure) Error() string {
	return f.err.Error()
}

// runRecoverySteps recovers the stopped containers, then cleans a partial S3
// upload. Both steps run; the first failure is returned.
func runRecoverySteps(ctx context.Context, spec RecoverySpec) ([]int64, *recoveryFailure) {
	var failure *recoveryFailure
	var deleted []int64

	if spec.Execution.StopRecoveryPending {
		if err := recoverContainers(ctx, spec); err != nil {
			failure = &recoveryFailure{step: "containers", err: err}
		}
	}

	if spec.Execution.S3CleanupPending {
		ids, err := CleanupS3Upload(ctx, spec)
		deleted = ids
		if err != nil && failure == nil {
			failure = &recoveryFailure{step: "s3", err: err}
		}
	}

	if failure != nil {
		return deleted, failure
	}

	return deleted, nil
}

// CategorizeContainerFailure names the reason a container recovery failed.
func CategorizeContainerFailure(err error) string {
	if err == nil {
		return CategoryUnknown
	}
	if ExitCode(err) == 255 {
		return CategoryServerUnreachable
	}

	message := strings.ToLower(err.Error())
	for _, pattern := range unreachablePatterns {
		if strings.Contains(message, pattern) {
			return CategoryServerUnreachable
		}
	}

	return CategoryRemoteCommand
}

// S3ErrorCode is an error that carries the provider error code of a failed S3
// operation, such as NoSuchBucket.
type S3ErrorCode interface {
	S3ErrorCode() string
}

// CategorizeS3Failure names the reason an S3 cleanup failed.
func CategorizeS3Failure(err error) string {
	var coded S3ErrorCode
	if !errors.As(err, &coded) {
		return CategoryUnknown
	}

	switch coded.S3ErrorCode() {
	case "InvalidAccessKeyId", "SignatureDoesNotMatch", "AccessDenied":
		return CategoryS3Auth
	case "NoSuchBucket":
		return CategoryS3Bucket
	default:
		return CategoryUnknown
	}
}

// recoverContainers starts the containers that the interrupted archive
// stopped, reading their ids from the state file that the archive left.
func recoverContainers(ctx context.Context, spec RecoverySpec) error {
	execution := spec.Execution
	if !spec.Server.Available {
		skipRecovery(execution, "Container recovery was skipped because the server or resource no longer exists.", true, false)
		return nil
	}
	if spec.Executor == nil {
		return errors.New("Container recovery has no remote transport.")
	}

	stateFile := StateFile(execution.UUID)
	output, err := spec.Executor.Run(ctx, []string{"cat " + shell(stateFile) + " 2>/dev/null || true"})
	if err != nil {
		return err
	}
	containers := []string{}
	for _, field := range strings.Fields(output) {
		if containerIDPattern.MatchString(field) {
			containers = append(containers, field)
		}
	}
	execution.StopContainerIDs = containers

	remaining := stateFile + ".remaining"
	script := "status=0; : > " + shell(remaining) + "; " +
		"if [ -f " + shell(stateFile) + " ]; then while IFS= read -r container; do " +
		`[ -z "$container" ] && continue; running=$(docker inspect --format '{{.State.Running}}' "$container" 2>&1) ` +
		`|| { case "$running" in *"o such object"*|*"o such container"*) continue ;; esac; ` +
		"echo \"$container\" >> " + shell(remaining) + "; status=1; continue; }; " +
		`if [ "$running" != true ] && ! docker start "$container" >/dev/null; then echo "$container" >> ` +
		shell(remaining) + `; status=1; fi; done < ` + shell(stateFile) + "; fi; " +
		"if [ -s " + shell(remaining) + " ]; then mv " + shell(remaining) + " " + shell(stateFile) +
		"; else rm -f " + shell(stateFile) + " " + shell(remaining) + "; fi; exit $status"

	if _, err := spec.Executor.Run(ctx, []string{"sh -c " + shell(script)}); err != nil {
		return err
	}

	execution.StopContainerIDs = nil
	execution.StopRecoveryPending = false

	return nil
}

// CleanupS3Upload deletes the partial upload from every destination whose copy
// did not finish. Every destination is tried; the first failure is returned
// and keeps the cleanup pending.
func CleanupS3Upload(ctx context.Context, spec RecoverySpec) ([]int64, error) {
	execution := spec.Execution
	filename := ""
	if execution.Filename != nil {
		filename = *execution.Filename
	}

	pending := []Replica{}
	for _, replica := range execution.Replicas {
		if replica.S3StorageDeleted {
			continue
		}
		if replica.S3Uploaded != nil && *replica.S3Uploaded {
			continue
		}
		pending = append(pending, replica)
	}

	if len(pending) == 0 || filename == "" {
		skipRecovery(execution, "S3 upload cleanup was skipped because the S3 storage or backup filename no longer exists.", false, true)
		return nil, nil
	}

	deleted := []int64{}
	var failure error
	for _, replica := range pending {
		if spec.DeleteS3 != nil {
			if err := spec.DeleteS3(ctx, *execution, replica, filename); err != nil {
				if failure == nil {
					failure = err
				}

				continue
			}
		}
		deleted = append(deleted, replica.ID)
	}

	if failure != nil {
		return deleted, failure
	}

	execution.S3CleanupPending = false

	return deleted, nil
}

// skipRecovery clears the pending step that cannot succeed, so it does not
// retry forever and block new backups.
func skipRecovery(execution *Execution, reason string, clearContainers, clearS3 bool) {
	if clearContainers {
		execution.StopContainerIDs = nil
		execution.StopRecoveryPending = false
	}
	if clearS3 {
		execution.S3CleanupPending = false
	}
	message := ""
	if execution.Message != nil {
		message = *execution.Message
	}
	execution.Message = stringPointer(strings.TrimSpace(message + " " + reason))
}
