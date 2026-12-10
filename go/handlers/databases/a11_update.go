package databases

import (
	"context"
	"fmt"
	"net/http"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/models"
)

// A11Update answers PATCH /api/v1/databases/{uuid}: the common and engine
// rules of the PHP update endpoint, then the row change.
func A11Update(r *web.Request) *web.Response {
	teamID, err := a10TeamID(r)
	if err != nil {
		return web.Fail(err)
	}

	input, problem := a10Input(r)
	if problem != nil {
		return problem
	}

	// The base validator runs before the database is looked up.
	if errors := a11UpdateValidation(input); len(errors) > 0 {
		return a11Validation(errors)
	}

	instantDeploy, _ := a11BoolValue(input, "instant_deploy")
	redactValue, redactPresent := a11BoolValue(input, "redact_all_env_values_in_logs")
	includeValue, includePresent := a11BoolValue(input, "include_coolify_default_variables")
	logDrainValue, logDrainPresent := a11BoolValue(input, "is_log_drain_enabled")

	for _, field := range a11RemovedUpdateFields {
		delete(input, field)
	}

	row, found, err := a10DatabaseByUUID(r, r.PathValue("uuid"), teamID)
	if err != nil {
		return web.Fail(err)
	}
	if !found {
		return a11Message(http.StatusNotFound, "Database not found.")
	}
	engine := a11EngineOf(row.DatabaseType)

	if instantDeploy && !a11TokenCanDeploy(r) {
		return a11Message(http.StatusForbidden, "Missing required permissions: deploy")
	}

	if _, present := input["is_public"]; present {
		requested, _ := a11BoolValue(input, "is_public")
		if requested != a11RowIsPublic(row) && !a11TokenCanDeploy(r) {
			return a11DeployForbidden("Making a database public or private starts or stops its proxy on the server, so it needs a token with the deploy permission.")
		}
	}

	if logDrainPresent && logDrainValue {
		server, err := a11ServerOf(r.Context(), row)
		if err != nil {
			return web.Fail(err)
		}
		if server == nil || !a11ServerLogDrainEnabled(server) {
			return a11Validation(map[string]any{
				"is_log_drain_enabled": []string{"Log drain is not enabled on the server. Enable it on the server first."},
			})
		}
	}

	if public, present := a11BoolValue(input, "is_public"); present && public {
		if value, hasPort := input["public_port"]; hasPort {
			if port, ok := a11NumberValue(value); ok && port != 0 {
				used, err := a11PublicPortUsed(r.Context(), row, int32(port))
				if err != nil {
					return web.Fail(err)
				}
				if used {
					return a11Message(http.StatusBadRequest, "Public port already used by another database.")
				}
			}
		}
	}

	// The engine validator replaces the base one, as the PHP switch does.
	engineErrors := map[string]any{}
	engineErrors = a11EngineUpdateValidation(engineErrors, input, engine)
	for _, field := range []string{"postgres_conf", "redis_conf", "keydb_conf", "mariadb_conf", "mongo_conf", "mysql_conf"} {
		if value, present := input[field]; present {
			if _, ok := value.(string); !ok {
				engineErrors[field] = []string{"The " + a11FieldName(field) + " field must be a string."}
			}
		}
		if problem := a11DecodeConf(input, field); problem != nil {
			return problem
		}
	}
	healthErrors := a11HealthErrors(input)
	extra := a11ExtraFields(input, a11AllowedUpdateFields(engine))
	for field := range extra {
		engineErrors[field] = []string{"This field is not allowed."}
	}
	for field, messages := range healthErrors {
		engineErrors[field] = messages
	}
	if len(engineErrors) > 0 {
		return a11Validation(engineErrors)
	}

	values := a11DatabaseValues(input)
	if redactPresent {
		values["redact_all_env_values_in_logs"] = redactValue
	}
	if includePresent {
		values["include_coolify_default_variables"] = includeValue
	}
	if logDrainPresent {
		values["is_log_drain_enabled"] = logDrainValue
	}
	for _, field := range a11EncryptedPasswords {
		if value, present := input[field]; present {
			if text, ok := value.(string); ok {
				values[field] = crypt.NewEncrypted(text)
			}
		}
	}
	if len(values) > 0 {
		if err := a11UpdateRow(r.Context(), row, values); err != nil {
			return web.Fail(err)
		}
	}
	if password, present := input["redis_password"]; present {
		if text, ok := password.(string); ok && text != "" && row.DatabaseType == "standalone-redis" {
			if err := a11SetRuntimeVariable(r.Context(), row, "REDIS_PASSWORD", text); err != nil {
				return web.Fail(err)
			}
		}
	}

	audit.LogRequest(r, "api.database.updated", map[string]any{
		"team_id":        teamID,
		"database_uuid":  row.UUID,
		"database_name":  a11RowName(row),
		"database_type":  row.DatabaseType,
		"changed_fields": a11ChangedFields(input, redactPresent, includePresent, logDrainPresent),
	}, "info")

	return web.JSON(map[string]any{"message": "Database updated."})
}

// a11HealthErrors is the separate health check validator of the PHP endpoint.
func a11HealthErrors(input map[string]any) map[string]any {
	errors := map[string]any{}
	if value, present := input["health_check_enabled"]; present && !a11IsBool(value) {
		errors["health_check_enabled"] = []string{"The health check enabled field must be true or false."}
	}
	for _, field := range []string{"health_check_interval", "health_check_timeout", "health_check_retries"} {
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
	if value, present := input["health_check_start_period"]; present {
		number, ok := a11IntegerValue(value)
		switch {
		case !ok:
			errors["health_check_start_period"] = []string{"The health check start period field must be an integer."}
		case number < 0:
			errors["health_check_start_period"] = []string{"The health check start period field must be at least 0."}
		}
	}

	return errors
}

// a11ExtraFields are the request fields the engine does not accept.
func a11ExtraFields(input map[string]any, allowed []string) map[string]any {
	known := make(map[string]bool, len(allowed))
	for _, field := range allowed {
		known[field] = true
	}
	extra := map[string]any{}
	for field := range input {
		if !known[field] {
			extra[field] = true
		}
	}

	return extra
}

// a11UpdateRow writes the column values on the database model.
func a11UpdateRow(ctx context.Context, row a10Row, values db.Values) error {
	var err error
	switch database := row.Model.(type) {
	case *models.StandalonePostgresql:
		err = models.F14Update(ctx, database, values)
	case *models.StandaloneRedis:
		err = models.F14Update(ctx, database, values)
	case *models.StandaloneMongodb:
		err = models.F14Update(ctx, database, values)
	case *models.StandaloneMysql:
		err = models.F14Update(ctx, database, values)
	case *models.StandaloneMariadb:
		err = models.F14Update(ctx, database, values)
	case *models.StandaloneKeydb:
		err = models.F14Update(ctx, database, values)
	case *models.StandaloneDragonfly:
		err = models.F14Update(ctx, database, values)
	case *models.StandaloneClickhouse:
		err = models.F14Update(ctx, database, values)
	case *models.StandaloneSqlite:
		err = models.F14Update(ctx, database, values)
	default:
		return fmt.Errorf("update database %s: unknown model %T", row.UUID, row.Model)
	}
	if err != nil {
		return fmt.Errorf("update database %s: %w", row.UUID, err)
	}

	return nil
}

// a11SetRuntimeVariable writes a runtime environment variable of a database,
// creating it when the database has none.
func a11SetRuntimeVariable(ctx context.Context, row a10Row, key, value string) error {
	morph := a10MorphOf(row.DatabaseType)
	id := a10IDOf(row.Model)
	existing, err := model.Query[models.EnvironmentVariable]().
		WhereEq("resourceable_type", morph).
		WhereEq("resourceable_id", id).
		WhereEq("key", key).
		First(ctx)
	if err == nil {
		if err := model.Update(ctx, &existing, db.Values{"value": crypt.NewEncrypted(value)}); err != nil {
			return fmt.Errorf("update the variable %s of database %s: %w", key, row.UUID, err)
		}

		return nil
	}
	if !db.IsNotFound(err) {
		return fmt.Errorf("load the variable %s of database %s: %w", key, row.UUID, err)
	}
	variable := &models.EnvironmentVariable{
		Key:              key,
		ResourceableType: &morph,
		ResourceableID:   &id,
	}
	encrypted := crypt.NewEncrypted(value)
	variable.Value = &encrypted
	if err := model.Create(ctx, variable); err != nil {
		return fmt.Errorf("create the variable %s of database %s: %w", key, row.UUID, err)
	}

	return nil
}

// a11RowIsPublic reports whether the database publishes a port.
func a11RowIsPublic(row a10Row) bool {
	switch database := row.Model.(type) {
	case *models.StandalonePostgresql:
		return database.IsPublic
	case *models.StandaloneRedis:
		return database.IsPublic
	case *models.StandaloneMongodb:
		return database.IsPublic
	case *models.StandaloneMysql:
		return database.IsPublic
	case *models.StandaloneMariadb:
		return database.IsPublic
	case *models.StandaloneKeydb:
		return database.IsPublic
	case *models.StandaloneDragonfly:
		return database.IsPublic
	case *models.StandaloneClickhouse:
		return database.IsPublic
	}

	return false
}

// a11RowName is the stored name of the database.
func a11RowName(row a10Row) string {
	switch database := row.Model.(type) {
	case *models.StandalonePostgresql:
		return database.Name
	case *models.StandaloneRedis:
		return database.Name
	case *models.StandaloneMongodb:
		return database.Name
	case *models.StandaloneMysql:
		return database.Name
	case *models.StandaloneMariadb:
		return database.Name
	case *models.StandaloneKeydb:
		return database.Name
	case *models.StandaloneDragonfly:
		return database.Name
	case *models.StandaloneClickhouse:
		return database.Name
	case *models.StandaloneSqlite:
		return database.Name
	}

	return ""
}

// a11RowStatus is the stored status of the database.
func a11RowStatus(row a10Row) string {
	switch database := row.Model.(type) {
	case *models.StandalonePostgresql:
		return database.Status
	case *models.StandaloneRedis:
		return database.Status
	case *models.StandaloneMongodb:
		return database.Status
	case *models.StandaloneMysql:
		return database.Status
	case *models.StandaloneMariadb:
		return database.Status
	case *models.StandaloneKeydb:
		return database.Status
	case *models.StandaloneDragonfly:
		return database.Status
	case *models.StandaloneClickhouse:
		return database.Status
	case *models.StandaloneSqlite:
		return database.Status
	}

	return ""
}

// a11PublicPortUsed reports whether another database on the server publishes
// the port, excluding the database id the way PHP does.
func a11PublicPortUsed(ctx context.Context, row a10Row, port int32) (bool, error) {
	server, err := a11ServerOf(ctx, row)
	if err != nil || server == nil {
		return false, err
	}
	destinations, err := a10Destinations(ctx, server.ID)
	if err != nil {
		return false, err
	}
	ids := make([]int64, 0, len(destinations))
	for _, destination := range destinations {
		ids = append(ids, destination.ID)
	}
	if len(ids) == 0 {
		return false, nil
	}
	id := a10IDOf(row.Model)
	queries := []func(context.Context) (bool, error){
		func(ctx context.Context) (bool, error) {
			return model.Query[models.StandalonePostgresql]().WhereIn("destination_id", ids).
				WhereEq("public_port", port).WhereEq("is_public", true).WhereNe("id", id).
				WhereNull("deleted_at").Exists(ctx)
		},
		func(ctx context.Context) (bool, error) {
			return model.Query[models.StandaloneMysql]().WhereIn("destination_id", ids).
				WhereEq("public_port", port).WhereEq("is_public", true).WhereNe("id", id).
				WhereNull("deleted_at").Exists(ctx)
		},
		func(ctx context.Context) (bool, error) {
			return model.Query[models.StandaloneMariadb]().WhereIn("destination_id", ids).
				WhereEq("public_port", port).WhereEq("is_public", true).WhereNe("id", id).
				WhereNull("deleted_at").Exists(ctx)
		},
		func(ctx context.Context) (bool, error) {
			return model.Query[models.StandaloneMongodb]().WhereIn("destination_id", ids).
				WhereEq("public_port", port).WhereEq("is_public", true).WhereNe("id", id).
				WhereNull("deleted_at").Exists(ctx)
		},
		func(ctx context.Context) (bool, error) {
			return model.Query[models.StandaloneRedis]().WhereIn("destination_id", ids).
				WhereEq("public_port", port).WhereEq("is_public", true).WhereNe("id", id).
				WhereNull("deleted_at").Exists(ctx)
		},
		func(ctx context.Context) (bool, error) {
			return model.Query[models.StandaloneKeydb]().WhereIn("destination_id", ids).
				WhereEq("public_port", port).WhereEq("is_public", true).WhereNe("id", id).
				WhereNull("deleted_at").Exists(ctx)
		},
		func(ctx context.Context) (bool, error) {
			return model.Query[models.StandaloneDragonfly]().WhereIn("destination_id", ids).
				WhereEq("public_port", port).WhereEq("is_public", true).WhereNe("id", id).
				WhereNull("deleted_at").Exists(ctx)
		},
		func(ctx context.Context) (bool, error) {
			return model.Query[models.StandaloneClickhouse]().WhereIn("destination_id", ids).
				WhereEq("public_port", port).WhereEq("is_public", true).WhereNe("id", id).
				WhereNull("deleted_at").Exists(ctx)
		},
	}
	for _, query := range queries {
		used, err := query(ctx)
		if err != nil {
			return false, fmt.Errorf("check the public port %d: %w", port, err)
		}
		if used {
			return true, nil
		}
	}

	return false, nil
}

// a11ServerLogDrainEnabled reports whether the server sends its logs to a
// drain, as Server::isLogDrainEnabled() does.
func a11ServerLogDrainEnabled(server *models.Server) bool {
	if server.Settings == nil {
		return false
	}
	settings := server.Settings

	return settings.IsLogdrainNewrelicEnabled || settings.IsLogdrainAxiomEnabled ||
		settings.IsLogdrainCustomEnabled || settings.IsLogdrainCloudwatchEnabled
}

// a11ChangedFields lists the request fields that the audit event records.
func a11ChangedFields(input map[string]any, redact, include, logDrain bool) []string {
	fields := make([]string, 0, len(input)+3)
	for field := range input {
		fields = append(fields, field)
	}
	if redact {
		fields = append(fields, "redact_all_env_values_in_logs")
	}
	if include {
		fields = append(fields, "include_coolify_default_variables")
	}
	if logDrain {
		fields = append(fields, "is_log_drain_enabled")
	}

	return fields
}
