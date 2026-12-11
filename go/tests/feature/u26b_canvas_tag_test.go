package feature_test

import (
	"testing"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/webtest"

	"app/models"
)

// The canvas tag link store and delete authorize the resource like PHP's
// authorize('update', $resource): the instance database stays with the root
// team admins, even for a member who holds write access on the team.
func TestU26bCanvasTagLinksFollowTheDatabasePolicy(t *testing.T) {
	app := u26App(t, nil)
	u26SeedDatabases(t, app)
	u26GrantMember(t, app, `["read","write"]`)

	const instance, plain = "u26-database-0", "u26-database-1"
	const refusal = "You need at least admin or owner permissions to update this database."
	attach := func(user *models.User, uuid string) *webtest.Response {
		return app.client.ActingAs(user).WithHeader("X-Canvas-Team", "0").PostJSON("/canvas/api/tags/canvas/links", map[string]any{"source": "tag:u26-tag-0001", "target": uuid})
	}
	detach := func(user *models.User, uuid string) *webtest.Response {
		return app.client.ActingAs(user).WithHeader("X-Canvas-Team", "0").DeleteJSON("/canvas/api/tags/canvas/links/tag:u26-tag-0001|"+uuid, nil)
	}
	tagged := func(id int64) bool {
		exists, err := db.Table("taggables").WhereEq("tag_id", 1).WhereEq("taggable_type", models.StandalonePostgresqlMorphName).WhereEq("taggable_id", id).Exists(app.client.Context())
		if err != nil {
			t.Fatalf("read taggables: %v", err)
		}

		return exists
	}

	// The member may not attach the tag to the instance database.
	attach(app.member, instance).AssertForbidden().
		AssertJSONPath("message", refusal).AssertJSONPath("error", "Unauthorized")
	if tagged(0) {
		t.Fatal("a non-admin tagged the instance database from the canvas")
	}

	// The root team admin can, and only the admin can detach it again.
	attach(app.owner, instance).AssertStatus(201)
	if !tagged(0) {
		t.Fatal("the root team owner could not tag the instance database")
	}
	detach(app.member, instance).AssertForbidden().
		AssertJSONPath("message", refusal).AssertJSONPath("error", "Unauthorized")
	if !tagged(0) {
		t.Fatal("a non-admin untagged the instance database from the canvas")
	}
	detach(app.owner, instance).AssertOK()
	if tagged(0) {
		t.Fatal("the root team owner could not untag the instance database")
	}

	// An ordinary database works for the member.
	attach(app.member, plain).AssertStatus(201)
	if !tagged(1) {
		t.Fatal("the member could not tag the ordinary database")
	}
	detach(app.member, plain).AssertOK()
	if tagged(1) {
		t.Fatal("the member could not untag the ordinary database")
	}
}

// The shared variable links of the canvas authorize with manageEnvironment, which
// is the same write check: the instance database stays with the root team admins.
func TestU26bCanvasSharedVariableLinksFollowTheDatabasePolicy(t *testing.T) {
	app := u26App(t, nil)
	u26SeedDatabases(t, app)
	u26GrantMember(t, app, `["read","write"]`)
	now := time.Now().UTC()
	if err := db.Table("shared_environment_variables").Insert(app.client.Context(), db.Values{
		"id": 1, "key": "REGION", "value": crypt.NewEncrypted("eu"), "type": "team", "team_id": 0, "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed the shared variable: %v", err)
	}

	const instance, plain = "u26-database-0", "u26-database-1"
	attach := func(user *models.User, uuid string) *webtest.Response {
		return app.client.ActingAs(user).WithHeader("X-Canvas-Team", "0").
			PostJSON("/canvas/api/shared-variables/team/canvas/links", map[string]any{"source": "variable:1", "target": uuid})
	}
	detach := func(user *models.User, uuid string) *webtest.Response {
		return app.client.ActingAs(user).WithHeader("X-Canvas-Team", "0").
			DeleteJSON("/canvas/api/shared-variables/team/canvas/links/variable:1|"+uuid, nil)
	}
	linked := func(id int64) bool {
		exists, err := db.Table("environment_variables").WhereEq("resourceable_type", models.StandalonePostgresqlMorphName).WhereEq("resourceable_id", id).Exists(app.client.Context())
		if err != nil {
			t.Fatalf("read environment_variables: %v", err)
		}

		return exists
	}

	attach(app.member, instance).AssertForbidden().
		AssertJSONPath("message", "You are not authorized to perform this action.").AssertJSONPath("error", "Unauthorized")
	if linked(0) {
		t.Fatal("a non-admin linked a shared variable to the instance database")
	}
	attach(app.owner, instance).AssertStatus(201)
	detach(app.member, instance).AssertForbidden()
	if !linked(0) {
		t.Fatal("a non-admin unlinked the shared variable of the instance database")
	}
	detach(app.owner, instance).AssertOK()
	if linked(0) {
		t.Fatal("the root team owner could not unlink the shared variable")
	}

	attach(app.member, plain).AssertStatus(201)
	detach(app.member, plain).AssertOK()
}
