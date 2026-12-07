package ssh

import (
	"reflect"
	"testing"
)

func TestP01SudoLinesMatchThePHPHelper(t *testing.T) {
	tests := []struct {
		name string
		line string
		want string
	}{
		{
			name: "comment",
			line: "# install docker",
			want: "# install docker",
		},
		{
			name: "shell keyword",
			line: "cd /data/coolify",
			want: "cd /data/coolify",
		},
		{
			name: "echo keyword",
			line: "echo hello",
			want: "echo hello",
		},
		{
			name: "plain command",
			line: "docker ps",
			want: "sudo docker ps",
		},
		{
			name: "keyword word boundary",
			line: "docker ps",
			want: "sudo docker ps",
		},
		{
			name: "negation",
			line: "! test -f /tmp/x",
			want: "! sudo test -f /tmp/x",
		},
		{
			name: "if condition",
			line: "if [ -f /tmp/x ]; then",
			want: "if sudo [ -f /tmp/x ]; then",
		},
		{
			name: "pipe stage",
			line: "cat /tmp/x | tee /tmp/y",
			want: "sudo cat /tmp/x | sudo tee /tmp/y",
		},
		{
			name: "pipe stage that already has sudo",
			line: "cat /tmp/x | sudo tee /tmp/y",
			want: "sudo cat /tmp/x | sudo tee /tmp/y",
		},
		{
			name: "pipe inside quotes",
			line: `printf "a | b\n"`,
			want: `sudo printf "a | b\n"`,
		},
		{
			name: "substitution",
			line: "X=$(whoami)",
			want: "sudo X=$(sudo whoami)",
		},
		{
			name: "or list",
			line: "false || true",
			want: "sudo false || sudo true",
		},
		{
			name: "and list",
			line: "true && docker ps",
			want: "true && sudo docker ps",
		},
		{
			name: "complex pipe script",
			line: "curl -fsSL https://example.com/install.sh | sh",
			want: "sudo bash -c 'curl -fsSL https://example.com/install.sh | sh'",
		},
		{
			name: "coolify directory ownership",
			line: "mkdir -p /data/coolify/applications/abc",
			want: "sudo mkdir -p /data/coolify/applications/abc && sudo find /data/coolify/applications/abc -user root -exec chown -h deploy:deploy {} + && sudo chmod o-rwx /data/coolify/applications/abc",
		},
		{
			name: "system directory keeps its owner",
			line: "mkdir -p /var/lib/coolify",
			want: "sudo mkdir -p /var/lib/coolify",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := SudoLines([]string{test.line}, "deploy")
			if !reflect.DeepEqual(got, []string{test.want}) {
				t.Fatalf("SudoLines(%q) = %q, want %q", test.line, got, test.want)
			}
		})
	}
}

func TestP01SingleSudoShellScriptIsNotWrapped(t *testing.T) {
	line := `sudo sh -c 'echo one; echo two'`
	if got := sudoRestOfLine(line); got != line {
		t.Fatalf("a script that already runs as root was changed to %q", got)
	}
}
