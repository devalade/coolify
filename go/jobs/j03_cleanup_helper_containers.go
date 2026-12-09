package jobs

// J-03: CleanupHelperContainers is the Go port of CleanupHelperContainersJob.
// It removes the helper container of a deployment that has finished and the
// upload or restore container of a transfer that no backup or import owns.

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/internal/docker"
	"app/internal/serveractions"
	"app/models"
)

// j03RcloneMinAge is RCLONE_MIN_AGE_SECONDS: the rclone container of a job
// that has just started is younger than this, so the cleanup leaves it.
const j03RcloneMinAge = 900 * time.Second

// j03RcloneLabel is RcloneTransfer::LABEL.
const j03RcloneLabel = "coolify.type=rclone"

// j03HelperImageTest selects the helper image, as the PHP command does.
const j03HelperImageTest = `(^|/)coollabsio/coolify-helper(:|@)`

var (
	j03DockerContainerJSON = `docker container ps --format '{{json .}}' | jq -s 'map(select(.Image|test("` + j03HelperImageTest + `")))'`
	j03RcloneContainers    = `docker container ps --filter label=` + j03RcloneLabel + ` --format '{{json .}}'`

	// j03TransferContainer matches the upload and restore container names of
	// the active transfers of a server.
	j03TransferContainer = regexp.MustCompile(`^(backup-of|volume-backup|volume-upload|s3-restore|backup-decompress)-(.+)$`)
)

// CleanupHelperContainers removes the helper containers that no job uses on
// one server.
type CleanupHelperContainers struct {
	Server models.Server `queue:"model"`
	// Exec is the remote transport. A worker leaves it nil and gets SSH.
	Exec serveractions.Executor `json:"-"`
	// Now is the clock. Nil uses the job clock.
	Now func() time.Time `json:"-"`
}

// JobOptions matches the PHP job: one try, and a lock per server for an hour.
func (CleanupHelperContainers) JobOptions() queue.Options {
	return queue.Options{Queue: "go-maintenance", Tries: 1, Timeout: 5 * time.Minute}
}

// j03DockerContainer is one row of `docker container ps --format '{{json .}}'`.
type j03DockerContainer struct {
	ID        string `json:"ID"`
	Names     string `json:"Names"`
	Image     string `json:"Image"`
	CreatedAt string `json:"CreatedAt"`
}

// Handle reads the containers of the server and removes the orphans. The PHP
// job reports a failure and stays green, so this job logs and returns nil.
func (j CleanupHelperContainers) Handle(ctx context.Context) error {
	server := &j.Server
	if err := model.LoadMissing(ctx, server, "settings", "private_key"); err != nil {
		return fmt.Errorf("load server %d: %w", server.ID, err)
	}

	exec := j.Exec
	if exec == nil {
		runner, err := e17ExecutorFor(server)
		if err != nil {
			return err
		}
		exec = runner
	}

	now := time.Now
	if j.Now != nil {
		now = j.Now
	}

	active, err := j03ActiveTransferOwners(ctx)
	if err != nil {
		slog.WarnContext(ctx, "CleanupHelperContainersJob failed with error", "server_id", server.ID, "error", err)

		return nil
	}

	if err := j03RemoveOrphanedHelperContainers(ctx, exec, active); err != nil {
		slog.WarnContext(ctx, "CleanupHelperContainersJob failed with error", "server_id", server.ID, "error", err)

		return nil
	}
	if err := j03RemoveOrphanedRcloneContainers(ctx, exec, active, now()); err != nil {
		slog.WarnContext(ctx, "CleanupHelperContainersJob failed with error", "server_id", server.ID, "error", err)
	}

	return nil
}

// j03ActiveTransferOwners are the UUIDs of the running backups and imports.
func j03ActiveTransferOwners(ctx context.Context) (map[string]bool, error) {
	owners := map[string]bool{}

	executions, err := model.Query[models.ScheduledDatabaseBackupExecution]().WhereEq("status", "running").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the running database backups: %w", err)
	}
	for _, execution := range executions {
		owners[execution.UUID] = true
	}

	volumeExecutions, err := model.Query[models.ScheduledVolumeBackupExecution]().WhereEq("status", "running").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the running volume backups: %w", err)
	}
	for _, execution := range volumeExecutions {
		owners[execution.UUID] = true
	}

	imports, err := db.Select[string](ctx, `select coalesce("properties"->>'operation_uuid', '') from activity_log where "properties"->>'operation' = ? and "properties"->>'status' in (?, ?)`, "database_import", "queued", "in_progress")
	if err != nil {
		return nil, fmt.Errorf("list the running database imports: %w", err)
	}
	for _, owner := range imports {
		if owner != "" {
			owners[owner] = true
		}
	}

	return owners, nil
}

func j03RemoveOrphanedHelperContainers(ctx context.Context, exec serveractions.Executor, active map[string]bool) error {
	output, err := exec.Execute(ctx, []string{j03DockerContainerJSON}, serveractions.ExecOptions{NoSudo: false})
	if err != nil {
		return fmt.Errorf("list the helper containers: %w", err)
	}

	containers, err := j03ParseHelperContainers(output)
	if err != nil {
		return err
	}
	if len(containers) == 0 {
		return nil
	}

	names := make([]string, 0, len(containers))
	for _, container := range containers {
		names = append(names, container.Names)
	}
	finished, err := j03FinishedDeploymentUUIDs(ctx, names)
	if err != nil {
		return err
	}

	for _, container := range j03HelperContainersToRemove(containers, finished, active) {
		slog.InfoContext(ctx, "CleanupHelperContainersJob - Removing orphaned helper container", "container", container.Names, "id", container.ID)
		if _, err := exec.Execute(ctx, []string{"docker container rm -f " + docker.EscapeShellValue(container.ID)}, serveractions.ExecOptions{}); err != nil {
			return fmt.Errorf("remove the helper container %s: %w", container.Names, err)
		}
	}

	return nil
}

func j03RemoveOrphanedRcloneContainers(ctx context.Context, exec serveractions.Executor, active map[string]bool, now time.Time) error {
	output, err := exec.Execute(ctx, []string{j03RcloneContainers}, serveractions.ExecOptions{})
	if err != nil {
		return fmt.Errorf("list the rclone containers: %w", err)
	}

	for _, container := range j03RcloneContainersToRemove(output, active, now) {
		slog.InfoContext(ctx, "CleanupHelperContainersJob - Removing orphaned rclone container", "container", container.Names)
		if _, err := exec.Execute(ctx, []string{"docker container rm -f " + docker.EscapeShellValue(container.ID)}, serveractions.ExecOptions{}); err != nil {
			return fmt.Errorf("remove the rclone container %s: %w", container.Names, err)
		}
	}

	return nil
}

// j03ParseHelperContainers reads the JSON array of the helper containers and
// keeps the rows that have an id and a name.
func j03ParseHelperContainers(output string) ([]j03DockerContainer, error) {
	trimmed := strings.TrimSpace(output)
	if trimmed == "" || trimmed == "null" {
		return nil, nil
	}

	var rows []json.RawMessage
	if err := json.Unmarshal([]byte(trimmed), &rows); err != nil {
		return nil, fmt.Errorf("read the helper containers: %w", err)
	}

	containers := make([]j03DockerContainer, 0, len(rows))
	for _, raw := range rows {
		var row j03DockerContainer
		if err := json.Unmarshal(raw, &row); err != nil {
			continue
		}
		if row.ID == "" || row.Names == "" {
			continue
		}
		containers = append(containers, row)
	}

	return containers, nil
}

// j03ParseDockerLines reads the container-per-line output of a docker ps
// command.
func j03ParseDockerLines(output string) []j03DockerContainer {
	containers := []j03DockerContainer{}
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var container j03DockerContainer
		if err := json.Unmarshal([]byte(line), &container); err != nil {
			continue
		}
		if container.ID == "" {
			continue
		}
		containers = append(containers, container)
	}

	return containers
}

// j03FinishedDeploymentUUIDs are the deployments of the server whose helper
// container no longer runs.
func j03FinishedDeploymentUUIDs(ctx context.Context, names []string) (map[string]bool, error) {
	finished := map[string]bool{}
	if len(names) == 0 {
		return finished, nil
	}

	deployments, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereIn("deployment_uuid", names).
		WhereNotIn("status", []any{models.DeploymentInProgress, models.DeploymentQueued}).
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the finished deployments: %w", err)
	}
	for _, deployment := range deployments {
		finished[deployment.DeploymentUUID] = true
	}

	return finished, nil
}

// j03HelperContainersToRemove picks the containers of finished deployments
// and the upload containers of transfers that no backup or import owns.
func j03HelperContainersToRemove(containers []j03DockerContainer, finished, active map[string]bool) []j03DockerContainer {
	remove := []j03DockerContainer{}
	for _, container := range containers {
		isFinishedDeployment := finished[container.Names]
		isOrphanedBackupUpload := strings.HasPrefix(container.Names, "backup-of-") &&
			!active[strings.TrimPrefix(container.Names, "backup-of-")]
		if !isFinishedDeployment && !isOrphanedBackupUpload {
			continue
		}
		remove = append(remove, container)
	}

	return remove
}

// j03RcloneContainersToRemove picks the rclone containers that are old enough
// and do not belong to an active transfer.
func j03RcloneContainersToRemove(output string, active map[string]bool, now time.Time) []j03DockerContainer {
	remove := []j03DockerContainer{}
	for _, container := range j03ParseDockerLines(output) {
		createdAt, ok := j03ParseContainerTime(container.CreatedAt)
		if !ok || createdAt.After(now.Add(-j03RcloneMinAge)) {
			continue
		}
		if j03BelongsToActiveTransfer(container.Names, active) {
			continue
		}
		remove = append(remove, container)
	}

	return remove
}

// j03ParseContainerTime reads the CreatedAt column of docker ps, which PHP
// parses with the format "Y-m-d H:i:s O" over its first 25 characters.
func j03ParseContainerTime(value string) (time.Time, bool) {
	if len(value) > 25 {
		value = value[:25]
	}
	parsed, err := time.Parse("2006-01-02 15:04:05 -0700", value)
	if err != nil {
		return time.Time{}, false
	}

	return parsed, true
}

// j03BelongsToActiveTransfer reports whether the container name is an active
// transfer container.
func j03BelongsToActiveTransfer(name string, active map[string]bool) bool {
	match := j03TransferContainer.FindStringSubmatch(name)

	return match != nil && active[match[2]]
}
