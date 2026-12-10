package jobs

// J-03 gate: one unit test per cleanup job, plus the decision tables of the
// container, process, and time parsing the jobs read.

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/cache"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/queuetest"

	"app/models"
	"app/resources"
	"app/services"
	"app/tests/dbname"
)

func TestJ03ParseHelperContainers(t *testing.T) {
	output := `[{"ID":"aaa","Names":"goldendeployment00000001","Image":"docker.io/coollabsio/coolify-helper:1"},
		{"ID":"","Names":"no-id","Image":"x"},
		{"ID":"bbb","Names":"","Image":"x"},
		"not an object"]`
	containers, err := j03ParseHelperContainers(output)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(containers) != 1 || containers[0].ID != "aaa" {
		t.Fatalf("containers = %+v", containers)
	}
	if empty, err := j03ParseHelperContainers("null"); err != nil || empty != nil {
		t.Fatalf("null = %+v, %v", empty, err)
	}
}

func TestJ03HelperContainersToRemove(t *testing.T) {
	containers := []j03DockerContainer{
		{ID: "1", Names: "goldendeployment00000001"},
		{ID: "2", Names: "goldendeployment00000002"},
		{ID: "3", Names: "backup-of-orphan"},
		{ID: "4", Names: "backup-of-running"},
		{ID: "5", Names: "import-running"},
	}
	remove := j03HelperContainersToRemove(containers,
		map[string]bool{"goldendeployment00000001": true},
		map[string]bool{"running": true})

	got := []string{}
	for _, container := range remove {
		got = append(got, container.ID)
	}
	if strings.Join(got, ",") != "1,3" {
		t.Fatalf("removed %v, want the finished deployment and the orphaned upload", got)
	}
}

func TestJ03RcloneContainersToRemove(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	output := strings.Join([]string{
		`{"ID":"old-orphan","Names":"s3-restore-old","CreatedAt":"2026-12-09 11:30:00 +0000 UTC"}`,
		`{"ID":"old-active","Names":"volume-backup-active","CreatedAt":"2026-12-09 11:30:00 +0000 UTC"}`,
		`{"ID":"young","Names":"backup-of-young","CreatedAt":"2026-12-09 11:59:00 +0000 UTC"}`,
		`{"ID":"old-plain","Names":"some-other-container","CreatedAt":"2026-12-09 09:00:00 +0000 UTC"}`,
	}, "\n")

	remove := j03RcloneContainersToRemove(output, map[string]bool{"active": true}, now)
	got := []string{}
	for _, container := range remove {
		got = append(got, container.ID)
	}
	if strings.Join(got, ",") != "old-orphan,old-plain" {
		t.Fatalf("removed %v, want the old containers that no transfer owns", got)
	}
}

func TestJ03ParseContainerTime(t *testing.T) {
	parsed, ok := j03ParseContainerTime("2026-12-09 10:11:12 +0000 UTC")
	if !ok || parsed.UTC().Format("15:04:05") != "10:11:12" {
		t.Fatalf("parsed %v, %v", parsed, ok)
	}
	if _, ok := j03ParseContainerTime("yesterday"); ok {
		t.Fatal("an unreadable time was accepted")
	}
}

func TestJ03MasterMuxSocket(t *testing.T) {
	const muxDir = "/var/www/html/storage/app/ssh/mux"

	cases := []struct{ name, args, want string }{
		{"titled master", "ssh: " + muxDir + "/mux_abc [mux]", muxDir + "/mux_abc"},
		{"old master", "ssh -fNM -o ControlPath=" + muxDir + "/mux_abc user@10.0.0.1", muxDir + "/mux_abc"},
		{"plain ssh", "ssh -o ControlPath=" + muxDir + "/mux_abc user@10.0.0.1", ""},
		{"other socket", "ssh: /tmp/socket [mux]", ""},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := j03MasterMuxSocket(test.args, muxDir); got != test.want {
				t.Fatalf("socket = %q, want %q", got, test.want)
			}
		})
	}
}

func TestJ03ParseProcesses(t *testing.T) {
	processes := j03ParseProcesses("  100   1 900 ssh: /mux/mux_a [mux]\nnot a process\n  200 100  10 ssh -fN host\n")
	if len(processes) != 2 {
		t.Fatalf("processes = %+v", processes)
	}
	if processes[0].PID != "100" || processes[0].ETimes != 900 || processes[1].PPID != "100" {
		t.Fatalf("processes = %+v", processes)
	}
}

func TestJ03MuxOrphanReapingKeepsTheSocketOwner(t *testing.T) {
	_, ctx := j03Database(t)

	muxDir := t.TempDir()
	socket := filepath.Join(muxDir, "mux_golden")
	if err := os.WriteFile(socket, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	killed := []string{}
	reap := true
	job := CleanupStaleMultiplexedConnections{
		MuxDir:      muxDir,
		MinAge:      time.Minute,
		ReapEnabled: &reap,
		ListProcesses: func(context.Context) []j03ProcessInfo {
			return []j03ProcessInfo{
				{PID: "100", PPID: "1", ETimes: 900, Args: "ssh: " + socket + " [mux]"},
				{PID: "200", PPID: "1", ETimes: 900, Args: "ssh: " + socket + " [mux]"},
				{PID: "300", PPID: "1", ETimes: 5, Args: "ssh: " + socket + " [mux]"},
			}
		},
		RunSSH: func(context.Context, string, string) (string, error) {
			return "Master running (pid=100)", nil
		},
		RunKill: func(_ context.Context, signal, pid string) error {
			killed = append(killed, signal+":"+pid)

			return nil
		},
	}
	job.cleanupOrphanedSshProcesses(ctx)

	if strings.Join(killed, ",") != "9:200" {
		t.Fatalf("killed %v, want only the process that does not own the socket", killed)
	}
}

func TestJ03StaleMuxFilesAreRemoved(t *testing.T) {
	_, ctx := j03Database(t)
	j03SeedServer(t, ctx)

	muxDir := t.TempDir()
	for _, name := range []string{"mux_j03server00000000000001", "mux_deletedserver0000000001"} {
		if err := os.WriteFile(filepath.Join(muxDir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	reap := true
	stopped := []string{}
	job := CleanupStaleMultiplexedConnections{
		MuxDir:      muxDir,
		ReapEnabled: &reap,
		ListProcesses: func(context.Context) []j03ProcessInfo {
			return nil
		},
		RunSSH: func(_ context.Context, operation, _ string) (string, error) {
			if operation == "stop" {
				stopped = append(stopped, operation)

				return "", nil
			}

			return "", fmt.Errorf("no master")
		},
		RunKill: func(context.Context, string, string) error { return nil },
	}
	if err := job.Handle(ctx); err != nil {
		t.Fatalf("CleanupStaleMultiplexedConnections.Handle: %v", err)
	}

	entries, err := os.ReadDir(muxDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("mux files left: %v", entries)
	}
	// Both removals stop the master first: the unknown server and the socket
	// whose check failed.
	if len(stopped) != 2 {
		t.Fatalf("stopped %v, want both stale sockets", stopped)
	}
}

func TestJ03CleanupHelperContainers(t *testing.T) {
	_, ctx := j03Database(t)

	serverID := j03SeedServer(t, ctx)

	for _, deployment := range []struct{ uuid, status string }{
		{"goldendeployment00000001", "finished"},
		{"goldendeployment00000002", "queued"},
	} {
		if err := db.Table("application_deployment_queues").Insert(ctx, db.Values{
			"application_id":  "1",
			"deployment_uuid": deployment.uuid,
			"commit":          "HEAD",
			"pull_request_id": 0,
			"status":          deployment.status,
			"server_id":       serverID,
		}); err != nil {
			t.Fatalf("insert the deployment: %v", err)
		}
	}
	if err := db.Table("scheduled_volume_backup_executions").Insert(ctx, db.Values{
		"id": 1, "uuid": "runningvolume0000000001", "scheduled_volume_backup_id": 1, "status": "running",
	}); err != nil {
		t.Fatalf("insert the running volume backup: %v", err)
	}

	exec := &e17bFakeExec{output: map[string]string{
		"jq -s": `[{"ID":"aaa","Names":"goldendeployment00000001","Image":"docker.io/coollabsio/coolify-helper:1"},
			{"ID":"bbb","Names":"goldendeployment00000002","Image":"docker.io/coollabsio/coolify-helper:1"},
			{"ID":"ccc","Names":"backup-of-orphan","Image":"docker.io/coollabsio/coolify-helper:1"},
			{"ID":"ddd","Names":"import-running","Image":"docker.io/coollabsio/coolify-helper:1"}]`,
		"label=coolify.type=rclone": strings.Join([]string{
			`{"ID":"eee","Names":"s3-restore-orphan","CreatedAt":"2020-01-01 00:00:00 +0000 UTC"}`,
			`{"ID":"fff","Names":"volume-backup-runningvolume0000000001","CreatedAt":"2020-01-01 00:00:00 +0000 UTC"}`,
		}, "\n"),
	}}
	server, err := model.Find[models.Server](ctx, serverID)
	if err != nil {
		t.Fatalf("load the server: %v", err)
	}

	job := CleanupHelperContainers{Server: server, Exec: exec}
	if err := job.Handle(ctx); err != nil {
		t.Fatalf("CleanupHelperContainers.Handle: %v", err)
	}

	joined := strings.Join(exec.commands, "\n")
	for _, removed := range []string{"aaa", "ccc", "eee"} {
		if !strings.Contains(joined, "docker container rm -f '"+removed+"'") {
			t.Fatalf("container %s was not removed:\n%s", removed, joined)
		}
	}
	for _, kept := range []string{"bbb", "ddd", "fff"} {
		if strings.Contains(joined, "rm -f '"+kept+"'") {
			t.Fatalf("container %s was removed although something still uses it:\n%s", kept, joined)
		}
	}
}

func TestJ03CleanupUnusedSshKeys(t *testing.T) {
	_, ctx := j03Database(t)
	j03SeedServer(t, ctx)
	secondKey, err := crypt.EncryptString(ctx, e17bTestPrivateKey)
	if err != nil {
		t.Fatalf("encrypt the second key: %v", err)
	}
	thirdKey, err := crypt.EncryptString(ctx, e17bTestPrivateKey)
	if err != nil {
		t.Fatalf("encrypt the third key: %v", err)
	}
	if err := db.Table("private_keys").Insert(ctx, db.Values{
		"id": 2, "uuid": "j03unusedkey00000000002", "name": "unused", "private_key": secondKey, "team_id": 1,
	}); err != nil {
		t.Fatalf("insert the unused key: %v", err)
	}
	if err := db.Table("private_keys").Insert(ctx, db.Values{
		"id": 3, "uuid": "j03unusedkey00000000003", "name": "rotating", "private_key": thirdKey, "team_id": 1,
	}); err != nil {
		t.Fatalf("insert the unused key: %v", err)
	}

	keys, err := model.Query[models.PrivateKey]().OrderBy("id").Get(ctx)
	if err != nil {
		t.Fatalf("list the keys: %v", err)
	}
	var rotating models.PrivateKey
	for _, key := range keys {
		if key.ID == 3 {
			rotating = key
		}
	}
	if err := cache.Put(ctx, RotatePrivateKeyCacheKey(&rotating), KeyRotationState{Status: "running"}, time.Hour); err != nil {
		t.Fatalf("mark the rotation: %v", err)
	}

	dir := t.TempDir()
	old := time.Now().Add(-48 * time.Hour)
	files := map[string]time.Time{
		"ssh_key@j03unusedkey00000000001":  old, // the key of the server
		"ssh_key@j03unusedkey00000000002":  old, // no record uses it
		"ssh_key@j03unusedkey00000000003":  old, // its rotation is running
		"ssh_key@fresh000000000000000000":  time.Now(),
		"ssh_key@unused-with-lock00000000": old,
	}
	for name, modified := range files {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("key"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, modified, modified); err != nil {
			t.Fatal(err)
		}
	}
	lockPath := filepath.Join(dir, "ssh_key@unused-with-lock00000000.lock")
	lock, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := flockExclusive(lock); err != nil {
		t.Fatalf("lock: %v", err)
	}
	defer func() { _ = lock.Close() }()

	job := CleanupUnusedSshKeys{KeysDir: dir}
	if err := job.Handle(ctx); err != nil {
		t.Fatalf("CleanupUnusedSshKeys.Handle: %v", err)
	}

	for name, wantGone := range map[string]bool{
		"ssh_key@j03unusedkey00000000001":  false,
		"ssh_key@j03unusedkey00000000002":  true,
		"ssh_key@j03unusedkey00000000003":  false,
		"ssh_key@fresh000000000000000000":  false,
		"ssh_key@unused-with-lock00000000": false,
	} {
		_, statErr := os.Stat(filepath.Join(dir, name))
		if gone := os.IsNotExist(statErr); gone != wantGone {
			t.Fatalf("%s gone = %v, want %v", name, gone, wantGone)
		}
	}
}

func TestJ03CleanupInstanceStuffs(t *testing.T) {
	client, ctx := j03Database(t)
	queueFake := queuetest.New(client, queuetest.Only(CleanupHelperContainers{}))
	j03SeedServer(t, ctx)

	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	old := now.Add(-4 * 24 * time.Hour)
	if err := db.Table("teams").Insert(ctx, db.Values{"id": 2, "name": "Shared", "personal_team": false}); err != nil {
		t.Fatalf("insert the shared team: %v", err)
	}
	if err := db.Table("teams").Insert(ctx, db.Values{"id": 3, "name": "Invitee Personal", "personal_team": true}); err != nil {
		t.Fatalf("insert the personal team: %v", err)
	}
	if err := db.Table("users").Insert(ctx, db.Values{
		"id": 10, "name": "Jane Cooper", "email": "jane@example.com",
		"force_password_reset": true, "created_at": old,
	}); err != nil {
		t.Fatalf("insert the invited user: %v", err)
	}
	if err := db.Table("users").Insert(ctx, db.Values{
		"id": 11, "name": "John Doe", "email": "john@example.com",
		"email_change_code": "123456", "email_change_code_expires_at": now.Add(-time.Hour),
		"pending_email": "new@example.com",
	}); err != nil {
		t.Fatalf("insert the user with an expired email change: %v", err)
	}
	if err := db.Table("team_user").Insert(ctx, db.Values{"team_id": 3, "user_id": 10, "role": "owner"}); err != nil {
		t.Fatalf("insert the membership: %v", err)
	}
	link, err := crypt.EncryptString(ctx, "https://coolify.example/invitation/1")
	if err != nil {
		t.Fatalf("encrypt the invitation link: %v", err)
	}
	if err := db.Table("team_invitations").Insert(ctx, db.Values{
		"id": 1, "uuid": "expiredinvitation000001", "team_id": 2, "email": "jane@example.com",
		"role": "member", "link": link, "created_at": old,
	}); err != nil {
		t.Fatalf("insert the expired invitation: %v", err)
	}
	if err := db.Table("team_invitations").Insert(ctx, db.Values{
		"id": 2, "uuid": "validinvitation00000002", "team_id": 2, "email": "other@example.com",
		"role": "member", "link": link, "created_at": now.Add(-time.Hour),
	}); err != nil {
		t.Fatalf("insert the valid invitation: %v", err)
	}
	if err := db.Table("notification_throttles").Insert(ctx, db.Values{
		"notifiable_type": models.TeamMorphName, "notifiable_id": 999, "notification": "x", "sent_at": now,
	}); err != nil {
		t.Fatalf("insert the orphaned throttle: %v", err)
	}
	if err := db.Table("notification_throttles").Insert(ctx, db.Values{
		"notifiable_type": models.TeamMorphName, "notifiable_id": 2, "notification": "x", "sent_at": now,
	}); err != nil {
		t.Fatalf("insert the kept throttle: %v", err)
	}

	// A worker that stopped two hours ago; the default timeout is one hour.
	if err := db.Table("application_deployment_queues").Insert(ctx, db.Values{
		"application_id": "1", "deployment_uuid": "stoppedworker0000000001", "commit": "HEAD",
		"pull_request_id": 0, "status": "in_progress", "server_id": 1,
		"horizon_job_id": "42", "updated_at": now.Add(-2 * time.Hour), "created_at": now.Add(-3 * time.Hour),
	}); err != nil {
		t.Fatalf("insert the stopped deployment: %v", err)
	}
	if err := db.Table("application_deployment_queues").Insert(ctx, db.Values{
		"application_id": "1", "deployment_uuid": "youngworker000000000001", "commit": "HEAD",
		"pull_request_id": 0, "status": "in_progress", "server_id": 1,
		"horizon_job_id": "43", "updated_at": now.Add(-time.Minute), "created_at": now.Add(-time.Hour),
	}); err != nil {
		t.Fatalf("insert the running deployment: %v", err)
	}
	if err := db.Table("application_deployment_queues").Insert(ctx, db.Values{
		"application_id": "1", "deployment_uuid": "noworker00000000000001", "commit": "HEAD",
		"pull_request_id": 0, "status": "in_progress", "server_id": 1,
		"updated_at": now.Add(-2 * time.Hour), "created_at": now.Add(-3 * time.Hour),
	}); err != nil {
		t.Fatalf("insert the deployment without a worker: %v", err)
	}

	retained := []int64{}
	job := CleanupInstanceStuffs{
		Now: func() time.Time { return now },
		Retention: func(_ context.Context, schedule *models.ScheduledDatabaseBackup) error {
			retained = append(retained, schedule.ID)

			return nil
		},
	}
	if err := job.Handle(ctx); err != nil {
		t.Fatalf("CleanupInstanceStuffs.Handle: %v", err)
	}

	invitationCount, err := db.SelectOne[int](ctx, "select count(*) from team_invitations")
	if err != nil {
		t.Fatalf("count the invitations: %v", err)
	}
	if invitationCount != 1 {
		t.Fatalf("invitations = %d, want the valid one only", invitationCount)
	}
	userCount, err := db.SelectOne[int](ctx, "select count(*) from users where id = 10")
	if err != nil {
		t.Fatalf("count the invited user: %v", err)
	}
	if userCount != 0 {
		t.Fatal("the unused invited user was kept")
	}
	var personalTeamCount int
	personalTeamCount, err = db.SelectOne[int](ctx, "select count(*) from teams where id = 3")
	if err != nil {
		t.Fatalf("count the personal team: %v", err)
	}
	if personalTeamCount != 0 {
		t.Fatal("the personal team of the unused user was kept")
	}
	pendingEmail, err := db.SelectOne[*string](ctx, "select pending_email from users where id = 11")
	if err != nil {
		t.Fatalf("read the pending email: %v", err)
	}
	code, err := db.SelectOne[*string](ctx, "select email_change_code from users where id = 11")
	if err != nil {
		t.Fatalf("read the code: %v", err)
	}
	if pendingEmail != nil || code != nil {
		t.Fatalf("the expired email change was kept: %v %v", pendingEmail, code)
	}
	throttleCount, err := db.SelectOne[int](ctx, "select count(*) from notification_throttles")
	if err != nil {
		t.Fatalf("count the throttles: %v", err)
	}
	if throttleCount != 1 {
		t.Fatalf("throttles = %d, want the one whose team exists", throttleCount)
	}
	stopped, err := model.Query[models.ApplicationDeploymentQueue]().WhereEq("deployment_uuid", "stoppedworker0000000001").First(ctx)
	if err != nil {
		t.Fatalf("read the stopped deployment: %v", err)
	}
	if stopped.Status != models.DeploymentFailed || stopped.FinishedAt == nil {
		t.Fatalf("the stopped deployment = %v, %v", stopped.Status, stopped.FinishedAt)
	}
	young, err := model.Query[models.ApplicationDeploymentQueue]().WhereEq("deployment_uuid", "youngworker000000000001").First(ctx)
	if err != nil {
		t.Fatalf("read the running deployment: %v", err)
	}
	if young.Status != models.DeploymentInProgress {
		t.Fatalf("the running deployment was failed: %v", young.Status)
	}
	pushed := queueFake.Pushed[CleanupHelperContainers]()
	if len(pushed) != 1 || pushed[0].Job.Server.ID != 1 {
		t.Fatalf("helper cleanups = %+v, want one for server 1", pushed)
	}
	if len(retained) != 1 {
		t.Fatalf("retention ran for %v, want the enabled schedule only", retained)
	}
}

func TestJ03RevalidateUnusableS3Storages(t *testing.T) {
	_, ctx := j03Database(t)

	encryptedKey, err := crypt.EncryptString(ctx, "key")
	if err != nil {
		t.Fatalf("encrypt the key: %v", err)
	}
	encryptedSecret, err := crypt.EncryptString(ctx, "secret")
	if err != nil {
		t.Fatalf("encrypt the secret: %v", err)
	}
	for _, id := range []int64{1, 2, 3} {
		if err := db.Table("s3_storages").Insert(ctx, db.Values{
			"id": id, "uuid": fmt.Sprintf("j03storage%013d", id), "name": fmt.Sprintf("storage %d", id),
			"team_id": 1, "is_usable": false, "type": "s3", "key": encryptedKey, "secret": encryptedSecret,
			"bucket": "b", "endpoint": "https://example.invalid",
		}); err != nil {
			t.Fatalf("insert storage %d: %v", id, err)
		}
	}
	if err := db.Table("s3_storages").Insert(ctx, db.Values{
		"id": 4, "uuid": "j03storage000000000004", "name": "usable", "team_id": 1,
		"is_usable": true, "type": "s3", "key": encryptedKey, "secret": encryptedSecret, "bucket": "b",
	}); err != nil {
		t.Fatalf("insert the usable storage: %v", err)
	}

	tested := []int64{}
	failOnTwo := func(_ context.Context, storage *models.S3Storage) error {
		tested = append(tested, storage.ID)
		if storage.ID == 2 {
			return fmt.Errorf("the endpoint does not answer")
		}

		return nil
	}
	// The clock advances a minute per read, so the two and a half minute
	// budget tests two storages and stops before the third.
	var reads int
	advancing := func() time.Time {
		reads++

		return time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC).Add(time.Duration(reads) * time.Minute)
	}
	job := RevalidateUnusableS3Storages{Test: failOnTwo, Budget: 150 * time.Second, Now: advancing}
	if err := job.Handle(ctx); err != nil {
		t.Fatalf("RevalidateUnusableS3Storages.Handle: %v", err)
	}
	if strings.Join(j03IntStrings(tested), ",") != "1,2" {
		t.Fatalf("tested %v, want the first two storages before the deadline", tested)
	}

	usable, err := model.Find[models.S3Storage](ctx, 1)
	if err != nil {
		t.Fatalf("read storage 1: %v", err)
	}
	if !usable.IsUsable {
		t.Fatal("a storage that answered stayed unusable")
	}
	failing, err := model.Find[models.S3Storage](ctx, 2)
	if err != nil {
		t.Fatalf("read storage 2: %v", err)
	}
	if failing.IsUsable {
		t.Fatal("a storage that failed became usable")
	}

	// The next run continues after the saved cursor and skips usable rows.
	reads = 0
	tested = tested[:0]
	next := RevalidateUnusableS3Storages{Test: failOnTwo, Budget: 150 * time.Second, Now: func() time.Time {
		return time.Date(2026, 12, 9, 13, 0, 0, 0, time.UTC)
	}}
	if err := next.Handle(ctx); err != nil {
		t.Fatalf("second RevalidateUnusableS3Storages.Handle: %v", err)
	}
	if strings.Join(j03IntStrings(tested), ",") != "3" {
		t.Fatalf("tested %v on the second run, want only the third storage", tested)
	}
}

// j03IntStrings formats ids for a comparison message.
func j03IntStrings(values []int64) []string {
	parts := make([]string, 0, len(values))
	for _, value := range values {
		parts = append(parts, fmt.Sprint(value))
	}

	return parts
}

// TestJ03ParseDockerLines keeps the rclone parser honest.
func TestJ03ParseDockerLines(t *testing.T) {
	lines := j03ParseDockerLines("{\"ID\":\"a\"}\nnot json\n{\"Names\":\"no id\"}\n")
	if len(lines) != 1 || lines[0].ID != "a" {
		t.Fatalf("lines = %+v", lines)
	}
}

// j03TestTables are created from the PHP schema, parents first.
var j03TestTables = []string{
	"teams", "users", "team_user", "team_invitations", "personal_access_tokens", "private_keys", "servers", "server_settings",
	"instance_settings", "projects", "environments", "applications", "application_deployment_queues",
	"github_apps", "gitlab_apps", "gitea_apps",
	"standalone_postgresqls", "s3_storages", "scheduled_database_backups",
	"scheduled_database_backup_executions", "scheduled_database_backup_s3_storage",
	"database_backup_s3_replicas", "scheduled_volume_backups", "scheduled_volume_backup_executions",
	"notification_throttles", "activity_log",
}

func j03Database(t *testing.T) (*laraveltest.Client, context.Context) {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the J-03 job tests")
	}
	dsn := j03PrepareDatabase(t, baseURL)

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

	return client, client.Context()
}

func j03PrepareDatabase(t *testing.T, baseURL string) string {
	t.Helper()

	name := dbname.Name("coolify_j03")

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
	for _, table := range j03TestTables {
		if _, err := db.Exec(ctx, "drop table if exists "+table+" cascade"); err != nil {
			t.Fatalf("drop %s: %v", table, err)
		}
	}
	for _, table := range j03TestTables {
		ddl, err := e17bCreateTableSQL(string(dump), table)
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

func j03SeedServer(t *testing.T, ctx context.Context) int64 {
	t.Helper()

	if _, err := db.Exec(ctx, "insert into teams (id, name, personal_team, created_at, updated_at) values (1, 'J03 Team', false, now(), now())"); err != nil {
		t.Fatalf("insert the team: %v", err)
	}
	if _, err := db.Exec(ctx, "insert into instance_settings (id) values (0)"); err != nil {
		t.Fatalf("insert the instance settings: %v", err)
	}
	key, err := crypt.EncryptString(ctx, e17bTestPrivateKey)
	if err != nil {
		t.Fatalf("encrypt the private key: %v", err)
	}
	if err := db.Table("private_keys").Insert(ctx, db.Values{
		"id": 1, "uuid": "j03unusedkey00000000001", "name": "j03-key", "private_key": key, "team_id": 1,
	}); err != nil {
		t.Fatalf("insert the private key: %v", err)
	}
	if err := db.Table("servers").Insert(ctx, db.Values{
		"id": 1, "uuid": "j03server00000000000001", "name": "j03-server", "ip": "10.0.0.1",
		"team_id": 1, "private_key_id": 1, "proxy": `{"type":"NONE"}`,
	}); err != nil {
		t.Fatalf("insert the server: %v", err)
	}
	if err := db.Table("server_settings").Insert(ctx, db.Values{
		"server_id": 1, "is_reachable": true, "is_usable": true,
	}); err != nil {
		t.Fatalf("insert the server settings: %v", err)
	}
	if err := db.Table("scheduled_database_backups").Insert(ctx, db.Values{
		"id": 1, "uuid": "j03schedule000000000001", "enabled": true, "save_s3": false,
		"frequency": "0 0 * * *", "database_type": models.StandalonePostgresqlMorphName,
		"database_id": 1, "team_id": 1,
	}); err != nil {
		t.Fatalf("insert the backup schedule: %v", err)
	}
	if err := db.Table("scheduled_database_backups").Insert(ctx, db.Values{
		"id": 2, "uuid": "j03schedule000000000002", "enabled": false, "save_s3": false,
		"frequency": "0 0 * * *", "database_type": models.StandalonePostgresqlMorphName,
		"database_id": 1, "team_id": 1,
	}); err != nil {
		t.Fatalf("insert the disabled schedule: %v", err)
	}

	return 1
}

// flockExclusive takes the lock that the key writer of P-15 holds.
func flockExclusive(file *os.File) error {
	return syscall.Flock(int(file.Fd()), syscall.LOCK_EX)
}
