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

// StandaloneMariadb is a MariaDB database that Coolify runs in its own
// container. MariaDB has no SSL columns of its own, so the connection URL never
// carries TLS parameters.
type StandaloneMariadb struct {
	ID                             int64                   `json:"id"`
	UUID                           string                  `json:"uuid"`
	Name                           string                  `json:"name"`
	Description                    *string                 `json:"description"`
	MariadbRootPassword            crypt.Encrypted[string] `json:"-"`
	MariadbUser                    string                  `json:"mariadb_user" db:",default"`
	MariadbPassword                crypt.Encrypted[string] `json:"-"`
	MariadbDatabase                string                  `json:"mariadb_database" db:",default"`
	MariadbConf                    *string                 `json:"-"`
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
	IsLogDrainEnabled              bool                    `json:"is_log_drain_enabled" db:",default"`
	DeletedAt                      *time.Time              `json:"deleted_at"`
	ConfigHash                     *string                 `json:"config_hash"`
	CustomDockerRunOptions         *string                 `json:"-"`
	LastOnlineAt                   time.Time               `json:"last_online_at" db:",default"`
	EnableSSL                      bool                    `json:"enable_ssl" db:",default"`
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
func (d *StandaloneMariadb) Creating(ctx context.Context) error {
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
func (d *StandaloneMariadb) Updating(ctx context.Context, values db.Values) error {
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

// Trashed reports whether the database is soft-deleted.
func (d *StandaloneMariadb) Trashed() bool {
	return d.DeletedAt != nil
}

// Type is the resource type that the API and audits report.
func (d *StandaloneMariadb) Type() string {
	return "standalone-mariadb"
}

// IsRunning reports whether the stored status names a running container.
func (d *StandaloneMariadb) IsRunning() bool {
	return strings.Contains(d.Status, "running")
}

// IsExited reports whether the container has exited.
func (d *StandaloneMariadb) IsExited() bool {
	return strings.HasPrefix(d.Status, "exited")
}

// StatusWithHealth returns the stored status with the health part that the PHP
// accessor appends.
func (d *StandaloneMariadb) StatusWithHealth() string {
	return m07StatusWithHealth(d.Status)
}

// PortsMappingsArray returns the published port mappings, or an empty list.
func (d *StandaloneMariadb) PortsMappingsArray() []string {
	return m07PortsMappingsArray(d.PortsMappings)
}

// InternalDBURL is the URL that a resource on the same Docker network uses to
// reach the database.
func (d *StandaloneMariadb) InternalDBURL() string {
	return "mysql://" + m07URLEncode(d.MariadbUser) + ":" + m07URLEncode(d.MariadbPassword.Value) +
		"@" + d.UUID + ":3306/" + d.MariadbDatabase
}

// ExternalDBURL is the URL for a client outside the Docker network, or nil
// when the database is private or its server has no address.
func (d *StandaloneMariadb) ExternalDBURL(serverHost *string) *string {
	if !d.IsPublic || d.PublicPort == nil || *d.PublicPort == 0 {
		return nil
	}
	host := m07ExternalDBURLHost(serverHost)
	if host == nil {
		return nil
	}
	url := "mysql://" + m07URLEncode(d.MariadbUser) + ":" + m07URLEncode(d.MariadbPassword.Value) +
		"@" + *host + ":" + strconv.Itoa(int(*d.PublicPort)) + "/" + d.MariadbDatabase

	return &url
}

// ServerStatus reports whether the server of the destination can host a
// running resource.
func (d *StandaloneMariadb) ServerStatus(server *Server) bool {
	return server != nil && server.IsFunctional()
}

// Project returns the project of the environment, when the environment is
// loaded.
func (d *StandaloneMariadb) Project() *Project {
	if d.Environment == nil {
		return nil
	}

	return d.Environment.Project
}

// Team returns the team that owns the database, when the environment is
// loaded.
func (d *StandaloneMariadb) Team() *Team {
	if project := d.Project(); project != nil {
		return project.Team
	}

	return nil
}

// HealthCheck is the health check timing of the database.
func (d *StandaloneMariadb) HealthCheck() StandaloneDatabaseHealthCheck {
	return StandaloneDatabaseHealthCheck{
		Enabled:     d.HealthCheckEnabled,
		Interval:    d.HealthCheckInterval,
		Timeout:     d.HealthCheckTimeout,
		Retries:     d.HealthCheckRetries,
		StartPeriod: d.HealthCheckStartPeriod,
	}
}

// IsHealthcheckEnabled reports whether a start adds the health check.
func (d *StandaloneMariadb) IsHealthcheckEnabled() bool {
	return d.HealthCheckEnabled
}

// ConfigurationHash is the hash of the settings that a start applies. The
// environment values are passed in because their rows belong to M-06.
func (d *StandaloneMariadb) ConfigurationHash(environmentValues []string) string {
	return m07ConfigurationHash(
		d.Image,
		m07StringValue(d.PortsMappings),
		m07StringValue(d.MariadbConf),
		d.HealthCheck().Hash(),
		m07EnvironmentValuesHash(environmentValues),
	)
}

// IsConfigurationChanged reports whether the configuration differs from the
// one of the last start. With save it stores the new hash.
func (d *StandaloneMariadb) IsConfigurationChanged(ctx context.Context, environmentValues []string, save bool) (bool, error) {
	hash := d.ConfigurationHash(environmentValues)
	if d.ConfigHash != nil && *d.ConfigHash == hash {
		return false, nil
	}
	if save {
		if err := m07StoreConfigurationHash(ctx, "standalone_mariadbs", d.ID, hash); err != nil {
			return false, err
		}
		d.ConfigHash = &hash
	}

	return true, nil
}

// RedactsAllEnvValuesInLogs reports whether the logs hide every environment
// value, not only the locked ones.
func (d *StandaloneMariadb) RedactsAllEnvValuesInLogs() bool {
	return d.RedactAllEnvValuesInLogs
}

// IsBackupSolutionAvailable reports whether Coolify can back up the database.
func (d *StandaloneMariadb) IsBackupSolutionAvailable() bool {
	return true
}

// MariadbDatabasesOfTeam lists a team's MariaDB databases by name, the way the
// PHP ownedByCurrentTeam scope does: soft-deleted rows are left out.
func MariadbDatabasesOfTeam(teamID int64) func(*model.Builder[StandaloneMariadb]) *model.Builder[StandaloneMariadb] {
	return func(databases *model.Builder[StandaloneMariadb]) *model.Builder[StandaloneMariadb] {
		return StandaloneDatabasesNotDeleted(databases.WhereHas("environment", m07EnvironmentOfTeam(teamID))).OrderBy("name")
	}
}
