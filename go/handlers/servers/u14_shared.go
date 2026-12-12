package servers

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/cache"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/proxy"
	"app/internal/serveractions"
	"app/internal/ssh"
	"app/models"
	"app/policies"
	"app/services"
)

// U-14 ports the proxy, Sentinel and analytics screens of
// App\Livewire\Server\Proxy, App\Livewire\Server\Sentinel and the traffic
// analytics settings of App\Livewire\Server\TrafficAnalyticsSettings.

// u14ProxyErrorPageMaxBytes is Server::PROXY_ERROR_PAGE_MAX_BYTES.
const u14ProxyErrorPageMaxBytes = 1048576

var u14ProxyFilenamePattern = regexp.MustCompile(`^[a-zA-Z0-9._-]+$`)

// u14RequireSentinel answers 403 unless the user may read Sentinel, which the
// PHP policy grants to a team admin.
func u14RequireSentinel(r *web.Request, server *models.Server) *web.Response {
	if err := auth.Authorize(r.Context(), policies.ViewServerSentinel(server)); err != nil {
		return web.Fail(err)
	}

	return nil
}

// u14RequireManageSentinel answers 403 unless the user may change Sentinel.
func u14RequireManageSentinel(r *web.Request, server *models.Server) *web.Response {
	if err := auth.Authorize(r.Context(), policies.ManageServerSentinel(server)); err != nil {
		return web.Fail(err)
	}

	return nil
}

// u14RequireManageProxy answers 403 unless the user may manage the proxy.
func u14RequireManageProxy(r *web.Request, server *models.Server) *web.Response {
	if err := auth.Authorize(r.Context(), policies.ManageServerProxy(server)); err != nil {
		return web.Fail(err)
	}

	return nil
}

// u14BaseConfigPath is constants.coolify.base_config_path.
func u14BaseConfigPath() string {
	if value := os.Getenv("BASE_CONFIG_PATH"); value != "" {
		return value
	}

	return "/data/coolify"
}

// u14ProxyPath is Server::proxyPath().
func u14ProxyPath(ctx context.Context, server *models.Server) string {
	return serveractions.ProxyPath(server, u14BaseConfigPath())
}

// u14ProxyJSON copies the proxy attribute so a write does not mutate the
// loaded model before it is saved.
func u14ProxyJSON(server *models.Server) map[string]any {
	values := map[string]any{}
	if server.Proxy != nil {
		for key, value := range server.Proxy.V {
			values[key] = value
		}
	}

	return values
}

// u14SaveProxyJSON writes the proxy attribute of a server.
func u14SaveProxyJSON(ctx context.Context, server *models.Server, values map[string]any) error {
	return models.F14Update(ctx, server, db.Values{"proxy": &db.JSON[map[string]any]{V: values}})
}

// u14ProxyValue reads one key of the proxy attribute.
func u14ProxyValue(server *models.Server, key string) any {
	if server.Proxy == nil {
		return nil
	}

	return server.Proxy.V[key]
}

// u14ProxyStatus is the status the proxy page shows, "exited" when the server
// has no proxy yet.
func u14ProxyStatus(server *models.Server) string {
	status, _ := u14ProxyValue(server, "status").(string)
	if status == "" {
		return "exited"
	}

	return status
}

// u14ProxyRedirectEnabled is data_get($server->proxy, 'redirect_enabled', true).
func u14ProxyRedirectEnabled(server *models.Server) bool {
	raw, present := u14ProxyValue(server, "redirect_enabled").(bool)

	return !present || raw
}

// u14ProxyRedirectURL is data_get($server->proxy, 'redirect_url').
func u14ProxyRedirectURL(server *models.Server) string {
	value, _ := u14ProxyValue(server, "redirect_url").(string)

	return value
}

// u14ProxyStoredConfiguration is
// $server->proxy->last_saved_proxy_configuration.
func u14ProxyStoredConfiguration(server *models.Server) string {
	value, _ := u14ProxyValue(server, "last_saved_proxy_configuration").(string)

	return value
}

// u14ProxyStoredHash is $server->proxy->last_saved_settings.
func u14ProxyStoredHash(server *models.Server) string {
	value, _ := u14ProxyValue(server, "last_saved_settings").(string)

	return value
}

// u14ProxyPendingRestart is Server::hasPendingProxyConfiguration(), with the
// reason the page shows.
func u14ProxyPendingRestart(server *models.Server) string {
	if u14ProxyStatus(server) != "running" {
		return ""
	}
	if restartRequired, _ := u14ProxyValue(server, "certificates_restart_required").(bool); restartRequired {
		return "certificates"
	}
	saved, savedOK := u14ProxyValue(server, "last_saved_settings").(string)
	applied, appliedOK := u14ProxyValue(server, "last_applied_settings").(string)
	if savedOK && appliedOK && saved != "" && applied != "" && saved != applied {
		return "settings"
	}

	return ""
}

// u14ProxyNetworks are the Docker networks of the destinations of the server.
func u14ProxyNetworks(ctx context.Context, server *models.Server) ([]string, error) {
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

// u14ProxyState is the server state that the proxy configuration generator
// reads.
func u14ProxyState(ctx context.Context, server *models.Server) (*proxy.ServerState, error) {
	networks, err := u14ProxyNetworks(ctx, server)
	if err != nil {
		return nil, err
	}
	state := &proxy.ServerState{
		Type:      string(server.ProxyType()),
		Swarm:     server.IsSwarm(),
		ProxyPath: u14ProxyPath(ctx, server),
		Analytics: server.IsTrafficAnalyticsEnabled() && server.HasTrafficAnalyticsProxy(),
		Networks:  networks,
	}
	proxyJSON := u14ProxyJSON(server)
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

// u14E14Server is the proxy state that the start, save and ACME helpers read.
func u14E14Server(ctx context.Context, server *models.Server) (proxy.E14Server, error) {
	networks, err := u14ProxyNetworks(ctx, server)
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
		ProxyPath:     u14ProxyPath(ctx, server),
		Caddyfile:     caddyfile,
		Networks:      networks,
		AllNetworks:   networks,
	}, nil
}

// u14GenerateProxyConfiguration builds the default proxy configuration,
// keeping the flags the user added to the existing one unless forced.
func u14GenerateProxyConfiguration(ctx context.Context, server *models.Server, existing string, forced bool) (string, error) {
	state, err := u14ProxyState(ctx, server)
	if err != nil {
		return "", err
	}
	customCommands := []string{}
	if !forced {
		customCommands = proxy.ExtractCustomProxyCommands(state, existing)
	}
	configuration, err := proxy.GenerateDefaultProxyConfiguration(state, customCommands)
	if err != nil {
		return "", err
	}

	return strings.TrimSpace(configuration), nil
}

// u14CurrentProxyConfiguration is GetProxyConfiguration::run(): the stored
// configuration, the file on the server, or a regenerated default.
func u14CurrentProxyConfiguration(ctx context.Context, server *models.Server) (string, error) {
	proxyType := string(server.ProxyType())
	if proxyType == string(models.ProxyNone) {
		return "OK", nil
	}

	configuration := u14ProxyStoredConfiguration(server)
	if strings.TrimSpace(configuration) != "" && !proxy.E14ConfigurationMatchesProxyType(proxyType, configuration) {
		configuration = ""
	}

	if strings.TrimSpace(configuration) == "" && server.IsFunctional() {
		backfilled, err := u14BackfillProxyConfiguration(ctx, server)
		if err != nil {
			return "", err
		}
		configuration = backfilled
	}

	if strings.TrimSpace(configuration) != "" {
		fixed, changed := proxy.E14RemoveLegacyDashboardExposure(proxyType, configuration)
		if changed {
			values := u14ProxyJSON(server)
			if applied, _ := values["last_applied_settings"].(string); applied == "" {
				values["last_applied_settings"] = proxy.E14ConfigurationHash(configuration)
			}
			values["last_saved_proxy_configuration"] = fixed
			values["last_saved_settings"] = proxy.E14ConfigurationHash(fixed)
			if err := u14SaveProxyJSON(ctx, server, values); err != nil {
				return "", fmt.Errorf("save the fixed proxy configuration of server %d: %w", server.ID, err)
			}
			configuration = fixed
		}
	}

	if strings.TrimSpace(configuration) == "" {
		generated, err := u14GenerateProxyConfiguration(ctx, server, configuration, false)
		if err != nil {
			return "", fmt.Errorf("generate the proxy configuration of server %d: %w", server.ID, err)
		}
		configuration = generated
	}

	if strings.TrimSpace(configuration) == "" {
		return "", fmt.Errorf("could not get or generate the proxy configuration of server %d", server.ID)
	}

	return configuration, nil
}

// u14BackfillProxyConfiguration reads docker-compose.yml from the server and
// stores it, as the PHP action does for servers that predate the database copy.
func u14BackfillProxyConfiguration(ctx context.Context, server *models.Server) (string, error) {
	output, err := u14RunSSH(ctx, server, proxy.E14BackfillCommands(u14ProxyPath(ctx, server)), true)
	if err != nil {
		return "", fmt.Errorf("read the proxy configuration of server %d: %w", server.ID, err)
	}
	configuration, err := proxy.E14BackfillResult(strings.TrimSpace(output))
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(configuration) == "" {
		return "", nil
	}
	if _, err := proxy.PortsFromConfiguration(configuration); err != nil {
		return "", fmt.Errorf("read the proxy configuration of server %d: %w", server.ID, err)
	}
	values := u14ProxyJSON(server)
	values["last_saved_proxy_configuration"] = configuration
	if err := u14SaveProxyJSON(ctx, server, values); err != nil {
		return "", fmt.Errorf("store the backfilled proxy configuration of server %d: %w", server.ID, err)
	}

	return configuration, nil
}

// u14SaveProxyConfiguration is SaveProxyConfiguration::run(): store the
// configuration and write it to the server, with a backup when it changed.
func u14SaveProxyConfiguration(ctx context.Context, server *models.Server, configuration string, now time.Time) error {
	e14Server, err := u14E14Server(ctx, server)
	if err != nil {
		return err
	}
	commands, err := proxy.E14SaveConfigurationCommands(e14Server, configuration, now, u14ProxyStoredHash(server))
	if err != nil {
		return err
	}

	values := u14ProxyJSON(server)
	values["last_saved_settings"] = proxy.E14ConfigurationHash(configuration)
	values["last_saved_proxy_configuration"] = configuration
	if err := u14SaveProxyJSON(ctx, server, values); err != nil {
		return fmt.Errorf("store the proxy configuration of server %d: %w", server.ID, err)
	}
	if _, err := u14RunSSH(ctx, server, commands, false); err != nil {
		return fmt.Errorf("write the proxy configuration of server %d: %w", server.ID, err)
	}

	return nil
}

// u14StartProxy writes the stored configuration again and starts or restarts
// the proxy, as StartProxy::run() does.
func u14StartProxy(ctx context.Context, server *models.Server) error {
	configuration, err := u14CurrentProxyConfiguration(ctx, server)
	if err != nil {
		return err
	}
	e14Server, err := u14E14Server(ctx, server)
	if err != nil {
		return err
	}
	if _, err := proxy.PortsFromConfiguration(configuration); err != nil {
		return err
	}
	if err := u14SaveProxyConfiguration(ctx, server, configuration, time.Now()); err != nil {
		return err
	}

	values := u14ProxyJSON(server)
	values["status"] = "starting"
	if err := u14SaveProxyJSON(ctx, server, values); err != nil {
		return err
	}
	if _, err := u14RunSSH(ctx, server, proxy.E14StartCommands(e14Server), false); err != nil {
		values["status"] = "exited"
		_ = u14SaveProxyJSON(ctx, server, values)

		return fmt.Errorf("start the proxy of server %d: %w", server.ID, err)
	}

	values["status"] = "running"
	values["type"] = string(server.ProxyType())
	values["force_stop"] = false
	values["certificates_restart_required"] = false
	if saved, ok := values["last_saved_settings"].(string); ok {
		values["last_applied_settings"] = saved
	}

	return u14SaveProxyJSON(ctx, server, values)
}

// u14RestartProxy restarts a running proxy with the stored configuration.
func u14RestartProxy(ctx context.Context, server *models.Server) error {
	return u14StartProxy(ctx, server)
}

// u14ProxyPagesOptions are the instance values of the catch-all and dashboard
// proxy configuration.
func u14ProxyPagesOptions(ctx context.Context, server *models.Server) serveractions.ProxyPagesOptions {
	return serveractions.NewProxyPagesOptions(ctx, server, u14BaseConfigPath(), services.From(ctx).Billing.IsCloud())
}

// u14WriteDefaultRedirect is Server::setupDefaultRedirect(): the catch-all
// configuration of the server and the container that serves its error page.
// A server that cannot be reached keeps only its database settings.
func u14WriteDefaultRedirect(ctx context.Context, server *models.Server) error {
	if !server.IsFunctional() || !server.IsProxyShouldRun() {
		return nil
	}
	exec, err := u14ExecutorFor(ctx, server)
	if err != nil {
		return err
	}
	if err := serveractions.SetupDefaultRedirect(ctx, exec, server, u14ProxyPagesOptions(ctx, server)); err != nil {
		return fmt.Errorf("write the default redirect of server %d: %w", server.ID, err)
	}

	return nil
}

// U14ApplyProxyFiles writes the catch-all configuration and, when the certificate
// resolver changed, the dashboard routes, as the server proxy API does after it
// saves a redirect or a resolver.
func U14ApplyProxyFiles(ctx context.Context, server *models.Server, certificateResolverChanged bool) error {
	if err := u14WriteDefaultRedirect(ctx, server); err != nil {
		return err
	}
	if certificateResolverChanged {
		return u14SetupDynamicProxyConfiguration(ctx, server)
	}

	return nil
}

// u14SetupDynamicProxyConfiguration is Server::setupDynamicProxyConfiguration():
// the routes of the Coolify dashboard.
func u14SetupDynamicProxyConfiguration(ctx context.Context, server *models.Server) error {
	if !server.IsFunctional() || !server.IsProxyShouldRun() {
		return nil
	}
	exec, err := u14ExecutorFor(ctx, server)
	if err != nil {
		return err
	}
	if err := serveractions.SetupDynamicProxyConfiguration(ctx, exec, server, u14ProxyPagesOptions(ctx, server)); err != nil {
		return fmt.Errorf("write the dashboard routes of server %d: %w", server.ID, err)
	}

	return nil
}

// u14ReloadCaddy reloads the running Caddy configuration.
func u14ReloadCaddy(ctx context.Context, server *models.Server) error {
	exec, err := u14ExecutorFor(ctx, server)
	if err != nil {
		return err
	}
	if err := serveractions.ReloadCaddy(ctx, exec); err != nil {
		return fmt.Errorf("reload Caddy on server %d: %w", server.ID, err)
	}

	return nil
}

// U14ExecutorOverride replaces the SSH transport of the proxy, Sentinel and
// analytics screens. A test sets it to record the commands that PHP sends.
var U14ExecutorOverride func(ctx context.Context, server *models.Server) (serveractions.Executor, error)

// u14RunSSH runs one command batch on the server.
func u14RunSSH(ctx context.Context, server *models.Server, commands []string, noSudo bool) (string, error) {
	exec, err := u14ExecutorFor(ctx, server)
	if err != nil {
		return "", err
	}

	return exec.Execute(ctx, commands, serveractions.ExecOptions{NoSudo: noSudo})
}

// u14Executor adapts the SSH runner to the serveraction executor interface.
type u14Executor struct {
	runner *ssh.Runner
	target ssh.Target
}

func (e u14Executor) Execute(ctx context.Context, commands []string, options serveractions.ExecOptions) (string, error) {
	result, err := e.runner.Run(ctx, e.target, commands, ssh.RunOptions{
		Timeout:             options.Timeout,
		NoSudo:              options.NoSudo,
		DisableMultiplexing: options.DisableMultiplexing,
		MaxAttempts:         options.MaxAttempts,
	})

	return result.Stdout, err
}

// Upload stages a file on the server for Server::uploadProxyFile().
func (e u14Executor) Upload(ctx context.Context, remotePath, contents string) error {
	return e.runner.WriteFile(ctx, e.target, remotePath, contents)
}

// u14ExecutorFor builds the remote transport of a server.
func u14ExecutorFor(ctx context.Context, server *models.Server) (serveractions.Executor, error) {
	if U14ExecutorOverride != nil {
		return U14ExecutorOverride(ctx, server)
	}
	target, runner, err := u13SSHTarget(ctx, server)
	if err != nil {
		return nil, err
	}

	return u14Executor{runner: runner, target: target}, nil
}

// u14SentinelStatus is Server::sentinelStatus().
func u14SentinelStatus(server *models.Server) string {
	now := time.Now()
	interval := int32(0)
	if server.Settings != nil {
		interval = server.Settings.SentinelPushIntervalSeconds
	}
	firstTimeout := max(30, interval+30)

	if server.SentinelWaitingSince != nil {
		if server.SentinelWaitingSince.After(now.Add(-time.Duration(firstTimeout) * time.Second)) {
			return "waiting"
		}

		return "out_of_sync"
	}

	live := interval * 3
	if live < 120 {
		live = 120
	}
	if server.SentinelUpdatedAt.After(now.Add(-time.Duration(live) * time.Second)) {
		return "in_sync"
	}

	return "out_of_sync"
}

// u14SentinelPushProblem is Server::sentinelPushProblem().
func u14SentinelPushProblem(ctx context.Context, server *models.Server) string {
	problem, ok, err := cache.Get[string](ctx, "sentinel:push-problem:"+u14Itoa(server.ID))
	if err != nil || !ok {
		return ""
	}

	return problem
}

// u14SentinelFirstReportTimeout is
// Server::firstSentinelReportTimeoutSeconds().
func u14SentinelFirstReportTimeout(server *models.Server) int {
	interval := int32(0)
	if server.Settings != nil {
		interval = server.Settings.SentinelPushIntervalSeconds
	}

	return max(30, int(interval)+30)
}

// u14ValidProxyFilename applies ValidProxyConfigFilename and
// validateFilenameSafe().
func u14ValidProxyFilename(name string) string {
	if name == "" {
		return "The filename is required."
	}
	if len(name) > 255 {
		return "The filename must not exceed 255 characters."
	}
	if strings.ContainsAny(name, `/\`) {
		return "The filename cannot contain path separators."
	}
	if strings.HasPrefix(name, ".") {
		return "The filename cannot start with a dot (hidden files not allowed)."
	}
	if strings.Contains(name, "..") {
		return "The filename cannot contain a parent directory sequence."
	}
	if !u14ProxyFilenamePattern.MatchString(name) {
		return "The filename may only contain letters, numbers, dashes, underscores, and dots."
	}
	switch name {
	case "coolify.yaml", "coolify.yml", "Caddyfile":
		return "The filename uses a reserved filename."
	}

	return ""
}

// u14ManagedProxyFile reports the configuration files Coolify generates
// itself; they have no edit or delete action.
func u14ManagedProxyFile(name string) bool {
	switch name {
	case "coolify.yaml", "Caddyfile", "coolify.caddy", "default_redirect_503.yaml", "default_redirect_503.caddy":
		return true
	}

	return false
}

// u14Audit records a UI action of the server, with the context the PHP
// components add.
func u14Audit(r *web.Request, event string, server *models.Server, extra map[string]any) {
	attrs := map[string]any{
		"team_id":     server.TeamID,
		"server_uuid": server.UUID,
		"server_name": server.Name,
	}
	for key, value := range extra {
		attrs[key] = value
	}
	audit.LogRequest(r, event, attrs, "")
}

// u14FlashToast shows the one-time toast that the PHP Livewire components
// dispatch as an event.
func u14FlashToast(r *web.Request, kind, message string) {
	u13FlashToast(r, kind, message)
}

// u14Itoa renders an integer key.
func u14Itoa(value int64) string {
	return strconv.FormatInt(value, 10)
}

// u14StringOf dereferences an optional string column.
func u14StringOf(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

// u14ServerByPath loads the server of the route for a JSON endpoint.
func u14ServerByPath(r *web.Request) (*models.Server, *web.Response) {
	teamID, ok := u13TeamID(r)
	if !ok {
		return nil, web.JSON(map[string]any{"message": "Unauthenticated."}).WithStatus(401)
	}

	return u13RequireServer(r, teamID)
}
