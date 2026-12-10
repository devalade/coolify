package jobs

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/cache"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/queuetest"

	"app/internal/containerfiles"
	"app/models"
	"app/resources"
	"app/services"
	"app/tests/dbname"
)

// e25FakeRemote records the remote calls of the jobs.
type e25FakeRemote struct {
	scripts []string
}

func (r *e25FakeRemote) RunLines(_ context.Context, lines []string, _ containerfiles.RemoteOptions) (string, error) {
	r.scripts = append(r.scripts, strings.Join(lines, "\n"))

	return "", nil
}

func (r *e25FakeRemote) RunCommand(_ context.Context, command, _ string, _ containerfiles.RemoteOptions) (string, error) {
	r.scripts = append(r.scripts, command)

	return "", nil
}

func (r *e25FakeRemote) Upload(context.Context, string, string) error { return nil }

func (r *e25FakeRemote) Stream(context.Context, []string, func([]byte) error, containerfiles.RemoteOptions) error {
	return nil
}

func TestPrepareFileDownloadStoresAReadyLink(t *testing.T) {
	remote := &e25FakeRemote{}
	previous := e25RemoteFor
	e25RemoteFor = func(context.Context, *models.Server) (containerfiles.Remote, error) { return remote, nil }
	t.Cleanup(func() { e25RemoteFor = previous })

	ctx, queued := e25JobsDatabase(t, "coolify_e25_jobs", map[string]string{
		"s3_endpoint": "https://s3.example.com",
	})

	if err := e25InsertServer(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if err := e25InsertStorage(ctx, 5, "https://s3.example.com"); err != nil {
		t.Fatal(err)
	}

	job := PrepareFileDownload{
		DownloadID:   "download-1",
		UserID:       7,
		ServerID:     1,
		Container:    nil,
		Path:         "/data/coolify/backups/db.dump",
		DownloadName: "db.dump",
		S3StorageID:  5,
	}
	if err := job.Handle(ctx); err != nil {
		t.Fatalf("run the job: %v", err)
	}

	result, ok, err := cache.Get[FileDownloadResult](ctx, FileDownloadCacheKey("download-1"))
	if err != nil || !ok {
		t.Fatalf("the download result is missing: %v", err)
	}
	if result.Status != "ready" || result.UserID != 7 {
		t.Fatalf("result = %+v", result)
	}
	if !strings.Contains(result.URL, "https://s3.example.com/coolify/") || !strings.Contains(result.URL, "X-Amz-Signature=") {
		t.Fatalf("download url = %q", result.URL)
	}
	if len(remote.scripts) != 1 || !strings.Contains(remote.scripts[0], "/data/coolify/backups/db.dump") || !strings.Contains(remote.scripts[0], "curl -fsS --retry 2") {
		t.Fatalf("remote calls = %v", remote.scripts)
	}

	queued.AssertPushed(func(job queuetest.Job[DeleteFileDownload]) bool {
		return job.Job.S3StorageID == 5 &&
			strings.HasPrefix(job.Job.Key, "coolify-file-downloads/") &&
			job.Delay == 6*time.Hour
	})
}

func TestDeleteFileDownloadDeletesTheObject(t *testing.T) {
	var method, path string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, path = r.Method, r.URL.Path
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	ctx, _ := e25JobsDatabase(t, "coolify_e25_jobs", nil)
	if err := e25InsertStorage(ctx, 6, server.URL); err != nil {
		t.Fatal(err)
	}

	job := DeleteFileDownload{S3StorageID: 6, Key: "coolify-file-downloads/abc123"}
	if err := job.Handle(ctx); err != nil {
		t.Fatalf("run the job: %v", err)
	}
	if method != http.MethodDelete || path != "/coolify/coolify-file-downloads/abc123" {
		t.Fatalf("request = %s %s", method, path)
	}
}

func TestDispatchServerFilesFromServerQueuesOnce(t *testing.T) {
	ctx, queued := e25JobsDatabase(t, "coolify_e25_jobs", nil)

	queuedDispatch, err := DispatchServerFilesFromServer(ctx, containerfiles.ResourceApplication, 42)
	if err != nil || !queuedDispatch {
		t.Fatalf("first dispatch = %v, %v", queuedDispatch, err)
	}
	again, err := DispatchServerFilesFromServer(ctx, containerfiles.ResourceApplication, 42)
	if err != nil || again {
		t.Fatalf("second dispatch = %v, %v", again, err)
	}
	queued.AssertPushedTimes[ServerFilesFromServer](1)
	queued.AssertPushed(func(job queuetest.Job[ServerFilesFromServer]) bool {
		return job.Job.ResourceType == string(containerfiles.ResourceApplication) && job.Job.ResourceID == 42
	})
}

func e25JobsDatabase(t *testing.T, name string, extra map[string]string) (context.Context, *queuetest.Fake) {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the E-25 job tests")
	}
	dsn := e25CreateDatabase(t, baseURL, name)

	env := map[string]string{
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
	}
	for key, value := range extra {
		env[key] = value
	}

	client := laraveltest.New(t, laravel.Options{
		Views:    resources.Views,
		Drivers:  []db.Driver{postgres.Driver},
		Jobs:     All,
		Services: laravel.BuildServices(services.New),
	}, laraveltest.Env(env))

	return client.Context(), queuetest.New(client)
}

func e25CreateDatabase(t *testing.T, baseURL, name string) string {
	t.Helper()
	name = dbname.Name(name)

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
	for _, table := range []string{"instance_settings", "servers", "server_settings", "s3_storages", "private_keys"} {
		if _, err := db.Exec(ctx, "drop table if exists "+table+" cascade"); err != nil {
			t.Fatalf("drop %s: %v", table, err)
		}
		ddl, err := e25CreateTableSQL(string(dump), table)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, ddl); err != nil {
			t.Fatalf("create %s: %v", table, err)
		}
	}

	return targetURL.String()
}

func e25CreateTableSQL(dump, table string) (string, error) {
	marker := "CREATE TABLE public." + table + " ("
	start := strings.Index(dump, marker)
	if start < 0 {
		return "", fmt.Errorf("the PHP schema has no CREATE TABLE for %s", table)
	}
	rest := dump[start:]
	// The columns end on a line that holds only ")". A table may add WITH (...)
	// after it, so the statement runs to its semicolon.
	closing := e25ClosingParen.FindStringIndex(rest)
	if closing == nil {
		return "", fmt.Errorf("the CREATE TABLE for %s has no end", table)
	}
	tail := rest[closing[1]:]
	semicolon := strings.Index(tail, ";")
	if semicolon < 0 {
		return "", fmt.Errorf("the CREATE TABLE for %s has no semicolon", table)
	}

	return rest[:closing[1]+semicolon+1], nil
}

var e25ClosingParen = regexp.MustCompile(`(?m)^\)`)

func e25InsertServer(ctx context.Context, id int64) error {
	if err := db.Table("instance_settings").Insert(ctx, db.Values{"id": 0, "helper_version": "1.0.19"}); err != nil {
		return err
	}
	if err := db.Table("servers").Insert(ctx, db.Values{
		"id":             id,
		"uuid":           fmt.Sprintf("srv-e25-%d", id),
		"name":           "alpha",
		"ip":             "10.0.0.5",
		"port":           22,
		"user":           "root",
		"team_id":        0,
		"private_key_id": 1,
	}); err != nil {
		return err
	}

	return nil
}

func e25InsertStorage(ctx context.Context, id int64, endpoint string) error {
	bucket := "coolify"
	key, err := crypt.EncryptString(ctx, "key")
	if err != nil {
		return err
	}
	secret, err := crypt.EncryptString(ctx, "secret")
	if err != nil {
		return err
	}

	err = db.Table("s3_storages").Insert(ctx, db.Values{
		"id":                      id,
		"uuid":                    fmt.Sprintf("storage-e25-%d", id),
		"name":                    "downloads",
		"region":                  "us-east-1",
		"key":                     key,
		"secret":                  secret,
		"bucket":                  bucket,
		"endpoint":                endpoint,
		"team_id":                 0,
		"is_usable":               true,
		"use_path_style_endpoint": true,
		"type":                    "s3",
		"skip_tls_verification":   false,
	})

	return err
}
