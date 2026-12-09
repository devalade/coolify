package database

import "strings"

// MysqlResource is one standalone MySQL database as the start engine sees it.
// It embeds the shared database resource of E-08 and adds the credentials and
// the configuration file of the MySQL image.
type MysqlResource struct {
	Resource

	MysqlRootPassword string
	MysqlUser         string
	MysqlDatabase     string
	MysqlPassword     string
	MysqlConf         *string
}

// MariadbResource is one standalone MariaDB database as the start engine sees
// it.
type MariadbResource struct {
	Resource

	MariadbRootPassword string
	MariadbUser         string
	MariadbDatabase     string
	MariadbPassword     string
	MariadbConf         *string
}

// Environment builds the `KEY=value` list of a MySQL Compose file: the
// variables of the resource, then the MySQL variables, then the Coolify
// defaults. A key that the user defines wins. The root password that the
// health check uses is escaped as a Compose file value, as the PHP
// generate_environment_variables does.
func (r MysqlResource) Environment() []string {
	variables := make([]string, 0, len(r.EnvironmentVariables)+10)

	for _, variable := range r.EnvironmentVariables {
		variables = append(variables, variable.Key+"="+e08FormatVariable(variable))
	}

	if !e08HasKey(variables, "MYSQL_ROOT_PASSWORD") {
		variables = append(variables, "MYSQL_ROOT_PASSWORD="+r.MysqlRootPassword)
	}
	if !e08HasKey(variables, "MYSQL_DATABASE") {
		variables = append(variables, "MYSQL_DATABASE="+r.MysqlDatabase)
	}
	if !e08HasKey(variables, "MYSQL_USER") {
		variables = append(variables, "MYSQL_USER="+r.MysqlUser)
	}
	if !e08HasKey(variables, "MYSQL_PASSWORD") {
		variables = append(variables, "MYSQL_PASSWORD="+r.MysqlPassword)
	}

	return append(variables, e09CoolifyVariables(r.Resource, variables)...)
}

// healthCheckRootPassword is the root password in the health check. It is the
// value of a MYSQL_ROOT_PASSWORD environment variable, escaped as a Compose
// file value, or the column.
func (r MysqlResource) healthCheckRootPassword() string {
	for _, variable := range r.EnvironmentVariables {
		if variable.Key == "MYSQL_ROOT_PASSWORD" {
			return e08FormatComposeCommandValue(variable)
		}
	}

	return r.MysqlRootPassword
}

// Environment builds the `KEY=value` list of a MariaDB Compose file. The PHP
// StartMariadb pushes the resolved value as it is, without the exact escaping
// of the environment variables.
func (r MariadbResource) Environment() []string {
	variables := make([]string, 0, len(r.EnvironmentVariables)+10)

	for _, variable := range r.EnvironmentVariables {
		variables = append(variables, variable.Key+"="+variable.Value)
	}

	if !e08HasKey(variables, "MARIADB_ROOT_PASSWORD") {
		variables = append(variables, "MARIADB_ROOT_PASSWORD="+r.MariadbRootPassword)
	}
	if !e08HasKey(variables, "MARIADB_DATABASE") {
		variables = append(variables, "MARIADB_DATABASE="+r.MariadbDatabase)
	}
	if !e08HasKey(variables, "MARIADB_USER") {
		variables = append(variables, "MARIADB_USER="+r.MariadbUser)
	}
	if !e08HasKey(variables, "MARIADB_PASSWORD") {
		variables = append(variables, "MARIADB_PASSWORD="+r.MariadbPassword)
	}

	return append(variables, e09CoolifyVariables(r.Resource, variables)...)
}

// e09MySQLCertsMountPath is the directory of the MySQL and MariaDB server
// certificates inside the container.
const e09MySQLCertsMountPath = "/etc/mysql/certs"

// e09CustomConfigMountPath is where the image reads a custom configuration.
const e09CustomConfigMountPath = "/etc/mysql/conf.d/custom-config.cnf"

// e09CoolifyVariables are the variables that tell a container where it runs.
// The resource UUID and the container name are always added; the other four
// follow include_coolify_default_variables and skip a null value. A key that
// the user defines wins, as the PHP addCoolifyEnvironmentVariables does.
func e09CoolifyVariables(r Resource, defined []string) []string {
	definedKeys := e09DefinedKeys(defined)

	candidates := OrderedMap{
		{Key: "COOLIFY_RESOURCE_UUID", Value: r.UUID},
		{Key: "COOLIFY_CONTAINER_NAME", Value: r.UUID},
	}
	if r.IncludeCoolifyDefaultVariables {
		defaults := OrderedMap{
			{Key: "COOLIFY_APP_NAME", Value: r.Name},
			{Key: "COOLIFY_PROJECT_NAME", Value: r.ProjectName},
			{Key: "COOLIFY_ENVIRONMENT_NAME", Value: r.EnvironmentName},
			{Key: "COOLIFY_SERVER_IP", Value: r.Server.IP},
		}
		for _, candidate := range defaults {
			if value, isText := candidate.Value.(string); isText && value != "" {
				candidates = append(candidates, candidate)
			}
		}
	}

	variables := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		value, isText := candidate.Value.(string)
		if !isText || e09HasKey(definedKeys, candidate.Key) {
			continue
		}
		variables = append(variables, candidate.Key+"="+e08EscapeDollarSign(value))
	}

	return variables
}

// e09DefinedKeys is the key of every `KEY=value` entry.
func e09DefinedKeys(variables []string) []string {
	keys := make([]string, 0, len(variables))
	for _, variable := range variables {
		if index := strings.IndexByte(variable, '='); index >= 0 {
			keys = append(keys, variable[:index])
		}
	}

	return keys
}

func e09HasKey(keys []string, key string) bool {
	for _, existing := range keys {
		if existing == key {
			return true
		}
	}

	return false
}
