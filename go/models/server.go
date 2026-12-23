package models

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/str"
)

// LocalhostServerID is the primary key of the server that runs Coolify. Like
// the root team, it is a sentinel row seeded at id 0.
const LocalhostServerID int64 = 0

// PlaceholderIP is the address of a server that a cloud provider has not
// given a real address yet. Scheduled jobs skip such servers.
const PlaceholderIP = "1.2.3.4"

// PlaceholderIPs are the addresses a server has before it is reachable.
var PlaceholderIPs = []string{PlaceholderIP, "0.0.0.0", "::"}

// DevTestingHostIP is the address of the testing-host server of the local
// development stack.
const DevTestingHostIP = "coolify-testing-host"

// ProxyType is the proxy that fronts the resources of a server.
type ProxyType string

const (
	ProxyNone    ProxyType = "NONE"
	ProxyTraefik ProxyType = "TRAEFIK"
	ProxyNginx   ProxyType = "NGINX"
	ProxyCaddy   ProxyType = "CADDY"
)

// Server is a host that Coolify manages over SSH. Its settings row holds the
// reachability and proxy flags that most checks read.
type Server struct {
	ID                            int64                    `json:"id"`
	UUID                          string                   `json:"uuid"`
	Name                          string                   `json:"name"`
	Description                   *string                  `json:"description"`
	IP                            string                   `json:"ip"`
	Port                          int32                    `json:"port" db:",default"`
	User                          string                   `json:"user" db:",default"`
	TeamID                        int64                    `json:"team_id"`
	PrivateKeyID                  int64                    `json:"private_key_id"`
	Proxy                         *db.JSON[map[string]any] `json:"proxy"`
	CreatedAt                     *time.Time               `json:"created_at"`
	UpdatedAt                     *time.Time               `json:"updated_at"`
	UnreachableCount              int32                    `json:"unreachable_count" db:",default"`
	HighDiskUsageNotificationSent bool                     `json:"high_disk_usage_notification_sent" db:",default"`
	LogDrainNotificationSent      bool                     `json:"log_drain_notification_sent" db:",default"`
	SwarmCluster                  *int32                   `json:"swarm_cluster"`
	ValidationLogs                *string                  `json:"validation_logs"`
	SentinelUpdatedAt             time.Time                `json:"sentinel_updated_at" db:",default"`
	DeletedAt                     *time.Time               `json:"deleted_at"`
	IPPrevious                    *string                  `json:"ip_previous" db:"ip_previous"`
	HetznerServerID               *int64                   `json:"hetzner_server_id"`
	CloudProviderTokenID          *int64                   `json:"cloud_provider_token_id"`
	HetznerServerStatus           *string                  `json:"hetzner_server_status"`
	IsValidating                  bool                     `json:"is_validating" db:",default"`
	DetectedTraefikVersion        *string                  `json:"detected_traefik_version"`
	TraefikOutdatedInfo           *db.JSON[map[string]any] `json:"traefik_outdated_info"`
	ServerMetadata                *db.JSON[map[string]any] `json:"server_metadata"`
	VultrInstanceID               *string                  `json:"vultr_instance_id"`
	VultrInstanceStatus           *string                  `json:"vultr_instance_status"`
	DigitaloceanDropletID         *int64                   `json:"digitalocean_droplet_id"`
	DigitaloceanDropletStatus     *string                  `json:"digitalocean_droplet_status"`
	HostingerVirtualMachineID     *int64                   `json:"hostinger_virtual_machine_id"`
	HostingerVirtualMachineStatus *string                  `json:"hostinger_virtual_machine_status"`
	SentinelWaitingSince          *time.Time               `json:"sentinel_waiting_since"`
	ProxyErrorPage                *string                  `json:"-"`
	CanvasPosition                *db.JSON[map[string]any] `json:"canvas_position"`

	Settings          *ServerSetting     `json:"settings,omitzero" model:"has_one"`
	HostScan          *ServerHostScan    `json:"host_scan,omitzero" model:"has_one"`
	StandaloneDockers []StandaloneDocker `json:"standalone_dockers,omitzero" model:"has_many"`
	SwarmDockers      []SwarmDocker      `json:"swarm_dockers,omitzero" model:"has_many"`
	PrivateKey        *PrivateKey        `json:"private_key,omitzero" model:"belongs_to"`
	Team              *Team              `json:"team,omitzero" model:"belongs_to"`
	SSLCertificates   []SslCertificate   `json:"ssl_certificates,omitzero" model:"has_many"`
}

var (
	invalidServerIPCharacters       = regexp.MustCompile(`[^0-9a-zA-Z.:%-]`)
	invalidServerUsernameCharacters = regexp.MustCompile(`[^A-Za-z0-9.\-_]`)
	nonDigits                       = regexp.MustCompile(`[^0-9]`)
)

// Creating gives the row the UUID that BaseModel assigns and stores the IP and
// user in the form the SSH connection expects.
func (s *Server) Creating(_ context.Context) error {
	s.UUID = ensurePublicID(s.UUID)
	s.IP = NormalizeServerIP(s.IP)
	s.User = normalizeServerUser(s.User)

	return nil
}

// Updating cleans the values a caller submits, and keeps the previous IP when
// the address changes, so a failed connection can report where it was.
func (s *Server) Updating(_ context.Context, values db.Values) error {
	if user, ok := values["user"].(string); ok {
		values["user"] = normalizeServerUser(user)
	}
	if ip, ok := values["ip"].(string); ok {
		normalized := NormalizeServerIP(ip)
		values["ip"] = normalized
		if s.IP != "" && s.IP != normalized {
			values["ip_previous"] = s.IP
		}
	}
	if port, ok := values["port"]; ok {
		values["port"] = cleanServerPort(port)
	}

	return nil
}

// NormalizeServerIP keeps only the characters of an address, and writes IPv6
// in its short lower-case form (2A01:04F8::0001 -> 2a01:4f8::1).
func NormalizeServerIP(value string) string {
	cleaned := invalidServerIPCharacters.ReplaceAllString(value, "")
	if address, err := netip.ParseAddr(cleaned); err == nil && address.Is6() {
		return address.String()
	}

	return cleaned
}

// Trashed reports whether the server is soft-deleted. Laravel Go has no
// automatic soft-delete filter, so a query that lists servers applies
// ServersNotDeleted.
func (s *Server) Trashed() bool {
	return s.DeletedAt != nil
}

// Type is the resource type that a server reports in logs and audits.
func (s *Server) Type() string {
	return "server"
}

// IsCoolifyHost reports whether the server runs Coolify itself.
func (s *Server) IsCoolifyHost() bool {
	return s.ID == LocalhostServerID
}

// IsLocalhost reports whether resources of the server run on the Coolify
// host.
func (s *Server) IsLocalhost() bool {
	return s.IsCoolifyHost() || s.IP == "host.docker.internal"
}

// SharesDevHostDocker reports whether this is the testing-host of the local
// development stack, whose /data/coolify is a Docker volume on the host.
func (s *Server) SharesDevHostDocker() bool {
	return s.IP == DevTestingHostIP
}

// ProxyType returns the proxy that fronts the server, or "" when it has none.
func (s *Server) ProxyType() ProxyType {
	if s.Proxy == nil {
		return ""
	}
	proxyType, _ := s.Proxy.V["type"].(string)

	return ProxyType(proxyType)
}

// ProxyRedirectEnabled reports whether requests no resource handles go to the
// redirect URL, which is on unless the column says otherwise.
func (s *Server) ProxyRedirectEnabled() bool {
	if s.Proxy == nil {
		return true
	}
	enabled, ok := s.Proxy.V["redirect_enabled"].(bool)

	return !ok || enabled
}

// IsSwarm reports whether the server is a Swarm manager or worker.
func (s *Server) IsSwarm() bool {
	return s.IsSwarmManager() || s.IsSwarmWorker()
}

// IsSwarmManager reports whether the server manages a Swarm cluster.
func (s *Server) IsSwarmManager() bool {
	return s.Settings != nil && s.Settings.IsSwarmManager
}

// IsSwarmWorker reports whether the server is a worker of a Swarm cluster.
func (s *Server) IsSwarmWorker() bool {
	return s.Settings != nil && s.Settings.IsSwarmWorker
}

// IsBuildServer reports whether the server only builds, so it hosts no
// resources.
func (s *Server) IsBuildServer() bool {
	return s.Settings != nil && s.Settings.EffectiveServerRole() == ServerRoleBuild
}

// CanBuildApplications reports whether the effective role of the server
// builds.
func (s *Server) CanBuildApplications() bool {
	return s.Settings != nil && s.Settings.EffectiveServerRole().CanBuild()
}

// CanHostResources reports whether the effective role of the server deploys.
func (s *Server) CanHostResources() bool {
	return s.Settings != nil && s.Settings.EffectiveServerRole().CanDeploy()
}

// IsForceDisabled reports whether Coolify stopped scheduling the server.
func (s *Server) IsForceDisabled() bool {
	return s.Settings != nil && s.Settings.ForceDisabled
}

// CanBeReEnabled reports whether a force-disabled server may be enabled again.
// Cloud keeps the flag to enforce the plan server limit, so only a self-hosted
// instance re-enables a server whose connection works.
func (s *Server) CanBeReEnabled(selfHosted bool) bool {
	return s.IsForceDisabled() && selfHosted && !s.IsTransferredAway()
}

// IsTransferredAway reports whether another Coolify instance manages the
// server, so this row is only an archive.
func (s *Server) IsTransferredAway() bool {
	if s.ServerMetadata == nil {
		return false
	}
	transfer, ok := s.ServerMetadata.V["transfer"].(map[string]any)
	if !ok {
		return false
	}
	status, _ := transfer["status"].(string)

	return status == "transferred"
}

// AssertNotTransferredAway returns an error before an action changes the host,
// its cloud server, or its DNS records of an archived server.
func (s *Server) AssertNotTransferredAway() error {
	if s.IsTransferredAway() {
		return ErrServerTransferredAway
	}

	return nil
}

// CanBeValidated reports whether this instance may run SSH checks against the
// server.
func (s *Server) CanBeValidated() bool {
	return !s.IsTransferredAway()
}

// HasPlaceholderIP reports whether the server has no real address yet.
func (s *Server) HasPlaceholderIP() bool {
	return IsPlaceholderIP(&s.IP)
}

// IsPlaceholderIP reports whether ip is empty or one that a cloud provider
// leaves before it reports an address.
func IsPlaceholderIP(ip *string) bool {
	if ip == nil || strings.TrimSpace(*ip) == "" {
		return true
	}
	for _, placeholder := range PlaceholderIPs {
		if *ip == placeholder {
			return true
		}
	}

	return false
}

// SkipServer reports whether scheduled jobs must skip the server.
func (s *Server) SkipServer() bool {
	return s.HasPlaceholderIP() || s.IsForceDisabled()
}

// IsFunctional reports whether the server can host a running resource.
func (s *Server) IsFunctional() bool {
	return s.Settings != nil && s.Settings.IsReachable && s.Settings.IsUsable &&
		!s.Settings.ForceDisabled && !s.HasPlaceholderIP()
}

// IsTerminalEnabled reports whether the web terminal may open a shell on the
// server.
func (s *Server) IsTerminalEnabled() bool {
	return s.Settings != nil && s.Settings.IsTerminalEnabled
}

// IsSentinelEnabled reports whether Sentinel should run on the server.
func (s *Server) IsSentinelEnabled() bool {
	return !s.IsBuildServer() && !s.IsSwarm() && !s.IsForceDisabled() && !s.IsTransferredAway()
}

// IsMetricsEnabled reports whether Sentinel collects metrics on the server.
func (s *Server) IsMetricsEnabled() bool {
	return s.Settings != nil && s.Settings.IsMetricsEnabled
}

// IsTrafficAnalyticsEnabled reports whether the server records traffic
// analytics.
func (s *Server) IsTrafficAnalyticsEnabled() bool {
	return s.Settings != nil && s.Settings.IsTrafficAnalyticsEnabled
}

// HasTrafficAnalyticsProxy reports whether the server runs a proxy whose
// access log traffic analytics can read.
func (s *Server) HasTrafficAnalyticsProxy() bool {
	return s.ProxyType() == ProxyTraefik || s.ProxyType() == ProxyCaddy
}

// TrafficAnalyticsUnsupportedReason explains why traffic analytics cannot be
// enabled on the server, or returns "" when it can.
func (s *Server) TrafficAnalyticsUnsupportedReason() string {
	if s.IsSwarm() || s.IsBuildServer() {
		return "Traffic analytics is not supported on Swarm/Build servers."
	}
	if !s.HasTrafficAnalyticsProxy() {
		return "Traffic analytics needs the Traefik or Caddy proxy."
	}

	return ""
}

// SupportsTrafficAnalytics reports whether traffic analytics can be enabled.
func (s *Server) SupportsTrafficAnalytics() bool {
	return s.TrafficAnalyticsUnsupportedReason() == ""
}

// IsLogDrainEnabled reports whether the server sends container logs to a log
// drain.
func (s *Server) IsLogDrainEnabled() bool {
	if s.Settings == nil {
		return false
	}

	return s.Settings.IsLogdrainNewrelicEnabled || s.Settings.IsLogdrainAxiomEnabled ||
		s.Settings.IsLogdrainCustomEnabled || s.Settings.IsLogdrainCloudwatchEnabled
}

// IsNonRoot reports whether Coolify connects as a user other than root, which
// changes how it runs remote commands.
func (s *Server) IsNonRoot() bool {
	return s.User != "root"
}

// IsProxyShouldRun reports whether the proxy of the server should run.
func (s *Server) IsProxyShouldRun() bool {
	return s.ProxyType() != ProxyNone && !s.IsBuildServer()
}

// TraefikCertificateResolver returns the resolver that generated HTTPS routers
// use, or nil when the proxy manages its own certificates. A resource value
// overrides the server value, and "none" turns the resolver off.
func (s *Server) TraefikCertificateResolver(resourceResolver *string) *string {
	resolver := resourceResolver
	if resolver == nil && s.Settings != nil {
		resolver = s.Settings.TraefikCertificateResolver
	}
	if resolver == nil || *resolver == "" || *resolver == ServerSettingResolverNone {
		return nil
	}

	return resolver
}

// MuxFilename is the name of the multiplexed SSH connection of the server.
func (s *Server) MuxFilename() string {
	return "mux_" + s.UUID
}

// SSHEndpointInUse reports whether a server of any team already uses the SSH
// endpoint. The port is part of the endpoint, so servers behind one NAT
// address with different forwarded ports are different servers.
func SSHEndpointInUse(ctx context.Context, ip *string, port *int32, exceptServerID *int64) (bool, error) {
	endpoint := int32(22)
	if port != nil {
		endpoint = *port
	}
	address := ""
	if ip != nil {
		address = NormalizeServerIP(*ip)
	}

	// PHP's Server soft-deletes, and its queries skip a deleted server, so one
	// that the API deleted does not block the endpoint.
	query := ServersNotDeleted(model.Query[Server]().WhereEq("ip", address).WhereEq("port", endpoint))
	if exceptServerID != nil {
		query = query.Where("id", "!=", *exceptServerID)
	}

	return query.Exists(ctx)
}

// NotDeleted keeps the servers that are not soft-deleted. Laravel Go has no
// soft-delete scope, so queries that list servers must apply this one.
func ServersNotDeleted(q *model.Builder[Server]) *model.Builder[Server] {
	return q.WhereNull("deleted_at")
}

// NotTransferredAway keeps the servers this instance manages. A transferred
// server is only an archive.
func ServersNotTransferredAway(q *model.Builder[Server]) *model.Builder[Server] {
	return q.WhereGroup(func(q *model.Builder[Server]) *model.Builder[Server] {
		return q.WhereNull("server_metadata->transfer->status").
			OrWhere("server_metadata->transfer->status", "!=", "transferred")
	})
}

// WhereProxyConfigured keeps the servers that have a proxy configuration.
func ServersWithProxyConfiguration(q *model.Builder[Server]) *model.Builder[Server] {
	return q.WhereNotNull("proxy")
}

// WhereProxyType keeps the servers whose proxy is proxyType.
func ServersWhereProxyType(proxyType ProxyType) func(*model.Builder[Server]) *model.Builder[Server] {
	return func(q *model.Builder[Server]) *model.Builder[Server] {
		return q.WhereEq("proxy->type", proxyType)
	}
}

// OwnedByTeam keeps the servers of a team, in the order the navigation lists
// them.
func ServersOwnedByTeam(teamID int64) func(*model.Builder[Server]) *model.Builder[Server] {
	return func(q *model.Builder[Server]) *model.Builder[Server] {
		return q.WhereEq("team_id", teamID).OrderBy("name")
	}
}

// Usable keeps the servers that can host or build resources: reachable,
// usable, not a Swarm worker, and not force-disabled.
func UsableServers(q *model.Builder[Server]) *model.Builder[Server] {
	return q.WhereRelationEq("settings", "is_reachable", true).
		WhereRelationEq("settings", "is_usable", true).
		WhereRelationEq("settings", "is_swarm_worker", false).
		WhereRelationEq("settings", "force_disabled", false)
}

// BuildServers keeps the dedicated build servers of a team. Servers with the
// combined role host deployments, so they are never picked as build servers.
// The PHP scope also leaves out servers dedicated to GitHub Actions runners;
// that filter waits for the GithubRunnerConfig model (M-12).
func BuildServers(teamID int64) func(*model.Builder[Server]) *model.Builder[Server] {
	return func(q *model.Builder[Server]) *model.Builder[Server] {
		return whereServerRole(ServersOwnedByTeam(teamID)(UsableServers(q)), ServerRoleBuild)
	}
}

// whereServerRole filters by the effective server role. A null role falls back
// to the legacy is_build_server flag, as ServerSetting.EffectiveServerRole
// does.
func whereServerRole(q *model.Builder[Server], roles ...ServerRole) *model.Builder[Server] {
	legacy := make([]bool, 0, len(roles))
	for _, role := range roles {
		legacy = append(legacy, role == ServerRoleBuild)
	}

	return q.WhereHas("settings", func(settings *model.Builder[ServerSetting]) *model.Builder[ServerSetting] {
		return settings.WhereGroup(func(settings *model.Builder[ServerSetting]) *model.Builder[ServerSetting] {
			return settings.WhereIn("server_role", roles).
				OrWhereGroup(func(settings *model.Builder[ServerSetting]) *model.Builder[ServerSetting] {
					return settings.WhereNull("server_role").WhereIn("is_build_server", legacy)
				})
		})
	})
}

// ErrServerTransferredAway is returned before an action changes a server that
// another Coolify instance manages.
var ErrServerTransferredAway = errors.New("this server is managed by another Coolify instance")

// cleanServerPort keeps only the digits of a submitted port.
func cleanServerPort(value any) int32 {
	cleaned := nonDigits.ReplaceAllString(fmt.Sprint(value), "")
	port, err := strconv.ParseInt(cleaned, 10, 32)
	if err != nil {
		return 0
	}

	return int32(port)
}

// normalizeServerUser removes the characters that a remote command cannot
// carry in the SSH user name.
func normalizeServerUser(user string) string {
	return invalidServerUsernameCharacters.ReplaceAllString(user, "")
}

// ensurePublicID returns id, or a new lower-case public id when it is empty.
func ensurePublicID(id string) string {
	if id != "" {
		return id
	}

	return strings.ToLower(str.Random(24))
}
