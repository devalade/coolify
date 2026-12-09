package databases

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/middleware"
	"app/models"
)

const (
	a10PostgresqlMorph = "App\\Models\\StandalonePostgresql"
	a10RedisMorph      = "App\\Models\\StandaloneRedis"
	a10MongodbMorph    = "App\\Models\\StandaloneMongodb"
	a10MysqlMorph      = "App\\Models\\StandaloneMysql"
	a10MariadbMorph    = "App\\Models\\StandaloneMariadb"
	a10KeydbMorph      = "App\\Models\\StandaloneKeydb"
	a10DragonflyMorph  = "App\\Models\\StandaloneDragonfly"
	a10ClickhouseMorph = "App\\Models\\StandaloneClickhouse"
	a10SqliteMorph     = "App\\Models\\StandaloneSqlite"
	a10DockerMorph     = "App\\Models\\StandaloneDocker"
)

var (
	a10NamePattern     = regexp.MustCompile(`^[\p{L}\p{M}\p{N}\s\-_.@/&()#,:+]+$`)
	a10CPULimitPattern = regexp.MustCompile(`^\d*\.?\d+$`)
	a10CPUSetPattern   = regexp.MustCompile(`^\d+([,-]\d+)*$`)
)

// a10CommonFields are the create fields that every engine accepts.
var a10CommonFields = []string{
	"name", "description", "image", "public_port", "public_port_timeout", "is_public",
	"project_uuid", "environment_name", "environment_uuid", "server_uuid", "destination_uuid",
	"instant_deploy", "limits_memory", "limits_memory_swap", "limits_memory_swappiness",
	"limits_memory_reservation", "limits_cpus", "limits_cpuset", "limits_cpu_shares", "tags",
}

// a10EngineFields are the create fields that one engine adds to the common ones.
var a10EngineFields = map[A10Engine][]string{
	A10Postgresql: {"postgres_user", "postgres_password", "postgres_db", "postgres_initdb_args", "postgres_host_auth_method", "postgres_conf"},
	A10Redis:      {"redis_password", "redis_conf"},
	A10Mongodb:    {"mongo_conf", "mongo_initdb_root_username", "mongo_initdb_root_password", "mongo_initdb_database"},
	A10Mysql:      {"mysql_root_password", "mysql_password", "mysql_user", "mysql_database", "mysql_conf"},
	A10Mariadb:    {"mariadb_conf", "mariadb_root_password", "mariadb_user", "mariadb_password", "mariadb_database"},
	A10Keydb:      {"keydb_password", "keydb_conf"},
	A10Dragonfly:  {"dragonfly_password"},
	A10Clickhouse: {"clickhouse_admin_user", "clickhouse_admin_password"},
	A10Sqlite:     {"sqlite_databases"},
}

// A10Store answers a create endpoint. The engine fixes the PHP NewDatabaseTypes
// case the request goes through.
func A10Store(engine A10Engine) func(*web.Request) *web.Response {
	return func(r *web.Request) *web.Response {
		return a10Create(r, engine)
	}
}

// a10Create is DatabasesController::create_database. It validates the request,
// finds the project, environment, server and destination, and writes the row
// with the engine's helper defaults.
func a10Create(r *web.Request, engine A10Engine) *web.Response {
	teamID, err := a10TeamID(r)
	if err != nil {
		return web.Fail(err)
	}

	input, problem := a10Input(r)
	if problem != nil {
		return problem
	}

	token := middleware.CurrentAPIToken(r.Context())
	instantDeploy := a10Bool(input["instant_deploy"])
	if instantDeploy && (token == nil || (!token.Can("deploy") && !token.Can("root"))) {
		return web.Fail(&web.Error{Status: http.StatusForbidden, Message: "Missing required permissions: deploy"})
	}

	allowed := a10AllowedFields(engine)
	if problem := a10RejectUnknownFields(input, allowed); problem != nil {
		return problem
	}

	environmentName := a10String(input["environment_name"])
	environmentUUID := a10String(input["environment_uuid"])
	if environmentName == "" && environmentUUID == "" {
		return a10Message(http.StatusUnprocessableEntity, "You need to provide at least one of environment_name or environment_uuid.")
	}

	if a10Bool(input["is_public"]) && !a10Positive(input["public_port"]) {
		input["is_public"] = false
	}

	project, err := model.Query[models.Project]().WhereEq("team_id", teamID).WhereEq("uuid", a10String(input["project_uuid"])).First(r)
	if db.IsNotFound(err) {
		return a10Message(http.StatusNotFound, "Project not found.")
	}
	if err != nil {
		return web.Fail(fmt.Errorf("load the project of the request: %w", err))
	}

	environment, ok, err := a10Environment(r, project.ID, environmentName, environmentUUID)
	if err != nil {
		return web.Fail(err)
	}
	if !ok {
		return a10Message(http.StatusUnprocessableEntity, "You need to provide a valid environment_name or environment_uuid.")
	}

	server, err := model.Query[models.Server]().WhereEq("team_id", teamID).WhereEq("uuid", a10String(input["server_uuid"])).With("settings").First(r)
	if db.IsNotFound(err) {
		return a10Message(http.StatusNotFound, "Server not found.")
	}
	if err != nil {
		return web.Fail(fmt.Errorf("load the server of the request: %w", err))
	}
	if !server.CanHostResources() {
		return a10ValidationFailed(map[string]any{
			"server_uuid": []string{"The specified server is configured as a build server and cannot host resources."},
		})
	}

	destinations, err := a10Destinations(r, server.ID)
	if err != nil {
		return web.Fail(err)
	}
	if len(destinations) == 0 {
		return a10Message(http.StatusBadRequest, "Server has no destinations.")
	}
	destinationUUID, hasDestinationUUID := input["destination_uuid"]
	if len(destinations) > 1 && (!hasDestinationUUID || destinationUUID == nil) {
		return a10Message(http.StatusBadRequest, "Server has multiple destinations and you do not set destination_uuid.")
	}
	destination := destinations[0]
	if len(destinations) > 1 {
		destination, ok = a10DestinationByUUID(destinations, a10String(destinationUUID))
		if !ok {
			return a10ValidationFailed(map[string]any{
				"destination_uuid": []string{"Provided destination_uuid does not belong to the specified server."},
			})
		}
	}

	if a10Bool(input["is_public"]) && a10Positive(input["public_port"]) {
		used, err := a10PublicPortUsed(r, destinations, int32(a10Number(input["public_port"])))
		if err != nil {
			return web.Fail(err)
		}
		if used {
			return a10Message(http.StatusBadRequest, "Public port already used by another database.")
		}
	}

	a10NormalizeNumericLimits(input)

	if problem := a10ValidateCommon(input); problem != nil {
		return problem
	}
	if problem := a10ValidateTags(input); problem != nil {
		return problem
	}

	if port := a10Number(input["public_port"]); port != 0 && (port < 1024 || port > 65535) {
		return a10ValidationFailed(map[string]any{
			"public_port": []string{"The public port should be between 1024 and 65535."},
		})
	}

	if problem := a10DecodeConfiguration(input, engine); problem != nil {
		return problem
	}
	if problem := a10ValidateEngine(input, engine); problem != nil {
		return problem
	}

	destinationType := a10DockerMorph
	if destination.Swarm {
		destinationType = "App\\Models\\SwarmDocker"
	}

	created, err := a10Insert(r, engine, input, environment.ID, destination, destinationType)
	if err != nil {
		return web.Fail(err)
	}
	if tags, ok := input["tags"].([]any); ok && len(tags) > 0 {
		if err := a10AttachTags(r, created, tags, teamID); err != nil {
			return web.Fail(err)
		}
	}

	return web.Created(map[string]any{"uuid": created})
}

// a10HandlerDestinations is one destination of a server, from either
// destination table.
type a10HandlerDestination struct {
	ID    int64
	UUID  string
	Swarm bool
}

// a10Destinations lists the destinations of a server, standalone first, as
// Server::destinations() concatenates them.
func a10Destinations(ctx context.Context, serverID int64) ([]a10HandlerDestination, error) {
	standalone, err := model.Query[models.StandaloneDocker]().WhereEq("server_id", serverID).OrderBy("id").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the destinations of server %d: %w", serverID, err)
	}
	destinations := make([]a10HandlerDestination, 0, len(standalone))
	for _, destination := range standalone {
		destinations = append(destinations, a10HandlerDestination{ID: destination.ID, UUID: destination.UUID})
	}

	swarm, err := model.Query[models.SwarmDocker]().WhereEq("server_id", serverID).OrderBy("id").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the swarm destinations of server %d: %w", serverID, err)
	}
	for _, destination := range swarm {
		destinations = append(destinations, a10HandlerDestination{ID: destination.ID, UUID: destination.UUID, Swarm: true})
	}

	return destinations, nil
}

// a10DestinationByUUID finds the destination a request names.
func a10DestinationByUUID(destinations []a10HandlerDestination, uuid string) (a10HandlerDestination, bool) {
	for _, destination := range destinations {
		if destination.UUID == uuid {
			return destination, true
		}
	}

	return a10HandlerDestination{}, false
}

// a10PublicPortUsed reports whether another database of the server already
// publishes the port.
func a10PublicPortUsed(ctx context.Context, destinations []a10HandlerDestination, port int32) (bool, error) {
	ids := make([]int64, 0, len(destinations))
	for _, destination := range destinations {
		ids = append(ids, destination.ID)
	}
	queries := []func(context.Context) (bool, error){
		func(ctx context.Context) (bool, error) {
			return model.Query[models.StandalonePostgresql]().
				WhereIn("destination_id", ids).WhereEq("public_port", port).
				WhereEq("is_public", true).WhereNull("deleted_at").Exists(ctx)
		},
		func(ctx context.Context) (bool, error) {
			return model.Query[models.StandaloneMysql]().
				WhereIn("destination_id", ids).WhereEq("public_port", port).
				WhereEq("is_public", true).WhereNull("deleted_at").Exists(ctx)
		},
		func(ctx context.Context) (bool, error) {
			return model.Query[models.StandaloneMariadb]().
				WhereIn("destination_id", ids).WhereEq("public_port", port).
				WhereEq("is_public", true).WhereNull("deleted_at").Exists(ctx)
		},
		func(ctx context.Context) (bool, error) {
			return model.Query[models.StandaloneMongodb]().
				WhereIn("destination_id", ids).WhereEq("public_port", port).
				WhereEq("is_public", true).WhereNull("deleted_at").Exists(ctx)
		},
		func(ctx context.Context) (bool, error) {
			return model.Query[models.StandaloneRedis]().
				WhereIn("destination_id", ids).WhereEq("public_port", port).
				WhereEq("is_public", true).WhereNull("deleted_at").Exists(ctx)
		},
		func(ctx context.Context) (bool, error) {
			return model.Query[models.StandaloneKeydb]().
				WhereIn("destination_id", ids).WhereEq("public_port", port).
				WhereEq("is_public", true).WhereNull("deleted_at").Exists(ctx)
		},
		func(ctx context.Context) (bool, error) {
			return model.Query[models.StandaloneDragonfly]().
				WhereIn("destination_id", ids).WhereEq("public_port", port).
				WhereEq("is_public", true).WhereNull("deleted_at").Exists(ctx)
		},
		func(ctx context.Context) (bool, error) {
			return model.Query[models.StandaloneClickhouse]().
				WhereIn("destination_id", ids).WhereEq("public_port", port).
				WhereEq("is_public", true).WhereNull("deleted_at").Exists(ctx)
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

// a10Environment finds the environment of a project by name first, then by
// uuid, as create_database does.
func a10Environment(ctx context.Context, projectID int64, name, uuid string) (models.Environment, bool, error) {
	if name != "" {
		environment, err := model.Query[models.Environment]().
			WhereEq("project_id", projectID).WhereEq("name", name).First(ctx)
		if err == nil {
			return environment, true, nil
		}
		if !db.IsNotFound(err) {
			return models.Environment{}, false, fmt.Errorf("load the environment %q: %w", name, err)
		}
	}
	if uuid != "" {
		environment, err := model.Query[models.Environment]().
			WhereEq("project_id", projectID).WhereEq("uuid", uuid).First(ctx)
		if err == nil {
			return environment, true, nil
		}
		if !db.IsNotFound(err) {
			return models.Environment{}, false, fmt.Errorf("load the environment %q: %w", uuid, err)
		}
	}

	return models.Environment{}, false, nil
}

// a10Input reads the JSON body of a create request, and answers the PHP
// "Invalid request." bodies of a missing, malformed, or empty body.
func a10Input(r *web.Request) (map[string]any, *web.Response) {
	contentType := strings.ToLower(r.Header.Get("Content-Type"))
	if !strings.Contains(contentType, "/json") {
		return nil, a10InvalidRequest("Content-Type must be application/json.")
	}
	raw, err := r.PeekBody(1 << 20)
	if err != nil || !utf8.Valid(raw) {
		return nil, a10InvalidRequest("Invalid JSON.")
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, a10InvalidRequest("Invalid JSON.")
	}
	var input map[string]any
	if err := json.Unmarshal(trimmed, &input); err != nil {
		return nil, a10InvalidRequest("Invalid JSON.")
	}
	if len(input) == 0 {
		return nil, a10InvalidRequest("Empty JSON.")
	}

	return input, nil
}

// a10RejectUnknownFields answers the PHP top-level allow-list check. The PHP
// collection of errors adds each field name as a list entry, so the body holds
// the names in an array and not a map.
func a10RejectUnknownFields(input map[string]any, allowed []string) *web.Response {
	known := make(map[string]bool, len(allowed))
	for _, field := range allowed {
		known[field] = true
	}
	unknown := make([]string, 0)
	for field := range input {
		if !known[field] {
			unknown = append(unknown, field)
		}
	}
	if len(unknown) == 0 {
		return nil
	}

	return a10ValidationFailed(unknown)
}

// a10AllowedFields is the PHP allowedFields list of one engine.
func a10AllowedFields(engine A10Engine) []string {
	allowed := make([]string, 0, len(a10CommonFields)+6)
	allowed = append(allowed, a10CommonFields...)
	allowed = append(allowed, a10EngineFields[engine]...)

	return allowed
}

// a10ValidateCommon runs the PHP create validator: the name, description,
// image, limits and boolean rules with the messages of ValidationPatterns.
func a10ValidateCommon(input map[string]any) *web.Response {
	errors := map[string]any{}

	if name, ok := input["name"].(string); ok {
		errors = a10NameErrors(errors, name)
	} else if _, present := input["name"]; present && input["name"] != nil {
		errors["name"] = []string{"The name must be a string."}
	}
	if input["project_uuid"] == nil {
		errors["project_uuid"] = []string{"This field is required."}
	}
	if a10String(input["server_uuid"]) == "" {
		errors["server_uuid"] = []string{"This field is required."}
	}
	if limits, ok := input["limits_cpus"].(string); ok && !a10CPULimitPattern.MatchString(limits) {
		errors["limits_cpus"] = []string{"The limits cpus format is invalid."}
	}
	if cpuset, ok := input["limits_cpuset"].(string); ok && cpuset != "" && !a10CPUSetPattern.MatchString(cpuset) {
		errors["limits_cpuset"] = []string{"The limits cpuset format is invalid."}
	}
	if image, ok := input["image"].(string); ok && image != "" && !a10ValidImage(image) {
		errors["image"] = []string{"The image format is invalid. Use image:tag or image@sha256:hash format."}
	}
	if len(errors) == 0 {
		return nil
	}

	return a10ValidationFailed(errors)
}

// a10NameErrors applies the name rules of ValidationPatterns::nameRules with
// nullable false.
func a10NameErrors(errors map[string]any, name string) map[string]any {
	length := utf8.RuneCountInString(name)
	if length < 3 {
		errors["name"] = []string{"The name must be at least 3 characters."}

		return errors
	}
	if length > 255 {
		errors["name"] = []string{"The name may not be greater than 255 characters."}

		return errors
	}
	if !a10NamePattern.MatchString(name) {
		errors["name"] = []string{"The name may only contain letters (including Unicode), numbers, spaces, and these characters: - _ . / @ & ( ) # , : +"}
	}

	return errors
}

// a10ValidateEngine runs the additional validator of an engine and rejects the
// fields another engine owns.
func a10ValidateEngine(input map[string]any, engine A10Engine) *web.Response {
	errors := map[string]any{}
	switch engine {
	case A10Postgresql:
		errors = a10IdentifierErrors(errors, input, "postgres_user")
		errors = a10IdentifierErrors(errors, input, "postgres_db")
	case A10Mariadb:
		errors = a10IdentifierErrors(errors, input, "mariadb_user")
		errors = a10IdentifierErrors(errors, input, "mariadb_database")
	case A10Mysql:
		errors = a10IdentifierErrors(errors, input, "mysql_user")
		errors = a10IdentifierErrors(errors, input, "mysql_database")
	case A10Mongodb:
		errors = a10IdentifierErrors(errors, input, "mongo_initdb_root_username")
		errors = a10IdentifierErrors(errors, input, "mongo_initdb_database")
	case A10Clickhouse:
		errors = a10IdentifierErrors(errors, input, "clickhouse_admin_user")
	case A10Sqlite:
		errors = a10SqliteDatabaseErrors(errors, input)
	}
	if len(errors) == 0 {
		return nil
	}

	return a10ValidationFailed(errors)
}

// a10IdentifierErrors applies the databaseIdentifierRules pattern.
func a10IdentifierErrors(errors map[string]any, input map[string]any, field string) map[string]any {
	value, ok := input[field].(string)
	if !ok || value == "" {
		return errors
	}
	if !a10DatabaseIdentifier(value) {
		errors[field] = []string{"The " + strings.ReplaceAll(field, "_", " ") + " format is invalid."}
	}

	return errors
}

// a10DatabaseIdentifier reports whether value matches DB_IDENTIFIER_PATTERN.
func a10DatabaseIdentifier(value string) bool {
	if len(value) == 0 || len(value) > 63 {
		return false
	}
	for index, char := range value {
		switch {
		case char == '_':
		case char >= 'a' && char <= 'z':
		case char >= 'A' && char <= 'Z':
		case index > 0 && char >= '0' && char <= '9':
		default:
			return false
		}
	}

	return true
}

// a10SqliteDatabaseErrors checks the comma-separated SQLite file names.
func a10SqliteDatabaseErrors(errors map[string]any, input map[string]any) map[string]any {
	value, ok := input["sqlite_databases"].(string)
	if !ok || value == "" {
		return errors
	}
	for _, name := range strings.Split(value, ",") {
		if name == "" || len(name) > 255 || strings.ContainsAny(name, "/\\") || name == "." || name == ".." {
			errors["sqlite_databases"] = []string{"The sqlite databases format is invalid."}

			return errors
		}
	}

	return errors
}

// a10ValidImage applies the DockerImageFormat check: an image name with an
// optional tag or a sha256 digest.
func a10ValidImage(image string) bool {
	lower := strings.ToLower(image)
	if strings.Contains(lower, ":sha256:") || strings.Contains(lower, ":sha:") {
		return false
	}
	name := image
	if index := strings.Index(image, "@sha256:"); index >= 0 {
		digest := image[index+len("@sha256:"):]
		if len(digest) != 64 || !a10Hex(digest) {
			return false
		}
		name = image[:index]
	} else if colon := strings.LastIndex(image, ":"); colon > strings.LastIndex(image, "/") {
		name = image[:colon]
	}

	return name != "" && !strings.Contains(name, " ")
}

// a10Hex reports whether value has only hexadecimal digits.
func a10Hex(value string) bool {
	for _, char := range value {
		switch {
		case char >= 'a' && char <= 'f':
		case char >= 'A' && char <= 'F':
		case char >= '0' && char <= '9':
		default:
			return false
		}
	}

	return true
}

// a10ValidateTags applies validateTagsParameter: every tag is a string of at
// least two characters after the name is sanitized.
func a10ValidateTags(input map[string]any) *web.Response {
	tags, present := input["tags"]
	if !present || tags == nil {
		return nil
	}
	names, ok := tags.([]any)
	if !ok {
		return a10ValidationFailed(map[string]any{"tags": []string{"The tags must be an array."}})
	}
	normalized := make([]any, 0, len(names))
	for _, raw := range names {
		name, ok := raw.(string)
		if !ok {
			return a10ValidationFailed(map[string]any{"tags": []string{"Each tag must be a string."}})
		}
		name = strings.ToLower(strings.TrimSpace(stripHTML(name)))
		if utf8.RuneCountInString(name) < 2 {
			return a10ValidationFailed(map[string]any{"tags": []string{"Each tag name must be at least 2 characters after sanitization."}})
		}
		normalized = append(normalized, name)
	}
	input["tags"] = normalized

	return nil
}

// stripHTML removes tags the way PHP strip_tags does for a tag name.
func stripHTML(value string) string {
	var builder strings.Builder
	inTag := false
	for _, char := range value {
		switch {
		case char == '<':
			inTag = true
		case char == '>':
			inTag = false
		case !inTag:
			builder.WriteRune(char)
		}
	}

	return builder.String()
}

// a10AttachTags lowercases the names, creates the missing tags of the team, and
// links them to the database.
func a10AttachTags(ctx context.Context, uuid string, tags []any, teamID int64) error {
	database, found, err := a10DatabaseByUUID(ctx, uuid, teamID)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("attach tags: the database %s was not found", uuid)
	}
	for _, raw := range tags {
		name, _ := raw.(string)
		if name == "" {
			continue
		}
		tag, _, err := model.FirstOrCreate[models.Tag](ctx, db.Values{"team_id": teamID, "name": name}, db.Values{})
		if err != nil {
			return fmt.Errorf("create the tag %q: %w", name, err)
		}
		if err := a10LinkTag(ctx, database, tag); err != nil {
			return err
		}
	}

	return nil
}

// a10LinkTag adds a row of the taggables pivot when the database is not linked
// to the tag yet.
func a10LinkTag(ctx context.Context, database a10Row, tag models.Tag) error {
	exists, err := db.Table("taggables").
		WhereEq("tag_id", tag.ID).
		WhereEq("taggable_type", a10MorphOf(database.DatabaseType)).
		WhereEq("taggable_id", a10IDOf(database.Model)).
		Exists(ctx)
	if err != nil {
		return fmt.Errorf("check the tag %d of the database %s: %w", tag.ID, database.UUID, err)
	}
	if exists {
		return nil
	}
	err = db.Table("taggables").Insert(ctx, db.Values{
		"tag_id":        tag.ID,
		"taggable_type": a10MorphOf(database.DatabaseType),
		"taggable_id":   a10IDOf(database.Model),
	})

	return err
}

// a10MorphOf is the PHP morph class of a database type.
func a10MorphOf(databaseType string) string {
	switch databaseType {
	case "standalone-postgresql":
		return a10PostgresqlMorph
	case "standalone-redis":
		return a10RedisMorph
	case "standalone-mongodb":
		return a10MongodbMorph
	case "standalone-mysql":
		return a10MysqlMorph
	case "standalone-mariadb":
		return a10MariadbMorph
	case "standalone-keydb":
		return a10KeydbMorph
	case "standalone-dragonfly":
		return a10DragonflyMorph
	case "standalone-clickhouse":
		return a10ClickhouseMorph
	case "standalone-sqlite":
		return a10SqliteMorph
	}

	return databaseType
}

// a10IDOf is the numeric id of a database model.
func a10IDOf(value any) int64 {
	switch database := value.(type) {
	case *models.StandalonePostgresql:
		return database.ID
	case *models.StandaloneRedis:
		return database.ID
	case *models.StandaloneMongodb:
		return database.ID
	case *models.StandaloneMysql:
		return database.ID
	case *models.StandaloneMariadb:
		return database.ID
	case *models.StandaloneKeydb:
		return database.ID
	case *models.StandaloneDragonfly:
		return database.ID
	case *models.StandaloneClickhouse:
		return database.ID
	case *models.StandaloneSqlite:
		return database.ID
	}

	return 0
}

// a10DecodeConfiguration replaces a base64 configuration block with its
// decoded text, as create_database does for postgres_conf and the other blocks.
func a10DecodeConfiguration(input map[string]any, engine A10Engine) *web.Response {
	fields := map[A10Engine][]string{
		A10Postgresql: {"postgres_conf"},
		A10Redis:      {"redis_conf"},
		A10Mongodb:    {"mongo_conf"},
		A10Mysql:      {"mysql_conf"},
		A10Mariadb:    {"mariadb_conf"},
		A10Keydb:      {"keydb_conf"},
	}
	for _, field := range fields[engine] {
		value, ok := input[field].(string)
		if !ok {
			continue
		}
		decoded, err := base64.StdEncoding.DecodeString(value)
		if err != nil || !utf8.Valid(decoded) {
			return a10ValidationFailed(map[string]any{
				field: []string{"The " + field + " should be base64 encoded."},
			})
		}
		input[field] = string(decoded)
	}

	return nil
}

// a10NormalizeNumericLimits stores a numeric limit as the string the limit
// columns expect.
func a10NormalizeNumericLimits(input map[string]any) {
	for _, field := range []string{"limits_memory", "limits_memory_swap", "limits_memory_reservation", "limits_cpus", "limits_cpuset"} {
		if value, ok := input[field].(float64); ok {
			input[field] = a10NumberText(value)
		}
	}
}

// a10NumberText writes a JSON number without a trailing zero fraction.
func a10NumberText(value float64) string {
	if value == float64(int64(value)) {
		return fmt.Sprintf("%d", int64(value))
	}

	return fmt.Sprintf("%v", value)
}

// a10Password is a random 64 character password, as Str::password with no
// symbols makes.
func a10Password() string {
	const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	random := make([]byte, 64)
	if _, err := rand.Read(random); err != nil {
		return ""
	}
	password := make([]byte, 64)
	for index := range random {
		password[index] = alphabet[int(random[index])%len(alphabet)]
	}

	return string(password)
}

// a10InvalidRequest is the PHP "Invalid request." body of a bad create request.
func a10InvalidRequest(reason string) *web.Response {
	return web.JSON(map[string]any{
		"message": "Invalid request.",
		"error":   reason,
	}).WithStatus(http.StatusBadRequest)
}

// a10ValidationFailed is the PHP 422 body of a failed validator.
func a10ValidationFailed(errors any) *web.Response {
	return web.JSON(map[string]any{
		"message": "Validation failed.",
		"errors":  errors,
	}).WithStatus(http.StatusUnprocessableEntity)
}

// a10Message is a JSON error with one message, as the create endpoint answers a
// missing project, environment, or server.
func a10Message(status int, message string) *web.Response {
	return web.JSON(map[string]any{"message": message}).WithStatus(status)
}

// a10String reads a string field of the create request.
func a10String(value any) string {
	text, _ := value.(string)

	return text
}

// a10InputString is a string field with a fallback.
func a10InputString(input map[string]any, key, fallback string) string {
	if value := a10String(input[key]); value != "" {
		return value
	}

	return fallback
}

// a10InputPointer is a nullable string column from the create request.
func a10InputPointer(input map[string]any, key string) *string {
	value, ok := input[key].(string)
	if !ok {
		return nil
	}

	return &value
}

// a10Bool reads a JSON boolean.
func a10Bool(value any) bool {
	flag, _ := value.(bool)

	return flag
}

// a10Number reads a JSON number.
func a10Number(value any) float64 {
	number, _ := value.(float64)

	return number
}

// a10Positive reports whether a JSON number is above zero.
func a10Positive(value any) bool {
	return a10Number(value) > 0
}
