package remotefs_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"app/internal/remotefs"
)

// fakeSSH puts an executable named ssh on PATH, so a test can answer the SFTP
// handshake without a server.
func fakeSSH(t *testing.T, script string) string {
	t.Helper()

	directory := t.TempDir()
	path := filepath.Join(directory, "ssh")
	if err := os.WriteFile(path, []byte("#!/bin/bash\n"+script), 0o755); err != nil {
		t.Fatalf("write the fake ssh: %v", err)
	}
	t.Setenv("PATH", directory+string(os.PathListSeparator)+os.Getenv("PATH"))

	return directory
}

// defaultTestStall is the production stall limit. The batch machine can be
// slow enough that starting the stub ssh takes seconds, and a tighter limit
// kills the stub before it writes the log.
const defaultTestStall = 60 * time.Second

func sftpOptions(root string) remotefs.SFTPOptions {
	return remotefs.SFTPOptions{
		Host:           "backup.example.com",
		Address:        "192.0.2.10",
		Port:           22,
		Username:       "backup",
		PrivateKey:     "-----BEGIN OPENSSH PRIVATE KEY-----\nkey\n-----END OPENSSH PRIVATE KEY-----",
		PinnedHostKey:  "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl",
		Root:           root,
		ConnectTimeout: 30 * time.Second,
		StallTimeout:   defaultTestStall,
	}
}

func TestSFTPCommandLine(t *testing.T) {
	cases := []struct {
		name       string
		pinnedKey  string
		privateKey string
		want       []string
		absent     []string
	}{
		{
			name:       "no saved key accepts a new one",
			privateKey: "-----BEGIN OPENSSH PRIVATE KEY-----\nkey\n-----END OPENSSH PRIVATE KEY-----",
			want:       []string{"StrictHostKeyChecking=accept-new"},
			absent:     []string{"HostKeyAlgorithms="},
		},
		{
			name:       "ed25519 key is enforced",
			pinnedKey:  "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl",
			privateKey: "-----BEGIN OPENSSH PRIVATE KEY-----\nkey\n-----END OPENSSH PRIVATE KEY-----",
			want:       []string{"StrictHostKeyChecking=yes", "HostKeyAlgorithms=ssh-ed25519"},
		},
		{
			name:      "rsa key asks for every rsa signature",
			pinnedKey: "ssh-rsa AAAAB3NzaC1yc2E=",
			want:      []string{"StrictHostKeyChecking=yes", "HostKeyAlgorithms=rsa-sha2-512,rsa-sha2-256,ssh-rsa", "PreferredAuthentications=password,keyboard-interactive"},
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			log := filepath.Join(t.TempDir(), "args")
			fakeSSH(t, "printf '%s\\n' \"$@\" > "+log+"\nexit 1\n")

			options := sftpOptions("")
			options.PinnedHostKey = testCase.pinnedKey
			options.PrivateKey = testCase.privateKey
			options.Port = 2222
			_, err := remotefs.NewSFTP(options).Stat(context.Background(), "file")
			if err == nil {
				t.Fatal("a connection that ssh refused must be an error")
			}

			data, err := os.ReadFile(log)
			if err != nil {
				t.Fatalf("read the ssh arguments: %v", err)
			}
			arguments := string(data)
			for _, want := range testCase.want {
				if !strings.Contains(arguments, want) {
					t.Errorf("ssh arguments do not contain %q:\n%s", want, arguments)
				}
			}
			for _, absent := range testCase.absent {
				if strings.Contains(arguments, absent) {
					t.Errorf("ssh arguments contain %q:\n%s", absent, arguments)
				}
			}
			for _, want := range []string{"-p\n2222\n", "-l\nbackup\n", "-s\n", "--\n192.0.2.10\n", "sftp\n"} {
				if !strings.Contains(arguments, want) {
					t.Errorf("ssh arguments do not contain %q:\n%s", want, arguments)
				}
			}
		})
	}
}

// TestSFTPRemovesPrivateKeyOnceLoggedIn mirrors the PHP connection test: a
// stub ssh answers the handshake, lists its working directory, then sends a
// packet of an invalid length.
func TestSFTPRemovesPrivateKeyOnceLoggedIn(t *testing.T) {
	log := filepath.Join(t.TempDir(), "log")
	fakeSSH(t, `
echo start >> `+log+`
head -c 9 > /dev/null
printf '\x00\x00\x00\x05\x02\x00\x00\x00\x03'
head -c 14 > /dev/null
ls >> `+log+`
printf '\x7f\xff\xff\xff'
`)

	if _, err := remotefs.NewSFTP(sftpOptions("")).Stat(context.Background(), "x"); err == nil {
		t.Fatal("the invalid packet must be an error")
	}

	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatalf("read the stub log: %v", err)
	}
	files := strings.Split(string(data), "\n")
	if !contains(files, "known_hosts") {
		t.Errorf("the connection directory does not keep the known hosts file: %v", files)
	}
	for _, name := range []string{"identity", "askpass"} {
		if contains(files, name) {
			t.Errorf("the connection directory still has %s: %v", name, files)
		}
	}
}

func TestSFTPReconnectsAfterInvalidPacket(t *testing.T) {
	log := filepath.Join(t.TempDir(), "log")
	fakeSSH(t, `
echo start >> `+log+`
head -c 9 > /dev/null
printf '\x00\x00\x00\x05\x02\x00\x00\x00\x03'
head -c 14 > /dev/null
printf '\x7f\xff\xff\xff'
`)

	sftp := remotefs.NewSFTP(sftpOptions(""))
	for attempt := 0; attempt < 2; attempt++ {
		_, err := sftp.Stat(context.Background(), "x")
		if err == nil || !strings.Contains(err.Error(), "invalid length") {
			t.Fatalf("attempt %d: error = %v, want an invalid length packet", attempt+1, err)
		}
	}

	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatalf("read the stub log: %v", err)
	}
	if starts := strings.Count(string(data), "start"); starts != 2 {
		t.Fatalf("ssh started %d times, want 2", starts)
	}
}

func TestSFTPRejectsReplyToUnknownRequest(t *testing.T) {
	fakeSSH(t, `
head -c 9 > /dev/null
printf '\x00\x00\x00\x05\x02\x00\x00\x00\x03'
head -c 14 > /dev/null
printf '\x00\x00\x00\x09\x65\x00\x00\x00\x63\x00\x00\x00\x00'
cat > /dev/null
`)

	_, err := remotefs.NewSFTP(sftpOptions("")).Stat(context.Background(), "x")
	if err == nil || !strings.Contains(err.Error(), "request that Coolify did not send") {
		t.Fatalf("error = %v, want a reply to a request that was not sent", err)
	}
}

func TestHostKeyFingerprint(t *testing.T) {
	const key = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAILhw/KsYTF9TQOwQX1EAM3gI5oxDS9Daz5nNuCixSRXT"
	const fingerprint = "SHA256:eWi1PeTgK0w2iDxELFYDaIMDP8CTLk3iJ/RR3e5u52U"

	if got := remotefs.HostKeyFingerprint(key); got != fingerprint {
		t.Fatalf("fingerprint = %q, want %q", got, fingerprint)
	}
}

func TestSFTPRejectsPinnedKeyWithLineBreak(t *testing.T) {
	fakeSSH(t, "exit 1\n")

	options := sftpOptions("")
	options.PinnedHostKey = "ssh-ed25519 AAAA\nProxyCommand=evil"
	_, err := remotefs.NewSFTP(options).Stat(context.Background(), "x")
	if err == nil || !strings.Contains(err.Error(), "not valid") {
		t.Fatalf("error = %v, want an invalid saved host key", err)
	}
}

func TestWriteFileAtomic(t *testing.T) {
	directory := t.TempDir()
	target := filepath.Join(directory, "config.php")

	if _, err := remotefs.WriteFileAtomic(target, []byte("old")); err != nil {
		t.Fatalf("write the first file: %v", err)
	}
	written, err := remotefs.WriteFileAtomic(target, []byte("new contents"))
	if err != nil {
		t.Fatalf("replace the file: %v", err)
	}
	if written != len("new contents") {
		t.Fatalf("wrote %d bytes, want %d", written, len("new contents"))
	}

	contents, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read the file: %v", err)
	}
	if string(contents) != "new contents" {
		t.Fatalf("contents = %q", contents)
	}

	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatalf("read the directory: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != "config.php" {
		t.Fatalf("the directory keeps a temporary file: %v", entries)
	}
}

func TestWriteFileAtomicKeepsTheOldFileOnFailure(t *testing.T) {
	directory := t.TempDir()
	target := filepath.Join(directory, "config.php")
	if err := os.WriteFile(target, []byte("old"), 0o644); err != nil {
		t.Fatalf("write the old file: %v", err)
	}
	// The target directory of the write is not the directory of the file.
	if _, err := remotefs.WriteFileAtomic(filepath.Join(directory, "missing", "config.php"), []byte("new")); err == nil {
		t.Fatal("a write into a missing directory must fail")
	}

	contents, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read the old file: %v", err)
	}
	if string(contents) != "old" {
		t.Fatalf("the old file changed: %q", contents)
	}
}

func contains(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}

	return false
}
