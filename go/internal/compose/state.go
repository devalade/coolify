package compose

import (
	"fmt"
	"sort"
	"strings"
)

// ProxyTraefik and ProxyCaddy are the proxy types a server can run.
const (
	ProxyTraefik = "TRAEFIK"
	ProxyCaddy   = "CADDY"
)

// ServerSettings are the server settings columns the parser reads.
type ServerSettings struct {
	WildcardDomain           string
	GenerateExactLabels      bool
	IsTrafficAnalyticsEnabl  bool
	TraefikCertificateResol  string
	IsLogdrainCloudwatch     bool
	IsLogdrainNewrelic       bool
	IsLogdrainAxiom          bool
	IsLogdrainCustom         bool
	LogdrainCloudwatchRegion string
	LogdrainCloudwatchGroup  string
	LogdrainCloudwatchPrefix string
}

// Server is the server that runs a service stack.
type Server struct {
	IP       string
	Proxy    string
	Settings ServerSettings
}

// ProxyType is the active proxy of the server.
func (s *Server) ProxyType() string {
	if s == nil || s.Proxy == "" {
		return ProxyTraefik
	}

	return s.Proxy
}

// CertificateResolver is the Traefik certificate resolver, nil when none.
func (s *Server) CertificateResolver(resourceResolver string) string {
	resolver := resourceResolver
	if resolver == "" {
		resolver = s.Settings.TraefikCertificateResol
	}
	if resolver == "" || resolver == "none" {
		return ""
	}

	return resolver
}

// IsLogDrainEnabled reports whether the server sends container logs to a drain.
func (s *Server) IsLogDrainEnabled() bool {
	settings := s.Settings

	return settings.IsLogdrainNewrelic || settings.IsLogdrainAxiom || settings.IsLogdrainCustom || settings.IsLogdrainCloudwatch
}

// IsFluentBitLogDrainEnabled reports whether the drain uses Fluent Bit.
func (s *Server) IsFluentBitLogDrainEnabled() bool {
	settings := s.Settings

	return settings.IsLogdrainNewrelic || settings.IsLogdrainAxiom || settings.IsLogdrainCustom
}

// FQDN returns the wildcard domain of the server, or its sslip.io domain.
func (s *Server) FQDN() string {
	if s.Settings.WildcardDomain != "" {
		return s.Settings.WildcardDomain
	}

	return "http://" + s.IP + ".sslip.io"
}

// EnvVar is one environment variable row of the service.
type EnvVar struct {
	Key        string
	Value      *string
	IsRequired bool
}

// FileStorage is a file that Coolify writes on the host and mounts in a container.
type FileStorage struct {
	FSPath      string
	MountPath   string
	IsDirectory bool
	Content     *string
	IsHostFile  bool
}

// PersistentStorage is a Docker volume of a part of the service.
type PersistentStorage struct {
	Name      string
	MountPath string
}

// Application is one HTTP-facing container of a service stack.
type Application struct {
	UUID                       string
	Name                       string
	HumanName                  *string
	Image                      *string
	FQDN                       *string
	Ports                      *string
	ExcludeFromStatus          bool
	IsMigrated                 bool
	IsGzipEnabled              bool
	IsStripprefixEnabled       bool
	IsForceHTTPSEnabled        bool
	IsPermanentRedirectEnabled bool
	IsLogDrainEnabled          bool
	Redirect                   string
	NoindexDomains             []string
	DomainPortOverrides        map[string]int
	TraefikCertificateResolver string
	FileStorages               []*FileStorage
	PersistentStorages         []*PersistentStorage
}

// Database is one database container of a service stack.
type Database struct {
	UUID                 string
	Name                 string
	HumanName            *string
	Image                *string
	Ports                *string
	ExcludeFromStatus    bool
	IsMigrated           bool
	IsLogDrainEnabled    bool
	FileStorages         []*FileStorage
	PersistentStorages   []*PersistentStorage
	IsGzipEnabled        bool
	IsStripprefixEnabled bool
}

// P08ServiceTemplates maps a one-click template key to the port that the template
// declares (the `port` field of the service templates bundle).
type P08ServiceTemplates map[string]int

// ServiceParser holds the state of one service stack while it parses its
// compose file, in place of the service row and its relationships.
type ServiceParser struct {
	UUID                  string
	Name                  string
	DockerComposeRaw      string
	ComposeParsingVersion int
	ServiceType           *string
	P08Templates          P08ServiceTemplates
	IncludeCoolifyDefault bool
	Server                *Server
	ProjectName           string
	EnvironmentName       string
	SharedVariables       map[string]string
	EscapeContainerLabels bool

	document      *Document
	DockerCompose *map[string]any

	Applications         map[string]*Application
	Databases            map[string]*Database
	EnvironmentVariables map[string]*EnvVar
	ApplicationsOrder    []string
	DatabasesOrder       []string
}

// NewServiceParser returns a parser for a service with its first parse state.
func NewServiceParser(uuid string, name string, raw string, server *Server, projectName string, environmentName string) *ServiceParser {
	return &ServiceParser{
		UUID:                  uuid,
		Name:                  name,
		DockerComposeRaw:      raw,
		ComposeParsingVersion: 5,
		Server:                server,
		ProjectName:           projectName,
		EnvironmentName:       environmentName,
		SharedVariables:       map[string]string{},
		IncludeCoolifyDefault: true,
		EscapeContainerLabels: true,
		Applications:          map[string]*Application{},
		Databases:             map[string]*Database{},
		EnvironmentVariables:  map[string]*EnvVar{},
	}
}

// AddApplication registers an existing application part, for a migrated or
// converted service.
func (p *ServiceParser) AddApplication(name string, isMigrated bool) *Application {
	application := &Application{
		UUID:                 "uuid-" + name,
		Name:                 name,
		IsMigrated:           isMigrated,
		IsGzipEnabled:        true,
		IsStripprefixEnabled: true,
		IsForceHTTPSEnabled:  true,
		Redirect:             "both",
		DomainPortOverrides:  map[string]int{},
	}
	p.Applications[name] = application
	p.ApplicationsOrder = append(p.ApplicationsOrder, name)

	return application
}

// AddDatabase registers an existing database part.
func (p *ServiceParser) AddDatabase(name string, isMigrated bool) *Database {
	database := &Database{
		UUID:                 "uuid-" + name,
		Name:                 name,
		IsMigrated:           isMigrated,
		IsGzipEnabled:        true,
		IsStripprefixEnabled: true,
	}
	p.Databases[name] = database
	p.DatabasesOrder = append(p.DatabasesOrder, name)

	return database
}

// Application returns the application part with this name.
func (p *ServiceParser) Application(name string) (*Application, bool) {
	application, ok := p.Applications[name]

	return application, ok
}

// Database returns the database part with this name.
func (p *ServiceParser) Database(name string) (*Database, bool) {
	database, ok := p.Databases[name]

	return database, ok
}

// ApplicationsSorted lists the application parts by name.
func (p *ServiceParser) ApplicationsSorted() []*Application {
	names := make([]string, 0, len(p.Applications))
	for name := range p.Applications {
		names = append(names, name)
	}
	sort.Strings(names)

	list := make([]*Application, 0, len(names))
	for _, name := range names {
		list = append(list, p.Applications[name])
	}

	return list
}

// DatabasesSorted lists the database parts by name.
func (p *ServiceParser) DatabasesSorted() []*Database {
	names := make([]string, 0, len(p.Databases))
	for name := range p.Databases {
		names = append(names, name)
	}
	sort.Strings(names)

	list := make([]*Database, 0, len(names))
	for _, name := range names {
		list = append(list, p.Databases[name])
	}

	return list
}

// EnvironmentVariable returns the environment variable row of this key.
func (p *ServiceParser) EnvironmentVariable(key string) (*EnvVar, bool) {
	variable, ok := p.EnvironmentVariables[key]

	return variable, ok
}

// SetEnvironmentVariable creates or updates a row, as updateOrCreate().
func (p *ServiceParser) SetEnvironmentVariable(key string, value *string, isRequired bool) {
	p.EnvironmentVariables[key] = &EnvVar{Key: key, Value: value, IsRequired: isRequired}
}

// FirstOrCreateEnvironmentVariable creates a row when its key does not exist,
// as firstOrCreate(), and returns the row either way.
func (p *ServiceParser) FirstOrCreateEnvironmentVariable(key string, value *string, isRequired bool) *EnvVar {
	if variable, ok := p.EnvironmentVariables[key]; ok {
		return variable
	}
	variable := &EnvVar{Key: key, Value: value, IsRequired: isRequired}
	p.EnvironmentVariables[key] = variable

	return variable
}

// DeleteEnvironmentVariable removes a row.
func (p *ServiceParser) DeleteEnvironmentVariable(key string) {
	delete(p.EnvironmentVariables, key)
}

// EnvironmentVariableKeysSorted lists the env var keys in order.
func (p *ServiceParser) EnvironmentVariableKeysSorted() []string {
	keys := make([]string, 0, len(p.EnvironmentVariables))
	for key := range p.EnvironmentVariables {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	return keys
}

// envVarValue is the stored value of a key, nil when the row has none.
func (p *ServiceParser) envVarValue(key string) *string {
	if variable, ok := p.EnvironmentVariables[key]; ok {
		return variable.Value
	}

	return nil
}

// ensureApplication creates an application part with this name.
func (p *ServiceParser) ensureApplication(name string) *Application {
	if application, ok := p.Applications[name]; ok {
		return application
	}

	return p.AddApplication(name, false)
}

// ensureDatabase creates a database part with this name.
func (p *ServiceParser) ensureDatabase(name string) *Database {
	if database, ok := p.Databases[name]; ok {
		return database
	}

	return p.AddDatabase(name, false)
}

// resolveServicePart is resolveServicePart(): a part the user converted wins,
// then the type the image detection gives, then the other type.
func (p *ServiceParser) resolveServicePart(name string, isDatabaseImage bool) (application *Application, database *Database) {
	for _, candidate := range p.ApplicationsSorted() {
		if candidate.Name == name && candidate.IsMigrated {
			return candidate, nil
		}
	}
	for _, candidate := range p.DatabasesSorted() {
		if candidate.Name == name && candidate.IsMigrated {
			return nil, candidate
		}
	}

	if isDatabaseImage {
		if database, ok := p.Databases[name]; ok {
			return nil, database
		}
		if application, ok := p.Applications[name]; ok {
			return application, nil
		}

		return nil, p.ensureDatabase(name)
	}

	if application, ok := p.Applications[name]; ok {
		return application, nil
	}
	if database, ok := p.Databases[name]; ok {
		return nil, database
	}

	return p.ensureApplication(name), nil
}

// partName is the human name of a part, or its compose name.
func partName(humanName *string, name string) string {
	if humanName != nil && *humanName != "" {
		return *humanName
	}

	return name
}

// parseError wraps a parser message the way the PHP exception reads.
func parseError(message string, args ...any) error {
	return fmt.Errorf(message, args...)
}

// isServiceURLKey tells if an env var key is a domain declaration.
func isServiceURLKey(key string) bool {
	return strings.HasPrefix(key, "SERVICE_FQDN_") || strings.HasPrefix(key, "SERVICE_URL_")
}
