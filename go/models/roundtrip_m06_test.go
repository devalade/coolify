package models_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/bootstrap"
	"app/models"
	"app/tests/dbname"
)

// TestResourceModelsRoundTripWithPHPM06 is the gate for M-06. It inserts the
// rows the PHP models write for environment variables, shared variables, local
// volumes, and secret manager links, reads them through the Go models,
// compares their casts and accessors, updates them, creates rows through Go,
// and asks the PHP models to read all of it back.
func TestResourceModelsRoundTripWithPHPM06(t *testing.T) {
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

	fixture := generateM06Rows(t, php, autoload)
	dsn := prepareM06Database(t, baseURL)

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

	insertM06Rows(t, ctx, fixture)
	assertM06Values(t, ctx, fixture)
	assertM06Scopes(t, ctx)
	assertM06EnvironmentAccessors(t, ctx)
	assertM06VolumeAccessors(t, ctx)

	expected := updateM06Rows(t, ctx, fixture)
	createM06Rows(t, ctx, fixture, expected)

	verifyM06WithPHP(t, php, autoload, dsn, fixture.AppKey, expected)
}

type m06Fixture struct {
	AppKey  string              `json:"app_key"`
	Version string              `json:"version"`
	Rows    map[string][]m06Row `json:"rows"`
}

type m06Row struct {
	ID    int64          `json:"id"`
	Raw   map[string]any `json:"raw"`
	Plain map[string]any `json:"plain"`
}

var m06Tables = []string{
	"teams",
	"projects",
	"environments",
	"applications",
	"integration_tokens",
	"environment_variables",
	"shared_environment_variables",
	"local_file_volumes",
	"local_persistent_volumes",
	"secret_manager_links",
}

func generateM06Rows(t *testing.T, php, autoload string) m06Fixture {
	t.Helper()

	output, err := exec.Command(php, "testdata/m06/generate_rows.php", autoload).Output()
	if err != nil {
		t.Fatalf("generate rows with PHP: %v", err)
	}

	var generated m06Fixture
	decoder := json.NewDecoder(bytes.NewReader(output))
	decoder.UseNumber()
	if err := decoder.Decode(&generated); err != nil {
		t.Fatalf("decode PHP rows: %v", err)
	}

	return generated
}

func prepareM06Database(t *testing.T, baseURL string) string {
	t.Helper()

	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_m06")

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
	for i := len(m06Tables) - 1; i >= 0; i-- {
		table := m06Tables[i]
		if _, err := db.Exec(ctx, "drop table if exists "+table+" cascade"); err != nil {
			t.Fatalf("drop %s: %v", table, err)
		}

		ddl, err := m06CreateTableSQL(string(dump), table)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, ddl); err != nil {
			t.Fatalf("create %s: %v", table, err)
		}
	}

	for _, table := range m06Tables {
		sequence := table + "_id_seq"
		if _, err := db.Exec(ctx, "create sequence if not exists "+sequence); err != nil {
			t.Fatalf("create %s: %v", sequence, err)
		}
		if _, err := db.Exec(ctx, "alter table "+table+" alter column id set default nextval('"+sequence+"'::regclass)"); err != nil {
			t.Fatalf("set the %s default: %v", table, err)
		}
		if _, err := db.Exec(ctx, "select setval('"+sequence+"', 2000)"); err != nil {
			t.Fatalf("start %s above the fixture rows: %v", sequence, err)
		}
	}

	return targetURL.String()
}

func m06CreateTableSQL(dump, table string) (string, error) {
	marker := "CREATE TABLE public." + table + " ("
	start := strings.Index(dump, marker)
	if start < 0 {
		return "", fmt.Errorf("the PHP schema has no CREATE TABLE for %s", table)
	}

	rest := dump[start:]
	end := strings.Index(rest, "\n);")
	if with := strings.Index(rest, "\nWITH ("); with >= 0 && (end < 0 || with < end) {
		close := strings.Index(rest[with:], ");")
		if close < 0 {
			return "", fmt.Errorf("the CREATE TABLE for %s has no end", table)
		}

		return rest[:with+close+len(");")], nil
	}
	if end < 0 {
		return "", fmt.Errorf("the CREATE TABLE for %s has no end", table)
	}

	return rest[:end+len("\n);")], nil
}

func insertM06Rows(t *testing.T, ctx context.Context, fixture m06Fixture) {
	t.Helper()

	for _, table := range m06Tables {
		specs, ok := fixture.Rows[table]
		if !ok {
			t.Fatalf("the fixture has no %s rows", table)
		}
		for _, spec := range specs {
			values := db.Values{}
			for column, value := range spec.Raw {
				values[column] = sqlValue(value)
			}
			if err := db.Table(table).Insert(ctx, values); err != nil {
				t.Fatalf("insert %s %d: %v", table, spec.ID, err)
			}
		}
	}
}

func assertM06Values(t *testing.T, ctx context.Context, fixture m06Fixture) {
	t.Helper()

	for _, spec := range fixture.Rows["environment_variables"] {
		variable, err := model.Find[models.EnvironmentVariable](ctx, spec.ID)
		if err != nil {
			t.Fatalf("read environment variable %d: %v", spec.ID, err)
		}
		m06AssertEnvironmentVariable(t, spec, &variable)
	}

	for _, spec := range fixture.Rows["shared_environment_variables"] {
		variable, err := model.Find[models.SharedEnvironmentVariable](ctx, spec.ID)
		if err != nil {
			t.Fatalf("read shared environment variable %d: %v", spec.ID, err)
		}
		m06AssertPlain(t, "shared_environment_variables", spec.Plain, &variable)
	}

	for _, spec := range fixture.Rows["local_file_volumes"] {
		volume, err := model.Find[models.LocalFileVolume](ctx, spec.ID)
		if err != nil {
			t.Fatalf("read local file volume %d: %v", spec.ID, err)
		}
		m06AssertPlain(t, "local_file_volumes", spec.Plain, &volume)
	}

	for _, spec := range fixture.Rows["local_persistent_volumes"] {
		volume, err := model.Find[models.LocalPersistentVolume](ctx, spec.ID)
		if err != nil {
			t.Fatalf("read local persistent volume %d: %v", spec.ID, err)
		}
		m06AssertPlain(t, "local_persistent_volumes", spec.Plain, &volume)
	}

	for _, spec := range fixture.Rows["secret_manager_links"] {
		link, err := model.Find[models.SecretManagerLink](ctx, spec.ID)
		if err != nil {
			t.Fatalf("read secret manager link %d: %v", spec.ID, err)
		}
		m06AssertPlain(t, "secret_manager_links", spec.Plain, &link)
	}
}

// m06AssertEnvironmentVariable compares the columns and treats a NULL and an
// empty value as the same value, as the PHP accessor does.
func m06AssertEnvironmentVariable(t *testing.T, spec m06Row, variable *models.EnvironmentVariable) {
	t.Helper()

	plain := m06CopyMap(spec.Plain)
	wantValue, hasValue := plain["value"]
	delete(plain, "value")

	m06AssertPlain(t, "environment_variables", plain, variable)

	if hasValue {
		got := variable.PlainValue()
		if got != fmt.Sprint(m06NilAsEmpty(wantValue)) {
			t.Fatalf("environment_variables.%d.value is %q, want %v", spec.ID, got, wantValue)
		}
	}
}

func m06NilAsEmpty(value any) any {
	if value == nil {
		return ""
	}

	return value
}

func m06AssertPlain(t *testing.T, table string, plain map[string]any, stored any) {
	t.Helper()

	value := reflect.ValueOf(stored).Elem()
	for column, want := range plain {
		field, ok := m06FieldForColumn(value.Type(), column)
		if !ok {
			t.Fatalf("%s has no field for column %s", value.Type(), column)
		}
		m06AssertField(t, table+"."+column, value.FieldByIndex(field.Index), want)
	}
}

func m06FieldForColumn(typ reflect.Type, column string) (reflect.StructField, bool) {
	for i := 0; i < typ.NumField(); i++ {
		field := typ.Field(i)
		if field.Tag.Get("model") != "" {
			continue
		}
		name := field.Tag.Get("db")
		if comma := strings.Index(name, ","); comma >= 0 {
			name = name[:comma]
		}
		if name == "-" {
			continue
		}
		if name == "" {
			name = db.ColumnName(field.Name)
		}
		if name == column {
			return field, true
		}
	}

	return reflect.StructField{}, false
}

func m06AssertField(t *testing.T, label string, got reflect.Value, want any) {
	t.Helper()

	for got.Kind() == reflect.Pointer {
		if got.IsNil() {
			if want != nil {
				t.Fatalf("%s is NULL, want %v", label, want)
			}
			return
		}
		got = got.Elem()
	}
	if want == nil {
		t.Fatalf("%s is %v, want NULL", label, got.Interface())
	}

	if got.Kind() == reflect.Struct && strings.HasPrefix(got.Type().Name(), "Encrypted[") {
		got = got.FieldByName("Value")
		if got.Kind() == reflect.Interface {
			got = reflect.ValueOf(got.Interface())
		}
	}

	if got.Type() == reflect.TypeFor[time.Time]() {
		value := got.Interface().(time.Time)
		expected, ok := m06ParsePHPTimestamp(fmt.Sprint(want))
		if !ok {
			t.Fatalf("%s: expected value %v is not a timestamp", label, want)
		}
		if value.Format("2006-01-02 15:04:05") != expected.Format("2006-01-02 15:04:05") {
			t.Fatalf("%s is %s, want %v", label, value, want)
		}

		return
	}

	switch got.Kind() {
	case reflect.String:
		if got.String() != fmt.Sprint(want) {
			t.Fatalf("%s is %q, want %v", label, got.String(), want)
		}
	case reflect.Bool:
		boolean, ok := want.(bool)
		if !ok || got.Bool() != boolean {
			t.Fatalf("%s is %v, want %v", label, got.Bool(), want)
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		integer, ok := m06Int64(want)
		if !ok || got.Int() != integer {
			t.Fatalf("%s is %d, want %v", label, got.Int(), want)
		}
	default:
		gotJSON, err := json.Marshal(got.Interface())
		if err != nil {
			t.Fatalf("%s: %v", label, err)
		}
		wantJSON, err := json.Marshal(want)
		if err != nil {
			t.Fatalf("%s: %v", label, err)
		}

		var gotValue, wantValue any
		if err := json.Unmarshal(gotJSON, &gotValue); err != nil {
			t.Fatalf("%s: %v", label, err)
		}
		if err := json.Unmarshal(wantJSON, &wantValue); err != nil {
			t.Fatalf("%s: %v", label, err)
		}
		if !reflect.DeepEqual(gotValue, wantValue) {
			t.Fatalf("%s is %s, want %s", label, gotJSON, wantJSON)
		}
	}
}

func assertM06Scopes(t *testing.T, ctx context.Context) {
	t.Helper()

	team, err := models.SharedEnvironmentVariablesOfTeam(9).Get(ctx)
	if err != nil {
		t.Fatalf("list the team's shared variables: %v", err)
	}
	if keys := m06Keys(team); !reflect.DeepEqual(keys, []string{"DATABASE_PASSWORD", "LOCKED_SECRET", "PROJECT_TOKEN"}) {
		t.Fatalf("the team shared variables are %v", keys)
	}

	project, err := models.SharedEnvironmentVariablesOfType(models.SharedVariableTypeProject, 21).Get(ctx)
	if err != nil {
		t.Fatalf("list the project's shared variables: %v", err)
	}
	if keys := m06Keys(project); !reflect.DeepEqual(keys, []string{"PROJECT_TOKEN"}) {
		t.Fatalf("the project shared variables are %v", keys)
	}

	sameKey, err := models.EnvironmentVariablesForResourceKey(models.ApplicationMorphName, 101, false, "APP_NAME").Get(ctx)
	if err != nil || len(sameKey) != 1 || sameKey[0].ID != 501 {
		t.Fatalf("the APP_NAME variables are %v, %v", sameKey, err)
	}

	all, err := model.Query[models.EnvironmentVariable]().WhereEq("resourceable_id", 101).Get(ctx)
	if err != nil || len(all) != 10 {
		t.Fatalf("the application variables are %d, %v", len(all), err)
	}

	withoutControl, err := model.Query[models.EnvironmentVariable]().
		Scope(models.EnvironmentVariablesWithoutBuildpackControlVariables).
		WhereEq("resourceable_id", 101).
		Get(ctx)
	if err != nil || len(withoutControl) != 9 {
		t.Fatalf("the application variables without buildpack control are %d, %v", len(withoutControl), err)
	}

	withoutBuildOnly, err := model.Query[models.EnvironmentVariable]().
		Scope(models.EnvironmentVariablesWithoutBuildOnlyBuildpackControlVariables).
		WhereEq("resourceable_id", 101).
		Get(ctx)
	if err != nil || len(withoutBuildOnly) != 9 {
		t.Fatalf("the application variables without build-only control are %d, %v", len(withoutBuildOnly), err)
	}
}

func m06Keys(variables []models.SharedEnvironmentVariable) []string {
	keys := make([]string, 0, len(variables))
	for _, variable := range variables {
		keys = append(keys, variable.Key)
	}

	return keys
}

func assertM06EnvironmentAccessors(t *testing.T, ctx context.Context) {
	t.Helper()

	appName, err := model.Find[models.EnvironmentVariable](ctx, 501)
	if err != nil {
		t.Fatalf("read APP_NAME: %v", err)
	}
	if appName.IsGeneratedMagicVariable() || appName.IsBuildpackControl() || appName.IsCoolify() || appName.IsReallyRequired() {
		t.Fatalf("the APP_NAME flags are %+v", appName)
	}
	sharedReference, err := model.Find[models.EnvironmentVariable](ctx, 503)
	if err != nil {
		t.Fatalf("read SHARED_REF: %v", err)
	}
	value, err := sharedReference.RealValue(ctx, models.SharedVariableScope{EnvironmentID: 31, ProjectID: 21, TeamID: 9}, true)
	if err != nil || value != "s3cr3t" {
		t.Fatalf("SHARED_REF resolves to %q, %v", value, err)
	}

	lockedReference, err := model.Find[models.EnvironmentVariable](ctx, 507)
	if err != nil {
		t.Fatalf("read LOCKED_REF: %v", err)
	}
	value, err = lockedReference.RealValue(ctx, models.SharedVariableScope{EnvironmentID: 31, ProjectID: 21, TeamID: 9}, false)
	if err != nil || value != "{{team.LOCKED_SECRET}}" {
		t.Fatalf("a locked reference resolves to %q, %v", value, err)
	}
	value, err = lockedReference.RealValue(ctx, models.SharedVariableScope{EnvironmentID: 31, ProjectID: 21, TeamID: 9}, true)
	if err != nil || value != "locked-value" {
		t.Fatalf("the revealed locked reference resolves to %q, %v", value, err)
	}

	magic, err := model.Find[models.EnvironmentVariable](ctx, 504)
	if err != nil {
		t.Fatalf("read the magic variable: %v", err)
	}
	if !magic.IsGeneratedMagicVariable() || !magic.IsCoolify() {
		t.Fatalf("the magic variable flags are generated=%v coolify=%v", magic.IsGeneratedMagicVariable(), magic.IsCoolify())
	}

	buildpackControl, err := model.Find[models.EnvironmentVariable](ctx, 506)
	if err != nil {
		t.Fatalf("read the buildpack control variable: %v", err)
	}
	if !buildpackControl.IsBuildpackControl() || buildpackControl.IsGeneratedMagicVariable() {
		t.Fatalf("the buildpack control flags are control=%v generated=%v", buildpackControl.IsBuildpackControl(), buildpackControl.IsGeneratedMagicVariable())
	}

	requiredEmpty, err := model.Find[models.EnvironmentVariable](ctx, 508)
	if err != nil {
		t.Fatalf("read the required empty variable: %v", err)
	}
	if !requiredEmpty.IsReallyRequired() {
		t.Fatal("a required variable without a value is not really required")
	}

	reference, err := model.Find[models.EnvironmentVariable](ctx, 509)
	if err != nil {
		t.Fatalf("read REF: %v", err)
	}
	resolved, err := reference.ResolveReferencedValue(ctx)
	if err != nil || resolved != "Storefront" {
		t.Fatalf("REF resolves to %q, %v", resolved, err)
	}

	legacyNull, err := model.Find[models.EnvironmentVariable](ctx, 511)
	if err != nil {
		t.Fatalf("read the legacy NULL variable: %v", err)
	}
	if !legacyNull.PreservesLegacyComposeNull() {
		t.Fatal("a legacy NULL variable does not preserve its NULL")
	}

	referenceValue := "{{team.KEY}}"
	if !models.IsSharedVariableReference(&referenceValue) {
		t.Fatal("a team reference is not a shared reference")
	}
	plain := "plain"
	if models.IsSharedVariableReference(&plain) {
		t.Fatal("a plain value is a shared reference")
	}
}

func assertM06VolumeAccessors(t *testing.T, ctx context.Context) {
	t.Helper()

	file, err := model.Find[models.LocalFileVolume](ctx, 701)
	if err != nil {
		t.Fatalf("read the file volume: %v", err)
	}
	workdir := "/data/coolify/applications/applicationpublicid0101"
	if got := file.ResolvedFsPath(workdir); got != workdir+"/config/app.conf" {
		t.Fatalf("the file path is %q", got)
	}
	if copy := file.ForPullRequest(7); copy.ResolvedFsPath(workdir) != workdir+"/config/app.conf-pr-7" {
		t.Fatalf("the preview file path is %q", copy.ResolvedFsPath(workdir))
	}
	if !file.HasContentToWrite() || file.IsBinary() || file.IsTooLarge() || file.IsForPullRequest() {
		t.Fatalf("the file flags are write=%v binary=%v large=%v preview=%v",
			file.HasContentToWrite(), file.IsBinary(), file.IsTooLarge(), file.IsForPullRequest())
	}

	directory, err := model.Find[models.LocalFileVolume](ctx, 702)
	if err != nil {
		t.Fatalf("read the directory volume: %v", err)
	}
	if directory.ResolvedFsPath(workdir) != "/etc/ssl" || directory.HasContentToWrite() {
		t.Fatalf("the directory path is %q, write=%v", directory.ResolvedFsPath(workdir), directory.HasContentToWrite())
	}

	persistent, err := model.Find[models.LocalPersistentVolume](ctx, 801)
	if err != nil {
		t.Fatalf("read the persistent volume: %v", err)
	}
	if duplicate, err := persistent.HasDuplicateName(ctx); err != nil || !duplicate {
		t.Fatalf("the duplicate name flag is %v, %v", duplicate, err)
	}
	uploads, err := model.Find[models.LocalPersistentVolume](ctx, 802)
	if err != nil {
		t.Fatalf("read the uploads volume: %v", err)
	}
	if duplicate, err := uploads.HasDuplicateName(ctx); err != nil || duplicate {
		t.Fatalf("the uploads duplicate name flag is %v, %v", duplicate, err)
	}
	if persistent.IsServiceResource() {
		t.Fatal("an application volume is a service resource")
	}
	application, err := model.Find[models.Application](ctx, 101)
	if err != nil {
		t.Fatalf("read the application: %v", err)
	}
	if persistent.IsDockerComposeResource(&application) {
		t.Fatal("a volume of a Nixpacks application is a Compose resource")
	}
	compose, err := model.Find[models.Application](ctx, 102)
	if err != nil {
		t.Fatalf("read the Compose application: %v", err)
	}
	if !persistent.IsDockerComposeResource(&compose) {
		t.Fatal("a Compose application volume is not a Compose resource")
	}

	link, err := model.Query[models.SecretManagerLink]().With("integration_token").Find(ctx, 1001)
	if err != nil {
		t.Fatalf("read the secret manager link: %v", err)
	}
	if summary := link.SourceSummary(); summary != "shop/dev" {
		t.Fatalf("the secret manager summary is %q", summary)
	}
	if link.IntegrationToken == nil || link.IntegrationToken.Provider != models.IntegrationProviderDoppler {
		t.Fatalf("the secret manager token is %+v", link.IntegrationToken)
	}
}

func updateM06Rows(t *testing.T, ctx context.Context, fixture m06Fixture) map[string][]m06Row {
	t.Helper()

	expected := map[string][]m06Row{}
	for _, table := range []string{"environment_variables", "shared_environment_variables", "local_file_volumes", "local_persistent_volumes", "secret_manager_links"} {
		for _, spec := range fixture.Rows[table] {
			expected[table] = append(expected[table], m06Row{ID: spec.ID, Plain: m06CopyMap(spec.Plain)})
		}
	}

	variable, err := model.Find[models.EnvironmentVariable](ctx, 501)
	if err != nil {
		t.Fatalf("read APP_NAME: %v", err)
	}
	if err := model.Update(ctx, &variable, db.Values{
		"value":         "  Updated Storefront  \n",
		"is_shown_once": true,
	}); err != nil {
		t.Fatalf("update APP_NAME: %v", err)
	}
	updatedVariable, err := model.Find[models.EnvironmentVariable](ctx, 501)
	if err != nil {
		t.Fatalf("read the updated APP_NAME: %v", err)
	}
	if err := model.Update(ctx, &updatedVariable, db.Values{"is_shown_once": false}); err != nil {
		t.Fatalf("unlock APP_NAME: %v", err)
	}
	updatedVariable, err = model.Find[models.EnvironmentVariable](ctx, 501)
	if err != nil {
		t.Fatalf("read the unlocked APP_NAME: %v", err)
	}
	if !updatedVariable.IsShownOnce {
		t.Fatal("a lock was removed by an update that set is_shown_once to false")
	}
	m06SetPlain(t, expected, "environment_variables", 501, map[string]any{
		"value":         "  Updated Storefront  ",
		"is_shown_once": true,
		"updated_at":    m06PHPTime(*updatedVariable.UpdatedAt),
	})

	sharedReference, err := model.Find[models.EnvironmentVariable](ctx, 503)
	if err != nil {
		t.Fatalf("read SHARED_REF: %v", err)
	}
	if err := model.Update(ctx, &sharedReference, db.Values{"value": "plain now"}); err != nil {
		t.Fatalf("update SHARED_REF: %v", err)
	}
	updatedReference, err := model.Find[models.EnvironmentVariable](ctx, 503)
	if err != nil {
		t.Fatalf("read the updated SHARED_REF: %v", err)
	}
	if updatedReference.IsShared {
		t.Fatal("a value that no longer references a shared variable is still shared")
	}
	m06SetPlain(t, expected, "environment_variables", 503, map[string]any{
		"value":      "plain now",
		"is_shared":  false,
		"updated_at": m06PHPTime(*updatedReference.UpdatedAt),
	})

	shared, err := model.Find[models.SharedEnvironmentVariable](ctx, 602)
	if err != nil {
		t.Fatalf("read the project variables: %v", err)
	}
	if err := model.Update(ctx, &shared, db.Values{"value": "rotated"}); err != nil {
		t.Fatalf("update the project variable: %v", err)
	}
	updatedShared, err := model.Find[models.SharedEnvironmentVariable](ctx, 602)
	if err != nil {
		t.Fatalf("read the updated project variable: %v", err)
	}
	m06SetPlain(t, expected, "shared_environment_variables", 602, map[string]any{
		"value":      "rotated",
		"updated_at": m06PHPTime(*updatedShared.UpdatedAt),
	})

	file, err := model.Find[models.LocalFileVolume](ctx, 701)
	if err != nil {
		t.Fatalf("read the file volume: %v", err)
	}
	if err := model.Update(ctx, &file, db.Values{"fs_path": "/opt/app.conf"}); err != nil {
		t.Fatalf("update the file volume: %v", err)
	}
	updatedFile, err := model.Find[models.LocalFileVolume](ctx, 701)
	if err != nil {
		t.Fatalf("read the updated file volume: %v", err)
	}
	m06SetPlain(t, expected, "local_file_volumes", 701, map[string]any{
		"fs_path":      "/opt/app.conf",
		"fs_path_hash": m06PathHash("/opt/app.conf"),
		"updated_at":   m06PHPTime(*updatedFile.UpdatedAt),
	})

	persistent, err := model.Find[models.LocalPersistentVolume](ctx, 801)
	if err != nil {
		t.Fatalf("read the persistent volume: %v", err)
	}
	hostPath := "srv/host"
	if err := model.Update(ctx, &persistent, db.Values{
		"name":       "  data 2  ",
		"mount_path": "srv/data",
		"host_path":  hostPath,
	}); err != nil {
		t.Fatalf("update the persistent volume: %v", err)
	}
	updatedPersistent, err := model.Find[models.LocalPersistentVolume](ctx, 801)
	if err != nil {
		t.Fatalf("read the updated persistent volume: %v", err)
	}
	m06SetPlain(t, expected, "local_persistent_volumes", 801, map[string]any{
		"name":       "  data 2  ",
		"mount_path": "/srv/data",
		"host_path":  "/srv/host",
		"updated_at": m06PHPTime(*updatedPersistent.UpdatedAt),
	})

	link, err := model.Find[models.SecretManagerLink](ctx, 1001)
	if err != nil {
		t.Fatalf("read the secret manager link: %v", err)
	}
	if err := model.Update(ctx, &link, db.Values{"settings": db.NewJSON[any](map[string]any{"project": "shop", "config": "prod"})}); err != nil {
		t.Fatalf("update the secret manager link: %v", err)
	}
	updatedLink, err := model.Find[models.SecretManagerLink](ctx, 1001)
	if err != nil {
		t.Fatalf("read the updated secret manager link: %v", err)
	}
	m06SetPlain(t, expected, "secret_manager_links", 1001, map[string]any{
		"settings":   map[string]any{"project": "shop", "config": "prod"},
		"updated_at": m06PHPTime(*updatedLink.UpdatedAt),
	})

	return expected
}

func createM06Rows(t *testing.T, ctx context.Context, fixture m06Fixture, expected map[string][]m06Row) {
	t.Helper()

	applicationType := models.ApplicationMorphName
	applicationID := int64(101)

	variable := models.EnvironmentVariable{
		Key:              "GO_ADDED",
		Value:            &crypt.Encrypted[string]{Value: "added\n"},
		ResourceableType: &applicationType,
		ResourceableID:   &applicationID,
		IsRuntime:        true,
		IsBuildtime:      true,
	}
	if err := model.Create(ctx, &variable); err != nil {
		t.Fatalf("create the environment variable: %v", err)
	}
	if variable.UUID == "" || variable.Version != fixture.Version || variable.IsShared {
		t.Fatalf("the created variable hooks did not run: %+v", variable)
	}
	m06AppendPlain(t, expected, "environment_variables", variable.ID, map[string]any{
		"key":               "GO_ADDED",
		"value":             "added",
		"uuid":              variable.UUID,
		"version":           fixture.Version,
		"is_preview":        false,
		"is_shared":         false,
		"is_runtime":        true,
		"is_buildtime":      true,
		"resourceable_type": models.ApplicationMorphName,
		"resourceable_id":   int64(101),
	})

	preview, err := model.Query[models.EnvironmentVariable]().
		WhereEq("key", "GO_ADDED").
		WhereEq("resourceable_id", 101).
		WhereEq("is_preview", true).
		First(ctx)
	if err != nil {
		t.Fatalf("read the created preview variable: %v", err)
	}
	m06AppendPlain(t, expected, "environment_variables", preview.ID, map[string]any{
		"key":               "GO_ADDED",
		"value":             "added",
		"uuid":              preview.UUID,
		"version":           fixture.Version,
		"is_preview":        true,
		"is_shared":         false,
		"is_runtime":        true,
		"is_buildtime":      true,
		"resourceable_type": models.ApplicationMorphName,
		"resourceable_id":   int64(101),
	})

	shared := models.SharedEnvironmentVariable{
		Key:    " GO_SHARED ",
		Value:  crypt.NewEncrypted("shared value"),
		Type:   models.SharedVariableTypeTeam,
		TeamID: 9,
	}
	if err := model.Create(ctx, &shared); err != nil {
		t.Fatalf("create the shared variable: %v", err)
	}
	m06AppendPlain(t, expected, "shared_environment_variables", shared.ID, map[string]any{
		"key":     "GO_SHARED",
		"value":   "shared value",
		"type":    "team",
		"team_id": int64(9),
	})

	file := models.LocalFileVolume{
		FsPath:       "config/go.conf",
		MountPath:    m06StringPointer("/etc/go.conf"),
		Content:      &crypt.Encrypted[string]{Value: "hello"},
		ResourceType: &applicationType,
		ResourceID:   &applicationID,
	}
	if err := model.Create(ctx, &file); err != nil {
		t.Fatalf("create the file volume: %v", err)
	}
	if file.UUID == "" {
		t.Fatal("the created file volume has no public id")
	}
	m06AppendPlain(t, expected, "local_file_volumes", file.ID, map[string]any{
		"uuid":                      file.UUID,
		"fs_path":                   "config/go.conf",
		"fs_path_hash":              m06PathHash("config/go.conf"),
		"mount_path":                "/etc/go.conf",
		"content":                   "hello",
		"resource_type":             models.ApplicationMorphName,
		"resource_id":               int64(101),
		"is_directory":              false,
		"is_host_file":              false,
		"is_based_on_git":           false,
		"is_preview_suffix_enabled": true,
	})

	persistent := models.LocalPersistentVolume{
		Name:         "  go-data  ",
		MountPath:    "go/data",
		HostPath:     m06StringPointer("go/host"),
		ResourceType: &applicationType,
		ResourceID:   &applicationID,
	}
	if err := model.Create(ctx, &persistent); err != nil {
		t.Fatalf("create the persistent volume: %v", err)
	}
	m06AppendPlain(t, expected, "local_persistent_volumes", persistent.ID, map[string]any{
		"uuid":                           persistent.UUID,
		"name":                           "  go-data  ",
		"mount_path":                     "/go/data",
		"host_path":                      "/go/host",
		"resource_type":                  models.ApplicationMorphName,
		"resource_id":                    int64(101),
		"is_preview_suffix_enabled":      true,
		"ignores_compose_driver_options": false,
	})

	settings := db.NewJSON[any](map[string]any{"path": "secret/go"})
	link := models.SecretManagerLink{
		ResourceableType:   models.ApplicationMorphName,
		ResourceableID:     101,
		IntegrationTokenID: 901,
		Settings:           &settings,
	}
	if err := model.Create(ctx, &link); err != nil {
		t.Fatalf("create the secret manager link: %v", err)
	}
	m06AppendPlain(t, expected, "secret_manager_links", link.ID, map[string]any{
		"uuid":                 link.UUID,
		"resourceable_type":    models.ApplicationMorphName,
		"resourceable_id":      int64(101),
		"integration_token_id": int64(901),
		"settings":             map[string]any{"path": "secret/go"},
	})
}

func m06SetPlain(t *testing.T, expected map[string][]m06Row, table string, id int64, values map[string]any) {
	t.Helper()

	for i := range expected[table] {
		if expected[table][i].ID != id {
			continue
		}
		for column, value := range values {
			expected[table][i].Plain[column] = value
		}

		return
	}

	t.Fatalf("no expected row for %s %d", table, id)
}

func m06AppendPlain(t *testing.T, expected map[string][]m06Row, table string, id int64, values map[string]any) {
	t.Helper()

	for i := range expected[table] {
		if expected[table][i].ID == id {
			for column, value := range values {
				expected[table][i].Plain[column] = value
			}

			return
		}
	}
	expected[table] = append(expected[table], m06Row{ID: id, Plain: values})
}

func m06CopyMap(values map[string]any) map[string]any {
	copied := make(map[string]any, len(values))
	for key, value := range values {
		copied[key] = value
	}

	return copied
}

func m06PathHash(path string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(path)))
}

func m06StringPointer(value string) *string {
	return &value
}

func verifyM06WithPHP(t *testing.T, php, autoload, dsn, appKey string, rows map[string][]m06Row) {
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

	command := exec.Command(php, "testdata/m06/verify_rows.php", autoload)
	command.Stdin = bytes.NewReader(input)

	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		t.Fatalf("PHP read the rows Go wrote: %v: %s", err, stderr.String())
	}
}

func m06Int64(value any) (int64, bool) {
	switch value := value.(type) {
	case int:
		return int64(value), true
	case int32:
		return int64(value), true
	case int64:
		return value, true
	case json.Number:
		integer, err := value.Int64()
		return integer, err == nil
	case float64:
		return int64(value), true
	}

	return 0, false
}

func m06ParsePHPTimestamp(value string) (time.Time, bool) {
	if parsed, err := time.Parse(time.RFC3339Nano, value); err == nil {
		return parsed.UTC(), true
	}
	if parsed, err := time.Parse("2006-01-02 15:04:05", value); err == nil {
		return parsed, true
	}

	return time.Time{}, false
}

func m06PHPTime(value time.Time) string {
	return value.UTC().Format("2006-01-02T15:04:05.000000Z")
}
