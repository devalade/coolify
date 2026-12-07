package models

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"
)

// StandaloneDatabaseHealthCheck is the health check timing of a standalone
// database. The probe command belongs to the engine, so only the timing is
// shared between the database models.
type StandaloneDatabaseHealthCheck struct {
	Enabled     bool
	Interval    int32
	Timeout     int32
	Retries     int32
	StartPeriod int32
}

// Configuration builds the Docker Compose healthcheck block for a probe
// command, as the PHP HasDatabaseHealthCheck trait does.
func (h StandaloneDatabaseHealthCheck) Configuration(test []string) map[string]any {
	return map[string]any{
		"test":         test,
		"interval":     strconv.Itoa(int(h.Interval)) + "s",
		"timeout":      strconv.Itoa(int(h.Timeout)) + "s",
		"retries":      h.Retries,
		"start_period": strconv.Itoa(int(h.StartPeriod)) + "s",
	}
}

// Hash is the part that the health check contributes to the configuration
// hash of a database.
func (h StandaloneDatabaseHealthCheck) Hash() string {
	enabled := "0"
	if h.Enabled {
		enabled = "1"
	}

	return strings.Join([]string{
		enabled,
		strconv.Itoa(int(h.Interval)),
		strconv.Itoa(int(h.Timeout)),
		strconv.Itoa(int(h.Retries)),
		strconv.Itoa(int(h.StartPeriod)),
	}, "|")
}

// PortArguments returns the port argument that the engine configuration names,
// such as ["-p", "5433"], or an empty list when it names no port.
func (h StandaloneDatabaseHealthCheck) PortArguments(configuration *string, option string) []string {
	if configuration == nil {
		return nil
	}
	matches := m07PortOptionPattern.FindAllStringSubmatch(*configuration, -1)
	if len(matches) == 0 {
		return nil
	}

	return []string{option, matches[len(matches)-1][1]}
}

// m07PortOptionPattern matches a "port=", "port:" or "port " line of an engine
// configuration, as the PHP healthCheckPortArguments trait does.
var m07PortOptionPattern = regexp.MustCompile(`(?mi)^\s*port\s*[=:\s]\s*["']?(\d+)`)

// m07StatusWithHealth returns the "status:health" value that the PHP status
// accessor and mutator build. A value without a health part counts as
// unhealthy.
func m07StatusWithHealth(value string) string {
	status, health := value, "unhealthy"
	if index := strings.Index(value, "("); index >= 0 {
		status = strings.TrimSpace(value[:index])
		rest := value[index+1:]
		if end := strings.Index(rest, ")"); end >= 0 {
			rest = rest[:end]
		}
		health = strings.TrimSpace(rest)
	} else if index := strings.Index(value, ":"); index >= 0 {
		status = strings.TrimSpace(value[:index])
		health = strings.TrimSpace(value[index+1:])
	}

	return status + ":" + health
}

// m07PortsMappings turns an empty mapping into NULL, as the PHP setter does.
func m07PortsMappings(value *string) *string {
	if value == nil || *value == "" {
		return nil
	}

	return value
}

// m07PortsMappingsValue turns an empty mapping sent through db.Values into
// NULL.
func m07PortsMappingsValue(value any) any {
	if text, ok := value.(string); ok && text == "" {
		return nil
	}

	return value
}

// m07PortsMappingsArray splits the stored mappings into the list the PHP
// accessor returns.
func m07PortsMappingsArray(value *string) []string {
	if value == nil {
		return []string{}
	}

	return strings.Split(*value, ",")
}

// m07StringValue returns the string behind an optional column.
func m07StringValue(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

// m07URLEncode encodes a value the way PHP rawurlencode does in connection
// URLs: spaces become %20 and only RFC 3986 unreserved characters stay.
func m07URLEncode(value string) string {
	var encoded strings.Builder
	encoded.Grow(len(value))
	for i := 0; i < len(value); i++ {
		char := value[i]
		if ('A' <= char && char <= 'Z') || ('a' <= char && char <= 'z') ||
			('0' <= char && char <= '9') || char == '-' || char == '_' || char == '.' || char == '~' {
			encoded.WriteByte(char)

			continue
		}
		encoded.WriteString("%")
		encoded.WriteString(strings.ToUpper(hex.EncodeToString([]byte{char})))
	}

	return encoded.String()
}

// m07ExternalDBURLHost formats the address of a server for a connection URL,
// and returns nil when the server has no address.
func m07ExternalDBURLHost(serverHost *string) *string {
	if serverHost == nil || *serverHost == "" {
		return nil
	}
	host := hostForURL(NormalizeServerIP(*serverHost))

	return &host
}

// m07VersionAtLeast reports whether a version tag such as "9-alpine" is at
// least minimum, as PHP version_compare does for the Redis URL.
func m07VersionAtLeast(version, minimum string) bool {
	first, second := m07NumericVersionParts(version), m07NumericVersionParts(minimum)
	for i := 0; i < len(first) || i < len(second); i++ {
		var left, right int
		if i < len(first) {
			left = first[i]
		}
		if i < len(second) {
			right = second[i]
		}
		if left != right {
			return left > right
		}
	}

	return true
}

// m07NumericVersionParts returns the numeric parts of a version tag, so that
// "7.2-alpine" reads as 7, 2 and "latest" as no parts.
func m07NumericVersionParts(version string) []int {
	fields := strings.FieldsFunc(version, func(char rune) bool {
		return char < '0' || char > '9'
	})
	parts := make([]int, 0, len(fields))
	for _, field := range fields {
		part, err := strconv.Atoi(field)
		if err != nil {
			continue
		}
		parts = append(parts, part)
	}

	return parts
}

// m07ConfigurationHash hashes the settings that a database start applies.
func m07ConfigurationHash(parts ...string) string {
	sum := md5.Sum([]byte(strings.Join(parts, "\n")))

	return hex.EncodeToString(sum[:])
}

// m07EnvironmentValuesHash orders the values of a database's environment
// variables, so that a start compares the values and not their order. Only its
// stability matters: the PHP hash serializes a sorted model collection, so the
// two digests can differ for the same values, and each stack reports one
// changed configuration after a cutover.
func m07EnvironmentValuesHash(values []string) string {
	ordered := slices.Clone(values)
	slices.Sort(ordered)

	wrapped := make([]map[string]string, 0, len(ordered))
	for _, value := range ordered {
		wrapped = append(wrapped, map[string]string{"value": value})
	}
	encoded, err := json.Marshal(wrapped)
	if err != nil {
		return ""
	}

	return string(encoded)
}

// m07StoreConfigurationHash writes the hash of the configuration that a
// database last started with.
func m07StoreConfigurationHash(ctx context.Context, table string, id int64, hash string) error {
	if _, err := db.Table(table).WhereEq("id", id).Update(ctx, db.Values{"config_hash": hash}); err != nil {
		return fmt.Errorf("store the configuration hash of %s %d: %w", table, id, err)
	}

	return nil
}

// m07EnvironmentOfTeam keeps the environments whose project belongs to a team.
func m07EnvironmentOfTeam(teamID int64) func(*model.Builder[Environment]) *model.Builder[Environment] {
	return func(environments *model.Builder[Environment]) *model.Builder[Environment] {
		return environments.WhereHas("project", func(projects *model.Builder[Project]) *model.Builder[Project] {
			return projects.WhereEq("team_id", teamID)
		})
	}
}

// StandaloneDatabasesNotDeleted keeps the rows that are not soft-deleted.
// Laravel Go has no soft-delete scope, so every query that lists databases
// applies this one unless it must see trashed rows.
func StandaloneDatabasesNotDeleted[T any](databases *model.Builder[T]) *model.Builder[T] {
	return databases.WhereNull("deleted_at")
}
