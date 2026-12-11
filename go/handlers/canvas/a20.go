// Package canvas serves the canvas API (/canvas/api) that the deploy canvas
// calls with the browser session: it is the Go port of the five canvas
// controllers of App\Http\Controllers\Api.
package canvas

import (
	"context"
	"fmt"
	"strings"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/canvas"
	"app/models"
)

const a20MaxPositions = 1000

// maxPositions is the Laravel rule limit.
func a20CoordinateRule(x int) bool {
	return x >= -canvas.MaxCoordinate && x <= canvas.MaxCoordinate
}

// A20ProjectsCanvas answers GET /canvas/api/projects/canvas.
func A20ProjectsCanvas(r *web.Request) *web.Response {
	teamID, ok := a20TeamID(r)
	if !ok {
		return a20InvalidToken()
	}
	user := models.CurrentUser(r.Context())

	canEdit, err := a20CanEditTeam(r.Context(), user, teamID, r)
	if err != nil {
		return web.Fail(err)
	}
	payload, err := canvas.A20New(r.Context()).A20ProjectsCanvasPayload(teamID, a20CanReadSensitive(r.Context()), canEdit)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(payload)
}

// A20ProjectCanvas answers GET /canvas/api/projects/{uuid}/canvas.
func A20ProjectCanvas(r *web.Request) *web.Response {
	teamID, ok := a20TeamID(r)
	if !ok {
		return a20InvalidToken()
	}
	user := models.CurrentUser(r.Context())

	project, err := canvasProject(r.Context(), teamID, r.PathValue("uuid"))
	if db.IsNotFound(err) {
		return a20Message(404, "Project not found.")
	}
	if err != nil {
		return web.Fail(err)
	}

	allowed, err := a20CanOpenProject(r.Context(), user, project)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return a20Unauthorized()
	}

	canUpdate, err := a20CanAccessProject(r.Context(), user, project, a20LevelWrite)
	if err != nil {
		return web.Fail(err)
	}
	canEdit := canUpdate && a20TokenCanWrite(r)

	payload, err := canvas.A20New(r.Context()).A20ProjectPayload(project, a20CanReadSensitive(r.Context()), canEdit)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(payload)
}

// A20ProjectsUpdatePositions answers PATCH /canvas/api/projects/canvas/positions.
func A20ProjectsUpdatePositions(r *web.Request) *web.Response {
	teamID, ok := a20TeamID(r)
	if !ok {
		return a20InvalidToken()
	}
	user := models.CurrentUser(r.Context())

	input, response := a20JSONBody(r)
	if response != nil {
		return response
	}
	if errors := a20ValidateCoordinates(input, a20RequiredPositions); errors != nil {
		return a20ValidationFailed(errors)
	}

	positions := input["positions"].(map[string]any)
	uuids := sortedKeys(positions)
	projects, err := model.Query[models.Project]().WhereEq("team_id", teamID).WhereIn("uuid", uuids).Get(r.Context())
	if err != nil {
		return web.Fail(fmt.Errorf("load the projects of team %d: %w", teamID, err))
	}
	for index := range projects {
		allowed, err := a20CanAccessProject(r.Context(), user, projects[index], a20LevelWrite)
		if err != nil {
			return web.Fail(err)
		}
		if !allowed {
			return a20Unauthorized()
		}
	}

	saved := map[string]any{}
	for _, project := range projects {
		position := a20Position(input, project.UUID)
		saved[project.UUID] = position
		if err := model.Update(r.Context(), &project, db.Values{"canvas_position": position}); err != nil {
			return web.Fail(fmt.Errorf("save the place of project %q: %w", project.UUID, err))
		}
	}

	return web.JSON(map[string]any{"positions": saved})
}

// A20EnvironmentCanvas answers GET
// /canvas/api/projects/{uuid}/environments/{environment_name_or_uuid}/canvas.
func A20EnvironmentCanvas(r *web.Request) *web.Response {
	environment, project, response := a20FindEnvironment(r)
	if response != nil {
		return response
	}
	user := models.CurrentUser(r.Context())

	allowed, err := a20CanOpenProject(r.Context(), user, project)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return a20Unauthorized()
	}

	canUpdate, err := a20CanAccessEnvironment(r.Context(), user, project, environment, a20LevelWrite)
	if err != nil {
		return web.Fail(err)
	}
	canEdit := canUpdate && a20TokenCanWrite(r)

	payload, err := canvas.A20New(r.Context()).A20EnvironmentPayload(environment, project, a20CanReadSensitive(r.Context()), canEdit)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(payload)
}

// A20EnvironmentUpdatePositions answers PATCH
// /canvas/api/projects/{uuid}/environments/{environment_name_or_uuid}/canvas/positions.
func A20EnvironmentUpdatePositions(r *web.Request) *web.Response {
	environment, project, response := a20FindEnvironment(r)
	if response != nil {
		return response
	}
	user := models.CurrentUser(r.Context())

	allowed, err := a20CanAccessEnvironment(r.Context(), user, project, environment, a20LevelWrite)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return a20Unauthorized()
	}

	input, response := a20JSONBody(r)
	if response != nil {
		return response
	}
	extra := a20ExtraFields(input, []string{"positions"})
	if errors := a20ValidatePositionsPresent(input); errors != nil || len(extra) > 0 {
		if errors == nil {
			errors = map[string][]string{}
		}
		for _, field := range extra {
			errors[field] = []string{"This field is not allowed."}
		}

		return a20ValidationFailed(errors)
	}

	resources, err := canvas.A20LoadResources(r.Context(), []int64{environment.ID}, canvas.A20New(r.Context()))
	if err != nil {
		return web.Fail(err)
	}
	uuids := make([]string, 0, len(resources))
	for _, resource := range resources {
		uuids = append(uuids, resource.UUID)
	}
	positions := map[string]any{}
	if raw, ok := input["positions"].(map[string]any); ok {
		for _, uuid := range uuids {
			if value, ok := raw[uuid]; ok {
				positions[uuid] = value
			}
		}
	}
	if errors := a20ValidateCoordinateValues(positions); errors != nil {
		return a20ValidationFailed(errors)
	}

	var saved map[string]any
	err = db.Transaction(r.Context(), func(ctx context.Context) error {
		locked, err := model.Query[models.Environment]().WhereEq("id", environment.ID).First(ctx)
		if err != nil {
			return fmt.Errorf("load environment %d: %w", environment.ID, err)
		}
		merged := map[string]any{}
		existing := canvas.A20PositionsOf(locked)
		for _, uuid := range uuids {
			position, ok := existing[uuid]
			if !ok {
				continue
			}
			merged[uuid] = position
		}
		for uuid, value := range positions {
			merged[uuid] = toPosition(value)
		}
		if err := model.Update(ctx, &locked, db.Values{"canvas_positions": merged}); err != nil {
			return err
		}
		saved = merged

		return nil
	})
	if err != nil {
		return web.Fail(fmt.Errorf("save the positions of environment %q: %w", environment.UUID, err))
	}

	return web.JSON(map[string]any{"positions": saved})
}

// A20EnvironmentStoreLink answers POST
// /canvas/api/projects/{uuid}/environments/{environment_name_or_uuid}/canvas/links.
func A20EnvironmentStoreLink(r *web.Request) *web.Response {
	environment, project, response := a20FindEnvironment(r)
	if response != nil {
		return response
	}
	user := models.CurrentUser(r.Context())

	allowed, err := a20CanAccessEnvironment(r.Context(), user, project, environment, a20LevelWrite)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return a20Unauthorized()
	}

	input, response := a20JSONBody(r)
	if response != nil {
		return response
	}
	if errors := a20ValidateLinkFields(input, []string{"source", "target", "label"}); errors != nil {
		return a20ValidationFailed(errors)
	}

	resources, err := canvas.A20LoadResources(r.Context(), []int64{environment.ID}, canvas.A20New(r.Context()))
	if err != nil {
		return web.Fail(err)
	}
	source, okSource := a20ResourceIndex(resources, a20String(input["source"]))
	target, okTarget := a20ResourceIndex(resources, a20String(input["target"]))
	errors := map[string][]string{}
	if !okSource {
		errors["source"] = []string{"The source must be a resource of this environment."}
	}
	if !okTarget {
		errors["target"] = []string{"The target must be a resource of this environment."}
	}
	if len(errors) > 0 {
		return a20ValidationFailed(errors)
	}

	exists, err := model.Query[models.ResourceLink]().
		WhereEq("environment_id", environment.ID).
		WhereEq("source_type", source.morphType).
		WhereEq("source_id", source.id).
		WhereEq("target_type", target.morphType).
		WhereEq("target_id", target.id).
		Exists(r.Context())
	if err != nil {
		return web.Fail(fmt.Errorf("look up the canvas link: %w", err))
	}
	if exists {
		return a20DuplicateLink()
	}

	link := models.ResourceLink{
		EnvironmentID: environment.ID,
		SourceType:    source.morphType,
		SourceID:      source.id,
		TargetType:    target.morphType,
		TargetID:      target.id,
		Label:         a20NormalizeLabel(input["label"]),
	}
	createdBy := user.ID
	link.CreatedBy = &createdBy
	if err := model.Create(r.Context(), &link); err != nil {
		if a20IsUniqueViolation(err) {
			return a20DuplicateLink()
		}

		return web.Fail(fmt.Errorf("create the canvas link: %w", err))
	}

	return web.JSON(a20LinkPayload(link, a20String(input["source"]), a20String(input["target"]))).WithStatus(201)
}

// A20EnvironmentUpdateLink answers PATCH
// /canvas/api/projects/{uuid}/environments/{environment_name_or_uuid}/canvas/links/{link_uuid}.
func A20EnvironmentUpdateLink(r *web.Request) *web.Response {
	environment, project, response := a20FindEnvironment(r)
	if response != nil {
		return response
	}
	user := models.CurrentUser(r.Context())

	allowed, err := a20CanAccessEnvironment(r.Context(), user, project, environment, a20LevelWrite)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return a20Unauthorized()
	}

	input, response := a20JSONBody(r)
	if response != nil {
		return response
	}
	if errors := a20ValidateLinkFields(input, []string{"label"}); errors != nil {
		return a20ValidationFailed(errors)
	}

	link, err := a20LinkOf(r.Context(), environment.ID, r.PathValue("link_uuid"))
	if db.IsNotFound(err) {
		return a20Message(404, "Link not found.")
	}
	if err != nil {
		return web.Fail(err)
	}

	resources, err := canvas.A20LoadResources(r.Context(), []int64{environment.ID}, canvas.A20New(r.Context()))
	if err != nil {
		return web.Fail(err)
	}
	source, okSource := a20ResourceIndexByMorph(resources, link.SourceType, link.SourceID)
	target, okTarget := a20ResourceIndexByMorph(resources, link.TargetType, link.TargetID)
	if !okSource || !okTarget {
		return a20Message(404, "Link not found.")
	}

	values := db.Values{"label": a20NormalizeLabel(input["label"])}
	if err := model.Update(r.Context(), &link, values); err != nil {
		return web.Fail(fmt.Errorf("update the canvas link %q: %w", link.UUID, err))
	}

	return web.JSON(a20LinkPayload(link, source.uuid, target.uuid))
}

// A20EnvironmentDestroyLink answers DELETE
// /canvas/api/projects/{uuid}/environments/{environment_name_or_uuid}/canvas/links/{link_uuid}.
func A20EnvironmentDestroyLink(r *web.Request) *web.Response {
	environment, project, response := a20FindEnvironment(r)
	if response != nil {
		return response
	}
	user := models.CurrentUser(r.Context())

	allowed, err := a20CanAccessEnvironment(r.Context(), user, project, environment, a20LevelWrite)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return a20Unauthorized()
	}

	link, err := a20LinkOf(r.Context(), environment.ID, r.PathValue("link_uuid"))
	if db.IsNotFound(err) {
		return a20Message(404, "Link not found.")
	}
	if err != nil {
		return web.Fail(err)
	}
	if err := model.Delete(r.Context(), &link); err != nil {
		return web.Fail(fmt.Errorf("delete the canvas link %q: %w", link.UUID, err))
	}

	return web.JSON(map[string]any{"message": "Link deleted."})
}

// A20ServersCanvas answers GET /canvas/api/servers/canvas.
func A20ServersCanvas(r *web.Request) *web.Response {
	teamID, ok := a20TeamID(r)
	if !ok {
		return a20InvalidToken()
	}
	user := models.CurrentUser(r.Context())

	servers, err := a20TeamServers(r.Context(), teamID)
	if err != nil {
		return web.Fail(err)
	}
	canEdit, err := a20CanEditTeam(r.Context(), user, teamID, r)
	if err != nil {
		return web.Fail(err)
	}

	payload, err := canvas.A20New(r.Context()).A20ServerPayload(teamID, servers, nil, a20CanReadSensitive(r.Context()), canEdit)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(payload)
}

// A20DashboardCanvas answers GET /canvas/api/dashboard/canvas.
func A20DashboardCanvas(r *web.Request) *web.Response {
	teamID, ok := a20TeamID(r)
	if !ok {
		return a20InvalidToken()
	}
	user := models.CurrentUser(r.Context())

	servers, err := a20TeamServers(r.Context(), teamID)
	if err != nil {
		return web.Fail(err)
	}
	canEdit, err := a20CanEditTeam(r.Context(), user, teamID, r)
	if err != nil {
		return web.Fail(err)
	}

	payload, err := canvas.A20New(r.Context()).A20DashboardPayload(teamID, servers, a20CanReadSensitive(r.Context()), canEdit)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(payload)
}

// A20ServerCanvas answers GET /canvas/api/servers/{uuid}/canvas.
func A20ServerCanvas(r *web.Request) *web.Response {
	teamID, ok := a20TeamID(r)
	if !ok {
		return a20InvalidToken()
	}
	user := models.CurrentUser(r.Context())

	server, err := a20TeamServer(r.Context(), teamID, r.PathValue("uuid"))
	if db.IsNotFound(err) {
		return a20Message(404, "Server not found.")
	}
	if err != nil {
		return web.Fail(err)
	}
	canEdit, err := a20CanEditTeam(r.Context(), user, teamID, r)
	if err != nil {
		return web.Fail(err)
	}

	payload, err := canvas.A20New(r.Context()).A20ServerPayload(teamID, []models.Server{server}, &server, a20CanReadSensitive(r.Context()), canEdit)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(payload)
}

// A20ServersUpdatePositions answers PATCH /canvas/api/servers/canvas/positions
// and PATCH /canvas/api/dashboard/canvas/positions.
func A20ServersUpdatePositions(r *web.Request) *web.Response {
	teamID, ok := a20TeamID(r)
	if !ok {
		return a20InvalidToken()
	}
	user := models.CurrentUser(r.Context())

	input, response := a20JSONBody(r)
	if response != nil {
		return response
	}
	if errors := a20ValidateCoordinates(input, a20RequiredPositions); errors != nil {
		return a20ValidationFailed(errors)
	}

	positions := input["positions"].(map[string]any)
	servers, err := model.Query[models.Server]().
		WhereEq("team_id", teamID).
		WhereNull("deleted_at").
		WhereIn("uuid", sortedKeys(positions)).
		Get(r.Context())
	if err != nil {
		return web.Fail(fmt.Errorf("load the servers of team %d: %w", teamID, err))
	}
	for index := range servers {
		admin, err := user.IsAdminOfTeam(r.Context(), servers[index].TeamID)
		if err != nil {
			return web.Fail(err)
		}
		if !admin {
			return a20Unauthorized()
		}
	}

	saved := map[string]any{}
	for _, server := range servers {
		position := a20Position(input, server.UUID)
		saved[server.UUID] = position
		if err := models.F14Update(r.Context(), &server, db.Values{"canvas_position": position}); err != nil {
			return web.Fail(fmt.Errorf("save the place of server %q: %w", server.UUID, err))
		}
	}

	return web.JSON(map[string]any{"positions": saved})
}

// A20TagsCanvas answers GET /canvas/api/tags/canvas.
func A20TagsCanvas(r *web.Request) *web.Response {
	teamID, ok := a20TeamID(r)
	if !ok {
		return a20InvalidToken()
	}
	user := models.CurrentUser(r.Context())

	canEdit, err := a20CanEditTeam(r.Context(), user, teamID, r)
	if err != nil {
		return web.Fail(err)
	}

	payload, err := canvas.A20New(r.Context()).A20TagsCanvasPayload(teamID, canEdit)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(payload)
}

// A20TagsStoreLink answers POST /canvas/api/tags/canvas/links.
func A20TagsStoreLink(r *web.Request) *web.Response {
	teamID, ok := a20TeamID(r)
	if !ok {
		return a20InvalidToken()
	}
	user := models.CurrentUser(r.Context())

	input, response := a20JSONBody(r)
	if response != nil {
		return response
	}
	if errors := a20ValidateStringFields(input, []string{"source", "target"}, nil); errors != nil {
		return a20ValidationFailed(errors)
	}

	tag, err := a20TeamTag(r.Context(), teamID, a20String(input["source"]))
	if err != nil {
		return web.Fail(err)
	}
	resources, err := canvas.A20New(r.Context()).A20ConnectResources("team", teamID, teamID)
	if err != nil {
		return web.Fail(err)
	}
	resource, okResource := a20ResourceIndex(resources, a20String(input["target"]))
	errors := map[string][]string{}
	if tag == nil {
		errors["source"] = []string{"The source must be a tag of this team."}
	}
	if !okResource {
		errors["target"] = []string{"The target must be a resource of this team."}
	}
	if len(errors) > 0 {
		return a20ValidationFailed(errors)
	}

	allowed, err := a20CanAccessResourceOf(r.Context(), user, resource)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return a20ResourceUnauthorized(resource, a20UpdateDatabaseDenied)
	}

	tagged, err := a20ResourceHasTag(r.Context(), *tag, resource)
	if err != nil {
		return web.Fail(err)
	}
	if tagged {
		message := resource.name + " already has the " + tag.Name + " tag."

		return a20MessageWithErrors(422, message, map[string][]string{"target": {message}})
	}
	if err := db.Table("taggables").Insert(r.Context(), db.Values{
		"tag_id":        tag.ID,
		"taggable_id":   resource.id,
		"taggable_type": resource.morphType,
	}); err != nil {
		return web.Fail(fmt.Errorf("tag %q: %w", resource.uuid, err))
	}

	return web.JSON(map[string]any{
		"id":        canvas.A20TagNodeID(tag.UUID) + "|" + resource.uuid,
		"source":    canvas.A20TagNodeID(tag.UUID),
		"target":    resource.uuid,
		"key":       tag.Name,
		"keys":      []string{},
		"label":     nil,
		"removable": true,
		"missing":   false,
	}).WithStatus(201)
}

// A20TagsDestroyLink answers DELETE /canvas/api/tags/canvas/links/{link_id}.
func A20TagsDestroyLink(r *web.Request) *web.Response {
	teamID, ok := a20TeamID(r)
	if !ok {
		return a20InvalidToken()
	}
	user := models.CurrentUser(r.Context())

	source, target, _ := strings.Cut(r.PathValue("link_id"), "|")
	tag, err := a20TeamTag(r.Context(), teamID, source)
	if err != nil {
		return web.Fail(err)
	}
	resources, err := canvas.A20New(r.Context()).A20ConnectResources("team", teamID, teamID)
	if err != nil {
		return web.Fail(err)
	}
	resource, okResource := a20ResourceIndex(resources, target)
	if tag == nil || !okResource {
		return a20Message(404, "Link not found.")
	}
	tagged, err := a20ResourceHasTag(r.Context(), *tag, resource)
	if err != nil {
		return web.Fail(err)
	}
	if !tagged {
		return a20Message(404, "Link not found.")
	}
	allowed, err := a20CanAccessResourceOf(r.Context(), user, resource)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return a20ResourceUnauthorized(resource, a20UpdateDatabaseDenied)
	}
	if _, err := db.Table("taggables").
		WhereEq("tag_id", tag.ID).
		WhereEq("taggable_id", resource.id).
		WhereEq("taggable_type", resource.morphType).
		Delete(r.Context()); err != nil {
		return web.Fail(fmt.Errorf("remove tag %q: %w", resource.uuid, err))
	}

	return web.JSON(map[string]any{"message": "Link removed."})
}

// A20SharedVariablesCanvas answers GET /canvas/api/shared-variables/{scope}/{uuid}/canvas
// and GET /canvas/api/shared-variables/team/canvas.
func A20SharedVariablesCanvas(r *web.Request) *web.Response {
	owner, scope, response := a20FindSharedOwner(r)
	if response != nil {
		return response
	}
	user := models.CurrentUser(r.Context())

	allowed, err := a20CanViewSharedVariables(r.Context(), user, scope, owner)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return a20Unauthorized()
	}
	canUpdate, err := a20CanUpdateOwner(r.Context(), user, scope, owner)
	if err != nil {
		return web.Fail(err)
	}

	payload, err := canvas.A20New(r.Context()).A20SharedVariablesCanvasPayload(scope, owner, owner.UUID, canUpdate && a20TokenCanWrite(r))
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(payload)
}

// A20SharedVariablesStoreLink answers POST
// /canvas/api/shared-variables/{scope}/{uuid}/canvas/links.
func A20SharedVariablesStoreLink(r *web.Request) *web.Response {
	owner, scope, response := a20FindSharedOwner(r)
	if response != nil {
		return response
	}
	user := models.CurrentUser(r.Context())

	allowed, err := a20CanViewSharedVariables(r.Context(), user, scope, owner)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return a20Unauthorized()
	}

	input, response := a20JSONBody(r)
	if response != nil {
		return response
	}
	if errors := a20ValidateStringFields(input, []string{"source", "target"}, nil); errors != nil {
		return a20ValidationFailed(errors)
	}

	variable, err := a20OwnerVariable(r.Context(), scope, owner, a20String(input["source"]))
	if err != nil {
		return web.Fail(err)
	}
	resources, err := canvas.A20New(r.Context()).A20ConnectResources(scope, owner.RowID, owner.TeamID)
	if err != nil {
		return web.Fail(err)
	}
	resource, okResource := a20ResourceIndex(resources, a20String(input["target"]))
	errors := map[string][]string{}
	if variable == nil {
		errors["source"] = []string{"The source must be a shared variable of this scope."}
	}
	if !okResource {
		errors["target"] = []string{"The target must be a resource that can use this shared variable."}
	}
	if len(errors) > 0 {
		return a20ValidationFailed(errors)
	}

	allowed, err = a20CanAccessResourceOf(r.Context(), user, resource)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return a20ResourceUnauthorized(resource, a20GenericDenied)
	}

	existing, err := model.Query[models.EnvironmentVariable]().
		WhereEq("resourceable_type", resource.morphType).
		WhereEq("resourceable_id", resource.id).
		WhereEq("key", variable.Key).
		First(r.Context())
	if err == nil {
		message := resource.name + " already has a variable named " + variable.Key + ". Rename or remove it first."
		if a20ContainsString(canvas.A20ReferencedKeys(scope, existing.PlainValue()), variable.Key) {
			message = resource.name + " already uses " + variable.Key + "."
		}

		return a20MessageWithErrors(422, message, map[string][]string{"target": {message}})
	}
	if !db.IsNotFound(err) {
		return web.Fail(fmt.Errorf("look up the variable of %q: %w", resource.uuid, err))
	}

	environmentVariable := models.EnvironmentVariable{
		Key:              variable.Key,
		Value:            &crypt.Encrypted[string]{Value: canvas.A20VariableReference(scope, variable.Key)},
		IsMultiline:      variable.IsMultiline,
		IsLiteral:        variable.IsLiteral,
		ResourceableType: &resource.morphType,
		ResourceableID:   &resource.id,
	}
	if err := model.Create(r.Context(), &environmentVariable); err != nil {
		return web.Fail(fmt.Errorf("add the shared variable to %q: %w", resource.uuid, err))
	}

	return web.JSON(map[string]any{
		"id":        canvas.A20VariableNodeID(variable.ID) + "|" + resource.uuid,
		"source":    canvas.A20VariableNodeID(variable.ID),
		"target":    resource.uuid,
		"key":       variable.Key,
		"keys":      []string{variable.Key},
		"label":     nil,
		"removable": true,
		"missing":   false,
	}).WithStatus(201)
}

// A20SharedVariablesDestroyLink answers DELETE
// /canvas/api/shared-variables/{scope}/{uuid}/canvas/links/{link_id}.
func A20SharedVariablesDestroyLink(r *web.Request) *web.Response {
	owner, scope, response := a20FindSharedOwner(r)
	if response != nil {
		return response
	}
	user := models.CurrentUser(r.Context())

	allowed, err := a20CanViewSharedVariables(r.Context(), user, scope, owner)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return a20Unauthorized()
	}

	source, target, _ := strings.Cut(r.PathValue("link_id"), "|")
	resources, err := canvas.A20New(r.Context()).A20ConnectResources(scope, owner.RowID, owner.TeamID)
	if err != nil {
		return web.Fail(err)
	}
	resource, okResource := a20ResourceIndex(resources, target)
	key, okKey := "", false
	if variable, err := a20OwnerVariable(r.Context(), scope, owner, source); err != nil {
		return web.Fail(err)
	} else if variable != nil {
		key, okKey = variable.Key, true
	} else if missing, isMissing := canvas.A20MissingKey(source); isMissing {
		key, okKey = missing, true
	}
	if !okResource || !okKey {
		return a20Message(404, "Link not found.")
	}

	allowed, err = a20CanAccessResourceOf(r.Context(), user, resource)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return a20ResourceUnauthorized(resource, a20GenericDenied)
	}

	variables, err := model.Query[models.EnvironmentVariable]().
		WhereEq("resourceable_type", resource.morphType).
		WhereEq("resourceable_id", resource.id).
		Get(r.Context())
	if err != nil {
		return web.Fail(fmt.Errorf("load the variables of %q: %w", resource.uuid, err))
	}
	references := make([]models.EnvironmentVariable, 0, 2)
	saved := 0
	for _, variable := range variables {
		if !a20ContainsString(canvas.A20ReferencedKeys(scope, variable.PlainValue()), key) {
			continue
		}
		references = append(references, variable)
		if !variable.IsPreview {
			saved++
		}
	}
	if saved == 0 {
		return a20Message(404, "Link not found.")
	}
	embedded := make([]string, 0, 2)
	for _, variable := range references {
		if !canvas.A20IsExactReference(scope, key, variable.PlainValue()) && !variable.IsPreview {
			if !a20ContainsString(embedded, variable.Key) {
				embedded = append(embedded, variable.Key)
			}
		}
	}
	if len(embedded) > 0 {
		message := strings.Join(embedded, ", ") + " on " + resource.name + " uses " + canvas.A20VariableReference(scope, key) + " inside a longer value. Edit it on the resource."

		return a20Message(422, message)
	}

	err = db.Transaction(r.Context(), func(ctx context.Context) error {
		for _, variable := range references {
			if err := model.Delete(ctx, &variable); err != nil {
				return err
			}
		}

		return nil
	})
	if err != nil {
		return web.Fail(fmt.Errorf("remove the shared variable from %q: %w", resource.uuid, err))
	}

	return web.JSON(map[string]any{"message": "Link removed."})
}
