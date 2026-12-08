package remotefs_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"app/internal/remotefs"
)

// TestP02AgainstSSHTarget is the P-02 gate: read, write, list, move and delete
// over SFTP against e2e/ssh-target.sh. It skips when the target is not
// started, so the suite stays runnable without Docker.
func TestP02AgainstSSHTarget(t *testing.T) {
	host := os.Getenv("SSH_TARGET_HOST")
	keyPath := os.Getenv("SSH_TARGET_KEY_FILE")
	if host == "" || keyPath == "" {
		t.Skip("needs an SSH target: eval \"$(go/internal/ssh/testdata/target-env.sh)\"")
	}

	port, err := strconv.Atoi(envValue("SSH_TARGET_PORT", "22"))
	if err != nil {
		t.Fatalf("SSH_TARGET_PORT: %v", err)
	}
	privateKey, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatalf("read the SSH key: %v", err)
	}

	root := fmt.Sprintf("/tmp/remotefs-p02-%d", time.Now().UnixNano())
	options := remotefs.SFTPOptions{
		Host:           host,
		Port:           port,
		Username:       envValue("SSH_TARGET_USER", "root"),
		PrivateKey:     string(privateKey),
		Root:           root,
		ConnectTimeout: 15 * time.Second,
		StallTimeout:   30 * time.Second,
	}
	sftp := remotefs.NewSFTP(options)
	defer func() { _ = sftp.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	if err := sftp.CreateDirectory(ctx, ""); err != nil {
		t.Fatalf("create the root directory: %v", err)
	}

	content := []byte(strings.Repeat("remotefs line through sftp\n", 20000))
	if err := sftp.Write(ctx, "dir/file.txt", content); err != nil {
		t.Fatalf("write a file: %v", err)
	}
	readBack, err := sftp.Read(ctx, "dir/file.txt")
	if err != nil {
		t.Fatalf("read the file: %v", err)
	}
	if !bytes.Equal(readBack, content) {
		t.Fatalf("read %d bytes back, want %d", len(readBack), len(content))
	}

	entry, err := sftp.Stat(ctx, "dir/file.txt")
	if err != nil {
		t.Fatalf("stat the file: %v", err)
	}
	if entry == nil || entry.Type != remotefs.EntryFile {
		t.Fatalf("stat = %+v, want a file", entry)
	}
	if entry.Size == nil || *entry.Size != int64(len(content)) {
		t.Fatalf("size = %v, want %d", entry.Size, len(content))
	}
	if entry.Modified == nil {
		t.Fatal("the server did not return the modification time")
	}
	missing, err := sftp.Stat(ctx, "dir/missing.txt")
	if err != nil || missing != nil {
		t.Fatalf("stat of a missing file = %+v, %v", missing, err)
	}

	entries, err := sftp.List(ctx, "", false)
	if err != nil {
		t.Fatalf("list the root: %v", err)
	}
	if !hasEntry(entries, "dir", remotefs.EntryDirectory) {
		t.Fatalf("the root listing has no directory: %+v", entries)
	}
	entries, err = sftp.List(ctx, "", true)
	if err != nil {
		t.Fatalf("list the root deeply: %v", err)
	}
	if !hasEntry(entries, "dir/file.txt", remotefs.EntryFile) {
		t.Fatalf("the deep listing has no file: %+v", entries)
	}

	var limited bytes.Buffer
	if err := sftp.Download(ctx, "dir/file.txt", &limited, 10); err != nil {
		t.Fatalf("download ten bytes: %v", err)
	}
	if limited.String() != "remotefs l" {
		t.Fatalf("limited download = %q", limited.String())
	}

	if err := sftp.Move(ctx, "dir/file.txt", "dir/moved.txt"); err != nil {
		t.Fatalf("move the file: %v", err)
	}
	if entry, err := sftp.Stat(ctx, "dir/file.txt"); err != nil || entry != nil {
		t.Fatalf("the source of the move still exists: %+v, %v", entry, err)
	}
	if err := sftp.Delete(ctx, "dir/missing.txt"); err != nil {
		t.Fatalf("deleting a file that is gone must succeed: %v", err)
	}

	if deleted, err := sftp.DeleteEmptyDirectory(ctx, "dir"); err != nil || deleted {
		t.Fatalf("delete a directory that is not empty = %v, %v", deleted, err)
	}
	if err := sftp.Delete(ctx, "dir/moved.txt"); err != nil {
		t.Fatalf("delete the moved file: %v", err)
	}
	if deleted, err := sftp.DeleteEmptyDirectory(ctx, "dir"); err != nil || !deleted {
		t.Fatalf("delete an empty directory = %v, %v", deleted, err)
	}

	if err := sftp.CreateDirectory(ctx, "a/b/c"); err != nil {
		t.Fatalf("create nested directories: %v", err)
	}
	if err := sftp.Write(ctx, "a/b/c/file.txt", []byte("nested")); err != nil {
		t.Fatalf("write into the nested directory: %v", err)
	}
	if err := sftp.DeleteDirectory(ctx, "a"); err != nil {
		t.Fatalf("delete a directory with its content: %v", err)
	}
	if entry, err := sftp.Stat(ctx, "a"); err != nil || entry != nil {
		t.Fatalf("the deleted tree still exists: %+v, %v", entry, err)
	}

	hostKey := sftp.PresentedHostKey()
	if !strings.HasPrefix(hostKey, "ssh-") && !strings.HasPrefix(hostKey, "ecdsa-") {
		t.Fatalf("presented host key = %q", hostKey)
	}

	pinnedOptions := options
	pinnedOptions.PinnedHostKey = hostKey
	pinned := remotefs.NewSFTP(pinnedOptions)
	defer func() { _ = pinned.Close() }()
	if _, err := pinned.List(ctx, "", false); err != nil {
		t.Fatalf("connect with the pinned host key: %v", err)
	}

	wrongOptions := options
	wrongOptions.PinnedHostKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIHUpkUwhNPH+HB5kdmyqHGNcl4mIGP2tpamI0zvbXvru"
	wrong := remotefs.NewSFTP(wrongOptions)
	defer func() { _ = wrong.Close() }()
	_, err = wrong.List(ctx, "", false)
	var changed *remotefs.HostKeyChangedError
	if !errors.As(err, &changed) {
		t.Fatalf("error with another host key = %v, want a changed host key", err)
	}
	if !strings.Contains(changed.Error(), "The SSH host key of the SFTP server "+host+" changed.") {
		t.Fatalf("error message = %q", changed.Error())
	}

	if err := sftp.DeleteDirectory(ctx, ""); err != nil {
		t.Fatalf("delete the root directory: %v", err)
	}
}

func hasEntry(entries []remotefs.Entry, path string, kind remotefs.EntryType) bool {
	for _, entry := range entries {
		if entry.Path == path && entry.Type == kind {
			return true
		}
	}

	return false
}

func envValue(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}

	return fallback
}
