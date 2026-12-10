package deploy

import (
	"context"
	"fmt"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

// a09Resource is one resource that getResourceByUuid() may return: an
// application, a service, a standalone database, or the database of a service.
type a09Resource struct {
	Kind            string
	Application     *models.Application
	Service         *models.Service
	Database        models.Resource
	ServiceDatabase *models.ServiceDatabase
	UUID            string
	Name            string
}

// a09ResourceByUUID is getResourceByUuid(): the resource with this uuid when it
// belongs to the team. An instance database is never returned.
func a09ResourceByUUID(ctx context.Context, uuid string, teamID int64) (*a09Resource, error) {
	application, err := model.Query[models.Application]().
		With("environment.project").
		WhereRelationEq("environment.project.team", "id", teamID).
		WhereNull("deleted_at").
		WhereEq("uuid", uuid).
		First(ctx)
	if err == nil {
		return &a09Resource{Kind: "application", Application: &application, UUID: application.UUID, Name: application.Name}, nil
	}
	if !db.IsNotFound(err) {
		return nil, fmt.Errorf("find application %s: %w", uuid, err)
	}

	service, err := model.Query[models.Service]().Scope(models.ServicesOfTeam(teamID)).WhereEq("uuid", uuid).First(ctx)
	if err == nil {
		return &a09Resource{Kind: "service", Service: &service, UUID: service.UUID, Name: service.Name}, nil
	}
	if !db.IsNotFound(err) {
		return nil, fmt.Errorf("find service %s: %w", uuid, err)
	}

	if resource, err := a09StandaloneDatabaseByUUID(ctx, uuid, teamID); err != nil || resource != nil {
		return resource, err
	}

	serviceDatabase, err := model.Query[models.ServiceDatabase]().
		WhereRelationEq("service.environment.project.team", "id", teamID).
		WhereEq("uuid", uuid).
		First(ctx)
	if err == nil {
		return &a09Resource{
			Kind:            "service-database",
			ServiceDatabase: &serviceDatabase,
			UUID:            serviceDatabase.UUID,
			Name:            serviceDatabase.Name,
		}, nil
	}
	if !db.IsNotFound(err) {
		return nil, fmt.Errorf("find service database %s: %w", uuid, err)
	}

	return nil, nil
}

// a09StandaloneDatabaseByUUID searches the standalone database models of the
// team. The instance database (id 0) is left out.
func a09StandaloneDatabaseByUUID(ctx context.Context, uuid string, teamID int64) (*a09Resource, error) {
	postgres, err := model.Query[models.StandalonePostgresql]().Scope(models.PostgresqlDatabasesOfTeam(teamID)).WhereEq("uuid", uuid).First(ctx)
	if err == nil {
		if postgres.ID == 0 {
			return nil, nil
		}

		return &a09Resource{Kind: "database", Database: &postgres, UUID: postgres.UUID, Name: postgres.Name}, nil
	}
	if !db.IsNotFound(err) {
		return nil, fmt.Errorf("find PostgreSQL %s: %w", uuid, err)
	}

	mysql, err := model.Query[models.StandaloneMysql]().Scope(models.MysqlDatabasesOfTeam(teamID)).WhereEq("uuid", uuid).First(ctx)
	if err == nil {
		return &a09Resource{Kind: "database", Database: &mysql, UUID: mysql.UUID, Name: mysql.Name}, nil
	}
	if !db.IsNotFound(err) {
		return nil, fmt.Errorf("find MySQL %s: %w", uuid, err)
	}

	mariadb, err := model.Query[models.StandaloneMariadb]().Scope(models.MariadbDatabasesOfTeam(teamID)).WhereEq("uuid", uuid).First(ctx)
	if err == nil {
		return &a09Resource{Kind: "database", Database: &mariadb, UUID: mariadb.UUID, Name: mariadb.Name}, nil
	}
	if !db.IsNotFound(err) {
		return nil, fmt.Errorf("find MariaDB %s: %w", uuid, err)
	}

	mongodb, err := model.Query[models.StandaloneMongodb]().Scope(models.MongodbDatabasesOfTeam(teamID)).WhereEq("uuid", uuid).First(ctx)
	if err == nil {
		return &a09Resource{Kind: "database", Database: &mongodb, UUID: mongodb.UUID, Name: mongodb.Name}, nil
	}
	if !db.IsNotFound(err) {
		return nil, fmt.Errorf("find MongoDB %s: %w", uuid, err)
	}

	redis, err := model.Query[models.StandaloneRedis]().Scope(models.RedisDatabasesOfTeam(teamID)).WhereEq("uuid", uuid).First(ctx)
	if err == nil {
		return &a09Resource{Kind: "database", Database: &redis, UUID: redis.UUID, Name: redis.Name}, nil
	}
	if !db.IsNotFound(err) {
		return nil, fmt.Errorf("find Redis %s: %w", uuid, err)
	}

	keydb, err := model.Query[models.StandaloneKeydb]().Scope(models.KeydbDatabasesOfTeam(teamID)).WhereEq("uuid", uuid).First(ctx)
	if err == nil {
		return &a09Resource{Kind: "database", Database: &keydb, UUID: keydb.UUID, Name: keydb.Name}, nil
	}
	if !db.IsNotFound(err) {
		return nil, fmt.Errorf("find KeyDB %s: %w", uuid, err)
	}

	dragonfly, err := model.Query[models.StandaloneDragonfly]().Scope(models.DragonflyDatabasesOfTeam(teamID)).WhereEq("uuid", uuid).First(ctx)
	if err == nil {
		return &a09Resource{Kind: "database", Database: &dragonfly, UUID: dragonfly.UUID, Name: dragonfly.Name}, nil
	}
	if !db.IsNotFound(err) {
		return nil, fmt.Errorf("find Dragonfly %s: %w", uuid, err)
	}

	clickhouse, err := model.Query[models.StandaloneClickhouse]().Scope(models.ClickhouseDatabasesOfTeam(teamID)).WhereEq("uuid", uuid).First(ctx)
	if err == nil {
		return &a09Resource{Kind: "database", Database: &clickhouse, UUID: clickhouse.UUID, Name: clickhouse.Name}, nil
	}
	if !db.IsNotFound(err) {
		return nil, fmt.Errorf("find ClickHouse %s: %w", uuid, err)
	}

	sqlite, err := model.Query[models.StandaloneSqlite]().Scope(models.SqliteDatabasesOfTeam(teamID)).WhereEq("uuid", uuid).First(ctx)
	if err == nil {
		return &a09Resource{Kind: "database", Database: &sqlite, UUID: sqlite.UUID, Name: sqlite.Name}, nil
	}
	if !db.IsNotFound(err) {
		return nil, fmt.Errorf("find SQLite %s: %w", uuid, err)
	}

	return nil, nil
}
