package volumeops

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"app/internal/ssh"
)

// e19CallExecutor records every batch and answers with a fixed output.
type e19CallExecutor struct {
	calls   [][]string
	outputs []string
	err     error
}

func (e *e19CallExecutor) Run(_ context.Context, lines []string) (string, error) {
	e.calls = append(e.calls, lines)
	if e.err != nil {
		return "", e.err
	}
	if len(e.outputs) > 0 {
		output := e.outputs[0]
		e.outputs = e.outputs[1:]

		return output, nil
	}

	return "", nil
}

func (e *e19CallExecutor) RunInput(context.Context, string, string) (string, error) {
	return "", nil
}

// e19FakeTransfer records the archive movements.
type e19FakeTransfer struct {
	downloads [][2]string
	uploads   [][2]string
}

func (t *e19FakeTransfer) Download(_ context.Context, remote, local string) error {
	t.downloads = append(t.downloads, [2]string{remote, local})

	return nil
}

func (t *e19FakeTransfer) Upload(_ context.Context, local, remote string) error {
	t.uploads = append(t.uploads, [2]string{local, remote})

	return nil
}

// e19FailingTransfer fails every download.
type e19FailingTransfer struct{}

func (e19FailingTransfer) Download(context.Context, string, string) error {
	return errors.New("sftp is down")
}

func (e19FailingTransfer) Upload(context.Context, string, string) error { return nil }

func TestE19ExpiredArchives(t *testing.T) {
	now := time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC)
	archives := []Archive{
		{ID: 1, CreatedAt: now, Size: 10},
		{ID: 2, CreatedAt: now.AddDate(0, 0, -1), Size: 10},
		{ID: 3, CreatedAt: now.AddDate(0, 0, -2), Size: 10},
	}

	cases := []struct {
		name      string
		retention Retention
		want      []int64
	}{
		{"amount keeps the newest", Retention{Amount: 2}, []int64{3}},
		{"days clears the old", Retention{Days: 1}, []int64{3}},
		{"max storage stops at the limit", Retention{MaxStorageGB: 0.000000016}, []int64{2, 3}},
		{"no limits", Retention{}, nil},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got := ExpiredArchives(archives, testCase.retention, now)
			if len(got) != len(testCase.want) {
				t.Fatalf("got %v, want %v", got, testCase.want)
			}
			for index := range got {
				if got[index] != testCase.want[index] {
					t.Fatalf("got %v, want %v", got, testCase.want)
				}
			}
		})
	}
}

func TestE19ShouldNotifyMissing(t *testing.T) {
	now := time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC)
	old := now.AddDate(0, 0, -10)

	base := MissingBackup{
		Enabled:       true,
		MissingDays:   3,
		CreatedAt:     old,
		TeamAvailable: true,
		Channels:      []string{"email"},
	}

	if _, missing := ShouldNotifyMissing(base, now); !missing {
		t.Fatal("a schedule older than its window is missing")
	}

	recent := base
	recent.LastExecutionAt = ptrTime(now.AddDate(0, 0, -1))
	if _, missing := ShouldNotifyMissing(recent, now); missing {
		t.Fatal("a schedule with a recent execution is not missing")
	}

	disabled := base
	disabled.Enabled = false
	if _, missing := ShouldNotifyMissing(disabled, now); missing {
		t.Fatal("a disabled schedule is not checked")
	}

	noChannels := base
	noChannels.Channels = nil
	if _, missing := ShouldNotifyMissing(noChannels, now); missing {
		t.Fatal("a team without a channel hears nothing")
	}

	transferred := base
	transferred.ServerTransferredAway = true
	if _, missing := ShouldNotifyMissing(transferred, now); missing {
		t.Fatal("a transferred server is backed up by another instance")
	}
}

func TestE19VolumeInspectionAndBind(t *testing.T) {
	inspected := parseVolumeInspection(`[{"Driver":"local","Options":{"type":"none","o":"bind","device":"/srv/app"}}]`)
	if inspected.Driver != "local" || !inspected.isBind() {
		t.Fatal("a local volume with type none and o bind is a host folder")
	}

	if got := createVolumeCommand(inspected, CloneSpec{TargetVolume: "app-copy"}); !strings.Contains(got, "'app-copy'") {
		t.Fatalf("the target name is missing from %q", got)
	}

	invalid := parseVolumeInspection("not json")
	if invalid.Driver != "local" {
		t.Fatal("an unreadable inspection gives a plain local volume")
	}

	options := parseVolumeInspection(`[{"Driver":"local","Options":{"device":"/srv/nfs","o":"addr=10.0.0.9","type":"nfs"}}]`)
	if len(options.Options) != 3 || options.Options[0].Key != "device" {
		t.Fatalf("the driver options lost their order: %#v", options.Options)
	}
}

func TestE19CategorizeContainerFailure(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"exit 255", &ssh.CommandError{ExitCode: 255, Stderr: "anything"}, CategoryServerUnreachable},
		{"refused", errors.New("ssh: connect: Connection refused"), CategoryServerUnreachable},
		{"remote", &ssh.CommandError{ExitCode: 1, Stderr: "docker: not found"}, CategoryRemoteCommand},
	}

	for _, testCase := range cases {
		if got := CategorizeContainerFailure(testCase.err); got != testCase.want {
			t.Fatalf("%s: got %q, want %q", testCase.name, got, testCase.want)
		}
	}
}

func TestE19RemoteCloneMovesTheArchive(t *testing.T) {
	source := &e19CallExecutor{}
	target := &e19CallExecutor{}
	transfer := &e19FakeTransfer{}

	_, err := CloneVolume(context.Background(), source, target, transfer, CloneSpec{
		SourceVolume: "app-data",
		TargetVolume: "app-copy",
		LocalTempDir: "/tmp/clone",
		SourceUser:   "root",
		TargetUser:   "root",
	})
	if err != nil {
		t.Fatal(err)
	}

	if len(source.calls) != 4 || len(target.calls) != 3 {
		t.Fatalf("source calls %d, target calls %d", len(source.calls), len(target.calls))
	}
	if len(transfer.downloads) != 1 || len(transfer.uploads) != 1 {
		t.Fatalf("transfers %d/%d", len(transfer.downloads), len(transfer.uploads))
	}
	joined := strings.Join(target.calls[1], "\n")
	if !strings.Contains(joined, "tar xzf /clone/volume-data.tar.gz") {
		t.Fatalf("the extract command is missing: %q", joined)
	}

	// A failed upload still removes both clone directories.
	failing := &e19FailingTransfer{}
	_, err = CloneVolume(context.Background(), source, target, failing, CloneSpec{
		SourceVolume: "app-data",
		TargetVolume: "app-copy",
		LocalTempDir: "/tmp/clone",
	})
	if err == nil {
		t.Fatal("the clone reports the failed upload")
	}
	last := source.calls[len(source.calls)-1][0]
	if !strings.Contains(last, "rm -rf '/data/coolify/clone/app-data'") {
		t.Fatalf("the source clone directory is not removed: %q", last)
	}
}

func TestE19CleanupS3UploadKeepsPendingOnFailure(t *testing.T) {
	execution := Execution{
		Filename:         stringPointer("/backups/app.tar.gz"),
		S3CleanupPending: true,
		Replicas: []Replica{
			{ID: 10, S3StorageID: 1},
			{ID: 11, S3StorageID: 2},
		},
	}
	spec := RecoverySpec{
		Execution: &execution,
		DeleteS3: func(_ context.Context, _ Execution, replica Replica, _ string) error {
			if replica.ID == 11 {
				return errors.New("bucket is gone")
			}

			return nil
		},
	}

	deleted, err := CleanupS3Upload(context.Background(), spec)
	if err == nil {
		t.Fatal("the cleanup reports the failed destination")
	}
	if len(deleted) != 1 || deleted[0] != 10 {
		t.Fatalf("deleted %v", deleted)
	}
	if !execution.S3CleanupPending {
		t.Fatal("a failed cleanup stays pending")
	}
}

func TestE19BackupFailedDeletesTheArchive(t *testing.T) {
	executor := &e19CallExecutor{}
	state := ExecutionState{
		Status:   "failed",
		Filename: stringPointer("/backups/app.tar.gz"),
	}

	result := BackupFailed(context.Background(), BackupSpec{Executor: executor, Server: Server{Available: true}}, state, errors.New("boom"))
	if result.Filename != nil {
		t.Fatal("a failed run leaves no file name behind")
	}
	if !result.LocalStorageDeleted {
		t.Fatal("the local archive was deleted")
	}
	if len(executor.calls) == 0 || !strings.Contains(executor.calls[0][0], "rm -f '/backups/app.tar.gz'") {
		t.Fatalf("the archive was not removed: %#v", executor.calls)
	}
}

func ptrTime(value time.Time) *time.Time {
	return &value
}
