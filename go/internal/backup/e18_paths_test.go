package backup

import (
	"testing"
	"time"
)

func TestE18BackupPaths(t *testing.T) {
	run := E18Run{
		Now:      time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		TeamName: "Golden Team",
		TeamID:   1,
		Server:   E18Server{IP: "10.0.0.1", User: "root"},
		Target: E18Target{
			Kind: "postgresql",
			UUID: "goldenpostgres0000000001",
			Name: "golden-postgres",
		},
	}

	tests := []struct {
		kind     string
		database string
		dumpAll  bool
		want     string
	}{
		{kind: "postgresql", database: "orders", want: "/pg-dump-orders-1767225600-exec.dmp"},
		{kind: "postgresql", database: "orders", dumpAll: true, want: "/pg-dump-all-1767225600-exec.gz"},
		{kind: "mysql", database: "orders", want: "/mysql-dump-orders-1767225600-exec.dmp"},
		{kind: "mariadb", database: "orders", want: "/mariadb-dump-orders-1767225600-exec.dmp"},
		{kind: "mongodb", database: "orders:audit", want: "/mongo-dump-orders-1767225600-exec.tar.gz"},
		{kind: "mongodb", database: "*", want: "/mongo-dump-all-1767225600-exec.tar.gz"},
		{kind: "clickhouse", database: "default", want: "/clickhouse-backup-1767225600-exec.zip"},
		{kind: "sqlite", database: "app.db", want: "/sqlite-backup-app.db-1767225600-exec.gz"},
	}

	for _, test := range tests {
		run.Target.Kind = test.kind
		run.Target.DumpAll = test.dumpAll
		if got := run.e18BackupFilename(test.database, "exec"); got != test.want {
			t.Errorf("%s %q = %q, want %q", test.kind, test.database, got, test.want)
		}
	}

	if got, want := run.e18BackupDir(), "/data/coolify/backups/databases/golden-team-1/golden-postgres-goldenpostgres0000000001"; got != want {
		t.Errorf("backup dir = %q, want %q", got, want)
	}

	instance := E18Run{
		Server: E18Server{IP: "10.0.0.1"},
		Target: E18Target{Kind: "postgresql", IsInstance: true},
	}
	if got, want := instance.e18BackupDir(), "/data/coolify/backups/coolify/coolify-db-10-0-0-1"; got != want {
		t.Errorf("instance backup dir = %q, want %q", got, want)
	}

	service := E18Run{
		TeamName: "Golden Team",
		TeamID:   1,
		Target:   E18Target{Kind: "postgresql", IsService: true, Name: "db", ServiceName: "Golden Supabase", ServiceUUID: "goldenservice0000000001"},
	}
	if got, want := service.e18BackupDir(), "/data/coolify/backups/databases/golden-team-1/golden-supabase-db-goldenservice0000000001"; got != want {
		t.Errorf("service backup dir = %q, want %q", got, want)
	}
}
