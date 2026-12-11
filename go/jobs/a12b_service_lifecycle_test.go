package jobs

// A-12b: the lifecycle job of a service runs the E-13 engine against a transport
// and stores the status of every container.

import (
	"context"
	"net/url"
	"os"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"

	"app/resources"
	"app/services"
	"app/tests/dbname"
)

// a12bTransport records the batches a service action sends and answers the
// inspect call, so the job can store a status.
type a12bTransport struct {
	batches [][]string
	files   map[string]string
	inspect string
}

func (t *a12bTransport) Run(_ context.Context, lines []string) (string, error) {
	t.batches = append(t.batches, lines)
	joined := strings.Join(lines, "\n")
	if strings.Contains(joined, "container inspect") {
		return t.inspect, nil
	}

	return "", nil
}

func (t *a12bTransport) WriteFile(_ context.Context, path, content string) error {
	if t.files == nil {
		t.files = map[string]string{}
	}
	t.files[path] = content

	return nil
}

func (t *a12bTransport) commands() string {
	var builder strings.Builder
	for _, batch := range t.batches {
		builder.WriteString(strings.Join(batch, "\n"))
		builder.WriteString("\n")
	}

	return builder.String()
}

// TestA12bStartRunsTheStackAndStoresTheStatus proves that a queued start runs
// the compose commands, writes the stack files, and stores the inspected
// status of the containers.
func TestA12bStartRunsTheStackAndStoresTheStatus(t *testing.T) {
	ctx := a12bDatabase(t)
	a12bSeedStack(t, ctx)

	transport := &a12bTransport{inspect: `{"Config":{"Labels":{"coolify.serviceUuid":"a12bserviceaaaaaaaaaaaaa","coolify.service.subUuid":"a12bappaaaaaaaaaaaaaaaaa","com.docker.compose.service":"web"}},"State":{"Status":"running","Health":{"Status":"healthy"}}}`}
	job := A12bServiceLifecycle{ServiceID: 100, Action: "start", PullLatest: true, Exec: transport}
	if err := job.Handle(ctx); err != nil {
		t.Fatalf("start: %v", err)
	}

	commands := transport.commands()
	for _, wanted := range []string{"pull < /dev/null", "up -d --remove-orphans", "docker network create"} {
		if !strings.Contains(commands, wanted) {
			t.Fatalf("the start did not run %q:\n%s", wanted, commands)
		}
	}
	if _, ok := transport.files["/data/coolify/services/a12bserviceaaaaaaaaaaaaa/docker-compose.yml"]; !ok {
		t.Fatalf("the start wrote no compose file: %v", transport.files)
	}

	status := a12bPartStatus(t, ctx, "service_applications", 1000)
	if status != "running:healthy" {
		t.Fatalf("the status of the application part = %q, want running:healthy", status)
	}
}

// TestA12bStopStoresTheExitedStatus proves that a queued stop runs the stop and
// marks every part stopped.
func TestA12bStopStoresTheExitedStatus(t *testing.T) {
	ctx := a12bDatabase(t)
	a12bSeedStack(t, ctx)

	transport := &a12bTransport{}
	job := A12bServiceLifecycle{ServiceID: 100, Action: "stop", Exec: transport}
	if err := job.Handle(ctx); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if !strings.Contains(transport.commands(), "docker rm -f") {
		t.Fatalf("the stop ran no docker command:\n%s", transport.commands())
	}
	if status := a12bPartStatus(t, ctx, "service_applications", 1000); status != "exited" {
		t.Fatalf("the status of the application part = %q, want exited", status)
	}
	if status := a12bPartStatus(t, ctx, "service_databases", 2000); status != "exited" {
		t.Fatalf("the status of the database part = %q, want exited", status)
	}
}

func a12bPartStatus(t *testing.T, ctx context.Context, table string, id int64) string {
	t.Helper()

	rows, err := db.Select[string](ctx, "select status from "+table+" where id = ?", id)
	if err != nil {
		t.Fatalf("read the status of %s %d: %v", table, id, err)
	}
	if len(rows) == 0 {
		t.Fatalf("%s %d is missing", table, id)
	}

	return rows[0]
}

// a12bSeedStack writes a small service stack into the PHP schema.
func a12bSeedStack(t *testing.T, ctx context.Context) {
	t.Helper()

	key, err := crypt.EncryptString(ctx, a12bTestKey)
	if err != nil {
		t.Fatalf("encrypt the private key: %v", err)
	}
	statements := []string{
		"insert into teams (id, name, personal_team, created_at, updated_at) values (1, 'Team A', false, now(), now())",
		"insert into instance_settings (id) values (0)",
		"insert into projects (id, uuid, name, team_id) values (1, 'a12bprojectaaaaaaaaaaaaa', 'Project Alpha', 1)",
		"insert into environments (id, uuid, name, project_id) values (1, 'a12benvaaaaaaaaaaaaaaaaa', 'production', 1)",
		"insert into server_settings (server_id, is_reachable, is_usable) values (10, true, true)",
		"insert into servers (id, uuid, name, ip, team_id, private_key_id) values (10, 'a12bserveraaaaaaaaaaaaaa', 'Server A', '10.10.10.10', 1, 1)",
		"insert into standalone_dockers (id, uuid, name, network, server_id) values (1, 'a12bdestinationaaaaaaaaa', 'coolify', 'coolify', 10)",
	}
	for _, statement := range statements {
		if _, err := db.Exec(ctx, statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	if err := db.Table("private_keys").Insert(ctx, db.Values{
		"id": 1, "uuid": "a12bkeyaaaaaaaaaaaaaaaaa", "name": "Deploy Key",
		"private_key": key, "team_id": 1,
	}); err != nil {
		t.Fatalf("insert the private key: %v", err)
	}

	composeRaw := "services:\n  web:\n    image: nginx:1.27-alpine\n  postgres:\n    image: postgres:16-alpine\n"
	if err := db.Table("services").Insert(ctx, db.Values{
		"id": 100, "uuid": "a12bserviceaaaaaaaaaaaaa", "name": "Stack A",
		"environment_id": 1, "server_id": 10, "destination_id": 1,
		"destination_type":   "App\\Models\\StandaloneDocker",
		"docker_compose_raw": composeRaw, "docker_compose": composeRaw,
		"compose_parsing_version": "5",
	}); err != nil {
		t.Fatalf("insert the service: %v", err)
	}
	if err := db.Table("service_applications").Insert(ctx, db.Values{
		"id": 1000, "uuid": "a12bappaaaaaaaaaaaaaaaaa", "name": "web",
		"service_id": 100, "image": "nginx:1.27-alpine", "status": "exited",
	}); err != nil {
		t.Fatalf("insert the application: %v", err)
	}
	if err := db.Table("service_databases").Insert(ctx, db.Values{
		"id": 2000, "uuid": "a12bdbaaaaaaaaaaaaaaaaaa", "name": "postgres",
		"service_id": 100, "image": "postgres:16-alpine", "status": "exited",
	}); err != nil {
		t.Fatalf("insert the database: %v", err)
	}
}

const a12bTestKey = `-----BEGIN OPENSSH PRIVATE KEY-----
b3BlbnNzaC1rZXktdjEAAAAABG5vbmUAAAAEbm9uZQAAAAAAAAABAAAAMwAAAAtzc2gtZW
QyNTUxOQAAACBbhpqHhqv6aI67Mj9abM3DVbmcfYhZAhC7ca4d9UCevAAAAJi/QySHv0Mk
hwAAAAtzc2gtZWQyNTUxOQAAACBbhpqHhqv6aI67Mj9abM3DVbmcfYhZAhC7ca4d9UCevA
AAAECBQw4jg1WRT2IGHMncCiZhURCts2s24HoDS0thHnnRKVuGmoeGq/pojrsyP1pszcNV
uZx9iFkCELtxrh31QJ68AAAAEXNhaWxANzZmZjY2ZDJlMmRkAQIDBA==
-----END OPENSSH PRIVATE KEY-----`

// a12bDatabase opens the per-checkout database with the PHP schema.
func a12bDatabase(t *testing.T) context.Context {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the A-12b job tests")
	}
	dsn := a12bPrepareDatabase(t, baseURL)

	client := laraveltest.New(t, laravel.Options{
		Views:    resources.Views,
		Drivers:  []db.Driver{postgres.Driver},
		Jobs:     All,
		Services: laravel.BuildServices(services.New),
	}, laraveltest.Env(map[string]string{
		"APP_KEY":              "base64:MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=",
		"APP_ENV":              "testing",
		"APP_DEBUG":            "true",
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

	return client.Context()
}

// a12bPrepareDatabase creates the tables this test needs from the PHP schema.
func a12bPrepareDatabase(t *testing.T, baseURL string) string {
	t.Helper()

	name := dbname.Name("coolify_a12b_jobs")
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
	for _, table := range a12bTables {
		if _, err := db.Exec(ctx, "drop table if exists "+table+" cascade"); err != nil {
			t.Fatalf("drop %s: %v", table, err)
		}
		ddl, err := e17bCreateTableSQL(string(dump), table)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, ddl); err != nil {
			t.Fatalf("create %s: %v", table, err)
		}
		if table == "taggables" {
			continue
		}
		sequence := table + "_id_seq"
		if _, err := db.Exec(ctx, "create sequence if not exists "+sequence); err != nil {
			t.Fatalf("create the %s sequence: %v", sequence, err)
		}
		if _, err := db.Exec(ctx, "alter table "+table+" alter column id set default nextval('"+sequence+"'::regclass)"); err != nil {
			t.Fatalf("give %s a generated id: %v", table, err)
		}
		if _, err := db.Exec(ctx, "select setval('"+sequence+"', 500)"); err != nil {
			t.Fatalf("start %s above the fixture rows: %v", sequence, err)
		}
	}

	return targetURL.String()
}

var a12bTables = []string{
	"environment_variables",
	"instance_settings",
	"private_keys",
	"projects",
	"environments",
	"server_settings",
	"servers",
	"standalone_dockers",
	"standalone_postgresqls",
	"service_applications",
	"service_databases",
	"services",
	"teams",
}
