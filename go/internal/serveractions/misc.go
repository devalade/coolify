package serveractions

import (
	"context"
	"errors"
	"strings"

	"app/models"
)

// RebootCommand starts the reboot a few seconds later, so the SSH command
// returns before the connection drops.
const RebootCommand = `sh -c 'if command -v systemd-run >/dev/null 2>&1; then systemd-run --on-active=5 --timer-property=AccuracySec=1s systemctl reboot >/dev/null 2>&1; else nohup sh -c "sleep 5; reboot" >/dev/null 2>&1 </dev/null & fi; echo REBOOT_SCHEDULED'`

// RebootServer schedules the reboot of the server. A caller that wants the
// patch check after the reboot dispatches it, as RebootServer does.
func RebootServer(ctx context.Context, exec Executor, server *models.Server) error {
	if err := server.AssertNotTransferredAway(); err != nil {
		return err
	}
	if !server.IsFunctional() {
		return errors.New("Server is not reachable or not ready.")
	}

	output, err := exec.Execute(ctx, []string{RebootCommand}, ExecOptions{})
	if err != nil {
		return err
	}
	if !strings.Contains(output, "REBOOT_SCHEDULED") {
		return errors.New("The reboot could not be started.")
	}

	return nil
}

// RestartContainer restarts one container of the server.
func RestartContainer(ctx context.Context, exec Executor, containerName string) error {
	_, err := exec.Execute(ctx, []string{"docker restart " + quote(containerName)}, ExecOptions{})

	return err
}

// RunCommand runs a user command and returns its output. A failure is the
// output of the command, as RunCommand::handle() with ignore_errors.
func RunCommand(ctx context.Context, exec Executor, command string) string {
	output, err := exec.Execute(ctx, []string{command}, ExecOptions{})
	if err != nil {
		return output
	}

	return output
}

// StopLogDrain stops the log drain container. A failure is ignored.
func StopLogDrain(ctx context.Context, exec Executor) string {
	output, err := exec.Execute(ctx, []string{"docker rm -f coolify-log-drain"}, ExecOptions{})
	if err != nil {
		return ""
	}

	return output
}
