package feature_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/queuetest"

	"app/handlers/servers"
	"app/internal/imagescan"
	"app/jobs"
	"app/models"
)

type u24Remote struct{ batches [][]string }

func (r *u24Remote) Run(_ context.Context, _ *models.Server, commands []string, _ time.Duration) (string, error) {
	r.batches = append(r.batches, commands)

	return "", nil
}

func u24Enabled(t *testing.T, app u23Fixture, serverID int64) bool {
	t.Helper()

	enabled, err := db.Table("server_settings").WhereEq("server_id", serverID).Value[bool](app.client.Context(), "is_image_scan_enabled")
	if err != nil {
		t.Fatalf("read the scan setting of server %d: %v", serverID, err)
	}

	return enabled
}

func TestU24ServerSectionIsAdminOnlyAndStaysInTheTeam(t *testing.T) {
	app := u24App(t)
	u24SeedWorld(t, app)
	base := "/server/u23-server-1/security/vulnerabilities"

	app.client.ActingAs(app.owner).Get(base).AssertOK().AssertInertia("Server/HostVulnerabilities").
		AssertProp("imageScanning.enabled", false).AssertProp("imageScanning.canUpdate", true).
		AssertProp("imageScanning.settings.scopeType", "server")
	app.client.ActingAs(app.member).Get(base).AssertForbidden()
	// A user of another team cannot read the server of team 0.
	app.client.ActingAs(app.other).Get(base).AssertNotFound()
	app.client.ActingAs(app.other).Get("/server/u23-server-1/security/vulnerabilities/export?format=csv").AssertNotFound()
	// The owner of team 0 cannot read the server of team 1.
	app.client.ActingAs(app.owner).Get("/server/u23-server-2/security/vulnerabilities").AssertNotFound()
}

func TestU24EnablingAndDisablingScanningQueuesThePreparation(t *testing.T) {
	app := u24App(t)
	u24SeedWorld(t, app)
	queued := queuetest.New(app.client)
	base := "/server/u23-server-1/security/vulnerabilities/image-scanning"

	for _, actor := range []*models.User{app.member, app.other} {
		client := app.client.ActingAs(actor)
		client.From(base).Post(base+"/enable", nil)
		client.From(base).Post(base+"/prepare", nil)
		client.From(base).Post(base+"/delete-data", nil)
		client.PatchJSON(base+"/limits", map[string]any{"field": "syftTimeout", "value": "600"})
	}
	if u24Enabled(t, app, 1) || u24Enabled(t, app, 2) {
		t.Fatal("a user without access changed a scan setting")
	}
	app.client.ActingAs(app.member).Post(base+"/enable", nil).AssertForbidden()
	app.client.ActingAs(app.other).Post(base+"/enable", nil).AssertNotFound()
	app.client.ActingAs(app.other).Post(base+"/disable", nil).AssertNotFound()
	app.client.ActingAs(app.other).Post(base+"/prepare", nil).AssertNotFound()
	app.client.ActingAs(app.other).Post(base+"/delete-data", nil).AssertNotFound()
	app.client.ActingAs(app.other).PatchJSON(base+"/limits", map[string]any{"field": "syftTimeout", "value": "600"}).AssertNotFound()
	queued.AssertNotPushed(func(queuetest.Job[jobs.PrepareImageScanner]) bool { return true })

	owner := app.client.ActingAs(app.owner)
	owner.Post(base+"/prepare", nil)
	if u24Enabled(t, app, 1) {
		t.Fatal("prepare turned scanning on")
	}
	owner.Post(base+"/enable", nil)
	if !u24Enabled(t, app, 1) {
		t.Fatal("the owner could not turn scanning on")
	}
	queued.AssertPushed(func(job queuetest.Job[jobs.PrepareImageScanner]) bool { return job.Job.ServerID == 1 })
	owner.Get("/server/u23-server-1/security/vulnerabilities").AssertOK().
		AssertProp("imageScanning.enabled", true).AssertProp("imageScanning.prepareState", "pulling")
	owner.Post(base+"/disable", nil)
	if u24Enabled(t, app, 1) {
		t.Fatal("the owner could not turn scanning off")
	}
	if u24Enabled(t, app, 2) {
		t.Fatal("another team's server changed")
	}
}

func TestU24LocalhostServerWithIDZeroTakesTheScanSettings(t *testing.T) {
	app := u24App(t)
	u24SeedWorld(t, app)
	queuetest.New(app.client)
	ctx := app.client.Context()
	if err := db.Table("servers").Insert(ctx, db.Values{"id": 0, "uuid": "u24-localhost", "name": "localhost", "ip": "host.docker.internal", "team_id": 0, "private_key_id": 1}); err != nil {
		t.Fatalf("seed localhost: %v", err)
	}
	if err := db.Table("server_settings").Insert(ctx, db.Values{"id": 0, "server_id": 0, "is_reachable": true, "is_usable": true}); err != nil {
		t.Fatalf("seed localhost settings: %v", err)
	}
	base := "/server/u24-localhost/security/vulnerabilities/image-scanning"
	owner := app.client.ActingAs(app.owner)

	owner.Post(base+"/enable", nil)
	if !u24Enabled(t, app, 0) {
		t.Fatal("scanning stayed off for the server with id 0")
	}
	owner.PatchJSON(base+"/limits", map[string]any{"field": "syftTimeout", "value": "1200"})
	got, err := db.Table("server_settings").WhereEq("server_id", 0).Value[int32](ctx, "image_scan_syft_timeout")
	if err != nil || got != 1200 {
		t.Fatalf("limit of the server with id 0 = %d, %v", got, err)
	}
	owner.PatchJSON(base+"/limits", map[string]any{"field": "syftTimeout", "value": "7"}).AssertUnprocessable()
	owner.PatchJSON(base+"/limits", map[string]any{"field": "nothing", "value": "7"}).AssertNotFound()
	owner.PatchJSON("/image-scan/settings/server/u24-localhost", map[string]any{"field": "gate_mode", "value": "strict"})
	count, _ := db.Table("image_scan_policies").WhereEq("scope_type", models.ServerMorphName).WhereEq("scope_id", 0).Count(ctx)
	if count != 1 {
		t.Fatalf("rule rows of the server with id 0 = %d", count)
	}
	// Another team cannot write the rules of the server.
	app.client.ActingAs(app.other).PatchJSON("/image-scan/settings/server/u24-localhost", map[string]any{"field": "gate_mode", "value": "off"}).AssertNotFound()
}

func TestU24DeleteScannerDataRunsOnTheServerOfTheTeamOnly(t *testing.T) {
	app := u24App(t)
	u24SeedWorld(t, app)
	remote := &u24Remote{}
	servers.U24ScanRemote = remote
	t.Cleanup(func() { servers.U24ScanRemote = nil })
	base := "/server/u23-server-1/security/vulnerabilities/image-scanning"

	app.client.ActingAs(app.other).Post(base+"/delete-data", nil).AssertNotFound()
	app.client.ActingAs(app.member).Post(base+"/delete-data", nil).AssertForbidden()
	if len(remote.batches) != 0 {
		t.Fatalf("a refused request ran %d command batches", len(remote.batches))
	}
	app.client.ActingAs(app.owner).Post(base+"/delete-data", nil)
	if len(remote.batches) != 1 || !strings.Contains(strings.Join(remote.batches[0], "\n"), "docker volume rm") {
		t.Fatalf("batches = %v", remote.batches)
	}
	server := &models.Server{ID: 1}
	if disk := imagescan.E21cScannerDiskUsedBytes(app.client.Context(), server); disk == nil || *disk != 0 {
		t.Fatalf("disk used = %v", disk)
	}
}
