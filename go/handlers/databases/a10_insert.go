package databases

import (
	"context"
	"encoding/json"
	"fmt"

	"go.laravel.com/crypt"
	"go.laravel.com/model"

	"app/models"
)

// a10Insert writes one database of the engine with the defaults of the PHP
// helper of that engine, then applies the request fields over them.
func a10Insert(ctx context.Context, engine A10Engine, input map[string]any, environmentID int64, destination a10HandlerDestination, destinationType string) (string, error) {
	switch engine {
	case A10Postgresql:
		database := &models.StandalonePostgresql{
			EnvironmentID:    &environmentID,
			DestinationID:    destination.ID,
			DestinationType:  destinationType,
			PostgresPassword: crypt.NewEncrypted(a10InputString(input, "postgres_password", a10Password())),
			PostgresConf:     a10InputPointer(input, "postgres_conf"),
		}
		if err := a10ApplyInput(input, database); err != nil {
			return "", err
		}
		if err := model.Create(ctx, database); err != nil {
			return "", fmt.Errorf("create a PostgreSQL database: %w", err)
		}

		return a10DefaultName(input, "postgresql-database-", &database.Name, func() error { return model.Save(ctx, database) }, database.UUID)
	case A10Redis:
		database := &models.StandaloneRedis{
			EnvironmentID:   &environmentID,
			DestinationID:   destination.ID,
			DestinationType: destinationType,
			RedisConf:       a10InputPointer(input, "redis_conf"),
		}
		if err := a10ApplyInput(input, database); err != nil {
			return "", err
		}
		if err := model.Create(ctx, database); err != nil {
			return "", fmt.Errorf("create a Redis database: %w", err)
		}

		return a10DefaultName(input, "redis-database-", &database.Name, func() error { return model.Save(ctx, database) }, database.UUID)
	case A10Mongodb:
		database := &models.StandaloneMongodb{
			EnvironmentID:           &environmentID,
			DestinationID:           destination.ID,
			DestinationType:         destinationType,
			MongoInitdbRootPassword: crypt.NewEncrypted(a10InputString(input, "mongo_initdb_root_password", a10Password())),
			MongoConf:               a10InputPointer(input, "mongo_conf"),
		}
		if err := a10ApplyInput(input, database); err != nil {
			return "", err
		}
		if err := model.Create(ctx, database); err != nil {
			return "", fmt.Errorf("create a MongoDB database: %w", err)
		}

		return a10DefaultName(input, "mongodb-database-", &database.Name, func() error { return model.Save(ctx, database) }, database.UUID)
	case A10Mysql:
		database := &models.StandaloneMysql{
			EnvironmentID:     &environmentID,
			DestinationID:     destination.ID,
			DestinationType:   destinationType,
			MysqlRootPassword: crypt.NewEncrypted(a10InputString(input, "mysql_root_password", a10Password())),
			MysqlPassword:     crypt.NewEncrypted(a10InputString(input, "mysql_password", a10Password())),
			MysqlConf:         a10InputPointer(input, "mysql_conf"),
		}
		if err := a10ApplyInput(input, database); err != nil {
			return "", err
		}
		if err := model.Create(ctx, database); err != nil {
			return "", fmt.Errorf("create a MySQL database: %w", err)
		}

		return a10DefaultName(input, "mysql-database-", &database.Name, func() error { return model.Save(ctx, database) }, database.UUID)
	case A10Mariadb:
		database := &models.StandaloneMariadb{
			EnvironmentID:       &environmentID,
			DestinationID:       destination.ID,
			DestinationType:     destinationType,
			MariadbRootPassword: crypt.NewEncrypted(a10InputString(input, "mariadb_root_password", a10Password())),
			MariadbPassword:     crypt.NewEncrypted(a10InputString(input, "mariadb_password", a10Password())),
			MariadbConf:         a10InputPointer(input, "mariadb_conf"),
		}
		if err := a10ApplyInput(input, database); err != nil {
			return "", err
		}
		if err := model.Create(ctx, database); err != nil {
			return "", fmt.Errorf("create a MariaDB database: %w", err)
		}

		return a10DefaultName(input, "mariadb-database-", &database.Name, func() error { return model.Save(ctx, database) }, database.UUID)
	case A10Keydb:
		database := &models.StandaloneKeydb{
			EnvironmentID:   &environmentID,
			DestinationID:   destination.ID,
			DestinationType: destinationType,
			KeydbPassword:   crypt.NewEncrypted(a10InputString(input, "keydb_password", a10Password())),
			KeydbConf:       a10InputPointer(input, "keydb_conf"),
		}
		if err := a10ApplyInput(input, database); err != nil {
			return "", err
		}
		if err := model.Create(ctx, database); err != nil {
			return "", fmt.Errorf("create a KeyDB database: %w", err)
		}

		return a10DefaultName(input, "keydb-database-", &database.Name, func() error { return model.Save(ctx, database) }, database.UUID)
	case A10Dragonfly:
		database := &models.StandaloneDragonfly{
			EnvironmentID:     &environmentID,
			DestinationID:     destination.ID,
			DestinationType:   destinationType,
			DragonflyPassword: crypt.NewEncrypted(a10InputString(input, "dragonfly_password", a10Password())),
		}
		if err := a10ApplyInput(input, database); err != nil {
			return "", err
		}
		if err := model.Create(ctx, database); err != nil {
			return "", fmt.Errorf("create a Dragonfly database: %w", err)
		}

		return a10DefaultName(input, "dragonfly-database-", &database.Name, func() error { return model.Save(ctx, database) }, database.UUID)
	case A10Clickhouse:
		database := &models.StandaloneClickhouse{
			EnvironmentID:           &environmentID,
			DestinationID:           destination.ID,
			DestinationType:         destinationType,
			ClickhouseAdminPassword: crypt.NewEncrypted(a10InputString(input, "clickhouse_admin_password", a10Password())),
		}
		if err := a10ApplyInput(input, database); err != nil {
			return "", err
		}
		if err := model.Create(ctx, database); err != nil {
			return "", fmt.Errorf("create a Clickhouse database: %w", err)
		}

		return a10DefaultName(input, "clickhouse-database-", &database.Name, func() error { return model.Save(ctx, database) }, database.UUID)
	case A10Sqlite:
		database := &models.StandaloneSqlite{
			EnvironmentID:   &environmentID,
			DestinationID:   destination.ID,
			DestinationType: destinationType,
			Image:           "peakimages/sqlite:3.54.1-v0.2.0",
		}
		if err := a10ApplyInput(input, database); err != nil {
			return "", err
		}
		if err := model.Create(ctx, database); err != nil {
			return "", fmt.Errorf("create a SQLite database: %w", err)
		}

		return a10DefaultName(input, "sqlite-database-", &database.Name, func() error { return model.Save(ctx, database) }, database.UUID)
	}

	return "", fmt.Errorf("invalid database type %q", engine)
}

// a10DefaultName gives a database the name of the PHP helper, which is the
// engine prefix and the public id it got when it was created.
func a10DefaultName(input map[string]any, prefix string, name *string, save func() error, uuid string) (string, error) {
	if a10String(input["name"]) != "" {
		return uuid, nil
	}
	*name = prefix + uuid
	if err := save(); err != nil {
		return "", fmt.Errorf("name the database %s: %w", uuid, err)
	}

	return uuid, nil
}

// a10ApplyInput writes the request fields onto the model struct. Fields that the
// model hides from JSON, a password or a configuration block, are set by
// a10Insert before this call.
func a10ApplyInput(input map[string]any, target any) error {
	encoded, err := json.Marshal(input)
	if err != nil {
		return fmt.Errorf("encode the create request: %w", err)
	}
	if err := json.Unmarshal(encoded, target); err != nil {
		return fmt.Errorf("apply the create request: %w", err)
	}

	return nil
}
