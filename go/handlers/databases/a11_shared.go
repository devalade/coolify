package databases

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/serverchecks"
	"app/middleware"
	"app/models"
)

var (
	a11DescriptionPattern = regexp.MustCompile(`^[\p{L}\p{M}\p{N}\s\-_.,!?()'"+=*@/&]+$`)
	a11PasswordPattern    = regexp.MustCompile(`^[A-Za-z0-9!@#%^*()_+\-=\[\]{}:,.?/~]+$`)
)

// a11CommonUpdateFields are the update fields every engine accepts.
var a11CommonUpdateFields = []string{
	"name", "description", "image", "public_port", "public_port_timeout", "is_public",
	"instant_deploy", "limits_memory", "limits_memory_swap", "limits_memory_swappiness",
	"limits_memory_reservation", "limits_cpus", "limits_cpuset", "limits_cpu_shares",
}

// a11EngineUpdateFields are the update fields that one engine adds.
var a11EngineUpdateFields = map[A10Engine][]string{
	A10Postgresql: {"postgres_user", "postgres_password", "postgres_db", "postgres_initdb_args", "postgres_host_auth_method", "postgres_conf"},
	A10Clickhouse: {"clickhouse_admin_user", "clickhouse_admin_password"},
	A10Dragonfly:  {"dragonfly_password"},
	A10Redis:      {"redis_password", "redis_conf"},
	A10Keydb:      {"keydb_password", "keydb_conf"},
	A10Mariadb:    {"mariadb_conf", "mariadb_root_password", "mariadb_user", "mariadb_password", "mariadb_database"},
	A10Mongodb:    {"mongo_conf", "mongo_initdb_root_username", "mongo_initdb_root_password", "mongo_initdb_database"},
	A10Mysql:      {"mysql_root_password", "mysql_password", "mysql_user", "mysql_database", "mysql_conf"},
	A10Sqlite:     {"sqlite_databases"},
}

// a11HealthUpdateFields are the health check fields of every engine.
var a11HealthUpdateFields = []string{
	"health_check_enabled", "health_check_interval", "health_check_timeout",
	"health_check_retries", "health_check_start_period",
}

// a11RemovedUpdateFields are the fields the controller drops before it reads
// the rest of the request, so a client may send them without a 422.
var a11RemovedUpdateFields = []string{
	"project_uuid", "environment_name", "environment_uuid", "destination_uuid",
	"server_uuid", "type", "domains", "instant_deploy", "github_app_uuid",
	"gitea_app_uuid", "private_key_uuid", "use_build_server", "use_build_secrets",
	"is_static", "is_spa", "is_auto_deploy_enabled", "is_force_https_enabled",
	"is_preview_deployments_enabled", "connect_to_docker_network",
	"force_domain_override", "autogenerate_domain", "is_container_label_escape_enabled",
	"is_preserve_repository_enabled", "include_source_commit_in_build",
	"redact_all_env_values_in_logs", "include_coolify_default_variables", "is_log_drain_enabled",
}

// a11EngineOf is the Engine of a database type.
func a11EngineOf(databaseType string) A10Engine {
	return A10Engine(strings.TrimPrefix(databaseType, "standalone-"))
}

// a11AllowedUpdateFields is the PHP allowedFields list of one engine, with the
// health check fields the controller appends for every engine.
func a11AllowedUpdateFields(engine A10Engine) []string {
	allowed := make([]string, 0, 24)
	if engine != A10Sqlite {
		allowed = append(allowed, a11CommonUpdateFields...)
	} else {
		for _, field := range a11CommonUpdateFields {
			if field == "public_port" || field == "public_port_timeout" || field == "is_public" {
				continue
			}
			allowed = append(allowed, field)
		}
	}
	allowed = append(allowed, a11EngineUpdateFields[engine]...)
	allowed = append(allowed, a11HealthUpdateFields...)

	return allowed
}

// a11ValidCron reports whether a backup frequency is a cron expression or one
// of the names the schedule stores.
func a11ValidCron(frequency string) bool {
	if frequency == "" {
		return false
	}
	if _, ok := serverchecks.ValidCronStrings[frequency]; ok {
		return true
	}
	_, err := serverchecks.ParseCron(frequency)

	return err == nil
}

// a11UpdateValidation is the PHP update validator: the common rules with the
// messages of ValidationPatterns. The engine rules run once the database and
// its engine are known.
func a11UpdateValidation(input map[string]any) map[string]any {
	errors := map[string]any{}

	if value, present := input["name"]; present {
		if name, ok := value.(string); ok {
			errors = a10NameErrors(errors, name)
		} else if value != nil {
			errors["name"] = []string{"The name field must be a string."}
		}
	}
	if value, present := input["description"]; present && value != nil {
		description, ok := value.(string)
		if !ok {
			errors["description"] = []string{"The description field must be a string."}
		} else {
			errors = a11DescriptionErrors(errors, description)
		}
	}
	if value, present := input["image"]; present {
		image, ok := value.(string)
		switch {
		case !ok:
			errors["image"] = []string{"The image field must be a string."}
		case utf8.RuneCountInString(image) > 255:
			errors["image"] = []string{"The image field must not be greater than 255 characters."}
		case image != "" && !a10ValidImage(image):
			errors["image"] = []string{"The image format is invalid. Use image:tag or image@sha256:hash format."}
		}
	}
	if value, present := input["is_public"]; present && !a11IsBool(value) {
		errors["is_public"] = []string{"The is public field must be true or false."}
	}
	if value, present := input["public_port"]; present && value != nil {
		port, ok := a11NumberValue(value)
		switch {
		case !ok:
			errors["public_port"] = []string{"The public port field must be a number."}
		case port < 1024 || port > 65535:
			errors["public_port"] = []string{"The public port field must be between 1024 and 65535."}
		}
	}
	if value, present := input["public_port_timeout"]; present && value != nil {
		timeout, ok := a11IntegerValue(value)
		switch {
		case !ok:
			errors["public_port_timeout"] = []string{"The public port timeout field must be an integer."}
		case timeout < 1:
			errors["public_port_timeout"] = []string{"The public port timeout field must be at least 1."}
		}
	}
	for _, field := range []string{"limits_memory", "limits_memory_swap", "limits_memory_reservation"} {
		if value, present := input[field]; present {
			if _, ok := value.(string); !ok {
				errors[field] = []string{"The " + a11FieldName(field) + " field must be a string."}
			}
		}
	}
	if value, present := input["limits_memory_swappiness"]; present && !a11IsNumber(value) {
		errors["limits_memory_swappiness"] = []string{"The limits memory swappiness field must be a number."}
	}
	if value, present := input["limits_cpus"]; present {
		if cpus, ok := value.(string); !ok {
			errors["limits_cpus"] = []string{"The limits cpus field must be a string."}
		} else if !a10CPULimitPattern.MatchString(cpus) {
			errors["limits_cpus"] = []string{"The limits cpus field format is invalid."}
		}
	}
	if value, present := input["limits_cpuset"]; present && value != nil {
		cpuset, ok := value.(string)
		switch {
		case !ok:
			errors["limits_cpuset"] = []string{"The limits cpuset field must be a string."}
		case cpuset != "" && !a10CPUSetPattern.MatchString(cpuset):
			errors["limits_cpuset"] = []string{"The limits cpuset field format is invalid."}
		}
	}
	if value, present := input["limits_cpu_shares"]; present && !a11IsNumber(value) {
		errors["limits_cpu_shares"] = []string{"The limits cpu shares field must be a number."}
	}
	for _, field := range []string{"instant_deploy", "redact_all_env_values_in_logs", "include_coolify_default_variables", "is_log_drain_enabled"} {
		if value, present := input[field]; present && !a11IsBool(value) {
			errors[field] = []string{"The " + a11FieldName(field) + " field must be true or false."}
		}
	}
	for _, field := range a11HealthUpdateFields {
		switch field {
		case "health_check_enabled":
			if value, present := input[field]; present && !a11IsBool(value) {
				errors[field] = []string{"The health check enabled field must be true or false."}
			}
		case "health_check_start_period":
			if value, present := input[field]; present {
				number, ok := a11IntegerValue(value)
				switch {
				case !ok:
					errors[field] = []string{"The health check start period field must be an integer."}
				case number < 0:
					errors[field] = []string{"The health check start period field must be at least 0."}
				}
			}
		default:
			if value, present := input[field]; present {
				number, ok := a11IntegerValue(value)
				switch {
				case !ok:
					errors[field] = []string{"The " + a11FieldName(field) + " field must be an integer."}
				case number < 1:
					errors[field] = []string{"The " + a11FieldName(field) + " field must be at least 1."}
				}
			}
		}
	}

	return errors
}

// a11EngineUpdateValidation runs the extra validator of one engine.
func a11EngineUpdateValidation(errors map[string]any, input map[string]any, engine A10Engine) map[string]any {
	identifiers := map[A10Engine][]string{
		A10Postgresql: {"postgres_user", "postgres_db"},
		A10Clickhouse: {"clickhouse_admin_user"},
		A10Mariadb:    {"mariadb_user", "mariadb_database"},
		A10Mongodb:    {"mongo_initdb_root_username", "mongo_initdb_database"},
		A10Mysql:      {"mysql_user", "mysql_database"},
	}
	passwords := map[A10Engine][]string{
		A10Postgresql: {"postgres_password"},
		A10Clickhouse: {"clickhouse_admin_password"},
		A10Dragonfly:  {"dragonfly_password"},
		A10Redis:      {"redis_password"},
		A10Keydb:      {"keydb_password"},
		A10Mariadb:    {"mariadb_root_password", "mariadb_password"},
		A10Mongodb:    {"mongo_initdb_root_password"},
		A10Mysql:      {"mysql_root_password", "mysql_password"},
	}
	for _, field := range identifiers[engine] {
		errors = a11IdentifierErrors(errors, input, field)
	}
	for _, field := range passwords[engine] {
		errors = a11PasswordErrors(errors, input, field)
	}
	if value, present := input["sqlite_databases"]; present && engine == A10Sqlite {
		databases, ok := value.(string)
		switch {
		case !ok:
			errors["sqlite_databases"] = []string{"The sqlite databases field must be a string."}
		case utf8.RuneCountInString(databases) > 255:
			errors["sqlite_databases"] = []string{"The sqlite databases field must not be greater than 255 characters."}
		default:
			for _, name := range strings.Split(databases, ",") {
				if name == "" || strings.ContainsAny(name, "/\\") || name == "." || name == ".." {
					errors["sqlite_databases"] = []string{"The sqlite databases field format is invalid."}
					break
				}
			}
		}
	}

	return errors
}

// a11DescriptionErrors applies the description rules.
func a11DescriptionErrors(errors map[string]any, description string) map[string]any {
	if utf8.RuneCountInString(description) > 255 {
		errors["description"] = []string{"The description may not be greater than 255 characters."}

		return errors
	}
	if !a11DescriptionPattern.MatchString(description) {
		errors["description"] = []string{"The description may only contain letters (including Unicode), numbers, spaces, and common punctuation: - _ . , ! ? ( ) ' \" + = * / @ &"}
	}

	return errors
}

// a11IdentifierErrors applies databaseIdentifierRules with nullable set.
func a11IdentifierErrors(errors map[string]any, input map[string]any, field string) map[string]any {
	value, present := input[field]
	if !present || value == nil {
		return errors
	}
	text, ok := value.(string)
	if !ok {
		errors[field] = []string{"The " + a11FieldName(field) + " field must be a string."}

		return errors
	}
	switch {
	case text == "":
		errors[field] = []string{"The " + a11FieldName(field) + " field must be at least 1 character."}
	case utf8.RuneCountInString(text) > 63:
		errors[field] = []string{"The " + a11FieldName(field) + " field must not be greater than 63 characters."}
	case !a10DatabaseIdentifier(text):
		errors[field] = []string{"The " + a11FieldName(field) + " field format is invalid."}
	}

	return errors
}

// a11PasswordErrors applies databasePasswordRules with nullable set.
func a11PasswordErrors(errors map[string]any, input map[string]any, field string) map[string]any {
	value, present := input[field]
	if !present || value == nil {
		return errors
	}
	text, ok := value.(string)
	if !ok {
		errors[field] = []string{"The " + a11FieldName(field) + " field must be a string."}

		return errors
	}
	switch {
	case text == "":
		errors[field] = []string{"The " + a11FieldName(field) + " field must be at least 1 character."}
	case utf8.RuneCountInString(text) > 128:
		errors[field] = []string{"The " + a11FieldName(field) + " field must not be greater than 128 characters."}
	case !a11PasswordPattern.MatchString(text):
		errors[field] = []string{"The " + a11FieldName(field) + " field format is invalid."}
	}

	return errors
}

// a11FieldName is the attribute name Laravel prints in a message.
func a11FieldName(field string) string {
	return strings.ReplaceAll(field, "_", " ")
}

// a11IsBool reports whether a JSON value is a boolean the boolean rule accepts.
func a11IsBool(value any) bool {
	switch typed := value.(type) {
	case bool:
		return true
	case string:
		return typed == "1" || typed == "0" || typed == "true" || typed == "false"
	case float64:
		return typed == 1 || typed == 0
	}

	return false
}

// a11BoolValue reads a boolean field the way $request->boolean() does.
func a11BoolValue(input map[string]any, key string) (bool, bool) {
	value, present := input[key]
	if !present || value == nil {
		return false, false
	}
	switch typed := value.(type) {
	case bool:
		return typed, true
	case string:
		return typed == "1" || typed == "true" || typed == "on" || typed == "yes", true
	case float64:
		return typed != 0, true
	}

	return false, false
}

// a11IsNumber reports whether a JSON value passes the numeric rule.
func a11IsNumber(value any) bool {
	if _, ok := value.(float64); ok {
		return true
	}
	if text, ok := value.(string); ok {
		_, ok = a11ParseNumber(text)

		return ok
	}

	return false
}

// a11NumberValue reads a numeric rule value.
func a11NumberValue(value any) (float64, bool) {
	switch typed := value.(type) {
	case float64:
		return typed, true
	case string:
		return a11ParseNumber(typed)
	}

	return 0, false
}

// a11IntegerValue reads an integer rule value.
func a11IntegerValue(value any) (int64, bool) {
	number, ok := a11NumberValue(value)
	if !ok || number != float64(int64(number)) {
		return 0, false
	}

	return int64(number), true
}

// a11ParseNumber parses a numeric string.
func a11ParseNumber(text string) (float64, bool) {
	if text == "" {
		return 0, false
	}
	number, err := strconv.ParseFloat(text, 64)
	if err != nil {
		return 0, false
	}

	return number, true
}

// a11DecodeConf decodes a base64 configuration block and rejects the ones PHP
// rejects, mutating input in place.
func a11DecodeConf(input map[string]any, field string) *web.Response {
	value, present := input[field]
	if !present {
		return nil
	}
	text, ok := value.(string)
	if !ok {
		return nil
	}
	decoded, err := base64.StdEncoding.DecodeString(text)
	if err != nil || !utf8.Valid(decoded) {
		return a10ValidationFailed(map[string]any{
			field: []string{"The " + field + " should be base64 encoded."},
		})
	}
	input[field] = string(decoded)

	return nil
}

// a11DatabaseValues converts the update fields of a request into the column
// values of the engine.
func a11DatabaseValues(input map[string]any) db.Values {
	values := db.Values{}
	for _, field := range []string{
		"name", "image", "limits_memory", "limits_memory_swap", "limits_memory_reservation",
		"limits_cpus", "postgres_user", "postgres_db", "postgres_initdb_args",
		"postgres_host_auth_method", "clickhouse_admin_user", "redis_conf", "keydb_conf",
		"mariadb_conf", "mariadb_user", "mariadb_database", "mongo_conf",
		"mongo_initdb_root_username", "mongo_initdb_database", "mysql_user",
		"mysql_database", "mysql_conf", "sqlite_databases",
	} {
		if value, present := input[field]; present {
			if text, ok := value.(string); ok {
				values[field] = text
			}
		}
	}
	for _, field := range []string{"description", "limits_cpuset", "postgres_conf"} {
		if value, present := input[field]; present {
			if value == nil {
				values[field] = nil
				continue
			}
			if text, ok := value.(string); ok {
				values[field] = text
			}
		}
	}
	for _, field := range []string{"public_port", "public_port_timeout"} {
		if value, present := input[field]; present {
			if value == nil {
				values[field] = nil
				continue
			}
			if number, ok := a11NumberValue(value); ok {
				values[field] = int32(number)
			}
		}
	}
	for _, field := range []string{"limits_memory_swappiness", "limits_cpu_shares", "health_check_interval", "health_check_timeout", "health_check_retries", "health_check_start_period"} {
		if value, present := input[field]; present {
			if number, ok := a11IntegerValue(value); ok {
				values[field] = int32(number)
			}
		}
	}
	for _, field := range []string{"is_public", "health_check_enabled", "redact_all_env_values_in_logs", "include_coolify_default_variables", "is_log_drain_enabled"} {
		if value, present := input[field]; present {
			if flag, ok := a11BoolValue(input, field); ok {
				values[field] = flag
			} else if value == nil {
				values[field] = false
			}
		}
	}

	return values
}

// a11EncryptedPasswords are the update fields that the model stores encrypted.
var a11EncryptedPasswords = []string{
	"postgres_password", "clickhouse_admin_password", "dragonfly_password",
	"keydb_password", "mariadb_root_password", "mariadb_password",
	"mongo_initdb_root_password", "mysql_root_password", "mysql_password",
}

// a11ServerOf loads the server behind a database.
func a11ServerOf(ctx context.Context, row a10Row) (*models.Server, error) {
	var serverID int64
	switch row.DestinationType {
	case "App\\Models\\StandaloneDocker":
		destination, err := model.Query[models.StandaloneDocker]().WhereEq("id", row.DestinationID).First(ctx)
		if db.IsNotFound(err) {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("load destination %d: %w", row.DestinationID, err)
		}
		serverID = destination.ServerID
	case "App\\Models\\SwarmDocker":
		destination, err := model.Query[models.SwarmDocker]().WhereEq("id", row.DestinationID).First(ctx)
		if db.IsNotFound(err) {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("load destination %d: %w", row.DestinationID, err)
		}
		serverID = destination.ServerID
	default:
		return nil, nil
	}

	server, err := model.Query[models.Server]().WhereEq("id", serverID).With("settings").First(ctx)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load server %d: %w", serverID, err)
	}

	return &server, nil
}

// a11Message answers a plain JSON message with a status.
func a11Message(status int, message string) *web.Response {
	return web.JSON(map[string]any{"message": message}).WithStatus(status)
}

// a11Validation answers the PHP 422 body of a failed validator.
func a11Validation(errors map[string]any) *web.Response {
	return a10ValidationFailed(errors)
}

// a11TokenCanDeploy reports whether the token holds the deploy ability, which
// a change that runs on a server needs.
func a11TokenCanDeploy(r *web.Request) bool {
	token := middleware.CurrentAPIToken(r.Context())

	return token != nil && (token.Can("deploy") || token.Can("root"))
}

// a11ServiceUnavailable answers the PHP 403 of the deploy ability.
func a11DeployForbidden(reason string) *web.Response {
	message := "Missing required permissions: deploy"
	if reason != "" {
		message += ". " + reason
	}

	return a11Message(http.StatusForbidden, message)
}

// a11StringValue is a string field with a fallback.
func a11StringValue(input map[string]any, key, fallback string) string {
	if text, ok := input[key].(string); ok && text != "" {
		return text
	}

	return fallback
}

// a11PtrString is a nullable string field.
func a11PtrString(input map[string]any, key string) *string {
	if value, present := input[key]; present {
		if text, ok := value.(string); ok {
			return &text
		}
	}

	return nil
}
