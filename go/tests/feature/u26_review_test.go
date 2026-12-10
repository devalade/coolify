package feature_test

import (
	"testing"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/queuetest"
	"go.laravel.com/webtest"

	"app/jobs"
	"app/models"
)

// u26SeedDatabases adds two standalone databases to team 0's environment: the
// instance database at id 0 and an ordinary one at id 1.
func u26SeedDatabases(t *testing.T, app u26Fixture) {
	t.Helper()

	ctx := app.client.Context()
	now := time.Now().UTC()
	for id, name := range map[int64]string{0: "db-instance", 1: "db-plain"} {
		if err := db.Table("standalone_postgresqls").Insert(ctx, db.Values{
			"id": id, "uuid": "u26-database-" + u23ID(id), "name": name, "postgres_password": crypt.NewEncrypted("secret"),
			"environment_id": 1, "destination_id": 1, "destination_type": models.StandaloneDockerMorphName,
			"created_at": now, "updated_at": now,
		}); err != nil {
			t.Fatalf("seed database %d: %v", id, err)
		}
	}
}

// u26GrantMember gives the member of team 0 the listed levels on the whole team.
func u26GrantMember(t *testing.T, app u26Fixture, levels string) {
	t.Helper()

	if _, err := db.Table("team_user").WhereEq("team_id", 0).WhereEq("user_id", app.member.ID).
		Update(app.client.Context(), db.Values{"access": `[{"scope":"team","levels":` + levels + `}]`}); err != nil {
		t.Fatalf("grant the member %s: %v", levels, err)
	}
}

func TestU26TagToggleFollowsThePolicyOfEachKindOfResource(t *testing.T) {
	app := u26App(t, nil)
	u26SeedDatabases(t, app)
	u26GrantMember(t, app, `["read","write"]`)

	const instance, plain = "u26-database-0", "u26-database-1"
	toggle := func(user *models.User, uuid string) *webtest.Response {
		return app.client.ActingAs(user).From("/tags/backend").PostJSON("/tags/backend/resources/"+uuid+"/toggle", map[string]any{})
	}
	tagged := func(morph string, id int64) bool {
		exists, err := db.Table("taggables").WhereEq("tag_id", 1).WhereEq("taggable_type", morph).WhereEq("taggable_id", id).Exists(app.client.Context())
		if err != nil {
			t.Fatalf("read taggables: %v", err)
		}

		return exists
	}

	// A member with write access who is no admin may not tag the instance database.
	toggle(app.member, instance).AssertForbidden()
	if tagged(models.StandalonePostgresqlMorphName, 0) {
		t.Fatal("a non-admin tagged the instance database")
	}

	// The dialog does not offer it either, and offers the ordinary resources.
	connect := app.client.ActingAs(app.member).WithHeader("X-Inertia-Partial-Component", "Tags/Show").
		WithHeader("X-Inertia-Partial-Data", "connectable").Get("/tags/backend").AssertOK()
	connect.AssertProp("connectable.0.resources.0.name", "app-1").AssertProp("connectable.0.resources.0.canUpdate", true)
	connect.AssertProp("connectable.0.resources.1.name", "db-instance").AssertProp("connectable.0.resources.1.canUpdate", false)
	connect.AssertProp("connectable.0.resources.2.name", "db-plain").AssertProp("connectable.0.resources.2.canUpdate", true)
	connect.AssertProp("connectable.0.resources.3.name", "svc-1").AssertProp("connectable.0.resources.3.canUpdate", true)

	// The same member tags and untags an ordinary database and a service.
	toggle(app.member, plain).AssertRedirectBack()
	if !tagged(models.StandalonePostgresqlMorphName, 1) {
		t.Fatal("the ordinary database was not tagged")
	}
	toggle(app.member, plain).AssertRedirectBack()
	if tagged(models.StandalonePostgresqlMorphName, 1) {
		t.Fatal("the ordinary database was not untagged")
	}
	toggle(app.member, "u26-service-1").AssertRedirectBack()
	if tagged(models.ServiceMorphName, 1) {
		t.Fatal("the service was not untagged")
	}

	// A root team admin tags the instance database, and the dialog offers it.
	toggle(app.owner, instance).AssertRedirectBack()
	if !tagged(models.StandalonePostgresqlMorphName, 0) {
		t.Fatal("the root team owner could not tag the instance database")
	}
	app.client.ActingAs(app.owner).WithHeader("X-Inertia-Partial-Component", "Tags/Show").
		WithHeader("X-Inertia-Partial-Data", "connectable").Get("/tags/backend").AssertOK().
		AssertProp("connectable.0.resources.1.canUpdate", true).AssertProp("connectable.0.resources.1.tagged", true)

	// With read access only, the member changes nothing.
	u26GrantMember(t, app, `["read"]`)
	toggle(app.member, plain).AssertForbidden()
	toggle(app.member, "u26-service-1").AssertForbidden()
	toggle(app.member, instance).AssertForbidden()
	if tagged(models.StandalonePostgresqlMorphName, 1) || !tagged(models.StandalonePostgresqlMorphName, 0) {
		t.Fatal("a read-only member changed the tags")
	}
}

func TestU26TagPageIgnoresResourcesOfOtherTeams(t *testing.T) {
	app := u26App(t, nil)
	ctx := app.client.Context()

	// A stray row points the tag of team 0 at the application and the service of team 1.
	for _, row := range []db.Values{
		{"tag_id": 1, "taggable_type": models.ApplicationMorphName, "taggable_id": 2},
		{"tag_id": 1, "taggable_type": models.ServiceMorphName, "taggable_id": 2},
	} {
		if err := db.Table("taggables").Insert(ctx, row); err != nil {
			t.Fatalf("seed a stray taggable: %v", err)
		}
	}

	owner := app.client.ActingAs(app.owner)
	owner.Get("/tags/backend").AssertOK().
		AssertProp("resources.0.name", "app-1").AssertProp("resources.1.name", "svc-1").
		AssertPropMissing("resources.2")
	owner.Get("/tags").AssertOK().AssertProp("tags.0.applicationsCount", 1).AssertProp("tags.0.servicesCount", 1)

	// Redeploy queues team 0's two resources only and does not fail on the stray rows.
	queued := queuetest.New(app.client)
	owner.From("/tags/backend").PostJSON("/tags/backend/redeploy", map[string]any{}).AssertRedirectBack()
	app.client.AssertDatabaseCount("application_deployment_queues", 1)
	app.client.AssertDatabaseHas("application_deployment_queues", db.Values{"application_id": "1"})
	queued.AssertPushed(func(job queuetest.Job[jobs.A12bServiceLifecycle]) bool { return job.Job.ServiceID == 1 })
	queued.AssertNotPushed(func(job queuetest.Job[jobs.A12bServiceLifecycle]) bool { return job.Job.ServiceID == 2 })
}

func TestU26StarCarriesTimestampsAndFlipsOneRow(t *testing.T) {
	app := u26App(t, nil)
	owner := app.client.ActingAs(app.owner)
	star := map[string]any{"kind": "application", "uuid": "u26-application-1"}

	owner.PostJSON("/stars/toggle", star).AssertOK().AssertJSONPath("starred", true)
	app.client.AssertDatabaseCount("stars", 1)
	row, err := db.Table("stars").First[struct {
		CreatedAt *time.Time `db:"created_at"`
		UpdatedAt *time.Time `db:"updated_at"`
	}](app.client.Context())
	if err != nil {
		t.Fatalf("read the star: %v", err)
	}
	if row.CreatedAt == nil || row.UpdatedAt == nil {
		t.Fatalf("star timestamps = %v, %v, want both set", row.CreatedAt, row.UpdatedAt)
	}

	owner.PostJSON("/stars/toggle", star).AssertOK().AssertJSONPath("starred", false)
	app.client.AssertDatabaseCount("stars", 0)
	owner.PostJSON("/stars/toggle", star).AssertOK().AssertJSONPath("starred", true)
	app.client.AssertDatabaseCount("stars", 1)
}
