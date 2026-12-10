package databases

// U-06: the database settings screens. The loader reads a standalone database
// of any engine from its environment, and builds the field lists of the general
// screen. The values mirror the per-engine Livewire components of
// App\Livewire\Project\Database.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/teamscope"
	"app/models"
	"app/policies"
)

// The validation patterns of Application\Support\ValidationPatterns.
var (
	u06NamePattern        = regexp.MustCompile(`^[\p{L}\p{M}\p{N}\s\-_.@/&()#,:+]+$`)
	u06DescriptionPattern = regexp.MustCompile(`^[\p{L}\p{M}\p{N}\s\-_.,!?()'"+=*@/&]+$`)
	u06IdentifierPattern  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,62}$`)
	u06PasswordPattern    = regexp.MustCompile(`^[A-Za-z0-9!@#%^*()_+\-=\[\]{}:,.?/~]+$`)
	u06PortMappingPattern = regexp.MustCompile(`^\d+(:\d+)?(,\d+(:\d+)?)*$`)
	u06SqliteFilesPattern = regexp.MustCompile(`^[A-Za-z0-9._-]+(,[A-Za-z0-9._-]+)*$`)
)

// u06InitScript is one SQL file of the PostgreSQL initialization scripts.
type u06InitScript struct {
	Filename string `json:"filename"`
	Content  string `json:"content"`
}

// U06Field is one labelled input of the general screen.
type U06Field struct {
	Name        string `json:"name"`
	Label       string `json:"label"`
	Type        string `json:"type"`
	Value       string `json:"value"`
	Placeholder string `json:"placeholder"`
	Hint        string `json:"hint"`
	Required    bool   `json:"required"`
	ReadOnly    bool   `json:"readOnly"`
}

// U06Access is the public access part of the screen.
type U06Access struct {
	HasAccess         bool    `json:"hasAccess"`
	IsPublic          bool    `json:"isPublic"`
	PublicPort        string  `json:"publicPort"`
	PublicPortTimeout string  `json:"publicPortTimeout"`
	PortsMappings     string  `json:"portsMappings"`
	InternalURL       *string `json:"internalUrl"`
	PublicURL         *string `json:"publicUrl"`
	SSLEnabled        bool    `json:"sslEnabled"`
	SSLMode           string  `json:"sslMode"`
}

// U06Container is the container part of the screen.
type U06Container struct {
	CustomDockerRunOptions string `json:"customDockerRunOptions"`
	IsLogDrainEnabled      bool   `json:"isLogDrainEnabled"`
}

// u06Database is a standalone database of any engine.
type u06Database struct {
	Model  any
	Type   string
	Table  string
	Label  string
	ID     int64
	UUID   string
	Name   string
	Status string

	Image                  string
	Description            *string
	IsPublic               bool
	PublicPort             *int32
	PublicPortTimeout      *int32
	PortsMappings          *string
	IsLogDrainEnabled      bool
	CustomDockerRunOptions *string
	StartedAt              *time.Time
	EnableSSL              bool
	SSLMode                string

	EnvironmentID   int64
	DestinationType string
	DestinationID   int64

	// Conf is the engine configuration textarea, when the engine has one.
	Conf        *string
	ConfColumn  string
	ConfLabel   string
	InitScripts []u06InitScript

	// credentials and initialization are the engine fields of the screen.
	credentials    []U06Field
	initialization []U06Field
}

// u06Find loads the database of the route inside the environment of the session
// team. A database of another team is not found.
func u06Find(r *web.Request) (*u06Database, *web.Response) {
	teamID, ok := teamscope.U006SessionTeamID(r)
	if !ok {
		return nil, web.Redirect("/team/select")
	}

	project, err := model.Query[models.Project]().
		WhereEq("team_id", teamID).
		WhereEq("uuid", r.PathValue("project_uuid")).
		First(r)
	if db.IsNotFound(err) {
		return nil, web.Abort(http.StatusNotFound)
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("load project %q: %w", r.PathValue("project_uuid"), err))
	}

	environment, err := model.Query[models.Environment]().
		WhereEq("project_id", project.ID).
		WhereEq("uuid", r.PathValue("environment_uuid")).
		First(r)
	if db.IsNotFound(err) {
		return nil, web.Abort(http.StatusNotFound)
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("load environment %q: %w", r.PathValue("environment_uuid"), err))
	}

	database, err := u06LoadDatabase(r.Context(), environment.ID, r.PathValue("database_uuid"))
	if err != nil {
		return nil, web.Fail(err)
	}
	if database == nil {
		return nil, web.Abort(http.StatusNotFound)
	}

	return database, nil
}

// u06LoadDatabase reads the row of the route from the table of its engine.
func u06LoadDatabase(ctx context.Context, environmentID int64, uuid string) (*u06Database, error) {
	load := func(table string) (*u06Database, error) {
		exists, err := db.Table(table).
			WhereEq("environment_id", environmentID).
			WhereEq("uuid", uuid).
			WhereNull("deleted_at").
			Exists(ctx)
		if err != nil {
			return nil, fmt.Errorf("look up database %s in %s: %w", uuid, table, err)
		}
		if !exists {
			return nil, nil
		}

		return &u06Database{}, nil
	}

	for _, table := range []string{
		"standalone_postgresqls", "standalone_mysqls", "standalone_mariadbs", "standalone_mongodbs",
		"standalone_redis", "standalone_keydbs", "standalone_dragonflies", "standalone_clickhouses",
		"standalone_sqlites",
	} {
		found, err := load(table)
		if err != nil || found == nil {
			if err != nil {
				return nil, err
			}
			continue
		}

		return u06LoadFrom(ctx, table, environmentID, uuid)
	}

	return nil, nil
}

func u06LoadFrom(ctx context.Context, table string, environmentID int64, uuid string) (*u06Database, error) {
	database := &u06Database{Table: table, UUID: uuid, EnvironmentID: environmentID}

	switch table {
	case "standalone_postgresqls":
		row, err := model.Query[models.StandalonePostgresql]().WhereEq("environment_id", environmentID).WhereEq("uuid", uuid).First(ctx)
		if err != nil {
			return nil, fmt.Errorf("load PostgreSQL database %s: %w", uuid, err)
		}
		database.Model = &row
		database.Type, database.Label = "standalone-postgresql", "PostgreSQL"
		database.ID, database.Name, database.Status, database.Image = row.ID, row.Name, row.Status, row.Image
		database.Description, database.IsPublic, database.PublicPort = row.Description, row.IsPublic, row.PublicPort
		database.PublicPortTimeout, database.PortsMappings = row.PublicPortTimeout, row.PortsMappings
		database.IsLogDrainEnabled, database.CustomDockerRunOptions = row.IsLogDrainEnabled, row.CustomDockerRunOptions
		database.StartedAt, database.EnableSSL, database.SSLMode = row.StartedAt, row.EnableSSL, row.SSLMode
		database.DestinationType, database.DestinationID = row.DestinationType, row.DestinationID
		database.Conf, database.ConfColumn, database.ConfLabel = row.PostgresConf, "postgres_conf", "Custom PostgreSQL configuration"
		database.InitScripts = u06InitScripts(row.InitScripts)
		database.credentials = []U06Field{
			{Name: "postgres_user", Label: "Username", Type: "text", Value: row.PostgresUser, Placeholder: "If empty: postgres"},
			{Name: "postgres_password", Label: "Password", Type: "password", Value: row.PostgresPassword.Value, Required: true},
			{Name: "postgres_db", Label: "Initial database", Type: "text", Value: row.PostgresDb, Placeholder: "If empty, it will match the username.", ReadOnly: row.StartedAt != nil},
		}
		database.initialization = []U06Field{
			{Name: "postgres_initdb_args", Label: "Initial database arguments", Type: "text", Value: u06StringValue(row.PostgresInitdbArgs), Placeholder: "Leave empty to use the image default."},
			{Name: "postgres_host_auth_method", Label: "Host authentication method", Type: "text", Value: u06StringValue(row.PostgresHostAuthMethod), Placeholder: "Leave empty to use the image default."},
		}
	case "standalone_mysqls":
		row, err := model.Query[models.StandaloneMysql]().WhereEq("environment_id", environmentID).WhereEq("uuid", uuid).First(ctx)
		if err != nil {
			return nil, fmt.Errorf("load MySQL database %s: %w", uuid, err)
		}
		database.Model = &row
		database.Type, database.Label = "standalone-mysql", "MySQL"
		database.ID, database.Name, database.Status, database.Image = row.ID, row.Name, row.Status, row.Image
		database.Description, database.IsPublic, database.PublicPort = row.Description, row.IsPublic, row.PublicPort
		database.PublicPortTimeout, database.PortsMappings = row.PublicPortTimeout, row.PortsMappings
		database.IsLogDrainEnabled, database.CustomDockerRunOptions = row.IsLogDrainEnabled, row.CustomDockerRunOptions
		database.StartedAt, database.EnableSSL, database.SSLMode = row.StartedAt, row.EnableSSL, row.SSLMode
		database.DestinationType, database.DestinationID = row.DestinationType, row.DestinationID
		database.Conf, database.ConfColumn, database.ConfLabel = row.MysqlConf, "mysql_conf", "Custom MySQL configuration"
		database.credentials = []U06Field{
			{Name: "mysql_root_password", Label: "Root password", Type: "password", Value: row.MysqlRootPassword.Value, Required: true},
			{Name: "mysql_user", Label: "Normal user", Type: "text", Value: row.MysqlUser, Placeholder: "If empty: mysql"},
			{Name: "mysql_password", Label: "Normal user password", Type: "password", Value: row.MysqlPassword.Value, Required: true},
			{Name: "mysql_database", Label: "Initial database", Type: "text", Value: row.MysqlDatabase, Placeholder: "If empty, it will match the username.", ReadOnly: row.StartedAt != nil},
		}
	case "standalone_mariadbs":
		row, err := model.Query[models.StandaloneMariadb]().WhereEq("environment_id", environmentID).WhereEq("uuid", uuid).First(ctx)
		if err != nil {
			return nil, fmt.Errorf("load MariaDB database %s: %w", uuid, err)
		}
		database.Model = &row
		database.Type, database.Label = "standalone-mariadb", "MariaDB"
		database.ID, database.Name, database.Status, database.Image = row.ID, row.Name, row.Status, row.Image
		database.Description, database.IsPublic, database.PublicPort = row.Description, row.IsPublic, row.PublicPort
		database.PublicPortTimeout, database.PortsMappings = row.PublicPortTimeout, row.PortsMappings
		database.IsLogDrainEnabled, database.CustomDockerRunOptions = row.IsLogDrainEnabled, row.CustomDockerRunOptions
		database.StartedAt, database.EnableSSL = row.StartedAt, row.EnableSSL
		database.DestinationType, database.DestinationID = row.DestinationType, row.DestinationID
		database.Conf, database.ConfColumn, database.ConfLabel = row.MariadbConf, "mariadb_conf", "Custom MariaDB configuration"
		database.credentials = []U06Field{
			{Name: "mariadb_root_password", Label: "Root password", Type: "password", Value: row.MariadbRootPassword.Value, Required: true},
			{Name: "mariadb_user", Label: "Normal user", Type: "text", Value: row.MariadbUser, Placeholder: "If empty: mariadb"},
			{Name: "mariadb_password", Label: "Normal user password", Type: "password", Value: row.MariadbPassword.Value, Required: true},
			{Name: "mariadb_database", Label: "Initial database", Type: "text", Value: row.MariadbDatabase, Placeholder: "If empty, it will match the username.", ReadOnly: row.StartedAt != nil},
		}
	case "standalone_mongodbs":
		row, err := model.Query[models.StandaloneMongodb]().WhereEq("environment_id", environmentID).WhereEq("uuid", uuid).First(ctx)
		if err != nil {
			return nil, fmt.Errorf("load MongoDB database %s: %w", uuid, err)
		}
		database.Model = &row
		database.Type, database.Label = "standalone-mongodb", "MongoDB"
		database.ID, database.Name, database.Status, database.Image = row.ID, row.Name, row.Status, row.Image
		database.Description, database.IsPublic, database.PublicPort = row.Description, row.IsPublic, row.PublicPort
		database.PublicPortTimeout, database.PortsMappings = row.PublicPortTimeout, row.PortsMappings
		database.IsLogDrainEnabled, database.CustomDockerRunOptions = row.IsLogDrainEnabled, row.CustomDockerRunOptions
		database.StartedAt, database.EnableSSL, database.SSLMode = row.StartedAt, row.EnableSSL, row.SSLMode
		database.DestinationType, database.DestinationID = row.DestinationType, row.DestinationID
		database.Conf, database.ConfColumn, database.ConfLabel = row.MongoConf, "mongo_conf", "Custom MongoDB configuration"
		usernameLabel, passwordLabel, databaseLabel := "Username", "Password", "Database"
		if row.StartedAt != nil {
			usernameLabel, passwordLabel, databaseLabel = "Initial username", "Initial password", "Initial database"
		}
		database.credentials = []U06Field{
			{Name: "mongo_initdb_root_username", Label: usernameLabel, Type: "text", Value: row.MongoInitdbRootUsername, Placeholder: "If empty: root"},
			{Name: "mongo_initdb_root_password", Label: passwordLabel, Type: "password", Value: row.MongoInitdbRootPassword.Value, Required: true},
			{Name: "mongo_initdb_database", Label: databaseLabel, Type: "text", Value: row.MongoInitdbDatabase, Placeholder: "If empty: mongodb"},
		}
	case "standalone_redis":
		row, err := model.Query[models.StandaloneRedis]().WhereEq("environment_id", environmentID).WhereEq("uuid", uuid).First(ctx)
		if err != nil {
			return nil, fmt.Errorf("load Redis database %s: %w", uuid, err)
		}
		database.Model = &row
		database.Type, database.Label = "standalone-redis", "Redis"
		database.ID, database.Name, database.Status, database.Image = row.ID, row.Name, row.Status, row.Image
		database.Description, database.IsPublic, database.PublicPort = row.Description, row.IsPublic, row.PublicPort
		database.PublicPortTimeout, database.PortsMappings = row.PublicPortTimeout, row.PortsMappings
		database.IsLogDrainEnabled, database.CustomDockerRunOptions = row.IsLogDrainEnabled, row.CustomDockerRunOptions
		database.StartedAt, database.EnableSSL = row.StartedAt, row.EnableSSL
		database.DestinationType, database.DestinationID = row.DestinationType, row.DestinationID
		database.Conf, database.ConfColumn, database.ConfLabel = row.RedisConf, "redis_conf", "Custom Redis / Valkey configuration"
		username, password, err := u06RedisCredentials(ctx, database.ID)
		if err != nil {
			return nil, err
		}
		database.credentials = []U06Field{
			{Name: "redis_username", Label: "Username", Type: "text", Value: username, Placeholder: "If empty: default"},
			{Name: "redis_password", Label: "Password", Type: "password", Value: password},
		}
	case "standalone_keydbs":
		row, err := model.Query[models.StandaloneKeydb]().WhereEq("environment_id", environmentID).WhereEq("uuid", uuid).First(ctx)
		if err != nil {
			return nil, fmt.Errorf("load KeyDB database %s: %w", uuid, err)
		}
		database.Model = &row
		database.Type, database.Label = "standalone-keydb", "KeyDB"
		database.ID, database.Name, database.Status, database.Image = row.ID, row.Name, row.Status, row.Image
		database.Description, database.IsPublic, database.PublicPort = row.Description, row.IsPublic, row.PublicPort
		database.PublicPortTimeout, database.PortsMappings = row.PublicPortTimeout, row.PortsMappings
		database.IsLogDrainEnabled, database.CustomDockerRunOptions = row.IsLogDrainEnabled, row.CustomDockerRunOptions
		database.StartedAt, database.EnableSSL = row.StartedAt, row.EnableSSL
		database.DestinationType, database.DestinationID = row.DestinationType, row.DestinationID
		database.Conf, database.ConfColumn, database.ConfLabel = row.KeydbConf, "keydb_conf", "Custom KeyDB configuration"
		database.credentials = []U06Field{
			{Name: "keydb_password", Label: "Password", Type: "password", Value: row.KeydbPassword.Value},
		}
	case "standalone_dragonflies":
		row, err := model.Query[models.StandaloneDragonfly]().WhereEq("environment_id", environmentID).WhereEq("uuid", uuid).First(ctx)
		if err != nil {
			return nil, fmt.Errorf("load Dragonfly database %s: %w", uuid, err)
		}
		database.Model = &row
		database.Type, database.Label = "standalone-dragonfly", "Dragonfly"
		database.ID, database.Name, database.Status, database.Image = row.ID, row.Name, row.Status, row.Image
		database.Description, database.IsPublic, database.PublicPort = row.Description, row.IsPublic, row.PublicPort
		database.PublicPortTimeout, database.PortsMappings = row.PublicPortTimeout, row.PortsMappings
		database.IsLogDrainEnabled, database.CustomDockerRunOptions = row.IsLogDrainEnabled, row.CustomDockerRunOptions
		database.StartedAt, database.EnableSSL = row.StartedAt, row.EnableSSL
		database.DestinationType, database.DestinationID = row.DestinationType, row.DestinationID
		database.credentials = []U06Field{
			{Name: "dragonfly_password", Label: "Password", Type: "password", Value: row.DragonflyPassword.Value},
		}
	case "standalone_clickhouses":
		row, err := model.Query[models.StandaloneClickhouse]().WhereEq("environment_id", environmentID).WhereEq("uuid", uuid).First(ctx)
		if err != nil {
			return nil, fmt.Errorf("load ClickHouse database %s: %w", uuid, err)
		}
		database.Model = &row
		database.Type, database.Label = "standalone-clickhouse", "ClickHouse"
		database.ID, database.Name, database.Status, database.Image = row.ID, row.Name, row.Status, row.Image
		database.Description, database.IsPublic, database.PublicPort = row.Description, row.IsPublic, row.PublicPort
		database.PublicPortTimeout, database.PortsMappings = row.PublicPortTimeout, row.PortsMappings
		database.IsLogDrainEnabled, database.CustomDockerRunOptions = row.IsLogDrainEnabled, row.CustomDockerRunOptions
		database.StartedAt = row.StartedAt
		database.DestinationType, database.DestinationID = row.DestinationType, row.DestinationID
		usernameLabel, passwordLabel := "Username", "Password"
		if row.StartedAt != nil {
			usernameLabel, passwordLabel = "Initial username", "Initial password"
		}
		database.credentials = []U06Field{
			{Name: "clickhouse_admin_user", Label: usernameLabel, Type: "text", Value: row.ClickhouseAdminUser, Placeholder: "If empty: default"},
			{Name: "clickhouse_admin_password", Label: passwordLabel, Type: "password", Value: row.ClickhouseAdminPassword.Value},
		}
	case "standalone_sqlites":
		row, err := model.Query[models.StandaloneSqlite]().WhereEq("environment_id", environmentID).WhereEq("uuid", uuid).First(ctx)
		if err != nil {
			return nil, fmt.Errorf("load SQLite database %s: %w", uuid, err)
		}
		database.Model = &row
		database.Type, database.Label = "standalone-sqlite", "SQLite"
		database.ID, database.Name, database.Status, database.Image = row.ID, row.Name, row.Status, row.Image
		database.Description, database.IsLogDrainEnabled = row.Description, row.IsLogDrainEnabled
		database.CustomDockerRunOptions = row.CustomDockerRunOptions
		database.StartedAt = row.StartedAt
		database.DestinationType, database.DestinationID = row.DestinationType, row.DestinationID
		database.credentials = []U06Field{
			{Name: "sqlite_databases", Label: "File names", Type: "text", Value: row.SqliteDatabases, Required: true, Placeholder: "database.sqlite"},
		}
	default:
		return nil, fmt.Errorf("database %s has the unknown table %q", uuid, table)
	}

	return database, nil
}

// u06InitScripts decodes the init_scripts JSON column.
func u06InitScripts(value *db.JSON[[]any]) []u06InitScript {
	if value == nil {
		return []u06InitScript{}
	}

	scripts := make([]u06InitScript, 0, len(value.V))
	for _, item := range value.V {
		entry, ok := item.(map[string]any)
		if !ok {
			continue
		}
		filename, _ := entry["filename"].(string)
		content, _ := entry["content"].(string)
		scripts = append(scripts, u06InitScript{Filename: filename, Content: content})
	}

	return scripts
}

// u06RedisCredentials reads the runtime variables that hold the user and
// password of a Redis database.
func u06RedisCredentials(ctx context.Context, id int64) (string, string, error) {
	var username, password string
	for _, key := range []string{"REDIS_USERNAME", "REDIS_PASSWORD"} {
		variable, err := model.Query[models.EnvironmentVariable]().
			WhereEq("resourceable_type", "App\\Models\\StandaloneRedis").
			WhereEq("resourceable_id", id).
			WhereEq("key", key).
			First(ctx)
		if db.IsNotFound(err) {
			continue
		}
		if err != nil {
			return "", "", fmt.Errorf("load %s of Redis database %d: %w", key, id, err)
		}
		value := ""
		if variable.Value != nil {
			value = variable.Value.Value
		}
		if key == "REDIS_USERNAME" {
			username = value
		} else {
			password = value
		}
	}

	return username, password, nil
}

// credential is the stored value of one credential field of the screen.
func (d *u06Database) credential(name string) string {
	for _, field := range d.credentials {
		if field.Name == name {
			return field.Value
		}
	}

	return ""
}

// u06CanUpdate reports whether the user may change the database.
func u06CanUpdate(r *web.Request, database *u06Database) (bool, error) {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return false, nil
	}

	return auth.Allows(r.Context(), user, policies.UpdateDatabase(database.resource()))
}

// u06CanDeploy reports whether the user may start, stop, and restart it.
func u06CanDeploy(r *web.Request, database *u06Database) (bool, error) {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return false, nil
	}

	return auth.Allows(r.Context(), user, policies.DeployDatabase(database.resource()))
}

// resource is the database as the shared resource interface and the policies
// see it.
func (d *u06Database) resource() models.Resource {
	return d.Model.(models.Resource)
}

// u06TeamID is the team of the session, for the audit event of an action.
func u06TeamID(r *web.Request) int64 {
	if teamID, ok := teamscope.U006SessionTeamID(r); ok {
		return teamID
	}

	return 0
}

// u06StringValue reads an optional column.
func u06StringValue(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

// u06Int32Value reads an optional integer column as an input value.
func u06Int32Value(value *int32) string {
	if value == nil {
		return ""
	}

	return strconv.Itoa(int(*value))
}

// u06Server loads the server of the destination, and its address.
func u06Server(ctx context.Context, database *u06Database) (*models.Server, error) {
	var serverID int64
	switch database.DestinationType {
	case "App\\Models\\SwarmDocker", "swarm":
		destination, err := model.Query[models.SwarmDocker]().WhereEq("id", database.DestinationID).First(ctx)
		if db.IsNotFound(err) {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("load the swarm destination of database %s: %w", database.UUID, err)
		}
		serverID = destination.ServerID
	default:
		destination, err := model.Query[models.StandaloneDocker]().WhereEq("id", database.DestinationID).First(ctx)
		if db.IsNotFound(err) {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("load the destination of database %s: %w", database.UUID, err)
		}
		serverID = destination.ServerID
	}

	server, err := model.Query[models.Server]().WhereEq("id", serverID).With("settings").First(ctx)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load the server of database %s: %w", database.UUID, err)
	}

	return &server, nil
}

// u06URLs builds the internal and public connection URLs of the database.
func u06URLs(ctx context.Context, database *u06Database) (internal, public *string, err error) {
	server, err := u06Server(ctx, database)
	if err != nil {
		return nil, nil, err
	}
	var host *string
	if server != nil && server.IP != "" {
		address := server.IP
		host = &address
	}

	switch row := database.Model.(type) {
	case *models.StandalonePostgresql:
		value := row.InternalDBURL()
		internal = &value
		public = row.ExternalDBURL(host)
	case *models.StandaloneMysql:
		value := row.InternalDBURL()
		internal = &value
		public = row.ExternalDBURL(host)
	case *models.StandaloneMariadb:
		value := row.InternalDBURL()
		internal = &value
		public = row.ExternalDBURL(host)
	case *models.StandaloneMongodb:
		value := row.InternalDBURL()
		internal = &value
		public = row.ExternalDBURL(host)
	case *models.StandaloneKeydb:
		value := row.InternalDBURL()
		internal = &value
		public = row.ExternalDBURL(host)
	case *models.StandaloneDragonfly:
		value := row.InternalDBURL()
		internal = &value
		public = row.ExternalDBURL(host)
	case *models.StandaloneClickhouse:
		value := row.InternalDBURL()
		internal = &value
		public = row.ExternalDBURL(host)
	case *models.StandaloneRedis:
		username, password, err := u06RedisCredentials(ctx, database.ID)
		if err != nil {
			return nil, nil, err
		}
		value := row.InternalDBURL(username, password)
		internal = &value
		public = row.ExternalDBURL(host, username, password)
	}

	return internal, public, nil
}

// u06DecodeInitScripts reads the JSON that the script editor posts.
func u06DecodeInitScripts(value string) ([]u06InitScript, error) {
	if strings.TrimSpace(value) == "" {
		return []u06InitScript{}, nil
	}
	var scripts []u06InitScript
	if err := json.Unmarshal([]byte(value), &scripts); err != nil {
		return nil, fmt.Errorf("decode the initialization scripts: %w", err)
	}
	clean := make([]u06InitScript, 0, len(scripts))
	for _, script := range scripts {
		if strings.TrimSpace(script.Filename) == "" && strings.TrimSpace(script.Content) == "" {
			continue
		}
		clean = append(clean, script)
	}

	return clean, nil
}
