package models_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/numeric"

	"app/bootstrap"
	"app/models"
	"app/tests/dbname"
)

// TestScheduledTaskModelsRoundTripWithPHP is the gate for M-11. It inserts the
// rows the PHP models write for scheduled tasks, their executions, the
// scheduler state and deliveries, and Docker cleanup executions, reads them
// through the Go models, compares every cast value, exercises the
// relationships, scopes and accessors, updates the rows, creates new rows
// through Go, and asks the PHP models to read all of it back.
func TestScheduledTaskModelsRoundTripWithPHP(t *testing.T) {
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

	fixture := generateM11Rows(t, php, autoload)
	dsn := prepareM11Database(t, baseURL)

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
	})).TravelTo(m11Now)
	ctx := client.Context()

	insertM11Rows(t, ctx, fixture)
	assertM11Values(t, ctx, fixture)
	assertM11Relationships(t, ctx)
	assertM11Commands(t)
	assertM11Failures(t, ctx)

	expected := updateM11Rows(t, ctx, fixture)
	createM11Rows(t, ctx, expected)

	verifyM11RowsWithPHP(t, php, autoload, dsn, fixture.AppKey, expected)
}

// m11Now is the frozen clock of the gate. It only has to be later than the
// first failure of a task that the test disables automatically.
var m11Now = time.Date(2026, time.December, 7, 12, 0, 0, 0, time.UTC)

type m11Fixture struct {
	AppKey string           `json:"app_key"`
	Rows   map[string][]row `json:"rows"`
}

// m11Tables lists the tables the gate creates, parents first.
var m11Tables = []string{
	"teams",
	"projects",
	"environments",
	"servers",
	"server_settings",
	"standalone_dockers",
	"applications",
	"services",
	"scheduled_tasks",
	"scheduled_task_executions",
	"scheduled_job_states",
	"scheduled_job_deliveries",
	"docker_cleanup_executions",
	"notification_throttles",
}

func generateM11Rows(t *testing.T, php, autoload string) m11Fixture {
	t.Helper()

	output, err := exec.Command(php, "testdata/m11/generate_rows.php", autoload).Output()
	if err != nil {
		message := ""
		if exit, ok := err.(*exec.ExitError); ok {
			message = string(exit.Stderr)
		}
		t.Fatalf("generate rows with PHP: %v: %s", err, message)
	}

	var generated m11Fixture
	decoder := json.NewDecoder(bytes.NewReader(output))
	decoder.UseNumber()
	if err := decoder.Decode(&generated); err != nil {
		t.Fatalf("decode PHP rows: %v", err)
	}

	return generated
}

func prepareM11Database(t *testing.T, baseURL string) string {
	t.Helper()

	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_m11")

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
	for i := len(m11Tables) - 1; i >= 0; i-- {
		table := m11Tables[i]
		if _, err := db.Exec(ctx, "drop table if exists "+table+" cascade"); err != nil {
			t.Fatalf("drop %s: %v", table, err)
		}

		ddl, err := createM03TableSQL(string(dump), table)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, ddl); err != nil {
			t.Fatalf("create %s: %v", table, err)
		}

		sequence := table + "_id_seq"
		if _, err := db.Exec(ctx, "create sequence if not exists "+sequence); err != nil {
			t.Fatalf("create the %s sequence: %v", sequence, err)
		}
		if _, err := db.Exec(ctx, "alter table "+table+" alter column id set default nextval('"+sequence+"'::regclass)"); err != nil {
			t.Fatalf("give %s a generated id: %v", table, err)
		}
		if _, err := db.Exec(ctx, "select setval('"+sequence+"', 1000)"); err != nil {
			t.Fatalf("start %s above the fixture rows: %v", sequence, err)
		}
	}

	return targetURL.String()
}

func insertM11Rows(t *testing.T, ctx context.Context, fixture m11Fixture) {
	t.Helper()

	for _, table := range m11Tables {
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

func assertM11Values(t *testing.T, ctx context.Context, fixture m11Fixture) {
	t.Helper()

	for _, spec := range fixture.Rows["scheduled_tasks"] {
		task, err := model.Find[models.ScheduledTask](ctx, spec.ID)
		if err != nil {
			t.Fatalf("read scheduled task %d: %v", spec.ID, err)
		}
		assertM03Plain(t, "scheduled_tasks", spec.Plain, &task)
	}

	for _, spec := range fixture.Rows["scheduled_task_executions"] {
		execution, err := model.Find[models.ScheduledTaskExecution](ctx, spec.ID)
		if err != nil {
			t.Fatalf("read scheduled task execution %d: %v", spec.ID, err)
		}
		assertM03Plain(t, "scheduled_task_executions", spec.Plain, &execution)
	}

	for _, spec := range fixture.Rows["scheduled_job_states"] {
		state, err := model.Find[models.ScheduledJobState](ctx, spec.ID)
		if err != nil {
			t.Fatalf("read scheduled job state %d: %v", spec.ID, err)
		}
		plain := m11Without(spec.Plain, "last_scheduled_for")
		assertM03Plain(t, "scheduled_job_states", plain, &state)
		m11AssertInstant(t, "scheduled_job_states.last_scheduled_for", state.LastScheduledFor, spec.Plain["last_scheduled_for"])
	}

	for _, spec := range fixture.Rows["scheduled_job_deliveries"] {
		delivery, err := model.Find[models.ScheduledJobDelivery](ctx, spec.ID)
		if err != nil {
			t.Fatalf("read scheduled job delivery %d: %v", spec.ID, err)
		}
		plain := m11Without(m11JSONColumns(spec.Plain), "scheduled_for")
		assertM03Plain(t, "scheduled_job_deliveries", plain, &delivery)
		m11AssertInstant(t, "scheduled_job_deliveries.scheduled_for", &delivery.ScheduledFor, spec.Plain["scheduled_for"])
	}

	for _, spec := range fixture.Rows["docker_cleanup_executions"] {
		execution, err := model.Find[models.DockerCleanupExecution](ctx, spec.ID)
		if err != nil {
			t.Fatalf("read docker cleanup execution %d: %v", spec.ID, err)
		}
		assertM03Plain(t, "docker_cleanup_executions", spec.Plain, &execution)
	}
}

// m11JSONColumns wraps the plain values of JSON columns in the column type, so
// the comparison encodes both sides the same way.
func m11JSONColumns(plain map[string]any) map[string]any {
	values := copyMap(plain)
	if payload, ok := values["payload"].(map[string]any); ok {
		values["payload"] = db.NewJSON(payload)
	}

	return values
}

// m11Without copies a plain value map without the columns a dedicated check
// compares.
func m11Without(plain map[string]any, columns ...string) map[string]any {
	values := copyMap(plain)
	for _, column := range columns {
		delete(values, column)
	}

	return values
}

// m11AssertInstant compares a column with a time zone by instant, because the
// driver reads it in the local zone and the PHP fixture records it in UTC.
func m11AssertInstant(t *testing.T, label string, got *time.Time, want any) {
	t.Helper()

	if got == nil {
		if want != nil {
			t.Fatalf("%s is NULL, want %v", label, want)
		}

		return
	}
	expected, ok := m03ParsePHPTimestamp(fmt.Sprint(want))
	if !ok {
		t.Fatalf("%s: expected value %v is not a timestamp", label, want)
	}
	if !got.Equal(expected) {
		t.Fatalf("%s is %s, want %v", label, got.UTC(), want)
	}
}

func assertM11Relationships(t *testing.T, ctx context.Context) {
	t.Helper()

	task, err := model.Query[models.ScheduledTask]().
		With("application.environment.project", "executions", "latest_log").
		Find(ctx, 601)
	if err != nil {
		t.Fatalf("load the application task with its relationships: %v", err)
	}
	if task.Application == nil || task.Application.Name != "Worker" {
		t.Fatalf("the task application is %+v", task.Application)
	}
	if task.Application.Environment == nil || task.Application.Environment.Project == nil {
		t.Fatalf("the task application path is %+v", task.Application)
	}
	if executionIDs := m11ExecutionIDs(task.Executions); !reflect.DeepEqual(executionIDs, []int64{702, 701, 703}) {
		t.Fatalf("the task executions are %v", executionIDs)
	}
	if task.LatestLog == nil || task.LatestLog.ID != 702 {
		t.Fatalf("the task latest log is %+v", task.LatestLog)
	}
	server, err := task.Server(ctx)
	if err != nil || server == nil || server.ID != 12 {
		t.Fatalf("the task application server is %+v, %v", server, err)
	}
	if link := task.URL("https://coolify.example.com"); link == nil ||
		*link != "https://coolify.example.com/project/projectpublicid000021/environment/environmentpublicid00031/application/applicationpublicid0101/tasks/scheduledtaskpublic0601" {
		t.Fatalf("the application task URL is %v", link)
	}

	serviceTask, err := model.Query[models.ScheduledTask]().
		With("service.environment.project").
		Find(ctx, 602)
	if err != nil {
		t.Fatalf("load the service task with its relationships: %v", err)
	}
	if serviceTask.Service == nil || serviceTask.Service.Name != "Worker stack" {
		t.Fatalf("the task service is %+v", serviceTask.Service)
	}
	server, err = serviceTask.Server(ctx)
	if err != nil || server == nil || server.ID != 12 {
		t.Fatalf("the task service server is %+v, %v", server, err)
	}
	if link := serviceTask.URL("https://coolify.example.com"); link == nil ||
		*link != "https://coolify.example.com/project/projectpublicid000021/environment/environmentpublicid00031/service/servicepublicid000151/tasks/scheduledtaskpublic0602" {
		t.Fatalf("the service task URL is %v", link)
	}

	execution, err := model.Query[models.ScheduledTaskExecution]().With("scheduled_task").Find(ctx, 701)
	if err != nil {
		t.Fatalf("load the execution with its task: %v", err)
	}
	if execution.ScheduledTask == nil || execution.ScheduledTask.ID != 601 {
		t.Fatalf("the execution task is %+v", execution.ScheduledTask)
	}

	cleanup, err := model.Query[models.DockerCleanupExecution]().With("server").Find(ctx, 901)
	if err != nil {
		t.Fatalf("load the cleanup execution with its server: %v", err)
	}
	if cleanup.Server == nil || cleanup.Server.Name != "Primary" {
		t.Fatalf("the cleanup server is %+v", cleanup.Server)
	}

	tasks, err := models.ScheduledTasksOwnedByTeam(9).Get(ctx)
	if err != nil {
		t.Fatalf("list the team tasks: %v", err)
	}
	ids := make([]int64, 0, len(tasks))
	for _, task := range tasks {
		ids = append(ids, task.ID)
	}
	if !reflect.DeepEqual(ids, []int64{603, 601, 602}) {
		t.Fatalf("the team tasks are %v", ids)
	}

	onHost, err := model.Query[models.ScheduledTaskExecution]().
		Scope(models.ScheduledTaskExecutionsOnThisHost).
		Get(ctx)
	if err != nil {
		t.Fatalf("list this host's executions: %v", err)
	}
	wantHost := []int64{701, 703}
	if host, err := os.Hostname(); err == nil && host == "old-worker" {
		wantHost = []int64{701, 702, 703, 704}
	}
	sort.Slice(onHost, func(i, j int) bool { return onHost[i].ID < onHost[j].ID })
	if hostIDs := m11ExecutionIDs(onHost); !reflect.DeepEqual(hostIDs, wantHost) {
		t.Fatalf("this host's executions are %v", hostIDs)
	}
}

func m11ExecutionIDs(executions []models.ScheduledTaskExecution) []int64 {
	ids := make([]int64, 0, len(executions))
	for _, execution := range executions {
		ids = append(ids, execution.ID)
	}

	return ids
}

func assertM11Commands(t *testing.T) {
	t.Helper()

	cases := []struct {
		task    models.ScheduledTask
		want    string
		wantErr error
	}{
		{
			task: models.ScheduledTask{UseShell: true, Command: "php artisan report:nightly"},
			want: `sh -c 'php artisan report:nightly'`,
		},
		{
			task: models.ScheduledTask{UseShell: true, Command: "echo 'hi'"},
			want: `sh -c 'echo '\''hi'\'''`,
		},
		{
			task: models.ScheduledTask{UseShell: false, Command: `php artisan worker:ping --arg="a b"`},
			want: `'php' 'artisan' 'worker:ping' '--arg=a b'`,
		},
		{
			task: models.ScheduledTask{UseShell: false, Command: `  printf   '%s\n'  a\ b `},
			want: `'printf' '%s\n' 'a b'`,
		},
		{
			task:    models.ScheduledTask{UseShell: false, Command: "   "},
			wantErr: models.ErrScheduledTaskEmptyCommand,
		},
		{
			task:    models.ScheduledTask{UseShell: false, Command: "echo 'open"},
			wantErr: models.ErrScheduledTaskUnclosedQuote,
		},
	}
	for _, testCase := range cases {
		got, err := testCase.task.ContainerCommand()
		if testCase.wantErr != nil {
			if !errors.Is(err, testCase.wantErr) {
				t.Fatalf("the command %q returns %v, want %v", testCase.task.Command, err, testCase.wantErr)
			}

			continue
		}
		if err != nil || got != testCase.want {
			t.Fatalf("the command %q is %q, %v; want %q", testCase.task.Command, got, err, testCase.want)
		}
	}
}

func assertM11Failures(t *testing.T, ctx context.Context) {
	t.Helper()

	applicationTask, err := model.Find[models.ScheduledTask](ctx, 601)
	if err != nil {
		t.Fatalf("read the application task: %v", err)
	}
	released, err := applicationTask.RecordSuccess(ctx)
	if err != nil {
		t.Fatalf("record the success: %v", err)
	}
	if !released {
		t.Fatal("a task that failed before did not release its failure notification")
	}
	if applicationTask.ConsecutiveFailures != 0 || applicationTask.FailingSince != nil {
		t.Fatalf("the success streak is %d since %v", applicationTask.ConsecutiveFailures, applicationTask.FailingSince)
	}
	if throttled, err := models.NotificationWasSent(ctx, models.ScheduledTaskMorph, 601, models.ScheduledTaskFailedNotification); err != nil || throttled {
		t.Fatalf("the released failure throttle is %v, %v", throttled, err)
	}

	serviceTask, err := model.Find[models.ScheduledTask](ctx, 602)
	if err != nil {
		t.Fatalf("read the service task: %v", err)
	}
	disabled, err := serviceTask.RecordFailure(ctx)
	if err != nil {
		t.Fatalf("record the failure: %v", err)
	}
	if !disabled {
		t.Fatal("a task that failed ten times in a row since a day ago was not disabled")
	}
	reloaded, err := model.Find[models.ScheduledTask](ctx, 602)
	if err != nil {
		t.Fatalf("reread the disabled task: %v", err)
	}
	if reloaded.Enabled || reloaded.ConsecutiveFailures != 10 {
		t.Fatalf("the disabled task is enabled=%v with %d failures", reloaded.Enabled, reloaded.ConsecutiveFailures)
	}
	if reloaded.DisabledReason == nil ||
		*reloaded.DisabledReason != "Disabled automatically after 10 failed runs in a row since 2026-12-01 00:00:00 UTC." {
		t.Fatalf("the disabled reason is %v", reloaded.DisabledReason)
	}
}

func updateM11Rows(t *testing.T, ctx context.Context, fixture m11Fixture) map[string][]row {
	t.Helper()

	expected := map[string][]row{}
	for _, table := range []string{
		"scheduled_tasks",
		"scheduled_task_executions",
		"scheduled_job_states",
		"scheduled_job_deliveries",
		"docker_cleanup_executions",
	} {
		for _, spec := range fixture.Rows[table] {
			expected[table] = append(expected[table], row{ID: spec.ID, Plain: copyMap(spec.Plain)})
		}
	}

	// The failure handling before this step reset the streak of 601 and
	// disabled 602.
	m11SetPlain(t, expected, "scheduled_tasks", 601, map[string]any{
		"consecutive_failures": 0,
		"failing_since":        nil,
	})
	m11SetPlain(t, expected, "scheduled_tasks", 602, map[string]any{
		"enabled":              false,
		"consecutive_failures": 10,
		"disabled_reason":      "Disabled automatically after 10 failed runs in a row since 2026-12-01 00:00:00 UTC.",
	})

	task, err := model.Find[models.ScheduledTask](ctx, 601)
	if err != nil {
		t.Fatalf("read the application task: %v", err)
	}
	if err := model.Update(ctx, &task, db.Values{
		"name":      "Nightly report v2",
		"command":   "php artisan report --fast",
		"frequency": "30 4 * * *",
		"container": nil,
		"timeout":   450,
		"use_shell": false,
	}); err != nil {
		t.Fatalf("update the application task: %v", err)
	}
	m11SetPlain(t, expected, "scheduled_tasks", 601, map[string]any{
		"name":      "Nightly report v2",
		"command":   "php artisan report --fast",
		"frequency": "30 4 * * *",
		"container": nil,
		"timeout":   450,
		"use_shell": false,
	})

	// Re-enabling a task starts a new streak and forgets why it was disabled.
	disabledTask, err := model.Find[models.ScheduledTask](ctx, 603)
	if err != nil {
		t.Fatalf("read the disabled task: %v", err)
	}
	if disabledTask.DisabledReason == nil {
		t.Fatal("the disabled fixture task has no reason")
	}
	if err := model.Update(ctx, &disabledTask, db.Values{"enabled": true}); err != nil {
		t.Fatalf("re-enable the task: %v", err)
	}
	m11SetPlain(t, expected, "scheduled_tasks", 603, map[string]any{
		"enabled":              true,
		"consecutive_failures": 0,
		"failing_since":        nil,
		"disabled_reason":      nil,
	})
	if throttled, err := models.NotificationWasSent(ctx, models.ScheduledTaskMorph, 603, models.ScheduledTaskFailedNotification); err != nil || throttled {
		t.Fatalf("the re-enabled task keeps its failure throttle: %v, %v", throttled, err)
	}

	execution, err := model.Find[models.ScheduledTaskExecution](ctx, 701)
	if err != nil {
		t.Fatalf("read the execution: %v", err)
	}
	if err := model.Update(ctx, &execution, db.Values{
		"status":        models.ScheduledTaskExecutionFailed,
		"message":       "retry failed",
		"retry_count":   3,
		"duration":      numeric.MustParse("3.25"),
		"error_details": "exit status 2",
		"finished_at":   m11Now,
	}); err != nil {
		t.Fatalf("update the execution: %v", err)
	}
	execution, err = model.Find[models.ScheduledTaskExecution](ctx, 701)
	if err != nil {
		t.Fatalf("reread the execution: %v", err)
	}
	m11SetPlain(t, expected, "scheduled_task_executions", 701, map[string]any{
		"status":        "failed",
		"message":       "retry failed",
		"retry_count":   3,
		"duration":      3.25,
		"error_details": "exit status 2",
		"finished_at":   m11PHPTime(*execution.FinishedAt),
	})

	state, err := model.Find[models.ScheduledJobState](ctx, 801)
	if err != nil {
		t.Fatalf("read the job state: %v", err)
	}
	later := m11Now.Add(5 * time.Minute)
	if err := model.Update(ctx, &state, db.Values{"last_scheduled_for": later}); err != nil {
		t.Fatalf("update the job state: %v", err)
	}
	state, err = model.Find[models.ScheduledJobState](ctx, 801)
	if err != nil {
		t.Fatalf("reread the job state: %v", err)
	}
	m11SetPlain(t, expected, "scheduled_job_states", 801, map[string]any{
		"last_scheduled_for": m11PHPTime(*state.LastScheduledFor),
	})

	delivery, err := model.Find[models.ScheduledJobDelivery](ctx, 851)
	if err != nil {
		t.Fatalf("read the job delivery: %v", err)
	}
	if err := model.Update(ctx, &delivery, db.Values{
		"status":      models.ScheduledJobDeliveryEnqueued,
		"claim_token": "claim-851",
		"enqueued_at": m11Now,
		"payload":     map[string]any{"task_id": 601, "occurrence": "def"},
	}); err != nil {
		t.Fatalf("update the job delivery: %v", err)
	}
	delivery, err = model.Find[models.ScheduledJobDelivery](ctx, 851)
	if err != nil {
		t.Fatalf("reread the job delivery: %v", err)
	}
	m11SetPlain(t, expected, "scheduled_job_deliveries", 851, map[string]any{
		"status":      "enqueued",
		"claim_token": "claim-851",
		"enqueued_at": m11PHPTime(*delivery.EnqueuedAt),
		"payload":     map[string]any{"task_id": 601, "occurrence": "def"},
	})

	cleanup, err := model.Find[models.DockerCleanupExecution](ctx, 901)
	if err != nil {
		t.Fatalf("read the cleanup execution: %v", err)
	}
	if err := model.Update(ctx, &cleanup, db.Values{
		"status":      models.DockerCleanupExecutionSuccess,
		"message":     "Reclaimed 1GB",
		"cleanup_log": `[{"command":"docker image prune -af","output":"deleted"}]`,
		"finished_at": m11Now,
	}); err != nil {
		t.Fatalf("update the cleanup execution: %v", err)
	}
	cleanup, err = model.Find[models.DockerCleanupExecution](ctx, 901)
	if err != nil {
		t.Fatalf("reread the cleanup execution: %v", err)
	}
	m11SetPlain(t, expected, "docker_cleanup_executions", 901, map[string]any{
		"status":      "success",
		"message":     "Reclaimed 1GB",
		"cleanup_log": `[{"command":"docker image prune -af","output":"deleted"}]`,
		"finished_at": m11DBTime(*cleanup.FinishedAt),
	})

	return expected
}

func createM11Rows(t *testing.T, ctx context.Context, expected map[string][]row) {
	t.Helper()

	applicationID := int64(101)
	task := models.ScheduledTask{
		Name:          "Hourly sync",
		Command:       "php artisan sync",
		Frequency:     "0 * * * *",
		TeamID:        9,
		ApplicationID: &applicationID,
		Timeout:       120,
		Enabled:       true,
		UseShell:      true,
	}
	if err := model.Create(ctx, &task); err != nil {
		t.Fatalf("create the scheduled task: %v", err)
	}
	if len(task.UUID) != 24 {
		t.Fatalf("the generated task uuid is %q", task.UUID)
	}
	task, err := model.Find[models.ScheduledTask](ctx, task.ID)
	if err != nil {
		t.Fatalf("reread the created task: %v", err)
	}
	expected["scheduled_tasks"] = append(expected["scheduled_tasks"], row{ID: task.ID, Plain: map[string]any{
		"uuid":                 task.UUID,
		"enabled":              true,
		"name":                 "Hourly sync",
		"command":              "php artisan sync",
		"frequency":            "0 * * * *",
		"container":            nil,
		"timeout":              120,
		"use_shell":            true,
		"team_id":              int64(9),
		"application_id":       applicationID,
		"service_id":           nil,
		"consecutive_failures": 0,
		"failing_since":        nil,
		"disabled_reason":      nil,
		"created_at":           m11PHPTime(*task.CreatedAt),
	}})

	execution := models.ScheduledTaskExecution{
		ScheduledTaskID: task.ID,
		Status:          models.ScheduledTaskExecutionSuccess,
		Message:         m11StringPointer("synced"),
		Duration:        m11Decimal(t, "1.75"),
	}
	if err := model.Create(ctx, &execution); err != nil {
		t.Fatalf("create the execution: %v", err)
	}
	if len(execution.UUID) != 24 || execution.WorkerHost == nil {
		t.Fatalf("the created execution hooks did not run: %+v", execution)
	}
	expectedExecution, err := model.Find[models.ScheduledTaskExecution](ctx, execution.ID)
	if err != nil {
		t.Fatalf("reread the created execution: %v", err)
	}
	expected["scheduled_task_executions"] = append(expected["scheduled_task_executions"], row{ID: execution.ID, Plain: map[string]any{
		"uuid":              expectedExecution.UUID,
		"status":            "success",
		"message":           "synced",
		"scheduled_task_id": task.ID,
		"retry_count":       0,
		"duration":          1.75,
		"error_details":     nil,
		"worker_host":       *expectedExecution.WorkerHost,
		"started_at":        nil,
		"finished_at":       nil,
		"created_at":        m11PHPTime(*expectedExecution.CreatedAt),
	}})

	state := models.ScheduledJobState{ScheduleKey: "scheduled-task-" + strconv.FormatInt(task.ID, 10)}
	if err := model.Create(ctx, &state); err != nil {
		t.Fatalf("create the job state: %v", err)
	}
	if len(state.UUID) != 24 {
		t.Fatalf("the generated state uuid is %q", state.UUID)
	}
	expected["scheduled_job_states"] = append(expected["scheduled_job_states"], row{ID: state.ID, Plain: map[string]any{
		"uuid":               state.UUID,
		"schedule_key":       state.ScheduleKey,
		"last_scheduled_for": nil,
	}})

	delivery := models.ScheduledJobDelivery{
		ScheduleKey:  state.ScheduleKey,
		ScheduledFor: m11Now,
		JobType:      "scheduled-task",
		ResourceID:   task.ID,
		Payload:      m11JSONMap(map[string]any{"task_id": task.ID}),
		Status:       models.ScheduledJobDeliveryPending,
	}
	if err := model.Create(ctx, &delivery); err != nil {
		t.Fatalf("create the job delivery: %v", err)
	}
	if len(delivery.UUID) != 24 {
		t.Fatalf("the generated delivery uuid is %q", delivery.UUID)
	}
	createdDelivery, err := model.Find[models.ScheduledJobDelivery](ctx, delivery.ID)
	if err != nil {
		t.Fatalf("reread the created delivery: %v", err)
	}
	expected["scheduled_job_deliveries"] = append(expected["scheduled_job_deliveries"], row{ID: delivery.ID, Plain: map[string]any{
		"uuid":          createdDelivery.UUID,
		"schedule_key":  createdDelivery.ScheduleKey,
		"scheduled_for": m11PHPTime(createdDelivery.ScheduledFor),
		"job_type":      "scheduled-task",
		"resource_id":   task.ID,
		"payload":       map[string]any{"task_id": task.ID},
		"status":        "pending",
		"claim_token":   nil,
		"enqueued_at":   nil,
		"started_at":    nil,
	}})

	cleanup := models.DockerCleanupExecution{ServerID: 12, Status: models.DockerCleanupExecutionRunning}
	if err := model.Create(ctx, &cleanup); err != nil {
		t.Fatalf("create the cleanup execution: %v", err)
	}
	if len(cleanup.UUID) != 24 {
		t.Fatalf("the generated cleanup uuid is %q", cleanup.UUID)
	}
	createdCleanup, err := model.Find[models.DockerCleanupExecution](ctx, cleanup.ID)
	if err != nil {
		t.Fatalf("reread the created cleanup: %v", err)
	}
	expected["docker_cleanup_executions"] = append(expected["docker_cleanup_executions"], row{ID: cleanup.ID, Plain: map[string]any{
		"uuid":        createdCleanup.UUID,
		"status":      "running",
		"message":     nil,
		"cleanup_log": nil,
		"server_id":   int64(12),
		"finished_at": nil,
		"created_at":  m11PHPTime(*createdCleanup.CreatedAt),
	}})
}

func m11SetPlain(t *testing.T, expected map[string][]row, table string, id int64, values map[string]any) {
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

func verifyM11RowsWithPHP(t *testing.T, php, autoload, dsn, appKey string, rows map[string][]row) {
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

	command := exec.Command(php, "testdata/m11/verify_rows.php", autoload)
	command.Stdin = bytes.NewReader(input)

	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		t.Fatalf("PHP read the rows Go wrote: %v: %s", err, stderr.String())
	}
}

func m11PHPTime(value time.Time) string {
	return value.UTC().Format("2006-01-02T15:04:05.000000Z")
}

// m11DBTime is the form of a column that the PHP model does not cast, which
// returns the stored text.
func m11DBTime(value time.Time) string {
	return value.UTC().Format("2006-01-02 15:04:05")
}

func m11StringPointer(value string) *string {
	return &value
}

func m11Decimal(t *testing.T, value string) *numeric.Decimal {
	t.Helper()

	decimal, err := numeric.Parse(value)
	if err != nil {
		t.Fatalf("parse %q: %v", value, err)
	}

	return &decimal
}

func m11JSONMap(values map[string]any) *db.JSON[map[string]any] {
	column := db.NewJSON(values)

	return &column
}
