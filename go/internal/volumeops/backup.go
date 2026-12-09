package volumeops

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"app/internal/backup"
)

// ArchiveScript is the archive command of VolumeBackupJob::archiveScript(): a
// tar stream through the compressor, where exit code 1 of tar (a file changed
// while it was read) still gives a valid archive.
func ArchiveScript(compressionCPUPercentage int) string {
	compressor := backup.CompressorCommand(compressionCPUPercentage)

	return "compressor=$(" + compressor + `); { tar -I "$compressor" -cf - -C /volume . || { status=$?; [ $status -eq 1 ] || exit $status; }; }`
}

// BackupResult is what a run of VolumeBackupJob::handle() leaves behind.
type BackupResult struct {
	State ExecutionState
	// ExpiredArchiveIDs are the local archives that retention deleted.
	ExpiredArchiveIDs []int64
	// UploadFailed reports that at least one destination did not receive the
	// archive, which the success notification mentions.
	UploadFailed bool
}

// Backup runs VolumeBackupJob::handle(): archive the storage, upload it,
// apply the retention, and record the outcome on the execution row. It
// returns the state to store and, when the run failed, the error that the
// queue reports; the caller then runs BackupFailed as the failed handler.
func Backup(ctx context.Context, spec BackupSpec) (BackupResult, error) {
	state := ExecutionState{
		Status:   "failed",
		Filename: stringPointer(spec.ArchiveFile()),
	}
	result := BackupResult{State: state}

	if spec.Executor == nil {
		return result, errors.New("the backup has no remote transport")
	}

	location := spec.ArchiveFile()
	directory := spec.ArchivePath()
	containerName := "volume-backup-" + spec.ExecutionUUID
	archiveScript := ArchiveScript(spec.CompressionCPUPercentage)

	verifySourceCommand := "test -d " + shell(spec.Resource.SourcePath)
	if spec.Resource.NamedVolume {
		verifySourceCommand = "docker volume inspect " + shell(spec.Resource.SourcePath) + " >/dev/null"
	}

	archiveCommand := "docker run --rm --name " + shell(containerName) +
		" -v " + shell(spec.Resource.SourcePath+":/volume:ro") +
		" " + shell(spec.HelperImage) +
		" sh -c " + shell(archiveScript) +
		" > " + shell(location)

	if spec.StopDuringBackup {
		containers, err := ContainersUsingVolume(ctx, spec.Executor, spec.Resource.SourcePath)
		if err != nil {
			return backupFailure(ctx, spec, result, err)
		}
		if len(containers) > 0 {
			result.State.StopContainerIDs = containers
			result.State.StopRecoveryPending = true
			archiveCommand = ArchiveWithStoppedContainers(archiveCommand, containers, StateFile(spec.ExecutionUUID))
		}
	}

	if _, err := spec.Executor.Run(ctx, []string{verifySourceCommand, "mkdir -p " + shell(directory), archiveCommand}); err != nil {
		return backupFailure(ctx, spec, result, err)
	}

	result.State.StopContainerIDs = nil
	result.State.StopRecoveryPending = false

	sizeOutput, err := spec.Executor.Run(ctx, []string{"du -b " + shell(location) + " | cut -f1"})
	if err != nil {
		return backupFailure(ctx, spec, result, err)
	}
	size := int64Output(sizeOutput)
	if size <= 0 {
		return backupFailure(ctx, spec, result, errors.New("The storage backup archive is empty or was not created."))
	}
	result.State.Size = size

	warning := ""
	uploadFailed := false
	localStorageDeleted := false
	s3CleanupPending := false

	switch {
	case spec.SaveS3 && len(spec.Destinations) == 0:
		uploadFailed = true
		warning = "Storage upload failed: The selected backup storage no longer exists."
	case spec.SaveS3:
		s3CleanupPending = true
		result.State.S3CleanupPending = true
		uploadErrors := uploadToDestinations(ctx, spec, location, size, directory)
		if len(uploadErrors) == 0 {
			s3CleanupPending = false
		} else {
			uploadFailed = true
			warning = "Storage upload failed: " + strings.Join(uploadErrors, " ")
			if cleanupErr := cleanupS3Destinations(ctx, spec, result.State); cleanupErr != nil {
				warning += " Partial storage upload cleanup failed: " + redact(spec, cleanupErr.Error())
			} else {
				s3CleanupPending = false
			}
		}

		if len(uploadErrors) == 0 && spec.DisableLocalBackup {
			if deleteErr := DeleteLocalBackups(ctx, spec.Executor, []string{location}); deleteErr != nil {
				warning = "Storage upload succeeded, but the local archive could not be deleted: " + redact(spec, deleteErr.Error())
			} else {
				localStorageDeleted = true
			}
		}
	}

	result.State.Status = "success"
	result.State.Message = stringPointer(redact(spec, warning))
	result.State.Size = size
	result.State.Filename = stringPointer(location)
	result.State.S3CleanupPending = s3CleanupPending
	result.State.LocalStorageDeleted = localStorageDeleted

	result.UploadFailed = uploadFailed
	result.ExpiredArchiveIDs = expireLocalArchives(ctx, spec, location, size)

	return result, nil
}

// backupFailure records a failed run and returns the error that the queue
// reports, after the archive and container cleanup.
func backupFailure(ctx context.Context, spec BackupSpec, result BackupResult, cause error) (BackupResult, error) {
	message := redact(spec, cause.Error())
	recoveryError, _ := recoverIncompleteBackup(ctx, spec, &result.State)
	message += recoveryError

	archiveDeleted := false
	if cleanupErr := DeleteLocalBackups(ctx, spec.Executor, []string{spec.ArchiveFile()}); cleanupErr != nil {
		message += " Archive cleanup failed: " + redact(spec, cleanupErr.Error())
	} else {
		archiveDeleted = true
	}

	result.State.Status = "failed"
	result.State.Message = stringPointer(redact(spec, message))
	if archiveDeleted && !result.State.S3CleanupPending {
		result.State.Filename = nil
	} else {
		result.State.Filename = stringPointer(spec.ArchiveFile())
	}
	result.State.LocalStorageDeleted = archiveDeleted

	return result, errors.New(redact(spec, cause.Error()))
}

// BackupFailed runs VolumeBackupJob::failed(): clean up an archive that is
// still recorded and write the message the team sees.
func BackupFailed(ctx context.Context, spec BackupSpec, state ExecutionState, cause error) ExecutionState {
	message := "Volume backup timed out or was terminated."
	if cause != nil {
		message = cause.Error()
	}
	recoveryError, _ := recoverIncompleteBackup(ctx, spec, &state)
	message += recoveryError

	if spec.Server.Available && state.Filename != nil && *state.Filename != "" {
		if err := DeleteLocalBackups(ctx, spec.Executor, []string{*state.Filename}); err != nil {
			message += " Archive cleanup failed: " + err.Error()
		} else {
			state.LocalStorageDeleted = true
			if !state.S3CleanupPending {
				state.Filename = nil
			}
		}
	}

	state.Status = "failed"
	state.Message = stringPointer(redact(spec, message))
	state.StopContainerIDs = nil
	state.StopRecoveryPending = false

	return state
}

// recoverIncompleteBackup runs the pending recovery of a failed run, as the
// failed path of the backup does. It returns the text appended to the message
// plus the deletion error when the recovery threw.
func recoverIncompleteBackup(ctx context.Context, spec BackupSpec, state *ExecutionState) (string, error) {
	if !state.StopRecoveryPending && !state.S3CleanupPending {
		return "", nil
	}

	execution := Execution{UUID: spec.ExecutionUUID}
	execution.Apply(*state)
	recovery := RecoverySpec{
		Server:    spec.Server,
		Executor:  spec.Executor,
		Execution: &execution,
		DeleteS3:  s3Deleter(spec),
	}
	if err := Recover(ctx, recovery); err != nil {
		*state = execution.State()

		return " Container recovery failed: " + err.Error(), err
	}

	*state = execution.State()

	return "", nil
}

// cleanupS3Destinations runs the S3 cleanup of a failed run through the
// destinations of the schedule.
func cleanupS3Destinations(ctx context.Context, spec BackupSpec, state ExecutionState) error {
	execution := Execution{UUID: spec.ExecutionUUID}
	execution.Apply(state)
	_, err := CleanupS3Upload(ctx, RecoverySpec{
		Server:    spec.Server,
		Executor:  spec.Executor,
		Execution: &execution,
		DeleteS3:  s3Deleter(spec),
	})
	state.S3CleanupPending = execution.S3CleanupPending

	return err
}

// s3Deleter maps a replica to the destination that holds it.
func s3Deleter(spec BackupSpec) func(ctx context.Context, execution Execution, replica Replica, filename string) error {
	return func(ctx context.Context, _ Execution, replica Replica, filename string) error {
		for _, destination := range spec.Destinations {
			if destination.ID() == replica.S3StorageID {
				return destination.Delete(ctx, filename)
			}
		}

		return fmt.Errorf("the S3 destination %d of the backup is not available", replica.S3StorageID)
	}
}

var containerIDPattern = regexp.MustCompile(`(?i)^[a-f0-9]{6,64}$`)

// ContainersUsingVolume lists the running containers that mount a source.
func ContainersUsingVolume(ctx context.Context, executor Executor, source string) ([]string, error) {
	command := `containers=$(docker ps -q) || exit 1; for container in $containers; do mounts=$(docker inspect --format '{{if not .State.Paused}}{{range .Mounts}}{{println .Source}}{{println .Name}}{{end}}{{end}}' "$container" 2>/dev/null) || { remaining=$(docker ps -aq --filter "id=$container") || exit 1; [ -z "$remaining" ] && continue; docker inspect "$container" >/dev/null; exit 1; }; if printf '%s\n' "$mounts" | grep -Fqx -- ` +
		shell(source) + `; then echo "$container"; fi; done`

	output, err := executor.Run(ctx, []string{command})
	if err != nil {
		return nil, err
	}

	containers := []string{}
	for _, field := range strings.Fields(output) {
		if containerIDPattern.MatchString(field) {
			containers = append(containers, field)
		}
	}

	return containers, nil
}

// ArchiveWithStoppedContainers wraps the archive in a script that stops the
// containers first and starts them again when the script exits, whatever its
// status.
func ArchiveWithStoppedContainers(archiveCommand string, containers []string, stateFile string) string {
	script := "set -eu\n" +
		"state_file=" + shell(stateFile) + "\n" +
		`: > "$state_file"` + "\n" +
		`cleanup() { status=$?; trap - EXIT HUP INT TERM; while IFS= read -r container; do docker start "$container" >/dev/null || status=1; done < "$state_file"; [ $status -eq 0 ] && rm -f "$state_file"; exit $status; }` + "\n" +
		"trap cleanup EXIT\n" +
		"trap 'exit 129' HUP\n" +
		"trap 'exit 130' INT\n" +
		"trap 'exit 143' TERM\n" +
		"for container in " + strings.Join(containers, " ") + `; do echo "$container" >> "$state_file"; docker stop "$container" >/dev/null; done` + "\n" +
		archiveCommand

	return "sh -c " + shell(script)
}

// DeleteLocalBackups deletes archive files on the server and removes the
// directories that became empty, as deleteBackupsLocally() does.
func DeleteLocalBackups(ctx context.Context, executor Executor, filenames []string) error {
	if len(filenames) == 0 {
		return nil
	}

	quoted := make([]string, 0, len(filenames))
	folders := make([]string, 0, len(filenames))
	seen := map[string]bool{}
	for _, filename := range filenames {
		if filename == "" {
			continue
		}
		quoted = append(quoted, shell(filename))
		folder := dirname(filename)
		if !seen[folder] {
			seen[folder] = true
			folders = append(folders, folder)
		}
	}
	if len(quoted) == 0 {
		return nil
	}

	if _, err := executor.Run(ctx, []string{"rm -f " + strings.Join(quoted, " ")}); err != nil {
		return err
	}
	for _, folder := range folders {
		deleteEmptyBackupFolder(ctx, executor, folder)
	}

	return nil
}

// deleteEmptyBackupFolder removes a folder that holds no file and then its
// parent when that is empty too.
func deleteEmptyBackupFolder(ctx context.Context, executor Executor, folder string) {
	emptiness := "[ -d " + shell(folder) + ` ] && [ -z "$(ls -A ` + shell(folder) + `)" ] && echo 'empty' || echo 'not empty'`
	output, err := executor.Run(ctx, []string{emptiness})
	if err != nil || trimOutput(output) != "empty" {
		return
	}
	if _, err := executor.Run(ctx, []string{"rmdir " + shell(folder)}); err != nil {
		return
	}

	parent := dirname(folder)
	parentEmptiness := "[ -d " + shell(parent) + ` ] && [ -z "$(ls -A ` + shell(parent) + `)" ] && echo 'empty' || echo 'not empty'`
	parentOutput, err := executor.Run(ctx, []string{parentEmptiness})
	if err == nil && trimOutput(parentOutput) == "empty" {
		_, _ = executor.Run(ctx, []string{"rmdir " + shell(parent)})
	}
}

// ExpiredArchives selects the archives that fall outside a retention policy,
// as executionsOutsideRetention() does. The archives must be newest first.
func ExpiredArchives(archives []Archive, retention Retention, now time.Time) []int64 {
	if !retention.HasLimits() {
		return nil
	}

	expired := map[int64]bool{}
	order := []int64{}
	mark := func(index int) {
		for _, archive := range archives[index:] {
			if !expired[archive.ID] {
				expired[archive.ID] = true
				order = append(order, archive.ID)
			}
		}
	}

	if retention.Amount > 0 && len(archives) > retention.Amount {
		mark(retention.Amount)
	}

	if retention.Days > 0 {
		oldest := now.AddDate(0, 0, -retention.Days)
		for index, archive := range archives {
			if archive.CreatedAt.Before(oldest) {
				if !expired[archive.ID] {
					expired[archive.ID] = true
					order = append(order, archive.ID)
				}
				_ = index
			}
		}
	}

	if retention.MaxStorageGB > 0 {
		maxBytes := retention.MaxStorageGB * 1024 * 1024 * 1024
		total := 0.0
		for index, archive := range archives {
			total += float64(archive.Size)
			if index > 0 && total > maxBytes {
				for _, later := range archives[index:] {
					if !expired[later.ID] {
						expired[later.ID] = true
						order = append(order, later.ID)
					}
				}

				break
			}
		}
	}

	return order
}

// expireLocalArchives deletes the archives that local retention removes and
// returns their ids, so the caller marks them deleted and drops the rows. The
// current archive is part of the schedule's executions, so it counts as the
// newest one.
func expireLocalArchives(ctx context.Context, spec BackupSpec, current string, size int64) []int64 {
	if !spec.Retention.HasLimits() {
		return nil
	}

	archives := append([]Archive{{
		ID:        0,
		Filename:  stringPointer(current),
		CreatedAt: spec.Now,
		Size:      size,
	}}, spec.PriorArchives...)
	expiredIDs := ExpiredArchives(archives, spec.Retention, spec.Now)
	if len(expiredIDs) == 0 {
		return nil
	}

	filenames := []string{}
	for _, archive := range archives {
		for _, id := range expiredIDs {
			if archive.ID == id && archive.Filename != nil && *archive.Filename != "" {
				filenames = append(filenames, *archive.Filename)
			}
		}
	}
	if len(filenames) == 0 {
		return expiredIDs
	}

	if err := DeleteLocalBackups(ctx, spec.Executor, filenames); err != nil {
		return nil
	}

	return expiredIDs
}

// uploadToDestinations uploads the archive to every destination and returns
// one message per destination that failed.
func uploadToDestinations(ctx context.Context, spec BackupSpec, location string, size int64, directory string) []string {
	errors := []string{}
	for _, destination := range spec.Destinations {
		if err := destination.Upload(ctx, BackupInput{
			Server:      spec.Server,
			Executor:    spec.Executor,
			Execution:   Execution{UUID: spec.ExecutionUUID},
			Archive:     location,
			ArchiveSize: size,
			Directory:   directory,
			Timeout:     spec.Timeout,
		}); err != nil {
			errors = append(errors, destination.Name()+": "+redact(spec, err.Error()))
		}
	}

	return errors
}

// redact removes the storage secrets of the run from a message.
func redact(spec BackupSpec, text string) string {
	for _, secret := range spec.RedactedSecrets {
		if secret == "" {
			continue
		}
		text = strings.ReplaceAll(text, secret, "********")
	}

	return text
}

// dirname is dirname(1) for a POSIX path: the parent, or "." for a name
// without a slash.
func dirname(path string) string {
	trimmed := strings.TrimRight(path, "/")
	if trimmed == "" {
		return "/"
	}
	index := strings.LastIndex(trimmed, "/")
	if index < 0 {
		return "."
	}
	if index == 0 {
		return "/"
	}

	return trimmed[:index]
}
