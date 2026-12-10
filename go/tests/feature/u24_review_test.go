package feature_test

import (
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/queuetest"

	"app/jobs"
	"app/models"
)

const u24Commit = "0123456789abcdef0123456789abcdef01234567"

// u24SeedProjectWriter adds Riley to team 0 with write on project 1 only: no
// team wide write.
func u24SeedProjectWriter(t *testing.T, app u23Fixture) *models.User {
	t.Helper()

	ctx := app.client.Context()
	now := time.Now().UTC()
	if err := db.Table("users").Insert(ctx, db.Values{
		"id": 4, "name": "Riley Builder", "email": "riley@example.com", "password": "unused", "current_team_id": 0,
		"email_verified_at": now, "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := db.Table("team_user").Insert(ctx, db.Values{
		"team_id": 0, "user_id": 4, "role": "member", "access": `[{"scope":"project","uuid":"u23-project-1","levels":["write"]}]`,
		"created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed membership: %v", err)
	}

	return u24User(t, app.client, "riley@example.com")
}

// u24SeedDeployment stores a finished deployment of application 1.
func u24SeedDeployment(t *testing.T, app u23Fixture, values db.Values) {
	t.Helper()

	now := time.Now().UTC()
	row := db.Values{
		"application_id": "1", "deployment_uuid": "u24-deployment-1", "status": "finished", "commit": u24Commit,
		"pull_request_id": 0, "server_id": 1, "destination_id": "1", "created_at": now, "updated_at": now,
	}
	for key, value := range values {
		row[key] = value
	}
	if err := db.Table("application_deployment_queues").Insert(app.client.Context(), row); err != nil {
		t.Fatalf("seed deployment: %v", err)
	}
}

// u24SeedAdditionalServer gives application 1 a second server (3) of team 0
// with its own destination (3).
func u24SeedAdditionalServer(t *testing.T, app u23Fixture) {
	t.Helper()

	ctx := app.client.Context()
	now := time.Now().UTC()
	insert := func(table string, values db.Values) {
		t.Helper()
		if err := db.Table(table).Insert(ctx, values); err != nil {
			t.Fatalf("seed %s: %v", table, err)
		}
	}
	insert("servers", db.Values{"id": 3, "uuid": "u24-server-3", "name": "server-3", "ip": "10.0.0.3", "team_id": 0, "private_key_id": 1})
	insert("server_settings", db.Values{"id": 3, "server_id": 3, "is_reachable": true, "is_usable": true})
	insert("standalone_dockers", db.Values{"id": 3, "uuid": "u24-docker-3", "name": "docker-3", "network": "net-3", "server_id": 3})
	insert("additional_destinations", db.Values{
		"id": 1, "application_id": 1, "server_id": 3, "standalone_docker_id": 3, "status": "running", "created_at": now, "updated_at": now,
	})
}

func TestU24RebuildQueuesOnTheServerOfTheRunningDeployment(t *testing.T) {
	app := u24App(t)
	u24SeedScans(t, app)
	u24SeedAdditionalServer(t, app)
	u24SeedDeployment(t, app, db.Values{"server_id": 3, "destination_id": "3", "only_this_server": true})
	queued := queuetest.New(app.client)

	app.client.ActingAs(app.owner).PostJSON(u24Path1+"/rebuild", map[string]any{})
	row, err := db.Table("application_deployment_queues").WhereEq("force_rebuild", true).First[struct {
		ServerID       int64   `db:"server_id"`
		ServerName     string  `db:"server_name"`
		DestinationID  *string `db:"destination_id"`
		OnlyThisServer bool    `db:"only_this_server"`
		Commit         string  `db:"commit"`
	}](app.client.Context())
	if err != nil {
		t.Fatalf("no rebuild was queued: %v", err)
	}
	if row.ServerID != 3 || row.ServerName != "server-3" || row.DestinationID == nil || *row.DestinationID != "3" || !row.OnlyThisServer || row.Commit != u24Commit {
		t.Fatalf("rebuild row = %+v", row)
	}
	queued.AssertPushedTimes[jobs.ApplicationDeployment](1)
}

func TestU24RebuildIsRefusedWhenTheServerLeftTheApp(t *testing.T) {
	app := u24App(t)
	u24SeedScans(t, app)
	u24SeedAdditionalServer(t, app)
	u24SeedDeployment(t, app, db.Values{"server_id": 3, "destination_id": "3"})
	queued := queuetest.New(app.client)
	if _, err := db.Table("additional_destinations").WhereEq("id", 1).Delete(app.client.Context()); err != nil {
		t.Fatalf("remove the server from the app: %v", err)
	}

	app.client.ActingAs(app.owner).PostJSON(u24Path1+"/rebuild", map[string]any{})
	if got := u24Count(t, app, "application_deployment_queues"); got != 1 {
		t.Fatalf("a refused rebuild left %d deployment rows", got)
	}
	queued.AssertNotPushed(func(queuetest.Job[jobs.ApplicationDeployment]) bool { return true })
}

func TestU24ActionsNeedTheRightsOfTheResource(t *testing.T) {
	app := u24App(t)
	u24SeedScans(t, app)
	u24SeedDeployment(t, app, nil)
	now := time.Now().UTC()
	ctx := app.client.Context()
	if err := db.Table("services").Insert(ctx, db.Values{
		"id": 1, "uuid": "u24-service-1", "name": "Service 1", "environment_id": 1, "server_id": 1,
		"destination_id": 1, "destination_type": models.StandaloneDockerMorphName,
		"docker_compose_raw": "services:\n  web:\n    image: nginx:alpine\n",
	}); err != nil {
		t.Fatalf("seed service: %v", err)
	}
	if err := db.Table("service_applications").Insert(ctx, db.Values{
		"id": 1, "uuid": "u24-service-web", "name": "web", "service_id": 1, "status": "running:healthy", "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed service application: %v", err)
	}
	service := "/project/u23-project-1/environment/u23-environment-1/service/u24-service-1/vulnerabilities"
	queued := queuetest.New(app.client)

	// Alex reads the team and has no write or deploy right.
	reader := app.client.ActingAs(app.member)
	reader.PostJSON(u24Path1+"/scan", map[string]any{}).AssertForbidden()
	reader.PostJSON(u24Path1+"/update", map[string]any{"ref": "registry.example.com/app-1:2.0"}).AssertForbidden()
	reader.PostJSON(service+"/update-images", map[string]any{"key": "x"}).AssertForbidden()
	reader.PostJSON(u24Path1+"/rebuild", map[string]any{}).AssertForbidden()
	reader.PostJSON(u24Path1+"/override/remove", map[string]any{"service": "web"}).AssertForbidden()
	reader.PostJSON(u24Path1+"/ignore", map[string]any{
		"target": "CVE-2024-0001", "kind": "vulnerability", "scope": "resource", "expires": "30", "reason": "Not reachable",
	}).AssertForbidden()

	if got := u24Count(t, app, "image_scan_ignores"); got != 0 {
		t.Fatalf("a refused ignore wrote %d rows", got)
	}
	if got := u24Count(t, app, "application_deployment_queues"); got != 1 {
		t.Fatalf("a refused rebuild wrote %d deployment rows", got)
	}
	queued.AssertNotPushed(func(queuetest.Job[jobs.ScanResourceImages]) bool { return true })
	queued.AssertNotPushed(func(queuetest.Job[jobs.ApplicationDeployment]) bool { return true })
}

func TestU24ProjectReaderMayNotRebuild(t *testing.T) {
	app := u24App(t)
	u24SeedScans(t, app)
	u24SeedDeployment(t, app, nil)
	now := time.Now().UTC()
	// Sam holds read only on the project, which is no deploy right.
	if err := db.Table("users").Insert(app.client.Context(), db.Values{
		"id": 5, "name": "Sam Viewer", "email": "sam@example.com", "password": "unused", "current_team_id": 0,
		"email_verified_at": now, "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Table("team_user").Insert(app.client.Context(), db.Values{
		"team_id": 0, "user_id": 5, "role": "member", "access": `[{"scope":"project","uuid":"u23-project-1","levels":["read"]}]`,
		"created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatal(err)
	}
	queued := queuetest.New(app.client)

	app.client.ActingAs(u24User(t, app.client, "sam@example.com")).PostJSON(u24Path1+"/rebuild", map[string]any{}).AssertForbidden()
	queued.AssertNotPushed(func(queuetest.Job[jobs.ApplicationDeployment]) bool { return true })
}

func TestU24RegistryNoteLinksToTheRegistriesPageOfTheServer(t *testing.T) {
	app := u24App(t)
	u24SeedScans(t, app)
	if _, err := db.Table("image_scans").WhereEq("id", 1).Update(app.client.Context(), db.Values{
		"candidates": db.NewJSON(map[string]any{"status": "auth_required", "checked_at": time.Now().UTC().Format(time.RFC3339), "entries": []any{}}),
	}); err != nil {
		t.Fatal(err)
	}

	app.client.ActingAs(app.owner).Get(u24Path1).AssertOK().
		AssertProp("security.card.rows.0.versionNotes.0.link", "/server/u23-server-1/registries")
	// A member who may not change the server gets the note without the link.
	app.client.ActingAs(app.member).Get(u24Path1).AssertOK().
		AssertProp("security.card.rows.0.versionNotes.0.link", nil)
}
