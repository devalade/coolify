package models

import (
	"context"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
)

// StandalonePostgresql is a PostgreSQL database that Coolify runs in its own
// container. The row at id 0 is Coolify's own database.
type StandalonePostgresql struct {
	ID                             int64                   `json:"id"`
	UUID                           string                  `json:"uuid"`
	Name                           string                  `json:"name"`
	Description                    *string                 `json:"description"`
	PostgresUser                   string                  `json:"postgres_user" db:",default"`
	PostgresPassword               crypt.Encrypted[string] `json:"-"`
	PostgresDb                     string                  `json:"postgres_db" db:",default"`
	PostgresInitdbArgs             *string                 `json:"postgres_initdb_args"`
	PostgresHostAuthMethod         *string                 `json:"postgres_host_auth_method"`
	InitScripts                    *db.JSON[[]any]         `json:"-"`
	Status                         string                  `json:"status" db:",default"`
	Image                          string                  `json:"image" db:",default"`
	IsPublic                       bool                    `json:"is_public" db:",default"`
	PublicPort                     *int32                  `json:"public_port"`
	PortsMappings                  *string                 `json:"ports_mappings"`
	LimitsMemory                   string                  `json:"limits_memory" db:",default"`
	LimitsMemorySwap               string                  `json:"limits_memory_swap" db:",default"`
	LimitsMemorySwappiness         int32                   `json:"limits_memory_swappiness" db:",default"`
	LimitsMemoryReservation        string                  `json:"limits_memory_reservation" db:",default"`
	LimitsCpus                     string                  `json:"limits_cpus" db:",default"`
	LimitsCpuset                   *string                 `json:"limits_cpuset"`
	LimitsCPUShares                int32                   `json:"limits_cpu_shares" db:",default"`
	StartedAt                      *time.Time              `json:"started_at"`
	DestinationType                string                  `json:"destination_type"`
	DestinationID                  int64                   `json:"destination_id"`
	EnvironmentID                  *int64                  `json:"environment_id"`
	CreatedAt                      *time.Time              `json:"created_at"`
	UpdatedAt                      *time.Time              `json:"updated_at"`
	PostgresConf                   *string                 `json:"-"`
	IsLogDrainEnabled              bool                    `json:"is_log_drain_enabled" db:",default"`
	IsIncludeTimestamps            bool                    `json:"is_include_timestamps" db:",default"`
	DeletedAt                      *time.Time              `json:"deleted_at"`
	ConfigHash                     *string                 `json:"config_hash"`
	CustomDockerRunOptions         *string                 `json:"-"`
	LastOnlineAt                   time.Time               `json:"last_online_at" db:",default"`
	EnableSSL                      bool                    `json:"enable_ssl" db:",default"`
	SSLMode                        string                  `json:"ssl_mode" db:",default"`
	RestartCount                   int32                   `json:"restart_count" db:",default"`
	LastRestartAt                  *time.Time              `json:"last_restart_at"`
	LastRestartType                *string                 `json:"last_restart_type"`
	PublicPortTimeout              *int32                  `json:"public_port_timeout" db:",default"`
	HealthCheckEnabled             bool                    `json:"health_check_enabled" db:",default"`
	HealthCheckInterval            int32                   `json:"health_check_interval" db:",default"`
	HealthCheckTimeout             int32                   `json:"health_check_timeout" db:",default"`
	HealthCheckRetries             int32                   `json:"health_check_retries" db:",default"`
	HealthCheckStartPeriod         int32                   `json:"health_check_start_period" db:",default"`
	RedactAllEnvValuesInLogs       bool                    `json:"redact_all_env_values_in_logs" db:",default"`
	IncludeCoolifyDefaultVariables bool                    `json:"include_coolify_default_variables" db:",default"`

	Environment *Environment `json:"environment,omitzero" model:"belongs_to"`
}

// Creating gives the row its public id, applies the PHP setters, and stamps
// last_online_at when the status is set, as the PHP saving hook does.
func (d *StandalonePostgresql) Creating(ctx context.Context) error {
	d.UUID = ensurePublicID(d.UUID)
	d.Name = stripTags(d.Name)
	d.Description = stripTagsPointer(d.Description)
	d.PortsMappings = m07PortsMappings(d.PortsMappings)
	if d.Status != "" {
		d.Status = m07StatusWithHealth(d.Status)
		d.LastOnlineAt = date.Now(ctx)
	}

	return nil
}

// Updating applies the PHP setters to the values a caller writes.
func (d *StandalonePostgresql) Updating(ctx context.Context, values db.Values) error {
	sanitizeNameValues(values, nil)
	sanitizeDescriptionValues(values)
	if _, ok := values["ports_mappings"]; ok {
		values["ports_mappings"] = m07PortsMappingsValue(values["ports_mappings"])
	}
	if status, ok := values["status"].(string); ok {
		normalized := m07StatusWithHealth(status)
		values["status"] = normalized
		if normalized != d.Status {
			values["last_online_at"] = date.Now(ctx)
		}
	}

	return nil
}

// Trashed reports whether the database is soft-deleted. Laravel Go has no
// automatic soft-delete filter, so a query that lists databases applies
// StandaloneDatabasesNotDeleted.
func (d *StandalonePostgresql) Trashed() bool {
	return d.DeletedAt != nil
}

// Type is the resource type that the API and audits report.
func (d *StandalonePostgresql) Type() string {
	return "standalone-postgresql"
}

// IsInstanceDatabase reports whether this row is Coolify's own database. Users
// can give a database the name "coolify-db", so only the id marks it.
func (d *StandalonePostgresql) IsInstanceDatabase() bool {
	return d.ID == 0
}

// IsRunning reports whether the stored status names a running container.
func (d *StandalonePostgresql) IsRunning() bool {
	return strings.Contains(d.Status, "running")
}

// IsExited reports whether the container has exited.
func (d *StandalonePostgresql) IsExited() bool {
	return strings.HasPrefix(d.Status, "exited")
}

// StatusWithHealth returns the stored status with the health part that the PHP
// accessor appends.
func (d *StandalonePostgresql) StatusWithHealth() string {
	return m07StatusWithHealth(d.Status)
}

// PortsMappingsArray returns the published port mappings, or an empty list.
func (d *StandalonePostgresql) PortsMappingsArray() []string {
	return m07PortsMappingsArray(d.PortsMappings)
}

// InternalDBURL is the URL that a resource on the same Docker network uses to
// reach the database.
func (d *StandalonePostgresql) InternalDBURL() string {
	url := "postgres://" + m07URLEncode(d.PostgresUser) + ":" + m07URLEncode(d.PostgresPassword.Value) +
		"@" + d.UUID + ":5432/" + d.PostgresDb
	if d.EnableSSL {
		url += "?sslmode=" + d.SSLMode
		if d.SSLMode == "verify-ca" || d.SSLMode == "verify-full" {
			url += "&sslrootcert=/etc/ssl/certs/coolify-ca.crt"
		}
	}

	return url
}

// ExternalDBURL is the URL for a client outside the Docker network, or nil
// when the database is private or its server has no address. The destination
// server is passed in because the polymorphic destination relationship
// arrives with the morph map (M-16).
func (d *StandalonePostgresql) ExternalDBURL(serverHost *string) *string {
	if !d.IsPublic || d.PublicPort == nil || *d.PublicPort == 0 {
		return nil
	}
	host := m07ExternalDBURLHost(serverHost)
	if host == nil {
		return nil
	}
	url := "postgres://" + m07URLEncode(d.PostgresUser) + ":" + m07URLEncode(d.PostgresPassword.Value) +
		"@" + *host + ":" + strconv.Itoa(int(*d.PublicPort)) + "/" + d.PostgresDb
	if d.EnableSSL {
		url += "?sslmode=" + d.SSLMode
		if d.SSLMode == "verify-ca" || d.SSLMode == "verify-full" {
			url += "&sslrootcert=/etc/ssl/certs/coolify-ca.crt"
		}
	}

	return &url
}

// ServerStatus reports whether the server of the destination can host a
// running resource.
func (d *StandalonePostgresql) ServerStatus(server *Server) bool {
	return server != nil && server.IsFunctional()
}

// Project returns the project of the environment, when the environment is
// loaded.
func (d *StandalonePostgresql) Project() *Project {
	if d.Environment == nil {
		return nil
	}

	return d.Environment.Project
}

// Team returns the team that owns the database, when the environment is
// loaded. Coolify's own database has no environment: the caller uses the root
// team (id 0) for it.
func (d *StandalonePostgresql) Team() *Team {
	if project := d.Project(); project != nil {
		return project.Team
	}

	return nil
}

// HealthCheck is the health check timing of the database.
func (d *StandalonePostgresql) HealthCheck() StandaloneDatabaseHealthCheck {
	return StandaloneDatabaseHealthCheck{
		Enabled:     d.HealthCheckEnabled,
		Interval:    d.HealthCheckInterval,
		Timeout:     d.HealthCheckTimeout,
		Retries:     d.HealthCheckRetries,
		StartPeriod: d.HealthCheckStartPeriod,
	}
}

// IsHealthcheckEnabled reports whether a start adds the health check.
func (d *StandalonePostgresql) IsHealthcheckEnabled() bool {
	return d.HealthCheckEnabled
}

// ConfigurationHash is the hash of the settings that a start applies. The
// environment values are passed in because their rows belong to M-06.
func (d *StandalonePostgresql) ConfigurationHash(environmentValues []string) string {
	return m07ConfigurationHash(
		d.Image,
		m07StringValue(d.PortsMappings),
		m07StringValue(d.PostgresInitdbArgs),
		m07StringValue(d.PostgresHostAuthMethod),
		d.HealthCheck().Hash(),
		m07EnvironmentValuesHash(environmentValues),
	)
}

// IsConfigurationChanged reports whether the configuration differs from the
// one of the last start. With save it stores the new hash.
func (d *StandalonePostgresql) IsConfigurationChanged(ctx context.Context, environmentValues []string, save bool) (bool, error) {
	hash := d.ConfigurationHash(environmentValues)
	if d.ConfigHash != nil && *d.ConfigHash == hash {
		return false, nil
	}
	if save {
		if err := m07StoreConfigurationHash(ctx, "standalone_postgresqls", d.ID, hash); err != nil {
			return false, err
		}
		d.ConfigHash = &hash
	}

	return true, nil
}

// RedactsAllEnvValuesInLogs reports whether the logs hide every environment
// value, not only the locked ones.
func (d *StandalonePostgresql) RedactsAllEnvValuesInLogs() bool {
	return d.RedactAllEnvValuesInLogs
}

// IsBackupSolutionAvailable reports whether Coolify can back up the database.
func (d *StandalonePostgresql) IsBackupSolutionAvailable() bool {
	return true
}

// PostgresqlDatabasesOfTeam lists a team's PostgreSQL databases by name, the
// way the PHP ownedByCurrentTeam scope does: soft-deleted rows are left out.
func PostgresqlDatabasesOfTeam(teamID int64) func(*model.Builder[StandalonePostgresql]) *model.Builder[StandalonePostgresql] {
	return func(databases *model.Builder[StandalonePostgresql]) *model.Builder[StandalonePostgresql] {
		return StandaloneDatabasesNotDeleted(databases.WhereHas("environment", m07EnvironmentOfTeam(teamID))).OrderBy("name")
	}
}
