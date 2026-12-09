package resources

import (
	"fmt"

	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/apiresponse"
	"app/middleware"
	"app/models"
)

// a13EngineDescription is one database row ready for the resource payload.
type a13EngineDescription struct {
	Columns         map[string]any
	Reveal          any
	DatabaseType    string
	Status          string
	DestinationType string
	DestinationID   int64
	// URLs builds the internal and external connection URLs of a sensitive
	// payload. A nil function adds neither.
	URLs func(serverHost *string) (string, *string)
}

// a13EngineRows lists one kind of standalone database per project, in the
// project order, and builds each payload.
func a13EngineRows[T any](r *web.Request, projects []a13ProjectRow, flags middleware.SensitiveFlags, describe func(*T) a13EngineDescription) ([]map[string]any, error) {
	rows := make([]map[string]any, 0, 4)
	for _, project := range projects {
		if len(project.EnvironmentIDs) == 0 {
			continue
		}
		databases, err := model.Query[T]().
			WhereIn("environment_id", project.EnvironmentIDs).
			OrderBy("id").
			Get(r)
		if err != nil {
			return nil, fmt.Errorf("list the databases of project %d: %w", project.ID, err)
		}
		for index := range databases {
			description := describe(&databases[index])
			payload, err := a13DatabasePayload(r, description, project.ID, flags)
			if err != nil {
				return nil, err
			}
			rows = append(rows, payload)
		}
	}

	return rows, nil
}

// a13DatabasePayload is the array form of one standalone database: its columns,
// the appended connection values, and the destination relation.
func a13DatabasePayload(r *web.Request, description a13EngineDescription, projectID int64, flags middleware.SensitiveFlags) (map[string]any, error) {
	body := description.Columns
	if flags.CanReadSensitive {
		a13RevealHidden(body, description.Reveal)
	}

	destinationType, destinationID := description.DestinationType, description.DestinationID
	destination, server, err := a13Destination(r, &destinationType, &destinationID, flags.CanReadServerSensitive)
	if err != nil {
		return nil, err
	}

	body["database_type"] = description.DatabaseType
	body["server_status"] = server != nil && server.IsFunctional()
	body["destination"] = destination
	body["laravel_through_key"] = projectID
	body["status"] = description.Status
	body["type"] = description.DatabaseType

	if flags.CanReadSensitive && description.URLs != nil {
		var host *string
		if server != nil {
			host = &server.IP
		}
		internal, external := description.URLs(host)
		body["internal_db_url"] = internal
		body["external_db_url"] = external
	}

	return body, nil
}

func a13PostgresqlRows(r *web.Request, projects []a13ProjectRow, flags middleware.SensitiveFlags) ([]map[string]any, error) {
	return a13EngineRows(r, projects, flags, func(database *models.StandalonePostgresql) a13EngineDescription {
		return a13EngineDescription{
			Columns:         apiresponse.A16Columns(database, flags.CanReadSensitive),
			Reveal:          database,
			DatabaseType:    database.Type(),
			Status:          database.StatusWithHealth(),
			DestinationType: database.DestinationType,
			DestinationID:   database.DestinationID,
			URLs: func(host *string) (string, *string) {
				return database.InternalDBURL(), database.ExternalDBURL(host)
			},
		}
	})
}

func a13MysqlRows(r *web.Request, projects []a13ProjectRow, flags middleware.SensitiveFlags) ([]map[string]any, error) {
	return a13EngineRows(r, projects, flags, func(database *models.StandaloneMysql) a13EngineDescription {
		return a13EngineDescription{
			Columns:         apiresponse.A16Columns(database, flags.CanReadSensitive),
			Reveal:          database,
			DatabaseType:    database.Type(),
			Status:          database.StatusWithHealth(),
			DestinationType: database.DestinationType,
			DestinationID:   database.DestinationID,
			URLs: func(host *string) (string, *string) {
				return database.InternalDBURL(), database.ExternalDBURL(host)
			},
		}
	})
}

func a13MariadbRows(r *web.Request, projects []a13ProjectRow, flags middleware.SensitiveFlags) ([]map[string]any, error) {
	return a13EngineRows(r, projects, flags, func(database *models.StandaloneMariadb) a13EngineDescription {
		return a13EngineDescription{
			Columns:         apiresponse.A16Columns(database, flags.CanReadSensitive),
			Reveal:          database,
			DatabaseType:    database.Type(),
			Status:          database.StatusWithHealth(),
			DestinationType: database.DestinationType,
			DestinationID:   database.DestinationID,
			URLs: func(host *string) (string, *string) {
				return database.InternalDBURL(), database.ExternalDBURL(host)
			},
		}
	})
}

func a13MongodbRows(r *web.Request, projects []a13ProjectRow, flags middleware.SensitiveFlags) ([]map[string]any, error) {
	return a13EngineRows(r, projects, flags, func(database *models.StandaloneMongodb) a13EngineDescription {
		return a13EngineDescription{
			Columns:         apiresponse.A16Columns(database, flags.CanReadSensitive),
			Reveal:          database,
			DatabaseType:    database.Type(),
			Status:          database.StatusWithHealth(),
			DestinationType: database.DestinationType,
			DestinationID:   database.DestinationID,
			URLs: func(host *string) (string, *string) {
				return database.InternalDBURL(), database.ExternalDBURL(host)
			},
		}
	})
}

func a13ClickhouseRows(r *web.Request, projects []a13ProjectRow, flags middleware.SensitiveFlags) ([]map[string]any, error) {
	return a13EngineRows(r, projects, flags, func(database *models.StandaloneClickhouse) a13EngineDescription {
		return a13EngineDescription{
			Columns:         apiresponse.A16Columns(database, flags.CanReadSensitive),
			Reveal:          database,
			DatabaseType:    database.Type(),
			Status:          database.StatusWithHealth(),
			DestinationType: database.DestinationType,
			DestinationID:   database.DestinationID,
			URLs: func(host *string) (string, *string) {
				return database.InternalDBURL(), database.ExternalDBURL(host)
			},
		}
	})
}

// a13RedisRows builds the Redis databases. Their password lives in a runtime
// variable that arrives with M-06, so the connection URLs use no password yet.
func a13RedisRows(r *web.Request, projects []a13ProjectRow, flags middleware.SensitiveFlags) ([]map[string]any, error) {
	return a13EngineRows(r, projects, flags, func(database *models.StandaloneRedis) a13EngineDescription {
		return a13EngineDescription{
			Columns:         apiresponse.A16Columns(database, flags.CanReadSensitive),
			Reveal:          database,
			DatabaseType:    database.Type(),
			Status:          database.StatusWithHealth(),
			DestinationType: database.DestinationType,
			DestinationID:   database.DestinationID,
			URLs: func(*string) (string, *string) {
				return database.InternalDBURL(database.RedisUsername(), ""), nil
			},
		}
	})
}

func a13KeydbRows(r *web.Request, projects []a13ProjectRow, flags middleware.SensitiveFlags) ([]map[string]any, error) {
	return a13EngineRows(r, projects, flags, func(database *models.StandaloneKeydb) a13EngineDescription {
		return a13EngineDescription{
			Columns:         apiresponse.A16Columns(database, flags.CanReadSensitive),
			Reveal:          database,
			DatabaseType:    database.Type(),
			Status:          database.StatusWithHealth(),
			DestinationType: database.DestinationType,
			DestinationID:   database.DestinationID,
			URLs: func(host *string) (string, *string) {
				return database.InternalDBURL(), database.ExternalDBURL(host)
			},
		}
	})
}

func a13DragonflyRows(r *web.Request, projects []a13ProjectRow, flags middleware.SensitiveFlags) ([]map[string]any, error) {
	return a13EngineRows(r, projects, flags, func(database *models.StandaloneDragonfly) a13EngineDescription {
		return a13EngineDescription{
			Columns:         apiresponse.A16Columns(database, flags.CanReadSensitive),
			Reveal:          database,
			DatabaseType:    database.Type(),
			Status:          database.StatusWithHealth(),
			DestinationType: database.DestinationType,
			DestinationID:   database.DestinationID,
			URLs: func(host *string) (string, *string) {
				return database.InternalDBURL(), database.ExternalDBURL(host)
			},
		}
	})
}

func a13SqliteRows(r *web.Request, projects []a13ProjectRow, flags middleware.SensitiveFlags) ([]map[string]any, error) {
	return a13EngineRows(r, projects, flags, func(database *models.StandaloneSqlite) a13EngineDescription {
		return a13EngineDescription{
			Columns:         apiresponse.A16Columns(database, flags.CanReadSensitive),
			Reveal:          database,
			DatabaseType:    database.Type(),
			Status:          database.StatusWithHealth(),
			DestinationType: database.DestinationType,
			DestinationID:   database.DestinationID,
		}
	})
}
