package jobs

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/internal/proxy"
	"app/internal/serveractions"
	"app/models"
	"app/services"
)

// U14ProxyStart starts or restarts the proxy of a server with the stored
// configuration, as StartProxy::dispatch() does on the deployment queue. The
// page that changes the proxy type returns before the pull and the start.
type U14ProxyStart struct {
	Server models.Server `queue:"model"`
	// Exec is the remote transport. A worker leaves it nil and gets SSH.
	Exec serveractions.Executor `json:"-"`
	// Restart is set when the proxy already ran.
	Restart bool `json:"restart"`
}

// JobOptions gives the image pull and the start the time they need.
func (U14ProxyStart) JobOptions() queue.Options {
	return queue.Options{Queue: "go-default", Tries: 1, Timeout: 10 * time.Minute}
}

// Handle writes the configuration again and starts the proxy.
func (j U14ProxyStart) Handle(ctx context.Context) error {
	server := &j.Server
	if err := model.LoadMissing(ctx, server, "settings", "private_key"); err != nil {
		return fmt.Errorf("load server %d: %w", server.ID, err)
	}
	if !server.IsFunctional() || !server.IsProxyShouldRun() {
		return nil
	}

	exec := j.Exec
	if exec == nil {
		runner, err := e17ExecutorFor(server)
		if err != nil {
			return err
		}
		exec = runner
	}

	e14Server, err := u14JobE14Server(ctx, server)
	if err != nil {
		return err
	}
	configuration := u14JobStoredConfiguration(server)
	if strings.TrimSpace(configuration) == "" {
		configuration, err = u14JobGenerateConfiguration(ctx, server)
		if err != nil {
			return err
		}
	}
	commands, err := proxy.E14SaveConfigurationCommands(e14Server, configuration, time.Now(), u14JobStoredHash(server))
	if err != nil {
		return err
	}
	values := u14JobProxyJSON(server)
	values["last_saved_settings"] = proxy.E14ConfigurationHash(configuration)
	values["last_saved_proxy_configuration"] = configuration
	values["status"] = "starting"
	if err := models.F14Update(ctx, server, db.Values{"proxy": &db.JSON[map[string]any]{V: values}}); err != nil {
		return fmt.Errorf("store the proxy configuration of server %d: %w", server.ID, err)
	}
	if _, err := exec.Execute(ctx, commands, serveractions.ExecOptions{}); err != nil {
		values["status"] = "exited"
		_ = models.F14Update(ctx, server, db.Values{"proxy": &db.JSON[map[string]any]{V: values}})

		return fmt.Errorf("write the proxy configuration of server %d: %w", server.ID, err)
	}

	if _, err := exec.Execute(ctx, proxy.E14StartCommands(e14Server), serveractions.ExecOptions{}); err != nil {
		values["status"] = "exited"
		_ = models.F14Update(ctx, server, db.Values{"proxy": &db.JSON[map[string]any]{V: values}})

		return fmt.Errorf("start the proxy of server %d: %w", server.ID, err)
	}

	values["status"] = "running"
	values["type"] = string(server.ProxyType())
	values["force_stop"] = false
	values["certificates_restart_required"] = false
	values["last_applied_settings"] = values["last_saved_settings"]
	if err := models.F14Update(ctx, server, db.Values{"proxy": &db.JSON[map[string]any]{V: values}}); err != nil {
		return fmt.Errorf("record the running proxy of server %d: %w", server.ID, err)
	}

	return u14AfterProxyStart(ctx, exec, server)
}

// u14AfterProxyStart is ProxyStatusChangedNotification for a running proxy: the
// catch-all configuration with its error page container, the maintenance pages,
// then the dashboard routes.
func u14AfterProxyStart(ctx context.Context, exec serveractions.Executor, server *models.Server) error {
	options := serveractions.NewProxyPagesOptions(ctx, server, u14JobBaseConfigPath(), services.From(ctx).Billing.IsCloud())
	if err := serveractions.SetupDefaultRedirect(ctx, exec, server, options); err != nil {
		return fmt.Errorf("write the default redirect of server %d: %w", server.ID, err)
	}
	if err := SetupServerMaintenancePages(ctx, exec, server); err != nil {
		return err
	}
	if err := serveractions.SetupDynamicProxyConfiguration(ctx, exec, server, options); err != nil {
		return fmt.Errorf("write the dashboard routes of server %d: %w", server.ID, err)
	}

	return nil
}

// ProxyFilesExecutorOverride replaces the SSH transport of
// SetupDynamicProxyConfiguration. A test sets it to record the commands.
var ProxyFilesExecutorOverride func(ctx context.Context, server *models.Server) (serveractions.Executor, error)

// SetupDynamicProxyConfiguration is Server::setupDynamicProxyConfiguration() on
// its own: the dashboard routes on the proxy of the Coolify host, or their
// removal. app:init calls it at every boot.
func SetupDynamicProxyConfiguration(ctx context.Context, server *models.Server) error {
	if err := model.LoadMissing(ctx, server, "settings", "private_key"); err != nil {
		return fmt.Errorf("load server %d: %w", server.ID, err)
	}

	var exec serveractions.Executor
	if ProxyFilesExecutorOverride != nil {
		override, err := ProxyFilesExecutorOverride(ctx, server)
		if err != nil {
			return err
		}
		exec = override
	} else {
		runner, err := e17ExecutorFor(server)
		if err != nil {
			return err
		}
		exec = runner
	}

	options := serveractions.NewProxyPagesOptions(ctx, server, u14JobBaseConfigPath(), services.From(ctx).Billing.IsCloud())
	if err := serveractions.SetupDynamicProxyConfiguration(ctx, exec, server, options); err != nil {
		return fmt.Errorf("write the dashboard routes of server %d: %w", server.ID, err)
	}

	return nil
}

// u14JobBaseConfigPath is constants.coolify.base_config_path.
func u14JobBaseConfigPath() string {
	if basePath := os.Getenv("BASE_CONFIG_PATH"); basePath != "" {
		return basePath
	}

	return "/data/coolify"
}

// u14JobProxyJSON copies the proxy attribute of the server.
func u14JobProxyJSON(server *models.Server) map[string]any {
	values := map[string]any{}
	if server.Proxy != nil {
		for key, value := range server.Proxy.V {
			values[key] = value
		}
	}

	return values
}

// u14JobStoredConfiguration is
// $server->proxy->last_saved_proxy_configuration.
func u14JobStoredConfiguration(server *models.Server) string {
	value, _ := u14JobProxyJSON(server)["last_saved_proxy_configuration"].(string)

	return value
}

// u14JobStoredHash is $server->proxy->last_saved_settings.
func u14JobStoredHash(server *models.Server) string {
	value, _ := u14JobProxyJSON(server)["last_saved_settings"].(string)

	return value
}

// u14JobProxyPath is Server::proxyPath().
func u14JobProxyPath(ctx context.Context, server *models.Server) string {
	return serveractions.ProxyPath(server, u14JobBaseConfigPath())
}

// u14JobNetworks lists the networks of the destinations of the server.
func u14JobNetworks(ctx context.Context, server *models.Server) ([]string, error) {
	seen := map[string]bool{}
	networks := []string{}
	for _, table := range []string{"standalone_dockers", "swarm_dockers"} {
		rows, err := db.Table(table).
			Select("network").
			WhereEq("server_id", server.ID).
			Get[struct {
			Network string `db:"network"`
		}](ctx)
		if err != nil {
			return nil, fmt.Errorf("list the %s networks of server %d: %w", table, server.ID, err)
		}
		for _, row := range rows {
			if row.Network == "" || seen[row.Network] {
				continue
			}
			seen[row.Network] = true
			networks = append(networks, row.Network)
		}
	}

	return networks, nil
}

// u14JobE14Server is the proxy state that the start and save helpers read.
func u14JobE14Server(ctx context.Context, server *models.Server) (proxy.E14Server, error) {
	networks, err := u14JobNetworks(ctx, server)
	if err != nil {
		return proxy.E14Server{}, err
	}
	dockerVersion := ""
	if server.Settings != nil && server.Settings.DockerVersion != nil {
		dockerVersion = *server.Settings.DockerVersion
	}

	caddyfile, err := serveractions.StartCaddyfile(ctx, server)
	if err != nil {
		return proxy.E14Server{}, err
	}

	return proxy.E14Server{
		ProxyType:     string(server.ProxyType()),
		Swarm:         server.IsSwarm(),
		NonRoot:       server.IsNonRoot(),
		DockerVersion: dockerVersion,
		ProxyPath:     u14JobProxyPath(ctx, server),
		Caddyfile:     caddyfile,
		Networks:      networks,
		AllNetworks:   networks,
	}, nil
}

// u14JobGenerateConfiguration rebuilds the default proxy configuration with
// the flags of the stored one.
func u14JobGenerateConfiguration(ctx context.Context, server *models.Server) (string, error) {
	state, err := u14JobProxyState(ctx, server)
	if err != nil {
		return "", err
	}
	customCommands := proxy.ExtractCustomProxyCommands(state, u14JobStoredConfiguration(server))
	configuration, err := proxy.GenerateDefaultProxyConfiguration(state, customCommands)
	if err != nil {
		return "", err
	}

	return strings.TrimSpace(configuration), nil
}

// u14JobProxyState is the state that the configuration generator reads.
func u14JobProxyState(ctx context.Context, server *models.Server) (*proxy.ServerState, error) {
	networks, err := u14JobNetworks(ctx, server)
	if err != nil {
		return nil, err
	}
	state := &proxy.ServerState{
		Type:      string(server.ProxyType()),
		Swarm:     server.IsSwarm(),
		ProxyPath: u14JobProxyPath(ctx, server),
		Analytics: server.IsTrafficAnalyticsEnabled() && server.HasTrafficAnalyticsProxy(),
		Networks:  networks,
	}
	proxyJSON := u14JobProxyJSON(server)
	if commands, ok := proxyJSON[proxy.TraefikUserAccessLogCommandsKey].([]any); ok {
		state.UserAccessLogCommandsSet = true
		for _, command := range commands {
			if text, ok := command.(string); ok {
				state.UserAccessLogCommands = append(state.UserAccessLogCommands, text)
			}
		}
	} else if commands, ok := proxyJSON[proxy.TraefikUserAccessLogCommandsKey].([]string); ok {
		state.UserAccessLogCommandsSet = true
		state.UserAccessLogCommands = append(state.UserAccessLogCommands, commands...)
	}

	return state, nil
}
