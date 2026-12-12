package feature_test

import (
	"encoding/base64"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/webtest"

	"app/models"
)

// U-01b: the deploy canvas calls the API controllers at /canvas/api with the
// browser session. These tests drive the routes it uses: the pickers of the
// steps, every create endpoint, the later settings steps, and the page props.
// Casey owns team 1 (project u23-project-2, server u23-server-2); Jane owns
// team 0, whose rows Casey must never reach; Alex is a plain member of team 0.

const (
	u01bProject     = "u23-project-2"
	u01bEnvironment = "u23-environment-2"
	u01bServer      = "u23-server-2"
	u01bForeignProj = "u23-project-1"
	u01bForeignSrv  = "u23-server-1"
	u01bForeignEnv  = "u23-environment-1"
)

// u01bCall is a session request of the canvas of one team.
func u01bCall(app u26Fixture, user *models.User, team string) *laraveltest.Client {
	return app.client.ActingAs(user).WithHeader("X-Canvas-Team", team)
}

func u01bBase(extra map[string]any) map[string]any {
	body := map[string]any{
		"project_uuid":     u01bProject,
		"environment_uuid": u01bEnvironment,
		"server_uuid":      u01bServer,
		"instant_deploy":   false,
	}
	for key, value := range extra {
		body[key] = value
	}

	return body
}

func u01bUUID(t *testing.T, response *webtest.Response) string {
	t.Helper()

	uuid, ok := response.JSON[map[string]any]()["uuid"].(string)
	if !ok {
		t.Fatalf("the response has no uuid: %s", response.Body)
	}

	return uuid
}

func u01bCount(t *testing.T, app u26Fixture, table string, where map[string]any) int {
	t.Helper()

	query := db.Table(table)
	for column, value := range where {
		query = query.WhereEq(column, value)
	}
	count, err := query.Count(app.client.Context())
	if err != nil {
		t.Fatalf("count %s: %v", table, err)
	}

	return count
}

func TestTheCanvasPickersListOnlyTheTeamOfTheCanvas(t *testing.T) {
	app := u26App(t, nil)

	// No header, a malformed one, and a team the user is not in are refused as PHP does.
	app.client.ActingAs(app.other).GetJSON("/canvas/api/projects").AssertStatus(400).AssertJSONPath("message", "Missing canvas team.")
	app.client.ActingAs(app.other).WithHeader("X-Canvas-Team", "one").GetJSON("/canvas/api/projects").AssertStatus(400)
	u01bCall(app, app.other, "0").GetJSON("/canvas/api/projects").AssertStatus(401).AssertJSONPath("message", "Invalid token.")
	app.client.GetJSON("/canvas/api/projects").AssertStatus(401)

	projects := u01bCall(app, app.other, "1").GetJSON("/canvas/api/projects").AssertOK()
	projects.AssertJSONPath("0.uuid", u01bProject).AssertJSONPath("0.name", "Project 2")
	projects.AssertJSONMissingPath("1")

	u01bCall(app, app.other, "1").GetJSON("/canvas/api/projects/"+u01bProject+"/environments").AssertOK().
		AssertJSONPath("0.uuid", u01bEnvironment).AssertJSONPath("0.name", "production")
	// The project of the other team does not exist for Casey.
	u01bCall(app, app.other, "1").GetJSON("/canvas/api/projects/" + u01bForeignProj + "/environments").AssertNotFound()

	servers := u01bCall(app, app.other, "1").GetJSON("/canvas/api/servers").AssertOK()
	servers.AssertJSONPath("0.uuid", u01bServer).AssertJSONMissingPath("1")
	u01bCall(app, app.other, "1").GetJSON("/canvas/api/servers/"+u01bServer+"/destinations").AssertOK().
		AssertJSONPath("0.uuid", "u26-destination-2").AssertJSONPath("0.network", "coolify")
	u01bCall(app, app.other, "1").GetJSON("/canvas/api/servers/" + u01bForeignSrv + "/destinations").AssertNotFound()

	u01bCall(app, app.other, "1").GetJSON("/canvas/api/security/keys").AssertOK().
		AssertJSONPath("0.uuid", "u23-key-2").AssertJSONMissingPath("1")
	u01bCall(app, app.other, "1").GetJSON("/canvas/api/github-apps").AssertOK()
}

func TestTheCanvasCreatesProjectsAndEnvironmentsForTheStartStep(t *testing.T) {
	app := u26App(t, nil)

	u01bCall(app, app.other, "1").PostJSON("/canvas/api/projects", map[string]any{"description": "no name"}).AssertStatus(422)
	created := u01bCall(app, app.other, "1").PostJSON("/canvas/api/projects", map[string]any{"name": "Storefront"}).AssertStatus(201)
	uuid := u01bUUID(t, created)
	if u01bCount(t, app, "projects", map[string]any{"uuid": uuid, "team_id": 1, "name": "Storefront"}) != 1 {
		t.Fatal("the canvas did not create the project in the team of the canvas")
	}

	u01bCall(app, app.other, "1").PostJSON("/canvas/api/projects/"+uuid+"/environments", map[string]any{"unknown": "x"}).AssertStatus(422)
	env := u01bCall(app, app.other, "1").PostJSON("/canvas/api/projects/"+uuid+"/environments", map[string]any{"name": "staging"}).AssertStatus(201)
	if u01bCount(t, app, "environments", map[string]any{"uuid": u01bUUID(t, env), "name": "staging"}) != 1 {
		t.Fatal("the canvas did not create the environment")
	}
	// Another team's project takes no environment from Casey.
	u01bCall(app, app.other, "1").PostJSON("/canvas/api/projects/"+u01bForeignProj+"/environments", map[string]any{"name": "sneaky"}).AssertNotFound()
	if u01bCount(t, app, "environments", map[string]any{"name": "sneaky"}) != 0 {
		t.Fatal("an environment was created in another team's project")
	}
	// A member with read access only may not create either.
	u01bCall(app, app.member, "0").PostJSON("/canvas/api/projects", map[string]any{"name": "Nope"}).AssertForbidden()
	if u01bCount(t, app, "projects", map[string]any{"name": "Nope"}) != 0 {
		t.Fatal("a read-only member created a project")
	}
}

func TestTheCanvasCreatesApplicationsOfEveryGitAndDockerSource(t *testing.T) {
	app := u26App(t, nil)
	post := func(path string, extra map[string]any) *webtest.Response {
		return u01bCall(app, app.other, "1").PostJSON("/canvas/api/applications/"+path, u01bBase(extra))
	}
	row := func(uuid string) *models.Application {
		t.Helper()
		found, err := model.Query[models.Application]().WhereEq("uuid", uuid).First(app.client.Context())
		if err != nil {
			t.Fatalf("load application %s: %v", uuid, err)
		}

		return &found
	}

	settingsBefore := u01bCount(t, app, "application_settings", nil)

	// A public repository.
	public := post("public", map[string]any{
		"git_repository": "https://github.com/coollabsio/coolify-examples", "git_branch": "main",
		"build_pack": "railpack", "ports_exposes": "3000", "name": "examples-web",
	}).AssertStatus(201)
	application := row(u01bUUID(t, public))
	if application.Name != "examples-web" || application.BuildPack != "railpack" || application.GitBranch != "main" {
		t.Fatalf("public application = %+v", application)
	}
	if application.EnvironmentID != 2 || application.DestinationID == nil || *application.DestinationID != 2 {
		t.Fatalf("the application is in environment %d and destination %d, want 2 and 2", application.EnvironmentID, application.DestinationID)
	}
	// The fixture tables carry no primary key, so the new row shares id 1 with a
	// fixture application: count the settings rows instead of matching the id.
	if got := u01bCount(t, app, "application_settings", nil); got != settingsBefore+1 {
		t.Fatalf("application_settings = %d, want %d: the application has no settings row", got, settingsBefore+1)
	}

	// Validation: the repository, the build pack, and unknown fields.
	post("public", map[string]any{"git_branch": "main", "build_pack": "railpack", "ports_exposes": "3000"}).AssertStatus(422).
		AssertJSONPath("message", "Validation failed.")
	post("public", map[string]any{"git_repository": "https://github.com/a/b", "git_branch": "main", "build_pack": "nope", "ports_exposes": "3000"}).AssertStatus(422)

	// A docker image: the image, the tag, the port and the domain given at creation.
	image := post("dockerimage", map[string]any{
		"docker_registry_image_name": "ghcr.io/example/storefront-web", "docker_registry_image_tag": "1.4.2",
		"ports_exposes": "80", "domains": "https://shop.example.com", "autogenerate_domain": false,
	}).AssertStatus(201)
	dockerImage := row(u01bUUID(t, image))
	if dockerImage.BuildPack != "dockerimage" || dockerImage.DockerRegistryImageName == nil || *dockerImage.DockerRegistryImageName != "ghcr.io/example/storefront-web" {
		t.Fatalf("docker image application = %+v", dockerImage)
	}
	if dockerImage.FQDN == nil || *dockerImage.FQDN != "https://shop.example.com" {
		t.Fatalf("the domain given at creation was not stored: %+v", dockerImage.FQDN)
	}
	post("dockerimage", map[string]any{"docker_registry_image_tag": "latest", "ports_exposes": "80"}).AssertStatus(422)

	// A Dockerfile is sent in base64.
	dockerfile := "FROM nginx:alpine\nCOPY . /usr/share/nginx/html\n"
	built := post("dockerfile", map[string]any{
		"dockerfile": base64.StdEncoding.EncodeToString([]byte(dockerfile)), "ports_exposes": "80",
	}).AssertStatus(201)
	stored := row(u01bUUID(t, built))
	if stored.BuildPack != "dockerfile" || stored.Dockerfile == nil || *stored.Dockerfile != dockerfile {
		t.Fatalf("dockerfile application = %+v", stored)
	}
	post("dockerfile", map[string]any{"ports_exposes": "80"}).AssertStatus(422)

	// A private repository with a deploy key of the team.
	key := post("private-deploy-key", map[string]any{
		"private_key_uuid": "u23-key-2", "git_repository": "git@github.com:example/private.git", "git_branch": "main",
		"build_pack": "railpack", "ports_exposes": "3000",
	}).AssertStatus(201)
	row(u01bUUID(t, key))
	post("private-deploy-key", map[string]any{
		"private_key_uuid": "u23-key-1", "git_repository": "git@github.com:example/private.git", "git_branch": "main",
		"build_pack": "railpack", "ports_exposes": "3000",
	}).AssertStatus(404)

	// A GitHub app that does not exist for the team is refused.
	post("private-github-app", map[string]any{
		"github_app_uuid": "missing", "git_repository": "example/app", "git_branch": "main", "build_pack": "railpack", "ports_exposes": "3000",
	}).AssertNotFound()
}

func TestTheCanvasCreateEndpointsRefuseAnotherTeamAndAReadOnlyMember(t *testing.T) {
	app := u26App(t, nil)
	body := func(extra map[string]any) map[string]any {
		return u01bBase(extra)
	}
	image := map[string]any{"docker_registry_image_name": "nginx", "docker_registry_image_tag": "latest", "ports_exposes": "80"}
	before := u01bCount(t, app, "applications", nil)

	// The project, the environment and the server of another team do not exist for Casey.
	foreign := body(image)
	foreign["project_uuid"] = u01bForeignProj
	u01bCall(app, app.other, "1").PostJSON("/canvas/api/applications/dockerimage", foreign).AssertNotFound().AssertJSONPath("message", "Project not found.")
	foreign = body(image)
	foreign["environment_uuid"] = u01bForeignEnv
	u01bCall(app, app.other, "1").PostJSON("/canvas/api/applications/dockerimage", foreign).AssertNotFound().AssertJSONPath("message", "Environment not found.")
	foreign = body(image)
	foreign["server_uuid"] = u01bForeignSrv
	u01bCall(app, app.other, "1").PostJSON("/canvas/api/applications/dockerimage", foreign).AssertNotFound().AssertJSONPath("message", "Server not found.")

	// A member who holds read access only has no write ability on the canvas token.
	readOnly := map[string]any{
		"project_uuid": u01bForeignProj, "environment_uuid": u01bForeignEnv, "server_uuid": u01bForeignSrv,
		"docker_registry_image_name": "nginx", "docker_registry_image_tag": "latest", "ports_exposes": "80",
	}
	u01bCall(app, app.member, "0").PostJSON("/canvas/api/applications/dockerimage", readOnly).AssertForbidden().
		AssertJSONPath("message", "Missing required permissions: write")
	u01bCall(app, app.member, "0").PostJSON("/canvas/api/services", readOnly).AssertForbidden()
	u01bCall(app, app.member, "0").PostJSON("/canvas/api/databases/postgresql", readOnly).AssertForbidden()
	u01bCall(app, app.member, "0").PostJSON("/canvas/api/deploy", map[string]any{"uuid": "u26-application-1"}).AssertForbidden().
		AssertJSONPath("message", "Missing required permissions: deploy")

	// Granting write lifts the token ability, but applications stay with admins,
	// as on /api/v1 (A-07), so the member is still refused and nothing is created.
	u26GrantMember(t, app, `["read","write"]`)
	u01bCall(app, app.member, "0").PostJSON("/canvas/api/applications/dockerimage", readOnly).AssertForbidden().
		AssertJSONPath("message", "This action is unauthorized.")

	if got := u01bCount(t, app, "applications", nil); got != before {
		t.Fatalf("applications = %d, want %d: a refused request created one", got, before)
	}
}

func TestTheCanvasCreatesServicesAndDatabases(t *testing.T) {
	app := u26App(t, nil)
	compose := "services:\n  web:\n    image: nginx:alpine\n"

	service := u01bCall(app, app.other, "1").PostJSON("/canvas/api/services", u01bBase(map[string]any{
		"docker_compose_raw": base64.StdEncoding.EncodeToString([]byte(compose)), "name": "static-site",
	})).AssertStatus(201)
	if u01bCount(t, app, "services", map[string]any{"uuid": u01bUUID(t, service), "name": "static-site", "environment_id": 2}) != 1 {
		t.Fatal("the canvas did not create the compose service")
	}
	// Neither a template nor a compose file: refused.
	u01bCall(app, app.other, "1").PostJSON("/canvas/api/services", u01bBase(nil)).AssertStatus(422)
	foreign := u01bBase(map[string]any{"docker_compose_raw": base64.StdEncoding.EncodeToString([]byte(compose))})
	foreign["server_uuid"] = u01bForeignSrv
	u01bCall(app, app.other, "1").PostJSON("/canvas/api/services", foreign).AssertNotFound()

	tables := map[string]string{
		"postgresql": "standalone_postgresqls", "mysql": "standalone_mysqls", "mariadb": "standalone_mariadbs",
		"mongodb": "standalone_mongodbs", "redis": "standalone_redis", "keydb": "standalone_keydbs",
		"dragonfly": "standalone_dragonflies", "clickhouse": "standalone_clickhouses",
	}
	for engine, table := range tables {
		created := u01bCall(app, app.other, "1").PostJSON("/canvas/api/databases/"+engine, u01bBase(map[string]any{"name": engine + "-main"})).AssertStatus(201)
		if u01bCount(t, app, table, map[string]any{"uuid": u01bUUID(t, created), "name": engine + "-main", "environment_id": 2}) != 1 {
			t.Fatalf("the canvas did not create the %s database in %s", engine, table)
		}
	}
	// The database of the PostgreSQL step keeps the image of its dropdown.
	image := u01bCall(app, app.other, "1").PostJSON("/canvas/api/databases/postgresql", u01bBase(map[string]any{"image": "postgres:17-alpine"})).AssertStatus(201)
	if u01bCount(t, app, "standalone_postgresqls", map[string]any{"uuid": u01bUUID(t, image), "image": "postgres:17-alpine"}) != 1 {
		t.Fatal("the PostgreSQL image was not stored")
	}
	foreignDatabase := u01bBase(nil)
	foreignDatabase["project_uuid"] = u01bForeignProj
	u01bCall(app, app.other, "1").PostJSON("/canvas/api/databases/postgresql", foreignDatabase).AssertNotFound()
}

func TestTheCanvasSettingsStepsPatchTheCreatedResource(t *testing.T) {
	app := u26App(t, nil)
	created := u01bCall(app, app.other, "1").PostJSON("/canvas/api/applications/dockerimage", u01bBase(map[string]any{
		"docker_registry_image_name": "nginx", "docker_registry_image_tag": "latest", "ports_exposes": "80",
	})).AssertStatus(201)
	uuid := u01bUUID(t, created)

	u01bCall(app, app.other, "1").GetJSON("/canvas/api/applications/"+uuid).AssertOK().AssertJSONPath("uuid", uuid)
	u01bCall(app, app.other, "1").PatchJSON("/canvas/api/applications/"+uuid, map[string]any{"domains": "https://shop.example.com,https://www.example.com"}).AssertOK()
	application, err := db.Table("applications").WhereEq("uuid", uuid).First[models.Application](app.client.Context())
	if err != nil {
		t.Fatalf("load the application: %v", err)
	}
	if application.FQDN == nil || *application.FQDN != "https://shop.example.com,https://www.example.com" {
		t.Fatalf("domains = %v", application.FQDN)
	}

	// The variables of the step are created one by one.
	u01bCall(app, app.other, "1").PostJSON("/canvas/api/applications/"+uuid+"/envs", map[string]any{"value": "no key"}).AssertStatus(422)
	u01bCall(app, app.other, "1").PostJSON("/canvas/api/applications/"+uuid+"/envs", map[string]any{"key": "NODE_ENV", "value": "production"}).AssertStatus(201)
	u01bCall(app, app.other, "1").PostJSON("/canvas/api/applications/"+uuid+"/envs", map[string]any{"key": "NODE_ENV", "value": "again"}).AssertStatus(409)
	if u01bCount(t, app, "environment_variables", map[string]any{"resourceable_id": application.ID, "key": "NODE_ENV"}) == 0 {
		t.Fatal("the variable was not stored")
	}

	// The application of the other team is out of reach.
	u01bCall(app, app.other, "1").PatchJSON("/canvas/api/applications/u26-application-1", map[string]any{"domains": "https://evil.example.com"}).AssertNotFound()
	u01bCall(app, app.other, "1").PostJSON("/canvas/api/applications/u26-application-1/envs", map[string]any{"key": "A", "value": "b"}).AssertNotFound()
	u01bCall(app, app.other, "1").GetJSON("/canvas/api/deployments/missing-deployment").AssertNotFound()
	u01bCall(app, app.other, "1").PostJSON("/canvas/api/deploy", map[string]any{"uuid": "u26-application-1"}).AssertNotFound()
}

func TestTheDeployCanvasPageCarriesTheCanvasProps(t *testing.T) {
	app := u26App(t, nil)

	page := app.client.ActingAs(app.other).Get("/canvas").AssertOK().AssertInertia("DeployCanvas")
	page.AssertProp("teamId", float64(1)).AssertProp("canAddProjects", true)
	// A member with read access only sees no "New project" rows; the API checks again.
	app.client.ActingAs(app.member).Get("/canvas").AssertOK().AssertInertia("DeployCanvas").AssertProp("canAddProjects", false)
}
