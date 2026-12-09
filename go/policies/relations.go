package policies

import (
	"context"
	"fmt"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

// loadApplication returns the application of a preview or a setting, loading
// it by its id when the relation is not loaded.
func loadApplication(ctx context.Context, application *models.Application, applicationID int64) (*models.Application, error) {
	if application != nil {
		return application, nil
	}

	loaded, found, err := m17Find[models.Application](ctx, "applications", applicationID)
	if err != nil || !found {
		return nil, err
	}

	return &loaded, nil
}

// loadService returns the parent service of a service application or database,
// loading it by its id when the relation is not loaded.
func loadService(ctx context.Context, service *models.Service, serviceID int64) (*models.Service, error) {
	if service != nil {
		return service, nil
	}

	loaded, found, err := m17Find[models.Service](ctx, "services", serviceID)
	if err != nil || !found {
		return nil, err
	}

	return &loaded, nil
}

// resourceable returns the application, service, or standalone database that
// owns an environment variable.
func resourceable(ctx context.Context, variable *models.EnvironmentVariable) (models.Resource, error) {
	if variable.ResourceableType == nil || variable.ResourceableID == nil {
		return nil, nil
	}

	return findResourceByMorph(ctx, *variable.ResourceableType, *variable.ResourceableID)
}

// findResourceByMorph loads a resource from the table its PHP morph name
// names. It returns nil, nil when no row of that type has the id.
func findResourceByMorph(ctx context.Context, morph string, id int64) (models.Resource, error) {
	switch morph {
	case models.ApplicationMorphName:
		row, found, err := m17Find[models.Application](ctx, "applications", id)
		if err != nil || !found {
			return nil, err
		}

		return &row, nil
	case models.ServiceMorphName:
		row, found, err := m17Find[models.Service](ctx, "services", id)
		if err != nil || !found {
			return nil, err
		}

		return &row, nil
	case models.StandalonePostgresqlMorphName:
		row, found, err := m17Find[models.StandalonePostgresql](ctx, "standalone_postgresqls", id)
		if err != nil || !found {
			return nil, err
		}

		return &row, nil
	case models.StandaloneMysqlMorphName:
		row, found, err := m17Find[models.StandaloneMysql](ctx, "standalone_mysqls", id)
		if err != nil || !found {
			return nil, err
		}

		return &row, nil
	case models.StandaloneMariadbMorphName:
		row, found, err := m17Find[models.StandaloneMariadb](ctx, "standalone_mariadbs", id)
		if err != nil || !found {
			return nil, err
		}

		return &row, nil
	case models.StandaloneMongodbMorphName:
		row, found, err := m17Find[models.StandaloneMongodb](ctx, "standalone_mongodbs", id)
		if err != nil || !found {
			return nil, err
		}

		return &row, nil
	case models.StandaloneRedisMorphName:
		row, found, err := m17Find[models.StandaloneRedis](ctx, "standalone_redis", id)
		if err != nil || !found {
			return nil, err
		}

		return &row, nil
	case models.StandaloneKeydbMorphName:
		row, found, err := m17Find[models.StandaloneKeydb](ctx, "standalone_keydbs", id)
		if err != nil || !found {
			return nil, err
		}

		return &row, nil
	case models.StandaloneDragonflyMorphName:
		row, found, err := m17Find[models.StandaloneDragonfly](ctx, "standalone_dragonflies", id)
		if err != nil || !found {
			return nil, err
		}

		return &row, nil
	case models.StandaloneClickhouseMorphName:
		row, found, err := m17Find[models.StandaloneClickhouse](ctx, "standalone_clickhouses", id)
		if err != nil || !found {
			return nil, err
		}

		return &row, nil
	case models.StandaloneSqliteMorphName:
		row, found, err := m17Find[models.StandaloneSqlite](ctx, "standalone_sqlites", id)
		if err != nil || !found {
			return nil, err
		}

		return &row, nil
	}

	return nil, nil
}

// m17Find loads a row and reports whether it exists, so a policy reports a
// denial for a row another request deleted instead of a server error.
func m17Find[M any](ctx context.Context, table string, id int64) (M, bool, error) {
	var zero M

	row, err := model.Find[M](ctx, id)
	if db.IsNotFound(err) {
		return zero, false, nil
	}
	if err != nil {
		return zero, false, fmt.Errorf("load %s row %d: %w", table, id, err)
	}

	return row, true, nil
}

// m17Optional loads the row a nullable foreign key points at, reporting a
// missing id or row as nil.
func m17Optional[M any](ctx context.Context, table string, id *int64) (*M, error) {
	if id == nil {
		return nil, nil
	}

	row, found, err := m17Find[M](ctx, table, *id)
	if err != nil || !found {
		return nil, err
	}

	return &row, nil
}
