package database_test

import (
	"context"
	"strings"
	"testing"

	"app/internal/database"
)

// e12RecordingTransport returns the commands that it receives.
type e12RecordingTransport struct {
	lines []string
}

func (t *e12RecordingTransport) Run(_ context.Context, lines []string) (string, error) {
	t.lines = append(t.lines, strings.Join(lines, "\n"))

	return "", nil
}

func (t *e12RecordingTransport) Copy(context.Context, string, string) error {
	return nil
}

func TestStopDatabaseRefusesAnUnreachableServer(t *testing.T) {
	transport := &e12RecordingTransport{}
	_, err := database.StopDatabase(context.Background(), transport, database.LifecycleTarget{
		Type:   "standalone-postgresql",
		UUID:   "goldenpostgres0000000001",
		Server: database.Server{IP: "10.0.0.1", User: "root"},
	}, database.StopOptions{RemoveContainer: true})

	if err == nil || err.Error() != "Server is not functional" {
		t.Fatalf("stop of an unreachable server: got %v", err)
	}
	if len(transport.lines) != 0 {
		t.Fatalf("stop sent commands to an unreachable server: %v", transport.lines)
	}
}

func TestStopDatabaseKeepsTheClickHouseAnonymousVolume(t *testing.T) {
	transport := &e12RecordingTransport{}
	_, err := database.StopDatabase(context.Background(), transport, database.LifecycleTarget{
		Type:                   "standalone-clickhouse",
		UUID:                   "goldenclickhouse00000001",
		Server:                 database.Server{IP: "10.0.0.1", User: "root", IsFunctional: true},
		HasAnonymousDataVolume: true,
	}, database.StopOptions{RemoveContainer: true, KeepAnonymousDataVolume: true})
	if err != nil {
		t.Fatalf("stop: %v", err)
	}
	if len(transport.lines) != 1 || strings.Contains(transport.lines[0], "docker rm -f") {
		t.Fatalf("the container of an anonymous ClickHouse volume must stay: %v", transport.lines)
	}
}

func TestFlushDatabaseReturnsTheServerError(t *testing.T) {
	transport := &e12RecordingTransport{}
	err := database.FlushDatabase(context.Background(), transport, database.LifecycleTarget{
		Type:   "standalone-redis",
		UUID:   "goldenredis0000000000001",
		Server: database.Server{IP: "10.0.0.1", User: "root", IsFunctional: true},
	})
	if err == nil || err.Error() != "Failed to flush the database." {
		t.Fatalf("flush without OK: got %v", err)
	}
	if len(transport.lines) != 1 || !strings.Contains(transport.lines[0], "FLUSHALL ASYNC") {
		t.Fatalf("flush command: %v", transport.lines)
	}
}

func TestImportDatabaseRefusesTheS3SourceWithoutAStorage(t *testing.T) {
	transport := &e12RecordingTransport{}
	_, err := database.ImportDatabase(context.Background(), transport, database.ImportResource{
		Type:      "standalone-postgresql",
		UUID:      "goldenpostgres0000000001",
		Status:    "running:healthy",
		Container: "goldenpostgres0000000001",
		Server:    database.Server{IP: "10.0.0.1", User: "root", IsFunctional: true},
		Network:   "coolify",
		ServerID:  1,
	}, database.ImportSource{Type: "s3", Path: "backup.sql"}, database.ImportOptions{OperationID: "11111111-1111-4111-8111-111111111111"})

	if err == nil || err.Error() != "S3 storage was not found or has an invalid bucket." {
		t.Fatalf("S3 import without a storage: got %v", err)
	}
	if len(transport.lines) != 0 {
		t.Fatalf("S3 import without a storage sent %d calls", len(transport.lines))
	}
}
