package api_test

// A-12b: the lifecycle actions and the delete queue their job. The record and
// replay cases prove the answers; this test proves the dispatch, which the
// replay cannot see.

import (
	"testing"

	"go.laravel.com/laraveltest"
	"go.laravel.com/queuetest"

	"app/bootstrap"
	"app/jobs"
	"app/tests/api"
)

const (
	a12bDeployToken = "4|a12b-deploy-secret-000000000000000000"
	a12bDeleteToken = "3|a12b-delete-secret-000000000000000000"
)

func TestA12bLifecycleAndDeleteQueueTheirJob(t *testing.T) {
	databaseURL := api.A00Seed(t, "a12b")
	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(api.A00Env(databaseURL)))
	queued := queuetest.New(client)

	deploy := client.WithHeader("Authorization", "Bearer "+a12bDeployToken)
	if response := deploy.Post("/api/v1/services/a12b-reparse-service/start", nil); response.Status != 200 {
		t.Fatalf("start: status %d, body %s", response.Status, response.Body)
	}
	queued.AssertPushed(func(job queuetest.Job[jobs.A12bServiceLifecycle]) bool {
		return job.Job.ServiceID == 101 && job.Job.Action == "start" && job.Job.PullLatest
	})

	if response := deploy.Post("/api/v1/services/a12b-service/stop", nil); response.Status != 200 {
		t.Fatalf("stop: status %d, body %s", response.Status, response.Body)
	}
	queued.AssertPushed(func(job queuetest.Job[jobs.A12bServiceLifecycle]) bool {
		return job.Job.ServiceID == 100 && job.Job.Action == "stop"
	})

	if response := deploy.Post("/api/v1/services/a12b-service/restart?latest=1", nil); response.Status != 200 {
		t.Fatalf("restart: status %d, body %s", response.Status, response.Body)
	}
	queued.AssertPushed(func(job queuetest.Job[jobs.A12bServiceLifecycle]) bool {
		return job.Job.ServiceID == 100 && job.Job.Action == "restart" && job.Job.PullLatest
	})

	remove := client.WithHeader("Authorization", "Bearer "+a12bDeleteToken)
	if response := remove.Delete("/api/v1/services/a12b-delete-service"); response.Status != 200 {
		t.Fatalf("delete: status %d, body %s", response.Status, response.Body)
	}
	queued.AssertPushed(func(job queuetest.Job[jobs.DeleteResource]) bool {
		return job.Job.Kind == "service" && job.Job.ID == 102 && job.Job.Options != nil && job.Job.Options.DeleteVolumes
	})
}
