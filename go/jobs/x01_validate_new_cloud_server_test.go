package jobs

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/queuetest"

	"app/internal/serverops"
	"app/models"
	"app/resources"
	"app/services"
	"app/tests/dbname"
)

type x01FakeExecutor struct {
	err error
}

func (e x01FakeExecutor) Execute(context.Context, []string, serverops.ExecOptions) (string, error) {
	return "", e.err
}

// TestX01ReadyNeedsARunningServerAndSSH is the readiness gate of the job: the
// provider must report a started server, the address must be real, and SSH
// must answer.
func TestX01ReadyNeedsARunningServerAndSSH(t *testing.T) {
	status := func(value string) *string { return &value }

	cases := []struct {
		name       string
		status     *string
		stateErr   error
		ip         string
		connectErr error
		want       bool
	}{
		{"running and reachable", status("running"), nil, "203.0.113.10", nil, true},
		{"active and reachable", status("active"), nil, "203.0.113.10", nil, true},
		{"still initializing", status("initializing"), nil, "203.0.113.10", nil, false},
		{"provider reports no state", nil, nil, "203.0.113.10", nil, false},
		{"provider call fails", nil, errors.New("provider down"), "203.0.113.10", nil, false},
		{"placeholder address", status("running"), nil, models.PlaceholderIP, nil, false},
		{"ssh refused", status("running"), nil, "203.0.113.10", errors.New("connection refused"), false},
	}

	previous := x01CloudServerState
	t.Cleanup(func() { x01CloudServerState = previous })

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			x01CloudServerState = func(context.Context, *models.Server) (*string, error) {
				return testCase.status, testCase.stateErr
			}
			server := &models.Server{IP: testCase.ip, Port: 22, User: "root"}
			job := ValidateNewCloudServer{Exec: x01FakeExecutor{err: testCase.connectErr}}

			if ready := job.x01Ready(context.Background(), server); ready != testCase.want {
				t.Fatalf("ready = %t, want %t", ready, testCase.want)
			}
		})
	}
}

// TestX01ValidateNewCloudServerWaitsForTheProvider proves the branches of the
// job on a real database: a started server is validated, a server that is not
// started retries after 30 seconds, the last attempt stores the manual message,
// and a functional server is left alone.
func TestX01ValidateNewCloudServerWaitsForTheProvider(t *testing.T) {
	ctx, queued := x01JobsDatabase(t)

	statuses := map[int64]string{1: "initializing", 2: "running", 3: "off", 4: "running"}
	previous := x01CloudServerState
	x01CloudServerState = func(_ context.Context, server *models.Server) (*string, error) {
		value, ok := statuses[server.ID]
		if !ok {
			return nil, nil
		}

		return &value, nil
	}
	t.Cleanup(func() { x01CloudServerState = previous })

	attempts := []struct {
		serverID int64
		attempt  int
	}{
		{1, 1},
		{2, 1},
		{3, x01MaxAttempts},
		{4, 1},
	}
	for _, run := range attempts {
		server, err := model.Find[models.Server](ctx, run.serverID)
		if err != nil {
			t.Fatalf("load server %d: %v", run.serverID, err)
		}
		job := ValidateNewCloudServer{Server: server, Attempt: run.attempt, Exec: x01FakeExecutor{}}
		if err := job.Handle(ctx); err != nil {
			t.Fatalf("run the job of server %d: %v", run.serverID, err)
		}
	}

	// Server 1 is not started yet: the job queues one more attempt, 30 seconds
	// later.
	queued.AssertPushedTimes[ValidateNewCloudServer](1)
	queued.AssertPushed(func(job queuetest.Job[ValidateNewCloudServer]) bool {
		return job.Job.Server.ID == 1 && job.Job.Attempt == 2 && job.Delay == 30*time.Second
	})

	// Server 2 is started and answers SSH: the install job takes over.
	queued.AssertPushedTimes[ValidateAndInstallServer](1)
	queued.AssertPushed(func(job queuetest.Job[ValidateAndInstallServer]) bool {
		return job.Job.Server.ID == 2
	})

	// Server 3 never started, and the attempt limit is reached: the user reads
	// that the server must be validated by hand.
	timeoutServer, err := model.Find[models.Server](ctx, 3)
	if err != nil {
		t.Fatal(err)
	}
	const wantTimeoutLog = "The server did not start or accept SSH connections within 20 minutes after it was created. Validate it manually."
	if timeoutServer.ValidationLogs == nil || *timeoutServer.ValidationLogs != wantTimeoutLog {
		t.Fatalf("validation log = %v", timeoutServer.ValidationLogs)
	}

	// Server 4 is functional: nothing is queued and no message is stored.
	functionalServer, err := model.Find[models.Server](ctx, 4)
	if err != nil {
		t.Fatal(err)
	}
	if functionalServer.ValidationLogs != nil {
		t.Fatalf("validation log of the functional server = %q", *functionalServer.ValidationLogs)
	}
}

func x01JobsDatabase(t *testing.T) (context.Context, *queuetest.Fake) {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the X-01 job tests")
	}
	dsn := x01CreateDatabase(t, baseURL, "coolify_x01_jobs")

	client := laraveltest.New(t, laravel.Options{
		Views:    resources.Views,
		Drivers:  []db.Driver{postgres.Driver},
		Jobs:     All,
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
	rows := map[string][]db.Values{
		"servers": {
			{"id": 1, "uuid": "x01cloudserver000000001", "name": "booting", "ip": models.PlaceholderIP, "port": 22, "user": "root", "team_id": 0, "private_key_id": 1},
			{"id": 2, "uuid": "x01cloudserver000000002", "name": "starting", "ip": "203.0.113.10", "port": 22, "user": "root", "team_id": 0, "private_key_id": 1},
			{"id": 3, "uuid": "x01cloudserver000000003", "name": "stuck", "ip": "203.0.113.11", "port": 22, "user": "root", "team_id": 0, "private_key_id": 1},
			{"id": 4, "uuid": "x01cloudserver000000004", "name": "healthy", "ip": "203.0.113.12", "port": 22, "user": "root", "team_id": 0, "private_key_id": 1},
		},
		"server_settings": {
			{"id": 1, "server_id": 1},
			{"id": 2, "server_id": 2},
			{"id": 3, "server_id": 3},
			{"id": 4, "server_id": 4, "is_reachable": true, "is_usable": true},
		},
	}
	for table, tableRows := range rows {
		for _, row := range tableRows {
			if err := db.Table(table).Insert(ctx, row); err != nil {
				t.Fatalf("insert into %s: %v", table, err)
			}
		}
	}

	return ctx, queuetest.New(client)
}

func x01CreateDatabase(t *testing.T, baseURL, name string) string {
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
	tables := []string{"servers", "server_settings", "private_keys"}
	for index := len(tables) - 1; index >= 0; index-- {
		if _, err := db.Exec(ctx, "drop table if exists "+tables[index]+" cascade"); err != nil {
			t.Fatalf("drop %s: %v", tables[index], err)
		}
	}
	for _, table := range tables {
		ddl, err := x01TableSQL(string(dump), table)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, ddl); err != nil {
			t.Fatalf("create %s: %v", table, err)
		}
	}

	return targetURL.String()
}

var x01ClosingParen = regexp.MustCompile(`(?m)^\)`)

// x01TableSQL cuts the CREATE TABLE of one table out of the PHP schema dump.
func x01TableSQL(dump, table string) (string, error) {
	marker := "CREATE TABLE public." + table + " ("
	start := strings.Index(dump, marker)
	if start < 0 {
		return "", fmt.Errorf("the PHP schema has no CREATE TABLE for %s", table)
	}
	rest := dump[start:]
	closing := x01ClosingParen.FindStringIndex(rest)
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
