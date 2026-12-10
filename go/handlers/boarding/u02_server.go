package boarding

import (
	"context"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/internal/serverchecks"
	"app/internal/serverops"
	"app/internal/ssh"
	"app/models"
	"app/policies"
)

var (
	u02HostnamePattern = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?)*\.?$`)
	u02UsernamePattern = regexp.MustCompile(`^[a-zA-Z0-9_.][a-zA-Z0-9._-]*$`)
)

// u02ServerHost accepts an IPv4 address, an IPv6 address with or without
// brackets, or an RFC 1123 hostname, as App\Rules\ValidServerIp does.
var u02ServerHost = rule.Func(func(_ context.Context, field validation.Field) error {
	value := strings.TrimSpace(field.String())
	if value == "" {
		return nil
	}
	if _, err := netip.ParseAddr(value); err == nil {
		return nil
	}
	if strings.HasPrefix(value, "[") && strings.HasSuffix(value, "]") {
		if address, err := netip.ParseAddr(value[1 : len(value)-1]); err == nil && address.Is6() {
			return nil
		}
	}
	if len(value) <= 253 && u02HostnamePattern.MatchString(value) {
		return nil
	}

	return field.Fail("The remote server host must be a valid IPv4 address, IPv6 address, or hostname.")
})

// u02ServerUser accepts the characters of an SSH user name.
var u02ServerUser = rule.Func(func(_ context.Context, field validation.Field) error {
	if u02UsernamePattern.MatchString(field.String()) {
		return nil
	}

	return field.Fail("The SSH User may only contain letters, numbers, dots, hyphens, and underscores.")
})

type u02ServerRequest struct {
	Name                       string  `json:"remoteServerName"`
	Host                       string  `json:"remoteServerHost"`
	Port                       int32   `json:"remoteServerPort"`
	User                       string  `json:"remoteServerUser"`
	Description                *string `json:"remoteServerDescription"`
	IsCloudflareTunnel         bool    `json:"isCloudflareTunnel"`
	SelectedExistingPrivateKey int64   `json:"selectedExistingPrivateKey"`
}

func (f *u02ServerRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Name, rule.Required),
		rule.Field(&f.Host, rule.Required, u02ServerHost),
		rule.Field(&f.Port, rule.Required, rule.Min(int32(1)), rule.Max(int32(65535))),
		rule.Field(&f.User, rule.Required, u02ServerUser),
		rule.Field(&f.SelectedExistingPrivateKey, rule.Required),
	)
}

// U02ServerStore creates the remote server of the configuration form.
func U02ServerStore(r *web.Request) *web.Response {
	teamID, refusal := u02CurrentTeam(r)
	if refusal != nil {
		return refusal
	}
	form, err := r.Validate[u02ServerRequest]()
	if err != nil {
		return web.Fail(err)
	}
	if err := u02AuthorizeCreate(r, policies.CreateServer(teamID)); err != nil {
		return u02Refusal(err)
	}

	host := models.NormalizeServerIP(form.Host)
	inUse, err := models.SSHEndpointInUse(r.Context(), &host, &form.Port, nil)
	if err != nil {
		return web.Fail(fmt.Errorf("check whether %s:%d is in use: %w", host, form.Port, err))
	}
	if inUse {
		u02FlashError(r, "A server with this IP/Domain and SSH port already exists.")

		return u02Redirect(u02State{Step: u02CreateServer, ServerType: "remote", Key: form.SelectedExistingPrivateKey})
	}

	key, err := u02TeamPrivateKey(r, teamID, form.SelectedExistingPrivateKey)
	if err != nil {
		return web.Fail(err)
	}
	if key == nil {
		u02FlashError(r, "Please select a private key.")

		return u02Redirect(u02State{Step: u02PrivateKey, ServerType: "remote"})
	}
	if err := u02AuthorizePrivateKey(r, key); err != nil {
		return u02Refusal(err)
	}
	if refusal := u02EnsureServerCapacity(r, teamID); refusal != nil {
		return refusal
	}

	server := models.Server{
		Name:         form.Name,
		IP:           host,
		Port:         form.Port,
		User:         form.User,
		TeamID:       teamID,
		PrivateKeyID: key.ID,
		Description:  form.Description,
	}
	err = db.Transaction(r.Context(), func(ctx context.Context) error {
		if err := model.Create(ctx, &server); err != nil {
			return err
		}
		role := models.ServerRoleBoth
		settings := models.ServerSetting{
			ServerID:           server.ID,
			ServerRole:         &role,
			IsCloudflareTunnel: form.IsCloudflareTunnel,
		}
		if err := model.Create(ctx, &settings); err != nil {
			return err
		}

		return u02CreateServerDefaults(ctx, &server)
	})
	if err != nil {
		return web.Fail(fmt.Errorf("create server of team %d: %w", teamID, err))
	}

	return u02Redirect(u02State{Step: u02ValidateServer, ServerType: "remote", Server: server.ID})
}

// u02EnsureServerCapacity enforces the plan server limit of Coolify Cloud. A
// self-hosted instance has no limit.
func u02EnsureServerCapacity(r *web.Request, teamID int64) *web.Response {
	if !u02IsCloud() {
		return nil
	}

	team, err := model.Find[models.Team](r.Context(), teamID)
	if err != nil {
		return web.Fail(err)
	}
	count, err := db.Table("servers").WhereEq("team_id", teamID).WhereNull("deleted_at").Count(r.Context())
	if err != nil {
		return web.Fail(fmt.Errorf("count the servers of team %d: %w", teamID, err))
	}
	if count >= serverchecks.TeamServerLimit(false, teamID, team.CustomServerLimit) {
		u02FlashError(r, "You have reached the server limit for your subscription.")

		return u02Redirect(u02State{Step: u02CreateServer, ServerType: "remote"})
	}

	return nil
}

// u02CreateServerDefaults writes the destination and the variables that the
// PHP server model creates with every server.
func u02CreateServerDefaults(ctx context.Context, server *models.Server) error {
	docker := models.StandaloneDocker{Name: "coolify", Network: "coolify", ServerID: server.ID}
	if err := model.Create(ctx, &docker); err != nil {
		return fmt.Errorf("create the destination of server %d: %w", server.ID, err)
	}

	for _, variable := range []struct{ key, value string }{
		{"COOLIFY_SERVER_UUID", server.UUID},
		{"COOLIFY_SERVER_NAME", server.Name},
	} {
		serverID := server.ID
		entry := models.SharedEnvironmentVariable{
			Key:       variable.key,
			Value:     crypt.Encrypted[string]{Value: variable.value},
			Type:      "server",
			ServerID:  &serverID,
			TeamID:    server.TeamID,
			IsLiteral: true,
		}
		if err := model.Create(ctx, &entry); err != nil {
			return fmt.Errorf("create variable %s of server %d: %w", variable.key, server.ID, err)
		}
	}

	return nil
}

type u02ValidateRequest struct {
	Server           int64  `json:"server"`
	RemoteServerPort int32  `json:"remoteServerPort"`
	RemoteServerUser string `json:"remoteServerUser"`
}

func (f *u02ValidateRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.RemoteServerPort, rule.Required, rule.Min(int32(1)), rule.Max(int32(65535))),
		rule.Field(&f.RemoteServerUser, rule.Required, u02ServerUser),
	)
}

// U02ServerValidate saves the connection details of the "Check again" form
// and validates the server.
func U02ServerValidate(r *web.Request) *web.Response {
	teamID, refusal := u02CurrentTeam(r)
	if refusal != nil {
		return refusal
	}
	form, err := r.Validate[u02ValidateRequest]()
	if err != nil {
		return web.Fail(err)
	}

	server, err := u02TeamServer(r, teamID, form.Server)
	if err != nil {
		return web.Fail(err)
	}
	if server == nil {
		return web.Redirect("/onboarding")
	}
	if err := u02AuthorizeServer(r, server); err != nil {
		return u02Refusal(err)
	}
	if err := models.F14Update(r, server, db.Values{
		"port":     form.RemoteServerPort,
		"user":     form.RemoteServerUser,
		"timezone": "UTC",
	}); err != nil {
		return web.Fail(fmt.Errorf("save the connection of server %d: %w", server.ID, err))
	}

	return u02Validate(r, server)
}

// u02Validate checks the connection, installs the prerequisites that are
// missing, and reads the Docker version, as validateServer() does. The
// ActivityMonitor panel of PHP is left out: the install runs in this request
// instead of a queued job.
func u02Validate(r *web.Request, server *models.Server) *web.Response {
	state := u02State{Step: u02ValidateServer, Server: server.ID, ServerType: u02ServerTypeFor(r, server)}

	exec, err := u02Executor(server)
	if err != nil {
		return web.Fail(err)
	}
	if err := serverops.ValidateConnection(r.Context(), exec); err != nil {
		u02MarkSetting(r, server, "is_reachable", false)
		u02FlashError(r, serverops.PlainMessage(serverops.ReachabilityMessage(err, serverops.ValidationLinkClass)))
		state.Step = u02SelectServerType
		state.Reachable, state.HasReachable = false, true

		return u02Redirect(state)
	}
	u02MarkSetting(r, server, "is_reachable", true)

	prerequisites, err := serverops.ValidatePrerequisites(r.Context(), exec)
	if err != nil {
		return web.Fail(fmt.Errorf("check the prerequisites of server %d: %w", server.ID, err))
	}
	for attempt := 0; !prerequisites.Success && attempt < serverops.MaximumAttempts; attempt++ {
		if err := serverops.InstallPrerequisites(r.Context(), exec); err != nil {
			u02MarkSetting(r, server, "is_usable", false)
			u02FlashError(r, serverops.PlainMessage(err.Error()))

			return u02Redirect(state)
		}
		prerequisites, err = serverops.ValidatePrerequisites(r.Context(), exec)
		if err != nil {
			return web.Fail(fmt.Errorf("recheck the prerequisites of server %d: %w", server.ID, err))
		}
	}
	if !prerequisites.Success {
		u02MarkSetting(r, server, "is_usable", false)
		u02FlashError(r, serverops.PrerequisitesInstallFailedMessage(prerequisites.Missing, serverops.MaximumAttempts))

		return u02Redirect(state)
	}

	usable, version, _, err := serverops.ValidateDockerEngineVersion(r.Context(), exec)
	if err != nil {
		u02MarkSetting(r, server, "is_usable", false)
		u02FlashError(r, serverops.PlainMessage(serverops.UnexpectedMessage(err)))

		return u02Redirect(state)
	}
	if !usable {
		u02MarkSetting(r, server, "is_usable", false)
		u02FlashError(r, serverops.PlainMessage(serverops.DockerEngineVersionError(version, server.User, serverops.ValidationLinkClass)))

		return u02Redirect(state)
	}
	u02MarkSetting(r, server, "is_usable", true)
	if err := u02SelectProxy(r, server); err != nil {
		return web.Fail(err)
	}

	return u02Redirect(u02State{Step: u02CreateProject, Server: server.ID, ServerType: state.ServerType})
}

// u02ServerTypeFor is the server type the wizard shows for a server row.
func u02ServerTypeFor(r *web.Request, server *models.Server) string {
	if server.ID == models.LocalhostServerID {
		return "localhost"
	}

	return "remote"
}

// u02MarkSetting writes one flag of the settings row, also when the row is the
// settings of the localhost server at id 0.
func u02MarkSetting(r *web.Request, server *models.Server, column string, value bool) {
	if server.Settings == nil {
		return
	}
	if server.Settings.IsReachable == value && column == "is_reachable" {
		return
	}
	if server.Settings.IsUsable == value && column == "is_usable" {
		return
	}
	err := models.F14Update(r, server.Settings, db.Values{column: value})
	if err != nil {
		u02FlashError(r, "The server settings could not be saved: "+err.Error())
	}
}

// u02SelectProxy writes the Traefik proxy state that selectProxy() stores
// before the project step.
func u02SelectProxy(r *web.Request, server *models.Server) error {
	proxy := &db.JSON[map[string]any]{V: map[string]any{
		"type":                  string(models.ProxyTraefik),
		"status":                "exited",
		"last_saved_settings":   nil,
		"last_applied_settings": nil,
		"redirect_enabled":      true,
	}}
	if server.Proxy != nil && server.Proxy.V != nil && server.Proxy.V["redirect_enabled"] != nil {
		proxy.V["redirect_enabled"] = server.Proxy.V["redirect_enabled"]
	}

	return models.F14Update(r, server, db.Values{"proxy": proxy})
}

// u02Executor builds the SSH transport of a server.
func u02Executor(server *models.Server) (serverops.Executor, error) {
	keyPath, err := u02EnsureKeyFile(server)
	if err != nil {
		return nil, err
	}

	return u02SSHExecutor{runner: ssh.NewRunner(ssh.DefaultOptions()), target: u02SSHTarget(server, keyPath)}, nil
}

// u02EnsureKeyFile writes the key of the server to the key directory when it
// is not there yet, as refresh_server_connection() does.
func u02EnsureKeyFile(server *models.Server) (string, error) {
	path := filepath.Join(ssh.DefaultKeysDir, strconv.FormatInt(server.PrivateKeyID, 10))
	if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
		return path, nil
	}
	if server.PrivateKey == nil || server.PrivateKey.PrivateKey == nil || server.PrivateKey.PrivateKey.Value == "" {
		return "", fmt.Errorf("server %d has no private key", server.ID)
	}
	if err := os.MkdirAll(ssh.DefaultKeysDir, 0o700); err != nil {
		return "", fmt.Errorf("create the key directory: %w", err)
	}
	if err := os.WriteFile(path, []byte(server.PrivateKey.PrivateKey.Value), 0o600); err != nil {
		return "", fmt.Errorf("write the key of server %d: %w", server.ID, err)
	}

	return path, nil
}

// u02SSHExecutor is the serverops.Executor of a real server.
type u02SSHExecutor struct {
	runner *ssh.Runner
	target ssh.Target
}

func (e u02SSHExecutor) Execute(ctx context.Context, commands []string, options serverops.ExecOptions) (string, error) {
	result, err := e.runner.Run(ctx, e.target, commands, ssh.RunOptions{
		NoSudo:              options.NoSudo,
		DisableMultiplexing: options.DisableMultiplexing,
		MaxAttempts:         options.MaxAttempts,
	})

	return result.Stdout, err
}

// u02SSHTarget maps a server row to the connection the SSH runner needs.
func u02SSHTarget(server *models.Server, keyPath string) ssh.Target {
	target := ssh.Target{
		UUID:    server.UUID,
		Host:    server.IP,
		Port:    int(server.Port),
		User:    server.User,
		KeyPath: keyPath,
	}
	if server.Settings != nil {
		if server.Settings.SSHHostKey != nil {
			target.HostKey = *server.Settings.SSHHostKey
		}
		target.CloudflareTunnel = server.Settings.IsCloudflareTunnel
		target.HostKeyCheckDisabled = server.Settings.IsSSHHostKeyCheckDisabled
		target.HostKeyCheckEnforced = server.Settings.IsSSHHostKeyCheckEnforced
		target.ForceDisabled = server.Settings.ForceDisabled
	}

	return target
}
