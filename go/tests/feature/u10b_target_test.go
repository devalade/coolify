package feature_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"app/handlers/runtimeui"
	"app/internal/containerfiles"
	"app/internal/ssh"
	"app/models"
)

const u10bTargetContainer = "coolify-e2e-ssh-target"

// u10bTargetRemote runs the commands of the file browser in the Docker daemon
// of the SSH target, as the SSH runner would on that server. The target has no
// key file on this machine, so the shell of the target is reached with docker
// exec instead of ssh; the commands, and the container they work on, are real.
type u10bTargetRemote struct{}

func (u10bTargetRemote) run(ctx context.Context, script string, stdout func([]byte) error) (string, error) {
	command := exec.CommandContext(ctx, "docker", "exec", "-i", u10bTargetContainer, "sh", "-c", script)
	var out, stderr bytes.Buffer
	command.Stderr = &stderr
	if stdout != nil {
		command.Stdout = writerFunc(stdout)
	} else {
		command.Stdout = &out
	}
	if err := command.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return out.String(), &ssh.CommandError{ExitCode: exit.ExitCode(), Stderr: strings.TrimSpace(stderr.String())}
		}

		return out.String(), err
	}

	return strings.TrimSpace(out.String()), nil
}

type writerFunc func([]byte) error

func (f writerFunc) Write(chunk []byte) (int, error) {
	if err := f(chunk); err != nil {
		return 0, err
	}

	return len(chunk), nil
}

func (r u10bTargetRemote) RunLines(ctx context.Context, lines []string, _ containerfiles.RemoteOptions) (string, error) {
	return r.run(ctx, strings.Join(lines, "\n"), nil)
}

func (r u10bTargetRemote) RunCommand(ctx context.Context, command, _ string, _ containerfiles.RemoteOptions) (string, error) {
	return r.run(ctx, command, nil)
}

func (r u10bTargetRemote) Upload(ctx context.Context, local, remote string) error {
	file, err := os.Open(local)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	command := exec.CommandContext(ctx, "docker", "exec", "-i", u10bTargetContainer, "sh", "-c", "tee "+containerfiles.ShellArgument(remote)+" > /dev/null")
	command.Stdin = file

	return command.Run()
}

func (r u10bTargetRemote) Stream(ctx context.Context, lines []string, write func([]byte) error, _ containerfiles.RemoteOptions) error {
	_, err := r.run(ctx, strings.Join(lines, "\n"), write)

	return err
}

func u10bTargetDocker(t *testing.T, args ...string) string {
	t.Helper()
	output, err := exec.Command("docker", append([]string{"exec", u10bTargetContainer, "docker"}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("docker %s on the target: %v\n%s", strings.Join(args, " "), err, output)
	}

	return strings.TrimSpace(string(output))
}

// TestU10bTheFileBrowserListsAndEditsARealFileOnTheSSHTarget runs the whole
// browser against a real container in the Docker daemon of
// coolify-e2e-ssh-target: list a folder, open a file, save it, and read it
// back from the container. It skips when the target is not running.
func TestU10bTheFileBrowserListsAndEditsARealFileOnTheSSHTarget(t *testing.T) {
	if err := exec.Command("docker", "exec", u10bTargetContainer, "docker", "info").Run(); err != nil {
		t.Skipf("the SSH target %s is not running (see e2e/ssh-target.sh)", u10bTargetContainer)
	}
	if err := exec.Command("docker", "exec", u10bTargetContainer, "docker", "image", "inspect", "nginx:alpine").Run(); err != nil {
		t.Skip("the SSH target has no nginx:alpine image to start a container from")
	}

	_ = exec.Command("docker", "exec", u10bTargetContainer, "docker", "rm", "-f", u10bContainer).Run()
	u10bTargetDocker(t, "run", "-d", "--name", u10bContainer, "nginx:alpine")
	t.Cleanup(func() {
		_ = exec.Command("docker", "exec", u10bTargetContainer, "docker", "rm", "-f", u10bContainer).Run()
	})
	deadline := time.Now().Add(30 * time.Second)
	for u10bTargetDocker(t, "inspect", "-f", "{{.State.Running}}", u10bContainer) != "true" {
		if time.Now().After(deadline) {
			t.Fatal("the container did not start")
		}
		time.Sleep(200 * time.Millisecond)
	}

	client, user := u11Client(t)
	u11UseRemote(t)
	previous := runtimeui.U10bRemoteFor
	runtimeui.U10bRemoteFor = func(context.Context, *models.Server) (containerfiles.Remote, error) { return u10bTargetRemote{}, nil }
	t.Cleanup(func() { runtimeui.U10bRemoteFor = previous })

	app := u11Base("application", u11Application)
	folder := "/usr/share/nginx/html"
	body := func(extra map[string]any) map[string]any { return u10bBody(extra, folder) }

	listing := client.ActingAs(user).GetJSON(app+"/files/state?container="+u10bContainer+"&path="+folder).AssertOK().
		AssertJSONPath("containerRunning", true).
		AssertJSONPath("helper", false)
	if !strings.Contains(listing.Body, `"name":"index.html"`) || !strings.Contains(listing.Body, `"name":"50x.html"`) {
		t.Fatalf("the nginx folder was not listed: %s", listing.Body)
	}

	original := client.ActingAs(user).PostJSON(app+"/files/read", body(map[string]any{"name": "index.html"})).AssertOK().
		AssertJSONPath("language", "html")
	if !strings.Contains(original.Body, "Welcome to nginx!") {
		t.Fatalf("index.html was not read: %s", original.Body)
	}

	edited := "<h1>Edited in Coolify</h1>\n  indented line\n\n"
	client.ActingAs(user).PostJSON(app+"/files/save", body(map[string]any{
		"name": "index.html", "contentBase64": base64.StdEncoding.EncodeToString([]byte(edited)),
	})).AssertOK().AssertJSONPath("message", "Saved.")
	if got := u10bTargetDocker(t, "exec", u10bContainer, "cat", folder+"/index.html"); got != strings.TrimSpace(edited) {
		t.Fatalf("the container holds %q, want the edited text", got)
	}
	// The text comes back byte for byte, with its final newlines.
	client.ActingAs(user).PostJSON(app+"/files/read", body(map[string]any{"name": "index.html"})).AssertOK().
		AssertJSONPath("content", edited)

	client.ActingAs(user).PostJSON(app+"/files/mkdir", body(map[string]any{"name": "assets"})).AssertOK()
	client.ActingAs(user).PostJSON(app+"/files/create", body(map[string]any{"name": "notes.txt"})).AssertOK()
	client.ActingAs(user).PostJSON(app+"/files/chmod", body(map[string]any{"name": "notes.txt", "mode": "600"})).AssertOK()
	client.ActingAs(user).PostJSON(app+"/files/rename", body(map[string]any{"name": "notes.txt", "newName": "todo.txt"})).AssertOK()
	listing = client.ActingAs(user).GetJSON(app + "/files/state?container=" + u10bContainer + "&path=" + folder).AssertOK()
	if !strings.Contains(listing.Body, `"name":"assets","type":"dir"`) ||
		!strings.Contains(listing.Body, `"name":"todo.txt","type":"file","size":0`) ||
		!strings.Contains(listing.Body, `"perms":"600"`) ||
		strings.Contains(listing.Body, `"name":"notes.txt"`) {
		t.Fatalf("the folder after the changes: %s", listing.Body)
	}

	client.ActingAs(user).Upload(u10bFilesURL("application", u11Application, "upload"),
		urlValues("container", u10bContainer, "path", folder), uploadFile("hello.txt", "hello from the browser\n")).AssertOK()
	if got := u10bTargetDocker(t, "exec", u10bContainer, "cat", folder+"/hello.txt"); got != "hello from the browser" {
		t.Fatalf("the upload holds %q", got)
	}

	token := client.ActingAs(user).PostJSON(app+"/files/download", body(map[string]any{"name": "hello.txt"})).AssertOK()
	download := client.ActingAs(user).Get(app + "/files/download/" + jsonString(t, token.Body, "token")).AssertOK()
	if download.Body != "hello from the browser\n" {
		t.Fatalf("the download was %q", download.Body)
	}

	client.ActingAs(user).PostJSON(app+"/files/delete", body(map[string]any{"name": "hello.txt"})).AssertOK()
	client.ActingAs(user).PostJSON(app+"/files/delete", body(map[string]any{"name": "assets"})).AssertOK()
	if out := u10bTargetDocker(t, "exec", u10bContainer, "ls", folder); strings.Contains(out, "hello.txt") || strings.Contains(out, "assets") {
		t.Fatalf("the deleted entries remain: %s", out)
	}
}
