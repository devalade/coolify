package jobs

// J-07: the jobs of traefik:check-version. The parent clears the versions that
// a previous check recorded and queues one check per reachable Traefik server;
// the server job reads the running version, decides with E-14's rules, and
// notifies the team when an upgrade appeared.

import (
	"context"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"

	laravelconfig "go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/events"
	"app/internal/proxy"
	"app/internal/ssh"
	"app/internal/versions"
	"app/models"
	"app/notifications"
)

var j07TraefikLabelVersion = regexp.MustCompile(`(\d+\.\d+\.\d+)`)

func init() {
	All = append(All,
		J07CheckTraefikVersion{},
		J07CheckTraefikVersionForServer{},
	)
}

// J07CheckTraefikVersion is CheckTraefikVersionJob.
type J07CheckTraefikVersion struct {
	// Versions overrides the local versions copy. Nil reads it, as the PHP job
	// reads the cached versions data.
	Versions map[string]string `json:"-"`
}

func (J07CheckTraefikVersion) JobOptions() queue.Options {
	return queue.Options{Queue: "go-default", Tries: 3, Timeout: 5 * time.Minute}
}

func (j J07CheckTraefikVersion) Handle(ctx context.Context) error {
	if _, err := db.Table("servers").
		WhereRaw(`("proxy" is null or "proxy"->>'type' <> ?)`, string(models.ProxyTraefik)).
		WhereRaw(`("detected_traefik_version" is not null or "traefik_outdated_info" is not null)`).
		Update(ctx, db.Values{
			"detected_traefik_version": nil,
			"traefik_outdated_info":    nil,
		}); err != nil {
		return fmt.Errorf("clear the stale Traefik versions: %w", err)
	}

	traefikVersions := j.Versions
	if traefikVersions == nil {
		snapshot, err := j07TraefikSnapshot(ctx)
		if err != nil {
			slog.WarnContext(ctx, "could not read the Traefik versions", "error", err)

			return nil
		}
		traefikVersions = versions.TraefikVersions(snapshot)
	}
	if len(traefikVersions) == 0 {
		return nil
	}

	servers, err := model.Query[models.Server]().
		WhereNotNull("proxy").
		WhereRaw(`"proxy"->>'type' = ?`, string(models.ProxyTraefik)).
		Get(ctx)
	if err != nil {
		return fmt.Errorf("list the Traefik servers: %w", err)
	}
	if len(servers) == 0 {
		return nil
	}
	if err := model.LoadManyMissing(ctx, servers, "settings"); err != nil {
		return fmt.Errorf("load the server settings: %w", err)
	}

	for index := range servers {
		server := &servers[index]
		if server.Settings == nil || !server.Settings.IsReachable || !server.Settings.IsUsable {
			continue
		}
		if _, err := queue.Dispatch(ctx, J07CheckTraefikVersionForServer{
			ServerID:        server.ID,
			TraefikVersions: traefikVersions,
		}); err != nil {
			return fmt.Errorf("queue the Traefik check of server %d: %w", server.ID, err)
		}
	}

	return nil
}

// j07TraefikSnapshot reads the Traefik branches of the local versions copy.
func j07TraefikSnapshot(ctx context.Context) (versions.Snapshot, error) {
	settings, err := models.InstanceSettingsFor(ctx)
	if err != nil {
		return versions.Snapshot{}, fmt.Errorf("load the instance settings: %w", err)
	}

	upstream, err := versions.ReadUpstream(j04UpstreamPath(ctx))
	if err != nil {
		return versions.Snapshot{}, err
	}

	return j04VersionsConfig(ctx).Load(j04VersionsPath(ctx), j04SettingsOf(settings), upstream)
}

// J07CheckTraefikVersionForServer is CheckTraefikVersionForServerJob.
type J07CheckTraefikVersionForServer struct {
	ServerID        int64             `json:"server_id"`
	TraefikVersions map[string]string `json:"traefik_versions"`
	// Runner is the SSH transport. Nil gets the default runner.
	Runner *ssh.Runner `json:"-"`
	// Now stamps the check. Nil uses time.Now.
	Now func() time.Time `json:"-"`
}

func (J07CheckTraefikVersionForServer) JobOptions() queue.Options {
	return queue.Options{Queue: "go-default", Tries: 3, Timeout: 60 * time.Second}
}

func (j J07CheckTraefikVersionForServer) Handle(ctx context.Context) error {
	server, err := model.Find[models.Server](ctx, j.ServerID)
	if err != nil {
		if db.IsNotFound(err) {
			return nil
		}

		return fmt.Errorf("load server %d: %w", j.ServerID, err)
	}
	if err := model.LoadMissing(ctx, &server, "settings", "private_key"); err != nil {
		return fmt.Errorf("load server %d: %w", server.ID, err)
	}

	var previous map[string]any
	if server.TraefikOutdatedInfo != nil {
		previous = server.TraefikOutdatedInfo.V
	}

	if _, err := db.Table("servers").WhereEq("id", server.ID).Update(ctx, db.Values{
		"detected_traefik_version": nil,
		"traefik_outdated_info":    nil,
	}); err != nil {
		return fmt.Errorf("clear the Traefik state of server %d: %w", server.ID, err)
	}

	if server.ProxyType() != models.ProxyTraefik || !j07ProxyRunning(&server) {
		return nil
	}

	runner := j.Runner
	if runner == nil {
		runner = ssh.NewRunner(ssh.DefaultOptions())
	}
	target, err := j07TraefikTarget(&server)
	if err != nil {
		return err
	}

	currentVersion := j07TraefikCurrentVersion(ctx, runner, target, &server)
	if currentVersion != "" {
		if _, err := db.Table("servers").WhereEq("id", server.ID).Update(ctx, db.Values{
			"detected_traefik_version": currentVersion,
		}); err != nil {
			return fmt.Errorf("store the Traefik version of server %d: %w", server.ID, err)
		}
		server.DetectedTraefikVersion = &currentVersion
	}

	if currentVersion == "" {
		j07DispatchProxyStatus(ctx, &server)

		return nil
	}

	imageTag := strings.TrimSpace(j07TraefikRemote(ctx, runner, target, &server,
		`docker inspect coolify-proxy --format '{{.Config.Image}}' 2>/dev/null`, 30*time.Second))
	if imageTag == "" || strings.Contains(strings.ToLower(imageTag), ":latest") {
		j07DispatchProxyStatus(ctx, &server)

		return nil
	}

	now := time.Now
	if j.Now != nil {
		now = j.Now
	}

	decision := proxy.E14TraefikVersion(currentVersion, imageTag, j.TraefikVersions, previous, now())

	if err := j07StoreTraefikDecision(ctx, &server, decision); err != nil {
		return err
	}
	if decision.Notified {
		j07NotifyOutdatedTraefik(ctx, &server)
	}
	j07DispatchProxyStatus(ctx, &server)

	return nil
}

// j07StoreTraefikDecision saves the detected version and the outdated info.
func j07StoreTraefikDecision(ctx context.Context, server *models.Server, decision proxy.E14VersionDecision) error {
	values := db.Values{
		"detected_traefik_version": decision.Detected,
		"traefik_outdated_info":    nil,
	}
	if decision.Outdated != nil {
		values["traefik_outdated_info"] = &db.JSON[map[string]any]{V: decision.Outdated}
		server.TraefikOutdatedInfo = &db.JSON[map[string]any]{V: decision.Outdated}
	} else {
		server.TraefikOutdatedInfo = nil
	}
	server.DetectedTraefikVersion = decision.Detected

	if _, err := db.Table("servers").WhereEq("id", server.ID).Update(ctx, values); err != nil {
		return fmt.Errorf("store the Traefik check of server %d: %w", server.ID, err)
	}

	return nil
}

// j07NotifyOutdatedTraefik tells the team of the server once per upgrade.
func j07NotifyOutdatedTraefik(ctx context.Context, server *models.Server) {
	team, err := model.Find[models.Team](ctx, server.TeamID)
	if err != nil {
		slog.WarnContext(ctx, "could not load the team of an outdated Traefik proxy", "server_id", server.ID, "error", err)

		return
	}

	notification := notifications.NewTraefikVersionOutdated([]models.Server{*server}, laravelconfig.From(ctx).App.URL)
	if err := notifications.Send(ctx, &team, notification); err != nil {
		slog.WarnContext(ctx, "could not notify the team of an outdated Traefik proxy", "server_id", server.ID, "error", err)
	}
}

// j07DispatchProxyStatus tells the team pages to refresh the proxy status.
func j07DispatchProxyStatus(ctx context.Context, server *models.Server) {
	teamID := server.TeamID
	if err := event.Dispatch(ctx, events.ProxyStatusChangedUI{TeamID: &teamID}); err != nil {
		slog.WarnContext(ctx, "could not dispatch the proxy status event", "server_id", server.ID, "error", err)
	}
}

// j07ProxyRunning reports ProxyStatus::RUNNING of the proxy row.
func j07ProxyRunning(server *models.Server) bool {
	if server.Proxy == nil {
		return false
	}
	status, _ := server.Proxy.V["status"].(string)

	return status == "running"
}

// j07TraefikTarget builds the SSH target of the server with its key on disk.
func j07TraefikTarget(server *models.Server) (ssh.Target, error) {
	keyPath, err := e15EnsureKeyFile(server)
	if err != nil {
		return ssh.Target{}, fmt.Errorf("prepare the key of server %d: %w", server.ID, err)
	}

	return e15SSHTarget(server, keyPath), nil
}

// j07TraefikCurrentVersion reads the exact version of the running container,
// then the OCI label, then the image tag, as the PHP helper does.
func j07TraefikCurrentVersion(ctx context.Context, runner *ssh.Runner, target ssh.Target, server *models.Server) string {
	if version := strings.TrimSpace(j07TraefikRemote(ctx, runner, target, server,
		`docker exec coolify-proxy traefik version 2>/dev/null | grep -oP 'Version:\s+\K\d+\.\d+\.\d+'`, 30*time.Second)); version != "" {
		return version
	}

	label := strings.TrimSpace(j07TraefikRemote(ctx, runner, target, server,
		`docker inspect coolify-proxy --format '{{index .Config.Labels "org.opencontainers.image.version"}}' 2>/dev/null`, 30*time.Second))
	if matches := j07TraefikLabelVersion.FindStringSubmatch(label); matches != nil {
		return matches[1]
	}

	image := j07TraefikRemote(ctx, runner, target, server,
		"docker inspect coolify-proxy --format '{{.Config.Image}}' 2>/dev/null", 30*time.Second)
	if version := proxy.TraefikVersionFromImage(image); version != nil {
		return *version
	}

	return ""
}

// j07TraefikRemote runs one docker command on the server. A failed command is
// an empty answer, as the PHP helper's try/catch leaves it.
func j07TraefikRemote(ctx context.Context, runner *ssh.Runner, target ssh.Target, server *models.Server, command string, timeout time.Duration) string {
	if server.IsNonRoot() {
		command = "sudo " + command
	}

	result, err := runner.RunCommand(ctx, target, command, "", ssh.RunOptions{Timeout: timeout})
	if err != nil {
		return ""
	}

	return result.Stdout
}
