package deploy

import (
	"context"
	"testing"
)

// U-10c: a finished deployment updates the maintenance routes, because the
// domains can change with a deployment. A preview deployment does not.
func TestAFinishedDeploymentSyncsTheMaintenancePage(t *testing.T) {
	transport := &e01FakeTransport{replies: map[string]string{
		"docker version --format": "27.0.1",
		"docker buildx version":   "available",
		"echo $HOME":              "/root",
	}}
	engine, queue := e01TestEngine(StatusQueued, transport)
	calls := 0
	engine.Hooks.MaintenancePage = func(context.Context) error { calls++; return nil }

	if err := engine.Run(context.Background()); err != nil {
		t.Fatalf("run: %v", err)
	}
	if queue.Status() != StatusFinished || calls != 1 {
		t.Fatalf("status %q, maintenance sync calls %d, want finished and 1", queue.Status(), calls)
	}
}

func TestAPreviewDeploymentLeavesTheMaintenancePageAlone(t *testing.T) {
	transport := &e01FakeTransport{replies: map[string]string{
		"docker version --format": "27.0.1",
		"docker buildx version":   "available",
		"echo $HOME":              "/root",
	}}
	engine, _ := e01TestEngine(StatusQueued, transport)
	engine.Deployment.PullRequestID = 7
	calls, finished := 0, 0
	engine.Hooks.MaintenancePage = func(context.Context) error { calls++; return nil }
	engine.Hooks.ContainersStatus = func(context.Context) error { finished++; return nil }

	_ = engine.Run(context.Background())
	if finished != 1 {
		t.Fatalf("the preview deployment did not reach its post-deployment steps (%d)", finished)
	}
	if calls != 0 {
		t.Fatalf("a preview deployment synced the maintenance page %d times", calls)
	}
}

func TestAFailedMaintenanceSyncDoesNotFailTheDeployment(t *testing.T) {
	transport := &e01FakeTransport{replies: map[string]string{
		"docker version --format": "27.0.1",
		"docker buildx version":   "available",
		"echo $HOME":              "/root",
	}}
	engine, queue := e01TestEngine(StatusQueued, transport)
	engine.Hooks.MaintenancePage = func(context.Context) error { return context.DeadlineExceeded }

	if err := engine.Run(context.Background()); err != nil {
		t.Fatalf("run: %v", err)
	}
	if queue.Status() != StatusFinished {
		t.Fatalf("status = %q, want finished", queue.Status())
	}
}
