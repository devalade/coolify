package jobs

// E-01d: a redelivered deployment job must not run the pipeline twice while the
// first worker still owns the row. The claim is a conditional update: a worker
// with the same queue attempt keeps its row, a different attempt wins only when
// the row went stale (the owner died, or its worker was killed).

import (
	"context"
	"time"

	"go.laravel.com/db"

	"app/models"
)

// e01dClaimStaleAfter is the window after which a row with another attempt is
// considered abandoned: the queue timeout of the deployment job.
const e01dClaimStaleAfter = 3660 * time.Second

// e01dClaimDeployment records the worker of this attempt when no other live
// attempt owns the row. False means another worker owns it, so the job stops
// without touching the deployment.
func e01dClaimDeployment(ctx context.Context, row *models.ApplicationDeploymentQueue) (bool, error) {
	return e01dClaimDeploymentFor(ctx, row, e01bAttemptID(ctx), e01bWorkerName(), time.Now().UTC())
}

func e01dClaimDeploymentFor(ctx context.Context, row *models.ApplicationDeploymentQueue, attemptID, worker string, now time.Time) (bool, error) {
	if attemptID == "" {
		// A direct Handle call in a test is not an attempt.
		return true, nil
	}
	updated, err := db.Table("application_deployment_queues").
		WhereEq("id", row.ID).
		WhereGroup(func(query *db.Query) *db.Query {
			return query.
				WhereNull("horizon_job_id").
				OrWhereEq("horizon_job_id", attemptID).
				OrWhere("updated_at", "<", now.Add(-e01dClaimStaleAfter))
		}).
		Update(ctx, db.Values{
			"horizon_job_worker": worker,
			"horizon_job_id":     attemptID,
			"updated_at":         now,
		})
	if err != nil {
		return false, err
	}

	return updated == 1, nil
}
