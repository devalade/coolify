package ssh

import (
	"strings"
	"testing"
)

const p01HostKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIHUpkUwhNPH+HB5kdmyqHGNcl4mIGP2tpamI0zvbXvru"

func TestP01NormalizeHostKeys(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "public key line",
			input: p01HostKey + " comment",
			want:  p01HostKey,
		},
		{
			name:  "known_hosts line",
			input: "192.0.2.1 " + p01HostKey,
			want:  p01HostKey,
		},
		{
			name:  "duplicate keys",
			input: p01HostKey + "\n" + p01HostKey,
			want:  p01HostKey,
		},
		{
			name:  "invalid type",
			input: "ssh-ed25519 AAAA not-a-key",
			want:  "",
		},
		{
			name:  "comment",
			input: "# a comment",
			want:  "",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := NormalizeHostKeys(test.input); got != test.want {
				t.Fatalf("NormalizeHostKeys(%q) = %q, want %q", test.input, got, test.want)
			}
		})
	}
}

func TestP01KnownHostsFileIsNamedAfterItsContent(t *testing.T) {
	options := DefaultOptions()
	options.KnownHostsDir = "/known"
	runner := NewRunner(options)

	path, content := runner.knownHostsFile("srv1", p01HostKey)
	if content != "coolify-srv1 "+p01HostKey+"\n" {
		t.Fatalf("content = %q", content)
	}
	if !strings.HasPrefix(path, "/known/known_hosts_srv1_") || !knownHostsSuffixPattern.MatchString(path) {
		t.Fatalf("path = %q", path)
	}
	otherPath, _ := runner.knownHostsFile("srv1", "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIHUpkUwhNPH+HB5kdmyqHGNcl4mIGP2tpamI0zvbXvrv")
	if path == otherPath {
		t.Fatal("a changed key must use a different known_hosts file")
	}
}

func TestP01StripHostKeyChangedWarning(t *testing.T) {
	output := "" +
		"@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@\n" +
		"@    WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED!     @\n" +
		"@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@\n" +
		"IT IS POSSIBLE THAT SOMEONE IS DOING SOMETHING NASTY!\n" +
		"Offending ED25519 key in /data/ssh/known_hosts:1\n" +
		"  remove with:\n" +
		"  ssh-keygen -f \"/data/ssh/known_hosts\" -R \"coolify-srv1\"\n" +
		"Warning: the ECDSA host key for 'coolify-srv1' differs from the key for the IP address '10.0.0.5'\n" +
		"Permission denied (publickey).\n"

	stripped := StripHostKeyChangedWarning(output)
	if !strings.HasPrefix(stripped, "Warning: the ECDSA host key") {
		t.Fatalf("stripped output = %q", stripped)
	}
	if IsHostKeyMismatch(stripped) {
		t.Fatal("the raw output is the one that detects the mismatch")
	}
	if !IsHostKeyMismatch(output) {
		t.Fatal("the raw output must report the mismatch")
	}
}

func TestP01HostKeyFilterHoldsTheWarningAcrossChunks(t *testing.T) {
	warning := "@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@\n" +
		"@    WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED!     @\n" +
		"@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@\n" +
		"Offending ED25519 key in /data/ssh/known_hosts:1\n" +
		"  remove with:\n" +
		"  ssh-keygen -f \"/data/ssh/known_hosts\" -R \"coolify-srv1\"\n"

	filter := &HostKeyFilter{}
	if got := filter.Filter(warning[:40], false); got != "" {
		t.Fatalf("the start of a possible warning leaked: %q", got)
	}
	if got := filter.Filter(warning[40:], false); got != "" {
		t.Fatalf("the warning leaked before its end: %q", got)
	}
	if got := filter.Filter("hello\n", false); got != "hello\n" {
		t.Fatalf("output after the warning = %q", got)
	}
	if got := filter.Filter("later\n", false); got != "later\n" {
		t.Fatalf("output after the warning = %q", got)
	}
}

func TestP01HostKeyFilterPassesOrdinaryOutputImmediately(t *testing.T) {
	filter := &HostKeyFilter{}
	if got := filter.Filter("hello\n", false); got != "hello\n" {
		t.Fatalf("ordinary output = %q", got)
	}
}
