package containerfiles_test

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/internal/containerfiles"
	"app/models"
	"app/resources"
	"app/services"
	"app/tests/dbname"
)

// e25SyncRemote answers the state probe and records the calls of the volume
// sync.
type e25SyncRemote struct {
	calls []string
	state string
}

func (r *e25SyncRemote) RunLines(_ context.Context, lines []string, _ containerfiles.RemoteOptions) (string, error) {
	script := strings.Join(lines, "\n")
	r.calls = append(r.calls, script)
	if strings.Contains(script, "for path in") {
		return r.state, nil
	}

	return "", nil
}

func (r *e25SyncRemote) RunCommand(context.Context, string, string, containerfiles.RemoteOptions) (string, error) {
	return "", nil
}

func (r *e25SyncRemote) Upload(context.Context, string, string) error { return nil }

func (r *e25SyncRemote) Stream(context.Context, []string, func([]byte) error, containerfiles.RemoteOptions) error {
	return nil
}

func TestSyncResourceFilesReconcilesTheVolumes(t *testing.T) {
	remote := &e25SyncRemote{state: "1:file\n2:directory\n3:missing\n4:missing\n5:other\n6:directory\n"}
	ctx := e25SyncDatabase(t)

	if err := containerfiles.SyncResourceFiles(ctx, containerfiles.ResourceApplication, 1, true, func(context.Context, *models.Server) (containerfiles.Remote, error) {
		return remote, nil
	}); err != nil {
		t.Fatalf("sync: %v", err)
	}

	if len(remote.calls) == 0 || !strings.Contains(remote.calls[0], "mkdir -p -- '/data/coolify/applications/app-e25'") {
		t.Fatalf("first call = %v", remote.calls)
	}
	if !strings.Contains(remote.calls[1], "'/data/coolify/applications/app-e25/storage'") {
		t.Fatalf("the probe does not use the resolved paths: %s", remote.calls[1])
	}

	directory, err := model.Find[models.LocalFileVolume](ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	if !directory.IsDirectory || directory.Content != nil {
		t.Fatalf("an empty directory did not clear the stored content: %+v calls=%v", directory, remote.calls)
	}

	created, err := model.Find[models.LocalFileVolume](ctx, 3)
	if err != nil {
		t.Fatal(err)
	}
	if !created.IsDirectory {
		t.Fatalf("a missing path without content stays a file: %+v", created)
	}

	file, err := model.Find[models.LocalFileVolume](ctx, 4)
	if err != nil {
		t.Fatal(err)
	}
	if file.IsDirectory || file.Content == nil || file.Content.Value != "hello\n" {
		t.Fatalf("the configured file = %+v", file)
	}

	writes := 0
	encoded := base64.StdEncoding.EncodeToString([]byte("hello\n"))
	for _, call := range remote.calls {
		if strings.Contains(call, "echo '"+encoded+"' | base64 -d | tee -- '/data/coolify/applications/app-e25/file.txt'") {
			writes++
		}
	}
	if writes != 1 {
		t.Fatalf("the content of the missing file was written %d times: %v", writes, remote.calls)
	}

	link, err := model.Find[models.LocalFileVolume](ctx, 5)
	if err != nil {
		t.Fatal(err)
	}
	if link.IsDirectory || link.Content == nil || link.Content.Value != "keep\n" {
		t.Fatalf("a symbolic link or special file was changed: %+v", link)
	}

	filledDirectory, err := model.Find[models.LocalFileVolume](ctx, 6)
	if err != nil {
		t.Fatal(err)
	}
	if filledDirectory.IsDirectory || filledDirectory.Content == nil || filledDirectory.Content.Value != "keep-me\n" {
		t.Fatalf("a configured file lost its content to a filled directory: %+v", filledDirectory)
	}
}

func e25SyncDatabase(t *testing.T) context.Context {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the volume sync test")
	}
	dsn := e25SyncCreateDatabase(t, baseURL)

	client := laraveltest.New(t, laravel.Options{
		Views:    resources.Views,
		Drivers:  []db.Driver{postgres.Driver},
		Services: laravel.BuildServices(services.New),
	}, laraveltest.Env(map[string]string{
		"APP_ENV":              "testing",
		"APP_DEBUG":            "true",
		"APP_KEY":              "base64:MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=",
		"APP_URL":              "http://localhost:8000",
		"BROADCAST_CONNECTION": "discard",
		"CACHE_STORE":          "memory",
		"DATABASE_URL":         dsn,
		"FEATURE_STORE":        "memory",
		"INERTIA_SSR":          "false",
		"MAIL_MAILER":          "log",
		"OTEL_SDK_DISABLED":    "true",
		"QUEUE_CONNECTION":     "sync",
		"SMS_SENDER":           "log",
		"WORKFLOW_STORE":       "memory",
	}))
	ctx := client.Context()

	e25InsertRow(t, ctx, "servers", db.Values{"id": 3, "uuid": "srv-e25", "name": "alpha", "ip": "10.0.0.5", "port": 22, "user": "root", "team_id": 0, "private_key_id": 1})
	e25InsertRow(t, ctx, "server_settings", db.Values{"id": 1, "server_id": 3})
	e25InsertRow(t, ctx, "standalone_dockers", db.Values{"id": 2, "uuid": "dest-e25", "server_id": 3, "name": "coolify", "network": "coolify"})
	e25InsertRow(t, ctx, "applications", db.Values{
		"id":               1,
		"uuid":             "app-e25",
		"name":             "app",
		"git_repository":   "https://github.com/example/app",
		"git_branch":       "main",
		"destination_type": `App\Models\StandaloneDocker`,
		"destination_id":   2,
	})

	rows := []db.Values{
		{"id": 1, "uuid": "v1", "fs_path": "config/app.conf", "resource_type": string(containerfiles.ResourceApplication), "resource_id": 1, "is_directory": false, "is_based_on_git": false, "fs_path_hash": "h1"},
		{"id": 2, "uuid": "v2", "fs_path": "storage", "resource_type": string(containerfiles.ResourceApplication), "resource_id": 1, "is_directory": false, "is_based_on_git": false, "fs_path_hash": "h2"},
		{"id": 6, "uuid": "v6", "fs_path": "filled", "resource_type": string(containerfiles.ResourceApplication), "resource_id": 1, "is_directory": false, "is_based_on_git": false, "fs_path_hash": "h6"},
		{"id": 3, "uuid": "v3", "fs_path": "new/dir", "resource_type": string(containerfiles.ResourceApplication), "resource_id": 1, "is_directory": false, "is_based_on_git": false, "fs_path_hash": "h3"},
		{"id": 4, "uuid": "v4", "fs_path": "file.txt", "resource_type": string(containerfiles.ResourceApplication), "resource_id": 1, "is_directory": false, "is_based_on_git": false, "fs_path_hash": "h4"},
		{"id": 5, "uuid": "v5", "fs_path": "link", "resource_type": string(containerfiles.ResourceApplication), "resource_id": 1, "is_directory": false, "is_based_on_git": false, "fs_path_hash": "h5"},
	}
	for _, row := range rows {
		e25InsertRow(t, ctx, "local_file_volumes", row)
	}
	for id, content := range map[int]string{1: "old\n", 4: "hello\n", 5: "keep\n", 6: "keep-me\n"} {
		encrypted := crypt.NewEncrypted(content)
		if _, err := db.Table("local_file_volumes").WhereEq("id", id).Update(ctx, db.Values{"content": encrypted}); err != nil {
			t.Fatal(err)
		}
	}

	return ctx
}

// e25InsertRow inserts a row and fills every NOT NULL column that has no
// default, so a test names only the values it cares about.
func e25InsertRow(t *testing.T, ctx context.Context, table string, values db.Values) {
	t.Helper()

	dump, err := os.ReadFile("../../../tests/Fixtures/schema/pgsql-schema.sql")
	if err != nil {
		t.Fatal(err)
	}
	ddl, err := e25TableSQL(string(dump), table)
	if err != nil {
		t.Fatal(err)
	}
	for _, column := range e25RequiredColumns(ddl) {
		if _, ok := values[column.name]; ok {
			continue
		}
		values[column.name] = column.value
	}
	if err := db.Table(table).Insert(ctx, values); err != nil {
		t.Fatalf("insert into %s: %v", table, err)
	}
}

type e25Column struct {
	name  string
	value any
}

func e25RequiredColumns(ddl string) []e25Column {
	columns := []e25Column{}
	for _, line := range strings.Split(ddl, "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(line), ","))
		if line == "" || line == "(" || line == ")" || strings.HasPrefix(line, "CONSTRAINT") || strings.HasPrefix(line, "PRIMARY KEY") || strings.HasPrefix(line, "WITH") {
			continue
		}
		if !strings.Contains(line, "NOT NULL") || strings.Contains(line, "DEFAULT") || strings.Contains(line, "GENERATED") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		columns = append(columns, e25Column{name: fields[0], value: e25ValueFor(fields[1])})
	}

	return columns
}

func e25ValueFor(columnType string) any {
	switch {
	case strings.HasPrefix(columnType, "bigint"), strings.HasPrefix(columnType, "integer"), strings.HasPrefix(columnType, "smallint"), strings.HasPrefix(columnType, "numeric"):
		return 0
	case strings.HasPrefix(columnType, "boolean"):
		return false
	case strings.HasPrefix(columnType, "json"):
		return "{}"
	case strings.HasPrefix(columnType, "timestamp"):
		return time.Now()
	default:
		return ""
	}
}

func e25SyncCreateDatabase(t *testing.T, baseURL string) string {
	t.Helper()

	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}
	adminURL := *base
	adminURL.Path = "/postgres"
	admin, err := db.Open(db.Config{URL: adminURL.String()}, postgres.Driver)
	if err != nil {
		t.Fatalf("open the Postgres server: %v", err)
	}
	defer admin.Close()

	name := dbname.Name("coolify_e25_sync")
	adminCtx := admin.Context(context.Background())
	existing, err := db.Select[int](adminCtx, "select 1 from pg_database where datname = ?", name)
	if err != nil {
		t.Fatalf("list databases: %v", err)
	}
	if len(existing) == 0 {
		if _, err := db.Exec(adminCtx, "create database "+name); err != nil {
			t.Fatalf("create the database: %v", err)
		}
	}

	targetURL := *base
	targetURL.Path = "/" + name
	target, err := db.Open(db.Config{URL: targetURL.String()}, postgres.Driver)
	if err != nil {
		t.Fatalf("open the database: %v", err)
	}
	defer target.Close()

	dump, err := os.ReadFile("../../../tests/Fixtures/schema/pgsql-schema.sql")
	if err != nil {
		t.Fatalf("read the PHP schema: %v", err)
	}
	ctx := target.Context(context.Background())
	for _, table := range []string{"applications", "standalone_dockers", "servers", "server_settings", "local_file_volumes"} {
		if _, err := db.Exec(ctx, "drop table if exists "+table+" cascade"); err != nil {
			t.Fatalf("drop %s: %v", table, err)
		}
		ddl, err := e25TableSQL(string(dump), table)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, ddl); err != nil {
			t.Fatalf("create %s: %v", table, err)
		}
	}

	return targetURL.String()
}

var e25TableEnd = regexp.MustCompile(`(?m)^\)`)

func e25TableSQL(dump, table string) (string, error) {
	marker := "CREATE TABLE public." + table + " ("
	start := strings.Index(dump, marker)
	if start < 0 {
		return "", fmt.Errorf("the PHP schema has no CREATE TABLE for %s", table)
	}
	rest := dump[start:]
	closing := e25TableEnd.FindStringIndex(rest)
	if closing == nil {
		return "", fmt.Errorf("the CREATE TABLE for %s has no end", table)
	}
	semicolon := strings.Index(rest[closing[1]:], ";")
	if semicolon < 0 {
		return "", fmt.Errorf("the CREATE TABLE for %s has no semicolon", table)
	}

	return rest[:closing[1]+semicolon+1], nil
}
