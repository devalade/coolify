package githubrunner

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/internal/ssh"
	"app/models"
)

// MaxAttempts is how often a runner that fails to start is tried again.
const MaxAttempts = 3

// ProvisionRetryDelay is multiplied by the attempt number for the next try.
const ProvisionRetryDelay = 30 * time.Second

// DockerReadyAttempts is how long the Docker sidecar of a dind runner may take
// to answer, in seconds.
const DockerReadyAttempts = 60

// Remote runs one command batch on a server, as instant_remote_process() does.
type Remote interface {
	Run(ctx context.Context, server *models.Server, commands []string) (ssh.Result, error)
}

// Service runs the runner flows that the jobs call. The dispatch fields let a
// job dispatch another job without an import cycle; a nil field skips it.
type Service struct {
	Remote Remote
	// APIFor builds the GitHub client of an App. It defaults to the real one.
	APIFor func(ctx context.Context, app *models.GithubApp) (*API, error)
	// Now defaults to the application clock.
	Now func(ctx context.Context) time.Time
	// Sleep defaults to a timer that respects the context.
	Sleep func(ctx context.Context, duration time.Duration) error

	DispatchProvision  func(ctx context.Context, executionID int64, delay time.Duration) error
	DispatchCleanup    func(ctx context.Context, executionID int64, delay time.Duration) error
	DispatchDeregister func(ctx context.Context, githubAppID, runnerID int64, delay time.Duration) error
}

// Provision starts one ephemeral runner for a queued execution on the least
// busy matching server. A runner that fails to start is removed and tried
// again, possibly on another server, up to MaxAttempts.
func (s *Service) Provision(ctx context.Context, executionID int64) error {
	execution, err := s.reserveServer(ctx, executionID)
	if err != nil {
		return fmt.Errorf("reserve a server for execution %d: %w", executionID, err)
	}
	if execution == nil {
		return nil
	}

	if err := s.start(ctx, execution); err != nil {
		return s.handleFailure(ctx, execution, err)
	}

	return nil
}

// Starter provisions one runner container: it prepares the server, registers
// the runner on GitHub, and starts it. It writes nothing to the database, so a
// golden fixture can run it against a recorded server and client.
type Starter struct {
	Remote Remote
	API    *API
	Sleep  func(ctx context.Context, duration time.Duration) error
	// Before runs between the steps. It reports whether the execution still
	// needs a runner, and gives its current server, so a transfer that just
	// finished stops the next batch.
	Before func(ctx context.Context) (finished bool, server *models.Server, err error)
}

// StartResult is what a started runner leaves for the caller to store.
type StartResult struct {
	JIT           JITConfig
	RunnerGroupID int64
	CreatedGroup  bool
	// Finished reports that the execution stopped needing a runner during the
	// start, so the caller stores nothing else.
	Finished bool
}

// Start runs the provisioning steps of one runner.
func (s *Starter) Start(ctx context.Context, container *Container, server *models.Server, config *models.GithubRunnerConfig, app *models.GithubApp) (StartResult, error) {
	var result StartResult

	if _, err := s.Remote.Run(ctx, server, container.PrepareCommands()); err != nil {
		return result, fmt.Errorf("prepare the runner container: %w", err)
	}
	if container.UsesDind() {
		if err := s.waitForDocker(ctx, container, server); err != nil {
			return result, err
		}
	}

	finished, current, err := s.before(ctx)
	if err != nil || finished {
		result.Finished = finished

		return result, err
	}
	if current != nil {
		server = current
	}

	result.RunnerGroupID = 0
	if app.RunnerGroupID != nil {
		result.RunnerGroupID = *app.RunnerGroupID
	}
	if result.RunnerGroupID == 0 {
		group, err := s.API.EnsureRunnerGroup(ctx)
		if err != nil {
			return result, err
		}
		result.RunnerGroupID = group.ID
		result.CreatedGroup = true
	}

	result.JIT, err = s.API.GenerateJITConfig(ctx, container.Name(), config.RegisteredLabels(), result.RunnerGroupID)
	if err != nil {
		return result, err
	}

	finished, current, err = s.before(ctx)
	if err != nil || finished {
		result.Finished = finished

		return result, err
	}
	if current != nil {
		server = current
	}

	if _, err := s.Remote.Run(ctx, server, container.StartCommands(result.JIT.EncodedJITConfig)); err != nil {
		return result, fmt.Errorf("start the runner container: %w", err)
	}

	finished, _, err = s.before(ctx)
	if err != nil || finished {
		result.Finished = finished

		return result, err
	}

	return result, nil
}

// waitForDocker waits until the sidecar daemon answers, at most
// DockerReadyAttempts seconds.
func (s *Starter) waitForDocker(ctx context.Context, container *Container, server *models.Server) error {
	for attempt := 0; attempt < DockerReadyAttempts; attempt++ {
		if result, err := s.Remote.Run(ctx, server, []string{container.DockerReadyCommand()}); err == nil && result.Stdout != "" {
			return nil
		}
		if err := s.sleep(ctx, time.Second); err != nil {
			return err
		}
	}

	return fmt.Errorf("The Docker sidecar did not start within %d seconds.", DockerReadyAttempts)
}

func (s *Starter) before(ctx context.Context) (bool, *models.Server, error) {
	if s.Before == nil {
		return false, nil, nil
	}

	return s.Before(ctx)
}

func (s *Starter) sleep(ctx context.Context, duration time.Duration) error {
	if s.Sleep != nil {
		return s.Sleep(ctx, duration)
	}

	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// start prepares the container, registers the runner on GitHub, and starts it.
func (s *Service) start(ctx context.Context, execution *models.GithubRunnerExecution) error {
	config, err := s.config(ctx, execution)
	if err != nil {
		return err
	}
	server, err := s.server(ctx, execution)
	if err != nil {
		return err
	}
	app, err := s.app(ctx, execution)
	if err != nil {
		return err
	}
	api, err := s.apiFor(ctx, app)
	if err != nil {
		return err
	}

	starter := &Starter{
		Remote: s.Remote,
		API:    api,
		Sleep:  s.Sleep,
		Before: func(ctx context.Context) (bool, *models.Server, error) {
			finished, err := s.stopIfFinished(ctx, execution)
			if err != nil || finished {
				return finished, nil, err
			}
			current, err := s.server(ctx, execution)

			return false, current, err
		},
	}

	result, err := starter.Start(ctx, &Container{Execution: execution, Config: config, Server: server}, server, config, app)
	if result.JIT.RunnerID != 0 {
		if err := model.Update(ctx, execution, db.Values{"runner_id": result.JIT.RunnerID}); err != nil {
			return fmt.Errorf("store the runner id of execution %d: %w", execution.ID, err)
		}
	}
	if err != nil {
		return err
	}
	if result.Finished {
		return nil
	}
	if result.CreatedGroup {
		if err := models.F14Update(ctx, app, db.Values{"runner_group_id": result.RunnerGroupID}); err != nil {
			return fmt.Errorf("store the runner group of %s: %w", app.Name, err)
		}
	}

	now := s.now(ctx)
	_, err = model.Query[models.GithubRunnerExecution]().
		WhereEq("id", execution.ID).
		WhereIn("status", OccupyingStatuses()).
		Update(ctx, db.Values{"ready_at": now})
	if err != nil {
		return fmt.Errorf("mark execution %d ready: %w", execution.ID, err)
	}
	_, err = model.Query[models.GithubRunnerExecution]().
		WhereEq("id", execution.ID).
		WhereEq("status", models.RunnerProvisioning).
		Update(ctx, db.Values{"status": models.RunnerIdle})
	if err != nil {
		return fmt.Errorf("mark execution %d idle: %w", execution.ID, err)
	}

	return nil
}

// handleFailure removes the failed runner and queues the job again, or marks it
// failed after the last attempt. GitHub keeps the job queued, so a later runner
// with matching labels can still take it.
func (s *Service) handleFailure(ctx context.Context, execution *models.GithubRunnerExecution, cause error) error {
	finished, err := s.stopIfFinished(ctx, execution)
	if err != nil || finished {
		return err
	}

	if execution.ProvisionAttempts >= MaxAttempts {
		attempts := execution.ProvisionAttempts
		message := fmt.Sprintf("Could not start a runner after %d attempts: %s", attempts, cause)
		_, err := model.Query[models.GithubRunnerExecution]().
			WhereEq("id", execution.ID).
			WhereEq("status", models.RunnerProvisioning).
			Update(ctx, db.Values{
				"status":        models.RunnerFailed,
				"error_message": message,
				"completed_at":  s.now(ctx),
			})
		if err != nil {
			return fmt.Errorf("mark execution %d failed: %w", execution.ID, err)
		}
		s.dispatchCleanup(ctx, execution.ID, 0)

		return nil
	}

	// The retry keeps the execution uuid, so its Docker resources must be gone
	// before it starts again.
	if err := s.Cleanup(ctx, execution.ID); err != nil {
		slog.WarnContext(ctx, "could not clean up a failed GitHub runner", "execution_id", execution.ID, "error", err)
	}
	attempts := execution.ProvisionAttempts
	updated, err := model.Query[models.GithubRunnerExecution]().
		WhereEq("id", execution.ID).
		WhereEq("status", models.RunnerProvisioning).
		Update(ctx, db.Values{
			"status":                  models.RunnerQueued,
			"github_runner_config_id": nil,
			"server_id":               nil,
			"runner_name":             nil,
			"runner_id":               nil,
			"ready_at":                nil,
			"error_message":           fmt.Sprintf("Attempt %d of %d failed: %s", attempts, MaxAttempts, cause),
		})
	if err != nil {
		return fmt.Errorf("queue execution %d again: %w", execution.ID, err)
	}
	if updated == 0 {
		return nil
	}
	s.dispatchProvision(ctx, execution.ID, time.Duration(attempts)*ProvisionRetryDelay)

	return nil
}

// stopIfFinished reports whether the execution no longer needs a runner. A
// deleted execution removes its runner from GitHub; a server that another
// instance took over cancels the runner here.
func (s *Service) stopIfFinished(ctx context.Context, execution *models.GithubRunnerExecution) (bool, error) {
	exists, err := model.Query[models.GithubRunnerExecution]().WhereEq("id", execution.ID).Exists(ctx)
	if err != nil {
		return false, fmt.Errorf("read execution %d: %w", execution.ID, err)
	}
	if !exists {
		if execution.RunnerID != nil {
			s.dispatchDeregister(ctx, execution.GithubAppID, *execution.RunnerID, 0)
		}

		return true, nil
	}

	fresh, err := model.Find[models.GithubRunnerExecution](ctx, execution.ID)
	if err != nil {
		return false, fmt.Errorf("reload execution %d: %w", execution.ID, err)
	}
	*execution = fresh

	server, err := s.server(ctx, execution)
	if err != nil {
		return false, err
	}
	if execution.IsActive() && (server == nil || !server.IsTransferredAway()) {
		return false, nil
	}

	if execution.IsActive() {
		message := "The server was transferred to another Coolify instance."
		if err := execution.Finish(ctx, models.RunnerCancelled, &message); err != nil {
			return false, fmt.Errorf("cancel execution %d: %w", execution.ID, err)
		}
	}
	s.dispatchCleanup(ctx, execution.ID, 0)

	return true, nil
}

// reserveServer picks the least busy matching server and moves the execution
// to "provisioning". Row locks on the execution and on the configs stop
// parallel jobs from overbooking a server.
func (s *Service) reserveServer(ctx context.Context, executionID int64) (*models.GithubRunnerExecution, error) {
	var reserved *models.GithubRunnerExecution

	err := db.Transaction(ctx, func(ctx context.Context) error {
		execution, err := model.Query[models.GithubRunnerExecution]().WhereEq("id", executionID).LockForUpdate().First(ctx)
		if err != nil {
			if db.IsNotFound(err) {
				return nil
			}

			return err
		}
		if execution.Status != models.RunnerQueued {
			return nil
		}

		configs, err := model.Query[models.GithubRunnerConfig]().
			WhereEq("github_app_id", execution.GithubAppID).
			WhereEq("is_enabled", true).
			OrderBy("id").
			LockForUpdate().
			Get(ctx)
		if err != nil {
			return err
		}

		var labels []string
		if execution.Labels != nil {
			labels = execution.Labels.V
		}

		var chosen *models.GithubRunnerConfig
		chosenBusy := 0
		for i := range configs {
			config := &configs[i]
			server, err := s.serverOfConfig(ctx, config)
			if err != nil {
				return err
			}
			if server == nil || !config.MatchesLabels(labels) ||
				(!config.AllowsPullRequests() && execution.IsPullRequest) ||
				!server.CanBuildApplications() || server.IsLocalhost() || !server.IsFunctional() {
				continue
			}
			busy, err := config.OccupiedRunnerCount(ctx)
			if err != nil {
				return err
			}
			if busy >= int(config.MaxRunners) {
				continue
			}
			if chosen == nil || busy < chosenBusy {
				chosen = config
				chosenBusy = busy
			}
		}
		if chosen == nil {
			return nil
		}

		runnerName := NameFor(execution.UUID)
		_, err = model.Query[models.GithubRunnerExecution]().WhereEq("id", execution.ID).Update(ctx, db.Values{
			"github_runner_config_id": chosen.ID,
			"server_id":               chosen.ServerID,
			"status":                  models.RunnerProvisioning,
			"runner_name":             runnerName,
			"provision_attempts":      execution.ProvisionAttempts + 1,
		})
		if err != nil {
			return err
		}

		execution.GithubRunnerConfigID = &chosen.ID
		serverID := chosen.ServerID
		execution.ServerID = &serverID
		execution.Status = models.RunnerProvisioning
		execution.RunnerName = &runnerName
		execution.ProvisionAttempts++
		reserved = &execution

		return nil
	})
	if err != nil {
		return nil, err
	}

	return reserved, nil
}

func (s *Service) config(ctx context.Context, execution *models.GithubRunnerExecution) (*models.GithubRunnerConfig, error) {
	if execution.GithubRunnerConfigID == nil {
		return nil, errors.New("the execution has no runner config")
	}
	config, err := model.Find[models.GithubRunnerConfig](ctx, *execution.GithubRunnerConfigID)
	if err != nil {
		return nil, fmt.Errorf("load runner config %d: %w", *execution.GithubRunnerConfigID, err)
	}

	return &config, nil
}

// serverOfConfig loads the server of a config with its settings.
func (s *Service) serverOfConfig(ctx context.Context, config *models.GithubRunnerConfig) (*models.Server, error) {
	server, err := model.Query[models.Server]().WhereEq("id", config.ServerID).With("settings").First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return nil, nil
		}

		return nil, fmt.Errorf("load server %d: %w", config.ServerID, err)
	}

	return &server, nil
}

func (s *Service) server(ctx context.Context, execution *models.GithubRunnerExecution) (*models.Server, error) {
	if execution.ServerID == nil {
		return nil, nil
	}
	server, err := model.Query[models.Server]().WhereEq("id", *execution.ServerID).With("settings").First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return nil, nil
		}

		return nil, fmt.Errorf("load server %d: %w", *execution.ServerID, err)
	}

	return &server, nil
}

func (s *Service) app(ctx context.Context, execution *models.GithubRunnerExecution) (*models.GithubApp, error) {
	app, err := model.Find[models.GithubApp](ctx, execution.GithubAppID)
	if err != nil {
		return nil, fmt.Errorf("load GitHub App %d: %w", execution.GithubAppID, err)
	}

	return &app, nil
}

func (s *Service) apiFor(ctx context.Context, app *models.GithubApp) (*API, error) {
	if s.APIFor != nil {
		return s.APIFor(ctx, app)
	}

	return NewAPI(ctx, app, s.now(ctx))
}

func (s *Service) now(ctx context.Context) time.Time {
	if s.Now != nil {
		return s.Now(ctx)
	}

	return date.Now(ctx)
}

func (s *Service) dispatchProvision(ctx context.Context, executionID int64, delay time.Duration) {
	if s.DispatchProvision == nil {
		return
	}
	if err := s.DispatchProvision(ctx, executionID, delay); err != nil {
		slog.WarnContext(ctx, "could not queue a GitHub runner provision", "execution_id", executionID, "error", err)
	}
}

func (s *Service) dispatchCleanup(ctx context.Context, executionID int64, delay time.Duration) {
	if s.DispatchCleanup == nil {
		return
	}
	if err := s.DispatchCleanup(ctx, executionID, delay); err != nil {
		slog.WarnContext(ctx, "could not queue a GitHub runner cleanup", "execution_id", executionID, "error", err)
	}
}

func (s *Service) dispatchDeregister(ctx context.Context, githubAppID, runnerID int64, delay time.Duration) {
	if s.DispatchDeregister == nil {
		return
	}
	if err := s.DispatchDeregister(ctx, githubAppID, runnerID, delay); err != nil {
		slog.WarnContext(ctx, "could not queue a GitHub runner deregistration", "github_app_id", githubAppID, "runner_id", runnerID, "error", err)
	}
}

// OccupyingStatuses are the states in which a runner container uses capacity.
func OccupyingStatuses() []models.GithubRunnerStatus {
	return models.OccupyingRunnerStatuses()
}
