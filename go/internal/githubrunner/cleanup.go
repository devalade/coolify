package githubrunner

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

// DeregisterRetryDelay is multiplied by the attempt number for the next try of
// a runner that GitHub refused to remove.
const DeregisterRetryDelay = 60 * time.Second

// QueuedDispatchLimit is how many queued executions of an App are started at
// once when capacity frees up.
const QueuedDispatchLimit = 10

// Cleanup removes the Docker resources of a finished runner, cancels the
// workflow run of a job that it did not finish, removes the runner from GitHub,
// and gives the free capacity to the next queued execution.
func (s *Service) Cleanup(ctx context.Context, executionID int64) error {
	execution, err := model.Find[models.GithubRunnerExecution](ctx, executionID)
	if err != nil {
		if isNotFound(err) {
			return nil
		}

		return fmt.Errorf("load execution %d: %w", executionID, err)
	}

	server, err := s.server(ctx, &execution)
	if err != nil {
		return err
	}

	// Another Coolify instance manages a transferred server and its runners:
	// never touch them from here.
	if server != nil && server.IsTransferredAway() {
		slog.InfoContext(ctx, "skipped GitHub runner cleanup: the server was transferred to another instance", "execution", execution.UUID)
		s.dispatchQueued(ctx, execution.GithubAppID)

		return nil
	}

	if server != nil {
		if _, err := s.Remote.Run(ctx, server, CleanupCommands(execution.UUID)); err != nil {
			slog.WarnContext(ctx, "could not remove the GitHub runner containers", "execution", execution.UUID, "error", err)
		}
	}

	app, err := s.app(ctx, &execution)
	if err != nil && !isNotFound(err) {
		return err
	}
	if app != nil {
		api, err := s.apiFor(ctx, app)
		if err != nil {
			slog.WarnContext(ctx, "could not build the GitHub client of a runner cleanup", "execution", execution.UUID, "error", err)
		} else {
			if jobMayStillRun(&execution) {
				repository := deref(execution.RepositoryFullName)
				if execution.WorkflowJobID != nil {
					if _, err := api.CancelUnfinishedWorkflowRun(ctx, repository, *execution.WorkflowJobID); err != nil {
						slog.WarnContext(ctx, "could not cancel the workflow run of a stopped GitHub runner", "execution", execution.UUID, "error", err)
					}
				}
			}

			if execution.RunnerID != nil && *execution.RunnerID != 0 {
				if err := api.DeleteRunner(ctx, *execution.RunnerID); err != nil {
					// GitHub refuses to remove a runner while it has a job, for
					// example until a cancelled run ends.
					s.dispatchDeregister(ctx, execution.GithubAppID, *execution.RunnerID, DeregisterRetryDelay)
				}
			}
		}
	}

	s.dispatchQueued(ctx, execution.GithubAppID)

	return nil
}

// jobMayStillRun reports whether a job was assigned to the runner and GitHub
// did not report its result, so the job stays in progress after Coolify removes
// the runner (failed container, timeout, or cancel).
func jobMayStillRun(execution *models.GithubRunnerExecution) bool {
	return execution.Status != models.RunnerCompleted &&
		execution.StartedAt != nil &&
		execution.WorkflowJobID != nil &&
		deref(execution.RepositoryFullName) != ""
}

// Deregister removes a runner from GitHub as a best effort: a failure of the
// last attempt is logged and never blocks the deletion of the execution.
func (s *Service) Deregister(ctx context.Context, githubAppID, runnerID int64, attempt, tries int) error {
	app, err := model.Find[models.GithubApp](ctx, githubAppID)
	if err != nil {
		if isNotFound(err) {
			return nil
		}

		return fmt.Errorf("load GitHub App %d: %w", githubAppID, err)
	}

	api, err := s.apiFor(ctx, &app)
	if err != nil {
		return err
	}
	if err := api.DeleteRunner(ctx, runnerID); err != nil {
		if attempt < tries {
			return &retryLaterError{delay: time.Duration(attempt) * DeregisterRetryDelay, cause: err}
		}
		slog.WarnContext(ctx, "could not remove GitHub runner", "github_app_id", githubAppID, "runner_id", runnerID, "error", err)
	}

	return nil
}

// retryLaterError asks a job to release itself and run again after a delay.
type retryLaterError struct {
	delay time.Duration
	cause error
}

func (e *retryLaterError) Error() string {
	return fmt.Sprintf("retry in %s: %v", e.delay, e.cause)
}

func (e *retryLaterError) Unwrap() error {
	return e.cause
}

// RetryLaterDelay reports the delay a job must wait when the error asks for a
// retry, and false for any other error.
func RetryLaterDelay(err error) (time.Duration, bool) {
	var retry *retryLaterError
	if errors.As(err, &retry) {
		return retry.delay, true
	}

	return 0, false
}

// DispatchQueued starts the oldest queued executions of an App, so the work
// that waited for capacity is not lost.
func (s *Service) DispatchQueued(ctx context.Context, githubAppID int64) error {
	s.dispatchQueued(ctx, githubAppID)

	return nil
}

func (s *Service) dispatchQueued(ctx context.Context, githubAppID int64) {
	if s.DispatchProvision == nil {
		return
	}

	ids, err := model.Query[models.GithubRunnerExecution]().
		WhereEq("github_app_id", githubAppID).
		WhereEq("status", models.RunnerQueued).
		OrderBy("id").
		Limit(QueuedDispatchLimit).
		Pluck[int64](ctx, "id")
	if err != nil {
		slog.WarnContext(ctx, "could not list the queued GitHub runners", "github_app_id", githubAppID, "error", err)

		return
	}

	for _, id := range ids {
		if err := s.DispatchProvision(ctx, id, 0); err != nil {
			slog.WarnContext(ctx, "could not queue a GitHub runner provision", "execution_id", id, "error", err)
		}
	}
}

// deleteAndDeregister removes every execution that matches the query and asks
// GitHub to forget its runner first.
func (s *Service) deleteAndDeregister(ctx context.Context, query *model.Builder[models.GithubRunnerExecution]) error {
	rows, err := query.WhereIn("status", OccupyingStatuses()).WhereNotNull("runner_id").Get(ctx)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if row.RunnerID != nil {
			s.dispatchDeregister(ctx, row.GithubAppID, *row.RunnerID, 0)
		}
	}

	_, err = query.Delete(ctx)

	return err
}

func isNotFound(err error) bool {
	return db.IsNotFound(err)
}
