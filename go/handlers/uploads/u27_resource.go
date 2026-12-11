package uploads

import (
	"context"
	"fmt"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
	"app/policies"
)

// u27Target is the resource that a backup is uploaded for: its uuid, which
// names the staged file, and the check that the user may upload to it.
type u27Target struct {
	UUID      string
	Authorize auth.Ability[models.User]
}

// u27Find is getResourceByUuid(): the application, service, standalone
// database or service database of the team with this uuid, in that order.
// The instance database (id 0) is never a target. A resource of another team
// is not found.
func u27Find(ctx context.Context, uuid string, teamID int64) (*u27Target, error) {
	application, err := model.Query[models.Application]().
		With("environment.project").
		WhereRelationEq("environment.project.team", "id", teamID).
		WhereNull("deleted_at").
		WhereEq("uuid", uuid).
		First(ctx)
	if err == nil {
		return &u27Target{UUID: application.UUID, Authorize: policies.UploadApplicationBackup(&application)}, nil
	}
	if !db.IsNotFound(err) {
		return nil, fmt.Errorf("find application %s: %w", uuid, err)
	}

	service, err := model.Query[models.Service]().Scope(models.ServicesOfTeam(teamID)).WhereEq("uuid", uuid).First(ctx)
	if err == nil {
		return &u27Target{UUID: service.UUID, Authorize: policies.UploadServiceBackup(&service)}, nil
	}
	if !db.IsNotFound(err) {
		return nil, fmt.Errorf("find service %s: %w", uuid, err)
	}

	database, err := u27FindDatabase(ctx, uuid, teamID)
	if err != nil {
		return nil, err
	}
	if database != nil {
		return database, nil
	}

	serviceDatabase, err := model.Query[models.ServiceDatabase]().
		Scope(models.ServiceDatabasesOfTeam(teamID)).
		WhereEq("uuid", uuid).
		First(ctx)
	if err == nil {
		return &u27Target{UUID: serviceDatabase.UUID, Authorize: policies.UploadServiceDatabaseBackup(&serviceDatabase)}, nil
	}
	if !db.IsNotFound(err) {
		return nil, fmt.Errorf("find service database %s: %w", uuid, err)
	}

	return nil, nil
}

// u27Database looks one standalone database model up by uuid in the team. A
// missing row is a nil resource, not an error.
func u27Database[T any, PT interface {
	*T
	models.Resource
}](scope func(int64) func(*model.Builder[T]) *model.Builder[T]) func(context.Context, string, int64) (models.Resource, error) {
	return func(ctx context.Context, uuid string, teamID int64) (models.Resource, error) {
		row, err := model.Query[T]().Scope(scope(teamID)).WhereEq("uuid", uuid).First(ctx)
		if db.IsNotFound(err) {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("find database %s: %w", uuid, err)
		}
		resource := PT(&row)
		if resource.ResourceKey() == 0 {
			return nil, nil
		}

		return resource, nil
	}
}

// u27FindDatabase is queryDatabaseByUuidWithinTeam(): the standalone database
// of the team with this uuid, of any type. The instance database (id 0) is
// never a target.
func u27FindDatabase(ctx context.Context, uuid string, teamID int64) (*u27Target, error) {
	for _, lookup := range []func(context.Context, string, int64) (models.Resource, error){
		u27Database[models.StandalonePostgresql](models.PostgresqlDatabasesOfTeam),
		u27Database[models.StandaloneMysql](models.MysqlDatabasesOfTeam),
		u27Database[models.StandaloneMariadb](models.MariadbDatabasesOfTeam),
		u27Database[models.StandaloneMongodb](models.MongodbDatabasesOfTeam),
		u27Database[models.StandaloneRedis](models.RedisDatabasesOfTeam),
		u27Database[models.StandaloneKeydb](models.KeydbDatabasesOfTeam),
		u27Database[models.StandaloneDragonfly](models.DragonflyDatabasesOfTeam),
		u27Database[models.StandaloneClickhouse](models.ClickhouseDatabasesOfTeam),
		u27Database[models.StandaloneSqlite](models.SqliteDatabasesOfTeam),
	} {
		database, err := lookup(ctx, uuid, teamID)
		if err != nil {
			return nil, err
		}
		if database != nil {
			return &u27Target{UUID: database.ResourceUUID(), Authorize: policies.UploadDatabaseBackup(database)}, nil
		}
	}

	return nil, nil
}
