package feature_test

import (
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queuetest"

	"app/jobs"
	"app/models"
)

var u26Cloud = map[string]string{"SELF_HOSTED": "false"}

func TestU26OnlyTheRootUserOpensTheAdminPage(t *testing.T) {
	app := u26App(t, u26Cloud)

	// A guest is sent to the login page.
	app.client.WithoutRedirects().Get("/admin").AssertRedirectToRoute("login")

	// An owner of the root team, a member of it, and another team's owner are no admins.
	for name, user := range map[string]*models.User{"root team owner": app.owner, "root team member": app.member, "other team owner": app.other} {
		acting := app.client.ActingAs(user)
		acting.Get("/admin").AssertForbidden()
		acting.Get("/admin?search=a").AssertForbidden()
		acting.PostJSON("/admin/users/3/switch", map[string]any{}).AssertForbidden()
		acting.PostJSON("/admin/back", map[string]any{}).AssertForbidden()
		if t.Failed() {
			t.Fatalf("%s got through", name)
		}
	}

	// A forged marker is no impersonation: the id must be the integer 0.
	app.client.ActingAs(app.other).WithSession(map[string]any{"impersonator_id": 1}).Get("/admin").AssertForbidden()
	app.client.ActingAs(app.other).WithSession(map[string]any{"impersonator_id": "0"}).Get("/admin").AssertForbidden()

	app.client.ActingAs(app.root).Get("/admin").AssertOK().AssertInertia("Admin/Index").AssertProp("admin.canSwitch", true)
	app.client.AssertDatabaseCount("audit_events", 0)
}

func TestU26AdminPageNeedsCloudOrADevelopmentInstance(t *testing.T) {
	selfHosted := u26App(t, map[string]string{"SELF_HOSTED": "true", "APP_ENV": "testing"})
	selfHosted.client.ActingAs(selfHosted.root).Get("/admin").AssertForbidden()
	selfHosted.client.ActingAs(selfHosted.root).PostJSON("/admin/users/3/switch", map[string]any{}).AssertForbidden()
	selfHosted.client.ActingAs(selfHosted.root).PostJSON("/admin/back", map[string]any{}).AssertForbidden()

	development := u26App(t, map[string]string{"SELF_HOSTED": "true", "APP_ENV": "local"})
	development.client.ActingAs(development.root).Get("/admin").AssertOK().AssertInertia("Admin/Index")
}

func TestU26RootUserSwitchesIntoAnAccountAndBack(t *testing.T) {
	app := u26App(t, u26Cloud)
	ctx := app.client.Context()

	app.client.ActingAs(app.root).Get("/admin?search=casey").AssertOK().
		AssertProp("admin.search", "casey").
		AssertProp("admin.foundUsers.0.email", "casey@example.com")
	app.client.ActingAs(app.root).Get("/admin?search=nobody-at-all").AssertOK().AssertProp("admin.foundUsers", []any{})

	app.client.ActingAs(app.root).PostJSON("/admin/users/999/switch", map[string]any{}).AssertNotFound()

	app.client.ActingAs(app.root).PostJSON("/admin/users/3/switch", map[string]any{}).
		AssertRedirect("/").AssertAuthenticatedAs(app.other)
	u18AssertAudit(t, ctx, "ui.user.impersonated")

	// The account may open the page, search, and return, but not switch again.
	app.client.Get("/admin").AssertOK().AssertProp("admin.impersonating", true).AssertProp("admin.canSwitch", false)
	app.client.Get("/admin?search=jane").AssertOK()
	app.client.PostJSON("/admin/users/2/switch", map[string]any{}).AssertForbidden()

	app.client.PostJSON("/admin/back", map[string]any{}).AssertRedirectToRoute("admin.index").AssertAuthenticatedAs(app.root)
	app.client.Get("/admin").AssertOK().AssertProp("admin.impersonating", false).AssertProp("admin.canSwitch", true)

	// The account kept its own stored team while it was impersonated.
	other, err := model.Query[models.User]().WhereEq("id", app.other.ID).First(ctx)
	if err != nil || other.CurrentTeamID == nil || *other.CurrentTeamID != 1 {
		t.Fatalf("current team of the impersonated user = %v (%v), want 1", other.CurrentTeamID, err)
	}

	// Without an impersonation, back changes nothing.
	app.client.ActingAs(app.root).PostJSON("/admin/back", map[string]any{}).AssertRedirectToRoute("admin.index")
}

func TestU26TagsAreListedAndRememberedPerTeam(t *testing.T) {
	app := u26App(t, nil)

	app.client.ActingAs(app.owner).Get("/tags").AssertOK().AssertInertia("Tags/Index").
		AssertProp("tags.0.name", "backend").
		AssertProp("tags.0.applicationsCount", 1).
		AssertProp("tags.0.servicesCount", 1).
		AssertProp("canCreate", true)
	// Team 1 sees only its own tag.
	app.client.ActingAs(app.other).Get("/tags").AssertOK().AssertProp("tags.0.name", "secret").AssertProp("tags.0.resourceCount", 1)
	app.client.ActingAs(app.member).Get("/tags").AssertOK().AssertProp("canCreate", false)

	app.client.ActingAs(app.owner).Get("/tags?view=table").AssertOK().AssertProp("view", "table").AssertCookie("coolify_1_tags_view", "table")
	app.client.ActingAs(app.owner).WithCookie("coolify_1_tags_view", "canvas").WithoutRedirects().Get("/tags").AssertRedirect("/canvas/tags")
	app.client.ActingAs(app.owner).WithCookie("coolify_1_tags_view", "canvas").Get("/tags?view=grid").AssertOK()

	app.client.ActingAs(app.owner).Get("/canvas/tags").AssertOK().AssertInertia("Tags/Canvas").
		AssertProp("teamId", 0).AssertCookie("coolify_1_tags_view", "canvas")
	app.client.ActingAs(app.other).Get("/canvas/tags").AssertOK().AssertProp("teamId", 1)
}

func TestU26OneTagShowsItsResourcesAndHidesOtherTeams(t *testing.T) {
	app := u26App(t, nil)

	show := app.client.ActingAs(app.owner).Get("/tags/backend").AssertOK().AssertInertia("Tags/Show").
		AssertProp("tag.name", "backend").
		AssertProp("canDelete", true)
	show.AssertProp("resources.0.name", "app-1")
	show.AssertProp("resources.1.name", "svc-1")

	// A tag of another team, or none, goes back to the list.
	app.client.ActingAs(app.owner).WithoutRedirects().Get("/tags/secret").AssertRedirect("/tags")
	app.client.ActingAs(app.other).WithoutRedirects().Get("/tags/backend").AssertRedirect("/tags")
	app.client.ActingAs(app.owner).WithoutRedirects().Get("/tags/nothing").AssertRedirect("/tags")

	// The connect list is team 0 only and loads on request.
	app.client.ActingAs(app.owner).Get("/tags/backend").AssertOK().AssertPropMissing("connectable")
	connect := app.client.ActingAs(app.owner).WithHeader("X-Inertia-Partial-Component", "Tags/Show").
		WithHeader("X-Inertia-Partial-Data", "connectable").Get("/tags/backend")
	connect.AssertOK().AssertProp("connectable.0.resources.0.name", "app-1")
	connect.AssertPropMissing("connectable.1")
}

func TestU26TagsAreCreatedWithTheRulesOfThePHPForm(t *testing.T) {
	app := u26App(t, nil)
	owner := app.client.ActingAs(app.owner).From("/tags")

	owner.PostJSON("/tags", map[string]any{"name": "x"}).AssertUnprocessable()
	owner.PostJSON("/tags", map[string]any{"name": "two words"}).AssertUnprocessable()
	owner.PostJSON("/tags", map[string]any{"name": "<b></b>"}).AssertUnprocessable()
	owner.PostJSON("/tags", map[string]any{"name": "BACKEND"}).AssertUnprocessable()
	app.client.AssertDatabaseCount("tags", 2)

	// Another team may use a name that team 0 holds.
	app.client.ActingAs(app.other).From("/tags").PostJSON("/tags", map[string]any{"name": "backend"}).AssertRedirect("/tags/backend")
	app.client.AssertDatabaseHas("tags", db.Values{"name": "backend", "team_id": 1})

	owner.PostJSON("/tags", map[string]any{"name": "<i>Frontend</i>"}).AssertRedirect("/tags/frontend")
	app.client.AssertDatabaseHas("tags", db.Values{"name": "frontend", "team_id": 0})

	// A member without team-wide write cannot create.
	app.client.ActingAs(app.member).From("/tags").PostJSON("/tags", map[string]any{"name": "member-tag"}).AssertForbidden()
	app.client.AssertDatabaseMissing("tags", db.Values{"name": "member-tag"})
}

func TestU26TagsCanBeConnectedAndDeletedOnlyInTheirOwnTeam(t *testing.T) {
	app := u26App(t, nil)
	owner := app.client.ActingAs(app.owner).From("/tags/backend")

	// Toggle on a resource of the team: remove, then add again.
	owner.PostJSON("/tags/backend/resources/u26-application-1/toggle", map[string]any{}).AssertRedirectBack()
	app.client.AssertDatabaseMissing("taggables", db.Values{"tag_id": 1, "taggable_type": models.ApplicationMorphName, "taggable_id": 1})
	owner.PostJSON("/tags/backend/resources/u26-application-1/toggle", map[string]any{}).AssertRedirectBack()
	app.client.AssertDatabaseHas("taggables", db.Values{"tag_id": 1, "taggable_type": models.ApplicationMorphName, "taggable_id": 1})

	// A resource of team 1 is not found for team 0, and nothing is attached.
	owner.PostJSON("/tags/backend/resources/u26-application-2/toggle", map[string]any{}).AssertRedirectBack()
	app.client.AssertDatabaseMissing("taggables", db.Values{"tag_id": 1, "taggable_id": 2})

	// Team 1 cannot act on the tag of team 0, in any way.
	other := app.client.ActingAs(app.other).From("/tags/backend")
	other.PostJSON("/tags/backend/resources/u26-application-2/toggle", map[string]any{}).AssertNotFound()
	other.PostJSON("/tags/backend/redeploy", map[string]any{}).AssertNotFound()
	other.Delete("/tags/backend").AssertNotFound()
	app.client.AssertDatabaseHas("tags", db.Values{"id": 1, "name": "backend"})
	app.client.AssertDatabaseCount("taggables", 3)

	// A member with the default read access cannot change, deploy or delete.
	member := app.client.ActingAs(app.member).From("/tags/backend")
	member.PostJSON("/tags/backend/resources/u26-application-1/toggle", map[string]any{}).AssertForbidden()
	member.PostJSON("/tags/backend/redeploy", map[string]any{}).AssertForbidden()
	member.Delete("/tags/backend").AssertForbidden()
	app.client.AssertDatabaseHas("tags", db.Values{"id": 1})
	app.client.AssertDatabaseCount("application_deployment_queues", 0)

	owner.Delete("/tags/backend").AssertRedirect("/tags")
	app.client.AssertDatabaseMissing("tags", db.Values{"id": 1})
	app.client.AssertDatabaseMissing("taggables", db.Values{"tag_id": 1})
	app.client.AssertDatabaseHas("tags", db.Values{"id": 2})
	app.client.AssertDatabaseHas("taggables", db.Values{"tag_id": 2})
}

func TestU26RedeployAllQueuesTheTaggedApplicationsAndServices(t *testing.T) {
	app := u26App(t, nil)
	queued := queuetest.New(app.client)

	response := app.client.ActingAs(app.owner).From("/tags/backend").PostJSON("/tags/backend/redeploy", map[string]any{})
	response.AssertRedirectBack()
	if message := response.Flash[string]("toast.message"); message != "Mass deployment started." {
		t.Fatalf("toast = %q", message)
	}

	app.client.AssertDatabaseHas("application_deployment_queues", db.Values{"application_id": "1", "is_api": true})
	app.client.AssertDatabaseCount("application_deployment_queues", 1)
	queued.AssertPushed(func(job queuetest.Job[jobs.ApplicationDeployment]) bool { return true })
	queued.AssertPushed(func(job queuetest.Job[jobs.A12bServiceLifecycle]) bool {
		return job.Job.ServiceID == 1 && job.Job.Action == "start" && job.Job.PullLatest
	})
	u18AssertAudit(t, app.client.Context(), "api.deployment.triggered")
	u18AssertAudit(t, app.client.Context(), "api.service.deployed")
}

func TestU26StarTogglesOnlyResourcesOfTheTeamTheUserMayView(t *testing.T) {
	app := u26App(t, nil)
	owner := app.client.ActingAs(app.owner)

	owner.PostJSON("/stars/toggle", map[string]any{"kind": "application", "uuid": "u26-application-1"}).AssertOK().
		AssertJSONPath("starred", true)
	app.client.AssertDatabaseHas("stars", db.Values{"user_id": 1, "starrable_type": models.ApplicationMorphName, "starrable_id": 1, "position": 0})
	owner.PostJSON("/stars/toggle", map[string]any{"kind": "server", "uuid": "u23-server-1"}).AssertOK()
	app.client.AssertDatabaseHas("stars", db.Values{"user_id": 1, "starrable_type": models.ServerMorphName, "starrable_id": 1, "position": 1})
	owner.PostJSON("/stars/toggle", map[string]any{"kind": "application", "uuid": "u26-application-1"}).AssertOK().
		AssertJSONPath("starred", false)
	app.client.AssertDatabaseMissing("stars", db.Values{"starrable_type": models.ApplicationMorphName})

	// The members of another team find nothing of team 0, and the bad kinds find nothing.
	other := app.client.ActingAs(app.other)
	other.PostJSON("/stars/toggle", map[string]any{"kind": "application", "uuid": "u26-application-1"}).AssertNotFound()
	other.PostJSON("/stars/toggle", map[string]any{"kind": "server", "uuid": "u23-server-1"}).AssertNotFound()
	other.PostJSON("/stars/toggle", map[string]any{"kind": "service", "uuid": "u26-service-1"}).AssertNotFound()
	owner.PostJSON("/stars/toggle", map[string]any{"kind": "team", "uuid": "u26-application-1"}).AssertNotFound()
	owner.PostJSON("/stars/toggle", map[string]any{"kind": "application", "uuid": "u26-application-2"}).AssertNotFound()
	app.client.AssertDatabaseCount("stars", 1)

	// A read-only member may star what it can view.
	app.client.ActingAs(app.member).PostJSON("/stars/toggle", map[string]any{"kind": "service", "uuid": "u26-service-1"}).AssertOK()
	app.client.WithoutRedirects().PostJSON("/stars/toggle", map[string]any{"kind": "service", "uuid": "u26-service-1"}).AssertUnauthorized()
}

func TestU26DevPreviewsExistOnlyOnLocalAndTestingInstances(t *testing.T) {
	app := u26App(t, nil)

	app.client.Get("/__livewire-request-failure").AssertOK().AssertInertia("Dev/RequestFailure")
	app.client.PostJSON("/__livewire-request-failure/504", map[string]any{}).AssertStatus(504).AssertSee("cloudflare proxy error 504")
	app.client.PostJSON("/__livewire-request-failure/418", map[string]any{}).AssertNotFound()
	app.client.Get("/__error/503").AssertStatus(503)
	app.client.Get("/__error/418").AssertNotFound()
	app.client.Get("/__error/403").AssertForbidden()
	app.client.Get("/__exception").AssertStatus(500)

	production := u26App(t, map[string]string{"APP_ENV": "production", "APP_DEBUG": "false", "APP_URL": "http://example.com"})
	production.client.Get("/__livewire-request-failure").AssertNotFound()
	production.client.PostJSON("/__livewire-request-failure/504", map[string]any{}).AssertNotFound()
	production.client.Get("/__error/503").AssertNotFound()
	production.client.Get("/__exception").AssertNotFound()
}

func TestU26ShellShowsTheAdminLinkAndTheStarOfTheOpenResource(t *testing.T) {
	cloud := u26App(t, u26Cloud)
	cloud.client.ActingAs(cloud.root).Get("/admin").AssertOK().AssertProp("shell.adminLink", true)
	cloud.client.ActingAs(cloud.owner).Get("/tags").AssertOK().AssertProp("shell.adminLink", false)

	selfHosted := u26App(t, nil)
	selfHosted.client.ActingAs(selfHosted.root).Get("/tags").AssertOK().AssertProp("shell.adminLink", false)

	owner := selfHosted.client.ActingAs(selfHosted.owner)
	owner.Get("/tags").AssertOK().AssertProp("shell.star", nil)
	owner.PostJSON("/stars/toggle", map[string]any{"kind": "server", "uuid": "u23-server-1"}).AssertOK()
	owner.Get("/server/u23-server-1").AssertOK().AssertProp("shell.star.starred", true).AssertProp("shell.star.kind", "server")
	// A server of another team gives no star, and no other team's data.
	selfHosted.client.ActingAs(selfHosted.other).Get("/server/u23-server-1").AssertNotFound()
}
