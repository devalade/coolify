package database

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// e11Kind is the engine of a Redis-family database. Redis, KeyDB and Dragonfly
// run the same start, with their own image command, configuration file and
// health check.
type e11Kind string

// The three engines that E-11 starts.
const (
	e11Redis     e11Kind = "redis"
	e11Keydb     e11Kind = "keydb"
	e11Dragonfly e11Kind = "dragonfly"
)

// The morph names of those engines, without the namespace.
const (
	E11RedisType     = "standalone-redis"
	E11KeydbType     = "standalone-keydb"
	E11DragonflyType = "standalone-dragonfly"
)

// E11Variable is one environment variable of a Redis-family database, already
// decrypted. The escaping flags decide how the value is written into the
// Compose file, as the PHP HasSecretManager trait does. Remote secret manager
// references are not substituted yet; the caller passes the resolved value and
// sets FromSecretManager when the value came from one.
type E11Variable struct {
	Key                string
	Value              string
	IsLiteral          bool
	IsMultiline        bool
	UsesLegacyEscaping bool
	FromSecretManager  bool
}

// E11Resource is one standalone Redis, KeyDB or Dragonfly database as the start
// engine sees it. The golden adapter builds it from a fixture; RedisResource,
// KeydbResource and DragonflyResource build it from the models.
type E11Resource struct {
	// Type is the morph name without the namespace, for example
	// "standalone-redis". The Compose label and the proxy use it.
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

	// Conf is the engine configuration file (redis.conf or keydb.conf).
	// Dragonfly has no configuration file, so Conf stays nil for it.
	Conf *string

	// Password is the stored server password. For Redis it is the value of the
	// REDIS_PASSWORD variable; KeyDB and Dragonfly keep it in their column.
	Password string
	// LegacyPasswordQuoting keeps the unquoted v4.3.23 command of a database
	// that was created before passwords were quoted.
	LegacyPasswordQuoting bool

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
	EnvironmentVariables []E11Variable
	// IncludeCoolifyDefaultVariables turns the COOLIFY_* name variables on.
	IncludeCoolifyDefaultVariables bool

	PersistentStorages []PersistentStorage
	FileStorages       []FileStorage

	CustomDockerRunOptions *string

	IsPublic          bool
	PublicPort        *int32
	PublicPortTimeout *int32
}

// e11KindOf maps the morph name of a database to its engine.
func e11KindOf(resourceType string) (e11Kind, error) {
	switch resourceType {
	case E11RedisType:
		return e11Redis, nil
	case E11KeydbType:
		return e11Keydb, nil
	case E11DragonflyType:
		return e11Dragonfly, nil
	}

	return "", fmt.Errorf("unsupported database type: %s", resourceType)
}

// e11ConfigurationDir is the directory of this database on the server.
func e11ConfigurationDir(r E11Resource) string {
	return DatabaseConfigurationDir + "/" + r.UUID
}

// e11CertificateDir is where the engine mounts its TLS certificate.
func e11CertificateDir(kind e11Kind) string {
	return "/etc/" + string(kind) + "/certs"
}

// e11ConfigurationFile is the name and the mount target of the engine
// configuration file. Dragonfly reads its settings from the command only.
func e11ConfigurationFile(kind e11Kind) (string, string) {
	switch kind {
	case e11Keydb:
		return "keydb.conf", "/etc/keydb/keydb.conf"
	case e11Redis:
		return "redis.conf", "/usr/local/etc/redis/redis.conf"
	}

	return "", ""
}

// e11HasConfiguration reports whether the database has a configuration file.
func e11HasConfiguration(r E11Resource, kind e11Kind) bool {
	name, _ := e11ConfigurationFile(kind)

	return name != "" && r.Conf != nil && *r.Conf != ""
}

// e11Environment builds the `KEY=value` list of the Compose file and returns
// the password that the command and the health check use. The list is the
// variables of the resource, then the REDIS_PASSWORD of KeyDB and Dragonfly,
// then the Coolify defaults. A key that the user defines wins.
func e11Environment(r E11Resource, kind e11Kind) ([]string, string, bool) {
	variables := make([]string, 0, len(r.EnvironmentVariables)+8)
	password := r.Password
	passwordFromSecretManager := false
	passwordIndex := e11PasswordVariableIndex(r)

	for index, variable := range r.EnvironmentVariables {
		variables = append(variables, variable.Key+"="+e11EnvironmentValue(variable))
		// A REDIS_PASSWORD variable overrides the stored password, which stays
		// unchanged.
		if index == passwordIndex && variable.Value != "" {
			password = e11ComposeFileValue(variable)
			passwordFromSecretManager = variable.FromSecretManager
		}
	}

	if kind != e11Redis && !e08HasKey(variables, "REDIS_PASSWORD") {
		variables = append(variables, "REDIS_PASSWORD="+r.Password)
	}

	return append(variables, e11CoolifyVariables(r, variables)...), password, passwordFromSecretManager
}

// e11PasswordVariableIndex is the REDIS_PASSWORD variable whose resolved value
// sets the server password, or -1. A database created before passwords were
// quoted keeps its v4.3.23 server password, the stored value as it is, unless
// the variable reads a remote secret.
func e11PasswordVariableIndex(r E11Resource) int {
	for index, variable := range r.EnvironmentVariables {
		if variable.Key != "REDIS_PASSWORD" {
			continue
		}
		if r.LegacyPasswordQuoting && !variable.FromSecretManager {
			return -1
		}

		return index
	}

	return -1
}

// e11CoolifyVariables are the variables that tell a container where it runs. A
// key that the user defines wins. The resource and container names are always
// written, as the PHP addCoolifyEnvironmentVariables does; the name variables
// follow the include_coolify_default_variables setting.
func e11CoolifyVariables(r E11Resource, defined []string) []string {
	definedKeys := make([]string, 0, len(defined))
	for _, variable := range defined {
		if index := strings.IndexByte(variable, '='); index >= 0 {
			definedKeys = append(definedKeys, variable[:index])
		}
	}
	candidates := OrderedMap{
		{Key: "COOLIFY_RESOURCE_UUID", Value: r.UUID},
		{Key: "COOLIFY_CONTAINER_NAME", Value: r.UUID},
	}
	if r.IncludeCoolifyDefaultVariables {
		candidates = append(candidates,
			Entry{Key: "COOLIFY_APP_NAME", Value: r.Name},
			Entry{Key: "COOLIFY_PROJECT_NAME", Value: r.ProjectName},
			Entry{Key: "COOLIFY_ENVIRONMENT_NAME", Value: r.EnvironmentName},
			Entry{Key: "COOLIFY_SERVER_IP", Value: r.Server.IP},
		)
	}
	variables := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		value, isText := candidate.Value.(string)
		if !isText || value == "" {
			continue
		}
		if e08HasKey(definedKeys, candidate.Key) {
			continue
		}
		variables = append(variables, candidate.Key+"="+e08EscapeDollarSign(value))
	}

	return variables
}

// e11EnvironmentValue is the value for an `environment:` entry of the Compose
// file, as the PHP formatEnvironmentVariableValue builds it.
func e11EnvironmentValue(variable E11Variable) string {
	if !e11UsesExactEscaping(variable) {
		return e11LegacyEnvironmentValue(variable)
	}
	if e11AllowsInterpolation(variable) {
		return variable.Value
	}

	return e08EscapeDollarSign(variable.Value)
}

// e11ComposeFileValue is the value of a credential that goes directly into the
// Compose file (command, healthcheck), as the PHP formatComposeFileValue does.
func e11ComposeFileValue(variable E11Variable) string {
	// A REDIS_PASSWORD with exact escaping doubles "$", so Compose does not
	// interpolate the password.
	if e11UsesExactEscaping(variable) {
		return e08EscapeDollarSign(variable.Value)
	}
	if e11AllowsInterpolation(variable) {
		return variable.Value
	}

	return e08EscapeDollarSign(variable.Value)
}

// e11LegacyEnvironmentValue is the escaping used before exact escaping.
func e11LegacyEnvironmentValue(variable E11Variable) string {
	if e11IsJSONObjectOrArray(variable.Value) {
		return variable.Value
	}
	if variable.IsLiteral || variable.IsMultiline {
		return "'" + variable.Value + "'"
	}

	return e08EscapeEnvVariables(variable.Value)
}

// e11UsesExactEscaping mirrors useExactEscaping for a database: a variable
// saved before exact escaping keeps the old escaping, unless the old line would
// lose edge spaces of a single-line value.
func e11UsesExactEscaping(variable E11Variable) bool {
	return !variable.UsesLegacyEscaping || e08HasEdgeWhitespace(variable.Value)
}

// e11AllowsInterpolation reports whether Compose may interpolate `$VAR` in the
// value. Only plain, single-line, non-literal values do.
func e11AllowsInterpolation(variable E11Variable) bool {
	return !e11IsJSONObjectOrArray(variable.Value) &&
		!variable.IsLiteral &&
		!variable.IsMultiline &&
		!variable.FromSecretManager
}

// e11IsJSONObjectOrArray mirrors json_validate() plus the leading character
// check of the PHP escaping: a JSON object or array is written as it is.
func e11IsJSONObjectOrArray(value string) bool {
	trimmed := strings.TrimLeft(value, " \t\n\r\f\v")
	if trimmed == "" || (trimmed[0] != '{' && trimmed[0] != '[') {
		return false
	}

	return json.Valid([]byte(value))
}

// e11PasswordArgument is the password argument of the start command. Docker
// Compose splits the command like a shell, so the password is quoted. A
// database created before that release keeps its unquoted argument when
// quoting would change it, because Compose splits or cuts the old command
// there.
func e11PasswordArgument(r E11Resource, password string, fromSecretManager bool) string {
	keepsUnquoted := r.LegacyPasswordQuoting &&
		!fromSecretManager &&
		strings.ContainsAny(password, "\\'\";&|<> \t\r\n")
	if keepsUnquoted {
		return password
	}

	return e08EscapeShellValue(password)
}

// e11PortArguments returns the port that an engine configuration names, such
// as ["-p", "5433"], or nothing.
func e11PortArguments(configuration *string, option string) []string {
	if configuration == nil {
		return nil
	}
	matches := e08PortOptionPattern.FindAllStringSubmatch(*configuration, -1)
	if len(matches) == 0 {
		return nil
	}

	return []string{option, matches[len(matches)-1][1]}
}

// e11ConfigurationHasRequirePass reports whether a custom configuration sets
// its own password, which the start command and the health check must respect.
func e11ConfigurationHasRequirePass(configuration *string) bool {
	return configuration != nil && strings.Contains(*configuration, "requirepass")
}

// e11Labels are the labels of a standalone database container.
func e11Labels(r E11Resource) []any {
	name := e08Slug(r.Name, "-")

	return []any{
		"coolify.managed=true",
		"coolify.type=database",
		"coolify.databaseUuid=" + r.UUID,
		"coolify.resourceName=" + name,
		"coolify.serviceName=" + name,
		"coolify.projectName=" + e08Slug(r.ProjectName, "-"),
		"coolify.environmentName=" + e08Slug(r.EnvironmentName, "-"),
		"coolify.database.subType=" + r.Type,
	}
}

// e11WithoutCertificateFiles drops the certificate files of a database that
// turned SSL off.
func e11WithoutCertificateFiles(files []FileStorage, kind e11Kind) []FileStorage {
	directory := e11CertificateDir(kind)
	kept := make([]FileStorage, 0, len(files))
	for _, file := range files {
		if file.MountPath == directory+"/server.crt" || file.MountPath == directory+"/server.key" {
			continue
		}
		kept = append(kept, file)
	}

	return kept
}
