package databases

// A-11b: the rest of the databases API. These helpers resolve a database of the
// token's team together with the table it lives in, and build the payloads that
// the environment variable, storage, and backup endpoints return.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/str"
	"go.laravel.com/web"

	"app/models"
)

// a11bEnvKeyPattern is ValidationPatterns::ENVIRONMENT_VARIABLE_KEY_PATTERN.
var a11bEnvKeyPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.]*$`)

// a11bTables is the table of each standalone database type.
var a11bTables = map[string]string{
	"standalone-postgresql": "standalone_postgresqls",
	"standalone-mysql":      "standalone_mysqls",
	"standalone-mariadb":    "standalone_mariadbs",
	"standalone-mongodb":    "standalone_mongodbs",
	"standalone-redis":      "standalone_redis",
	"standalone-keydb":      "standalone_keydbs",
	"standalone-dragonfly":  "standalone_dragonflies",
	"standalone-clickhouse": "standalone_clickhouses",
	"standalone-sqlite":     "standalone_sqlites",
}

// a11bDatabase is one database of the token's team.
type a11bDatabase struct {
	Row   a10Row
	Morph string
	ID    int64
	Table string
}

// a11bDatabaseOf resolves the database of the request path for the team.
func a11bDatabaseOf(r *web.Request, teamID int64) (a11bDatabase, *web.Response) {
	row, found, err := a10DatabaseByUUID(r.Context(), r.PathValue("uuid"), teamID)
	if err != nil {
		return a11bDatabase{}, web.Fail(err)
	}
	if !found {
		return a11bDatabase{}, a11Message(http.StatusNotFound, "Database not found.")
	}
	table, ok := a11bTables[row.DatabaseType]
	if !ok {
		return a11bDatabase{}, web.Fail(fmt.Errorf("database %s has the unknown type %q", row.UUID, row.DatabaseType))
	}

	return a11bDatabase{
		Row:   row,
		Morph: a10MorphOf(row.DatabaseType),
		ID:    a10IDOf(row.Model),
		Table: table,
	}, nil
}

// a11bCreatedEnvArray is the payload of a variable that create() just stored:
// Laravel serializes only the attributes of the insert, so the columns that
// took their database default are absent.
func a11bCreatedEnvArray(variable *models.EnvironmentVariable, secrets bool) map[string]any {
	array := a11bEnvArray(variable, secrets)
	for _, key := range []string{"is_preview", "is_required", "order", "preserve_compose_null"} {
		delete(array, key)
	}

	return array
}

// a11bTrashed reports whether a database row is soft-deleted.
func a11bTrashed(model any) bool {
	switch database := model.(type) {
	case *models.StandalonePostgresql:
		return database.DeletedAt != nil
	case *models.StandaloneMysql:
		return database.DeletedAt != nil
	case *models.StandaloneMariadb:
		return database.DeletedAt != nil
	case *models.StandaloneMongodb:
		return database.DeletedAt != nil
	case *models.StandaloneRedis:
		return database.DeletedAt != nil
	case *models.StandaloneKeydb:
		return database.DeletedAt != nil
	case *models.StandaloneDragonfly:
		return database.DeletedAt != nil
	case *models.StandaloneClickhouse:
		return database.DeletedAt != nil
	case *models.StandaloneSqlite:
		return database.DeletedAt != nil
	}

	return false
}

// a11bResourceArray is the database under the resource relation of a storage:
// the model with its status accessor, its destination, and its appends, but
// without the secrets that the storage endpoints never show.
func a11bResourceArray(ctx context.Context, row a10Row) (map[string]any, error) {
	array, err := a10PHPArray(row.Model)
	if err != nil {
		return nil, err
	}
	if status, ok := array["status"].(string); ok {
		array["status"] = a10StatusWithHealth(status)
	}
	destination, err := a10DestinationArray(ctx, row.DestinationType, row.DestinationID, true)
	if err != nil {
		return nil, err
	}
	if destination != nil {
		array["destination"] = destination
	}
	array["database_type"] = row.DatabaseType
	array["server_status"] = a10ServerFunctional(destination)

	return array, nil
}

// a11bRelaxedInput reads a JSON object body, and accepts an empty object, for
// the endpoints whose PHP validator runs without validateIncomingRequest.
func a11bRelaxedInput(r *web.Request) (map[string]any, *web.Response) {
	contentType := strings.ToLower(r.Header.Get("Content-Type"))
	if !strings.Contains(contentType, "/json") {
		return nil, a10InvalidRequest("Content-Type must be application/json.")
	}
	raw, err := r.PeekBody(1 << 20)
	if err != nil {
		return nil, a10InvalidRequest("Invalid JSON.")
	}
	var input map[string]any
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, a10InvalidRequest("Invalid JSON.")
	}
	if err := json.Unmarshal(raw, &input); err != nil {
		return nil, a10InvalidRequest("Invalid JSON.")
	}

	return input, nil
}

// a11bFromRow is the database view of a resolved row.
func a11bFromRow(row a10Row) a11bDatabase {
	return a11bDatabase{
		Row:   row,
		Morph: a10MorphOf(row.DatabaseType),
		ID:    a10IDOf(row.Model),
		Table: a11bTables[row.DatabaseType],
	}
}

// a11bOf resolves the database of the path, then runs the handler with it.
func a11bOf(r *web.Request, handle func(a11bDatabase, int64) *web.Response) *web.Response {
	teamID, err := a10TeamID(r)
	if err != nil {
		return web.Fail(err)
	}
	database, failure := a11bDatabaseOf(r, teamID)
	if failure != nil {
		return failure
	}

	return handle(database, teamID)
}

// a11bNewPublicID is new_public_id(): 24 lower-case characters.
func a11bNewPublicID() string {
	return strings.ToLower(str.Random(24))
}

// a11bEnvironment returns the environment of the database with its project.
func a11bEnvironment(ctx context.Context, database a11bDatabase) (*models.Environment, error) {
	if database.Row.EnvironmentID == nil {
		return nil, nil
	}
	environment, err := model.Query[models.Environment]().With("project").Find(ctx, *database.Row.EnvironmentID)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load the environment of database %s: %w", database.Row.UUID, err)
	}

	return &environment, nil
}

// a11bEnvironmentVariables lists the variables of a database in their stored
// order.
func a11bEnvironmentVariables(ctx context.Context, database a11bDatabase) ([]models.EnvironmentVariable, error) {
	variables, err := model.Query[models.EnvironmentVariable]().
		WhereEq("resourceable_type", database.Morph).
		WhereEq("resourceable_id", database.ID).
		OrderBy("id").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the environment variables of database %s: %w", database.Row.UUID, err)
	}

	return variables, nil
}

// a11bEnvArray is one environment variable as serializeApiResponse() reports
// it: the row, the appends of the model, and the value fields that only a token
// with sensitive read access gets.
func a11bEnvArray(variable *models.EnvironmentVariable, secrets bool) map[string]any {
	array := map[string]any{
		"key":                   variable.Key,
		"is_preview":            variable.IsPreview,
		"created_at":            variable.CreatedAt,
		"updated_at":            variable.UpdatedAt,
		"is_shown_once":         variable.IsShownOnce,
		"is_multiline":          variable.IsMultiline,
		"version":               variable.Version,
		"is_literal":            variable.IsLiteral,
		"uuid":                  variable.UUID,
		"order":                 variable.Order,
		"is_required":           variable.IsRequired,
		"is_shared":             variable.IsShared,
		"is_runtime":            variable.IsRuntime,
		"is_buildtime":          variable.IsBuildtime,
		"comment":               variable.Comment,
		"preserve_compose_null": variable.PreserveComposeNull,
		"is_really_required":    variable.IsReallyRequired(),
		"is_buildpack_control":  variable.IsBuildpackControl(),
		"is_coolify":            variable.IsCoolify(),
	}
	if !variable.IsShownOnce && secrets {
		value := variable.PlainValue()
		array["value"] = value
		array["real_value"] = value
	}

	return array
}

// a11bEnvKey is the normalized key of an environment variable request.
func a11bEnvKey(value any) (string, bool) {
	text, ok := value.(string)
	if !ok {
		return "", false
	}

	return text, true
}

// a11bEnvKeyErrors validates one key the way environmentVariableKeyRules does.
func a11bEnvKeyErrors(errors map[string]any, key string) map[string]any {
	switch {
	case key == "":
		errors["key"] = []string{"This field is required."}
	case len([]rune(key)) > 255:
		errors["key"] = []string{"The key may not be greater than 255 characters."}
	case !a11bEnvKeyPattern.MatchString(key):
		errors["key"] = []string{"The key field format is invalid."}
	}

	return errors
}

// a11bEnvInputErrors validates a create or update body of one variable.
func a11bEnvInputErrors(input map[string]any, requireKey bool) map[string]any {
	errors := map[string]any{}
	if value, present := input["key"]; present {
		key, ok := a11bEnvKey(value)
		if !ok {
			errors["key"] = []string{"The key field must be a string."}
		} else if requireKey || key != "" {
			errors = a11bEnvKeyErrors(errors, key)
		}
	} else if requireKey {
		errors = a11bEnvKeyErrors(errors, "")
	}
	if value, present := input["value"]; present && value != nil {
		if _, ok := value.(string); !ok {
			errors["value"] = []string{"The value field must be a string."}
		}
	}
	for _, field := range []string{"is_literal", "is_multiline", "is_shown_once"} {
		if value, present := input[field]; present && !a11IsBool(value) {
			errors[field] = []string{"The " + a11FieldName(field) + " field must be true or false."}
		}
	}
	if value, present := input["comment"]; present && value != nil {
		comment, ok := value.(string)
		switch {
		case !ok:
			errors["comment"] = []string{"The comment field must be a string."}
		case len([]rune(comment)) > 256:
			errors["comment"] = []string{"The comment may not be greater than 256 characters."}
		}
	}

	return errors
}

// a11bEnvValues are the columns that an environment variable write stores.
func a11bEnvValues(input map[string]any) db.Values {
	values := db.Values{}
	if value, present := input["value"]; present {
		if text, ok := value.(string); ok {
			values["value"] = text
		}
	}
	for _, field := range []string{"is_literal", "is_multiline", "is_shown_once"} {
		if _, present := input[field]; present {
			if flag, ok := a11BoolValue(input, field); ok {
				values[field] = flag
			}
		}
	}
	if value, present := input["comment"]; present {
		if value == nil {
			values["comment"] = nil
		} else if text, ok := value.(string); ok {
			values["comment"] = text
		}
	}

	return values
}

// a11bStorageArray is one storage as the API returns it: the row, and, for a
// file mount, the content that a token with sensitive read access sees.
func a11bStorageArray(storage any, secrets bool) (map[string]any, error) {
	encoded, err := json.Marshal(storage)
	if err != nil {
		return nil, fmt.Errorf("encode a storage: %w", err)
	}
	var array map[string]any
	if err := json.Unmarshal(encoded, &array); err != nil {
		return nil, fmt.Errorf("decode a storage: %w", err)
	}
	file, ok := storage.(*models.LocalFileVolume)
	if !ok {
		return array, nil
	}

	delete(array, "content")
	if secrets {
		array["content"] = nil
		if !file.IsDirectory && !file.IsHostFile && file.Content != nil {
			array["content"] = file.Content.Value
		}
	}
	array["is_binary"] = file.IsBinary()
	array["is_too_large"] = file.IsTooLarge()

	return array, nil
}

// a11bStorageWithResource adds the database that a storage belongs to, which
// the PHP serializer includes once the controller reads the relation.
func a11bStorageWithResource(ctx context.Context, database a11bDatabase, array map[string]any) (map[string]any, error) {
	resource, err := a11bResourceArray(ctx, database.Row)
	if err != nil {
		return nil, err
	}
	array["resource"] = resource

	return array, nil
}

// a11bCreatedPersistentStorage is the payload of a volume that create() just
// stored: Laravel serializes only the attributes of the insert.
func a11bCreatedPersistentStorage(volume *models.LocalPersistentVolume) map[string]any {
	return map[string]any{
		"id":            volume.ID,
		"name":          volume.Name,
		"mount_path":    volume.MountPath,
		"resource_id":   volume.ResourceID,
		"resource_type": volume.ResourceType,
		"uuid":          volume.UUID,
		"updated_at":    volume.UpdatedAt,
		"created_at":    volume.CreatedAt,
	}
}

// a11bDeployForbidden answers the 403 of a request that changes the server
// without the deploy ability.
func a11bDeployForbidden(r *web.Request, reason string) *web.Response {
	if a11TokenCanDeploy(r) {
		return nil
	}
	if reason == "" {
		return a11DeployForbidden("")
	}

	return a11Message(http.StatusForbidden, "Missing required permissions: deploy. "+reason)
}

// a11bQueryBool reads a boolean query parameter with the PHP default of
// $request->boolean($key, $default).
func a11bQueryBool(r *web.Request, key string, fallback bool) bool {
	raw, present := r.URL.Query()[key]
	if !present || len(raw) == 0 || raw[0] == "" {
		return fallback
	}
	value := raw[0]

	return value == "1" || strings.EqualFold(value, "true") || value == "on" || value == "yes"
}
