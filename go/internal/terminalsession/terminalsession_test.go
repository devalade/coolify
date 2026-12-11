package terminalsession

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"app/models"
)

// runShell runs ShellCommand() with a fake HOME and SHELL, as
// tests/Unit/TerminalShellCommandTest.php does. A usable SHELL is exec'd,
// anything else falls back to sh.
func runShell(t *testing.T, shell string) string {
	t.Helper()

	home := t.TempDir()
	script := filepath.Join(home, "fake-shell")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho fake-shell-ran\n"), 0o755); err != nil {
		t.Fatalf("write the fake shell: %v", err)
	}
	if shell == "FAKE" {
		shell = script
	}

	command := exec.Command("sh", "-c", ShellCommand())
	command.Env = []string{"HOME=" + home, "SHELL=" + shell, "PATH=/usr/bin:/bin"}
	command.Stdin = strings.NewReader("echo fallback-sh-ran\nexit\n")
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("run the shell command: %v\n%s", err, output)
	}

	return string(output)
}

func TestU16TheShellCommandStartsAUsableShell(t *testing.T) {
	if got := runShell(t, "FAKE"); !strings.Contains(got, "fake-shell-ran") {
		t.Fatalf("a usable SHELL was not started: %q", got)
	}
}

func TestU16TheShellCommandFallsBackWhenTheShellCannotLogIn(t *testing.T) {
	for _, shell := range []string{"/usr/sbin/nologin", "/usr/bin/false", "/bin/false", "/does/not/exist", ""} {
		got := runShell(t, shell)
		if strings.Contains(got, "fake-shell-ran") || !strings.Contains(got, "fallback-sh-ran") {
			t.Fatalf("SHELL=%q did not fall back: %q", shell, got)
		}
	}
}

func TestU16ContainerNamesFollowThePHPPattern(t *testing.T) {
	for _, valid := range []string{"web", "app-1", "a.b_c-d", "9lives", "Abc123"} {
		if !IsValidContainerName(valid) {
			t.Errorf("%q should be valid", valid)
		}
	}
	for _, invalid := range []string{"", "-rm", ".hidden", "_x", "a b", "a;rm -rf /", "a$(id)", "a`id`", "a'b", "a\nb", "a/b", "é"} {
		if IsValidContainerName(invalid) {
			t.Errorf("%q should be refused", invalid)
		}
	}
}

func TestU16TheContainerCommandQuotesTheNameAndUsesSudoForANonRootUser(t *testing.T) {
	service := &Service{DetachKeys: "ctrl-p,ctrl-q", HistoryLines: 200}
	root := &models.Server{User: "root"}
	deploy := &models.Server{User: "deploy"}

	shell := service.ContainerCommand(root, "web-1", ModeShell)
	if !strings.HasPrefix(shell, "docker exec -it 'web-1' sh -c ") || strings.Contains(shell, "sudo") {
		t.Fatalf("shell command = %q", shell)
	}
	if got := service.ContainerCommand(deploy, "web-1", ModeShell); !strings.HasPrefix(got, "sudo docker exec -it 'web-1' sh -c ") {
		t.Fatalf("non-root shell command = %q", got)
	}

	attach := service.ContainerCommand(root, "web-1", ModeAttach)
	want := `docker logs --tail 200 'web-1' 2>&1; exec docker attach --detach-keys="ctrl-p,ctrl-q" --sig-proxy=false 'web-1'`
	if attach != want {
		t.Fatalf("attach command = %q, want %q", attach, want)
	}
	if got := service.ContainerCommand(deploy, "web-1", ModeAttach); !strings.Contains(got, "sudo docker logs") || !strings.Contains(got, "exec sudo docker attach") {
		t.Fatalf("non-root attach command = %q", got)
	}
}

func TestU16RandomTokensAreSixtyFourAlphanumericCharacters(t *testing.T) {
	seen := map[string]bool{}
	for range 50 {
		token, err := randomString(tokenLength)
		if err != nil {
			t.Fatalf("random string: %v", err)
		}
		if len(token) != 64 || strings.Trim(token, alphabet) != "" || seen[token] {
			t.Fatalf("bad or repeated token %q", token)
		}
		seen[token] = true
	}
}
