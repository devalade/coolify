package backup_test

import (
	"strings"
	"testing"

	"app/internal/backup"
	"app/models"
)

// The expected commands below are the templates of RcloneTransfer: start()
// builds them inline around instant_remote_process, so PHP cannot produce them
// without a server. Every literal here is copied from app/Services/RcloneTransfer.php.
func TestP15RcloneStartCommands(t *testing.T) {
	transfer := p15Transfer("sftp", p15Pointer("sftp://user@example.com:2222/base"), "coolify-rclone-1")
	transfer.Image = "rclone:1"
	timeout := 600
	network := "coolify"

	commands, err := transfer.StartCommands(map[string]string{
		"/b.pem": "/b.pem",
		"/a.pem": "/a.pem",
	}, &network, &timeout)
	if err != nil {
		t.Fatalf("StartCommands: %v", err)
	}

	want := []string{
		"docker rm -f 'coolify-rclone-1' >/dev/null 2>&1 || true",
		"docker run -d --rm --name 'coolify-rclone-1' --label coolify.type=rclone " +
			"--mount 'type=bind,source=/a.pem,target=/a.pem,readonly' " +
			"--mount 'type=bind,source=/b.pem,target=/b.pem,readonly' " +
			"--network 'coolify' --entrypoint sleep 'rclone:1' 900 >/dev/null",
	}
	if !equalStrings(commands, want) {
		t.Fatalf("StartCommands() = %#v, want %#v", commands, want)
	}

	commands, err = transfer.StartCommands(nil, nil, nil)
	if err != nil {
		t.Fatalf("StartCommands without options: %v", err)
	}
	want = []string{
		"docker rm -f 'coolify-rclone-1' >/dev/null 2>&1 || true",
		"docker run -d --rm --name 'coolify-rclone-1' --label coolify.type=rclone --entrypoint sleep 'rclone:1' 86400 >/dev/null",
	}
	if !equalStrings(commands, want) {
		t.Fatalf("StartCommands() without options = %#v, want %#v", commands, want)
	}

	transfer.Image = ""
	if _, err := transfer.StartCommands(nil, nil, nil); err == nil {
		t.Fatal("StartCommands without an image must fail")
	}
}

func TestP15RcloneUploadFailureCommands(t *testing.T) {
	transfer := p15Transfer("sftp", p15Pointer("sftp://user@example.com/base"), "coolify-rclone-1")

	commands, err := transfer.UploadFailureCommands("dir/we*ird?.sql.gz")
	if err != nil {
		t.Fatalf("UploadFailureCommands: %v", err)
	}

	want := []string{
		"docker exec 'coolify-rclone-1' pkill -x rclone >/dev/null 2>&1 || true",
		"docker exec 'coolify-rclone-1' rclone --config /tmp/rclone.conf --contimeout 15s 'delete' 'storage:/base/dir' " +
			"'--max-depth' '1' '--include' '/we\\*ird\\?.sql.gz.[0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f].partial'",
	}
	if !equalStrings(commands, want) {
		t.Fatalf("UploadFailureCommands() = %#v, want %#v", commands, want)
	}

	transfer = p15Transfer("sftp", p15Pointer("sftp://example.com"), "coolify-rclone-1")
	commands, err = transfer.UploadFailureCommands("orders.sql.gz")
	if err != nil {
		t.Fatalf("UploadFailureCommands without a base path: %v", err)
	}
	if !strings.Contains(commands[1], "'delete' 'storage:' '--max-depth' '1' '--include' '/orders.sql.gz.") {
		t.Fatalf("UploadFailureCommands without a base path = %q", commands[1])
	}
}

func TestP15RcloneWriteConfigCommand(t *testing.T) {
	transfer := p15Transfer("sftp", p15Pointer("sftp://example.com/base"), "coolify-rclone-1")
	if got, want := transfer.WriteConfigCommand(), "docker exec -i 'coolify-rclone-1' sh -c 'umask 077 && cat > /tmp/rclone.conf'"; got != want {
		t.Fatalf("WriteConfigCommand() = %q, want %q", got, want)
	}

	transfer.Server = &models.Server{User: "ubuntu"}
	if got, want := transfer.WriteConfigCommand(), "sudo docker exec -i 'coolify-rclone-1' sh -c 'umask 077 && cat > /tmp/rclone.conf'"; got != want {
		t.Fatalf("WriteConfigCommand() as a non-root user = %q, want %q", got, want)
	}
}

func TestP15RcloneImageFollowsTheInstanceRegistry(t *testing.T) {
	if got, want := backup.RcloneImage("docker.io/rclone/rclone:1.75.2", "docker.io", "ghcr.io"), "ghcr.io/rclone/rclone:1.75.2"; got != want {
		t.Fatalf("RcloneImage() = %q, want %q", got, want)
	}

	if got, want := backup.RcloneImage("docker.io/rclone/rclone:1.75.2", "", ""), "docker.io/rclone/rclone:1.75.2"; got != want {
		t.Fatalf("RcloneImage() with defaults = %q, want %q", got, want)
	}
}

func TestP15RcloneWithoutStorage(t *testing.T) {
	transfer := &backup.RcloneTransfer{Container: "c"}
	if _, err := transfer.UploadCommand("/local", "remote"); err == nil {
		t.Fatal("UploadCommand without a storage must fail")
	}
	if _, err := transfer.DownloadCommand("remote", "/local"); err == nil {
		t.Fatal("DownloadCommand without a storage must fail")
	}
}

func equalStrings(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}

	return true
}
