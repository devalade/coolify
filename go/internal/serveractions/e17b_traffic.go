package serveractions

// This file ports ConfigureTrafficAnalytics: it saves the proxy configuration
// with the access log settings, stores the setting, regenerates the read-only
// labels of a Caddy server, and recreates Sentinel.

import (
	"context"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"app/internal/proxy"
	"app/models"
)

// E17bTrafficAnalyticsOptions carry the sibling state that the action does not read
// from the server row. Nil callbacks skip that step.
type E17bTrafficAnalyticsOptions struct {
	Enable bool
	// BaseConfigPath is constants.coolify.base_config_path.
	BaseConfigPath string
	// ProxyConfiguration is server.proxy.last_saved_proxy_configuration.
	ProxyConfiguration string
	// Proxy is server.proxy, so the remembered user access log flags are kept.
	Proxy map[string]any
	// DockerProxyPath is devHostDockerPath(proxyPath), used by the log rotation
	// sidecar volume. Empty uses the proxy path.
	DockerProxyPath string
	// Exec runs the proxy configuration write.
	Exec Executor
	// DefaultConfiguration regenerates the proxy configuration when neither the
	// stored configuration nor the file on disk can be used. E-14 supplies it.
	DefaultConfiguration func(ctx context.Context) (string, error)
	// SaveSettings persists is_traffic_analytics_enabled.
	SaveSettings func(ctx context.Context, enabled bool) error
	// SaveServer persists the proxy attribute.
	SaveServer func(ctx context.Context) error
	// RegenerateLabels rewrites the read-only container labels of the
	// applications on the server (Caddy needs the log directives in them).
	RegenerateLabels func(ctx context.Context) error
	// RestartProxy queues a proxy restart.
	RestartProxy func(ctx context.Context) error
	// StartSentinel recreates Sentinel so it picks up or drops the traffic
	// environment and the proxy log mount.
	StartSentinel func(ctx context.Context) error
	// Now is the clock of the backup file name. Nil uses time.Now.
	Now func() time.Time
}

var e17bStoppedProxyStatuses = map[string]bool{"exited": true, "stopped": true, "stopping": true, "dead": true}

// ConfigureTrafficAnalytics turns traffic analytics on or off. It returns
// whether a proxy restart was queued.
func ConfigureTrafficAnalytics(ctx context.Context, server *models.Server, options E17bTrafficAnalyticsOptions) (bool, error) {
	if server.Settings == nil {
		return false, errors.New("The server has no settings row.")
	}
	if options.Enable {
		if reason := trafficAnalyticsUnsupportedReason(server); reason != nil {
			return false, errors.New(*reason)
		}
	}

	sentinelWasEnabled := server.Settings.IsSentinelEnabled
	hasProxy := server.HasTrafficAnalyticsProxy()

	if hasProxy {
		if err := saveTrafficAnalyticsProxyConfiguration(ctx, server, options); err != nil {
			return false, err
		}
	}

	server.Settings.IsTrafficAnalyticsEnabled = options.Enable
	if options.SaveSettings != nil {
		if err := options.SaveSettings(ctx, options.Enable); err != nil {
			return false, fmt.Errorf("save the traffic analytics setting of server %d: %w", server.ID, err)
		}
	}

	if server.ProxyType() == models.ProxyCaddy && options.RegenerateLabels != nil {
		if err := options.RegenerateLabels(ctx); err != nil {
			return false, fmt.Errorf("regenerate the read-only labels of server %d: %w", server.ID, err)
		}
	}

	// A proxy the user stopped stays stopped; its next start applies the saved
	// configuration.
	restartProxy := hasProxy && !proxyIsStopped(options.Proxy)
	if restartProxy && options.RestartProxy != nil {
		if err := options.RestartProxy(ctx); err != nil {
			return false, fmt.Errorf("queue the proxy restart of server %d: %w", server.ID, err)
		}
	}

	// Enabling analytics needs Sentinel running; when disabling, only restart if
	// Sentinel was already enabled so disabling never turns it on.
	if (options.Enable || sentinelWasEnabled) && options.StartSentinel != nil {
		if err := options.StartSentinel(ctx); err != nil {
			return false, fmt.Errorf("recreate Sentinel of server %d: %w", server.ID, err)
		}
	}

	return restartProxy, nil
}

func trafficAnalyticsUnsupportedReason(server *models.Server) *string {
	if server.IsSwarm() || server.IsBuildServer() {
		reason := "Traffic analytics is not supported on Swarm/Build servers."

		return &reason
	}
	if !server.HasTrafficAnalyticsProxy() {
		reason := "Traffic analytics needs the Traefik or Caddy proxy."

		return &reason
	}

	return nil
}

// saveTrafficAnalyticsProxyConfiguration builds the configuration with the new
// setting, persists it, and writes it to the server. A failure restores the
// setting and the proxy attribute, so a failed save changes nothing.
func saveTrafficAnalyticsProxyConfiguration(ctx context.Context, server *models.Server, options E17bTrafficAnalyticsOptions) error {
	previousEnabled := server.Settings.IsTrafficAnalyticsEnabled
	previousProxy := copyProxy(options.Proxy)
	restore := func() {
		server.Settings.IsTrafficAnalyticsEnabled = previousEnabled
		restoreProxy(options.Proxy, previousProxy)
		if options.SaveServer != nil {
			_ = options.SaveServer(ctx)
		}
	}

	configuration, err := e17bCurrentProxyConfiguration(ctx, server, options)
	if err != nil {
		return err
	}
	if _, err := proxy.PortsFromConfiguration(configuration); err != nil {
		return err
	}

	server.Settings.IsTrafficAnalyticsEnabled = options.Enable
	state := e17bProxyState(server, options)
	updated, err := proxy.ApplyTrafficAnalyticsToConfig(e17bProxyConfigMap(configuration), state)
	if err != nil {
		restore()

		return err
	}
	configuration, err = proxy.DumpYAML(updated)
	if err != nil {
		restore()

		return err
	}
	e17bRememberAccessLogCommands(options.Proxy, state)
	if err := e17bSaveProxyConfiguration(ctx, server, options, configuration); err != nil {
		restore()

		return err
	}

	return nil
}

// e17bCurrentProxyConfiguration is GetProxyConfiguration for the cases the
// action needs: the stored configuration, the file on disk, or a regenerate.
func e17bCurrentProxyConfiguration(ctx context.Context, server *models.Server, options E17bTrafficAnalyticsOptions) (string, error) {
	if strings.TrimSpace(options.ProxyConfiguration) != "" && e17bConfigurationMatchesProxyType(server.ProxyType(), options.ProxyConfiguration) {
		return options.ProxyConfiguration, nil
	}
	if configuration := e17bReadProxyConfigurationFromDisk(ctx, options.Exec, server, options.BaseConfigPath); strings.TrimSpace(configuration) != "" {
		return configuration, nil
	}
	if options.DefaultConfiguration != nil {
		return options.DefaultConfiguration(ctx)
	}

	return "", errors.New("Could not get or generate proxy configuration")
}

func e17bConfigurationMatchesProxyType(proxyType models.ProxyType, configuration string) bool {
	config, err := proxy.ParseComposeYAML(configuration)
	if err != nil {
		return true
	}
	services, _ := config["services"].(map[string]any)
	switch proxyType {
	case models.ProxyTraefik:
		_, ok := services["traefik"]

		return ok
	case models.ProxyCaddy:
		_, ok := services["caddy"]

		return ok
	case models.ProxyNginx:
		_, ok := services["nginx"]

		return ok
	}

	return true
}

const e17bMaxProxyConfigurationSize = 5 * 1024 * 1024

func e17bReadProxyConfigurationFromDisk(ctx context.Context, exec Executor, server *models.Server, basePath string) string {
	if exec == nil {
		return ""
	}
	proxyPath := ProxyPath(server, basePath)
	configurationPath := quote(proxyPath + "/docker-compose.yml")
	readLimit := e17bMaxProxyConfigurationSize + 1
	result, err := exec.Execute(ctx, []string{
		"mkdir -p " + proxyPath,
		"if [ -f " + configurationPath + " ]; then",
		"    if [ \"$(stat -c %s " + configurationPath + ")\" -gt " + itoa(e17bMaxProxyConfigurationSize) + " ]; then",
		"        echo '__COOLIFY_PROXY_CONFIG_TOO_LARGE__'",
		"    else",
		"        head -c " + itoa(readLimit) + " " + configurationPath,
		"    fi",
		"fi",
	}, ExecOptions{NoSudo: false})
	if err != nil {
		return ""
	}
	if result == "__COOLIFY_PROXY_CONFIG_TOO_LARGE__" || len(result) > e17bMaxProxyConfigurationSize {
		return ""
	}

	return result
}

// e17bSaveProxyConfiguration is SaveProxyConfiguration: it validates the
// container name, stores the configuration on the server row, and writes the
// file, with a timestamped backup when the configuration changed.
func e17bSaveProxyConfiguration(ctx context.Context, server *models.Server, options E17bTrafficAnalyticsOptions, configuration string) error {
	config, err := proxy.ParseComposeYAML(configuration)
	if err != nil {
		return err
	}
	if !server.IsSwarm() {
		if err := e17bAssertProxyContainerName(config); err != nil {
			return err
		}
	}

	proxyPath := ProxyPath(server, options.BaseConfigPath)
	encoded := base64.StdEncoding.EncodeToString([]byte(configuration))
	sum := md5.Sum([]byte(encoded))
	newHash := hex.EncodeToString(sum[:])

	oldHash := ""
	if options.Proxy != nil {
		oldHash, _ = options.Proxy["last_saved_settings"].(string)
	}
	configChanged := oldHash != "" && oldHash != newHash

	// The saved settings hash and the full configuration live in the database, so
	// a restart reads them without the server.
	if options.Proxy != nil {
		options.Proxy["last_saved_settings"] = newHash
		options.Proxy["last_saved_proxy_configuration"] = configuration
	}
	if options.SaveServer != nil {
		if err := options.SaveServer(ctx); err != nil {
			return fmt.Errorf("save the proxy configuration of server %d: %w", server.ID, err)
		}
	}

	backupPath := proxyPath + "/backups"
	commands := []string{"mkdir -p " + proxyPath}
	if configChanged {
		shortHash := oldHash
		if len(shortHash) > 8 {
			shortHash = shortHash[:8]
		}
		now := time.Now()
		if options.Now != nil {
			now = options.Now()
		}
		backupFile := "docker-compose." + now.Format("2006-01-02_15-04-05") + "." + shortHash + ".yml"
		commands = append(commands, "mkdir -p "+backupPath)
		// Skip the backup when a file with the same hash already exists.
		commands = append(commands,
			"if [ -z \"$(find "+backupPath+" -maxdepth 1 -name 'docker-compose.*."+shortHash+".yml')\" ]; then",
			"    cp -f "+proxyPath+"/docker-compose.yml "+backupPath+"/"+backupFile+" 2>/dev/null || true",
			"fi",
		)
		commands = append(commands, "find "+backupPath+" -maxdepth 1 -name 'docker-compose.*.yml' | sort -r | tail -n +11 | xargs -r rm -f")
	}
	commands = append(commands, "echo '"+encoded+"' | base64 -d | tee "+proxyPath+"/docker-compose.yml > /dev/null")

	_, err = options.Exec.Execute(ctx, commands, ExecOptions{})

	return err
}

func e17bAssertProxyContainerName(config map[string]any) error {
	services, _ := config["services"].(map[string]any)
	for _, name := range []string{"traefik", "caddy"} {
		service, ok := services[name].(map[string]any)
		if !ok {
			continue
		}
		containerName := ""
		switch value := service["container_name"].(type) {
		case string:
			containerName = value
		case proxy.Tagged:
			if text, ok := value.Value.(string); ok {
				containerName = text
			}
		}
		if containerName != "coolify-proxy" {
			return fmt.Errorf("The %s container_name must be coolify-proxy. Coolify uses this name to manage the proxy.", name)
		}
	}

	return nil
}

func e17bProxyState(server *models.Server, options E17bTrafficAnalyticsOptions) *proxy.ServerState {
	state := &proxy.ServerState{
		Type:            string(server.ProxyType()),
		Swarm:           server.IsSwarm(),
		ProxyPath:       ProxyPath(server, options.BaseConfigPath),
		DockerProxyPath: options.DockerProxyPath,
		Analytics:       options.Enable,
	}
	if options.Proxy != nil {
		if commands, ok := options.Proxy[proxy.TraefikUserAccessLogCommandsKey].([]any); ok {
			state.UserAccessLogCommandsSet = true
			for _, command := range commands {
				if text, ok := command.(string); ok {
					state.UserAccessLogCommands = append(state.UserAccessLogCommands, text)
				}
			}
		} else if commands, ok := options.Proxy[proxy.TraefikUserAccessLogCommandsKey].([]string); ok {
			state.UserAccessLogCommandsSet = true
			state.UserAccessLogCommands = append(state.UserAccessLogCommands, commands...)
		}
	}

	return state
}

func e17bRememberAccessLogCommands(proxyJSON map[string]any, state *proxy.ServerState) {
	if proxyJSON == nil {
		return
	}
	if state.UserAccessLogCommandsSet {
		values := make([]any, 0, len(state.UserAccessLogCommands))
		for _, command := range state.UserAccessLogCommands {
			values = append(values, command)
		}
		proxyJSON[proxy.TraefikUserAccessLogCommandsKey] = values

		return
	}
	delete(proxyJSON, proxy.TraefikUserAccessLogCommandsKey)
}

func proxyIsStopped(proxyJSON map[string]any) bool {
	if proxyJSON == nil {
		return false
	}
	if forceStop, ok := proxyJSON["force_stop"].(bool); ok && forceStop {
		return true
	}
	status, _ := proxyJSON["status"].(string)

	return e17bStoppedProxyStatuses[status]
}

func copyProxy(value map[string]any) map[string]any {
	if value == nil {
		return nil
	}
	cloned := make(map[string]any, len(value))
	for key, item := range value {
		cloned[key] = item
	}

	return cloned
}

func restoreProxy(target, source map[string]any) {
	if target == nil {
		return
	}
	for key := range target {
		delete(target, key)
	}
	for key, item := range source {
		target[key] = item
	}
}

func e17bProxyConfigMap(configuration string) map[string]any {
	config, err := proxy.ParseComposeYAML(configuration)
	if err != nil {
		return map[string]any{}
	}

	return config
}
