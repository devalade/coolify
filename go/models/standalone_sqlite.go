package models

import (
	"context"
	"fmt"
	"path"
	"regexp"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
)

// StandaloneSqliteDataDirectory is the directory that holds the database files
// inside the container.
const StandaloneSqliteDataDirectory = "/var/lib/sqlite"

// m08SqliteDatabasePattern matches the file names a SQLite database accepts,
// as the PHP DATABASES_PATTERN does.
var m08SqliteDatabasePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// StandaloneSqlite is a SQLite database that Coolify runs in its own
// container.
type StandaloneSqlite struct {
	ID                             int64      `json:"id"`
	UUID                           string     `json:"uuid"`
	Name                           string     `json:"name"`
	Description                    *string    `json:"description"`
	SqliteDatabases                string     `json:"sqlite_databases" db:",default"`
	IsLogDrainEnabled              bool       `json:"is_log_drain_enabled" db:",default"`
	IsIncludeTimestamps            bool       `json:"is_include_timestamps" db:",default"`
	DeletedAt                      *time.Time `json:"deleted_at"`
	Status                         string     `json:"status" db:",default"`
	RestartCount                   int32      `json:"restart_count" db:",default"`
	LastRestartAt                  *time.Time `json:"last_restart_at"`
	LastRestartType                *string    `json:"last_restart_type"`
	Image                          string     `json:"image"`
	IsPublic                       bool       `json:"is_public" db:",default"`
	LimitsMemory                   string     `json:"limits_memory" db:",default"`
	LimitsMemorySwap               string     `json:"limits_memory_swap" db:",default"`
	LimitsMemorySwappiness         int32      `json:"limits_memory_swappiness" db:",default"`
	LimitsMemoryReservation        string     `json:"limits_memory_reservation" db:",default"`
	LimitsCpus                     string     `json:"limits_cpus" db:",default"`
	LimitsCpuset                   *string    `json:"limits_cpuset"`
	LimitsCPUShares                int32      `json:"limits_cpu_shares" db:",default"`
	StartedAt                      *time.Time `json:"started_at"`
	DestinationType                string     `json:"destination_type"`
	DestinationID                  int64      `json:"destination_id"`
	EnvironmentID                  *int64     `json:"environment_id"`
	ConfigHash                     *string    `json:"config_hash"`
	CustomDockerRunOptions         *string    `json:"-"`
	HealthCheckEnabled             bool       `json:"health_check_enabled" db:",default"`
	HealthCheckInterval            int32      `json:"health_check_interval" db:",default"`
	HealthCheckTimeout             int32      `json:"health_check_timeout" db:",default"`
	HealthCheckRetries             int32      `json:"health_check_retries" db:",default"`
	HealthCheckStartPeriod         int32      `json:"health_check_start_period" db:",default"`
	CreatedAt                      *time.Time `json:"created_at"`
	UpdatedAt                      *time.Time `json:"updated_at"`
	LastOnlineAt                   time.Time  `json:"last_online_at" db:",default"`
	RedactAllEnvValuesInLogs       bool       `json:"redact_all_env_values_in_logs" db:",default"`
	IncludeCoolifyDefaultVariables bool       `json:"include_coolify_default_variables" db:",default"`

	Environment *Environment `json:"environment,omitzero" model:"belongs_to"`
}

// Creating gives the row its public id, applies the PHP setters, and stamps
// last_online_at when the status is set, as the PHP saving hook does.
func (d *StandaloneSqlite) Creating(ctx context.Context) error {
	d.UUID = ensurePublicID(d.UUID)
	d.Name = stripTags(d.Name)
	d.Description = stripTagsPointer(d.Description)
	if d.Status != "" {
		d.Status = m07StatusWithHealth(d.Status)
		d.LastOnlineAt = date.Now(ctx)
	}

	return nil
}

// Updating applies the PHP setters to the values a caller writes.
func (d *StandaloneSqlite) Updating(ctx context.Context, values db.Values) error {
	sanitizeNameValues(values, nil)
	sanitizeDescriptionValues(values)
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
func (d *StandaloneSqlite) Trashed() bool {
	return d.DeletedAt != nil
}

// Type is the resource type that the API and audits report.
func (d *StandaloneSqlite) Type() string {
	return "standalone-sqlite"
}

// IsRunning reports whether the stored status names a running container.
func (d *StandaloneSqlite) IsRunning() bool {
	return strings.Contains(d.Status, "running")
}

// IsExited reports whether the container has exited.
func (d *StandaloneSqlite) IsExited() bool {
	return strings.HasPrefix(d.Status, "exited")
}

// StatusWithHealth returns the stored status with the health part that the PHP
// accessor appends.
func (d *StandaloneSqlite) StatusWithHealth() string {
	return m07StatusWithHealth(d.Status)
}

// DatabaseFiles is the list of configured file names, in their configured
// order. Entries that are not a plain file name are left out.
func (d *StandaloneSqlite) DatabaseFiles() []string {
	files := make([]string, 0, 1)
	for _, file := range strings.Split(d.SqliteDatabases, ",") {
		file = strings.TrimSpace(file)
		if file == "" || !m08SqliteDatabasePattern.MatchString(file) {
			continue
		}
		files = append(files, file)
	}

	return files
}

// DatabaseFilePath is the absolute path of one of the database's own files, or
// of the first file when file is nil.
func (d *StandaloneSqlite) DatabaseFilePath(file *string) (string, error) {
	files := d.DatabaseFiles()
	chosen := ""
	if file != nil {
		chosen = *file
	} else if len(files) > 0 {
		chosen = files[0]
	}

	for _, candidate := range files {
		if chosen != "" && candidate == chosen {
			return StandaloneSqliteDataDirectory + "/" + chosen, nil
		}
	}

	return "", fmt.Errorf("the SQLite database file %q is not one of the files of this database", chosen)
}

// DefaultRestoreFile is the file that a restore writes into when the backup
// name does not name one: the file whose name the backup carries, else the
// first configured file, else nil.
func (d *StandaloneSqlite) DefaultRestoreFile(backupName *string) *string {
	files := d.DatabaseFiles()
	if len(files) == 0 {
		return nil
	}

	name := ""
	if backupName != nil {
		name = path.Base(*backupName)
	}

	var match string
	for _, file := range files {
		if name != file && !strings.HasPrefix(name, file+".") && !strings.HasPrefix(name, "sqlite-backup-"+file+"-") {
			continue
		}
		if len(file) > len(match) {
			match = file
		}
	}
	if match != "" {
		return &match
	}

	return &files[0]
}

// ServerStatus reports whether the server of the destination can host a
// running resource.
func (d *StandaloneSqlite) ServerStatus(server *Server) bool {
	return server != nil && server.IsFunctional()
}

// Project returns the project of the environment, when the environment is
// loaded.
func (d *StandaloneSqlite) Project() *Project {
	if d.Environment == nil {
		return nil
	}

	return d.Environment.Project
}

// Team returns the team that owns the database, when the environment is
// loaded.
func (d *StandaloneSqlite) Team() *Team {
	if project := d.Project(); project != nil {
		return project.Team
	}

	return nil
}

// HealthCheck is the health check timing of the database.
func (d *StandaloneSqlite) HealthCheck() StandaloneDatabaseHealthCheck {
	return StandaloneDatabaseHealthCheck{
		Enabled:     d.HealthCheckEnabled,
		Interval:    d.HealthCheckInterval,
		Timeout:     d.HealthCheckTimeout,
		Retries:     d.HealthCheckRetries,
		StartPeriod: d.HealthCheckStartPeriod,
	}
}

// IsHealthcheckEnabled reports whether a start adds the health check.
func (d *StandaloneSqlite) IsHealthcheckEnabled() bool {
	return d.HealthCheckEnabled
}

// ConfigurationHash is the hash of the settings that a start applies. The
// environment values are passed in because their rows belong to M-06.
func (d *StandaloneSqlite) ConfigurationHash(environmentValues []string) string {
	return m07ConfigurationHash(
		d.Image,
		d.SqliteDatabases,
		d.HealthCheck().Hash(),
		m07EnvironmentValuesHash(environmentValues),
	)
}

// IsConfigurationChanged reports whether the configuration differs from the
// one of the last start. With save it stores the new hash.
func (d *StandaloneSqlite) IsConfigurationChanged(ctx context.Context, environmentValues []string, save bool) (bool, error) {
	hash := d.ConfigurationHash(environmentValues)
	if d.ConfigHash != nil && *d.ConfigHash == hash {
		return false, nil
	}
	if save {
		if err := m07StoreConfigurationHash(ctx, "standalone_sqlites", d.ID, hash); err != nil {
			return false, err
		}
		d.ConfigHash = &hash
	}

	return true, nil
}

// RedactsAllEnvValuesInLogs reports whether the logs hide every environment
// value, not only the locked ones.
func (d *StandaloneSqlite) RedactsAllEnvValuesInLogs() bool {
	return d.RedactAllEnvValuesInLogs
}

// IsBackupSolutionAvailable reports whether Coolify can back up the database.
func (d *StandaloneSqlite) IsBackupSolutionAvailable() bool {
	return true
}

// SqliteDatabasesOfTeam lists a team's SQLite databases by name, the way the
// PHP ownedByCurrentTeam scope does: soft-deleted rows are left out.
func SqliteDatabasesOfTeam(teamID int64) func(*model.Builder[StandaloneSqlite]) *model.Builder[StandaloneSqlite] {
	return func(databases *model.Builder[StandaloneSqlite]) *model.Builder[StandaloneSqlite] {
		return StandaloneDatabasesNotDeleted(databases.WhereHas("environment", m07EnvironmentOfTeam(teamID))).OrderBy("name")
	}
}
