package u01

import (
	"context"
	"fmt"
	"strconv"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/models"
)

// u01ResourceEntry is a starred resource with the environment its context needs.
type u01ResourceEntry struct {
	Resource      models.Resource
	EnvironmentID int64
	Kind          string
}

// u01StarredResources is Dashboard::starredResources(): the user's stars of
// this team that the user can still see, in the order the user chose.
func u01StarredResources(ctx context.Context, r *web.Request, user *models.User, teamID int64, visible bool) ([]U01Starred, error) {
	stars, err := model.Query[models.Star]().
		WhereEq("user_id", user.ID).
		WhereIn("starrable_type", starrableTypes()).
		OrderBy("position").
		OrderBy("id").
		Get(ctx)
	if err != nil {
		if u01ErrMissingTable(err) {
			return []U01Starred{}, nil
		}
		return nil, fmt.Errorf("list the stars of user %d: %w", user.ID, err)
	}
	if len(stars) == 0 {
		return []U01Starred{}, nil
	}

	wanted := map[string][]int64{}
	for _, star := range stars {
		wanted[star.StarrableType] = append(wanted[star.StarrableType], star.StarrableID)
	}

	servers := map[int64]*models.Server{}
	serverRows, err := u01LoadByIDs[models.Server](ctx, r, wanted[models.ServerMorphName])
	if err != nil {
		return nil, err
	}
	for index := range serverRows {
		servers[serverRows[index].ID] = &serverRows[index]
	}

	resources := map[string]u01ResourceEntry{}
	addEntries := func(entries []u01ResourceEntry) {
		for _, entry := range entries {
			resources[entry.Resource.MorphName()+"#"+strconv.FormatInt(entry.Resource.ResourceKey(), 10)] = entry
		}
	}

	applications, err := u01LoadByIDs[models.Application](ctx, r, wanted[models.ApplicationMorphName])
	if err != nil {
		return nil, err
	}
	entries := make([]u01ResourceEntry, 0, len(applications))
	for index := range applications {
		application := &applications[index]
		entries = append(entries, u01ResourceEntry{Resource: application, EnvironmentID: application.EnvironmentID, Kind: "application"})
	}
	addEntries(entries)

	services, err := u01LoadByIDs[models.Service](ctx, r, wanted[models.ServiceMorphName])
	if err != nil {
		return nil, err
	}
	entries = make([]u01ResourceEntry, 0, len(services))
	for index := range services {
		service := &services[index]
		entries = append(entries, u01ResourceEntry{Resource: service, EnvironmentID: service.EnvironmentID, Kind: "service"})
	}
	addEntries(entries)

	type loader func(context.Context, *web.Request, []int64) ([]u01ResourceEntry, error)
	databases := []loader{
		func(ctx context.Context, r *web.Request, ids []int64) ([]u01ResourceEntry, error) {
			rows, err := u01LoadByIDs[models.StandalonePostgresql](ctx, r, ids)
			return u01DatabaseEntries(rows), err
		},
		func(ctx context.Context, r *web.Request, ids []int64) ([]u01ResourceEntry, error) {
			rows, err := u01LoadByIDs[models.StandaloneMysql](ctx, r, ids)
			return u01DatabaseEntries(rows), err
		},
		func(ctx context.Context, r *web.Request, ids []int64) ([]u01ResourceEntry, error) {
			rows, err := u01LoadByIDs[models.StandaloneMariadb](ctx, r, ids)
			return u01DatabaseEntries(rows), err
		},
		func(ctx context.Context, r *web.Request, ids []int64) ([]u01ResourceEntry, error) {
			rows, err := u01LoadByIDs[models.StandaloneMongodb](ctx, r, ids)
			return u01DatabaseEntries(rows), err
		},
		func(ctx context.Context, r *web.Request, ids []int64) ([]u01ResourceEntry, error) {
			rows, err := u01LoadByIDs[models.StandaloneRedis](ctx, r, ids)
			return u01DatabaseEntries(rows), err
		},
		func(ctx context.Context, r *web.Request, ids []int64) ([]u01ResourceEntry, error) {
			rows, err := u01LoadByIDs[models.StandaloneKeydb](ctx, r, ids)
			return u01DatabaseEntries(rows), err
		},
		func(ctx context.Context, r *web.Request, ids []int64) ([]u01ResourceEntry, error) {
			rows, err := u01LoadByIDs[models.StandaloneDragonfly](ctx, r, ids)
			return u01DatabaseEntries(rows), err
		},
		func(ctx context.Context, r *web.Request, ids []int64) ([]u01ResourceEntry, error) {
			rows, err := u01LoadByIDs[models.StandaloneClickhouse](ctx, r, ids)
			return u01DatabaseEntries(rows), err
		},
		func(ctx context.Context, r *web.Request, ids []int64) ([]u01ResourceEntry, error) {
			rows, err := u01LoadByIDs[models.StandaloneSqlite](ctx, r, ids)
			return u01DatabaseEntries(rows), err
		},
	}
	databaseTypes := []string{
		models.StandalonePostgresqlMorphName, models.StandaloneMysqlMorphName,
		models.StandaloneMariadbMorphName, models.StandaloneMongodbMorphName,
		models.StandaloneRedisMorphName, models.StandaloneKeydbMorphName,
		models.StandaloneDragonflyMorphName, models.StandaloneClickhouseMorphName,
		models.StandaloneSqliteMorphName,
	}
	for index, load := range databases {
		if len(wanted[databaseTypes[index]]) == 0 {
			continue
		}
		rows, err := load(ctx, r, wanted[databaseTypes[index]])
		if err != nil {
			return nil, err
		}
		addEntries(rows)
	}

	environmentIDs := make([]int64, 0, len(resources))
	for _, entry := range resources {
		environmentIDs = append(environmentIDs, entry.EnvironmentID)
	}
	environments, err := u01EnvironmentsWithProject(ctx, environmentIDs)
	if err != nil {
		return nil, err
	}

	result := make([]U01Starred, 0, len(stars))
	for _, star := range stars {
		if star.StarrableType == models.ServerMorphName {
			server := servers[star.StarrableID]
			if server == nil || !visible || server.TeamID != teamID {
				continue
			}
			view, err := u01ServerVisible(ctx, user, server)
			if err != nil {
				return nil, err
			}
			if !view {
				continue
			}
			result = append(result, U01Starred{
				StarID: star.ID, Name: server.Name, Context: "Server",
				Href: "/server/" + server.UUID, Type: "server",
			})

			continue
		}

		entry := resources[star.StarrableType+"#"+strconv.FormatInt(star.StarrableID, 10)]
		if entry.Resource == nil {
			continue
		}
		environment := environments[entry.EnvironmentID]
		if environment == nil || environment.Project == nil || environment.Project.TeamID != teamID {
			continue
		}
		view, err := u01CanViewResource(ctx, user, entry.Resource)
		if err != nil {
			return nil, err
		}
		if !view {
			continue
		}
		result = append(result, U01Starred{
			StarID:  star.ID,
			Name:    entry.Resource.ResourceName(),
			Context: environment.Project.Name + " / " + environment.Name,
			Href:    u01ResourceHref(entry.Kind, entry.Resource.ResourceUUID(), environment.UUID, environment.Project.UUID),
			Type:    entry.Kind,
		})
	}

	return result, nil
}

// u01DatabaseEntries turns loaded database rows into resource entries.
func u01DatabaseEntries[T any, PT interface {
	*T
	models.Resource
}](rows []T) []u01ResourceEntry {
	entries := make([]u01ResourceEntry, 0, len(rows))
	for index := range rows {
		resource := PT(&rows[index])
		entries = append(entries, u01ResourceEntry{
			Resource: resource, EnvironmentID: resource.ResourceEnvironmentID(), Kind: "database",
		})
	}

	return entries
}

// u01LoadByIDs loads the rows of one model with the given ids.
func u01LoadByIDs[T any](ctx context.Context, _ *web.Request, ids []int64) ([]T, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := model.Query[T]().WhereIn("id", ids).Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load rows by id: %w", err)
	}

	return rows, nil
}

// u01EnvironmentsWithProject loads environments keyed by id, with their project.
func u01EnvironmentsWithProject(ctx context.Context, ids []int64) (map[int64]*models.Environment, error) {
	unique := make([]int64, 0, len(ids))
	seen := map[int64]bool{}
	for _, id := range ids {
		if id == 0 || seen[id] {
			continue
		}
		seen[id] = true
		unique = append(unique, id)
	}
	environments := map[int64]*models.Environment{}
	if len(unique) == 0 {
		return environments, nil
	}
	rows, err := model.Query[models.Environment]().WhereIn("id", unique).With("project").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the environments: %w", err)
	}
	for index := range rows {
		environments[rows[index].ID] = &rows[index]
	}

	return environments, nil
}

// u01ResourceHref is the link of a resource card.
func u01ResourceHref(kind, uuid, environmentUUID, projectUUID string) string {
	switch kind {
	case "application":
		return "/project/" + projectUUID + "/environment/" + environmentUUID + "/application/" + uuid
	case "service":
		return "/project/" + projectUUID + "/environment/" + environmentUUID + "/service/" + uuid
	default:
		return "/project/" + projectUUID + "/environment/" + environmentUUID + "/database/" + uuid
	}
}

// starrableTypes is Star::STARRABLE_TYPES.
func starrableTypes() []string {
	return []string{
		models.ServerMorphName,
		models.ApplicationMorphName,
		models.ServiceMorphName,
		models.StandalonePostgresqlMorphName,
		models.StandaloneMysqlMorphName,
		models.StandaloneMariadbMorphName,
		models.StandaloneMongodbMorphName,
		models.StandaloneRedisMorphName,
		models.StandaloneKeydbMorphName,
		models.StandaloneDragonflyMorphName,
		models.StandaloneClickhouseMorphName,
		models.StandaloneSqliteMorphName,
	}
}

// U01Unstar answers POST /dashboard/stars/{id}: the user removes one star.
func U01Unstar(r *web.Request) *web.Response {
	user, response := u01CurrentUser(r)
	if response != nil {
		return response
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return u01NotFound("Star not found.")
	}
	if _, err := db.Table("stars").WhereEq("user_id", user.ID).WhereEq("id", id).Delete(r.Context()); err != nil {
		return web.Fail(fmt.Errorf("delete star %d: %w", id, err))
	}

	return web.Redirect("/")
}

// U01ReorderStars answers POST /dashboard/stars/order with the star ids in
// their new order. Stars of other teams keep their position.
func U01ReorderStars(r *web.Request) *web.Response {
	user, response := u01CurrentUser(r)
	if response != nil {
		return response
	}
	form, err := r.Validate[struct {
		StarIDs []int64 `json:"starIds"`
	}]()
	if err != nil {
		return web.Fail(err)
	}
	if len(form.StarIDs) == 0 {
		return web.Redirect("/")
	}

	stars, err := model.Query[models.Star]().WhereEq("user_id", user.ID).WhereIn("id", form.StarIDs).Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("load the stars of user %d: %w", user.ID, err))
	}
	byID := make(map[int64]bool, len(stars))
	for _, star := range stars {
		byID[star.ID] = true
	}
	for position, starID := range form.StarIDs {
		if !byID[starID] {
			continue
		}
		if err := models.F14Update(r.Context(), &models.Star{ID: starID}, db.Values{"position": position}); err != nil {
			return web.Fail(fmt.Errorf("move star %d: %w", starID, err))
		}
	}

	return web.Redirect("/")
}
