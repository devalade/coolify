package jobs

// E-01b: the queue job around the deployment engine. It takes the id of an
// application_deployment_queues row, maps the row and its application onto
// internal/deploy, runs the pipeline, and keeps the row and the follow-up jobs
// in step with the deployment.

import (
	"context"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/queue"
)

// ApplicationDeployment runs one queued application deployment. It is the Go
// port of App\Jobs\ApplicationDeploymentJob.
type ApplicationDeployment struct {
	DeploymentQueueID int64 `json:"deployment_queue_id"`
}

// JobOptions matches the PHP job: one attempt, the deployment timeout plus a
// reserve for the log and the helper cleanup.
func (ApplicationDeployment) JobOptions() queue.Options {
	return queue.Options{Queue: "go-high", Tries: 1, Timeout: 3660 * time.Second}
}

// Handle runs the deployment of the row. A failed deployment is recorded on the
// row, so it does not fail the queue job and is never retried.
func (j ApplicationDeployment) Handle(ctx context.Context) error {
	row, err := e01bLoadDeployment(ctx, j.DeploymentQueueID)
	if err != nil {
		return err
	}
	if row.Status.IsFinal() {
		return nil
	}

	view, buildErr := e01bBuildView(ctx, row)
	if buildErr != nil {
		var queueView *e01bDeploymentQueue
		if view != nil {
			queueView = view.Queue
		} else {
			queueView = e01bNewDeploymentQueue(ctx, row)
		}

		return e01bFailUnbuildable(ctx, queueView, buildErr)
	}

	// Record the worker before the first remote command, so a deployment of a
	// worker that stopped can be recognised.
	values := db.Values{
		"horizon_job_worker": e01bWorkerName(),
		"updated_at":         time.Now().UTC(),
	}
	if attemptID := e01bAttemptID(ctx); attemptID != "" {
		values["horizon_job_id"] = attemptID
	}
	if _, err := db.Table("application_deployment_queues").WhereEq("id", row.ID).Update(ctx, values); err != nil {
		return err
	}

	runErr := view.Engine.Run(ctx)
	if view.Queue.Status().IsFinal() {
		return nil
	}

	return runErr
}
