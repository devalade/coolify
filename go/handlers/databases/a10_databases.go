package databases

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/middleware"
	"app/models"
)

// A10Engine is one create endpoint of the databases API, one per standalone
// engine. The path segment, the PHP NewDatabaseTypes case and the Go model
// share the same name.
type A10Engine string

const (
	A10Postgresql A10Engine = "postgresql"
	A10Redis      A10Engine = "redis"
	A10Mongodb    A10Engine = "mongodb"
	A10Mysql      A10Engine = "mysql"
	A10Mariadb    A10Engine = "mariadb"
	A10Keydb      A10Engine = "keydb"
	A10Dragonfly  A10Engine = "dragonfly"
	A10Clickhouse A10Engine = "clickhouse"
	A10Sqlite     A10Engine = "sqlite"
)

// a10Row is one standalone database of any engine: the model, and the columns
// the API reads without a query per engine.
type a10Row struct {
	Model           any
	UUID            string
	DatabaseType    string
	EnvironmentID   *int64
	DestinationID   int64
	DestinationType string
}

// a10Secrets reports whether the token may read this resource's secrets, as
// canReadResourceSecretsFromApi does. The member grant check of a limited token
// belongs to the policies of M-17, so a member's read:sensitive token is
// answered from the team flags.
func a10Secrets(ctx context.Context, row a10Row) bool {
	flags, _ := middleware.SensitiveFlagsFrom(ctx)

	return flags.CanReadSensitive
}

// a10TeamID is the team of the API token, which the API middleware already
// checked against its owner.
func a10TeamID(ctx context.Context) (int64, error) {
	token := middleware.CurrentAPIToken(ctx)
	if token == nil {
		return 0, fmt.Errorf("the API request has no token")
	}
	teamID, err := strconv.ParseInt(strings.TrimSpace(token.TeamID), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("parse the team of the token: %w", err)
	}

	return teamID, nil
}

// a10PHPArray turns a model into the array its PHP toArray() writes: every
// json field of the struct, with nulls and relations it did not load.
func a10PHPArray(value any) (map[string]any, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("encode %T: %w", value, err)
	}
	var array map[string]any
	if err := json.Unmarshal(encoded, &array); err != nil {
		return nil, fmt.Errorf("decode %T: %w", value, err)
	}

	return array, nil
}

// a10DatabaseArray is one database as the API returns it: the row without its
// id, the accessor appends, the destination of the resource, and its secrets
// for a token that may read them.
func a10DatabaseArray(ctx context.Context, row a10Row, secrets bool) (map[string]any, error) {
	array, err := a10PHPArray(row.Model)
	if err != nil {
		return nil, err
	}
	delete(array, "id")
	if status, ok := array["status"].(string); ok {
		array["status"] = a10StatusWithHealth(status)
	}

	destination, err := a10DestinationArray(ctx, row.DestinationType, row.DestinationID, secrets)
	if err != nil {
		return nil, err
	}
	if destination != nil {
		array["destination"] = destination
	}

	serverHost := a10ServerHost(destination)
	array["database_type"] = row.DatabaseType
	array["server_status"] = a10ServerFunctional(destination)

	if secrets {
		hidden, err := a10SecretsOf(ctx, row.Model, serverHost)
		if err != nil {
			return nil, err
		}
		for key, value := range hidden {
			array[key] = value
		}
	}

	return array, nil
}

// a10StatusWithHealth is the status accessor of the PHP database models: the
// stored value always serializes as "status:health".
func a10StatusWithHealth(value string) string {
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

// a10ServerHost returns the address of the server of a serialized destination,
// or nil when the resource has no destination.
func a10ServerHost(destination map[string]any) *string {
	server, ok := destination["server"].(map[string]any)
	if !ok {
		return nil
	}
	host, ok := server["ip"].(string)
	if !ok {
		return nil
	}

	return &host
}

// a10ServerFunctional reports whether the serialized server is reachable and
// usable, which the PHP server_status accessor asks its model.
func a10ServerFunctional(destination map[string]any) bool {
	server, ok := destination["server"].(map[string]any)
	if !ok {
		return false
	}
	settings, ok := server["settings"].(map[string]any)
	if !ok {
		return false
	}
	reachable, _ := settings["is_reachable"].(bool)
	usable, _ := settings["is_usable"].(bool)
	disabled, _ := settings["force_disabled"].(bool)
	host, _ := server["ip"].(string)

	return reachable && usable && !disabled && !models.IsPlaceholderIP(&host)
}

// a10DestinationArray loads the destination of a database, with the server and
// its settings nested, as the PHP morphTo relation serializes them.
func a10DestinationArray(ctx context.Context, destinationType string, destinationID int64, secrets bool) (map[string]any, error) {
	var destination any
	switch destinationType {
	case "App\\Models\\StandaloneDocker":
		loaded, err := model.Query[models.StandaloneDocker]().WhereEq("id", destinationID).First(ctx)
		if db.IsNotFound(err) {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("load destination %d: %w", destinationID, err)
		}
		destination = &loaded
	case "App\\Models\\SwarmDocker":
		loaded, err := model.Query[models.SwarmDocker]().WhereEq("id", destinationID).First(ctx)
		if db.IsNotFound(err) {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("load destination %d: %w", destinationID, err)
		}
		destination = &loaded
	default:
		return nil, nil
	}

	array, err := a10PHPArray(destination)
	if err != nil {
		return nil, err
	}
	serverID, ok := array["server_id"].(float64)
	if !ok {
		return array, nil
	}
	server, err := a10ServerArray(ctx, int64(serverID), secrets)
	if err != nil {
		return nil, err
	}
	if server != nil {
		array["server"] = server
	}

	return array, nil
}

// a10ServerArray loads a server with its settings, as the nested relation of a
// destination serializes it.
func a10ServerArray(ctx context.Context, serverID int64, secrets bool) (map[string]any, error) {
	server, err := model.Query[models.Server]().WhereEq("id", serverID).With("settings").First(ctx)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load server %d: %w", serverID, err)
	}

	array, err := a10PHPArray(&server)
	if err != nil {
		return nil, err
	}
	// The PHP proxy column is a schemaless attribute with this default, which
	// the Server model adds to a retrieved server that has no such key.
	if proxy, ok := array["proxy"].(map[string]any); ok {
		if _, found := proxy["redirect_enabled"]; !found {
			proxy["redirect_enabled"] = true
		}
	} else {
		array["proxy"] = map[string]any{"redirect_enabled": true}
	}
	array["is_coolify_host"] = server.ID == 0
	if !secrets {
		// removeServerProxySecrets strips the validation log of a serialized
		// server that carries a proxy configuration.
		delete(array, "validation_logs")
	}

	settings, err := a10SettingsArray(server.Settings, secrets)
	if err != nil {
		return nil, err
	}
	if settings != nil {
		array["settings"] = settings
	}

	return array, nil
}

// a10SettingsArray is the serialized settings of a nested server. The PHP model
// hides the build-server flag always, and the Sentinel and log drain
// credentials unless the token may read server secrets.
func a10SettingsArray(settings *models.ServerSetting, secrets bool) (map[string]any, error) {
	if settings == nil {
		return nil, nil
	}
	array, err := a10PHPArray(settings)
	if err != nil {
		return nil, err
	}
	delete(array, "is_build_server")
	// The PHP cast of this numeric column is a float, whose JSON is a number.
	array["image_scan_cpus"] = settings.ImageScanCPUs.Float64()
	if secrets {
		if settings.SentinelToken != nil {
			array["sentinel_token"] = settings.SentinelToken.Value
		} else {
			array["sentinel_token"] = nil
		}
		if settings.LogdrainCustomConfig != nil {
			array["logdrain_custom_config"] = settings.LogdrainCustomConfig.Value
		} else {
			array["logdrain_custom_config"] = nil
		}

		return array, nil
	}
	for _, key := range []string{
		"logdrain_newrelic_license_key",
		"logdrain_axiom_api_key",
		"sentinel_custom_url",
		"logdrain_custom_config_parser",
	} {
		delete(array, key)
	}

	return array, nil
}

// a10SecretsOf returns the attributes of a database that its model hides by
// default, and the connection URLs, which are accessors and hidden too. All of
// them are read only when the token may read the resource's secrets.
func a10SecretsOf(ctx context.Context, value any, serverHost *string) (map[string]any, error) {
	switch database := value.(type) {
	case *models.StandalonePostgresql:
		return map[string]any{
			"postgres_password":         database.PostgresPassword.Value,
			"init_scripts":              database.InitScripts,
			"postgres_conf":             database.PostgresConf,
			"custom_docker_run_options": database.CustomDockerRunOptions,
			"internal_db_url":           database.InternalDBURL(),
			"external_db_url":           database.ExternalDBURL(serverHost),
		}, nil
	case *models.StandaloneRedis:
		username := a10RedisVariable(ctx, database.ID, "REDIS_USERNAME", database.RedisUsername())
		password := a10RedisVariable(ctx, database.ID, "REDIS_PASSWORD", "")

		return map[string]any{
			"redis_conf":                database.RedisConf,
			"custom_docker_run_options": database.CustomDockerRunOptions,
			"internal_db_url":           database.InternalDBURL(username, password),
			"external_db_url":           database.ExternalDBURL(serverHost, username, password),
		}, nil
	case *models.StandaloneMongodb:
		return map[string]any{
			"mongo_initdb_root_password": database.MongoInitdbRootPassword.Value,
			"mongo_conf":                 database.MongoConf,
			"custom_docker_run_options":  database.CustomDockerRunOptions,
			"internal_db_url":            database.InternalDBURL(),
			"external_db_url":            database.ExternalDBURL(serverHost),
		}, nil
	case *models.StandaloneMysql:
		return map[string]any{
			"mysql_root_password":       database.MysqlRootPassword.Value,
			"mysql_password":            database.MysqlPassword.Value,
			"mysql_conf":                database.MysqlConf,
			"custom_docker_run_options": database.CustomDockerRunOptions,
			"internal_db_url":           database.InternalDBURL(),
			"external_db_url":           database.ExternalDBURL(serverHost),
		}, nil
	case *models.StandaloneMariadb:
		return map[string]any{
			"mariadb_root_password":     database.MariadbRootPassword.Value,
			"mariadb_password":          database.MariadbPassword.Value,
			"mariadb_conf":              database.MariadbConf,
			"custom_docker_run_options": database.CustomDockerRunOptions,
			"internal_db_url":           database.InternalDBURL(),
			"external_db_url":           database.ExternalDBURL(serverHost),
		}, nil
	case *models.StandaloneKeydb:
		return map[string]any{
			"keydb_password":            database.KeydbPassword.Value,
			"keydb_conf":                database.KeydbConf,
			"custom_docker_run_options": database.CustomDockerRunOptions,
			"internal_db_url":           database.InternalDBURL(),
			"external_db_url":           database.ExternalDBURL(serverHost),
		}, nil
	case *models.StandaloneDragonfly:
		return map[string]any{
			"dragonfly_password":        database.DragonflyPassword.Value,
			"custom_docker_run_options": database.CustomDockerRunOptions,
			"internal_db_url":           database.InternalDBURL(),
			"external_db_url":           database.ExternalDBURL(serverHost),
		}, nil
	case *models.StandaloneClickhouse:
		return map[string]any{
			"clickhouse_admin_password": database.ClickhouseAdminPassword.Value,
			"custom_docker_run_options": database.CustomDockerRunOptions,
			"internal_db_url":           database.InternalDBURL(),
			"external_db_url":           database.ExternalDBURL(serverHost),
		}, nil
	case *models.StandaloneSqlite:
		return map[string]any{
			"custom_docker_run_options": database.CustomDockerRunOptions,
		}, nil
	}

	return nil, nil
}

// a10RedisVariable is the plain value of a runtime variable of a Redis
// database, or fallback when the resource has no such variable.
func a10RedisVariable(ctx context.Context, databaseID int64, key, fallback string) string {
	variable, err := models.EnvironmentVariablesForResourceKey("App\\Models\\StandaloneRedis", databaseID, false, key).First(ctx)
	if err != nil {
		return fallback
	}
	if value := variable.PlainValue(); value != "" {
		return value
	}

	return fallback
}

// a10DatabasesOfProject lists the standalone databases of a project in the
// order Project::databases() concatenates them: one query per engine, in the
// order of STANDALONE_DATABASE_MODELS.
func a10DatabasesOfProject(ctx context.Context, projectID int64) ([]a10Row, error) {
	environments, err := model.Query[models.Environment]().WhereEq("project_id", projectID).Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the environments of project %d: %w", projectID, err)
	}
	environmentIDs := make([]int64, 0, len(environments))
	for _, environment := range environments {
		environmentIDs = append(environmentIDs, environment.ID)
	}
	if len(environmentIDs) == 0 {
		return []a10Row{}, nil
	}

	rows := make([]a10Row, 0, 9)
	postgresqls, err := a10Collect(ctx, environmentIDs, func(database *models.StandalonePostgresql) a10Row {
		return a10Row{
			Model:           database,
			UUID:            database.UUID,
			DatabaseType:    database.Type(),
			EnvironmentID:   database.EnvironmentID,
			DestinationID:   database.DestinationID,
			DestinationType: database.DestinationType,
		}
	})
	if err != nil {
		return nil, err
	}
	rows = append(rows, postgresqls...)

	redis, err := a10Collect(ctx, environmentIDs, func(database *models.StandaloneRedis) a10Row {
		return a10Row{
			Model:           database,
			UUID:            database.UUID,
			DatabaseType:    database.Type(),
			EnvironmentID:   database.EnvironmentID,
			DestinationID:   database.DestinationID,
			DestinationType: database.DestinationType,
		}
	})
	if err != nil {
		return nil, err
	}
	rows = append(rows, redis...)

	mongodbs, err := a10Collect(ctx, environmentIDs, func(database *models.StandaloneMongodb) a10Row {
		return a10Row{
			Model:           database,
			UUID:            database.UUID,
			DatabaseType:    database.Type(),
			EnvironmentID:   database.EnvironmentID,
			DestinationID:   database.DestinationID,
			DestinationType: database.DestinationType,
		}
	})
	if err != nil {
		return nil, err
	}
	rows = append(rows, mongodbs...)

	mysqls, err := a10Collect(ctx, environmentIDs, func(database *models.StandaloneMysql) a10Row {
		return a10Row{
			Model:           database,
			UUID:            database.UUID,
			DatabaseType:    database.Type(),
			EnvironmentID:   database.EnvironmentID,
			DestinationID:   database.DestinationID,
			DestinationType: database.DestinationType,
		}
	})
	if err != nil {
		return nil, err
	}
	rows = append(rows, mysqls...)

	mariadbs, err := a10Collect(ctx, environmentIDs, func(database *models.StandaloneMariadb) a10Row {
		return a10Row{
			Model:           database,
			UUID:            database.UUID,
			DatabaseType:    database.Type(),
			EnvironmentID:   database.EnvironmentID,
			DestinationID:   database.DestinationID,
			DestinationType: database.DestinationType,
		}
	})
	if err != nil {
		return nil, err
	}
	rows = append(rows, mariadbs...)

	keydbs, err := a10Collect(ctx, environmentIDs, func(database *models.StandaloneKeydb) a10Row {
		return a10Row{
			Model:           database,
			UUID:            database.UUID,
			DatabaseType:    database.Type(),
			EnvironmentID:   database.EnvironmentID,
			DestinationID:   database.DestinationID,
			DestinationType: database.DestinationType,
		}
	})
	if err != nil {
		return nil, err
	}
	rows = append(rows, keydbs...)

	dragonflies, err := a10Collect(ctx, environmentIDs, func(database *models.StandaloneDragonfly) a10Row {
		return a10Row{
			Model:           database,
			UUID:            database.UUID,
			DatabaseType:    database.Type(),
			EnvironmentID:   database.EnvironmentID,
			DestinationID:   database.DestinationID,
			DestinationType: database.DestinationType,
		}
	})
	if err != nil {
		return nil, err
	}
	rows = append(rows, dragonflies...)

	clickhouses, err := a10Collect(ctx, environmentIDs, func(database *models.StandaloneClickhouse) a10Row {
		return a10Row{
			Model:           database,
			UUID:            database.UUID,
			DatabaseType:    database.Type(),
			EnvironmentID:   database.EnvironmentID,
			DestinationID:   database.DestinationID,
			DestinationType: database.DestinationType,
		}
	})
	if err != nil {
		return nil, err
	}
	rows = append(rows, clickhouses...)

	sqlites, err := a10Collect(ctx, environmentIDs, func(database *models.StandaloneSqlite) a10Row {
		return a10Row{
			Model:           database,
			UUID:            database.UUID,
			DatabaseType:    database.Type(),
			EnvironmentID:   database.EnvironmentID,
			DestinationID:   database.DestinationID,
			DestinationType: database.DestinationType,
		}
	})
	if err != nil {
		return nil, err
	}
	rows = append(rows, sqlites...)

	return rows, nil
}

// a10Collect reads the databases of one engine that belong to any of the
// environments, ignoring the soft-deleted ones as the PHP relation does.
func a10Collect[T any](ctx context.Context, environmentIDs []int64, build func(*T) a10Row) ([]a10Row, error) {
	databases, err := model.Query[T]().
		WhereIn("environment_id", environmentIDs).
		WhereNull("deleted_at").
		OrderBy("id").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the databases of an engine: %w", err)
	}
	rows := make([]a10Row, 0, len(databases))
	for index := range databases {
		rows = append(rows, build(&databases[index]))
	}

	return rows, nil
}

// a10DatabaseByUUID finds a standalone database of the team by its uuid, the
// way queryDatabaseByUuidWithinTeam does. It reports false for the instance
// database (id 0) and for a database of another team.
func a10DatabaseByUUID(ctx context.Context, uuid string, teamID int64) (a10Row, bool, error) {
	postgresql, err := model.Query[models.StandalonePostgresql]().WhereEq("uuid", uuid).First(ctx)
	if err != nil && !db.IsNotFound(err) {
		return a10Row{}, false, fmt.Errorf("load the database %s: %w", uuid, err)
	}
	if err == nil && postgresql.ID != 0 {
		row := a10Row{
			Model:           &postgresql,
			UUID:            postgresql.UUID,
			DatabaseType:    postgresql.Type(),
			EnvironmentID:   postgresql.EnvironmentID,
			DestinationID:   postgresql.DestinationID,
			DestinationType: postgresql.DestinationType,
		}

		return a10Owned(ctx, row, teamID)
	}

	redis, err := model.Query[models.StandaloneRedis]().WhereEq("uuid", uuid).First(ctx)
	if err == nil {
		row := a10Row{
			Model:           &redis,
			UUID:            redis.UUID,
			DatabaseType:    redis.Type(),
			EnvironmentID:   redis.EnvironmentID,
			DestinationID:   redis.DestinationID,
			DestinationType: redis.DestinationType,
		}

		return a10Owned(ctx, row, teamID)
	}
	if !db.IsNotFound(err) {
		return a10Row{}, false, fmt.Errorf("load the database %s: %w", uuid, err)
	}

	mongodb, err := model.Query[models.StandaloneMongodb]().WhereEq("uuid", uuid).First(ctx)
	if err == nil {
		row := a10Row{
			Model:           &mongodb,
			UUID:            mongodb.UUID,
			DatabaseType:    mongodb.Type(),
			EnvironmentID:   mongodb.EnvironmentID,
			DestinationID:   mongodb.DestinationID,
			DestinationType: mongodb.DestinationType,
		}

		return a10Owned(ctx, row, teamID)
	}
	if !db.IsNotFound(err) {
		return a10Row{}, false, fmt.Errorf("load the database %s: %w", uuid, err)
	}

	mysql, err := model.Query[models.StandaloneMysql]().WhereEq("uuid", uuid).First(ctx)
	if err == nil {
		row := a10Row{
			Model:           &mysql,
			UUID:            mysql.UUID,
			DatabaseType:    mysql.Type(),
			EnvironmentID:   mysql.EnvironmentID,
			DestinationID:   mysql.DestinationID,
			DestinationType: mysql.DestinationType,
		}

		return a10Owned(ctx, row, teamID)
	}
	if !db.IsNotFound(err) {
		return a10Row{}, false, fmt.Errorf("load the database %s: %w", uuid, err)
	}

	mariadb, err := model.Query[models.StandaloneMariadb]().WhereEq("uuid", uuid).First(ctx)
	if err == nil {
		row := a10Row{
			Model:           &mariadb,
			UUID:            mariadb.UUID,
			DatabaseType:    mariadb.Type(),
			EnvironmentID:   mariadb.EnvironmentID,
			DestinationID:   mariadb.DestinationID,
			DestinationType: mariadb.DestinationType,
		}

		return a10Owned(ctx, row, teamID)
	}
	if !db.IsNotFound(err) {
		return a10Row{}, false, fmt.Errorf("load the database %s: %w", uuid, err)
	}

	keydb, err := model.Query[models.StandaloneKeydb]().WhereEq("uuid", uuid).First(ctx)
	if err == nil {
		row := a10Row{
			Model:           &keydb,
			UUID:            keydb.UUID,
			DatabaseType:    keydb.Type(),
			EnvironmentID:   keydb.EnvironmentID,
			DestinationID:   keydb.DestinationID,
			DestinationType: keydb.DestinationType,
		}

		return a10Owned(ctx, row, teamID)
	}
	if !db.IsNotFound(err) {
		return a10Row{}, false, fmt.Errorf("load the database %s: %w", uuid, err)
	}

	dragonfly, err := model.Query[models.StandaloneDragonfly]().WhereEq("uuid", uuid).First(ctx)
	if err == nil {
		row := a10Row{
			Model:           &dragonfly,
			UUID:            dragonfly.UUID,
			DatabaseType:    dragonfly.Type(),
			EnvironmentID:   dragonfly.EnvironmentID,
			DestinationID:   dragonfly.DestinationID,
			DestinationType: dragonfly.DestinationType,
		}

		return a10Owned(ctx, row, teamID)
	}
	if !db.IsNotFound(err) {
		return a10Row{}, false, fmt.Errorf("load the database %s: %w", uuid, err)
	}

	clickhouse, err := model.Query[models.StandaloneClickhouse]().WhereEq("uuid", uuid).First(ctx)
	if err == nil {
		row := a10Row{
			Model:           &clickhouse,
			UUID:            clickhouse.UUID,
			DatabaseType:    clickhouse.Type(),
			EnvironmentID:   clickhouse.EnvironmentID,
			DestinationID:   clickhouse.DestinationID,
			DestinationType: clickhouse.DestinationType,
		}

		return a10Owned(ctx, row, teamID)
	}
	if !db.IsNotFound(err) {
		return a10Row{}, false, fmt.Errorf("load the database %s: %w", uuid, err)
	}

	sqlite, err := model.Query[models.StandaloneSqlite]().WhereEq("uuid", uuid).First(ctx)
	if err == nil {
		row := a10Row{
			Model:           &sqlite,
			UUID:            sqlite.UUID,
			DatabaseType:    sqlite.Type(),
			EnvironmentID:   sqlite.EnvironmentID,
			DestinationID:   sqlite.DestinationID,
			DestinationType: sqlite.DestinationType,
		}

		return a10Owned(ctx, row, teamID)
	}
	if db.IsNotFound(err) {
		return a10Row{}, false, nil
	}

	return a10Row{}, false, fmt.Errorf("load the database %s: %w", uuid, err)
}

// a10Owned reports whether the agent chain of a database leads to teamID.
func a10Owned(ctx context.Context, row a10Row, teamID int64) (a10Row, bool, error) {
	if a11bTrashed(row.Model) {
		return a10Row{}, false, nil
	}
	if row.EnvironmentID == nil {
		return a10Row{}, false, nil
	}
	environment, err := model.Query[models.Environment]().WhereEq("id", *row.EnvironmentID).First(ctx)
	if db.IsNotFound(err) {
		return a10Row{}, false, nil
	}
	if err != nil {
		return a10Row{}, false, fmt.Errorf("load the environment of the database %s: %w", row.UUID, err)
	}
	project, err := model.Query[models.Project]().WhereEq("id", environment.ProjectID).First(ctx)
	if db.IsNotFound(err) {
		return a10Row{}, false, nil
	}
	if err != nil {
		return a10Row{}, false, fmt.Errorf("load the project of the database %s: %w", row.UUID, err)
	}
	if project.TeamID != teamID {
		return a10Row{}, false, nil
	}

	return row, true, nil
}
