package golden_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"app/internal/database"
	"app/internal/ssh"
	"app/tests/golden"
)

// e12BatchShell is the remote shell that the SSH runner starts for a batch.
const e12BatchShell = `sh -c "if command -v bash >/dev/null 2>&1; then exec bash -se; else exec sh -se; fi"`

// e12Transport records every call of a database operation, answers the scripted
// replies of the fixture, and applies the sudo prefix of a non-root server as
// the SSH runner does.
type e12Transport struct {
	t         *testing.T
	user      string
	ip        string
	nonRoot   bool
	replies   []golden.ServerReply
	processes []golden.RecordedProcess
}

func (t *e12Transport) Run(_ context.Context, lines []string) (string, error) {
	if len(lines) == 0 {
		return "", nil
	}
	if t.nonRoot {
		lines = ssh.SudoLines(lines, t.user)
	}
	script := strings.Join(lines, "\n")
	command := "ssh -i '/tmp/e12-key' -- '" + t.user + "'@'" + t.ip + "' '" + e12BatchShell + "'"
	t.processes = append(t.processes, golden.RecordedProcess{Command: command, Input: &script})

	for _, reply := range t.replies {
		if strings.Contains(command+"\n"+script, reply.Match) {
			return reply.Stdout, nil
		}
	}

	return "", nil
}

func (t *e12Transport) Copy(_ context.Context, localPath, remotePath string) error {
	content, err := os.ReadFile(localPath)
	if err != nil {
		return err
	}
	command := "scp -i '/tmp/e12-key' -- '" + localPath + "' '" + t.user + "'@'" + t.ip + "':'" + remotePath + "'"
	t.processes = append(t.processes, golden.RecordedProcess{
		Command: command,
		Uploads: map[string]string{localPath: string(content)},
	})

	return nil
}

// TestDatabaseLifecycleMatchesThePHPTranscripts is the gate of E-12: stop,
// restart, delete, flush and import produce the transcript that the PHP app
// recorded.
func TestDatabaseLifecycleMatchesThePHPTranscripts(t *testing.T) {
	cases, err := golden.Cases("databases")
	if err != nil {
		t.Fatal(err)
	}

	ran := 0
	for _, testCase := range cases {
		if !e12Operation(testCase) {
			continue
		}
		testCase := testCase
		ran++
		t.Run(testCase.Name, func(t *testing.T) {
			fixture, err := golden.Load(testCase.Path, testCase.Variant)
			if err != nil {
				t.Fatalf("load: %v", err)
			}
			transport := &e12Transport{
				t:       t,
				user:    e12ServerField(fixture, "user", "root"),
				ip:      fixture.Server.String("ip"),
				nonRoot: e12ServerField(fixture, "user", "root") != "root",
				replies: fixture.ServerReplies,
			}

			if err := e12RunOperation(t, fixture, transport); err != nil {
				t.Fatalf("run: %v", err)
			}

			transcript, err := golden.Decode(transport.processes, map[string]string{transport.ip: fixture.Server.String("name")})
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
			golden.AssertMatchesExpected(t, document, "databases", testCase.Name, fixture.Compare)
		})
	}
	if ran == 0 {
		t.Fatal("no lifecycle database fixture found")
	}
}

// e12Operation reports whether the fixture belongs to this task.
func e12Operation(testCase golden.Case) bool {
	return strings.HasPrefix(testCase.Name, "e12-postgresql-stop") ||
		strings.HasPrefix(testCase.Name, "e12-postgresql-restart") ||
		strings.HasPrefix(testCase.Name, "e12-postgresql-delete") ||
		strings.HasPrefix(testCase.Name, "e12-postgresql-import") ||
		strings.HasPrefix(testCase.Name, "e12-mysql-import") ||
		strings.HasPrefix(testCase.Name, "e12-mongodb-import") ||
		strings.HasPrefix(testCase.Name, "e12-redis-flush") ||
		strings.HasPrefix(testCase.Name, "e12-dragonfly-flush")
}

// e12RunOperation runs the operation of the fixture through the Go engine.
func e12RunOperation(t *testing.T, fixture *golden.Fixture, transport *e12Transport) error {
	t.Helper()
	ctx := context.Background()

	switch fixture.Operation {
	case "database.stop":
		target := e12LifecycleTarget(fixture)
		_, err := database.StopDatabase(ctx, transport, target, database.StopOptions{
			ResetRestartCount:       true,
			RemoveContainer:         true,
			KeepAnonymousDataVolume: true,
		})

		return err
	case "database.restart":
		target := e12LifecycleTarget(fixture)
		resource, _ := e08PostgresResource(t, fixture)

		return database.RestartDatabase(ctx, target, func(ctx context.Context) error {
			_, err := database.StartPostgres(ctx, transport, resource)

			return err
		})
	case "database.delete":
		return database.DeleteDatabase(ctx, transport, e12LifecycleTarget(fixture))
	case "database.flush":
		return database.FlushDatabase(ctx, transport, e12LifecycleTarget(fixture))
	case "database.import":
		return e12RunImport(t, fixture, transport)
	}

	return nil
}

// e12LifecycleTarget builds the lifecycle input of a standalone database.
func e12LifecycleTarget(fixture *golden.Fixture) database.LifecycleTarget {
	databaseFixture := fixture.Database
	server := database.Server{
		UUID:         fixture.Server.String("uuid"),
		Name:         fixture.Server.String("name"),
		IP:           fixture.Server.String("ip"),
		User:         e12ServerField(fixture, "user", "root"),
		IsFunctional: true,
	}
	target := database.LifecycleTarget{
		Type:      "standalone-" + databaseFixture.String("type"),
		UUID:      databaseFixture.String("uuid"),
		Name:      databaseFixture.String("name"),
		Server:    server,
		EnableSSL: databaseFixture.Bool("enable_ssl"),
		IsPublic:  databaseFixture.Bool("is_public"),
	}
	if databaseFixture.String("type") == "postgresql" {
		target.PersistentStorages = []database.PersistentStorage{{
			Name:      "postgres-data-" + target.UUID,
			MountPath: e08PostgresDataMountPath(databaseFixture.String("image")),
		}}
	}

	return target
}

// e12RunImport builds the import input of the fixture and runs it.
func e12RunImport(t *testing.T, fixture *golden.Fixture, transport *e12Transport) error {
	t.Helper()
	databaseFixture := fixture.Database
	importFixture := fixture.Raw.Map("import")
	resource := database.ImportResource{
		Type:      "standalone-" + databaseFixture.String("type"),
		UUID:      databaseFixture.String("uuid"),
		Name:      databaseFixture.String("name"),
		Image:     databaseFixture.String("image"),
		Status:    databaseFixture.String("status"),
		ServerID:  1,
		Server:    database.Server{IP: fixture.Server.String("ip"), User: e12ServerField(fixture, "user", "root"), IsFunctional: true},
		Network:   e12Default(fixture.Destination.String("network"), "coolify"),
		Container: databaseFixture.String("uuid"),
	}
	if dialect := importFixture.String("sqlite_database"); dialect != "" {
		resource.SQLiteFiles = []string{dialect}
	}
	source := database.ImportSource{
		Type:              importFixture.String("source"),
		UploadID:          importFixture.String("upload_id"),
		Path:              importFixture.String("path"),
		DumpAll:           importFixture.Bool("dump_all"),
		ReplaceExisting:   importFixture.Bool("replace_existing"),
		KeepOwners:        importFixture.Bool("keep_owners"),
		SQLiteDatabase:    importFixture.String("sqlite_database"),
		RestoreMySQLUsers: importFixture.Bool("restore_mysql_users"),
	}
	options := database.ImportOptions{
		OperationID: "11111111-1111-4111-8111-111111111111",
		HelperImage: "coollabsio/coolify-helper:1.0.0-golden",
	}
	if source.Type == "upload" {
		path := filepath.Join(t.TempDir(), "restore")
		if err := os.WriteFile(path, []byte(importFixture.String("content")), 0o600); err != nil {
			return err
		}
		options.UploadPath = path
	}

	_, err := database.ImportDatabase(context.Background(), transport, resource, source, options)

	return err
}

// e12ServerField reads a server field that the fixture may leave out.
func e12ServerField(fixture *golden.Fixture, key, fallback string) string {
	if value := fixture.Server.String(key); value != "" {
		return value
	}

	return fallback
}

func e12Default(value, fallback string) string {
	if value == "" {
		return fallback
	}

	return value
}
