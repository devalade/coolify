package feature_test

import (
	"testing"
	"time"

	"go.laravel.com/db"

	"app/models"
)

func u24SeedResources(t *testing.T, app u23Fixture) {
	t.Helper()

	u24SeedWorld(t, app)
	ctx := app.client.Context()
	insert := func(table string, values db.Values) {
		t.Helper()
		if err := db.Table(table).Insert(ctx, values); err != nil {
			t.Fatalf("seed %s: %v", table, err)
		}
	}
	for _, id := range []int64{1, 2} {
		insert("standalone_dockers", db.Values{"id": id, "uuid": "u24-docker-" + u23ID(id), "name": "docker-" + u23ID(id), "network": "net-" + u23ID(id), "server_id": id})
		insert("applications", db.Values{
			"id": id, "uuid": "u24-application-" + u23ID(id), "name": "App " + u23ID(id), "git_repository": "https://example.com/app.git",
			"git_branch": "main", "build_pack": "dockerfile", "environment_id": id,
			"destination_type": models.StandaloneDockerMorphName, "destination_id": id,
		})
		insert("application_settings", db.Values{"id": id, "application_id": id})
	}
}

func TestU24InstancePageIsForInstanceAdminsOnly(t *testing.T) {
	app := u24App(t)
	u24SeedResources(t, app)

	app.client.ActingAs(app.owner).Get("/settings/image-scanning").AssertOK().
		AssertInertia("Settings/ImageScanning").AssertProp("settings.scopeType", "instance")
	app.client.ActingAs(app.member).Get("/settings/image-scanning").AssertRedirectToRoute("dashboard")

	member := app.client.ActingAs(app.member)
	member.PatchJSON("/image-scan/settings/instance/instance", map[string]any{"field": "gate_mode", "value": "strict"}).AssertForbidden()
	other := app.client.ActingAs(app.other)
	other.PatchJSON("/image-scan/settings/instance/instance", map[string]any{"field": "gate_mode", "value": "strict"}).AssertForbidden()

	app.client.ActingAs(app.owner).PatchJSON("/image-scan/settings/instance/instance", map[string]any{"field": "gate_mode", "value": "strict"})
	count, err := db.Table("image_scan_policies").WhereNull("scope_type").WhereEq("gate_mode", "strict").Count(app.client.Context())
	if err != nil || count != 1 {
		t.Fatalf("instance rule = %d, %v", count, err)
	}
	app.client.ActingAs(app.owner).PatchJSON("/image-scan/settings/instance/instance", map[string]any{"field": "gate_mode", "value": ""}).AssertUnprocessable()
}

func TestU24TeamRulesNeedTeamWriteAndStayInTheTeam(t *testing.T) {
	app := u24App(t)
	u24SeedResources(t, app)
	path := "/image-scan/settings/team/0"

	app.client.ActingAs(app.member).Get("/team/image-scanning").AssertOK().AssertInertia("Team/ImageScanning").AssertProp("settings.canEdit", false)
	app.client.ActingAs(app.member).PatchJSON(path, map[string]any{"field": "gate_mode", "value": "on"}).AssertForbidden()
	// Another team's owner can neither read nor write team 0.
	app.client.ActingAs(app.other).PatchJSON(path, map[string]any{"field": "gate_mode", "value": "on"}).AssertNotFound()
	app.client.ActingAs(app.other).PatchJSON(path, map[string]any{"field": "scan_new_servers", "value": "1"}).AssertNotFound()

	owner := app.client.ActingAs(app.owner)
	owner.PatchJSON(path, map[string]any{"field": "gate_mode", "value": "on"})
	owner.PatchJSON(path, map[string]any{"field": "count_medium", "value": "1"})
	owner.PatchJSON(path, map[string]any{"field": "scan_new_servers", "value": "1"})
	owner.Get("/team/image-scanning").AssertOK().
		AssertProp("settings.gateMode", "on").AssertProp("settings.countMedium", "1").AssertProp("settings.scanNewServers", true)
	// The root team row has id 0: the write must reach it.
	enabled, err := db.Table("teams").WhereEq("id", 0).Value[bool](app.client.Context(), "scan_images_on_new_servers")
	if err != nil || !enabled {
		t.Fatalf("team 0 flag = %v, %v", enabled, err)
	}
	// Team 1 is unchanged.
	other, err := db.Table("teams").WhereEq("id", 1).Value[bool](app.client.Context(), "scan_images_on_new_servers")
	if err != nil || other {
		t.Fatalf("team 1 flag = %v, %v", other, err)
	}
	owner.PatchJSON(path, map[string]any{"field": "gate_mode", "value": "bogus"}).AssertUnprocessable()
	owner.PatchJSON(path, map[string]any{"field": "nope", "value": "x"}).AssertNotFound()
}

func TestU24ApplicationRulesAndIgnores(t *testing.T) {
	app := u24App(t)
	u24SeedResources(t, app)
	now := time.Now().UTC()
	insert := func(values db.Values) {
		t.Helper()
		values["created_at"], values["updated_at"] = now, now
		if err := db.Table("image_scan_ignores").Insert(app.client.Context(), values); err != nil {
			t.Fatalf("seed ignore: %v", err)
		}
	}
	insert(db.Values{"uuid": "ign-own", "team_id": 0, "resource_type": models.ApplicationMorphName, "resource_id": 1, "vulnerability_id": "CVE-2024-0001", "reason": "Not reachable"})
	insert(db.Values{"uuid": "ign-team", "team_id": 0, "vulnerability_id": "CVE-2024-0002", "reason": "Team wide"})
	insert(db.Values{"uuid": "ign-foreign", "team_id": 1, "resource_type": models.ApplicationMorphName, "resource_id": 2, "vulnerability_id": "CVE-2024-0003", "reason": "Other team"})

	path := "/image-scan/settings/application/u24-application-1"
	owner := app.client.ActingAs(app.owner)
	// With the scan off the gate change is refused.
	owner.PatchJSON(path, map[string]any{"field": "app_scan_enabled", "value": "0"})
	owner.PatchJSON(path, map[string]any{"field": "gate_mode", "value": "on"})
	if got, _ := db.Table("image_scan_policies").Count(app.client.Context()); got != 0 {
		t.Fatalf("a refused gate change wrote %d rows", got)
	}
	owner.PatchJSON(path, map[string]any{"field": "app_scan_enabled", "value": "1"})
	owner.PatchJSON(path, map[string]any{"field": "gate_mode", "value": "strict"})
	if got, _ := db.Table("image_scan_policies").WhereEq("gate_mode", "strict").WhereEq("scope_type", models.ApplicationMorphName).WhereEq("scope_id", 1).Count(app.client.Context()); got != 1 {
		t.Fatalf("application rule rows = %d", got)
	}

	// Another team's user sees 404 for read and write on this application.
	other := app.client.ActingAs(app.other)
	other.PatchJSON(path, map[string]any{"field": "gate_mode", "value": "off"}).AssertNotFound()
	other.DeleteJSON(path+"/ignores/ign-own", nil).AssertNotFound()

	// The team-wide ignore is not removed on a resource page; the foreign one is out of reach.
	owner.DeleteJSON(path+"/ignores/ign-team", nil).AssertNotFound()
	owner.DeleteJSON(path+"/ignores/ign-foreign", nil).AssertNotFound()
	owner.DeleteJSON(path+"/ignores/ign-own", nil)
	left, _ := db.Table("image_scan_ignores").Count(app.client.Context())
	if left != 2 {
		t.Fatalf("ignores left = %d", left)
	}
	// The team page removes the team-wide one only.
	other.DeleteJSON("/image-scan/settings/team/0/ignores/ign-team", nil).AssertNotFound()
	app.client.ActingAs(app.member).DeleteJSON("/image-scan/settings/team/0/ignores/ign-team", nil).AssertForbidden()
	owner.DeleteJSON("/image-scan/settings/team/0/ignores/ign-team", nil)
	if left, _ = db.Table("image_scan_ignores").Count(app.client.Context()); left != 1 {
		t.Fatalf("ignores left after team removal = %d", left)
	}
}
