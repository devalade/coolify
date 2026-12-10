package models_test

import (
	"bytes"
	"context"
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
	"go.laravel.com/str"

	"app/bootstrap"
	"app/models"
	"app/tests/dbname"
)

// TestModelsRoundTripWithPHP is the gate for M-01. It inserts the rows the PHP
// models write, reads them through the Go models, compares every cast value,
// updates them, and asks the PHP models to read the rows Go wrote back.
func TestModelsRoundTripWithPHP(t *testing.T) {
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

	fixture := generateRows(t, php, autoload)
	dsn := prepareDatabase(t, baseURL)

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

	insertRows(t, ctx, fixture)
	assertValues(t, ctx, fixture)
	assertRelationships(t, ctx)
	expected := updateRows(t, ctx, fixture)

	verifyWithPHP(t, php, autoload, dsn, fixture.AppKey, expected)
}

type fixture struct {
	AppKey string         `json:"app_key"`
	Rows   map[string]row `json:"rows"`
}

type row struct {
	ID    int64          `json:"id"`
	Raw   map[string]any `json:"raw"`
	Plain map[string]any `json:"plain"`
}

func generateRows(t *testing.T, php, autoload string) fixture {
	t.Helper()

	output, err := exec.Command(php, "testdata/generate_rows.php", autoload).Output()
	if err != nil {
		t.Fatalf("generate rows with PHP: %v", err)
	}

	var generated fixture
	decoder := json.NewDecoder(bytes.NewReader(output))
	decoder.UseNumber()
	if err := decoder.Decode(&generated); err != nil {
		t.Fatalf("decode PHP rows: %v", err)
	}

	return generated
}

func prepareDatabase(t *testing.T, baseURL string) string {
	t.Helper()

	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_m01")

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
	for _, table := range []string{"users", "teams", "team_user", "team_invitations", "personal_access_tokens", "instance_settings"} {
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

	return targetURL.String()
}

func createTableSQL(dump, table string) (string, error) {
	marker := "CREATE TABLE public." + table + " ("
	start := strings.Index(dump, marker)
	if start < 0 {
		return "", fmt.Errorf("the PHP schema has no CREATE TABLE for %s", table)
	}

	rest := dump[start:]
	end := strings.Index(rest, "\n);")
	if end < 0 {
		return "", fmt.Errorf("the CREATE TABLE for %s has no end", table)
	}

	return rest[:end+len("\n);")], nil
}

func insertRows(t *testing.T, ctx context.Context, fixture fixture) {
	t.Helper()

	for _, table := range []string{"users", "teams", "team_user", "team_invitations", "personal_access_tokens", "instance_settings"} {
		values := db.Values{}
		for column, value := range fixture.Rows[table].Raw {
			values[column] = sqlValue(value)
		}
		if err := db.Table(table).Insert(ctx, values); err != nil {
			t.Fatalf("insert %s: %v", table, err)
		}
	}

	other := db.Values{
		"id":             6,
		"tokenable_type": "App\\Models\\Team",
		"tokenable_id":   7,
		"name":           "Team token",
		"token":          models.HashToken("team-secret"),
		"team_id":        "9",
	}
	if err := db.Table("personal_access_tokens").Insert(ctx, other); err != nil {
		t.Fatalf("insert the other token: %v", err)
	}
}

func sqlValue(value any) any {
	number, ok := value.(json.Number)
	if !ok {
		return value
	}
	if integer, err := number.Int64(); err == nil {
		return integer
	}
	if decimal, err := number.Float64(); err == nil {
		return decimal
	}

	return number.String()
}

func asInt64(value any) (int64, bool) {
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

func assertValues(t *testing.T, ctx context.Context, fixture fixture) {
	t.Helper()

	user, err := model.Find[models.User](ctx, fixture.Rows["users"].ID)
	if err != nil {
		t.Fatalf("read the user: %v", err)
	}
	assertPlain(t, "users", fixture.Rows["users"].Plain, &user)

	team, err := model.Find[models.Team](ctx, fixture.Rows["teams"].ID)
	if err != nil {
		t.Fatalf("read the team: %v", err)
	}
	assertPlain(t, "teams", fixture.Rows["teams"].Plain, &team)

	invitation, err := model.Find[models.TeamInvitation](ctx, fixture.Rows["team_invitations"].ID)
	if err != nil {
		t.Fatalf("read the invitation: %v", err)
	}
	assertPlain(t, "team_invitations", fixture.Rows["team_invitations"].Plain, &invitation)

	token, err := model.Find[models.PersonalAccessToken](ctx, fixture.Rows["personal_access_tokens"].ID)
	if err != nil {
		t.Fatalf("read the token: %v", err)
	}
	assertPlain(t, "personal_access_tokens", fixture.Rows["personal_access_tokens"].Plain, &token)

	settings, err := models.InstanceSettingsFor(ctx)
	if err != nil {
		t.Fatalf("read the instance settings: %v", err)
	}
	assertPlain(t, "instance_settings", fixture.Rows["instance_settings"].Plain, settings)
}

func assertPlain(t *testing.T, table string, plain map[string]any, stored any) {
	t.Helper()

	value := reflect.ValueOf(stored).Elem()
	for column, want := range plain {
		field, ok := fieldForColumn(value.Type(), column)
		if !ok {
			t.Fatalf("%s has no field for column %s", value.Type(), column)
		}
		assertField(t, table+"."+column, value.FieldByIndex(field.Index), want)
	}
}

func fieldForColumn(typ reflect.Type, column string) (reflect.StructField, bool) {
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
			name = str.Snake(field.Name)
		}
		if name == column {
			return field, true
		}
	}

	return reflect.StructField{}, false
}

func assertField(t *testing.T, label string, got reflect.Value, want any) {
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

	if got.Type() == reflect.TypeFor[crypt.Encrypted[string]]() {
		got = got.FieldByName("Value")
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
		integer, ok := asInt64(want)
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

func assertRelationships(t *testing.T, ctx context.Context) {
	t.Helper()

	user, err := model.Query[models.User]().With("teams").Find(ctx, 7)
	if err != nil {
		t.Fatalf("load the user's teams: %v", err)
	}
	if len(user.Teams) != 1 {
		t.Fatalf("the user has %d teams, want 1", len(user.Teams))
	}
	if user.Teams[0].Name != "Analytical Engines Team" || user.Teams[0].Join.Role != models.RoleOwner {
		t.Fatalf("the user's team is %+v", user.Teams[0])
	}

	team, err := model.Query[models.Team]().With("members").Find(ctx, 9)
	if err != nil {
		t.Fatalf("load the team's members: %v", err)
	}
	if len(team.Members) != 1 || team.Members[0].Email != "ada@example.com" {
		t.Fatalf("the team's members are %+v", team.Members)
	}

	role, err := user.RoleInTeam(ctx, 9)
	if err != nil || role != models.RoleOwner {
		t.Fatalf("the user's role is %q, %v", role, err)
	}

	tokens, err := model.Related[models.PersonalAccessToken](&user, "tokens").Get(ctx)
	if err != nil {
		t.Fatalf("load the user's tokens: %v", err)
	}
	if len(tokens) != 1 || tokens[0].Name != "Deploy token" {
		t.Fatalf("the user's tokens are %+v", tokens)
	}

	invitation, err := model.Find[models.TeamInvitation](ctx, 3)
	if err != nil {
		t.Fatalf("read the invitation: %v", err)
	}
	if invitation.PlainLink() != "https://coolify.example.com/invitations/invitationpublicid12345" {
		t.Fatalf("the invitation link is %q", invitation.PlainLink())
	}
	if !invitation.HasExpired(time.Date(2026, time.December, 7, 0, 0, 0, 0, time.UTC), 3) {
		t.Fatal("an invitation from 2026-11-30 has not expired after 3 days")
	}
}

func updateRows(t *testing.T, ctx context.Context, fixture fixture) map[string]row {
	t.Helper()

	expected := map[string]row{}
	for table, spec := range fixture.Rows {
		expected[table] = row{ID: spec.ID, Plain: copyMap(spec.Plain)}
	}

	user, err := model.Find[models.User](ctx, 7)
	if err != nil {
		t.Fatalf("read the user: %v", err)
	}
	if err := model.Update(ctx, &user, db.Values{
		"name":                 "Grace Hopper",
		"email":                "GRACE@Example.COM",
		"force_password_reset": false,
		"marketing_emails":     true,
		"current_team_id":      77,
	}); err != nil {
		t.Fatalf("update the user: %v", err)
	}
	setPlain(t, expected, "users", map[string]any{
		"name":                 "Grace Hopper",
		"email":                "grace@example.com",
		"force_password_reset": false,
		"marketing_emails":     true,
		"current_team_id":      77,
	})

	team, err := model.Find[models.Team](ctx, 9)
	if err != nil {
		t.Fatalf("read the team: %v", err)
	}
	if err := model.Update(ctx, &team, db.Values{
		"name":                       "Renamed Team",
		"description":                "Renamed in Go",
		"personal_team":              false,
		"custom_server_limit":        9,
		"scan_images_on_new_servers": false,
	}); err != nil {
		t.Fatalf("update the team: %v", err)
	}
	setPlain(t, expected, "teams", map[string]any{
		"name":                       "Renamed Team",
		"description":                "Renamed in Go",
		"personal_team":              false,
		"custom_server_limit":        9,
		"scan_images_on_new_servers": false,
	})

	if err := model.UpdateJoinRow(ctx, &team, "members", user.ID, db.Values{"role": models.RoleAdmin}); err != nil {
		t.Fatalf("update the membership: %v", err)
	}
	setPlain(t, expected, "team_user", map[string]any{"role": "admin"})

	invitation, err := model.Find[models.TeamInvitation](ctx, 3)
	if err != nil {
		t.Fatalf("read the invitation: %v", err)
	}
	if err := model.Update(ctx, &invitation, db.Values{
		"email":  "Invitee2@Example.COM",
		"link":   "https://coolify.example.com/invitations/new",
		"access": db.NewJSON([]any{map[string]any{"type": "application", "id": 99}}),
	}); err != nil {
		t.Fatalf("update the invitation: %v", err)
	}
	setPlain(t, expected, "team_invitations", map[string]any{
		"email":  "invitee2@example.com",
		"link":   "https://coolify.example.com/invitations/new",
		"access": []any{map[string]any{"type": "application", "id": 99}},
	})

	token, err := model.Find[models.PersonalAccessToken](ctx, 5)
	if err != nil {
		t.Fatalf("read the token: %v", err)
	}
	paused := time.Date(2026, time.December, 6, 8, 0, 0, 0, time.UTC)
	if err := model.Update(ctx, &token, db.Values{
		"abilities": db.NewJSON([]string{"read", "deploy"}),
		"scopes": db.NewJSON([]models.TokenScope{
			{Scope: "application", UUID: "22222222-2222-2222-2222-222222222222"},
		}),
		"paused_at": &paused,
		"team_id":   "12",
	}); err != nil {
		t.Fatalf("update the token: %v", err)
	}
	setPlain(t, expected, "personal_access_tokens", map[string]any{
		"abilities": []string{"read", "deploy"},
		"scopes": []models.TokenScope{
			{Scope: "application", UUID: "22222222-2222-2222-2222-222222222222"},
		},
		"team_id": "12",
	})

	settings, err := models.InstanceSettingsFor(ctx)
	if err != nil {
		t.Fatalf("read the instance settings: %v", err)
	}
	if err := settings.Update(ctx, db.Values{
		"instance_name":                  "Renamed Instance",
		"fqdn":                           "https://new.example.com/some/path",
		"smtp_from_address":              "new-smtp@example.com",
		"smtp_password":                  "new-smtp-secret",
		"resend_api_key":                 "re_new_secret",
		"domain_connect_private_key":     "new-domain-connect-secret",
		"notification_from_address":      "new-notifications@example.com",
		"notification_from_name":         "New Notifications",
		"is_passkey_enabled":             true,
		"webhook_allowed_internal_hosts": db.NewJSON([]string{"10.0.0.9"}),
	}); err != nil {
		t.Fatalf("update the instance settings: %v", err)
	}
	setPlain(t, expected, "instance_settings", map[string]any{
		"instance_name":                  "Renamed Instance",
		"fqdn":                           "https://new.example.com",
		"smtp_from_address":              "new-smtp@example.com",
		"smtp_password":                  "new-smtp-secret",
		"resend_api_key":                 "re_new_secret",
		"domain_connect_private_key":     "new-domain-connect-secret",
		"notification_from_address":      "new-notifications@example.com",
		"notification_from_name":         "New Notifications",
		"is_passkey_enabled":             true,
		"webhook_allowed_internal_hosts": []string{"10.0.0.9"},
	})

	return expected
}

func verifyWithPHP(t *testing.T, php, autoload, dsn, appKey string, rows map[string]row) {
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

	command := exec.Command(php, "testdata/verify_rows.php", autoload)
	command.Stdin = bytes.NewReader(input)

	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		t.Fatalf("PHP read the rows Go wrote: %v: %s", err, stderr.String())
	}
}

func setPlain(t *testing.T, expected map[string]row, table string, values map[string]any) {
	t.Helper()

	spec, ok := expected[table]
	if !ok {
		t.Fatalf("no expected row for %s", table)
	}
	for column, value := range values {
		spec.Plain[column] = value
	}
	expected[table] = spec
}

func copyMap(values map[string]any) map[string]any {
	copied := make(map[string]any, len(values))
	for key, value := range values {
		copied[key] = value
	}

	return copied
}

func phpAutoload() string {
	if path := os.Getenv("COOLIFY_PHP_AUTOLOAD"); path != "" {
		return path
	}
	const fallback = "/Users/macuser/Works/opensource/coollabsio/coolify/vendor/autoload.php"
	if _, err := os.Stat(fallback); err == nil {
		return fallback
	}

	return ""
}
