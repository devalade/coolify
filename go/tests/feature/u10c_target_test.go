package feature_test

import (
	"bytes"
	"context"
	"os/exec"
	"strings"
	"testing"

	"app/internal/serveractions"
	"app/jobs"
	"app/models"
)

// u10cTargetExecutor runs the commands of the maintenance setup in the shell of
// coolify-e2e-ssh-target, which has its own Docker daemon, and stages uploads
// through the standard input of tee, as the SSH runner does. The target has no
// key file on this machine, so docker exec stands in for ssh; the commands and
// the daemon they work on are real.
type u10cTargetExecutor struct{}

func (u10cTargetExecutor) Execute(ctx context.Context, commands []string, _ serveractions.ExecOptions) (string, error) {
	command := exec.CommandContext(ctx, "docker", "exec", "-i", u10bTargetContainer, "sh", "-c", strings.Join(commands, "\n"))
	var output bytes.Buffer
	command.Stdout = &output
	command.Stderr = &output
	if err := command.Run(); err != nil {
		return output.String(), err
	}

	return strings.TrimSpace(output.String()), nil
}

func (u10cTargetExecutor) Upload(ctx context.Context, remotePath, contents string) error {
	command := exec.CommandContext(ctx, "docker", "exec", "-i", u10bTargetContainer, "sh", "-c", "tee '"+remotePath+"' > /dev/null")
	command.Stdin = strings.NewReader(contents)

	return command.Run()
}

func u10cTarget(t *testing.T, args ...string) string {
	t.Helper()
	output, err := exec.Command("docker", append([]string{"exec", u10bTargetContainer}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("%s on the target: %v\n%s", strings.Join(args, " "), err, output)
	}

	return strings.TrimSpace(string(output))
}

// TestMaintenanceModeWritesTheRealFilesOnTheSSHTarget turns maintenance mode on
// and off through the screen of an application, with the real commands run in
// the Docker daemon of coolify-e2e-ssh-target: the pages and the Traefik
// configuration appear on its disk, the error page container serves the page,
// and everything is gone after maintenance mode ends. It skips when the target
// is not running or cannot pull busybox:musl.
func TestMaintenanceModeWritesTheRealFilesOnTheSSHTarget(t *testing.T) {
	if err := exec.Command("docker", "exec", u10bTargetContainer, "docker", "info").Run(); err != nil {
		t.Skipf("the SSH target %s is not running (see e2e/ssh-target.sh)", u10bTargetContainer)
	}
	if err := exec.Command("docker", "exec", u10bTargetContainer, "docker", "image", "inspect", "busybox:musl").Run(); err != nil {
		if err := exec.Command("docker", "exec", u10bTargetContainer, "docker", "pull", "busybox:musl").Run(); err != nil {
			t.Skip("the SSH target has no busybox:musl image and cannot pull it")
		}
	}
	if output, _ := exec.Command("docker", "exec", u10bTargetContainer, "docker", "ps", "-aq", "--filter", "name=^coolify-proxy-error-pages$").Output(); strings.TrimSpace(string(output)) != "" {
		t.Skip("the SSH target already runs coolify-proxy-error-pages")
	}

	const base = "/tmp/u10c-coolify"
	t.Setenv("BASE_CONFIG_PATH", base)
	t.Cleanup(func() {
		_ = exec.Command("docker", "exec", u10bTargetContainer, "docker", "rm", "-f", "coolify-proxy-error-pages").Run()
		_ = exec.Command("docker", "exec", u10bTargetContainer, "rm", "-rf", base).Run()
	})

	client, user, _ := u10cClient(t, `{"type":"TRAEFIK","redirect_url":"https://example.com"}`)
	jobs.MaintenanceExecutorOverride = func(context.Context, *models.Server) (serveractions.Executor, error) {
		return u10cTargetExecutor{}, nil
	}

	client.ActingAs(user).
		From(u10cApplicationPath).
		Post(u10cApplicationPath+"/toggle", nil).
		AssertRedirect(u10cApplicationPath)

	pageFile := base + "/proxy/error-pages/maintenance-" + u10Application + ".html"
	configFile := base + "/proxy/dynamic/coolify-maintenance.yaml"
	if got := u10cTarget(t, "cat", configFile); got+"\n" != u10cTraefikApplication {
		t.Fatalf("the Traefik configuration on the target differs.\nwant:\n%s\ngot:\n%s", u10cTraefikApplication, got)
	}
	if mode := u10cTarget(t, "stat", "-c", "%a", pageFile); mode != "644" {
		t.Fatalf("the page has mode %s, want 644", mode)
	}
	if running := u10cTarget(t, "docker", "inspect", "-f", "{{.State.Running}} {{.HostConfig.RestartPolicy.Name}}", "coolify-proxy-error-pages"); running != "true unless-stopped" {
		t.Fatalf("the error page container state = %q", running)
	}
	served := u10cTarget(t, "docker", "exec", "coolify-proxy-error-pages", "wget", "-qO-", "http://127.0.0.1:80/maintenance-"+u10Application+".html")
	if !strings.Contains(served, "We are doing some maintenance") {
		t.Fatalf("the container does not serve the maintenance page: %s", served)
	}

	client.ActingAs(user).
		From(u10cApplicationPath).
		Post(u10cApplicationPath+"/toggle", nil).
		AssertRedirect(u10cApplicationPath)

	if err := exec.Command("docker", "exec", u10bTargetContainer, "test", "-e", configFile).Run(); err == nil {
		t.Fatal("the Traefik configuration is still on the target")
	}
	if err := exec.Command("docker", "exec", u10bTargetContainer, "test", "-e", pageFile).Run(); err == nil {
		t.Fatal("the maintenance page is still on the target")
	}
	if left := u10cTarget(t, "docker", "ps", "-aq", "--filter", "name=^coolify-proxy-error-pages$"); left != "" {
		t.Fatalf("the error page container is still on the target: %s", left)
	}
}
