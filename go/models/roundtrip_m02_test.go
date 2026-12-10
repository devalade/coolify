package models_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/bootstrap"
	"app/models"
	"app/tests/dbname"
)

// TestModelsRoundTripWithPHPM02 is the gate for M-02. It inserts the rows the
// PHP models write, reads them through the Go models, compares every cast
// value, updates them, creates rows through the Go models, and asks the PHP
// models to read all of it back.
func TestModelsRoundTripWithPHPM02(t *testing.T) {
	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the model round trip")
	}
	php, err := exec.LookPath("php")
	if err != nil {
		t.Skip("php is not on PATH")
	}
	autoload := phpAutoload()
	if autoload == "" {
		t.Skip("set COOLIFY_PHP_AUTOLOAD to the PHP app's vendor/autoload.php")
	}

	fixture := generateM02Rows(t, php, autoload)
	dsn := prepareM02Database(t, baseURL)

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_KEY":              fixture.AppKey,
		"DATABASE_URL":         dsn,
		"APP_ENV":              "testing",
		"APP_DEBUG":            "true",
		"BCRYPT_ROUNDS":        "4",
		"BROADCAST_CONNECTION": "discard",
		"CACHE_STORE":          "memory",
		"FEATURE_STORE":        "memory",
		"INERTIA_SSR":          "false",
		"MAIL_MAILER":          "log",
		"OTEL_SDK_DISABLED":    "true",
		"QUEUE_CONNECTION":     "sync",
		"SMS_SENDER":           "log",
		"WORKFLOW_STORE":       "memory",
	}))
	ctx := client.Context()

	insertM02Rows(t, ctx, fixture)
	assertM02Values(t, ctx, fixture)
	assertM02Relationships(t, ctx)
	assertM02Scopes(t, ctx)

	checks := updateM02Rows(t, ctx, fixture)
	createM02Rows(t, ctx, checks)
	assertM02ChangelogHelpers(t, ctx, checks)

	verifyM02WithPHP(t, php, autoload, dsn, fixture.AppKey, checks)
}

type m02Fixture struct {
	AppKey string              `json:"app_key"`
	Rows   map[string][]m02Row `json:"rows"`
}

type m02Row struct {
	ID    int64          `json:"id"`
	Raw   map[string]any `json:"raw"`
	Plain map[string]any `json:"plain"`
}

var m02Tables = []string{
	"projects",
	"project_settings",
	"environments",
	"tags",
	"stars",
	"resource_links",
	"user_changelog_reads",
}

func generateM02Rows(t *testing.T, php, autoload string) m02Fixture {
	t.Helper()

	output, err := exec.Command(php, "testdata/m02/generate_rows.php", autoload).Output()
	if err != nil {
		t.Fatalf("generate rows with PHP: %v", err)
	}

	var generated m02Fixture
	decoder := json.NewDecoder(bytes.NewReader(output))
	decoder.UseNumber()
	if err := decoder.Decode(&generated); err != nil {
		t.Fatalf("decode PHP rows: %v", err)
	}

	return generated
}

func prepareM02Database(t *testing.T, baseURL string) string {
	t.Helper()

	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_m02")

	adminURL := *base
	adminURL.Path = "/postgres"
	admin, err := db.Open(db.Config{URL: adminURL.String()}, postgres.Driver)
	if err != nil {
		t.Fatalf("open the Postgres server: %v", err)
	}
	defer admin.Close()

	adminCtx := admin.Context(context.Background())
	existing, err := db.Select[int](adminCtx, "select 1 from pg_database where datname = ?", name)
	if err != nil {
		t.Fatalf("list databases: %v", err)
	}
	if len(existing) == 0 {
		if _, err := db.Exec(adminCtx, "create database "+name); err != nil {
			t.Fatalf("create the %s database: %v", name, err)
		}
	}

	targetURL := *base
	targetURL.Path = "/" + name
	target, err := db.Open(db.Config{URL: targetURL.String()}, postgres.Driver)
	if err != nil {
		t.Fatalf("open the %s database: %v", name, err)
	}
	defer target.Close()

	dump, err := os.ReadFile("../../tests/Fixtures/schema/pgsql-schema.sql")
	if err != nil {
		t.Fatalf("read the PHP schema: %v", err)
	}

	ctx := target.Context(context.Background())
	for _, table := range append([]string{"users", "teams"}, m02Tables...) {
		if _, err := db.Exec(ctx, "drop table if exists "+table+" cascade"); err != nil {
			t.Fatalf("drop %s: %v", table, err)
		}

		ddl, err := createTableSQL(string(dump), table)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, ddl); err != nil {
			t.Fatalf("create %s: %v", table, err)
		}
	}

	// The PHP schema dump leaves the id defaults to its ALTER statements. The
	// Go models create rows, so the test database needs the same sequences.
	for _, table := range m02Tables {
		sequence := table + "_id_seq"
		if _, err := db.Exec(ctx, "create sequence if not exists "+sequence); err != nil {
			t.Fatalf("create %s: %v", sequence, err)
		}
		if _, err := db.Exec(ctx, "alter table "+table+" alter column id set default nextval('"+sequence+"')"); err != nil {
			t.Fatalf("set the %s default: %v", table, err)
		}
		if _, err := db.Exec(ctx, "select setval('"+sequence+"', 1000)"); err != nil {
			t.Fatalf("start %s above the fixture rows: %v", sequence, err)
		}
	}

	return targetURL.String()
}

func insertM02Rows(t *testing.T, ctx context.Context, fixture m02Fixture) {
	t.Helper()

	for _, table := range m02Tables {
		for _, spec := range fixture.Rows[table] {
			values := db.Values{}
			for column, value := range spec.Raw {
				values[column] = sqlValue(value)
			}
			if err := db.Table(table).Insert(ctx, values); err != nil {
				t.Fatalf("insert %s %d: %v", table, spec.ID, err)
			}
		}
	}

	if err := db.Table("users").Insert(ctx, db.Values{
		"id": 7, "name": "Ada Lovelace", "email": "ada@example.com",
	}); err != nil {
		t.Fatalf("insert the user scaffolding row: %v", err)
	}
	if err := db.Table("teams").Insert(ctx, db.Values{
		"id": 9, "name": "Analytical Engines Team",
	}); err != nil {
		t.Fatalf("insert the team scaffolding row: %v", err)
	}
}

func assertM02Values(t *testing.T, ctx context.Context, fixture m02Fixture) {
	t.Helper()

	for _, spec := range fixture.Rows["projects"] {
		project, err := model.Find[models.Project](ctx, spec.ID)
		if err != nil {
			t.Fatalf("read project %d: %v", spec.ID, err)
		}
		assertPlain(t, "projects", spec.Plain, &project)
	}

	for _, spec := range fixture.Rows["project_settings"] {
		setting, err := model.Find[models.ProjectSetting](ctx, spec.ID)
		if err != nil {
			t.Fatalf("read project setting %d: %v", spec.ID, err)
		}
		assertPlain(t, "project_settings", spec.Plain, &setting)
	}

	for _, spec := range fixture.Rows["environments"] {
		environment, err := model.Find[models.Environment](ctx, spec.ID)
		if err != nil {
			t.Fatalf("read environment %d: %v", spec.ID, err)
		}
		assertPlain(t, "environments", spec.Plain, &environment)
	}

	for _, spec := range fixture.Rows["tags"] {
		tag, err := model.Find[models.Tag](ctx, spec.ID)
		if err != nil {
			t.Fatalf("read tag %d: %v", spec.ID, err)
		}
		assertPlain(t, "tags", spec.Plain, &tag)
	}

	for _, spec := range fixture.Rows["stars"] {
		star, err := model.Find[models.Star](ctx, spec.ID)
		if err != nil {
			t.Fatalf("read star %d: %v", spec.ID, err)
		}
		assertPlain(t, "stars", spec.Plain, &star)
	}

	for _, spec := range fixture.Rows["resource_links"] {
		link, err := model.Find[models.ResourceLink](ctx, spec.ID)
		if err != nil {
			t.Fatalf("read resource link %d: %v", spec.ID, err)
		}
		assertPlain(t, "resource_links", spec.Plain, &link)
	}

	for _, spec := range fixture.Rows["user_changelog_reads"] {
		read, err := model.Find[models.UserChangelogRead](ctx, spec.ID)
		if err != nil {
			t.Fatalf("read changelog read %d: %v", spec.ID, err)
		}
		assertPlain(t, "user_changelog_reads", spec.Plain, &read)
	}
}

func assertM02Relationships(t *testing.T, ctx context.Context) {
	t.Helper()

	project, err := model.Query[models.Project]().With("team", "settings", "environments").Find(ctx, 21)
	if err != nil {
		t.Fatalf("load the project with its relationships: %v", err)
	}
	if project.Team == nil || project.Team.Name != "Analytical Engines Team" {
		t.Fatalf("the project's team is %+v", project.Team)
	}
	if project.Settings == nil || project.Settings.ProjectID != 21 {
		t.Fatalf("the project's settings are %+v", project.Settings)
	}
	if len(project.Environments) != 3 {
		t.Fatalf("the project has %d environments, want 3", len(project.Environments))
	}

	environment, err := model.Query[models.Environment]().With("project", "resource_links").Find(ctx, 31)
	if err != nil {
		t.Fatalf("load the environment with its relationships: %v", err)
	}
	if environment.Project == nil || environment.Project.Name != "Analytical Engine" {
		t.Fatalf("the environment's project is %+v", environment.Project)
	}
	if len(environment.ResourceLinks) != 1 || environment.ResourceLinks[0].ID != 61 {
		t.Fatalf("the environment's links are %+v", environment.ResourceLinks)
	}

	setting, err := model.Query[models.ProjectSetting]().With("project").Find(ctx, 23)
	if err != nil {
		t.Fatalf("load the project setting with its project: %v", err)
	}
	if setting.Project == nil || setting.Project.ID != 21 {
		t.Fatalf("the setting's project is %+v", setting.Project)
	}

	star, err := model.Query[models.Star]().With("user").Find(ctx, 51)
	if err != nil {
		t.Fatalf("load the star with its user: %v", err)
	}
	if star.User == nil || star.User.Email != "ada@example.com" {
		t.Fatalf("the star's user is %+v", star.User)
	}

	read, err := model.Query[models.UserChangelogRead]().With("user").Find(ctx, 71)
	if err != nil {
		t.Fatalf("load the changelog read with its user: %v", err)
	}
	if read.User == nil || read.User.ID != 7 {
		t.Fatalf("the changelog read's user is %+v", read.User)
	}
}

func assertM02Scopes(t *testing.T, ctx context.Context) {
	t.Helper()

	projects, err := models.ProjectsOfTeam(9).Get(ctx)
	if err != nil {
		t.Fatalf("list the team's projects: %v", err)
	}
	assertNames(t, "projects", projectNames(projects), []string{"Analytical Engine", "zeta Engine"})

	environments, err := models.EnvironmentsOfProject(21).Get(ctx)
	if err != nil {
		t.Fatalf("list the project's environments: %v", err)
	}
	assertNames(t, "environments", environmentNames(environments), []string{"development", "production - eu", "staging"})

	teamEnvironments, err := models.EnvironmentsOfTeam(9).Count(ctx)
	if err != nil {
		t.Fatalf("count the team's environments: %v", err)
	}
	if teamEnvironments != 4 {
		t.Fatalf("the team has %d environments, want 4", teamEnvironments)
	}

	tags, err := models.TagsOfTeam(9).Get(ctx)
	if err != nil {
		t.Fatalf("list the team's tags: %v", err)
	}
	tagNames := make([]string, 0, len(tags))
	for _, tag := range tags {
		tagNames = append(tagNames, tag.Name)
	}
	assertNames(t, "tags", tagNames, []string{"api", "backend"})

	for _, testCase := range []struct {
		first, second string
		want          int
	}{
		{"production", "staging", -1},
		{"staging", "development", -1},
		{"development", "qa", -1},
		{"Env 2", "env 10", -1},
		{"env10", "env9", 1},
		{"Production", "production", 0},
	} {
		got := models.CompareEnvironmentNames(testCase.first, testCase.second)
		if sign(got) != testCase.want {
			t.Errorf("CompareEnvironmentNames(%q, %q) = %d, want sign %d", testCase.first, testCase.second, got, testCase.want)
		}
	}
}

func projectNames(projects []models.Project) []string {
	names := make([]string, 0, len(projects))
	for _, project := range projects {
		names = append(names, project.Name)
	}

	return names
}

func environmentNames(environments []models.Environment) []string {
	names := make([]string, 0, len(environments))
	for _, environment := range environments {
		names = append(names, environment.Name)
	}

	return names
}

func assertNames(t *testing.T, label string, got, want []string) {
	t.Helper()

	if len(got) != len(want) {
		t.Fatalf("%s are %v, want %v", label, got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%s are %v, want %v", label, got, want)
		}
	}
}

func sign(value int) int {
	switch {
	case value < 0:
		return -1
	case value > 0:
		return 1
	default:
		return 0
	}
}

func updateM02Rows(t *testing.T, ctx context.Context, fixture m02Fixture) map[string][]m02Row {
	t.Helper()

	checks := map[string][]m02Row{}
	for table, rows := range fixture.Rows {
		for _, spec := range rows {
			checks[table] = append(checks[table], m02Row{ID: spec.ID, Plain: copyMap(spec.Plain)})
		}
	}

	project, err := model.Find[models.Project](ctx, 21)
	if err != nil {
		t.Fatalf("read the project: %v", err)
	}
	if err := model.Update(ctx, &project, db.Values{
		"name":            "<b>Renamed</b>",
		"description":     "<i>Renamed Desc</i>",
		"canvas_position": db.NewJSON[any](map[string]any{"x": 120, "y": 40}),
	}); err != nil {
		t.Fatalf("update the project: %v", err)
	}
	setM02Plain(t, checks, "projects", 21, map[string]any{
		"name":            "Renamed",
		"description":     "Renamed Desc",
		"canvas_position": map[string]any{"x": float64(120), "y": float64(40)},
	})

	environment, err := model.Find[models.Environment](ctx, 31)
	if err != nil {
		t.Fatalf("read the environment: %v", err)
	}
	if err := model.Update(ctx, &environment, db.Values{
		"name":        "STAGING / US ",
		"description": "<b>Env Desc</b>",
	}); err != nil {
		t.Fatalf("update the environment: %v", err)
	}
	setM02Plain(t, checks, "environments", 31, map[string]any{
		"name":        "staging - us",
		"description": "Env Desc",
	})

	tag, err := model.Find[models.Tag](ctx, 41)
	if err != nil {
		t.Fatalf("read the tag: %v", err)
	}
	if err := model.Update(ctx, &tag, db.Values{"name": "PROD Tools"}); err != nil {
		t.Fatalf("update the tag: %v", err)
	}
	setM02Plain(t, checks, "tags", 41, map[string]any{"name": "prod tools"})

	star, err := model.Find[models.Star](ctx, 51)
	if err != nil {
		t.Fatalf("read the star: %v", err)
	}
	if err := model.Update(ctx, &star, db.Values{"position": 5}); err != nil {
		t.Fatalf("update the star: %v", err)
	}
	setM02Plain(t, checks, "stars", 51, map[string]any{"position": float64(5)})

	link, err := model.Find[models.ResourceLink](ctx, 61)
	if err != nil {
		t.Fatalf("read the resource link: %v", err)
	}
	if err := model.Update(ctx, &link, db.Values{"label": "App -> Service v2"}); err != nil {
		t.Fatalf("update the resource link: %v", err)
	}
	setM02Plain(t, checks, "resource_links", 61, map[string]any{"label": "App -> Service v2"})

	return checks
}

var publicIDPattern = regexp.MustCompile(`^[a-z0-9]{24}$`)

func createM02Rows(t *testing.T, ctx context.Context, checks map[string][]m02Row) {
	t.Helper()

	project := models.Project{
		Name:        "<b>Go</b> Project",
		Description: stringPointer("<i>Desc</i>"),
		TeamID:      9,
	}
	if err := model.Create(ctx, &project); err != nil {
		t.Fatalf("create the project: %v", err)
	}
	if project.ID == 0 || !publicIDPattern.MatchString(project.UUID) {
		t.Fatalf("the created project is %+v", project)
	}
	if project.Name != "Go Project" || project.Description == nil || *project.Description != "Desc" {
		t.Fatalf("the created project is %+v", project)
	}
	checks["projects"] = append(checks["projects"], m02Row{ID: project.ID, Plain: map[string]any{
		"uuid":        project.UUID,
		"name":        "Go Project",
		"description": "Desc",
		"team_id":     float64(9),
	}})

	environment := models.Environment{Name: " Production / US ", ProjectID: project.ID}
	if err := model.Create(ctx, &environment); err != nil {
		t.Fatalf("create the environment: %v", err)
	}
	if environment.ID == 0 || !publicIDPattern.MatchString(environment.UUID) || environment.Name != "production - us" {
		t.Fatalf("the created environment is %+v", environment)
	}
	checks["environments"] = append(checks["environments"], m02Row{ID: environment.ID, Plain: map[string]any{
		"uuid":       environment.UUID,
		"name":       "production - us",
		"project_id": float64(project.ID),
	}})

	teamID := int64(9)
	tag := models.Tag{Name: "Frontend Tools", TeamID: &teamID}
	if err := model.Create(ctx, &tag); err != nil {
		t.Fatalf("create the tag: %v", err)
	}
	if tag.ID == 0 || !publicIDPattern.MatchString(tag.UUID) || tag.Name != "frontend tools" {
		t.Fatalf("the created tag is %+v", tag)
	}
	checks["tags"] = append(checks["tags"], m02Row{ID: tag.ID, Plain: map[string]any{
		"uuid":    tag.UUID,
		"name":    "frontend tools",
		"team_id": float64(9),
	}})

	link := models.ResourceLink{
		EnvironmentID: environment.ID,
		SourceType:    `App\Models\Application`,
		SourceID:      1,
		TargetType:    `App\Models\Service`,
		TargetID:      2,
		Label:         stringPointer("App -> Service"),
	}
	if err := model.Create(ctx, &link); err != nil {
		t.Fatalf("create the resource link: %v", err)
	}
	if link.ID == 0 || !publicIDPattern.MatchString(link.UUID) {
		t.Fatalf("the created resource link is %+v", link)
	}
	checks["resource_links"] = append(checks["resource_links"], m02Row{ID: link.ID, Plain: map[string]any{
		"uuid":           link.UUID,
		"environment_id": float64(environment.ID),
		"source_type":    `App\Models\Application`,
		"source_id":      float64(1),
		"target_type":    `App\Models\Service`,
		"target_id":      float64(2),
		"label":          "App -> Service",
	}})
}

func assertM02ChangelogHelpers(t *testing.T, ctx context.Context, checks map[string][]m02Row) {
	t.Helper()

	read, err := models.IsChangelogRead(ctx, 7, "v4.5.0")
	if err != nil || !read {
		t.Fatalf("v4.5.0 is read: %v, %v", read, err)
	}
	read, err = models.IsChangelogRead(ctx, 7, "v4.4.0")
	if err != nil || read {
		t.Fatalf("v4.4.0 is read: %v, %v", read, err)
	}

	if err := models.MarkChangelogRead(ctx, 7, "v4.4.0"); err != nil {
		t.Fatalf("mark v4.4.0 read: %v", err)
	}
	if err := models.MarkChangelogRead(ctx, 7, "v4.4.0"); err != nil {
		t.Fatalf("mark v4.4.0 read twice: %v", err)
	}

	identifiers, err := models.ChangelogReadIdentifiers(ctx, 7)
	if err != nil {
		t.Fatalf("list the read releases: %v", err)
	}
	if len(identifiers) != 2 {
		t.Fatalf("the read releases are %v", identifiers)
	}
	seen := map[string]bool{}
	for _, identifier := range identifiers {
		seen[identifier] = true
	}
	if !seen["v4.5.0"] || !seen["v4.4.0"] {
		t.Fatalf("the read releases are %v", identifiers)
	}

	marked, err := model.Query[models.UserChangelogRead]().
		WhereEq("user_id", 7).
		WhereEq("release_tag", "v4.4.0").
		First(ctx)
	if err != nil {
		t.Fatalf("read the marked release: %v", err)
	}
	checks["user_changelog_reads"] = append(checks["user_changelog_reads"], m02Row{ID: marked.ID, Plain: map[string]any{
		"user_id":     float64(7),
		"release_tag": "v4.4.0",
	}})
}

func setM02Plain(t *testing.T, checks map[string][]m02Row, table string, id int64, values map[string]any) {
	t.Helper()

	for i, spec := range checks[table] {
		if spec.ID != id {
			continue
		}
		for column, value := range values {
			spec.Plain[column] = value
		}
		checks[table][i] = spec

		return
	}

	t.Fatalf("no expected row for %s %d", table, id)
}

func verifyM02WithPHP(t *testing.T, php, autoload, dsn, appKey string, rows map[string][]m02Row) {
	t.Helper()

	parsed, err := url.Parse(dsn)
	if err != nil {
		t.Fatalf("parse the test database URL: %v", err)
	}
	password, _ := parsed.User.Password()
	port, _ := strconv.Atoi(parsed.Port())

	input, err := json.Marshal(map[string]any{
		"app_key": appKey,
		"database": map[string]any{
			"host":     parsed.Hostname(),
			"port":     port,
			"database": strings.TrimPrefix(parsed.Path, "/"),
			"username": parsed.User.Username(),
			"password": password,
		},
		"rows": rows,
	})
	if err != nil {
		t.Fatalf("encode the PHP verification input: %v", err)
	}

	command := exec.Command(php, "testdata/m02/verify_rows.php", autoload)
	command.Stdin = bytes.NewReader(input)

	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		t.Fatalf("PHP read the rows Go wrote: %v: %s", err, stderr.String())
	}
}

func stringPointer(value string) *string {
	return &value
}
