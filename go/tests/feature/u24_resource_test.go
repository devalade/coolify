package feature_test

import (
	"strings"
	"testing"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/queuetest"

	"app/internal/imagescan"
	"app/jobs"
	"app/models"
)

const u24Path1 = "/project/u23-project-1/environment/u23-environment-1/application/u24-application-1/vulnerabilities"
const u24Path2 = "/project/u23-project-2/environment/u23-environment-2/application/u24-application-2/vulnerabilities"

var u24Findings = []map[string]any{
	{"id": "CVE-2024-0001", "severity": "high", "package": "openssl", "version": "3.0.1", "type": "deb", "fixedIn": "3.0.2", "fixState": "fixed"},
	{"id": "CVE-2024-0002", "severity": "medium", "package": "zlib", "version": "1.2.0", "type": "deb", "fixState": "not-fixed"},
	{"id": "CVE-2024-0003", "severity": "critical", "package": "libx", "version": "1.0", "type": "deb", "fixedIn": "1.1", "fixState": "fixed", "kev": true},
}

// u24SeedScans turns scanning on for both servers and stores one completed
// scan for each application.
func u24SeedScans(t *testing.T, app u23Fixture) {
	t.Helper()

	u24SeedResources(t, app)
	ctx := app.client.Context()
	now := time.Now().UTC()
	for _, id := range []int64{1, 2} {
		if _, err := db.Table("server_settings").WhereEq("server_id", id).Update(ctx, db.Values{"is_image_scan_enabled": true}); err != nil {
			t.Fatalf("turn scanning on: %v", err)
		}
		if err := db.Table("image_scans").Insert(ctx, db.Values{
			"id": id, "uuid": "u24-scan-" + u23ID(id), "server_id": id, "image_id": "sha256:u24" + u23ID(id),
			"resource_type": models.ApplicationMorphName, "resource_id": id, "image_ref": "registry.example.com/app-" + u23ID(id) + ":1.0",
			"status": "completed", "findings": db.NewJSON(u24Findings), "summary": db.NewJSON(map[string]any{}),
			"scanned_at": now, "created_at": now, "updated_at": now,
		}); err != nil {
			t.Fatalf("seed scan: %v", err)
		}
	}
}

func u24Count(t *testing.T, app u23Fixture, table string) int64 {
	t.Helper()

	count, err := db.Table(table).Count(app.client.Context())
	if err != nil {
		t.Fatalf("count %s: %v", table, err)
	}

	return int64(count)
}

func TestU24SecurityPageReadsTheTeamOnly(t *testing.T) {
	app := u24App(t)
	u24SeedScans(t, app)

	app.client.ActingAs(app.owner).Get(u24Path1).AssertOK().
		AssertInertia("Project/Shared/Resource/Security").
		AssertProp("security.offState", "").
		AssertProp("security.findings.stateCounts.fixed", 2).
		AssertProp("security.findings.stateCounts.no_fix", 1).
		AssertProp("security.findings.findingCount", 3).
		AssertProp("security.settings.scopeType", "application")
	// A member of the team reads the page too.
	app.client.ActingAs(app.member).Get(u24Path1).AssertOK()
	// The other team sees neither page of team 0, nor its own page under the wrong project.
	app.client.ActingAs(app.other).Get(u24Path1).AssertNotFound()
	app.client.ActingAs(app.owner).Get(u24Path2).AssertNotFound()
	app.client.ActingAs(app.other).Get(u24Path2).AssertOK().AssertProp("security.findings.findingCount", 3)

	// With the scan of the server off the page shows the off state and no findings.
	if _, err := db.Table("server_settings").WhereEq("server_id", 1).Update(app.client.Context(), db.Values{"is_image_scan_enabled": false}); err != nil {
		t.Fatal(err)
	}
	app.client.ActingAs(app.owner).Get(u24Path1).AssertOK().AssertProp("security.offState", "server").AssertProp("security.findings", nil)

	// The filters live in the URL.
	if _, err := db.Table("server_settings").WhereEq("server_id", 1).Update(app.client.Context(), db.Values{"is_image_scan_enabled": true}); err != nil {
		t.Fatal(err)
	}
	app.client.ActingAs(app.owner).Get(u24Path1+"?fixState=no_fix&view=cve").AssertOK().
		AssertProp("security.findings.total", 1).AssertProp("security.findings.findings.0.id", "CVE-2024-0002")
	app.client.ActingAs(app.owner).Get(u24Path1+"?severities=critical&view=cve").AssertOK().
		AssertProp("security.findings.findings.0.id", "CVE-2024-0003").AssertProp("security.findings.findings.0.kev", true)
}

func TestU24ScanNowQueuesOnceAMinuteAndStaysInTheTeam(t *testing.T) {
	app := u24App(t)
	u24SeedScans(t, app)
	queued := queuetest.New(app.client)

	app.client.ActingAs(app.other).PostJSON(u24Path1+"/scan", map[string]any{}).AssertNotFound()
	queued.AssertNotPushed(func(queuetest.Job[jobs.ScanResourceImages]) bool { return true })

	owner := app.client.ActingAs(app.owner)
	owner.PostJSON(u24Path1+"/scan", map[string]any{})
	queued.AssertPushed(func(job queuetest.Job[jobs.ScanResourceImages]) bool {
		return job.Job.ResourceID == 1 && job.Job.PullWhenMissing && len(job.Job.ImageRefs) == 1
	})
	// The progress mark of the queued scan blocks a second click, and the rate limit holds it too.
	owner.PostJSON(u24Path1+"/scan", map[string]any{})
	queued.AssertPushedTimes[jobs.ScanResourceImages](1)
	// Without the progress mark only the rate limit holds the next click.
	if err := cache.Forget(app.client.Context(), imagescan.ProgressCacheKey(imagescan.ScanOwner{Type: models.ApplicationMorphName, ID: 1})); err != nil {
		t.Fatal(err)
	}
	owner.PostJSON(u24Path1+"/scan", map[string]any{})
	queued.AssertPushedTimes[jobs.ScanResourceImages](1)

	// The scan of the app is off: nothing is queued.
	if _, err := db.Table("application_settings").WhereEq("application_id", 2).Update(app.client.Context(), db.Values{"is_image_scan_enabled": false}); err != nil {
		t.Fatal(err)
	}
	app.client.ActingAs(app.other).PostJSON(u24Path2+"/scan", map[string]any{})
	queued.AssertPushedTimes[jobs.ScanResourceImages](1)
}

func TestU24IgnoreChecksTheScanResultsAndTheTeam(t *testing.T) {
	app := u24App(t)
	u24SeedScans(t, app)
	owner := app.client.ActingAs(app.owner)
	form := func(values map[string]any) map[string]any {
		base := map[string]any{"target": "CVE-2024-0001", "kind": "vulnerability", "scope": "resource", "expires": "30", "reason": "Not reachable"}
		for key, value := range values {
			base[key] = value
		}

		return base
	}

	app.client.ActingAs(app.other).PostJSON(u24Path1+"/ignore", form(nil)).AssertNotFound()
	if got := u24Count(t, app, "image_scan_ignores"); got != 0 {
		t.Fatalf("another team wrote %d ignores", got)
	}
	owner.PostJSON(u24Path1+"/ignore", form(map[string]any{"target": "CVE-2024-9999"})).AssertUnprocessable()
	owner.PostJSON(u24Path1+"/ignore", form(map[string]any{"reason": "  "})).AssertUnprocessable()
	owner.PostJSON(u24Path1+"/ignore", form(map[string]any{"target": "bad id!"})).AssertUnprocessable()
	owner.PostJSON(u24Path1+"/ignore", form(map[string]any{"expires": "7"})).AssertUnprocessable()
	// A finding that attackers use cannot be ignored for ever.
	owner.PostJSON(u24Path1+"/ignore", form(map[string]any{"target": "CVE-2024-0003", "expires": "never"})).AssertUnprocessable()
	// The finding of the other team's scan is not in the scan results of this resource.
	if got := u24Count(t, app, "image_scan_ignores"); got != 0 {
		t.Fatalf("a refused ignore wrote %d rows", got)
	}

	owner.PostJSON(u24Path1+"/ignore", form(nil))
	owner.PostJSON(u24Path1+"/ignore", form(map[string]any{"target": "zlib", "kind": "package", "expires": "never"}))
	row, err := db.Table("image_scan_ignores").WhereEq("vulnerability_id", "CVE-2024-0001").First[struct {
		TeamID       int64   `db:"team_id"`
		ResourceType *string `db:"resource_type"`
		ResourceID   *int64  `db:"resource_id"`
		CreatedBy    *int64  `db:"created_by"`
	}](app.client.Context())
	if err != nil || row.TeamID != 0 || row.ResourceID == nil || *row.ResourceID != 1 || row.CreatedBy == nil || *row.CreatedBy != app.owner.ID {
		t.Fatalf("ignore row = %+v, %v", row, err)
	}
	if got := u24Count(t, app, "image_scan_ignores"); got != 2 {
		t.Fatalf("ignores = %d", got)
	}
	// The ignored finding leaves the list and the status.
	owner.Get(u24Path1+"?view=cve").AssertOK().AssertProp("security.findings.ignoredCount", 2).AssertProp("security.findings.findingCount", 1)

	// An ignore for the whole team needs team wide write; the member has none here.
	app.client.ActingAs(app.member).PostJSON(u24Path1+"/ignore", form(map[string]any{"scope": "team", "target": "CVE-2024-0003"})).AssertForbidden()
	owner.PostJSON(u24Path1+"/ignore", form(map[string]any{"scope": "team", "target": "CVE-2024-0003"}))
	if got, _ := db.Table("image_scan_ignores").WhereNull("resource_type").Count(app.client.Context()); got != 1 {
		t.Fatalf("team ignores = %d", got)
	}

	// Riley writes on project 1 but not team wide: a resource ignore works, a team ignore does not.
	writer := app.client.ActingAs(u24SeedProjectWriter(t, app))
	writer.PostJSON(u24Path1+"/ignore", form(map[string]any{"scope": "team", "target": "CVE-2024-0002"})).AssertForbidden()
	if got, _ := db.Table("image_scan_ignores").WhereNull("resource_type").Count(app.client.Context()); got != 1 {
		t.Fatalf("team ignores after the refused write = %d", got)
	}
	writer.PostJSON(u24Path1+"/ignore", form(map[string]any{"target": "CVE-2024-0002"}))
	count, err := db.Table("image_scan_ignores").WhereEq("vulnerability_id", "CVE-2024-0002").WhereEq("resource_id", 1).Count(app.client.Context())
	if err != nil || count != 1 {
		t.Fatalf("resource ignores of the project writer = %d, %v", count, err)
	}
	writer.Get(u24Path1).AssertOK().AssertProp("security.canUpdate", true).AssertProp("security.canIgnoreForTeam", false)
	owner.Get(u24Path1).AssertOK().AssertProp("security.canIgnoreForTeam", true)
	writer.PatchJSON("/image-scan/settings/team/0", map[string]any{"field": "gate_mode", "value": "on"}).AssertForbidden()
	teamIgnore, err := db.Table("image_scan_ignores").WhereNull("resource_type").Value[string](app.client.Context(), "uuid")
	if err != nil {
		t.Fatalf("load the team ignore: %v", err)
	}
	writer.DeleteJSON("/image-scan/settings/team/0/ignores/"+teamIgnore, nil).AssertForbidden()
	if got, _ := db.Table("image_scan_ignores").WhereNull("resource_type").Count(app.client.Context()); got != 1 {
		t.Fatalf("a refused removal left %d team ignores", got)
	}
}

func TestU24RebuildNeedsARunningDeploymentAndRefusesCoolifyItself(t *testing.T) {
	app := u24App(t)
	u24SeedScans(t, app)
	queued := queuetest.New(app.client)
	rebuild := u24Path1 + "/rebuild"

	app.client.ActingAs(app.other).PostJSON(rebuild, map[string]any{}).AssertNotFound()
	app.client.ActingAs(app.owner).PostJSON(rebuild, map[string]any{})
	if got := u24Count(t, app, "application_deployment_queues"); got != 0 {
		t.Fatalf("a rebuild without a running deployment queued %d rows", got)
	}

	now := time.Now().UTC()
	if err := db.Table("application_deployment_queues").Insert(app.client.Context(), db.Values{
		"application_id": "1", "deployment_uuid": "u24-deployment-1", "status": "finished", "commit": "0123456789abcdef0123456789abcdef01234567",
		"pull_request_id": 0, "server_id": 1, "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed deployment: %v", err)
	}
	app.client.ActingAs(app.other).PostJSON(rebuild, map[string]any{}).AssertNotFound()
	app.client.ActingAs(app.owner).PostJSON(rebuild, map[string]any{})
	forced, err := db.Table("application_deployment_queues").WhereEq("force_rebuild", true).WhereEq("commit", "0123456789abcdef0123456789abcdef01234567").Count(app.client.Context())
	if err != nil || forced != 1 {
		t.Fatalf("forced rebuilds = %d, %v", forced, err)
	}
	queued.AssertPushed(func(job queuetest.Job[jobs.ApplicationDeployment]) bool { return job.Job.DeploymentQueueID != 0 })

	// The application of Coolify itself has id 0.
	if err := db.Table("applications").Insert(app.client.Context(), db.Values{
		"id": 0, "uuid": "u24-application-0", "name": "Coolify", "git_repository": "https://example.com/coolify.git", "git_branch": "main",
		"build_pack": "dockerfile", "environment_id": 1, "destination_type": models.StandaloneDockerMorphName, "destination_id": 1,
	}); err != nil {
		t.Fatalf("seed application 0: %v", err)
	}
	if err := db.Table("application_settings").Insert(app.client.Context(), db.Values{"id": 3, "application_id": 0}); err != nil {
		t.Fatalf("seed settings 0: %v", err)
	}
	app.client.ActingAs(app.owner).PostJSON("/project/u23-project-1/environment/u23-environment-1/application/u24-application-0/vulnerabilities/rebuild", map[string]any{}).AssertForbidden()
}

func TestU24UpdateOfAnImageThatIsNotOfferedChangesNothing(t *testing.T) {
	app := u24App(t)
	u24SeedScans(t, app)
	queued := queuetest.New(app.client)

	app.client.ActingAs(app.other).PostJSON(u24Path1+"/update", map[string]any{"ref": "registry.example.com/app-1:2.0"}).AssertNotFound()
	app.client.ActingAs(app.other).PostJSON(u24Path1+"/update-images", map[string]any{"key": "x"}).AssertNotFound()
	app.client.ActingAs(app.owner).PostJSON(u24Path1+"/update", map[string]any{"ref": "registry.example.com/app-1:2.0"})
	queued.AssertNotPushed(func(queuetest.Job[jobs.ApplicationDeployment]) bool { return true })
	// A service-only call on an application is a 404.
	app.client.ActingAs(app.owner).PostJSON(u24Path1+"/update-images", map[string]any{"key": "x"}).AssertNotFound()
}

func TestU24ExportsAndSBOMStayInTheTeam(t *testing.T) {
	app := u24App(t)
	u24SeedScans(t, app)
	now := time.Now().UTC()
	ctx := app.client.Context()
	if err := db.Table("image_sboms").Insert(ctx, db.Values{
		"id": 1, "server_id": 1, "image_id": "sha256:u241", "platform": "linux/amd64", "last_used_at": now,
		"packages": db.NewJSON([]map[string]any{{"name": "openssl", "version": "3.0.1", "type": "deb", "licenses": []string{"Apache-2.0"}, "purl": "pkg:deb/openssl@3.0.1"}}),
	}); err != nil {
		t.Fatalf("seed sbom: %v", err)
	}
	if _, err := db.Table("image_scans").WhereEq("id", 1).Update(ctx, db.Values{"image_sbom_id": 1}); err != nil {
		t.Fatal(err)
	}
	owner := app.client.ActingAs(app.owner)
	other := app.client.ActingAs(app.other)

	markdown := owner.Get(u24Path1 + "/export/markdown").AssertOK()
	if !strings.Contains(markdown.Body, "CVE-2024-0001") || strings.Contains(markdown.Body, "CVE-2024-0002") {
		t.Fatalf("markdown = %q", markdown.Body)
	}
	if body := owner.Get(u24Path1 + "/export/ids").AssertOK().Body; !strings.Contains(body, "CVE-2024-0003") {
		t.Fatalf("ids = %q", body)
	}
	if body := owner.Get(u24Path1 + "/export/csv?fixState=no_fix").AssertOK().Body; !strings.Contains(body, "zlib") {
		t.Fatalf("csv = %q", body)
	}
	owner.Get(u24Path1 + "/export/json").AssertOK()
	owner.Get(u24Path1 + "/export/xml").AssertNotFound()
	other.Get(u24Path1 + "/export/csv").AssertNotFound()
	other.Get(u24Path1 + "/export/markdown").AssertNotFound()

	owner.Get(u24Path1 + "/sbom/u24-scan-1/cyclonedx").AssertOK().AssertSee("CycloneDX")
	owner.Get(u24Path1 + "/sbom/u24-scan-1/spdx").AssertOK().AssertSee("SPDX")
	owner.Get(u24Path1 + "/sbom/u24-scan-1/other").AssertNotFound()
	owner.Get(u24Path1 + "/sbom/u24-scan-2/cyclonedx").AssertNotFound()
	other.Get(u24Path1 + "/sbom/u24-scan-1/cyclonedx").AssertNotFound()
	// The package list is part of the page.
	owner.Get(u24Path1).AssertOK().AssertProp("security.packages.total", 1).AssertProp("security.packages.items.0.name", "openssl")
}

func TestU24FleetPageListsTheTeamOnly(t *testing.T) {
	app := u24App(t)
	u24SeedScans(t, app)

	app.client.ActingAs(app.owner).Get("/vulnerabilities").AssertOK().AssertInertia("ImageScan/Fleet").
		AssertProp("rows.0.name", "App 1").AssertProp("pagination.total", 1)
	app.client.ActingAs(app.other).Get("/vulnerabilities").AssertOK().
		AssertProp("rows.0.name", "App 2").AssertProp("pagination.total", 1)
	if body := app.client.ActingAs(app.owner).Get("/vulnerabilities/export/csv").AssertOK().Body; strings.Contains(body, "App 2") {
		t.Fatalf("the export of team 0 lists a resource of team 1: %q", body)
	}
	app.client.ActingAs(app.owner).Get("/vulnerabilities/export/xml").AssertNotFound()
	// A search finds the resource of the team by finding ID.
	app.client.ActingAs(app.owner).Get("/vulnerabilities?search=CVE-2024-0001").AssertOK().
		AssertProp("searching", true).AssertProp("rows.0.match.id", "CVE-2024-0001")
}

const u24DatabasePath = "/project/u23-project-1/environment/u23-environment-1/database/u24-database-1/vulnerabilities"

// u24SeedDatabase stores a PostgreSQL database of team 0 with a scan that has a
// better image to offer.
func u24SeedDatabase(t *testing.T, app u23Fixture) {
	t.Helper()

	u24SeedScans(t, app)
	ctx := app.client.Context()
	now := time.Now().UTC()
	if err := db.Table("standalone_postgresqls").Insert(ctx, db.Values{
		"id": 1, "uuid": "u24-database-1", "name": "Database 1", "environment_id": 1,
		"destination_id": 1, "destination_type": models.StandaloneDockerMorphName,
		"image": "postgres:16.1-alpine", "status": "running:healthy",
		"postgres_user": "postgres", "postgres_password": crypt.NewEncrypted("secret"), "postgres_db": "postgres",
		"created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed database: %v", err)
	}
	if err := db.Table("image_scans").Insert(ctx, db.Values{
		"id": 10, "uuid": "u24-scan-db", "server_id": 1, "image_id": "sha256:u24db",
		"resource_type": models.StandalonePostgresqlMorphName, "resource_id": 1, "image_ref": "postgres:16.1-alpine",
		"status": "completed", "findings": db.NewJSON(u24Findings), "summary": db.NewJSON(map[string]any{}),
		"candidates": db.NewJSON(map[string]any{"status": "ok", "checked_at": now.Format(time.RFC3339), "entries": []map[string]any{
			{"ref": "postgres:16.4-alpine", "kind": "line", "better": true, "digest": "sha256:" + strings.Repeat("c", 64),
				"fixed_ids": []string{"CVE-2024-0001", "CVE-2024-0003"}, "fixes": []string{"CVE-2024-0001", "CVE-2024-0003"}},
		}}),
		"scanned_at": now, "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed database scan: %v", err)
	}
}

func TestU24DatabaseImageUpdateRestartsTheDatabaseOfTheTeamOnly(t *testing.T) {
	app := u24App(t)
	u24SeedDatabase(t, app)
	queued := queuetest.New(app.client)

	app.client.ActingAs(app.owner).Get(u24DatabasePath).AssertOK().AssertInertia("Project/Shared/Resource/Security").
		AssertProp("security.isApplication", false).AssertProp("security.card.rows.0.primary.button.label", "Update to 16.4-alpine")
	app.client.ActingAs(app.other).Get(u24DatabasePath).AssertNotFound()
	// A member of the team reads the page too.
	app.client.ActingAs(app.member).Get(u24DatabasePath).AssertOK()

	app.client.ActingAs(app.other).PostJSON(u24DatabasePath+"/update", map[string]any{"ref": "postgres:16.4-alpine"}).AssertNotFound()
	queued.AssertNotPushed(func(queuetest.Job[jobs.DatabaseLifecycle]) bool { return true })

	app.client.ActingAs(app.owner).PostJSON(u24DatabasePath+"/update", map[string]any{"ref": "postgres:16.4-alpine"})
	queued.AssertPushed(func(job queuetest.Job[jobs.DatabaseLifecycle]) bool {
		return job.Job.ID == 1 && job.Job.Action == "restart"
	})
	image, err := db.Table("standalone_postgresqls").WhereEq("id", 1).Value[string](app.client.Context(), "image")
	if err != nil || image != "postgres:16.4-alpine" {
		t.Fatalf("image = %q, %v", image, err)
	}
}
