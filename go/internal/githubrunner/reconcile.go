package githubrunner

import (
	"context"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"go.laravel.com/model"

	"app/models"
)

// Timeouts of the reconciliation, in minutes.
const (
	ProvisioningTimeoutMinutes        = 20
	DefaultCapacityWaitTimeoutMinutes = 60
)

var runnerUUIDPattern = regexp.MustCompile(`^[a-z0-9]+$`)

// Reconcile compares the runner executions with the runner containers on each
// runner server. It cleans up stopped and orphaned runners, applies the wait,
// idle, and job timeouts, and restarts provisioning for queued executions whose
// dispatch was lost.
func (s *Service) Reconcile(ctx context.Context) error {
	serverIDs, err := s.serversToReconcile(ctx)
	if err != nil {
		return err
	}

	for _, serverID := range serverIDs {
		server, err := model.Query[models.Server]().WhereEq("id", serverID).With("settings").First(ctx)
		if err != nil {
			if isNotFound(err) {
				continue
			}

			return fmt.Errorf("load server %d: %w", serverID, err)
		}
		if !server.IsFunctional() {
			continue
		}
		if err := s.reconcileServer(ctx, &server); err != nil {
			slog.WarnContext(ctx, "could not reconcile the GitHub runners of a server", "server_id", server.ID, "error", err)
		}
	}

	if err := s.removeRunnersOfDeletedServers(ctx); err != nil {
		return err
	}

	return s.reconcileQueued(ctx)
}

// serversToReconcile are the servers with enabled runners or with executions
// that still occupy a runner. Disabling keeps running jobs, so a disabled
// server is reconciled until its last runner is done.
func (s *Service) serversToReconcile(ctx context.Context) ([]int64, error) {
	fromConfigs, err := model.Query[models.GithubRunnerConfig]().
		WhereEq("is_enabled", true).
		Pluck[int64](ctx, "server_id")
	if err != nil {
		return nil, fmt.Errorf("list the servers with runner configs: %w", err)
	}
	fromExecutions, err := model.Query[models.GithubRunnerExecution]().
		WhereIn("status", OccupyingStatuses()).
		WhereNotNull("server_id").
		Pluck[int64](ctx, "server_id")
	if err != nil {
		return nil, fmt.Errorf("list the servers with runners: %w", err)
	}

	seen := map[int64]bool{}
	ids := make([]int64, 0, len(fromConfigs)+len(fromExecutions))
	for _, id := range append(fromConfigs, fromExecutions...) {
		if seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}

	return ids, nil
}

// removeRunnersOfDeletedServers removes executions that still occupy a runner
// of a deleted server, because they block deleting the GitHub App.
func (s *Service) removeRunnersOfDeletedServers(ctx context.Context) error {
	query := model.Query[models.GithubRunnerExecution]().WhereNull("server_id")
	if err := s.deleteAndDeregister(ctx, query); err != nil {
		return fmt.Errorf("remove the runners of deleted servers: %w", err)
	}

	return nil
}

func (s *Service) reconcileServer(ctx context.Context, server *models.Server) error {
	result, err := s.Remote.Run(ctx, server, []string{ListCommand()})
	if err != nil {
		return nil
	}
	containers := parseContainers(result.Stdout)

	executions, err := model.Query[models.GithubRunnerExecution]().
		WhereEq("server_id", server.ID).
		WhereIn("status", OccupyingStatuses()).
		Get(ctx)
	if err != nil {
		return fmt.Errorf("list the runners of server %d: %w", server.ID, err)
	}

	occupied := map[string]bool{}
	for i := range executions {
		execution := &executions[i]
		occupied[execution.UUID] = true

		status, message, failed := s.failureFor(ctx, execution, containers[execution.UUID])
		if !failed {
			continue
		}
		if err := execution.Finish(ctx, status, &message); err != nil {
			return fmt.Errorf("finish execution %d: %w", execution.ID, err)
		}
		s.dispatchCleanup(ctx, execution.ID, 0)
	}

	orphans := make([]string, 0, len(containers))
	for uuid := range containers {
		if !occupied[uuid] {
			orphans = append(orphans, uuid)
		}
	}
	orphans, err = s.orphanUUIDs(ctx, orphans)
	if err != nil {
		return err
	}
	for _, uuid := range orphans {
		if _, err := s.Remote.Run(ctx, server, CleanupCommands(uuid)); err != nil {
			slog.DebugContext(ctx, "could not remove an orphaned GitHub runner", "execution", uuid, "error", err)
		}
	}

	return nil
}

// orphanUUIDs keeps the container uuids without an execution that occupies a
// runner. One host can be added as more than one server, so the container list
// of a host also has the runners of the other servers on it.
func (s *Service) orphanUUIDs(ctx context.Context, uuids []string) ([]string, error) {
	if len(uuids) == 0 {
		return nil, nil
	}

	occupying, err := model.Query[models.GithubRunnerExecution]().
		WhereIn("uuid", uuids).
		WhereIn("status", OccupyingStatuses()).
		Pluck[string](ctx, "uuid")
	if err != nil {
		return nil, fmt.Errorf("list the occupying runners of orphaned containers: %w", err)
	}
	kept := map[string]bool{}
	for _, uuid := range occupying {
		kept[uuid] = true
	}

	orphans := make([]string, 0, len(uuids))
	for _, uuid := range uuids {
		if !kept[uuid] {
			orphans = append(orphans, uuid)
		}
	}

	return orphans, nil
}

// failureFor reports the status and message of an execution that must stop, or
// failed false when it is fine.
func (s *Service) failureFor(ctx context.Context, execution *models.GithubRunnerExecution, containerStates map[string]string) (models.GithubRunnerStatus, string, bool) {
	now := s.now(ctx)

	if execution.Status == models.RunnerProvisioning {
		if execution.UpdatedAt != nil && execution.UpdatedAt.Before(now.Add(-ProvisioningTimeoutMinutes*time.Minute)) {
			return models.RunnerFailed, fmt.Sprintf("Provisioning did not finish in %d minutes.", ProvisioningTimeoutMinutes), true
		}

		return "", "", false
	}

	switch containerStates[NameFor(execution.UUID)] {
	case "running", "restarting", "paused":
	default:
		return models.RunnerFailed, "The runner container stopped before GitHub reported a job result.", true
	}

	config, err := s.config(ctx, execution)
	if err != nil {
		return "", "", false
	}
	if config == nil {
		return "", "", false
	}

	if execution.Status == models.RunnerIdle {
		since := execution.UpdatedAt
		if execution.ReadyAt != nil {
			since = execution.ReadyAt
		}
		if since != nil && since.Before(now.Add(-time.Duration(config.IdleTimeout)*time.Minute)) {
			return models.RunnerCancelled, fmt.Sprintf("No job was assigned to the runner within %d minutes.", config.IdleTimeout), true
		}
	}

	if execution.Status == models.RunnerRunning {
		since := execution.UpdatedAt
		if execution.StartedAt != nil {
			since = execution.StartedAt
		}
		if since != nil && since.Before(now.Add(-time.Duration(config.JobTimeout)*time.Minute)) {
			return models.RunnerTimedOut, fmt.Sprintf("The job ran longer than %d minutes.", config.JobTimeout), true
		}
	}

	return "", "", false
}

// parseContainers reads the list output into execution uuid => container name
// => state. A line with another shape is not a runner container.
func parseContainers(output string) map[string]map[string]string {
	containers := map[string]map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(output), "\n") {
		parts := strings.Fields(strings.TrimSpace(line))
		if len(parts) != 3 || !runnerUUIDPattern.MatchString(parts[0]) {
			continue
		}
		uuid, name, state := parts[0], parts[1], parts[2]
		if containers[uuid] == nil {
			containers[uuid] = map[string]string{}
		}
		containers[uuid][name] = state
	}

	return containers
}

// reconcileQueued finishes the executions that waited too long for capacity and
// starts the queues that lost their dispatch.
func (s *Service) reconcileQueued(ctx context.Context) error {
	queued, err := model.Query[models.GithubRunnerExecution]().
		WhereEq("status", models.RunnerQueued).
		OrderBy("id").
		Get(ctx)
	if err != nil {
		return fmt.Errorf("list the queued runners: %w", err)
	}
	if len(queued) == 0 {
		return nil
	}

	appIDs := []int64{}
	seen := map[int64]bool{}
	grouped := map[int64][]models.GithubRunnerExecution{}
	for _, execution := range queued {
		grouped[execution.GithubAppID] = append(grouped[execution.GithubAppID], execution)
		if !seen[execution.GithubAppID] {
			seen[execution.GithubAppID] = true
			appIDs = append(appIDs, execution.GithubAppID)
		}
	}

	for _, appID := range appIDs {
		timeout, err := s.capacityWaitTimeout(ctx, appID)
		if err != nil {
			return err
		}

		for _, execution := range grouped[appID] {
			since := execution.CreatedAt
			if execution.QueuedAt != nil {
				since = execution.QueuedAt
			}
			if since != nil && since.Before(s.now(ctx).Add(-time.Duration(timeout)*time.Minute)) {
				message := fmt.Sprintf("No runner server had free capacity within %d minutes.", timeout)
				if err := execution.Finish(ctx, models.RunnerTimedOut, &message); err != nil {
					return fmt.Errorf("time out execution %d: %w", execution.ID, err)
				}
			}
		}
		s.dispatchQueued(ctx, appID)
	}

	return nil
}

// capacityWaitTimeout is the longest wait a queued execution may have for
// capacity. Disabled configurations count too: disabling pauses admission, it
// does not drop the queue.
func (s *Service) capacityWaitTimeout(ctx context.Context, githubAppID int64) (int, error) {
	timeout, err := model.Query[models.GithubRunnerConfig]().
		WhereEq("github_app_id", githubAppID).
		Max[*int64](ctx, "capacity_wait_timeout")
	if err != nil {
		return 0, fmt.Errorf("read the capacity wait timeout of GitHub App %d: %w", githubAppID, err)
	}
	if timeout == nil {
		return DefaultCapacityWaitTimeoutMinutes, nil
	}

	return int(*timeout), nil
}
