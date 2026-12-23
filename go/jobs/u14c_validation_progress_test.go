package jobs

import (
	"context"
	"errors"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/internal/serverops"
	"app/models"
)

// u14cExecutor answers the commands of a healthy Debian host, or refuses the
// first one when unreachable is set.
type u14cExecutor struct {
	unreachable bool
	// afterVersion runs for each command that follows the version check, that is the work of a validated server.
	afterVersion func(ctx context.Context)
	versionSeen  *bool
}

func (e u14cExecutor) Execute(ctx context.Context, commands []string, _ serverops.ExecOptions) (string, error) {
	if e.versionSeen != nil && *e.versionSeen && e.afterVersion != nil {
		e.afterVersion(ctx)
	}
	if e.versionSeen != nil && commands[0] == "docker compose version --short" {
		*e.versionSeen = true
	}
	if e.unreachable {
		return "", errors.New("ssh: connect to host 10.0.0.1 port 22: Connection refused")
	}
	switch commands[0] {
	case "cat /etc/os-release":
		return "ID=debian\n", nil
	case "docker version --format json":
		return `{"Server":{"Version":"27.3.1"}}`, nil
	case "docker compose version --short":
		return "2.30.3", nil
	default:
		return "ok", nil
	}
}

func u14cValidationServer(t *testing.T, ctx context.Context) models.Server {
	t.Helper()

	e01dSeedApplication(t, ctx)
	if err := db.Table("server_settings").Insert(ctx, db.Values{
		"id": 1, "server_id": 1, "is_reachable": false, "is_usable": false,
	}); err != nil {
		t.Fatalf("insert the server settings: %v", err)
	}
	server, err := model.Query[models.Server]().Find(ctx, 1)
	if err != nil {
		t.Fatalf("load the server: %v", err)
	}

	return server
}

func TestU14CValidationJobStoresTheStepsOfTheDialog(t *testing.T) {
	ctx, _, _ := e01dDatabase(t)
	server := u14cValidationServer(t, ctx)

	if err := (ValidateAndInstallServer{Server: server, Exec: u14cExecutor{}}).Handle(ctx); err != nil {
		t.Fatalf("Handle: %v", err)
	}

	progress, found, err := serverops.ProgressStore{ServerID: server.ID}.Load(ctx)
	if err != nil || !found {
		t.Fatalf("the job stored no progress: found=%v err=%v", found, err)
	}
	if !progress.Complete() {
		t.Fatalf("a healthy server must pass every step: %+v", progress.Checkpoints)
	}
}

func TestU14CValidationJobMarksTheUnreachableStep(t *testing.T) {
	ctx, _, _ := e01dDatabase(t)
	server := u14cValidationServer(t, ctx)

	if err := (ValidateAndInstallServer{Server: server, Exec: u14cExecutor{unreachable: true}}).Handle(ctx); err != nil {
		t.Fatalf("Handle: %v", err)
	}

	progress, found, err := serverops.ProgressStore{ServerID: server.ID}.Load(ctx)
	if err != nil || !found {
		t.Fatalf("the job stored no progress: found=%v err=%v", found, err)
	}
	if got := progress.Checkpoints[serverops.StepReachable].Status; got != serverops.CheckpointError {
		t.Fatalf("the reachability step is %q, want error", got)
	}
	if got := progress.Checkpoints[serverops.StepOS].Status; got != serverops.CheckpointPending {
		t.Fatalf("the OS step is %q, want pending", got)
	}
	if progress.Running(progress.UpdatedAt) {
		t.Fatal("a failed validation must not look running")
	}
}

func TestU14CValidationJobEndsTheLastStepAfterTheServerFlagsAreWritten(t *testing.T) {
	ctx, _, _ := e01dDatabase(t)
	server := u14cValidationServer(t, ctx)

	seen := false
	var statuses []string
	exec := u14cExecutor{versionSeen: &seen, afterVersion: func(ctx context.Context) {
		if progress, found, _ := (serverops.ProgressStore{ServerID: server.ID}).Load(ctx); found {
			statuses = append(statuses, progress.Checkpoints[serverops.StepVersion].Status)
		}
	}}
	if err := (ValidateAndInstallServer{Server: server, Exec: exec}).Handle(ctx); err != nil {
		t.Fatalf("Handle: %v", err)
	}

	if len(statuses) == 0 {
		t.Fatal("the job ran no command after the version check, so the order is not observed")
	}
	for _, status := range statuses {
		if status == serverops.CheckpointSuccess {
			t.Fatalf("the last step ended while the job still worked on the server: %v", statuses)
		}
	}
	settings, err := model.Query[models.ServerSetting]().WhereEq("server_id", server.ID).First(ctx)
	if err != nil || !settings.IsUsable || !settings.IsReachable {
		t.Fatalf("the server is not marked as validated: %+v err=%v", settings, err)
	}
}
