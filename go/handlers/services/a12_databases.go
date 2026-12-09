package services

import (
	"fmt"
	"net/http"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/internal/apiresponse"
	"app/middleware"
	"app/models"
)

// a12DatabaseUpdateFields are the body keys that PATCH
// /services/{uuid}/databases/{database_uuid} accepts.
var a12DatabaseUpdateFields = []string{
	"human_name",
	"description",
	"image",
	"exclude_from_status",
	"is_log_drain_enabled",
	"is_public",
	"public_port",
	"public_port_timeout",
}

// DatabasesIndex answers GET /services/{uuid}/databases with the database
// containers of one service.
func DatabasesIndex(r *web.Request) *web.Response {
	teamID, failure := a12TeamID(r)
	if failure != nil {
		return failure
	}
	service, failure := a12FindService(r, teamID, r.PathValue("uuid"))
	if failure != nil {
		return failure
	}

	databases, err := a12ServiceDatabases(r.Context(), service.ID)
	if err != nil {
		return web.Fail(err)
	}

	bodies := make([]map[string]any, 0, len(databases))
	for index := range databases {
		body, err := a12DatabasePayload(&databases[index], false)
		if err != nil {
			return web.Fail(err)
		}
		bodies = append(bodies, body)
	}

	return web.JSON(bodies)
}

// DatabasesShow answers GET /services/{uuid}/databases/{database_uuid}.
func DatabasesShow(r *web.Request) *web.Response {
	database, failure := a12FindDatabase(r)
	if failure != nil {
		return failure
	}

	body, err := a12DatabasePayload(database, false)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(body)
}

// DatabasesUpdate answers PATCH /services/{uuid}/databases/{database_uuid}.
func DatabasesUpdate(r *web.Request) *web.Response {
	teamID, failure := a12TeamID(r)
	if failure != nil {
		return failure
	}
	database, failure := a12FindDatabase(r)
	if failure != nil {
		return failure
	}
	if !a12CanWrite(r, teamID) {
		return a12Unauthorized()
	}

	input, invalid := apiresponse.A16Validate[a12DatabaseUpdate](r, a12DatabaseUpdateFields)
	if invalid != nil {
		return invalid
	}

	values := db.Values{}
	if humanName, present := input.HumanName.Get(); present {
		values["human_name"] = humanName
	}
	if description, present := input.Description.Get(); present {
		values["description"] = description
	}
	if image, present := input.Image.Get(); present {
		values["image"] = image
	}
	if exclude, present := input.ExcludeFromStatus.Get(); present {
		values["exclude_from_status"] = exclude
	}
	if logDrain, present := input.IsLogDrainEnabled.Get(); present {
		if logDrain {
			server, err := a12DatabaseServer(r, database)
			if err != nil {
				return web.Fail(err)
			}
			if server == nil || !server.IsLogDrainEnabled() {
				return a12ValidationFailed("is_log_drain_enabled", "Log drain is not enabled on the server for this service.")
			}
		}
		values["is_log_drain_enabled"] = logDrain
	}

	isPublic := database.IsPublic
	if value, present := input.IsPublic.Get(); present {
		if value != database.IsPublic {
			if !a12TokenHasAbility(r, "deploy") {
				return web.JSON(map[string]any{
					"message": "Making a database public or private starts or stops its proxy on the server, so it needs a token with the deploy permission.",
				}).WithStatus(http.StatusForbidden)
			}
		}
		isPublic = value
		values["is_public"] = value
	}

	publicPort := database.PublicPort
	if value, present := input.PublicPort.Get(); present {
		publicPort = value
		values["public_port"] = value
	}
	if value, present := input.PublicPortTimeout.Get(); present {
		values["public_port_timeout"] = value
	}
	if isPublic && (publicPort == nil || *publicPort == 0) {
		return a12ValidationFailed("public_port", "A public port is required when the database is public.")
	}

	if len(values) > 0 {
		if err := model.Update(r.Context(), database, values); err != nil {
			return web.Fail(fmt.Errorf("update service database %s: %w", database.UUID, err))
		}
		refreshed, err := model.Find[models.ServiceDatabase](r.Context(), database.ID)
		if err != nil {
			return web.Fail(fmt.Errorf("reload service database %s: %w", database.UUID, err))
		}
		database = &refreshed
	}

	a12Audit(r, "api.service_database.updated", map[string]any{
		"team_id":               teamID,
		"service_uuid":          r.PathValue("uuid"),
		"service_database_uuid": database.UUID,
		"changed_fields":        a12Keys(values),
	})

	body, err := a12DatabasePayload(database, false)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(body)
}

// DatabasesStart answers POST /services/{uuid}/databases/{database_uuid}/start.
func DatabasesStart(r *web.Request) *web.Response {
	return a12DatabaseAction(r, "Service database deploy request queued.")
}

// DatabasesRestart answers POST
// /services/{uuid}/databases/{database_uuid}/restart.
func DatabasesRestart(r *web.Request) *web.Response {
	return a12DatabaseAction(r, "Service database restart request queued.")
}

// DatabasesStop answers POST /services/{uuid}/databases/{database_uuid}/stop.
func DatabasesStop(r *web.Request) *web.Response {
	return a12DatabaseAction(r, "Service database stop request queued.")
}

// a12DatabaseAction runs the checks that the PHP action endpoints make before
// they queue a deploy, restart, or stop of one database container.
func a12DatabaseAction(r *web.Request, message string) *web.Response {
	teamID, failure := a12TeamID(r)
	if failure != nil {
		return failure
	}
	database, failure := a12FindDatabase(r)
	if failure != nil {
		return failure
	}
	if !a12CanWrite(r, teamID) {
		return a12Unauthorized()
	}

	server, err := a12DatabaseServer(r, database)
	if err != nil {
		return web.Fail(err)
	}
	if server == nil {
		return web.JSON(map[string]any{"message": "Server is not functional."}).WithStatus(http.StatusBadRequest)
	}
	if server.IsSwarm() {
		return web.JSON(map[string]any{"message": "This operation is not supported for Swarm servers yet."}).WithStatus(http.StatusNotImplemented)
	}
	if !server.IsFunctional() {
		return web.JSON(map[string]any{"message": "Server is not functional."}).WithStatus(http.StatusBadRequest)
	}

	return web.JSON(map[string]any{"message": message})
}

// a12FindDatabase resolves the service of the route, then one database
// container of it.
func a12FindDatabase(r *web.Request) (*models.ServiceDatabase, *web.Response) {
	teamID, failure := a12TeamID(r)
	if failure != nil {
		return nil, failure
	}
	service, failure := a12FindService(r, teamID, r.PathValue("uuid"))
	if failure != nil {
		return nil, failure
	}

	database, err := model.Query[models.ServiceDatabase]().
		WhereEq("service_id", service.ID).
		WhereEq("uuid", r.PathValue("database_uuid")).
		WhereNull("deleted_at").
		First(r)
	if db.IsNotFound(err) {
		return nil, web.JSON(map[string]any{"message": "Service database not found."}).WithStatus(http.StatusNotFound)
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("find service database %s: %w", r.PathValue("database_uuid"), err))
	}

	return &database, nil
}

// a12DatabaseServer loads the server of the service that holds a database
// container, through its destination.
func a12DatabaseServer(r *web.Request, database *models.ServiceDatabase) (*models.Server, error) {
	service, err := model.Find[models.Service](r.Context(), database.ServiceID)
	if err != nil {
		if db.IsNotFound(err) {
			return nil, nil
		}

		return nil, fmt.Errorf("load service %d: %w", database.ServiceID, err)
	}
	destination := a12ServiceDestination(r.Context(), &service)
	if destination == nil {
		return nil, nil
	}
	server, err := model.Find[models.Server](r.Context(), destination.ServerID)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load server %d: %w", destination.ServerID, err)
	}
	if err := model.Load(r.Context(), &server, "settings"); err != nil {
		return nil, fmt.Errorf("load the settings of server %d: %w", server.ID, err)
	}

	return &server, nil
}

// a12TokenHasAbility reports whether the request token carries an ability.
func a12TokenHasAbility(r *web.Request, ability string) bool {
	token := middleware.CurrentAPIToken(r.Context())

	return token != nil && (token.Can(ability) || token.Can("root"))
}

// a12DatabaseUpdate is the body of a service database update. Every field is
// optional.
type a12DatabaseUpdate struct {
	HumanName         validation.Sometimes[*string] `json:"human_name"`
	Description       validation.Sometimes[*string] `json:"description"`
	Image             validation.Sometimes[string]  `json:"image"`
	ExcludeFromStatus validation.Sometimes[bool]    `json:"exclude_from_status"`
	IsLogDrainEnabled validation.Sometimes[bool]    `json:"is_log_drain_enabled"`
	IsPublic          validation.Sometimes[bool]    `json:"is_public"`
	PublicPort        validation.Sometimes[*int32]  `json:"public_port"`
	PublicPortTimeout validation.Sometimes[*int32]  `json:"public_port_timeout"`
}

func (f *a12DatabaseUpdate) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.HumanName, rule.Max(255)),
		rule.Field(&f.PublicPort, rule.Min(1), rule.Max(65535)),
		rule.Field(&f.PublicPortTimeout, rule.Min(1)),
	)
}
