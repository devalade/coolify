// Package terminalui is the Coolify side of the web terminal (task U-16). The
// terminal JavaScript stays as it is: the terminal server in
// docker/coolify-terminal starts the PTY, and the xterm client talks to it over
// a WebSocket. This package replaces the PHP backend that the terminal server
// calls: it authenticates the browser session, hands out one-time tokens, and
// gives the terminal server the one SSH command a session may run.
package terminalui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.laravel.com/config"

	appconfig "app/config"
	"app/handlers/runtimeui"
	"app/internal/containerfiles"
	"app/internal/docker"
	"app/internal/serverops"
	"app/internal/ssh"
	"app/internal/stripe"
	"app/internal/terminalsession"
	"app/models"
	"app/services"
)

// U16Backend is what the session service asks of the outside world. Tests
// replace it to answer without SSH, Docker or a key file.
var U16Backend terminalsession.Backend = u16ProductionBackend{}

func u16Service() *terminalsession.Service {
	terminal := u16Terminal()

	return &terminalsession.Service{
		Backend:        U16Backend,
		DetachKeys:     terminal.DetachKeys,
		HistoryLines:   terminal.ConsoleHistoryLines,
		CommandTimeout: time.Duration(terminal.CommandTimeout) * time.Second,
	}
}

// U16WriteKeyFile writes the private key of a server to the key directory of
// the terminal server. Tests replace it.
var U16WriteKeyFile = u16WriteKeyFile

type u16ProductionBackend struct{}

// ContainerRunning is getContainerStatus(): a failed or empty answer is "not
// running", so the session is refused.
func (u16ProductionBackend) ContainerRunning(ctx context.Context, server *models.Server, container string) (bool, error) {
	remote, err := runtimeui.U11RemoteFor(ctx, server)
	if err != nil {
		return false, err
	}
	output, err := remote.Execute(ctx, []string{docker.BuildContainerStatusCommand(server.IsSwarm(), container)}, serverops.ExecOptions{})
	if err != nil {
		return false, nil
	}

	return u16ContainerRunning(server.IsSwarm(), output), nil
}

// u16ContainerRunning reads the answer of `docker inspect` or, on Swarm, of
// `docker service ls`.
func u16ContainerRunning(swarm bool, output string) bool {
	rows := docker.ParseContainerJSONLines(output)
	if len(rows) == 0 {
		return false
	}
	if swarm {
		replicas, _ := rows[0]["Replicas"].(string)
		active, total, found := strings.Cut(replicas, "/")
		if !found {
			return false
		}
		activeCount, activeErr := strconv.Atoi(strings.TrimSpace(active))
		totalCount, totalErr := strconv.Atoi(strings.TrimSpace(total))

		return activeErr == nil && totalErr == nil && activeCount == totalCount
	}
	state, _ := rows[0]["State"].(map[string]any)
	status, _ := state["Status"].(string)

	return status == "running"
}

// SSHCommand builds the command of the session and makes sure that the key
// file exists, as validateSshKey() does for every PHP SSH command.
func (u16ProductionBackend) SSHCommand(ctx context.Context, server *models.Server, remoteCommand string, timeout time.Duration) (string, error) {
	target, err := containerfiles.TargetForServer(ctx, server)
	if err != nil {
		return "", err
	}
	if server.PrivateKey == nil || server.PrivateKey.PrivateKey == nil {
		return "", errors.New("the server has no private key")
	}
	if err := U16WriteKeyFile(target.KeyPath, server.PrivateKey.PrivateKey.Value); err != nil {
		return "", err
	}

	return ssh.NewRunner(ssh.DefaultOptions()).TerminalCommand(ctx, target, remoteCommand, timeout)
}

// TeamHasSubscription is serverTeamHasSubscription(): on Cloud the team of the
// server needs an active subscription or one that ends at the period end. The
// root team is exempt, and a self-hosted instance is not limited.
func (u16ProductionBackend) TeamHasSubscription(ctx context.Context, server *models.Server) (bool, error) {
	billing := services.From(ctx).Billing
	if !billing.IsCloud() || server.TeamID == models.RootTeamID {
		return true, nil
	}
	subscription, err := stripe.TeamSubscription(ctx, server.TeamID)
	if err != nil {
		return false, err
	}

	return subscription != nil && billing.IsStripe() &&
		(subscription.StripeInvoicePaid || subscription.StripeCancelAtPeriodEnd), nil
}

// u16WriteKeyFile writes the key when the file is missing or differs, owner
// read and write only.
func u16WriteKeyFile(path, key string) error {
	if current, err := os.ReadFile(path); err == nil && string(current) == key {
		if info, err := os.Stat(path); err == nil && info.Mode().Perm() == 0o600 {
			return nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create the key directory: %w", err)
	}
	file, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("create the SSH key temp file: %w", err)
	}
	temporary := file.Name()
	if err := u16FillKeyFile(file, key); err != nil {
		_ = os.Remove(temporary)

		return err
	}
	if err := os.Rename(temporary, path); err != nil {
		_ = os.Remove(temporary)

		return fmt.Errorf("replace the SSH key file: %w", err)
	}

	return nil
}

// u16FillKeyFile writes the key to a fresh temp file, closes it, and sets the
// mode of the final file.
func u16FillKeyFile(file *os.File, key string) error {
	_, err := file.WriteString(key)
	closeErr := file.Close()
	if err != nil {
		return fmt.Errorf("write the SSH key file: %w", err)
	}
	if closeErr != nil {
		return fmt.Errorf("write the SSH key file: %w", closeErr)
	}
	if err := os.Chmod(file.Name(), 0o600); err != nil {
		return fmt.Errorf("protect the SSH key file: %w", err)
	}

	return nil
}

// u16ClientConfig is window.terminalConfig: where the browser finds the
// terminal server. Empty values keep the defaults of the client.
type u16ClientConfig struct {
	Protocol string `json:"protocol"`
	Host     string `json:"host"`
	Port     string `json:"port"`
}

var (
	u16TerminalOnce      sync.Once
	u16TerminalConstants appconfig.TerminalConstants
)

// u16Terminal is config('constants.terminal'). The environment does not change
// while the process runs, so it is read once.
func u16Terminal() appconfig.TerminalConstants {
	u16TerminalOnce.Do(func() {
		u16TerminalConstants = appconfig.TerminalFromEnv(config.ReadEnv(config.Root()))
	})

	return u16TerminalConstants
}

func u16Config() u16ClientConfig {
	terminal := u16Terminal()

	return u16ClientConfig{Protocol: terminal.Protocol, Host: terminal.Host, Port: terminal.Port}
}
