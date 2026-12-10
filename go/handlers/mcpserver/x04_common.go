package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/internal/mcp"
	"app/middleware"
	"app/models"
)

// x04TeamID returns the team of the MCP request, or the error the tools
// answer when the token carries none.
func x04TeamID(ctx context.Context) (int64, error) {
	actor, ok := mcp.ActorFrom(ctx)
	if !ok {
		return 0, errors.New("Invalid token.")
	}

	return actor.TeamID, nil
}

// x04TeamResource loads an application, database, or service of a team, and
// never one of another team.
func x04TeamResource(ctx context.Context, teamID int64, resourceType, uuid string) (models.Resource, error) {
	switch resourceType {
	case "application":
		application, err := model.Query[models.Application]().
			WhereRelationEq("environment.project.team", "id", teamID).
			WhereEq("uuid", uuid).
			WhereNull("deleted_at").
			First(ctx)
		if db.IsNotFound(err) {
			return nil, notFound(resourceType, uuid)
		}
		if err != nil {
			return nil, fmt.Errorf("load application %q: %w", uuid, err)
		}

		return &application, nil
	case "service":
		service, err := model.Query[models.Service]().
			WhereRelationEq("environment.project.team", "id", teamID).
			WhereEq("uuid", uuid).
			WhereNull("deleted_at").
			First(ctx)
		if db.IsNotFound(err) {
			return nil, notFound(resourceType, uuid)
		}
		if err != nil {
			return nil, fmt.Errorf("load service %q: %w", uuid, err)
		}

		return &service, nil
	case "database":
		database, found, err := x04DatabaseByUUID(ctx, uuid, teamID)
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, notFound(resourceType, uuid)
		}

		return database, nil
	}

	return nil, fmt.Errorf("resource must be one of: application, database, service.")
}

func notFound(resourceType, uuid string) error {
	return fmt.Errorf("%s [%s] not found.", strings.ToUpper(resourceType[:1])+resourceType[1:], uuid)
}

// x04DatabaseRow is one standalone database with the metadata a list needs.
type x04DatabaseRow struct {
	Resource        models.Resource
	Type            string
	Project         *models.Project
	Environment     *models.Environment
	DestinationType string
	DestinationID   int64
}

// x04DatabaseRows lists every standalone database of a team, whatever its
// engine. The engine order follows STANDALONE_DATABASE_MODELS, so a list is the
// same from one call to the next.
func x04DatabaseRows(ctx context.Context, teamID int64) ([]x04DatabaseRow, error) {
	rows := []x04DatabaseRow{}

	postgresqls, err := model.Query[models.StandalonePostgresql]().WhereRelationEq("environment.project.team", "id", teamID).WhereNull("deleted_at").With("environment.project").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the PostgreSQL databases of team %d: %w", teamID, err)
	}
	for index := range postgresqls {
		row := &postgresqls[index]
		rows = append(rows, x04DatabaseRow{
			Resource: row, Type: row.Type(), Environment: row.Environment,
			Project:         x04ProjectOfEnvironment(row.Environment),
			DestinationType: row.DestinationType, DestinationID: row.DestinationID,
		})
	}

	mysqls, err := model.Query[models.StandaloneMysql]().WhereRelationEq("environment.project.team", "id", teamID).WhereNull("deleted_at").With("environment.project").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the MySQL databases of team %d: %w", teamID, err)
	}
	for index := range mysqls {
		row := &mysqls[index]
		rows = append(rows, x04DatabaseRow{
			Resource: row, Type: row.Type(), Environment: row.Environment,
			Project:         x04ProjectOfEnvironment(row.Environment),
			DestinationType: row.DestinationType, DestinationID: row.DestinationID,
		})
	}

	mariadbs, err := model.Query[models.StandaloneMariadb]().WhereRelationEq("environment.project.team", "id", teamID).WhereNull("deleted_at").With("environment.project").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the MariaDB databases of team %d: %w", teamID, err)
	}
	for index := range mariadbs {
		row := &mariadbs[index]
		rows = append(rows, x04DatabaseRow{
			Resource: row, Type: row.Type(), Environment: row.Environment,
			Project:         x04ProjectOfEnvironment(row.Environment),
			DestinationType: row.DestinationType, DestinationID: row.DestinationID,
		})
	}

	mongodbs, err := model.Query[models.StandaloneMongodb]().WhereRelationEq("environment.project.team", "id", teamID).WhereNull("deleted_at").With("environment.project").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the MongoDB databases of team %d: %w", teamID, err)
	}
	for index := range mongodbs {
		row := &mongodbs[index]
		rows = append(rows, x04DatabaseRow{
			Resource: row, Type: row.Type(), Environment: row.Environment,
			Project:         x04ProjectOfEnvironment(row.Environment),
			DestinationType: row.DestinationType, DestinationID: row.DestinationID,
		})
	}

	redis, err := model.Query[models.StandaloneRedis]().WhereRelationEq("environment.project.team", "id", teamID).WhereNull("deleted_at").With("environment.project").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the Redis databases of team %d: %w", teamID, err)
	}
	for index := range redis {
		row := &redis[index]
		rows = append(rows, x04DatabaseRow{
			Resource: row, Type: row.Type(), Environment: row.Environment,
			Project:         x04ProjectOfEnvironment(row.Environment),
			DestinationType: row.DestinationType, DestinationID: row.DestinationID,
		})
	}

	keydbs, err := model.Query[models.StandaloneKeydb]().WhereRelationEq("environment.project.team", "id", teamID).WhereNull("deleted_at").With("environment.project").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the KeyDB databases of team %d: %w", teamID, err)
	}
	for index := range keydbs {
		row := &keydbs[index]
		rows = append(rows, x04DatabaseRow{
			Resource: row, Type: row.Type(), Environment: row.Environment,
			Project:         x04ProjectOfEnvironment(row.Environment),
			DestinationType: row.DestinationType, DestinationID: row.DestinationID,
		})
	}

	dragonflies, err := model.Query[models.StandaloneDragonfly]().WhereRelationEq("environment.project.team", "id", teamID).WhereNull("deleted_at").With("environment.project").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the Dragonfly databases of team %d: %w", teamID, err)
	}
	for index := range dragonflies {
		row := &dragonflies[index]
		rows = append(rows, x04DatabaseRow{
			Resource: row, Type: row.Type(), Environment: row.Environment,
			Project:         x04ProjectOfEnvironment(row.Environment),
			DestinationType: row.DestinationType, DestinationID: row.DestinationID,
		})
	}

	clickhouses, err := model.Query[models.StandaloneClickhouse]().WhereRelationEq("environment.project.team", "id", teamID).WhereNull("deleted_at").With("environment.project").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the ClickHouse databases of team %d: %w", teamID, err)
	}
	for index := range clickhouses {
		row := &clickhouses[index]
		rows = append(rows, x04DatabaseRow{
			Resource: row, Type: row.Type(), Environment: row.Environment,
			Project:         x04ProjectOfEnvironment(row.Environment),
			DestinationType: row.DestinationType, DestinationID: row.DestinationID,
		})
	}

	sqlites, err := model.Query[models.StandaloneSqlite]().WhereRelationEq("environment.project.team", "id", teamID).WhereNull("deleted_at").With("environment.project").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the SQLite databases of team %d: %w", teamID, err)
	}
	for index := range sqlites {
		row := &sqlites[index]
		rows = append(rows, x04DatabaseRow{
			Resource: row, Type: row.Type(), Environment: row.Environment,
			Project:         x04ProjectOfEnvironment(row.Environment),
			DestinationType: row.DestinationType, DestinationID: row.DestinationID,
		})
	}

	return rows, nil
}

// x04DatabaseByUUID loads one standalone database of a team, whatever its
// engine. It is queryDatabaseByUuidWithinTeam() of the PHP application.
func x04DatabaseByUUID(ctx context.Context, uuid string, teamID int64) (models.Resource, bool, error) {
	rows, err := x04DatabaseRows(ctx, teamID)
	if err != nil {
		return nil, false, err
	}

	for _, row := range rows {
		if row.Resource.ResourceUUID() == uuid {
			return row.Resource, true, nil
		}
	}

	return nil, false, nil
}

// x04ProjectOfEnvironment returns the project of a loaded environment.
func x04ProjectOfEnvironment(environment *models.Environment) *models.Project {
	if environment == nil {
		return nil
	}

	return environment.Project
}

// x04EnvironmentVariableKeys lists the key names of the environment variables
// of a resource, both the production and the preview ones, and never a value.
func x04EnvironmentVariableKeys(ctx context.Context, resource models.Resource) ([]map[string]any, error) {
	variables, err := model.Query[models.EnvironmentVariable]().
		WhereEq("resourceable_type", resource.MorphName()).
		WhereEq("resourceable_id", resource.ResourceKey()).
		OrderBy("key").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the environment variables of %s %q: %w", resource.Type(), resource.ResourceUUID(), err)
	}

	keys := make([]map[string]any, 0, len(variables))
	seen := make(map[string]bool, len(variables))
	for _, variable := range variables {
		identity := variable.UUID
		if identity == "" {
			identity = fmt.Sprintf("%s|%t", variable.Key, variable.IsPreview)
		}
		if seen[identity] {
			continue
		}
		seen[identity] = true

		keys = append(keys, map[string]any{
			"uuid":          variable.UUID,
			"key":           variable.Key,
			"is_preview":    variable.IsPreview,
			"is_literal":    variable.IsLiteral,
			"is_multiline":  variable.IsMultiline,
			"is_runtime":    variable.IsRuntime,
			"is_buildtime":  variable.IsBuildtime,
			"is_shown_once": variable.IsShownOnce,
			"comment":       variable.Comment,
		})
	}

	return keys, nil
}

// x04SensitiveVisibleKeys are the keys a read:sensitive token may read: the
// free-form commands and configuration of a resource, which are scrubbed
// otherwise.
var x04SensitiveVisibleKeys = []string{
	"install_command", "build_command", "start_command",
	"health_check_command", "health_check_response_text",
	"custom_docker_run_options", "pre_deployment_command", "post_deployment_command",
	"docker_compose_custom_start_command", "docker_compose_custom_build_command",
	"custom_nginx_configuration", "dockerfile", "custom_labels",
	"postgres_conf", "mysql_conf", "mariadb_conf", "mongo_conf",
	"redis_conf", "keydb_conf", "docker_compose", "docker_compose_raw",
}

// x04Scrubber removes the secret keys of a get_* response. A read:sensitive
// token of a team admin or owner also sees the free-form commands and
// configuration of the resource, as the PHP tools do.
type x04Scrubber struct {
	sensitive bool
}

// Scrub removes the keys MCP never returns, keeping the sensitive ones the
// token may read.
func (s x04Scrubber) Scrub(data map[string]any) map[string]any {
	var scrubbed any
	if s.sensitive {
		scrubbed = mcp.ScrubSensitive(data, x04SensitiveVisibleKeys...)
	} else {
		scrubbed = mcp.ScrubSensitive(data)
	}

	result, _ := mcp.RemoveNeverReturned(scrubbed).(map[string]any)
	if result == nil {
		return map[string]any{}
	}

	return result
}

// x04SensitiveQuery reads whether the request may read secrets. The returned
// function exists so a caller can defer it; scrubbing holds no resources.
func x04SensitiveQuery(ctx context.Context, _ mcp.Args) (x04Scrubber, func()) {
	// /mcp does not run APISensitiveData, so a tool computes the flags itself:
	// a root or read:sensitive token of an admin or owner of the token team.
	flags, _ := middleware.SensitiveFlagsFrom(ctx)
	if !flags.HasReadSensitiveAbility && !flags.CanReadSensitive {
		actor, _ := mcp.ActorFrom(ctx)
		user := models.CurrentUser(ctx)
		if user != nil && (actor.Can("root") || actor.Can("read:sensitive")) {
			admin, err := user.IsAdminOfTeam(ctx, actor.TeamID)
			if err == nil {
				flags.HasReadSensitiveAbility = true
				flags.CanReadSensitive = admin
			}
		}
	}

	return x04Scrubber{sensitive: flags.CanReadSensitive}, func() {}
}

// x04PageStart is the first index of a page.
func x04PageStart(paged mcp.Paged, total int) int {
	if paged.Offset > total {
		return total
	}

	return paged.Offset
}

// x04PageEnd is the index after the last item of a page.
func x04PageEnd(paged mcp.Paged, total int) int {
	end := x04PageStart(paged, total) + paged.PerPage
	if end > total {
		return total
	}

	return end
}
