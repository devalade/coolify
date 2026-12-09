package backup

import (
	"strings"
	"testing"
	"time"
)

func e18TestTime(day int) time.Time {
	return time.Date(2026, 1, day, 0, 0, 0, 0, time.UTC)
}

func TestE18ExecutionsOutsideRetention(t *testing.T) {
	records := []E18ExecutionRecord{
		{ID: 1, DatabaseName: "app", CreatedAt: e18TestTime(10), Size: 100},
		{ID: 2, DatabaseName: "orders", CreatedAt: e18TestTime(9), Size: 200},
		{ID: 3, DatabaseName: "app", CreatedAt: e18TestTime(8), Size: 300},
		{ID: 4, DatabaseName: "orders", CreatedAt: e18TestTime(7), Size: 400},
		{ID: 5, DatabaseName: "removed", CreatedAt: e18TestTime(6), Size: 500},
		{ID: 6, DatabaseName: "app", CreatedAt: e18TestTime(5), Size: 600},
	}
	active := []string{"app", "orders"}

	tests := []struct {
		name     string
		amount   int32
		days     int32
		maxBytes float64
		want     []int64
	}{
		{name: "amount keeps the newest of each database", amount: 1, want: []int64{3, 6, 4, 5}},
		{name: "days measures from the newest backup", days: 2, want: []int64{6, 5}},
		{name: "storage limit keeps the newest of each database", maxBytes: 1073.7 / (1024 * 1024 * 1024), want: []int64{5, 6}},
		{name: "no limit keeps everything", want: nil},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			expired := E18ExecutionsOutsideRetention(records, test.amount, test.days, test.maxBytes, active)
			ids := make([]int64, 0, len(expired))
			for _, execution := range expired {
				ids = append(ids, execution.ID)
			}
			if len(ids) != len(test.want) {
				t.Fatalf("ids = %v, want %v", ids, test.want)
			}
			for index, id := range test.want {
				if ids[index] != id {
					t.Fatalf("ids = %v, want %v", ids, test.want)
				}
			}
		})
	}
}

func TestE18MissingBackupSchedules(t *testing.T) {
	now := e18TestTime(10)
	recent := e18TestTime(9)
	old := e18TestTime(1)
	created := e18TestTime(1)

	schedules := []E18MissingSchedule{
		{ID: 1, LastActivityAt: &recent, MissingBackupNotificationDays: 3, TeamExists: true, HasBackupFailureChannels: true},
		{ID: 2, LastActivityAt: &old, MissingBackupNotificationDays: 3, TeamExists: true, HasBackupFailureChannels: true},
		{ID: 3, LastActivityAt: &old, MissingBackupNotificationDays: 3, TeamExists: false, HasBackupFailureChannels: true},
		{ID: 4, LastActivityAt: &old, MissingBackupNotificationDays: 3, TeamExists: true, HasBackupFailureChannels: false},
		{ID: 5, LastActivityAt: &old, MissingBackupNotificationDays: 3, TeamExists: true, HasBackupFailureChannels: true, ServerTransferredAway: true},
		{ID: 6, CreatedAt: &created, MissingBackupNotificationDays: 3, TeamExists: true, HasBackupFailureChannels: true},
		{ID: 7, LastActivityAt: &old, MissingBackupNotificationDays: 0, TeamExists: true, HasBackupFailureChannels: true},
	}

	due := E18MissingBackupSchedules(now, schedules)
	got := make([]int64, 0, len(due))
	for _, schedule := range due {
		got = append(got, schedule.ID)
	}
	if len(got) != 2 || got[0] != 2 || got[1] != 6 {
		t.Fatalf("due = %v, want [2 6]", got)
	}
}

func TestE18RcloneConfig(t *testing.T) {
	hostKey := "ssh-ed25519 AAAA"
	config, err := e18RcloneConfig(E18Storage{
		Type:     E18StorageSftp,
		Endpoint: "sftp://backup@example.com:2222/files",
		Key:      "backup",
		Secret:   "fixture-storage-password",
		HostKey:  &hostKey,
	})
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	for _, line := range []string{
		"[storage]",
		"type = sftp",
		"host = example.com",
		"port = 2222",
		"shell_type = none",
		"host_keys = ssh-ed25519 AAAA",
		"user = backup",
	} {
		if !strings.Contains(config, line+"\n") {
			t.Errorf("config is missing %q:\n%s", line, config)
		}
	}
	if strings.Contains(config, "fixture-storage-password") {
		t.Error("the config carries the plain password")
	}

	if _, err := e18RcloneConfig(E18Storage{Type: E18StorageSftp, Endpoint: "sftp://example.com"}); err == nil {
		t.Error("an SFTP storage without a host key must fail")
	}

	ftps, err := e18RcloneConfig(E18Storage{Type: E18StorageFtps, Endpoint: "ftps://example.com", Secret: "fixture-storage-password"})
	if err != nil {
		t.Fatalf("ftps config: %v", err)
	}
	if !strings.Contains(ftps, "type = ftp\n") || !strings.Contains(ftps, "explicit_tls = true\n") {
		t.Errorf("ftps config = %s", ftps)
	}

	if _, err := e18RcloneConfig(E18Storage{Type: E18StorageWebdav, Endpoint: "https://example.com/\n", Secret: "fixture"}); err == nil {
		t.Error("an endpoint with a control character must fail")
	}
}

func TestE18MinioStatHasSize(t *testing.T) {
	if !e18MinioStatHasSize(`{"status":"success","type":"file","size":12}`, 12) {
		t.Error("a complete object of the size must count as uploaded")
	}
	if e18MinioStatHasSize(`{"status":"success","type":"file","size":11}`, 12) {
		t.Error("an object of another size must not count as uploaded")
	}
	if e18MinioStatHasSize("not json", 12) {
		t.Error("invalid output must not count as uploaded")
	}
}

func TestE18SplitDatabases(t *testing.T) {
	tests := []struct {
		kind  string
		value string
		want  []string
	}{
		{kind: "postgresql", value: "app, orders", want: []string{"app", "orders"}},
		{kind: "mongodb", value: "app | shop:audit", want: []string{"app", "shop:audit"}},
		{kind: "postgresql", value: " ", want: nil},
		{kind: "redis", value: "cache", want: nil},
	}
	for _, test := range tests {
		got := E18SplitDatabases(test.kind, test.value)
		if len(got) != len(test.want) {
			t.Fatalf("%s %q = %v, want %v", test.kind, test.value, got, test.want)
		}
		for index, value := range test.want {
			if got[index] != value {
				t.Fatalf("%s %q = %v, want %v", test.kind, test.value, got, test.want)
			}
		}
	}
}

func TestE18MysqlLoginArguments(t *testing.T) {
	tests := []struct {
		name     string
		account  *e18MysqlAccount
		password string
		want     string
	}{
		{name: "root with its password", account: &e18MysqlAccount{User: "root", Password: "rootpass"}, want: "-u root -p'rootpass'"},
		{name: "application user skips tablespaces", account: &e18MysqlAccount{User: "app", Password: "apppass"}, want: "-u 'app' -p'apppass' --no-tablespaces"},
		{name: "standalone database uses the root password", password: "rootpass", want: "-u root -p'rootpass'"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := e18MysqlDumpLoginArguments(test.account, test.password); got != test.want {
				t.Errorf("login = %q, want %q", got, test.want)
			}
		})
	}
}
