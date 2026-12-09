package golden_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"app/internal/backup"
	"app/internal/ssh"
	"app/tests/golden"
)

// e18Recorder records every batch that a backup sends and answers the scripted
// replies of the fixture.
type e18Recorder struct {
	user      string
	ip        string
	nonRoot   bool
	replies   []golden.ServerReply
	processes []golden.RecordedProcess
}

func (r *e18Recorder) Run(_ context.Context, lines []string) (string, error) {
	if len(lines) == 0 {
		return "", nil
	}
	script := strings.Join(lines, "\n")
	if r.nonRoot {
		script = strings.Join(ssh.SudoLines(lines, r.user), "\n")
	}
	command := "ssh -i '/tmp/e18-key' -- '" + r.user + "'@'" + r.ip + "' '" + backup.E18BatchShell + "'"
	r.processes = append(r.processes, golden.RecordedProcess{Command: command, Input: &script})

	return e18Reply(r.replies, command+"\n"+script)
}

func (r *e18Recorder) RunWithInput(_ context.Context, lines []string, input string) (string, error) {
	if len(lines) != 1 {
		return "", fmt.Errorf("stdin batch of %d lines", len(lines))
	}
	command := "ssh -i '/tmp/e18-key' -- '" + r.user + "'@'" + r.ip + "' '" + lines[0] + "'"
	r.processes = append(r.processes, golden.RecordedProcess{Command: command, Input: &input})

	return e18Reply(r.replies, command+"\n"+input)
}

func e18Reply(replies []golden.ServerReply, haystack string) (string, error) {
	for _, reply := range replies {
		if !strings.Contains(haystack, reply.Match) {
			continue
		}
		if reply.ExitCode != 0 {
			message := strings.TrimSpace(reply.Stderr)
			if message == "" {
				message = strings.TrimSpace(reply.Stdout)
			}
			if message == "" {
				message = fmt.Sprintf("command failed with exit code %d", reply.ExitCode)
			}

			return reply.Stdout, fmt.Errorf("%s", message)
		}

		return reply.Stdout, nil
	}

	return "", nil
}

// TestDatabaseBackupGoldenTranscripts runs every fixture of
// tests/Fixtures/golden/backups through the engine and compares the calls with
// the transcript of the PHP job.
func TestDatabaseBackupGoldenTranscripts(t *testing.T) {
	cases, err := golden.Cases("backups")
	if err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatal("no backup fixtures")
	}

	for _, testCase := range cases {
		testCase := testCase
		t.Run(testCase.Name, func(t *testing.T) {
			fixture, err := golden.Load(testCase.Path, testCase.Variant)
			if err != nil {
				t.Fatalf("load: %v", err)
			}

			run := e18RunFromFixture(t, fixture)
			recorder := &e18Recorder{
				user:    run.Server.User,
				ip:      run.Server.IP,
				nonRoot: run.Server.IsNonRoot(),
				replies: fixture.ServerReplies,
			}

			result, runErr := backup.RunDatabaseBackup(context.Background(), recorder, run)

			transcript, err := golden.Decode(recorder.processes, map[string]string{run.Server.IP: run.Server.Name})
			if err != nil {
				t.Fatalf("decode: %v", err)
			}
			transcript = golden.Normalize(transcript, nil)

			document := golden.Document{
				Operation: fixture.Operation,
				Calls:     transcript.Calls,
				Files:     transcript.Files,
				HTTP:      []golden.HTTPCall{},
			}
			if runErr != nil {
				message := runErr.Error()
				document.Error = &message
			}
			golden.AssertMatchesExpected(t, document, "backups", testCase.Name, fixture.Compare)

			e18AssertExpectations(t, fixture, result, runErr)
		})
	}
}

// e18RunFromFixture builds the run that the fixture describes.
func e18RunFromFixture(t *testing.T, fixture *golden.Fixture) backup.E18Run {
	t.Helper()

	spec := fixture.Database
	schedule := fixture.Raw.Map("backup")
	databases := []string{}
	for _, item := range schedule.List("databases") {
		if name, ok := item.(string); ok {
			databases = append(databases, name)
		}
	}
	executionUUIDs := []string{}
	for _, item := range schedule.List("new_execution_uuids") {
		if id, ok := item.(string); ok {
			executionUUIDs = append(executionUUIDs, id)
		}
	}
	next := 0

	target := backup.E18Target{
		Kind:                spec.String("type"),
		UUID:                spec.String("uuid"),
		Name:                spec.String("name"),
		Image:               spec.String("image"),
		ContainerName:       spec.String("container_name"),
		DirectoryName:       spec.String("directory_name"),
		IsService:           spec.Bool("is_service"),
		ServiceUUID:         spec.String("service_uuid"),
		ServiceName:         spec.String("service_name"),
		Databases:           databases,
		DumpAll:             schedule.Bool("dump_all"),
		IsInstance:          spec.Bool("is_instance"),
		PostgresUser:        spec.String("postgres_user"),
		PostgresPassword:    spec.String("postgres_password"),
		MysqlRootPassword:   spec.String("mysql_root_password"),
		MariadbRootPassword: spec.String("mariadb_root_password"),
		MongoInternalURL:    spec.String("internal_db_url"),
		MongoRootUsername:   spec.String("mongo_initdb_root_username"),
		MongoRootPassword:   spec.String("mongo_initdb_root_password"),
		PostgresDatabase:    spec.String("postgres_db"),
		MysqlDatabase:       spec.String("mysql_database"),
		MariadbDatabase:     spec.String("mariadb_database"),
		ClickhouseDatabase:  spec.String("clickhouse_db"),
	}
	for _, item := range spec.List("sqlite_databases") {
		if name, ok := item.(string); ok {
			target.SqliteDatabases = append(target.SqliteDatabases, name)
		}
	}

	storages := []backup.E18Storage{}
	for _, item := range fixture.Raw.List("storages") {
		storage, ok := item.(golden.Map)
		if !ok {
			t.Fatalf("storage %v is not a mapping", item)
		}
		storages = append(storages, backup.E18Storage{
			Name:                storage.String("name"),
			Type:                storage.String("type"),
			Bucket:              storage.String("bucket"),
			Endpoint:            storage.String("endpoint"),
			Region:              storage.String("region"),
			Key:                 storage.String("key"),
			Secret:              storage.String("secret"),
			SkipTLSVerification: storage.Bool("skip_tls_verification"),
			UsePathStyle:        storage.Bool("use_path_style"),
		})
	}

	server := backup.E18Server{
		Name: fixture.Server.String("name"),
		IP:   fixture.Server.String("ip"),
		User: fixture.Server.String("user"),
	}
	if server.User == "" {
		server.User = "root"
	}

	var previousS3StorageID *int64
	if value, ok := schedule.Get("previous_s3_storage_id"); ok {
		if number, isInt := value.(int64); isInt {
			previousS3StorageID = &number
		}
	}

	return backup.E18Run{
		Now:                 fixture.Now,
		TeamName:            fixture.Team.String("name"),
		TeamID:              int64(fixture.Team.Int("id")),
		Server:              server,
		Target:              target,
		SaveS3:              schedule.Bool("save_s3"),
		DisableLocalBackup:  schedule.Bool("disable_local_backup"),
		PreviousS3StorageID: previousS3StorageID,
		Storages:            storages,
		HelperImage:         "docker.io/coollabsio/coolify-helper:" + fixture.Versions.Helper,
		Network:             "coolify",
		TimeoutSeconds:      schedule.Int("timeout"),
		NewExecutionUUID: func() string {
			if next < len(executionUUIDs) {
				id := executionUUIDs[next]
				next++

				return id
			}
			next++

			return fmt.Sprintf("goldenexecution%016d", next)
		},
		Sleep: func(time.Duration) {},
	}
}

// e18AssertExpectations checks the parts of a run that a transcript cannot
// show: the execution rows and the top-level error.
func e18AssertExpectations(t *testing.T, fixture *golden.Fixture, result backup.E18Result, runErr error) {
	t.Helper()

	expect := fixture.Raw.Map("expect")
	if expect == nil {
		return
	}
	if len(result.Executions) != len(expect.List("executions")) {
		t.Fatalf("%d executions, want %d: %+v", len(result.Executions), len(expect.List("executions")), result.Executions)
	}
	for index, item := range expect.List("executions") {
		want, ok := item.(golden.Map)
		if !ok {
			t.Fatalf("expectation %d is not a mapping", index)
		}
		got := result.Executions[index]
		if want.String("database_name") != got.DatabaseName {
			t.Errorf("execution %d database_name = %q, want %q", index, got.DatabaseName, want.String("database_name"))
		}
		if want.String("status") != got.Status {
			t.Errorf("execution %d status = %q, want %q", index, got.Status, want.String("status"))
		}
		if size := want.Int("size"); int64(size) != got.Size {
			t.Errorf("execution %d size = %d, want %d", index, got.Size, size)
		}
		if value, present := want.Get("s3_uploaded"); present && value != nil {
			flag, isFlag := value.(bool)
			if !isFlag {
				t.Fatalf("expectation %d s3_uploaded is not a bool", index)
			}
			if got.S3Uploaded == nil || *got.S3Uploaded != flag {
				t.Errorf("execution %d s3_uploaded = %v, want %v", index, got.S3Uploaded, flag)
			}
		}
		if value, present := want.Get("message"); present && value != nil {
			text, isText := value.(string)
			if !isText {
				t.Fatalf("expectation %d message is not a string", index)
			}
			if got.Message == nil || !strings.Contains(*got.Message, text) {
				t.Errorf("execution %d message = %v, want it to contain %q", index, e18Deref(got.Message), text)
			}
		}
	}
	if value, present := expect.Get("skipped"); present && value != nil {
		text, isText := value.(string)
		if !isText || result.Skipped != text {
			t.Errorf("skipped = %q, want %v", result.Skipped, value)
		}
	}
	if want := expect.Bool("undetermined"); want != result.Undetermined {
		t.Errorf("undetermined = %v, want %v", result.Undetermined, want)
	}
	if want := expect.Bool("disable_save_s3"); want != result.DisableSaveS3 {
		t.Errorf("disable save_s3 = %v, want %v", result.DisableSaveS3, want)
	}
	if value, present := expect.Get("error"); present && value != nil {
		text, isText := value.(string)
		if !isText {
			t.Fatalf("expect error is not a string")
		}
		if runErr == nil {
			t.Errorf("error is nil, want %q", text)
		}
	}
}

func e18Deref(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}
