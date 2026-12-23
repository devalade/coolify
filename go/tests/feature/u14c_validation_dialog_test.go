package feature_test

import (
	"net/url"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/internal/serverops"
	"app/models"
)

// U-14c: the server page opens the "Validate and configure" dialog from its own
// props. The checkpoints come from the progress that the queued job stores.

func TestU14CServerPageCarriesTheValidationChecklist(t *testing.T) {
	fixture := u15bSetup(t)
	page := "/server/" + fixture.server.UUID

	fixture.client.ActingAs(fixture.owner).
		Get(page).
		AssertOK().
		AssertInertia("Server/Show").
		AssertProp("validation.running", false).
		AssertProp("validation.complete", false).
		AssertProp("validation.checkpoints.0.title", "Server is reachable").
		AssertProp("validation.checkpoints.0.status", "pending").
		AssertProp("validation.checkpoints.5.title", "Minimum Docker version")

	progress := serverops.ProgressStore{ServerID: fixture.server.ID}
	if _, err := progress.Start(fixture.client.Context()); err != nil {
		t.Fatalf("start the progress: %v", err)
	}
	if err := progress.Set(fixture.client.Context(), serverops.StepReachable, serverops.CheckpointSuccess); err != nil {
		t.Fatalf("set a step: %v", err)
	}
	if err := progress.Set(fixture.client.Context(), serverops.StepOS, serverops.CheckpointRunning); err != nil {
		t.Fatalf("set a step: %v", err)
	}
	fixture.client.ActingAs(fixture.owner).
		Get(page).
		AssertProp("validation.running", true).
		AssertProp("validation.checkpoints.0.status", "success").
		AssertProp("validation.checkpoints.1.status", "running")

	if err := progress.Set(fixture.client.Context(), serverops.StepPrerequisites, serverops.CheckpointError); err != nil {
		t.Fatalf("set a step: %v", err)
	}
	if err := models.F14Update(fixture.client.Context(), &fixture.server, db.Values{"validation_logs": "Server is not reachable.<br>ssh: connect refused"}); err != nil {
		t.Fatalf("store the log: %v", err)
	}
	fixture.client.ActingAs(fixture.owner).
		Get(page).
		AssertProp("validation.running", false).
		AssertProp("validation.checkpoints.2.status", "error").
		AssertProp("validation.message", "Server is not reachable. ssh: connect refused")
}

func TestU14CStartingAValidationClearsTheOldLogAndStartsTheList(t *testing.T) {
	fixture := u15bSetup(t)
	ctx := fixture.client.Context()
	if err := models.F14Update(ctx, &fixture.server, db.Values{"validation_logs": "Old failure"}); err != nil {
		t.Fatalf("store the log: %v", err)
	}
	page := "/server/" + fixture.server.UUID

	fixture.client.ActingAs(fixture.member).From(page).Post(page+"/validate", url.Values{}).AssertForbidden()
	if _, found, _ := (serverops.ProgressStore{ServerID: fixture.server.ID}).Load(ctx); found {
		t.Fatal("a member started a validation")
	}

	fixture.client.ActingAs(fixture.owner).From(page).Post(page+"/validate", url.Values{}).AssertRedirect(page)

	stored, err := model.Query[models.Server]().WhereEq("id", fixture.server.ID).First(ctx)
	if err != nil {
		t.Fatalf("reload the server: %v", err)
	}
	if stored.ValidationLogs != nil {
		t.Fatalf("the old log stays: %q", *stored.ValidationLogs)
	}
	fixture.client.ActingAs(fixture.owner).
		Get(page).
		AssertProp("validation.running", true).
		AssertProp("validation.checkpoints.0.status", "running").
		AssertProp("validation.checkpoints.1.status", "pending")
}

func TestU14CADeletedServerDoesNotBlockItsSSHEndpoint(t *testing.T) {
	fixture := u15bSetup(t)
	ctx := fixture.client.Context()
	address, port := fixture.server.IP, fixture.server.Port

	inUse, err := models.SSHEndpointInUse(ctx, &address, &port, nil)
	if err != nil || !inUse {
		t.Fatalf("a live server must hold its endpoint: inUse=%v err=%v", inUse, err)
	}

	if err := models.F14Update(ctx, &fixture.server, db.Values{"deleted_at": time.Now()}); err != nil {
		t.Fatalf("delete the server: %v", err)
	}
	inUse, err = models.SSHEndpointInUse(ctx, &address, &port, nil)
	if err != nil || inUse {
		t.Fatalf("a deleted server must free its endpoint: inUse=%v err=%v", inUse, err)
	}
}
