package database

import (
	"fmt"
	"strings"
	"time"
)

// BaseConfigurationDir is the root of Coolify's configuration on a server
// (constants.coolify.base_config_path).
const BaseConfigurationDir = "/data/coolify"

// DatabaseConfigurationDir is where the files of a standalone database live
// (database_configuration_dir()).
const DatabaseConfigurationDir = BaseConfigurationDir + "/databases"

// RestartMode is the restart policy of every generated database container.
const RestartMode = "unless-stopped"

// Server is what a database start needs to know about the SSH target. The
// fields come from models.Server and its settings row.
type Server struct {
	UUID          string
	Name          string
	IP            string
	User          string
	DockerVersion *string
	IsFunctional  bool
}

// IsNonRoot reports whether Coolify connects as a user other than root.
func (s Server) IsNonRoot() bool {
	return s.User != "root"
}

// Certificate is one PEM certificate with its private key.
type Certificate struct {
	CertificatePEM string
	PrivateKeyPEM  string
}

// Variable is one environment variable of the database, already decrypted.
// The escaping flags decide how the value is written into the Compose file,
// as the PHP HasSecretManager trait does. Remote secret manager references are
// not substituted yet; the caller passes the resolved value.
type Variable struct {
	Key                 string
	Value               string
	IsLiteral           bool
	IsMultiline         bool
	UsesLegacyEscaping  bool
	AllowsInterpolation bool
}

// PersistentStorage is a volume or host path that the container mounts.
type PersistentStorage struct {
	Name      string
	HostPath  *string
	MountPath string
}

// FileStorage is a file that Coolify writes next to the resource and mounts
// into the container.
type FileStorage struct {
	FsPath      string
	MountPath   string
	Content     string
	Chmod       *string
	Chown       *string
	IsDirectory bool
}

// InitScript is one SQL file that the PostgreSQL image runs on first start.
type InitScript struct {
	Filename string
	Content  string
}

// HealthCheck is the timing of the container health check.
type HealthCheck struct {
	Enabled     bool
	Interval    int32
	Timeout     int32
	Retries     int32
	StartPeriod int32
}

// Configuration is the healthcheck block of the Compose file, for a probe
// command, as the PHP HasDatabaseHealthCheck trait builds it.
func (h HealthCheck) Configuration(test []any) OrderedMap {
	return OrderedMap{
		{Key: "test", Value: test},
		{Key: "interval", Value: fmt.Sprintf("%ds", h.Interval)},
		{Key: "timeout", Value: fmt.Sprintf("%ds", h.Timeout)},
		{Key: "retries", Value: h.Retries},
		{Key: "start_period", Value: fmt.Sprintf("%ds", h.StartPeriod)},
	}
}

// Resource is one standalone database as the start engine sees it. The golden
// adapter builds it from a fixture; PostgresResource builds it from the models.
type Resource struct {
	// Type is the morph name without the namespace, for example
	// "standalone-postgresql". The Compose label and the proxy use it.
	Type string

	// Now is the operation time. It stamps the README and the certificates.
	Now time.Time

	UUID string
	Name string

	Image string

	ProjectName     string
	EnvironmentName string
	Network         string

	Server Server

	PostgresUser     string
	PostgresPassword string
	PostgresDatabase string
	PostgresConf     *string
	PostgresInitdb   *string
	PostgresAuth     *string
	InitScripts      []InitScript

	PortsMappings []string

	LimitsMemory            string
	LimitsMemorySwap        string
	LimitsMemorySwappiness  int32
	LimitsMemoryReservation string
	LimitsCpus              string
	LimitsCpuset            *string
	LimitsCpuShares         int32

	HealthCheck HealthCheck

	EnableSSL bool
	// CurrentCertificate is the certificate that the database already has. A
	// start without one generates a new certificate.
	CurrentCertificate *Certificate
	// CACertificate signs the database certificate and is written to the
	// shared CA file on the server.
	CACertificate *Certificate

	// EnvironmentVariables are the variables of the resource, without the
	// defaults that Coolify adds.
	EnvironmentVariables []Variable
	// IncludeCoolifyDefaultVariables turns the COOLIFY_* variables on.
	IncludeCoolifyDefaultVariables bool

	PersistentStorages []PersistentStorage
	FileStorages       []FileStorage

	CustomDockerRunOptions *string

	IsPublic          bool
	PublicPort        *int32
	PublicPortTimeout *int32
}

// ConfigurationDir is the directory of this database on the server.
func (r Resource) ConfigurationDir() string {
	return DatabaseConfigurationDir + "/" + r.UUID
}

// HealthCheckPortArguments returns the port that an engine configuration
// names, such as ["-p", "5433"], or nothing.
func (r Resource) HealthCheckPortArguments(configuration *string, option string) []string {
	if configuration == nil {
		return nil
	}
	matches := e08PortOptionPattern.FindAllStringSubmatch(*configuration, -1)
	if len(matches) == 0 {
		return nil
	}

	return []string{option, matches[len(matches)-1][1]}
}

// Environment builds the `KEY=value` list of the Compose file: the variables
// of the resource, then the PostgreSQL variables, then the Coolify defaults.
// A key that the user defines wins.
func (r Resource) Environment() []string {
	variables := make([]string, 0, len(r.EnvironmentVariables)+10)
	postgresPassword := r.PostgresPassword

	for _, variable := range r.EnvironmentVariables {
		variables = append(variables, variable.Key+"="+e08FormatVariable(variable))
		if variable.Key == "POSTGRES_PASSWORD" {
			postgresPassword = e08FormatVariable(variable)
		}
	}

	if !e08HasKey(variables, "POSTGRES_USER") {
		variables = append(variables, "POSTGRES_USER="+r.PostgresUser)
	}
	if !e08HasKey(variables, "PGUSER") {
		variables = append(variables, "PGUSER="+r.PostgresUser)
	}
	if !e08HasKey(variables, "POSTGRES_PASSWORD") {
		variables = append(variables, "POSTGRES_PASSWORD="+r.PostgresPassword)
	}
	if !e08HasKey(variables, "PGPASSWORD") {
		variables = append(variables, "PGPASSWORD="+postgresPassword)
	}
	if !e08HasKey(variables, "POSTGRES_DB") {
		variables = append(variables, "POSTGRES_DB="+r.PostgresDatabase)
	}
	if r.PostgresInitdb != nil && *r.PostgresInitdb != "" && !e08HasKey(variables, "POSTGRES_INITDB_ARGS") {
		variables = append(variables, "POSTGRES_INITDB_ARGS="+*r.PostgresInitdb)
	}
	if r.PostgresAuth != nil && *r.PostgresAuth != "" && !e08HasKey(variables, "POSTGRES_HOST_AUTH_METHOD") {
		variables = append(variables, "POSTGRES_HOST_AUTH_METHOD="+*r.PostgresAuth)
	}

	return append(variables, r.e08CoolifyVariables(variables)...)
}

// e08CoolifyVariables are the variables that tell a container where it runs. A
// key that the user defines wins.
func (r Resource) e08CoolifyVariables(defined []string) []string {
	if !r.IncludeCoolifyDefaultVariables {
		return nil
	}
	definedKeys := make([]string, 0, len(defined))
	for _, variable := range defined {
		if index := strings.IndexByte(variable, '='); index >= 0 {
			definedKeys = append(definedKeys, variable[:index])
		}
	}
	candidates := OrderedMap{
		{Key: "COOLIFY_RESOURCE_UUID", Value: r.UUID},
		{Key: "COOLIFY_CONTAINER_NAME", Value: r.UUID},
		{Key: "COOLIFY_APP_NAME", Value: r.Name},
		{Key: "COOLIFY_PROJECT_NAME", Value: r.ProjectName},
		{Key: "COOLIFY_ENVIRONMENT_NAME", Value: r.EnvironmentName},
		{Key: "COOLIFY_SERVER_IP", Value: r.Server.IP},
	}
	variables := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		value, isText := candidate.Value.(string)
		if !isText {
			continue
		}
		if e08HasKey(definedKeys, candidate.Key) {
			continue
		}
		variables = append(variables, candidate.Key+"="+e08EscapeDollarSign(value))
	}

	return variables
}

// resolvedPostgresUser is the user that the health check connects as: a
// POSTGRES_USER of the resource wins over the column.
func (r Resource) resolvedPostgresUser() string {
	for _, variable := range r.EnvironmentVariables {
		if variable.Key == "POSTGRES_USER" {
			return e08FormatComposeCommandValue(variable)
		}
	}

	return r.PostgresUser
}

// resolvedPostgresDatabase is the database that the health check probes.
func (r Resource) resolvedPostgresDatabase() string {
	for _, variable := range r.EnvironmentVariables {
		if variable.Key == "POSTGRES_DB" {
			return e08FormatComposeCommandValue(variable)
		}
	}

	return r.PostgresDatabase
}

// e08HasKey reports whether a `KEY=value` list already defines the exact key
// (not only a key or value that contains it).
func e08HasKey(variables []string, key string) bool {
	for _, variable := range variables {
		if index := strings.IndexByte(variable, '='); index >= 0 && variable[:index] == key {
			return true
		}
	}

	return false
}

// e08FormatVariable escapes a value for the environment list of the Compose
// file. Variables saved before exact escaping keep the old escaping.
func e08FormatVariable(variable Variable) string {
	if !variable.UsesLegacyEscaping || e08HasEdgeWhitespace(variable.Value) {
		if variable.AllowsInterpolation {
			return variable.Value
		}

		return e08EscapeDollarSign(variable.Value)
	}

	if variable.IsLiteral || variable.IsMultiline {
		return "'" + variable.Value + "'"
	}

	return e08EscapeEnvVariables(variable.Value)
}

func e08HasEdgeWhitespace(value string) bool {
	return !strings.Contains(value, "\n") && value != strings.TrimSpace(value)
}

// e08FormatComposeCommandValue is the value of a credential that goes directly
// into the Compose file, such as a password in the command or healthcheck. The
// PHP formatComposeFileValue escapes it with the same exact escaping.
func e08FormatComposeCommandValue(variable Variable) string {
	if variable.UsesLegacyEscaping && !e08HasEdgeWhitespace(variable.Value) {
		if variable.IsLiteral || variable.IsMultiline {
			return "'" + variable.Value + "'"
		}

		return e08EscapeEnvVariables(variable.Value)
	}
	if variable.AllowsInterpolation {
		return variable.Value
	}

	return e08EscapeDollarSign(variable.Value)
}

// e08Slug mirrors Str::slug: lowercase, ASCII letters and digits kept, every
// other run of characters becomes one separator.
func e08Slug(value, separator string) string {
	var builder strings.Builder
	pending := false
	for _, char := range strings.ToLower(value) {
		if (char >= 'a' && char <= 'z') || (char >= '0' && char <= '9') || char > 0x7f {
			if pending && builder.Len() > 0 {
				builder.WriteString(separator)
			}
			pending = false
			builder.WriteRune(char)

			continue
		}
		pending = true
	}

	return builder.String()
}
