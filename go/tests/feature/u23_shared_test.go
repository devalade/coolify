package feature_test

import (
	"strings"
	"testing"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

func u23SeedVariable(t *testing.T, app u23Fixture, kind string, teamID, ownerID int64, key, value string, locked bool) int64 {
	t.Helper()

	variable := models.SharedEnvironmentVariable{Key: key, Type: kind, TeamID: teamID, IsShownOnce: locked, Value: crypt.NewEncrypted(value)}
	switch kind {
	case "project":
		variable.ProjectID = &ownerID
	case "environment":
		variable.EnvironmentID = &ownerID
	case "server":
		variable.ServerID = &ownerID
	}
	if err := model.Create(app.client.Context(), &variable); err != nil {
		t.Fatalf("seed variable %s: %v", key, err)
	}

	return variable.ID
}

func u23VariableValue(t *testing.T, app u23Fixture, id int64) string {
	t.Helper()

	variable, err := model.Find[models.SharedEnvironmentVariable](app.client.Context(), id)
	if err != nil {
		t.Fatalf("reload variable %d: %v", id, err)
	}

	return variable.Value.Value
}

func u23VariableCount(t *testing.T, app u23Fixture) int {
	t.Helper()

	count, err := model.Query[models.SharedEnvironmentVariable]().Count(app.client.Context())
	if err != nil {
		t.Fatalf("count the variables: %v", err)
	}

	return int(count)
}

func u23VariableForm(key, value string) map[string]any {
	return map[string]any{"key": key, "value": value, "comment": "", "isMultiline": false, "isLiteral": false, "isShownOnce": false}
}

func TestU23SharedTeamEditorHidesLockedValues(t *testing.T) {
	app := u23App(t)
	u23SeedVariable(t, app, "team", 0, 0, "PUBLIC_URL", "https://example.com", false)
	u23SeedVariable(t, app, "team", 0, 0, "API_SECRET", "locked-secret-value", true)

	owner := app.client.ActingAs(app.owner).Get("/shared-variables/team").AssertOK().AssertInertia("SharedVariables/Editor")
	if !strings.Contains(owner.Body, "https://example.com") {
		t.Fatal("the owner does not see an open value")
	}
	if strings.Contains(owner.Body, "locked-secret-value") {
		t.Fatal("the page carries a locked value")
	}
	if !strings.Contains(owner.Body, "Locked Secret, delete and add again to change") {
		t.Fatal("the developer view does not show the locked placeholder")
	}

	member := app.client.ActingAs(app.member).Get("/shared-variables/team").AssertOK()
	if strings.Contains(member.Body, "https://example.com") || strings.Contains(member.Body, "locked-secret-value") {
		t.Fatal("a member sees values that only admins may read")
	}
}

func TestU23SharedStoreValidatesAndRefusesDuplicates(t *testing.T) {
	app := u23App(t)
	owner := app.client.ActingAs(app.owner)

	owner.From("/shared-variables/team").PostJSON("/shared-variables/team/variables", u23VariableForm("DATABASE_URL", "postgres://db")).AssertRedirectBack()
	if u23VariableCount(t, app) != 1 {
		t.Fatalf("variables = %d, want the new one saved", u23VariableCount(t, app))
	}
	raw, err := db.Table("shared_environment_variables").Value[string](app.client.Context(), "value")
	if err != nil || strings.Contains(raw, "postgres://db") {
		t.Fatalf("stored value = %q (%v), want it encrypted", raw, err)
	}

	owner.PostJSON("/shared-variables/team/variables", u23VariableForm("DATABASE_URL", "again")).AssertUnprocessable()
	owner.PostJSON("/shared-variables/team/variables", u23VariableForm("1 bad key", "x")).AssertUnprocessable()
	if u23VariableCount(t, app) != 1 {
		t.Fatalf("variables = %d, want a refused key not to be saved", u23VariableCount(t, app))
	}
}

func TestU23SharedMemberCannotWrite(t *testing.T) {
	app := u23App(t)
	id := u23SeedVariable(t, app, "team", 0, 0, "PUBLIC_URL", "https://example.com", false)
	member := app.client.ActingAs(app.member)

	member.PostJSON("/shared-variables/team/variables", u23VariableForm("NEW_ONE", "x")).AssertForbidden()
	member.PatchJSON("/shared-variables/team/variables/"+u23ID(id), u23VariableForm("PUBLIC_URL", "changed")).AssertForbidden()
	member.Delete("/shared-variables/team/variables/" + u23ID(id)).AssertForbidden()
	member.PostJSON("/shared-variables/team/variables/bulk", map[string]any{"variables": ""}).AssertForbidden()
	if u23VariableCount(t, app) != 1 || u23VariableValue(t, app, id) != "https://example.com" {
		t.Fatal("a member changed a team variable")
	}
}

func TestU23SharedLockedValueStaysAndCanBeReplaced(t *testing.T) {
	app := u23App(t)
	id := u23SeedVariable(t, app, "team", 0, 0, "API_SECRET", "locked-secret-value", true)
	owner := app.client.ActingAs(app.owner)
	path := "/shared-variables/team/variables/" + u23ID(id)

	form := u23VariableForm("API_SECRET", "")
	form["comment"] = "rotated monthly"
	owner.From("/shared-variables/team").PatchJSON(path, form).AssertRedirectBack()
	if got := u23VariableValue(t, app, id); got != "locked-secret-value" {
		t.Fatalf("value = %q, want an empty edit to keep the locked value", got)
	}

	owner.From("/shared-variables/team").PatchJSON(path, u23VariableForm("API_SECRET", "replacement")).AssertRedirectBack()
	variable, err := model.Find[models.SharedEnvironmentVariable](app.client.Context(), id)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if variable.Value.Value != "replacement" || !variable.IsShownOnce {
		t.Fatalf("variable = %+v, want the new value and the lock kept", variable)
	}
}

func TestU23SharedLockOnSave(t *testing.T) {
	app := u23App(t)
	id := u23SeedVariable(t, app, "team", 0, 0, "TOKEN", "abc", false)
	form := u23VariableForm("TOKEN", "abc")
	form["isShownOnce"] = true
	app.client.ActingAs(app.owner).From("/shared-variables/team").PatchJSON("/shared-variables/team/variables/"+u23ID(id), form).AssertRedirectBack()

	variable, err := model.Find[models.SharedEnvironmentVariable](app.client.Context(), id)
	if err != nil || !variable.IsShownOnce {
		t.Fatalf("variable = %+v (%v), want it locked", variable, err)
	}
}

func TestU23SharedDeleteAndBulkDevView(t *testing.T) {
	app := u23App(t)
	u23SeedWorld(t, app)
	keep := u23SeedVariable(t, app, "project", 0, 1, "KEEP_ME", "old", false)
	u23SeedVariable(t, app, "project", 0, 1, "DROP_ME", "bye", false)
	locked := u23SeedVariable(t, app, "project", 0, 1, "LOCKED", "secret", true)
	owner := app.client.ActingAs(app.owner)

	owner.From("/shared-variables/project/u23-project-1").PostJSON("/shared-variables/project/u23-project-1/variables/bulk", map[string]any{
		"variables": "KEEP_ME=new\n# coolify: literal\nADDED=1\nLOCKED=tried",
	}).AssertRedirectBack()
	if got := u23VariableValue(t, app, keep); got != "new" {
		t.Fatalf("KEEP_ME = %q, want new", got)
	}
	if got := u23VariableValue(t, app, locked); got != "secret" {
		t.Fatalf("LOCKED = %q, want the bulk edit to leave a locked value alone", got)
	}
	added, err := model.Query[models.SharedEnvironmentVariable]().WhereEq("key", "ADDED").First(app.client.Context())
	if err != nil || !added.IsLiteral || added.ProjectID == nil || *added.ProjectID != 1 {
		t.Fatalf("ADDED = %+v (%v), want a literal variable of project 1", added, err)
	}
	if n, _ := model.Query[models.SharedEnvironmentVariable]().WhereEq("key", "DROP_ME").Count(app.client.Context()); n != 0 {
		t.Fatal("DROP_ME was not deleted")
	}

	// A bad directive changes nothing.
	owner.PostJSON("/shared-variables/project/u23-project-1/variables/bulk", map[string]any{
		"variables": "# coolify: nonsense\nKEEP_ME=changed",
	}).AssertUnprocessable()
	if got := u23VariableValue(t, app, keep); got != "new" {
		t.Fatalf("KEEP_ME = %q, want the invalid text to change nothing", got)
	}

	owner.From("/shared-variables/project/u23-project-1").Delete("/shared-variables/project/u23-project-1/variables/" + u23ID(keep)).AssertRedirectBack()
	if n, _ := model.Query[models.SharedEnvironmentVariable]().WhereEq("key", "KEEP_ME").Count(app.client.Context()); n != 0 {
		t.Fatal("KEEP_ME was not deleted")
	}
}

func TestU23SharedServerBuiltInKeys(t *testing.T) {
	app := u23App(t)
	u23SeedWorld(t, app)
	u23SeedVariable(t, app, "server", 0, 1, "COOLIFY_SERVER_UUID", "u23-server-1", false)
	owner := app.client.ActingAs(app.owner)

	page := owner.Get("/shared-variables/server/u23-server-1").AssertOK().AssertInertia("SharedVariables/Editor")
	page.AssertProp("builtIn.0.key", "COOLIFY_SERVER_UUID")
	page.AssertProp("variables", []any{})

	owner.PostJSON("/shared-variables/server/u23-server-1/variables", u23VariableForm("COOLIFY_SERVER_NAME", "x")).AssertUnprocessable()
	owner.From("/shared-variables/server/u23-server-1").PostJSON("/shared-variables/server/u23-server-1/variables/bulk", map[string]any{"variables": ""}).AssertRedirectBack()
	if u23VariableCount(t, app) != 1 {
		t.Fatal("an empty developer view deleted a built-in server variable")
	}
}

func TestU23SharedOtherTeamGetsNothing(t *testing.T) {
	app := u23App(t)
	u23SeedWorld(t, app)
	teamVar := u23SeedVariable(t, app, "team", 0, 0, "TEAM_VAR", "t", false)
	projectVar := u23SeedVariable(t, app, "project", 0, 1, "PROJECT_VAR", "p", false)
	envVar := u23SeedVariable(t, app, "environment", 0, 1, "ENV_VAR", "e", false)
	serverVar := u23SeedVariable(t, app, "server", 0, 1, "SERVER_VAR", "s", false)
	other := app.client.ActingAs(app.other)

	// The pages: another team's project goes to the dashboard, as in PHP; the others are 404.
	other.WithoutRedirects().Get("/shared-variables/project/u23-project-1").AssertRedirect("/")
	other.Get("/shared-variables/environments/project/u23-project-1/environment/u23-environment-1").AssertNotFound()
	other.Get("/shared-variables/server/u23-server-1").AssertNotFound()

	// Their own team's page never carries the variables of team 0.
	list := other.Get("/shared-variables/team").AssertOK()
	if strings.Contains(list.Body, "TEAM_VAR") {
		t.Fatal("the team page shows another team's variable")
	}

	// Every write, by an owner of another team, with team 0's owner and variable ids.
	other.WithoutRedirects().PostJSON("/shared-variables/project/u23-project-1/variables", u23VariableForm("X", "x")).AssertRedirect("/")
	other.PostJSON("/shared-variables/environments/project/u23-project-1/environment/u23-environment-1/variables", u23VariableForm("X", "x")).AssertNotFound()
	other.PostJSON("/shared-variables/server/u23-server-1/variables", u23VariableForm("X", "x")).AssertNotFound()
	other.PostJSON("/shared-variables/server/u23-server-1/variables/bulk", map[string]any{"variables": ""}).AssertNotFound()

	// Their own owners with another team's variable id.
	other.PatchJSON("/shared-variables/team/variables/"+u23ID(teamVar), u23VariableForm("TEAM_VAR", "hacked")).AssertNotFound()
	other.Delete("/shared-variables/team/variables/" + u23ID(teamVar)).AssertNotFound()
	other.PatchJSON("/shared-variables/project/u23-project-2/variables/"+u23ID(projectVar), u23VariableForm("PROJECT_VAR", "hacked")).AssertNotFound()
	other.Delete("/shared-variables/project/u23-project-2/variables/" + u23ID(projectVar)).AssertNotFound()
	other.PatchJSON("/shared-variables/environments/project/u23-project-2/environment/u23-environment-2/variables/"+u23ID(envVar), u23VariableForm("ENV_VAR", "hacked")).AssertNotFound()
	other.Delete("/shared-variables/environments/project/u23-project-2/environment/u23-environment-2/variables/" + u23ID(envVar)).AssertNotFound()
	other.PatchJSON("/shared-variables/server/u23-server-2/variables/"+u23ID(serverVar), u23VariableForm("SERVER_VAR", "hacked")).AssertNotFound()
	other.Delete("/shared-variables/server/u23-server-2/variables/" + u23ID(serverVar)).AssertNotFound()

	for id, want := range map[int64]string{teamVar: "t", projectVar: "p", envVar: "e", serverVar: "s"} {
		if got := u23VariableValue(t, app, id); got != want {
			t.Fatalf("variable %d = %q, want %q untouched", id, got, want)
		}
	}
	if u23VariableCount(t, app) != 4 {
		t.Fatalf("variables = %d, want the four seeded ones", u23VariableCount(t, app))
	}
}

func TestU23SharedListsAndOverview(t *testing.T) {
	app := u23App(t)
	u23SeedWorld(t, app)
	u23SeedVariable(t, app, "team", 0, 0, "TEAM_VAR", "t", false)
	u23SeedVariable(t, app, "project", 0, 1, "PROJECT_VAR", "p", false)
	owner := app.client.ActingAs(app.owner)

	overview := owner.Get("/shared-variables").AssertOK().AssertInertia("SharedVariables/Overview")
	overview.AssertProp("overview.scopes.team.variables", float64(1))
	overview.AssertProp("overview.scopes.project.variables", float64(1))
	overview.AssertProp("overview.unused.0.key", "PROJECT_VAR")

	projects := owner.Get("/shared-variables/projects").AssertOK().AssertInertia("SharedVariables/List")
	if !strings.Contains(projects.Body, "Project 1") || strings.Contains(projects.Body, "Project 2") {
		t.Fatal("the project list must show the projects of the team only")
	}
	owner.Get("/shared-variables/environments").AssertOK().AssertInertia("SharedVariables/List")
	servers := owner.Get("/shared-variables/servers").AssertOK().AssertInertia("SharedVariables/List")
	if !strings.Contains(servers.Body, "server-1") || strings.Contains(servers.Body, "server-2") {
		t.Fatal("the server list must show the servers of the team only")
	}
	owner.Get("/shared-variables/team/canvas").AssertOK().AssertInertia("SharedVariables/Canvas")
}
