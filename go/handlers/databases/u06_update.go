package databases

// U-06: the save of the general screen. It validates the values of the engine,
// writes the row through the F-14 helper (a database can be row 0: the instance
// database), and flashes the toast that the Livewire component dispatches.

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"app/models"
	"app/policies"
)

// U06UpdateRequest is the general form. Every engine posts its own fields; the
// fields of the other engines stay empty.
type U06UpdateRequest struct {
	Name        string  `json:"name"`
	Description *string `json:"description"`
	Image       string  `json:"image"`

	PublicPort        *string `json:"public_port"`
	PublicPortTimeout *string `json:"public_port_timeout"`
	PortsMappings     *string `json:"ports_mappings"`
	IsPublic          *string `json:"is_public"`
	IsLogDrainEnabled *string `json:"is_log_drain_enabled"`

	CustomDockerRunOptions *string `json:"custom_docker_run_options"`
	InitScripts            *string `json:"init_scripts"`

	PostgresUser           *string `json:"postgres_user"`
	PostgresPassword       *string `json:"postgres_password"`
	PostgresDb             *string `json:"postgres_db"`
	PostgresInitdbArgs     *string `json:"postgres_initdb_args"`
	PostgresHostAuthMethod *string `json:"postgres_host_auth_method"`
	PostgresConf           *string `json:"postgres_conf"`

	MysqlRootPassword *string `json:"mysql_root_password"`
	MysqlUser         *string `json:"mysql_user"`
	MysqlPassword     *string `json:"mysql_password"`
	MysqlDatabase     *string `json:"mysql_database"`
	MysqlConf         *string `json:"mysql_conf"`

	MariadbRootPassword *string `json:"mariadb_root_password"`
	MariadbUser         *string `json:"mariadb_user"`
	MariadbPassword     *string `json:"mariadb_password"`
	MariadbDatabase     *string `json:"mariadb_database"`
	MariadbConf         *string `json:"mariadb_conf"`

	MongoConf               *string `json:"mongo_conf"`
	MongoInitdbRootUsername *string `json:"mongo_initdb_root_username"`
	MongoInitdbRootPassword *string `json:"mongo_initdb_root_password"`
	MongoInitdbDatabase     *string `json:"mongo_initdb_database"`

	RedisUsername *string `json:"redis_username"`
	RedisPassword *string `json:"redis_password"`
	RedisConf     *string `json:"redis_conf"`

	KeydbPassword *string `json:"keydb_password"`
	KeydbConf     *string `json:"keydb_conf"`

	DragonflyPassword *string `json:"dragonfly_password"`

	ClickhouseAdminUser     *string `json:"clickhouse_admin_user"`
	ClickhouseAdminPassword *string `json:"clickhouse_admin_password"`

	SqliteDatabases *string `json:"sqlite_databases"`
}

// U06Update answers POST of the general screen.
func U06Update(r *web.Request) *web.Response {
	database, failure := u06Find(r)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.UpdateDatabase(database.resource())); err != nil {
		return web.Fail(err)
	}

	form, err := r.Validate[U06UpdateRequest]()
	if err != nil {
		return web.Fail(err)
	}
	if problems := u06Validate(database, &form); len(problems) > 0 {
		return web.InvalidErrors(problems)
	}

	values := u06Values(database, &form)
	if len(values) > 0 {
		if err := u06Write(r.Context(), database, values); err != nil {
			return web.Fail(err)
		}
	}
	if database.Type == "standalone-redis" {
		if err := u06SaveRedisCredentials(r.Context(), database, &form); err != nil {
			return web.Fail(err)
		}
	}

	u06FlashToast(r, "success", "Database updated.")
	if form.IsPublic != nil && (strings.EqualFold(*form.IsPublic, "true") || *form.IsPublic == "1") != database.IsPublic {
		u06FlashToast(r, "success", "Restart the database for the public access change to take effect.")
	}

	return u06RedirectToDatabase(r)
}

// u06Validate checks the shared and the engine fields of the form.
func u06Validate(database *u06Database, form *U06UpdateRequest) validation.Errors {
	problems := validation.Errors{}

	add := func(field, message string) {
		problems = append(problems, validation.FieldError{Field: field, Messages: []string{message}})
	}

	name := strings.TrimSpace(form.Name)
	switch {
	case name == "":
		add("name", "The Name field is required.")
	case len([]rune(name)) < 3:
		add("name", "The Name must be at least 3 characters.")
	case len(name) > 255:
		add("name", "The Name may not be greater than 255 characters.")
	case !u06NamePattern.MatchString(name):
		add("name", "The Name may only contain letters, numbers, spaces, and -_.@/&()#,:+.")
	}

	if form.Description != nil && *form.Description != "" {
		if len(*form.Description) > 255 {
			add("description", "The Description may not be greater than 255 characters.")
		} else if !u06DescriptionPattern.MatchString(*form.Description) {
			add("description", "The Description contains characters that are not allowed.")
		}
	}

	switch {
	case strings.TrimSpace(form.Image) == "":
		add("image", "The Docker Image field is required.")
	case len(form.Image) > 255:
		add("image", "The Docker Image may not be greater than 255 characters.")
	}

	if form.PortsMappings != nil && strings.TrimSpace(*form.PortsMappings) != "" {
		compact := strings.ReplaceAll(*form.PortsMappings, " ", "")
		if !u06PortMappingPattern.MatchString(compact) {
			add("ports_mappings", "The Port Mapping must be a comma-separated list of host-to-container mappings, for example 3000:5432.")
		}
	}

	if form.PublicPort != nil && strings.TrimSpace(*form.PublicPort) != "" {
		port, err := strconv.Atoi(strings.TrimSpace(*form.PublicPort))
		switch {
		case err != nil:
			add("public_port", "The Public Port must be an integer.")
		case port < 1:
			add("public_port", "The Public Port must be at least 1.")
		case port > 65535:
			add("public_port", "The Public Port must not exceed 65535.")
		}
	}

	if form.PublicPortTimeout != nil && strings.TrimSpace(*form.PublicPortTimeout) != "" {
		timeout, err := strconv.Atoi(strings.TrimSpace(*form.PublicPortTimeout))
		switch {
		case err != nil:
			add("public_port_timeout", "The Public Port Timeout must be an integer.")
		case timeout < 1:
			add("public_port_timeout", "The Public Port Timeout must be at least 1.")
		}
	}

	if database.Type == "standalone-sqlite" {
		files := strings.TrimSpace(u06StringValue(form.SqliteDatabases))
		switch {
		case files == "":
			add("sqlite_databases", "The Database Files field is required.")
		case !u06SqliteFilesPattern.MatchString(files):
			add("sqlite_databases", "The Database Files must be comma-separated file names containing only letters, numbers, dots, dashes and underscores.")
		}
	}

	// An identifier or password keeps the pattern check only when the value
	// changes, so a legacy value that the form posts back stays editable.
	checkIdentifier := func(field, label, value string, current string) {
		if value == current {
			return
		}
		if value == "" {
			add(field, "The "+label+" field is required.")

			return
		}
		switch {
		case len(value) > 63:
			add(field, "The "+label+" may not be greater than 63 characters.")
		case value != "" && !u06IdentifierPattern.MatchString(value):
			add(field, "The "+label+" may only contain letters, digits, and underscores, and must start with a letter or underscore.")
		}
	}
	checkPassword := func(field, label, value string, current string) {
		if value == current {
			return
		}
		if value == "" {
			add(field, "The "+label+" field is required.")

			return
		}
		switch {
		case len(value) > 128:
			add(field, "The "+label+" may not be greater than 128 characters.")
		case value != "" && !u06PasswordPattern.MatchString(value):
			add(field, "The "+label+" may not contain shell-unsafe characters (backtick, $, ;, |, &, <, >, \\, quotes, spaces, or control characters).")
		}
	}

	if form.InitScripts != nil {
		scripts, err := u06DecodeInitScripts(*form.InitScripts)
		if err != nil {
			add("init_scripts", "The initialization scripts could not be read.")
		} else {
			seen := map[string]bool{}
			for _, script := range scripts {
				filename := strings.TrimSpace(script.Filename)
				if filename == "" {
					add("init_scripts", "Every initialization script needs a file name.")
					continue
				}
				if !u06InitScriptNamePattern.MatchString(filename) {
					add("init_scripts", "The file name "+filename+" may only contain letters, numbers, dots, dashes and underscores.")
				}
				if seen[filename] {
					add("init_scripts", "A script with the file name "+filename+" already exists.")
				}
				seen[filename] = true
			}
		}
	}

	switch row := database.Model.(type) {
	case *models.StandalonePostgresql:
		checkIdentifier("postgres_user", "Postgres User", u06StringValue(form.PostgresUser), row.PostgresUser)
		checkPassword("postgres_password", "Postgres Password", u06StringValue(form.PostgresPassword), row.PostgresPassword.Value)
		checkIdentifier("postgres_db", "Postgres Database", u06StringValue(form.PostgresDb), row.PostgresDb)
	case *models.StandaloneMysql:
		checkPassword("mysql_root_password", "Root Password", u06StringValue(form.MysqlRootPassword), row.MysqlRootPassword.Value)
		checkIdentifier("mysql_user", "MySQL User", u06StringValue(form.MysqlUser), row.MysqlUser)
		checkPassword("mysql_password", "MySQL Password", u06StringValue(form.MysqlPassword), row.MysqlPassword.Value)
		checkIdentifier("mysql_database", "MySQL Database", u06StringValue(form.MysqlDatabase), row.MysqlDatabase)
	case *models.StandaloneMariadb:
		checkPassword("mariadb_root_password", "Root Password", u06StringValue(form.MariadbRootPassword), row.MariadbRootPassword.Value)
		checkIdentifier("mariadb_user", "MariaDB User", u06StringValue(form.MariadbUser), row.MariadbUser)
		checkPassword("mariadb_password", "MariaDB Password", u06StringValue(form.MariadbPassword), row.MariadbPassword.Value)
		checkIdentifier("mariadb_database", "MariaDB Database", u06StringValue(form.MariadbDatabase), row.MariadbDatabase)
	case *models.StandaloneMongodb:
		checkIdentifier("mongo_initdb_root_username", "MongoDB User", u06StringValue(form.MongoInitdbRootUsername), row.MongoInitdbRootUsername)
		checkPassword("mongo_initdb_root_password", "MongoDB Password", u06StringValue(form.MongoInitdbRootPassword), row.MongoInitdbRootPassword.Value)
		checkIdentifier("mongo_initdb_database", "MongoDB Database", u06StringValue(form.MongoInitdbDatabase), row.MongoInitdbDatabase)
	case *models.StandaloneRedis:
		checkPassword("redis_password", "Redis Password", u06StringValue(form.RedisPassword), database.credential("redis_password"))
	case *models.StandaloneKeydb:
		checkPassword("keydb_password", "KeyDB Password", u06StringValue(form.KeydbPassword), row.KeydbPassword.Value)
	case *models.StandaloneDragonfly:
		checkPassword("dragonfly_password", "Dragonfly Password", u06StringValue(form.DragonflyPassword), row.DragonflyPassword.Value)
	case *models.StandaloneClickhouse:
		checkIdentifier("clickhouse_admin_user", "ClickHouse User", u06StringValue(form.ClickhouseAdminUser), row.ClickhouseAdminUser)
		checkPassword("clickhouse_admin_password", "ClickHouse Password", u06StringValue(form.ClickhouseAdminPassword), row.ClickhouseAdminPassword.Value)
	}

	return problems
}

// u06Write writes the values on the typed row of the database, so a row at id 0
// goes through the F-14 helper.
func u06Write(ctx context.Context, database *u06Database, values db.Values) error {
	var err error
	switch row := database.Model.(type) {
	case *models.StandalonePostgresql:
		err = models.F14Update(ctx, row, values)
	case *models.StandaloneMysql:
		err = models.F14Update(ctx, row, values)
	case *models.StandaloneMariadb:
		err = models.F14Update(ctx, row, values)
	case *models.StandaloneMongodb:
		err = models.F14Update(ctx, row, values)
	case *models.StandaloneRedis:
		err = models.F14Update(ctx, row, values)
	case *models.StandaloneKeydb:
		err = models.F14Update(ctx, row, values)
	case *models.StandaloneDragonfly:
		err = models.F14Update(ctx, row, values)
	case *models.StandaloneClickhouse:
		err = models.F14Update(ctx, row, values)
	case *models.StandaloneSqlite:
		err = models.F14Update(ctx, row, values)
	default:
		return fmt.Errorf("update database %s: unknown model %T", database.UUID, database.Model)
	}
	if err != nil {
		return fmt.Errorf("update database %s: %w", database.UUID, err)
	}

	return nil
}

// u06Values builds the column values of the form for the engine of the row.
func u06Values(database *u06Database, form *U06UpdateRequest) db.Values {
	values := db.Values{
		"name":                      strings.TrimSpace(form.Name),
		"description":               u06TrimmedPointer(form.Description),
		"image":                     strings.TrimSpace(form.Image),
		"is_log_drain_enabled":      u06Checkbox(form.IsLogDrainEnabled),
		"custom_docker_run_options": u06TrimmedPointer(form.CustomDockerRunOptions),
	}
	if database.Type == "standalone-sqlite" {
		values["sqlite_databases"] = u06CompactList(u06StringValue(form.SqliteDatabases))
	} else {
		values["ports_mappings"] = u06PortsMappings(form.PortsMappings)
		values["public_port"] = u06IntPointer(form.PublicPort)
		values["public_port_timeout"] = u06IntPointer(form.PublicPortTimeout)
		if form.IsPublic != nil {
			values["is_public"] = u06Checkbox(form.IsPublic)
		}
	}

	switch database.Model.(type) {
	case *models.StandalonePostgresql:
		values["postgres_user"] = u06StringValue(form.PostgresUser)
		values["postgres_password"] = crypt.NewEncrypted(u06StringValue(form.PostgresPassword))
		values["postgres_db"] = u06StringValue(form.PostgresDb)
		values["postgres_initdb_args"] = u06TrimmedPointer(form.PostgresInitdbArgs)
		values["postgres_host_auth_method"] = u06TrimmedPointer(form.PostgresHostAuthMethod)
		values["postgres_conf"] = u06TrimmedPointer(form.PostgresConf)
		if form.InitScripts != nil {
			scripts, _ := u06DecodeInitScripts(*form.InitScripts)
			values["init_scripts"] = u06InitScriptJSON(scripts)
		}
	case *models.StandaloneMysql:
		values["mysql_root_password"] = crypt.NewEncrypted(u06StringValue(form.MysqlRootPassword))
		values["mysql_user"] = u06StringValue(form.MysqlUser)
		values["mysql_password"] = crypt.NewEncrypted(u06StringValue(form.MysqlPassword))
		values["mysql_database"] = u06StringValue(form.MysqlDatabase)
		values["mysql_conf"] = u06TrimmedPointer(form.MysqlConf)
	case *models.StandaloneMariadb:
		values["mariadb_root_password"] = crypt.NewEncrypted(u06StringValue(form.MariadbRootPassword))
		values["mariadb_user"] = u06StringValue(form.MariadbUser)
		values["mariadb_password"] = crypt.NewEncrypted(u06StringValue(form.MariadbPassword))
		values["mariadb_database"] = u06StringValue(form.MariadbDatabase)
		values["mariadb_conf"] = u06TrimmedPointer(form.MariadbConf)
	case *models.StandaloneMongodb:
		values["mongo_initdb_root_username"] = u06StringValue(form.MongoInitdbRootUsername)
		values["mongo_initdb_root_password"] = crypt.NewEncrypted(u06StringValue(form.MongoInitdbRootPassword))
		values["mongo_initdb_database"] = u06StringValue(form.MongoInitdbDatabase)
		values["mongo_conf"] = u06TrimmedPointer(form.MongoConf)
	case *models.StandaloneKeydb:
		values["keydb_password"] = crypt.NewEncrypted(u06StringValue(form.KeydbPassword))
		values["keydb_conf"] = u06TrimmedPointer(form.KeydbConf)
	case *models.StandaloneDragonfly:
		values["dragonfly_password"] = crypt.NewEncrypted(u06StringValue(form.DragonflyPassword))
	case *models.StandaloneClickhouse:
		values["clickhouse_admin_user"] = u06StringValue(form.ClickhouseAdminUser)
		values["clickhouse_admin_password"] = crypt.NewEncrypted(u06StringValue(form.ClickhouseAdminPassword))
	case *models.StandaloneRedis:
		values["redis_conf"] = u06TrimmedPointer(form.RedisConf)
	}

	return values
}

// u06SaveRedisCredentials writes the runtime variables of a Redis database.
func u06SaveRedisCredentials(ctx context.Context, database *u06Database, form *U06UpdateRequest) error {
	for key, value := range map[string]*string{
		"REDIS_USERNAME": form.RedisUsername,
		"REDIS_PASSWORD": form.RedisPassword,
	} {
		if value == nil {
			continue
		}
		if err := u06SetRuntimeVariable(ctx, database, key, *value); err != nil {
			return err
		}
	}

	return nil
}

// u06SetRuntimeVariable writes one runtime environment variable of a database.
func u06SetRuntimeVariable(ctx context.Context, database *u06Database, key, value string) error {
	morph := u06MorphOf(database.Type)
	existing, err := model.Query[models.EnvironmentVariable]().
		WhereEq("resourceable_type", morph).
		WhereEq("resourceable_id", database.ID).
		WhereEq("key", key).
		First(ctx)
	if err == nil {
		if value == "" {
			return nil
		}
		if err := model.Update(ctx, &existing, db.Values{"value": crypt.NewEncrypted(value)}); err != nil {
			return fmt.Errorf("update %s of database %s: %w", key, database.UUID, err)
		}

		return nil
	}
	if !db.IsNotFound(err) {
		return fmt.Errorf("load %s of database %s: %w", key, database.UUID, err)
	}
	if value == "" {
		return nil
	}
	encrypted := crypt.NewEncrypted(value)
	variable := &models.EnvironmentVariable{
		Key:              key,
		Value:            &encrypted,
		ResourceableType: &morph,
		ResourceableID:   &database.ID,
	}
	if err := model.Create(ctx, variable); err != nil {
		return fmt.Errorf("create %s of database %s: %w", key, database.UUID, err)
	}

	return nil
}

// u06MorphOf is the PHP morph name of a standalone database type.
func u06MorphOf(databaseType string) string {
	switch databaseType {
	case "standalone-postgresql":
		return a10PostgresqlMorph
	case "standalone-mysql":
		return a10MysqlMorph
	case "standalone-mariadb":
		return a10MariadbMorph
	case "standalone-mongodb":
		return a10MongodbMorph
	case "standalone-redis":
		return a10RedisMorph
	case "standalone-keydb":
		return a10KeydbMorph
	case "standalone-dragonfly":
		return a10DragonflyMorph
	case "standalone-clickhouse":
		return a10ClickhouseMorph
	case "standalone-sqlite":
		return a10SqliteMorph
	}

	return ""
}

// u06InitScriptNamePattern is a safe file name of an initialization script.
var u06InitScriptNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// u06InitScriptJSON encodes the scripts with the index that the PHP rows hold.
func u06InitScriptJSON(scripts []u06InitScript) string {
	entries := make([]map[string]any, 0, len(scripts))
	for index, script := range scripts {
		entries = append(entries, map[string]any{
			"index":    index,
			"filename": strings.TrimSpace(script.Filename),
			"content":  script.Content,
		})
	}
	encoded, _ := json.Marshal(entries)

	return string(encoded)
}

func u06TrimmedPointer(value *string) *string {
	if value == nil {
		return nil
	}
	trimmed := strings.TrimSpace(*value)
	if trimmed == "" {
		return nil
	}

	return &trimmed
}

func u06CompactList(value string) string {
	parts := strings.Split(value, ",")
	kept := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			kept = append(kept, trimmed)
		}
	}

	return strings.Join(kept, ",")
}

func u06PortsMappings(value *string) *string {
	if value == nil {
		return nil
	}
	compact := strings.ReplaceAll(strings.TrimSpace(*value), " ", "")
	if compact == "" {
		return nil
	}

	return &compact
}

func u06IntPointer(value *string) *int32 {
	if value == nil || strings.TrimSpace(*value) == "" {
		return nil
	}
	number, err := strconv.Atoi(strings.TrimSpace(*value))
	if err != nil {
		return nil
	}

	converted := int32(number)

	return &converted
}

func u06Checkbox(value *string) bool {
	if value == nil {
		return false
	}

	return *value == "1" || strings.EqualFold(*value, "true") || strings.EqualFold(*value, "on")
}

// u06FlashToast shows the one-time toast that the Livewire components dispatch
// as an event.
func u06FlashToast(r *web.Request, kind, message string) {
	inertia.Flash(r, "toast", map[string]string{"type": kind, "message": message})
}
