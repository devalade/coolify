package models

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/internal/domains"
)

// ServiceParserVersion is the compose parsing version that the PHP model
// stamps on every service it creates.
const ServiceParserVersion = "5"

// Service is a Docker Compose stack that Coolify deploys as one unit. Its
// applications and databases are the containers of the stack.
type Service struct {
	ID                             int64      `json:"id"`
	UUID                           string     `json:"uuid"`
	Name                           string     `json:"name"`
	EnvironmentID                  int64      `json:"environment_id"`
	CreatedAt                      *time.Time `json:"created_at"`
	UpdatedAt                      *time.Time `json:"updated_at"`
	ServerID                       *int64     `json:"server_id"`
	Description                    *string    `json:"description"`
	DockerComposeRaw               string     `json:"-"`
	DockerCompose                  *string    `json:"-"`
	DestinationType                *string    `json:"destination_type"`
	DestinationID                  *int64     `json:"destination_id"`
	DeletedAt                      *time.Time `json:"deleted_at"`
	ConnectToDockerNetwork         bool       `json:"connect_to_docker_network" db:",default"`
	ConfigHash                     *string    `json:"config_hash"`
	ServiceType                    *string    `json:"service_type"`
	IsContainerLabelEscapeEnabled  bool       `json:"is_container_label_escape_enabled" db:",default"`
	ComposeParsingVersion          string     `json:"compose_parsing_version" db:",default"`
	RedactAllEnvValuesInLogs       bool       `json:"redact_all_env_values_in_logs" db:",default"`
	IsMaintenanceEnabled           bool       `json:"is_maintenance_enabled" db:",default"`
	MaintenancePage                *string    `json:"maintenance_page"`
	IncludeCoolifyDefaultVariables bool       `json:"include_coolify_default_variables" db:",default"`

	Environment  *Environment         `json:"environment,omitzero" model:"belongs_to"`
	Server       *Server              `json:"server,omitzero" model:"belongs_to"`
	Applications []ServiceApplication `json:"applications,omitzero" model:"has_many"`
	Databases    []ServiceDatabase    `json:"databases,omitzero" model:"has_many"`
}

// ServiceApplication is one HTTP-facing container of a service stack. Its
// domain columns carry the proxy settings of that container.
type ServiceApplication struct {
	ID                         int64                    `json:"id"`
	UUID                       string                   `json:"uuid"`
	Name                       string                   `json:"name"`
	HumanName                  *string                  `json:"human_name"`
	Description                *string                  `json:"description"`
	FQDN                       *string                  `json:"fqdn" db:"fqdn"`
	Ports                      *string                  `json:"ports"`
	Exposes                    *string                  `json:"exposes"`
	Status                     string                   `json:"status" db:",default"`
	ServiceID                  int64                    `json:"service_id"`
	CreatedAt                  *time.Time               `json:"created_at"`
	UpdatedAt                  *time.Time               `json:"updated_at"`
	ExcludeFromStatus          bool                     `json:"exclude_from_status" db:",default"`
	RequiredFQDN               bool                     `json:"required_fqdn" db:",default"`
	Image                      *string                  `json:"image"`
	IsLogDrainEnabled          bool                     `json:"is_log_drain_enabled" db:",default"`
	IsIncludeTimestamps        bool                     `json:"is_include_timestamps" db:",default"`
	DeletedAt                  *time.Time               `json:"deleted_at"`
	IsGzipEnabled              bool                     `json:"is_gzip_enabled" db:",default"`
	IsStripprefixEnabled       bool                     `json:"is_stripprefix_enabled" db:",default"`
	LastOnlineAt               time.Time                `json:"last_online_at" db:",default"`
	IsMigrated                 bool                     `json:"is_migrated" db:",default"`
	NoindexDomains             *db.JSON[[]string]       `json:"noindex_domains"`
	DomainDNSStatuses          *db.JSON[map[string]any] `json:"domain_dns_statuses"`
	Redirect                   string                   `json:"redirect" db:",default"`
	IsForceHTTPSEnabled        bool                     `json:"is_force_https_enabled" db:",default"`
	RestartCount               int32                    `json:"restart_count" db:",default"`
	MaxRestartCount            int32                    `json:"max_restart_count" db:",default"`
	RestartLimitReached        bool                     `json:"restart_limit_reached" db:",default"`
	LastRestartAt              *time.Time               `json:"last_restart_at"`
	LastRestartType            *string                  `json:"last_restart_type"`
	DomainPortOverrides        *db.JSON[map[string]any] `json:"domain_port_overrides"`
	TraefikCertificateResolver *string                  `json:"traefik_certificate_resolver"`
	IsPermanentRedirectEnabled bool                     `json:"is_permanent_redirect_enabled" db:",default"`
	IsRemovedFromCompose       bool                     `json:"is_removed_from_compose" db:",default"`

	Service *Service `json:"service,omitzero" model:"belongs_to"`
}

// ServiceDatabase is one database container of a service stack.
type ServiceDatabase struct {
	ID                   int64      `json:"id"`
	UUID                 string     `json:"uuid"`
	Name                 string     `json:"name"`
	HumanName            *string    `json:"human_name"`
	Description          *string    `json:"description"`
	Ports                *string    `json:"ports"`
	Exposes              *string    `json:"exposes"`
	Status               string     `json:"status" db:",default"`
	ServiceID            int64      `json:"service_id"`
	CreatedAt            *time.Time `json:"created_at"`
	UpdatedAt            *time.Time `json:"updated_at"`
	ExcludeFromStatus    bool       `json:"exclude_from_status" db:",default"`
	Image                *string    `json:"image"`
	PublicPort           *int32     `json:"public_port"`
	IsPublic             bool       `json:"is_public" db:",default"`
	IsLogDrainEnabled    bool       `json:"is_log_drain_enabled" db:",default"`
	IsIncludeTimestamps  bool       `json:"is_include_timestamps" db:",default"`
	DeletedAt            *time.Time `json:"deleted_at"`
	IsGzipEnabled        bool       `json:"is_gzip_enabled" db:",default"`
	IsStripprefixEnabled bool       `json:"is_stripprefix_enabled" db:",default"`
	LastOnlineAt         time.Time  `json:"last_online_at" db:",default"`
	IsMigrated           bool       `json:"is_migrated" db:",default"`
	CustomType           *string    `json:"custom_type"`
	PublicPortTimeout    *int32     `json:"public_port_timeout" db:",default"`
	IsRemovedFromCompose bool       `json:"is_removed_from_compose" db:",default"`

	Service *Service `json:"service,omitzero" model:"belongs_to"`
}

// Creating gives the service its public id, its generated name and the
// current compose parsing version, as the PHP creating hook does.
func (s *Service) Creating(_ context.Context) error {
	if s.UUID == "" {
		s.UUID = newPublicID()
	}
	if strings.TrimSpace(s.Name) == "" {
		s.Name = "service-" + newPublicID()
	}
	s.ComposeParsingVersion = ServiceParserVersion

	return nil
}

// Type is the resource type that a service reports in logs and audits.
func (s *Service) Type() string {
	return "service"
}

// Trashed reports whether the service is soft-deleted. Laravel Go has no
// automatic soft-delete filter, so a query that lists services applies
// ServicesNotDeleted.
func (s *Service) Trashed() bool {
	return s.DeletedAt != nil
}

// Project is the project of the environment the service belongs to. It reads
// the loaded relationship, so call With("environment.project").
func (s *Service) Project() *Project {
	if s.Environment == nil {
		return nil
	}

	return s.Environment.Project
}

// Team is the team that owns the service through its environment. It reads
// the loaded relationship, so call With("environment.project.team").
func (s *Service) Team() *Team {
	project := s.Project()
	if project == nil {
		return nil
	}

	return project.Team
}

// RedactsAllEnvValuesInLogs reports whether deployment logs hide every
// environment value, or only the locked ones.
func (s *Service) RedactsAllEnvValuesInLogs() bool {
	return s.RedactAllEnvValuesInLogs
}

// ServicesNotDeleted keeps the services that are not soft-deleted.
func ServicesNotDeleted(q *model.Builder[Service]) *model.Builder[Service] {
	return q.WhereNull("deleted_at")
}

// ServicesOfTeam lists a team's services by name. The PHP query applies the
// SoftDeletes scope, so this one leaves out trashed rows too.
func ServicesOfTeam(teamID int64) func(*model.Builder[Service]) *model.Builder[Service] {
	return func(q *model.Builder[Service]) *model.Builder[Service] {
		return q.
			WhereRelationEq("environment.project.team", "id", teamID).
			WhereNull("deleted_at").
			OrderBy("name")
	}
}

// Creating gives the application its public id, as the PHP BaseModel does.
func (a *ServiceApplication) Creating(_ context.Context) error {
	if a.UUID == "" {
		a.UUID = newPublicID()
	}

	return nil
}

// Updating stamps the online time when the status changes and stores a
// submitted domain list in the portless form the domain editor reads.
func (a *ServiceApplication) Updating(ctx context.Context, values db.Values) error {
	if _, changed := values["status"]; changed {
		values["last_online_at"] = date.Now(ctx)
	}
	if _, changed := values["fqdn"]; changed {
		a.normalizeDomainPortOverrides(values)
	}

	return nil
}

// Type is the resource type that an application of a service reports.
func (a *ServiceApplication) Type() string {
	return "service"
}

// Trashed reports whether the application is soft-deleted.
func (a *ServiceApplication) Trashed() bool {
	return a.DeletedAt != nil
}

// IsRunning reports whether the stored status says running.
func (a *ServiceApplication) IsRunning() bool {
	return strings.Contains(a.Status, "running")
}

// IsExited reports whether the stored status says exited.
func (a *ServiceApplication) IsExited() bool {
	return strings.Contains(a.Status, "exited")
}

// ForceHTTPSEnabled reports whether requests to the domains redirect to
// HTTPS.
func (a *ServiceApplication) ForceHTTPSEnabled() bool {
	return a.IsForceHTTPSEnabled
}

// PermanentRedirectEnabled reports whether the HTTP to HTTPS redirect is
// permanent.
func (a *ServiceApplication) PermanentRedirectEnabled() bool {
	return a.IsPermanentRedirectEnabled
}

// FQDNs are the domains of the application, split from the stored list.
func (a *ServiceApplication) FQDNs() []string {
	if a.FQDN == nil {
		return nil
	}

	return strings.Split(*a.FQDN, ",")
}

// URL is the domain list with the persisted port overrides written back into
// each URL, the form the domain editor shows.
func (a *ServiceApplication) URL() *string {
	if a.FQDN == nil || strings.TrimSpace(*a.FQDN) == "" {
		return nil
	}

	overrides := a.DomainPortOverrideMap()
	urls := make([]string, 0, len(a.FQDNs()))
	for _, raw := range a.FQDNs() {
		trimmed := strings.TrimSpace(raw)
		canonical := domains.WithoutPort(trimmed)
		port, ok := overrides[canonical]
		if !ok {
			urls = append(urls, trimmed)
			continue
		}
		parts := domains.SplitDomainURL(canonical)
		urls = append(urls, domains.Compose(parts.Scheme, parts.Host, strconv.Itoa(port), parts.Path))
	}

	result := strings.Join(urls, ",")

	return &result
}

// SetEditableURLs stores a domain list the way the domain editor submits it:
// portless domains with their ports kept as overrides.
func (a *ServiceApplication) SetEditableURLs(urls *string) {
	normalized := m09NormalizedDomains(urls, a.DomainPortOverrideMap())
	a.FQDN = normalized.FQDN
	a.DomainPortOverrides = m09DomainOverrides(normalized.Overrides)
}

// ServiceApplicationPortFromURL extracts the port a URL carries, or nil when
// it has none. A URL without a scheme gets http:// first, as PHP's parse_url
// expects.
func ServiceApplicationPortFromURL(raw string) *int {
	value := strings.TrimSpace(raw)
	if !strings.HasPrefix(value, "http://") && !strings.HasPrefix(value, "https://") {
		value = "http://" + value
	}
	parsed, err := url.Parse(value)
	if err != nil {
		return nil
	}
	port, err := strconv.Atoi(parsed.Port())
	if err != nil || port == 0 {
		return nil
	}

	return &port
}

// WithoutServiceDomainPort returns the URL without its port.
func WithoutServiceDomainPort(raw string) string {
	return domains.WithoutPort(raw)
}

// PortRequiresConfirmation reports whether saving this domain should warn that
// it does not use the port the template requires.
func (a *ServiceApplication) PortRequiresConfirmation(fqdn string, requiredPort *int) bool {
	if requiredPort == nil {
		return false
	}
	trimmed := strings.TrimSpace(fqdn)
	if trimmed == "" {
		return false
	}
	explicit := ServiceApplicationPortFromURL(trimmed)
	if explicit == nil || *explicit == *requiredPort {
		return false
	}
	existing := a.DomainPortOverrideMap()[domains.WithoutPort(trimmed)]

	return existing != *explicit
}

// AllFQDNsHavePort reports whether every stored domain names a port.
func (a *ServiceApplication) AllFQDNsHavePort() bool {
	if a.FQDN == nil || *a.FQDN == "" {
		return false
	}
	for _, raw := range strings.Split(*a.FQDN, ",") {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		if ServiceApplicationPortFromURL(trimmed) == nil {
			return false
		}
	}

	return true
}

// DomainPortOverrideMap is the stored port override map with its numbers as
// ports, since a JSON column decodes them as floats.
func (a *ServiceApplication) DomainPortOverrideMap() map[string]int {
	if a.DomainPortOverrides == nil {
		return map[string]int{}
	}

	return m09PortOverrides(a.DomainPortOverrides.V)
}

// ServicesNotDeleted keeps the applications that are not soft-deleted.
func ServiceApplicationsNotDeleted(q *model.Builder[ServiceApplication]) *model.Builder[ServiceApplication] {
	return q.WhereNull("deleted_at")
}

// ServiceApplicationsOfTeam lists a team's service applications by name,
// through the service, environment and project of each row.
func ServiceApplicationsOfTeam(teamID int64) func(*model.Builder[ServiceApplication]) *model.Builder[ServiceApplication] {
	return func(q *model.Builder[ServiceApplication]) *model.Builder[ServiceApplication] {
		return q.
			WhereRelationEq("service.environment.project.team", "id", teamID).
			WhereNull("deleted_at").
			OrderBy("name")
	}
}

// Creating gives the database its public id, as the PHP BaseModel does.
func (d *ServiceDatabase) Creating(_ context.Context) error {
	if d.UUID == "" {
		d.UUID = newPublicID()
	}

	return nil
}

// Updating stamps the online time when the status changes.
func (d *ServiceDatabase) Updating(ctx context.Context, values db.Values) error {
	if _, changed := values["status"]; changed {
		values["last_online_at"] = date.Now(ctx)
	}

	return nil
}

// Type is the resource type that a database of a service reports.
func (d *ServiceDatabase) Type() string {
	return "service"
}

// Trashed reports whether the database is soft-deleted.
func (d *ServiceDatabase) Trashed() bool {
	return d.DeletedAt != nil
}

// ServiceType is the one-click template a database container came from. A
// database of a service is always part of a stack, so it has none.
func (d *ServiceDatabase) ServiceType() *string {
	return nil
}

// DatabaseType names the database engine the way the UI groups it. An explicit
// custom type wins over the image.
func (d *ServiceDatabase) DatabaseType() string {
	if d.CustomType != nil && strings.TrimSpace(*d.CustomType) != "" {
		return "standalone-" + *d.CustomType
	}
	image := ""
	if d.Image != nil {
		image = strings.SplitN(*d.Image, ":", 2)[0]
	}

	finalImage := image
	switch {
	case strings.Contains(image, "supabase/postgres"):
		finalImage = "supabase/postgres"
	case strings.Contains(image, "timescale"), strings.Contains(image, "pgvector"),
		strings.Contains(image, "postgres"), strings.Contains(image, "postgis"):
		finalImage = "postgresql"
	}

	return "standalone-" + finalImage
}

// IsBackupSolutionAvailable reports whether Coolify can back up the engine of
// the database.
func (d *ServiceDatabase) IsBackupSolutionAvailable() bool {
	databaseType := d.DatabaseType()
	for _, engine := range []string{"mysql", "postgres", "postgis", "mariadb", "mongo"} {
		if strings.Contains(databaseType, engine) {
			return true
		}
	}

	return d.CustomType != nil && strings.TrimSpace(*d.CustomType) != ""
}

// Team is the team that owns the database through its service. It reads the
// loaded relationship, so call With("service.environment.project.team").
func (d *ServiceDatabase) Team() *Team {
	if d.Service == nil {
		return nil
	}

	return d.Service.Team()
}

// IsRunning reports whether the stored status says running.
func (d *ServiceDatabase) IsRunning() bool {
	return strings.Contains(d.Status, "running")
}

// IsExited reports whether the stored status says exited.
func (d *ServiceDatabase) IsExited() bool {
	return strings.Contains(d.Status, "exited")
}

// LogDrainEnabled reports whether the database sends its logs to a drain.
func (d *ServiceDatabase) LogDrainEnabled() bool {
	return d.IsLogDrainEnabled
}

// StripprefixEnabled reports whether the proxy strips the path prefix.
func (d *ServiceDatabase) StripprefixEnabled() bool {
	return d.IsStripprefixEnabled
}

// GzipEnabled reports whether the proxy compresses responses.
func (d *ServiceDatabase) GzipEnabled() bool {
	return d.IsGzipEnabled
}

// ServiceDatabasesNotDeleted keeps the databases that are not soft-deleted.
func ServiceDatabasesNotDeleted(q *model.Builder[ServiceDatabase]) *model.Builder[ServiceDatabase] {
	return q.WhereNull("deleted_at")
}

// ServiceDatabasesOfTeam lists a team's service databases by name, through
// the service, environment and project of each row.
func ServiceDatabasesOfTeam(teamID int64) func(*model.Builder[ServiceDatabase]) *model.Builder[ServiceDatabase] {
	return func(q *model.Builder[ServiceDatabase]) *model.Builder[ServiceDatabase] {
		return q.
			WhereRelationEq("service.environment.project.team", "id", teamID).
			WhereNull("deleted_at").
			OrderBy("name")
	}
}

// normalizeDomainPortOverrides rewrites the pending fqdn update and its port
// overrides into the stored form, using the overrides already on the row.
func (a *ServiceApplication) normalizeDomainPortOverrides(values db.Values) {
	fqdn := a.FQDN
	if value, ok := values["fqdn"]; ok {
		fqdn = m09StringPointer(value)
	}

	existing := a.DomainPortOverrideMap()
	if value, ok := values["domain_port_overrides"]; ok {
		existing = m09PortOverridesFromValue(value)
	}

	normalized := m09NormalizedDomains(fqdn, existing)
	if normalized.FQDN == nil {
		values["fqdn"] = nil
	} else {
		values["fqdn"] = *normalized.FQDN
	}
	values["domain_port_overrides"] = m09DomainOverrides(normalized.Overrides)
}

// m09NormalizedDomains stores a domain list portless, keeping each port in
// the override map.
func m09NormalizedDomains(fqdn *string, existing map[string]int) domains.NormalizedDomains {
	if fqdn == nil || strings.TrimSpace(*fqdn) == "" {
		return domains.NormalizedDomains{}
	}

	return domains.NormalizePortOverrides(*fqdn, existing)
}

func m09DomainOverrides(overrides map[string]int) *db.JSON[map[string]any] {
	if len(overrides) == 0 {
		return nil
	}

	values := make(map[string]any, len(overrides))
	for domain, port := range overrides {
		values[domain] = port
	}
	column := db.NewJSON(values)

	return &column
}

// m09PortOverrides converts the numbers of a JSON override map to ports.
func m09PortOverrides(overrides map[string]any) map[string]int {
	ports := make(map[string]int, len(overrides))
	for domain, value := range overrides {
		switch number := value.(type) {
		case int:
			ports[domain] = number
		case int64:
			ports[domain] = int(number)
		case float64:
			ports[domain] = int(number)
		case string:
			if port, err := strconv.Atoi(number); err == nil {
				ports[domain] = port
			}
		}
	}

	return ports
}

func m09PortOverridesFromValue(value any) map[string]int {
	switch typed := value.(type) {
	case nil:
		return map[string]int{}
	case *db.JSON[map[string]any]:
		if typed == nil {
			return map[string]int{}
		}

		return m09PortOverrides(typed.V)
	case db.JSON[map[string]any]:
		return m09PortOverrides(typed.V)
	case map[string]any:
		return m09PortOverrides(typed)
	case map[string]int:
		return typed
	case *db.JSON[map[string]int]:
		if typed == nil {
			return map[string]int{}
		}

		return typed.V
	case db.JSON[map[string]int]:
		return typed.V
	default:
		return map[string]int{}
	}
}

func m09StringPointer(value any) *string {
	switch typed := value.(type) {
	case nil:
		return nil
	case string:
		return &typed
	case *string:
		return typed
	default:
		return nil
	}
}
