package jobs

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/event"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/events"
	"app/internal/backup"
	"app/internal/containerfiles"
	"app/internal/docker"
	"app/internal/serveractions"
	"app/internal/ssh"
	"app/models"
	"app/notifications"
)

// DockerCleanup is the Go port of DockerCleanupJob: it records one cleanup
// run, removes unused Docker data when the server needs it, and tells the team.
type DockerCleanup struct {
	Server               models.Server `queue:"model"`
	ManualCleanup        bool
	DeleteUnusedVolumes  bool
	DeleteUnusedNetworks bool
	// Exec is the remote transport. A worker leaves it nil and gets SSH.
	Exec serveractions.Executor `json:"-"`
}

// JobOptions matches the PHP job: one try in the maintenance queue.
func (DockerCleanup) JobOptions() queue.Options {
	return queue.Options{Queue: "go-maintenance", Tries: 1, Timeout: time.Duration(serveractions.CleanupJobTimeout) * time.Second}
}

// Handle runs the cleanup and stores its result on the execution row.
func (j DockerCleanup) Handle(ctx context.Context) error {
	server := &j.Server
	if err := model.LoadMissing(ctx, server, "settings", "private_key", "team"); err != nil {
		return fmt.Errorf("load server %d: %w", server.ID, err)
	}
	if server.Settings == nil {
		return fmt.Errorf("server %d has no settings row", server.ID)
	}

	exec := j.Exec
	if exec == nil {
		runner, err := e17ExecutorFor(server)
		if err != nil {
			return err
		}
		exec = runner
	}

	execution := models.DockerCleanupExecution{ServerID: server.ID, Status: models.DockerCleanupExecutionRunning}
	if err := model.Create(ctx, &execution); err != nil {
		return fmt.Errorf("create the cleanup execution of server %d: %w", server.ID, err)
	}

	if !server.IsFunctional() {
		e17UpdateExecution(ctx, execution.ID, map[string]any{
			"status":      models.DockerCleanupExecutionFailed,
			"message":     "Server is not functional (unreachable, unusable, or disabled)",
			"finished_at": date.Now(ctx),
		})

		return nil
	}

	usageBefore := ""
	if output, err := serveractions.DiskUsage(ctx, exec); err == nil {
		usageBefore = strings.TrimSpace(output)
	}

	message, cleanupLog, err := j.run(ctx, server, exec, usageBefore)
	if err != nil {
		errorMessage := err.Error()
		e17UpdateExecution(ctx, execution.ID, map[string]any{
			"status":      models.DockerCleanupExecutionFailed,
			"message":     errorMessage,
			"finished_at": date.Now(ctx),
		})
		e17NotifyTeam(ctx, server, notifications.NewDockerCleanupFailed(server, "Docker cleanup job failed with the following error: "+errorMessage, config.From(ctx).App.URL))

		return err
	}

	values := map[string]any{
		"status":      models.DockerCleanupExecutionSuccess,
		"message":     message,
		"finished_at": date.Now(ctx),
	}
	if cleanupLog != nil {
		values["cleanup_log"] = e17CleanupLogJSON(cleanupLog)
	}
	e17UpdateExecution(ctx, execution.ID, values)
	e17NotifyTeam(ctx, server, notifications.NewDockerCleanupSuccess(server, message, config.From(ctx).App.URL))
	e17Dispatch(ctx, events.DockerCleanupDone{TeamID: &server.TeamID, ExecutionID: execution.ID, ServerID: server.ID, Status: string(models.DockerCleanupExecutionSuccess)})

	return nil
}

// run picks the cleanup branch of the PHP job and returns the message the team
// sees and the cleanup log.
func (j DockerCleanup) run(ctx context.Context, server *models.Server, exec serveractions.Executor, usageBefore string) (string, []serveractions.CleanupLogEntry, error) {
	applications, deploying, err := e17CleanupApplications(ctx, server)
	if err != nil {
		return "", nil, err
	}
	options := serveractions.CleanupOptions{
		Applications:                    applications,
		DeployingApplicationUUIDs:       deploying,
		DisableImageRetention:           server.Settings.DisableApplicationImageRetention,
		DeleteUnusedVolumes:             j.DeleteUnusedVolumes,
		DeleteUnusedNetworks:            j.DeleteUnusedNetworks,
		PruneBuildCacheDuringDeployment: j.ManualCleanup,
		HelperVersion:                   containerfiles.HelperVersion(ctx),
		HelperImage:                     e17RegistryURL(ctx) + "/coollabsio/coolify-helper",
		RcloneImage:                     e17RcloneImage(ctx),
		BuildxMetadataVolume:            docker.RailpackBuildxMetadataVolume(config.From(ctx).App.Env == "local", server.IsLocalhost()),
	}

	if active := e17ActiveDeploymentUUID(ctx, server); active != nil {
		options.ActiveDeploymentUUID = active
	}

	forced := j.ManualCleanup || server.Settings.ForceDockerCleanup
	if forced || usageBefore == "" || usageBefore == "0" {
		cleanupLog, err := serveractions.Cleanup(ctx, exec, options)
		if err != nil {
			return "", cleanupLog, err
		}
		prefix := "Forced"
		if j.ManualCleanup {
			prefix = "Manual"
		}
		if usageBefore == "" || usageBefore == "0" {
			return e17WithBuildCacheReason("Docker cleanup job executed successfully, but no disk usage could be determined.", cleanupLog), cleanupLog, nil
		}
		usageAfter := e17DiskUsageString(ctx, exec)
		message := prefix + " Docker cleanup job executed successfully. Disk usage before: " + usageBefore + "%, Disk usage after: " + usageAfter + "%."

		return e17WithBuildCacheReason(message, cleanupLog), cleanupLog, nil
	}

	if !e17NeedsCleanup(j.ManualCleanup, server.Settings.ForceDockerCleanup, usageBefore, server.Settings.DockerCleanupThreshold) {
		return "No cleanup needed for " + server.Name, nil, nil
	}
	before, _ := strconv.Atoi(usageBefore)

	cleanupLog, err := serveractions.Cleanup(ctx, exec, options)
	if err != nil {
		return "", cleanupLog, err
	}
	after := e17DiskUsageString(ctx, exec)
	afterNumber, _ := strconv.Atoi(after)
	saved := before - afterNumber
	message := "Docker cleanup job executed successfully, but no disk space was saved. Disk usage before: " + usageBefore + "%, Disk usage after: " + after + "%."
	if saved > 0 {
		message = "Saved " + strconv.Itoa(saved) + "% disk space. Disk usage before: " + usageBefore + "%, Disk usage after: " + after + "%."
	}

	return e17WithBuildCacheReason(message, cleanupLog), cleanupLog, nil
}

// e17NeedsCleanup reports whether the cleanup runs for this disk usage. A
// manual or forced cleanup always runs, and an unknown usage runs at once.
func e17NeedsCleanup(manual, forced bool, usageBefore string, threshold int32) bool {
	if manual || forced || usageBefore == "" || usageBefore == "0" {
		return true
	}
	before, err := strconv.Atoi(usageBefore)
	if err != nil {
		return true
	}

	return before >= int(threshold)
}

func e17WithBuildCacheReason(message string, cleanupLog []serveractions.CleanupLogEntry) string {
	if reason := serveractions.BuildCacheKeptReason(cleanupLog); reason != "" {
		return message + " " + reason
	}

	return message
}

func e17DiskUsageString(ctx context.Context, exec serveractions.Executor) string {
	output, err := serveractions.DiskUsage(ctx, exec)
	if err != nil {
		return "0"
	}

	return strings.TrimSpace(output)
}

func e17UpdateExecution(ctx context.Context, id int64, values map[string]any) {
	execution := &models.DockerCleanupExecution{ID: id}
	if err := model.Update(ctx, execution, values); err != nil {
		slog.WarnContext(ctx, "could not update the cleanup execution", "execution_id", id, "error", err)
	}
}

func e17CleanupLogJSON(entries []serveractions.CleanupLogEntry) string {
	encoded, err := json.Marshal(entries)
	if err != nil {
		return "[]"
	}

	return string(encoded)
}

func e17NotifyTeam(ctx context.Context, server *models.Server, notification notifications.TeamNotification) {
	if server.Team == nil {
		return
	}
	if err := notifications.Send(ctx, server.Team, notification); err != nil {
		slog.WarnContext(ctx, "could not notify the team of a cleanup", "server_id", server.ID, "error", err)
	}
}

func e17Dispatch(ctx context.Context, domainEvent any) {
	if err := event.Dispatch(ctx, domainEvent); err != nil {
		slog.WarnContext(ctx, "event dispatch failed", "error", err)
	}
}

// e17CleanupApplications lists the applications on the server and the ones
// with a queued or running deployment.
func e17CleanupApplications(ctx context.Context, server *models.Server) ([]serveractions.CleanupApplication, map[string]bool, error) {
	destinations, err := model.Query[models.StandaloneDocker]().WhereEq("server_id", server.ID).Get(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("load the destinations of server %d: %w", server.ID, err)
	}
	if len(destinations) == 0 {
		return nil, map[string]bool{}, nil
	}
	destinationIDs := make([]int64, 0, len(destinations))
	for _, destination := range destinations {
		destinationIDs = append(destinationIDs, destination.ID)
	}
	applications, err := model.Query[models.Application]().
		WhereIn("destination_id", destinationIDs).
		WhereEq("destination_type", "App\\Models\\StandaloneDocker").
		Get(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("load the applications of server %d: %w", server.ID, err)
	}

	result := make([]serveractions.CleanupApplication, 0, len(applications))
	for index := range applications {
		application := &applications[index]
		if err := model.LoadMissing(ctx, application, "settings"); err != nil {
			return nil, nil, fmt.Errorf("load the settings of application %d: %w", application.ID, err)
		}
		keep := int32(2)
		if application.Settings != nil {
			keep = application.Settings.DockerImagesToKeep
		}
		result = append(result, serveractions.CleanupApplication{
			UUID:                    application.UUID,
			DockerRegistryImageName: application.DockerRegistryImageName,
			DockerImagesToKeep:      &keep,
		})
	}

	return result, e17DeployingApplications(ctx, server), nil
}

// e17DeployingApplications returns the applications with a queued or running
// deployment on the server, as the PHP job treats them.
func e17DeployingApplications(ctx context.Context, server *models.Server) map[string]bool {
	deploying := map[string]bool{}
	timeout := int32(3600)
	if server.Settings != nil && server.Settings.DynamicTimeout > 0 {
		timeout = server.Settings.DynamicTimeout
	}
	deployments, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereGroup(func(q *model.Builder[models.ApplicationDeploymentQueue]) *model.Builder[models.ApplicationDeploymentQueue] {
			return q.WhereEq("server_id", int32(server.ID)).OrWhereEq("build_server_id", int32(server.ID))
		}).
		WhereIn("status", []any{models.DeploymentQueued, models.DeploymentInProgress}).
		Get(ctx)
	if err != nil {
		return deploying
	}
	cutoff := date.Now(ctx).Add(-time.Duration(timeout) * time.Second)
	for _, deployment := range deployments {
		if deployment.UpdatedAt != nil && deployment.UpdatedAt.Before(cutoff) {
			continue
		}
		deploying[deployment.ApplicationID] = true
	}

	return deploying
}

// e17ActiveDeploymentUUID returns the deployment that keeps the build cache.
func e17ActiveDeploymentUUID(ctx context.Context, server *models.Server) *string {
	timeout := int32(3600)
	if server.Settings != nil && server.Settings.DynamicTimeout > 0 {
		timeout = server.Settings.DynamicTimeout
	}
	deployments, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereGroup(func(q *model.Builder[models.ApplicationDeploymentQueue]) *model.Builder[models.ApplicationDeploymentQueue] {
			return q.WhereEq("server_id", int32(server.ID)).OrWhereEq("build_server_id", int32(server.ID))
		}).
		WhereIn("status", []any{models.DeploymentQueued, models.DeploymentInProgress}).
		Get(ctx)
	if err != nil {
		return nil
	}
	cutoff := date.Now(ctx).Add(-time.Duration(timeout) * time.Second)
	for _, deployment := range deployments {
		if deployment.UpdatedAt != nil && deployment.UpdatedAt.Before(cutoff) {
			continue
		}
		uuid := deployment.DeploymentUUID

		return &uuid
	}

	return nil
}

// e17ExecutorFor is the SSH transport of a server.
func e17ExecutorFor(server *models.Server) (serveractions.Executor, error) {
	keyPath, err := e15EnsureKeyFile(server)
	if err != nil {
		return nil, err
	}

	return e17SSHExecutor{runner: ssh.NewRunner(ssh.DefaultOptions()), target: e15SSHTarget(server, keyPath)}, nil
}

// e17SSHExecutor runs a server action batch over SSH.
type e17SSHExecutor struct {
	runner *ssh.Runner
	target ssh.Target
}

func (e e17SSHExecutor) Execute(ctx context.Context, commands []string, options serveractions.ExecOptions) (string, error) {
	result, err := e.runner.Run(ctx, e.target, commands, ssh.RunOptions{
		Timeout:             options.Timeout,
		NoSudo:              options.NoSudo,
		DisableMultiplexing: options.DisableMultiplexing,
		MaxAttempts:         options.MaxAttempts,
	})

	return result.Stdout, err
}

// Upload stages a file on the server for Server::uploadProxyFile().
func (e e17SSHExecutor) Upload(ctx context.Context, remotePath, contents string) error {
	return e.runner.WriteFile(ctx, e.target, remotePath, contents)
}

// e17RegistryURL is coolifyRegistryUrl(): the registry setting of the
// instance, or the configured default.
func e17RegistryURL(ctx context.Context) string {
	if settings, err := models.InstanceSettingsFor(ctx); err == nil && settings != nil && settings.DockerRegistryURL != "" {
		return settings.DockerRegistryURL
	}

	return e17EnvOr("REGISTRY_URL", "docker.io")
}

// e17RcloneImage is RcloneTransfer::image().
func e17RcloneImage(ctx context.Context) string {
	registry := e17EnvOr("REGISTRY_URL", "docker.io")
	configured := os.Getenv("RCLONE_IMAGE")
	if configured == "" {
		configured = registry + "/rclone/rclone:1.75.2@sha256:2687085f718d3c628f7fdfb77c52a1d344332aed543110bb88088f2c70d43eb5"
	}

	return backup.RcloneImage(configured, registry, e17RegistryURL(ctx))
}

func e17EnvOr(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}

	return fallback
}
