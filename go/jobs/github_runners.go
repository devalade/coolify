package jobs

import (
	"context"
	"errors"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/queue"

	"app/internal/githubrunner"
)

// E22ReconcileLockKey keeps one reconciliation of the GitHub runners at a time,
// which PHP expresses with ShouldBeUnique.
const E22ReconcileLockKey = "github-runners-reconcile"

// ProvisionGithubRunner starts one ephemeral runner for a queued execution.
// When no server has free capacity the execution stays queued and is retried by
// CleanupGithubRunner or ReconcileGithubRunners.
type ProvisionGithubRunner struct {
	ExecutionID int64
}

func (ProvisionGithubRunner) JobOptions() queue.Options {
	return queue.Options{Queue: "go-high", Tries: 1, Timeout: 900 * time.Second}
}

func (j ProvisionGithubRunner) Handle(ctx context.Context) error {
	return e22GithubRunnerService().Provision(ctx, j.ExecutionID)
}

// CleanupGithubRunner removes the Docker resources of a finished runner,
// cancels the workflow run of a job that it did not finish, removes the runner
// from GitHub, and starts the next queued execution.
type CleanupGithubRunner struct {
	ExecutionID int64
}

func (CleanupGithubRunner) JobOptions() queue.Options {
	return queue.Options{Queue: "go-high", Tries: 1, Timeout: 120 * time.Second}
}

func (j CleanupGithubRunner) Handle(ctx context.Context) error {
	return e22GithubRunnerService().Cleanup(ctx, j.ExecutionID)
}

// DeregisterGithubRunner removes a runner from GitHub as a best effort: a
// failure is logged and never blocks the deletion. GitHub refuses to remove a
// runner that still has a job, so a failed removal is retried a few times.
type DeregisterGithubRunner struct {
	GithubAppID int64
	RunnerID    int64
}

// E22DeregisterTries is how often GitHub is asked to forget a runner.
const E22DeregisterTries = 5

func (DeregisterGithubRunner) JobOptions() queue.Options {
	return queue.Options{Queue: "go-high", Tries: E22DeregisterTries, Timeout: 120 * time.Second}
}

func (j DeregisterGithubRunner) Handle(ctx context.Context) error {
	attempt := queue.AttemptOf(ctx).Number()
	err := e22GithubRunnerService().Deregister(ctx, j.GithubAppID, j.RunnerID, attempt, E22DeregisterTries)
	if delay, retry := githubrunner.RetryLaterDelay(err); retry {
		return queue.Release(delay)
	}

	return err
}

// ReconcileGithubRunners compares the runner executions with the runner
// containers on each runner server, and starts the queued work whose dispatch
// was lost.
type ReconcileGithubRunners struct{}

func (ReconcileGithubRunners) JobOptions() queue.Options {
	return queue.Options{Queue: "go-high", Tries: 1, Timeout: 300 * time.Second}
}

func (ReconcileGithubRunners) Handle(ctx context.Context) error {
	lock := cache.Lock(E22ReconcileLockKey, 300*time.Second)

	err := lock.BlockRun(ctx, 5*time.Second, func(ctx context.Context) error {
		return e22GithubRunnerService().Reconcile(ctx)
	})
	var timeout *cache.LockTimeoutError
	if errors.As(err, &timeout) {
		return nil
	}

	return err
}

// e22GithubRunnerService wires the runner flows to the queue. The flows dispatch
// each other, which the jobs package does with its own job types.
func e22GithubRunnerService() *githubrunner.Service {
	return &githubrunner.Service{
		Remote: githubrunner.NewSSHRunner(),
		DispatchProvision: func(ctx context.Context, executionID int64, delay time.Duration) error {
			return e22DispatchGithubRunner(ctx, ProvisionGithubRunner{ExecutionID: executionID}, delay)
		},
		DispatchCleanup: func(ctx context.Context, executionID int64, delay time.Duration) error {
			return e22DispatchGithubRunner(ctx, CleanupGithubRunner{ExecutionID: executionID}, delay)
		},
		DispatchDeregister: func(ctx context.Context, githubAppID, runnerID int64, delay time.Duration) error {
			return e22DispatchGithubRunner(ctx, DeregisterGithubRunner{GithubAppID: githubAppID, RunnerID: runnerID}, delay)
		},
	}
}

func e22DispatchGithubRunner(ctx context.Context, job any, delay time.Duration) error {
	if delay <= 0 {
		_, err := queue.Dispatch(ctx, job)

		return err
	}

	_, err := queue.Delay(delay).Dispatch(ctx, job)

	return err
}
