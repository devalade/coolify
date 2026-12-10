package servertransfer_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"

	"app/bootstrap"
	"app/internal/phpcrypt"
	"app/internal/phpserialize"
	"app/internal/servertransfer"
	"app/models"
	"app/tests/dbname"
)

// e20cFixture is the file that testdata/e20c/record.php writes: the target rows,
// the bundle, the import result, and every row that the PHP import left.
type e20cFixture struct {
	AppKey       string                      `json:"app_key"`
	Rows         map[string][]db.Values      `json:"rows"`
	Bundle       map[string]any              `json:"bundle"`
	Expected     map[string][]map[string]any `json:"expected"`
	ImportResult struct {
		ServerUUID *string        `json:"server_uuid"`
		Created    map[string]int `json:"created"`
		Warnings   []string       `json:"warnings"`
	} `json:"import_result"`
}

// TestE20cImportMatchesPHP is the gate of E-20c. It seeds the target instance
// rows of the PHP recorder, imports the same bundle with the Go importer, and
// compares every row the import leaves with the rows of the PHP import.
//
// Regenerate the fixture with:
//
//	COOLIFY_PHP_AUTOLOAD=/path/to/coolify/vendor/autoload.php \
//	php internal/servertransfer/testdata/e20c/record.php
func TestE20cImportMatchesPHP(t *testing.T) {
	raw, err := os.ReadFile("testdata/e20c/fixture.json")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var fixture e20cFixture
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatalf("decode fixture: %v", err)
	}

	dsn := e20cDatabase(t)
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
	e20bInsertRows(t, ctx, fixture.Rows)

	version := fixtureString(t, fixture.Bundle, "coolify_version")
	result, err := servertransfer.Import(ctx, fixture.Bundle, servertransfer.ImportOptions{
		TeamID:          1,
		PreserveUUIDs:   true,
		AdoptMode:       true,
		InstanceURL:     "https://coolify-a.test",
		InstanceVersion: version,
		ResolveHost:     func(string) []string { return []string{"93.184.216.34"} },
	})
	if err != nil {
		t.Fatalf("import: %v", err)
	}

	if result.ServerUUID == nil || *result.ServerUUID != *fixture.ImportResult.ServerUUID {
		t.Fatalf("server uuid is %v, want %v", result.ServerUUID, fixture.ImportResult.ServerUUID)
	}
	for key, want := range fixture.ImportResult.Created {
		if result.Created[key] != want {
			t.Errorf("created[%s] = %d, want %d", key, result.Created[key], want)
		}
	}

	actual := e20cDump(t, ctx, fixture.Expected)
	encrypter, err := phpcrypt.New(fixture.AppKey, nil, "aes-256-cbc")
	if err != nil {
		t.Fatalf("new encrypter: %v", err)
	}
	randomSecrets := e20cRandomWebhookApps(fixture.Bundle)
	e20cCompare(t, fixture.Expected, actual, encrypter, randomSecrets)
}

// e20cRandomWebhookApps are the applications whose webhook secrets the PHP
// creating hook generates, which no value can compare.
func e20cRandomWebhookApps(bundle map[string]any) map[string]bool {
	out := map[string]bool{}
	for _, project := range e20cMaps(bundle["projects"]) {
		for _, environment := range e20cMaps(project["environments"]) {
			for _, application := range e20cMaps(environment["applications"]) {
				attributes, _ := application["attributes"].(map[string]any)
				uuid, _ := application["uuid"].(string)
				if text, _ := attributes["manual_webhook_secret_github"].(string); text == "" {
					out[uuid] = true
				}
			}
		}
	}

	return out
}

func e20cMaps(node any) []map[string]any {
	list, ok := node.([]any)
	if !ok {
		return nil
	}
	out := make([]map[string]any, 0, len(list))
	for _, entry := range list {
		if object, ok := entry.(map[string]any); ok {
			out = append(out, object)
		}
	}

	return out
}

// e20cDump reads the tables of the fixture with the same query that the PHP
// recorder runs, so Postgres renders both sides the same way.
func e20cDump(t *testing.T, ctx context.Context, expected map[string][]map[string]any) map[string][]map[string]any {
	t.Helper()
	tables := make([]string, 0, len(expected))
	for table := range expected {
		tables = append(tables, table)
	}
	sort.Strings(tables)

	out := map[string][]map[string]any{}
	for _, table := range tables {
		order := "id"
		switch table {
		case "taggables":
			order = "tag_id, taggable_type, taggable_id"
		case "scheduled_database_backup_s3_storage":
			order = "scheduled_database_backup_id, s3_storage_id"
		case "scheduled_volume_backup_s3_storage":
			order = "scheduled_volume_backup_id, s3_storage_id"
		case "managed_dns_record_references":
			order = "id"
		}
		rows, err := db.Select[string](ctx, `select row_to_json(t)::text from (select * from "`+table+`" order by `+order+`) t`)
		if err != nil {
			t.Fatalf("read %s: %v", table, err)
		}
		records := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			record := map[string]any{}
			if err := json.Unmarshal([]byte(row), &record); err != nil {
				t.Fatalf("decode %s row: %v", table, err)
			}
			records = append(records, record)
		}
		out[table] = records
	}

	return out
}

// e20cVolatileColumns are the columns that a import cannot reproduce: the
// timestamps of the write and the transfer metadata.
var e20cVolatileColumns = map[string]bool{
	"created_at": true, "updated_at": true, "deleted_at": true,
	"last_online_at": true, "server_metadata": true,
}

// e20cGeneratedColumns are random values that no comparison can match.
var e20cGeneratedColumns = map[string]map[string]bool{
	"image_scan_policies": {"uuid": true},
	"image_scan_ignores":  {"uuid": true},
	"server_settings":     {"sentinel_token": true},
}

// e20cTableModels are the models that name the encrypted columns of a table.
var e20cTableModels = map[string]any{
	"private_keys":                 models.PrivateKey{},
	"github_apps":                  models.GithubApp{},
	"gitlab_apps":                  models.GitlabApp{},
	"gitea_apps":                   models.GiteaApp{},
	"s3_storages":                  models.S3Storage{},
	"cloud_provider_tokens":        models.CloudProviderToken{},
	"integration_tokens":           models.IntegrationToken{},
	"server_settings":              models.ServerSetting{},
	"shared_environment_variables": models.SharedEnvironmentVariable{},
	"applications":                 models.Application{},
	"local_persistent_volumes":     models.LocalPersistentVolume{},
	"local_file_volumes":           models.LocalFileVolume{},
	"environment_variables":        models.EnvironmentVariable{},
	"ssl_certificates":             models.SslCertificate{},
	"standalone_postgresqls":       models.StandalonePostgresql{},
	"standalone_mysqls":            models.StandaloneMysql{},
	"standalone_mariadbs":          models.StandaloneMariadb{},
	"standalone_mongodbs":          models.StandaloneMongodb{},
	"standalone_redis":             models.StandaloneRedis{},
	"standalone_keydbs":            models.StandaloneKeydb{},
	"standalone_dragonflies":       models.StandaloneDragonfly{},
	"standalone_clickhouses":       models.StandaloneClickhouse{},
	"standalone_sqlites":           models.StandaloneSqlite{},
}

func e20cCompare(t *testing.T, expected, actual map[string][]map[string]any, encrypter *phpcrypt.Encrypter, randomSecrets map[string]bool) {
	t.Helper()
	tables := make([]string, 0, len(expected))
	for table := range expected {
		tables = append(tables, table)
	}
	sort.Strings(tables)
	for _, table := range tables {
		wantRows := expected[table]
		gotRows, ok := actual[table]
		if !ok {
			t.Errorf("%s is missing in Go", table)
			continue
		}
		if len(wantRows) != len(gotRows) {
			t.Errorf("%s has %d rows in PHP and %d in Go", table, len(wantRows), len(gotRows))
		}
		for i := 0; i < len(wantRows) && i < len(gotRows); i++ {
			want := e20cNormalizeRow(t, table, wantRows[i], encrypter, randomSecrets)
			got := e20cNormalizeRow(t, table, gotRows[i], encrypter, randomSecrets)
			if difference := e20cRowDifference(table, i, want, got); difference != "" {
				t.Error(difference)
			}
		}
	}
}

// e20cRowDifference names the first column that differs between two rows.
func e20cRowDifference(table string, index int, want, got map[string]any) string {
	keys := map[string]bool{}
	for key := range want {
		keys[key] = true
	}
	for key := range got {
		keys[key] = true
	}
	sorted := make([]string, 0, len(keys))
	for key := range keys {
		sorted = append(sorted, key)
	}
	sort.Strings(sorted)
	for _, key := range sorted {
		wantValue, wantPresent := want[key]
		gotValue, gotPresent := got[key]
		if !gotPresent {
			return fmt.Sprintf("%s row %d: %s is only in PHP: %v", table, index, key, wantValue)
		}
		if !wantPresent {
			return fmt.Sprintf("%s row %d: %s is only in Go: %v", table, index, key, gotValue)
		}
		if !reflect.DeepEqual(wantValue, gotValue) {
			return fmt.Sprintf("%s row %d: %s is %v in PHP and %v in Go", table, index, key, wantValue, gotValue)
		}
	}

	return ""
}

// e20cNormalizeRow drops the volatile and generated columns and turns every
// encrypted value into its plaintext.
func e20cNormalizeRow(t *testing.T, table string, row map[string]any, encrypter *phpcrypt.Encrypter, randomSecrets map[string]bool) map[string]any {
	t.Helper()
	normalized := map[string]any{}
	encrypted := e20cEncryptedColumns(table)
	generated := e20cGeneratedColumns[table]
	for column, value := range row {
		if e20cVolatileColumns[column] || generated[column] {
			continue
		}
		if value != nil && encrypted[column] {
			text, ok := value.(string)
			if !ok {
				t.Fatalf("%s.%s holds %T, not a string", table, column, value)
			}
			plain, err := encrypter.DecryptString(text)
			if err != nil {
				t.Fatalf("decrypt %s.%s: %v", table, column, err)
			}
			if table == "environment_variables" && column == "value" {
				if parsed, parseErr := phpserialize.ParseString(plain); parseErr == nil {
					plain = parsed
				}
			}
			value = plain
		}
		if table == "applications" && strings.HasPrefix(column, "manual_webhook_secret_") {
			uuid, _ := row["uuid"].(string)
			if randomSecrets[uuid] {
				value = "<generated>"
			}
		}
		normalized[column] = value
	}

	return normalized
}

// e20cEncryptedColumns are the columns of a table that hold a crypt.Encrypted
// value.
func e20cEncryptedColumns(table string) map[string]bool {
	prototype, ok := e20cTableModels[table]
	if !ok {
		return map[string]bool{}
	}
	columns := map[string]bool{}
	modelType := reflect.TypeOf(prototype)
	for _, field := range db.Fields(modelType) {
		fieldType := modelType.FieldByIndex(field.Index).Type
		for fieldType.Kind() == reflect.Pointer {
			fieldType = fieldType.Elem()
		}
		if strings.HasPrefix(fieldType.Name(), "Encrypted[") {
			columns[field.Column] = true
		}
		if table == "gitlab_apps" && field.Column == "webhook_token" {
			columns[field.Column] = true
		}
	}

	return columns
}

// e20cDatabase creates coolify_e20c with the tables of the PHP schema.
func e20cDatabase(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the server transfer import gate")
	}
	parsed, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}
	name := dbname.Name("coolify_e20c")
	adminURL := *parsed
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
	targetURL := *parsed
	targetURL.Path = "/" + name
	target, err := db.Open(db.Config{URL: targetURL.String()}, postgres.Driver)
	if err != nil {
		t.Fatalf("open the %s database: %v", name, err)
	}
	defer target.Close()
	dump, err := os.ReadFile("../../../tests/Fixtures/schema/pgsql-schema.sql")
	if err != nil {
		t.Fatalf("read the PHP schema: %v", err)
	}
	ctx := target.Context(context.Background())
	if _, err := db.Exec(ctx, "drop schema public cascade"); err != nil {
		t.Fatalf("drop the schema: %v", err)
	}
	if _, err := db.Exec(ctx, "create schema public"); err != nil {
		t.Fatalf("create the schema: %v", err)
	}
	for _, statement := range e20bStatements(string(dump)) {
		if _, err := db.Exec(ctx, statement); err != nil {
			t.Fatalf("run the schema statement %q: %v", e20bShorten(statement), err)
		}
	}

	return targetURL.String()
}

// TestE20cReplacesArchive proves that a transfer back into the team that kept
// the archive replaces it instead of colliding with its UUIDs.
func TestE20cReplacesArchive(t *testing.T) {
	raw, err := os.ReadFile("testdata/e20c/fixture.json")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var fixture e20cFixture
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatalf("decode fixture: %v", err)
	}
	dsn := e20cDatabase(t)
	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_KEY":              fixture.AppKey,
		"DATABASE_URL":         dsn,
		"APP_ENV":              "testing",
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
	e20bInsertRows(t, ctx, fixture.Rows)

	options := servertransfer.ImportOptions{
		TeamID:          1,
		PreserveUUIDs:   true,
		AdoptMode:       true,
		InstanceURL:     "https://coolify-a.test",
		InstanceVersion: fixtureString(t, fixture.Bundle, "coolify_version"),
		ResolveHost:     func(string) []string { return []string{"93.184.216.34"} },
	}
	if _, err := servertransfer.Import(ctx, fixture.Bundle, options); err != nil {
		t.Fatalf("first import: %v", err)
	}
	serverID, err := db.Table("servers").Where("uuid", "=", "e20bserver000000000001").Value[int64](ctx, "id")
	if err != nil {
		t.Fatalf("read server: %v", err)
	}
	if _, err := db.Exec(ctx, `update servers set server_metadata = '{"transfer":{"status":"transferred"}}'::json where id = ?`, serverID); err != nil {
		t.Fatalf("mark the archive: %v", err)
	}
	applicationID, err := db.Table("applications").Where("uuid", "=", "e20bapp0000000000000001").Value[int64](ctx, "id")
	if err != nil {
		t.Fatalf("read application: %v", err)
	}

	if _, err := servertransfer.Import(ctx, fixture.Bundle, options); err != nil {
		t.Fatalf("import into the archive: %v", err)
	}
	newServerID, err := db.Table("servers").Where("uuid", "=", "e20bserver000000000001").Value[int64](ctx, "id")
	if err != nil {
		t.Fatalf("read the replaced server: %v", err)
	}
	count, err := db.Table("servers").Count(ctx)
	if err != nil {
		t.Fatalf("count servers: %v", err)
	}
	newApplicationID, err := db.Table("applications").Where("uuid", "=", "e20bapp0000000000000001").Value[int64](ctx, "id")
	if err != nil {
		t.Fatalf("read the replaced application: %v", err)
	}
	if newServerID == serverID || count != 1 {
		t.Fatalf("the archive was not replaced: server %d -> %d, %d servers", serverID, newServerID, count)
	}
	if newApplicationID == applicationID {
		t.Fatalf("the application of the archive was not replaced")
	}
}
