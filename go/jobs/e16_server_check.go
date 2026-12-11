package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/internal/serverchecks"
	"app/internal/ssh"
	"app/models"
)

// ServerCheck is the scheduled container and proxy check of a server. It is
// the Go port of ServerCheckJob's server-level part: it reads the container
// snapshot and records the proxy status.
//
// Three parts need a task that is not ported yet: the resource status
// aggregation (P-14), starting the proxy (E-14), and starting the log drain and
// Sentinel (E-17). The check reports them instead of dropping them silently.
type ServerCheck struct {
	Server models.Server `queue:"model"`
	// Exec is the remote transport. A worker leaves it nil and gets SSH.
	Exec serverchecks.Executor `json:"-"`
}

func (ServerCheck) JobOptions() queue.Options {
	return queue.Options{Queue: "go-high", Tries: 1, Timeout: 60 * time.Second}
}

func (j ServerCheck) Handle(ctx context.Context) error {
	server := &j.Server
	if err := model.LoadMissing(ctx, server, "settings"); err != nil {
		return fmt.Errorf("load server %d: %w", server.ID, err)
	}
	if server.Settings == nil {
		return fmt.Errorf("server %d has no settings row", server.ID)
	}
	if !server.IsFunctional() {
		if serverchecks.ShouldMarkResourcesExited(false, server.Settings.IsReachable) {
			slog.DebugContext(ctx, "server is not reachable; marking its resources exited belongs to P-14", "server_id", server.ID)
		}

		return nil
	}
	if !serverchecks.ShouldCheckContainers(server.IsSwarmWorker(), server.IsBuildServer()) {
		return nil
	}

	exec := j.Exec
	if exec == nil {
		keyPath, err := e15EnsureKeyFile(server)
		if err != nil {
			return fmt.Errorf("read the key of server %d: %w", server.ID, err)
		}
		exec = e15SSHExecutor{runner: ssh.NewRunner(ssh.DefaultOptions()), target: e15SSHTarget(server, keyPath)}
	}

	plan, err := serverchecks.CheckContainers(ctx, exec, serverchecks.CheckOptions{
		ServerUUID:                server.UUID,
		IsSwarm:                   server.IsSwarm(),
		IsSwarmWorker:             server.IsSwarmWorker(),
		IsBuildServer:             server.IsBuildServer(),
		CanDeploy:                 server.CanHostResources(),
		SentinelEnabled:           server.IsSentinelEnabled(),
		FluentBitLogDrainEnabled:  e16FluentBitLogDrainEnabled(server),
		ProxyType:                 string(server.ProxyType()),
		ProxyForceStop:            e16ProxyForceStop(server),
		ProxyTransitionInProgress: e16ProxyTransitionInProgress(ctx, server.UUID),
	})
	if err != nil {
		return fmt.Errorf("check the containers of server %d: %w", server.ID, err)
	}

	if plan.ProxyStatus != "" {
		if err := e16SaveProxyStatus(ctx, server, plan.ProxyStatus); err != nil {
			return err
		}
	}
	if plan.StartSentinel || plan.StartLogDrain || plan.StartProxy {
		slog.DebugContext(ctx, "server check left a dispatch to a task without a Go job",
			"server_id", server.ID,
			"start_sentinel", plan.StartSentinel,
			"start_log_drain", plan.StartLogDrain,
			"start_proxy", plan.StartProxy,
			"containers", len(plan.Containers))
	}

	return nil
}

// e16ProxyForceStop reads the proxy.force_stop flag of the stored proxy
// configuration.
func e16ProxyForceStop(server *models.Server) bool {
	if server.Proxy == nil || server.Proxy.V == nil {
		return false
	}
	forceStop, _ := server.Proxy.V["force_stop"].(bool)

	return forceStop
}

// e16ProxyTransitionInProgress reports whether a proxy start or restart still
// owns the server, so the check does not race it.
func e16ProxyTransitionInProgress(ctx context.Context, serverUUID string) bool {
	found, seen, _ := cache.Get[any](ctx, "proxy-transition:"+serverUUID)

	return seen && found != nil
}

// e16FluentBitLogDrainEnabled reports whether the active log drain relies on
// the coolify-log-drain container.
func e16FluentBitLogDrainEnabled(server *models.Server) bool {
	settings := server.Settings
	if settings == nil {
		return false
	}

	return settings.IsLogdrainNewrelicEnabled || settings.IsLogdrainAxiomEnabled || settings.IsLogdrainCustomEnabled
}

// e16SaveProxyStatus stores the state of the proxy container on the server's
// proxy configuration.
func e16SaveProxyStatus(ctx context.Context, server *models.Server, status string) error {
	proxy := map[string]any{}
	if server.Proxy != nil && server.Proxy.V != nil {
		for key, value := range server.Proxy.V {
			proxy[key] = value
		}
	}
	if current, ok := proxy["status"].(string); ok && current == status {
		return nil
	}
	proxy["status"] = status
	if err := models.F14Update(ctx, server, db.Values{"proxy": db.NewJSON(proxy)}); err != nil {
		return fmt.Errorf("store the proxy status of server %d: %w", server.ID, err)
	}
	stored := db.NewJSON(proxy)
	server.Proxy = &stored

	return nil
}
