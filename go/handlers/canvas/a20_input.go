package canvas

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/canvas"
	"app/middleware"
	"app/models"
	"app/policies"
)

// a20RequiredPositions and a20PresentPositions are the two positions rules of
// the controllers.
const (
	a20RequiredPositions = "required"
	a20PresentPositions  = "present"
)

// a20Message answers status with the message body of a PHP response()->json call.
func a20Message(status int, message string) *web.Response {
	return web.JSON(map[string]any{"message": message}).WithStatus(status)
}

func a20MessageWithErrors(status int, message string, errors map[string][]string) *web.Response {
	return web.JSON(map[string]any{"message": message, "errors": errors}).WithStatus(status)
}

func a20ValidationFailed(errors map[string][]string) *web.Response {
	return web.JSON(map[string]any{"message": "Validation failed.", "errors": errors}).WithStatus(422)
}

func a20InvalidToken() *web.Response {
	return web.JSON(map[string]any{
		"message": "Invalid token.",
		"docs":    "https://coolify.io/docs/api-reference/authorization",
	}).WithStatus(400)
}

func a20BadRequest(detail string) *web.Response {
	return web.JSON(map[string]any{"message": "Invalid request.", "error": detail}).WithStatus(400)
}

func a20DuplicateLink() *web.Response {
	return a20MessageWithErrors(422, "Validation failed.", map[string][]string{"target": {"These resources are already linked."}})
}

// a20JSONBody reads a JSON object body and applies TrimStrings and
// ConvertEmptyStringsToNull, as the PHP request middleware does.
func a20JSONBody(r *web.Request) (map[string]any, *web.Response) {
	contentType := strings.ToLower(r.Header.Get("Content-Type"))
	if !strings.Contains(contentType, "/json") && !strings.Contains(contentType, "+json") {
		return nil, a20BadRequest("Content-Type must be application/json.")
	}

	var raw []byte
	if r.Body != nil {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, a20BadRequest("Invalid JSON.")
		}
		raw = body
	}

	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil || !a20TruthyJSON(decoded) {
		return nil, a20BadRequest("Invalid JSON.")
	}
	object, ok := decoded.(map[string]any)
	if !ok || len(object) == 0 {
		return nil, a20BadRequest("Empty JSON.")
	}
	for key, value := range object {
		object[key] = a20NormalizeInput(value)
	}

	return object, nil
}

func a20TruthyJSON(value any) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case bool:
		return typed
	case float64:
		return typed != 0
	case string:
		return typed != "" && typed != "0"
	case []any:
		return len(typed) > 0
	}

	return true
}

func a20NormalizeInput(value any) any {
	switch typed := value.(type) {
	case string:
		trimmed := strings.TrimSpace(typed)
		if trimmed == "" {
			return nil
		}

		return trimmed
	case []any:
		for index := range typed {
			typed[index] = a20NormalizeInput(typed[index])
		}

		return typed
	case map[string]any:
		for key := range typed {
			typed[key] = a20NormalizeInput(typed[key])
		}

		return typed
	}

	return value
}

func a20ExtraFields(input map[string]any, allowed []string) []string {
	extra := make([]string, 0, 2)
	for key := range input {
		if !a20ContainsString(allowed, key) {
			extra = append(extra, key)
		}
	}
	sort.Strings(extra)

	return extra
}

// a20ValidateCoordinates validates a positions body of the projects and
// servers canvases: each entry is an object with whole coordinates.
func a20ValidateCoordinates(input map[string]any, presence string) map[string][]string {
	errors := map[string][]string{}
	raw, present := input["positions"]
	if !present || raw == nil {
		if presence == a20RequiredPositions {
			errors["positions"] = []string{"The positions field is required."}
		} else {
			errors["positions"] = []string{"The positions field must be present."}
		}

		return errors
	}
	positions, ok := raw.(map[string]any)
	if !ok || len(positions) > a20MaxPositions {
		if !ok {
			errors["positions"] = []string{"The positions field must be an array."}
		} else {
			errors["positions"] = []string{"The positions field must not have more than 1000 items."}
		}

		return errors
	}
	if extra := a20ExtraFields(input, []string{"positions"}); len(extra) > 0 {
		for _, field := range extra {
			errors[field] = []string{"This field is not allowed."}
		}
	}

	for key, value := range positions {
		entry, ok := value.(map[string]any)
		if !ok {
			errors["positions."+key] = []string{"The positions." + key + " field must be an array."}

			continue
		}
		x, okX := a20Integer(entry["x"])
		if !okX {
			errors["positions."+key+".x"] = []string{"The positions." + key + ".x field must be an integer."}
		} else if !a20CoordinateRule(x) {
			errors["positions."+key+".x"] = []string{"The positions." + key + ".x field must be between -100000 and 100000."}
		}
		y, okY := a20Integer(entry["y"])
		if !okY {
			errors["positions."+key+".y"] = []string{"The positions." + key + ".y field must be an integer."}
		} else if !a20CoordinateRule(y) {
			errors["positions."+key+".y"] = []string{"The positions." + key + ".y field must be between -100000 and 100000."}
		}
	}

	if len(errors) == 0 {
		return nil
	}

	return errors
}

func a20ValidatePositionsPresent(input map[string]any) map[string][]string {
	raw, present := input["positions"]
	if !present || raw == nil {
		return map[string][]string{"positions": {"The positions field must be present."}}
	}
	if _, ok := raw.(map[string]any); !ok {
		return map[string][]string{"positions": {"The positions field must be an array."}}
	}

	return nil
}

func a20ValidateCoordinateValues(positions map[string]any) map[string][]string {
	errors := map[string][]string{}
	for key, value := range positions {
		entry, ok := value.(map[string]any)
		if !ok {
			errors["positions."+key] = []string{"The positions." + key + " field must be an array."}

			continue
		}
		x, okX := a20Integer(entry["x"])
		if !okX {
			errors["positions."+key+".x"] = []string{"The positions." + key + ".x field must be an integer."}
		} else if !a20CoordinateRule(x) {
			errors["positions."+key+".x"] = []string{"The positions." + key + ".x field must be between -100000 and 100000."}
		}
		y, okY := a20Integer(entry["y"])
		if !okY {
			errors["positions."+key+".y"] = []string{"The positions." + key + ".y field must be an integer."}
		} else if !a20CoordinateRule(y) {
			errors["positions."+key+".y"] = []string{"The positions." + key + ".y field must be between -100000 and 100000."}
		}
	}
	if len(errors) == 0 {
		return nil
	}

	return errors
}

// a20ValidateLinkFields applies the storeLink and updateLink rules.
func a20ValidateLinkFields(input map[string]any, allowed []string) map[string][]string {
	errors := map[string][]string{}
	if a20ContainsString(allowed, "source") {
		errors = a20RequiredString(errors, input, "source", 255)
	}
	if a20ContainsString(allowed, "target") {
		errors = a20RequiredString(errors, input, "target", 255)
	}
	if a20ContainsString(allowed, "label") {
		errors = a20NullableString(errors, input, "label", 64, a20LinkLabelPresent(allowed))
	}
	if source, ok := input["source"].(string); ok {
		if target, ok := input["target"].(string); ok && a20ContainsString(allowed, "target") && source == target {
			errors["target"] = []string{"The target field and source must be different."}
		}
	}
	for _, field := range a20ExtraFields(input, allowed) {
		errors[field] = []string{"This field is not allowed."}
	}
	if len(errors) == 0 {
		return nil
	}

	return errors
}

// a20LinkLabelPresent reports whether the label rule is "present" (updateLink)
// rather than nullable and optional (storeLink).
func a20LinkLabelPresent(allowed []string) bool {
	return len(allowed) == 1 && a20ContainsString(allowed, "label")
}

// a20ValidateStringFields applies two required string fields with no
// different rule, as the tag and shared variable link endpoints do.
func a20ValidateStringFields(input map[string]any, required []string, nullable []string) map[string][]string {
	errors := map[string][]string{}
	for _, field := range required {
		errors = a20RequiredString(errors, input, field, 255)
	}
	for _, field := range nullable {
		errors = a20NullableString(errors, input, field, 255, false)
	}
	for _, field := range a20ExtraFields(input, append(append([]string{}, required...), nullable...)) {
		errors[field] = []string{"This field is not allowed."}
	}
	if len(errors) == 0 {
		return nil
	}

	return errors
}

func a20RequiredString(errors map[string][]string, input map[string]any, field string, max int) map[string][]string {
	value, present := input[field]
	if !present || value == nil {
		errors[field] = []string{"The " + field + " field is required."}

		return errors
	}
	text, ok := value.(string)
	if !ok {
		errors[field] = []string{"The " + field + " field must be a string."}

		return errors
	}
	if utf8.RuneCountInString(text) > max {
		errors[field] = []string{"The " + field + " field must not be greater than " + strconv.Itoa(max) + " characters."}
	}

	return errors
}

func a20NullableString(errors map[string][]string, input map[string]any, field string, max int, present bool) map[string][]string {
	value, exists := input[field]
	if !exists {
		if present {
			errors[field] = []string{"The " + field + " field must be present."}
		}

		return errors
	}
	if value == nil {
		return errors
	}
	text, ok := value.(string)
	if !ok {
		errors[field] = []string{"The " + field + " field must be a string."}

		return errors
	}
	if utf8.RuneCountInString(text) > max {
		errors[field] = []string{"The " + field + " field must not be greater than " + strconv.Itoa(max) + " characters."}
	}

	return errors
}

// a20Integer parses a whole JSON number or numeric string.
func a20Integer(value any) (int, bool) {
	switch typed := value.(type) {
	case float64:
		if typed != float64(int(typed)) {
			return 0, false
		}

		return int(typed), true
	case json.Number:
		parsed, err := strconv.ParseInt(string(typed), 10, 64)

		return int(parsed), err == nil
	case int:
		return typed, true
	case int64:
		return int(typed), true
	case string:
		parsed, err := strconv.ParseInt(strings.TrimSpace(typed), 10, 64)

		return int(parsed), err == nil
	}

	return 0, false
}

func a20Position(input map[string]any, uuid string) map[string]any {
	positions, _ := input["positions"].(map[string]any)
	if value, ok := positions[uuid].(map[string]any); ok {
		return toPosition(value)
	}

	return map[string]any{}
}

func toPosition(value any) map[string]any {
	entry, _ := value.(map[string]any)
	x, _ := a20Integer(entry["x"])
	y, _ := a20Integer(entry["y"])

	return map[string]any{"x": x, "y": y}
}

func a20NormalizeLabel(value any) *string {
	text, _ := value.(string)
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}

	return &text
}

// a20IndexedResource is the id, uuid, name, and PHP class of a resource of the
// canvas, for the link and tag endpoints.
type a20IndexedResource struct {
	uuid      string
	id        int64
	name      string
	morphType string
}

func a20ResourceIndex(resources []canvas.Resource, uuid string) (a20IndexedResource, bool) {
	for _, resource := range resources {
		if resource.UUID == uuid {
			return a20IndexedResource{uuid: resource.UUID, id: resource.ID, name: resource.Name, morphType: canvas.A20MorphTypeOf(resource)}, true
		}
	}

	return a20IndexedResource{}, false
}

func a20ResourceIndexByMorph(resources []canvas.Resource, morphType string, id int64) (a20IndexedResource, bool) {
	for _, resource := range resources {
		if canvas.A20MorphTypeOf(resource) == morphType && resource.ID == id {
			return a20IndexedResource{uuid: resource.UUID, id: resource.ID, name: resource.Name, morphType: morphType}, true
		}
	}

	return a20IndexedResource{}, false
}

func a20LinkPayload(link models.ResourceLink, source, target string) map[string]any {
	var label any
	if link.Label != nil {
		label = *link.Label
	}

	return map[string]any{"id": link.UUID, "source": source, "target": target, "label": label}
}

func a20IsUniqueViolation(err error) bool {
	return err != nil && (strings.Contains(strings.ToLower(err.Error()), "unique") || strings.Contains(strings.ToLower(err.Error()), "duplicate"))
}

func a20CanReadSensitive(ctx context.Context) bool {
	flags, ok := middleware.SensitiveFlagsFrom(ctx)

	return ok && flags.CanReadSensitive
}

func a20TokenCanWrite(r *web.Request) bool {
	token := currentToken(r)

	return token != nil && (token.Can("root") || token.Can("write"))
}

// a20CanEditTeam is the canEdit() of the projects, servers, and tags canvases:
// the user writes to the whole team and the canvas token may write.
func a20CanEditTeam(ctx context.Context, user *models.User, teamID int64, r *web.Request) (bool, error) {
	if user == nil {
		return false, nil
	}
	grants, member, err := a20GrantsFor(ctx, user, teamID)
	if err != nil || !member {
		return false, err
	}

	return grants.allowsTeamWide(a20LevelWrite) && a20TokenCanWrite(r), nil
}

func canvasProject(ctx context.Context, teamID int64, uuid string) (models.Project, error) {
	return model.Query[models.Project]().WhereEq("team_id", teamID).WhereEq("uuid", uuid).First(ctx)
}

// a20FindEnvironment loads the environment of the request, in a project of the
// canvas team.
func a20FindEnvironment(r *web.Request) (models.Environment, models.Project, *web.Response) {
	teamID, ok := a20TeamID(r)
	if !ok {
		return models.Environment{}, models.Project{}, a20InvalidToken()
	}
	project, err := canvasProject(r.Context(), teamID, r.PathValue("uuid"))
	if db.IsNotFound(err) {
		return models.Environment{}, models.Project{}, a20Message(404, "Project not found.")
	}
	if err != nil {
		return models.Environment{}, models.Project{}, web.Fail(err)
	}

	nameOrUUID := r.PathValue("environment_name_or_uuid")
	environment, err := model.Query[models.Environment]().
		WhereEq("project_id", project.ID).
		WhereEq("uuid", nameOrUUID).
		First(r.Context())
	if db.IsNotFound(err) {
		environment, err = model.Query[models.Environment]().
			WhereEq("project_id", project.ID).
			WhereEq("name", nameOrUUID).
			First(r.Context())
	}
	if db.IsNotFound(err) {
		return models.Environment{}, models.Project{}, a20Message(404, "Environment not found.")
	}
	if err != nil {
		return models.Environment{}, models.Project{}, web.Fail(err)
	}

	return environment, project, nil
}

func a20LinkOf(ctx context.Context, environmentID int64, uuid string) (models.ResourceLink, error) {
	return model.Query[models.ResourceLink]().
		WhereEq("environment_id", environmentID).
		WhereEq("uuid", uuid).
		First(ctx)
}

func a20TeamServers(ctx context.Context, teamID int64) ([]models.Server, error) {
	servers, err := models.ServersNotDeleted(model.Query[models.Server]()).
		WhereEq("team_id", teamID).
		OrderBy("name").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the servers of team %d: %w", teamID, err)
	}

	return servers, nil
}

func a20TeamServer(ctx context.Context, teamID int64, uuid string) (models.Server, error) {
	return models.ServersNotDeleted(model.Query[models.Server]()).
		WhereEq("team_id", teamID).
		WhereEq("uuid", uuid).
		First(ctx)
}

func a20TeamTag(ctx context.Context, teamID int64, nodeID string) (*models.Tag, error) {
	uuid, ok := strings.CutPrefix(nodeID, "tag:")
	if !ok {
		return nil, nil
	}
	tag, err := model.Query[models.Tag]().WhereEq("team_id", teamID).WhereEq("uuid", uuid).First(ctx)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load tag %q: %w", uuid, err)
	}

	return &tag, nil
}

func a20ResourceHasTag(ctx context.Context, tag models.Tag, resource a20IndexedResource) (bool, error) {
	count, err := db.Table("taggables").
		WhereEq("tag_id", tag.ID).
		WhereEq("taggable_id", resource.id).
		WhereEq("taggable_type", resource.morphType).
		Count(ctx)
	if err != nil {
		return false, fmt.Errorf("look up the tag of %q: %w", resource.uuid, err)
	}

	return count > 0, nil
}

// a20CanAccessResourceOf reports whether the user may write the resource: its
// project, its environment, the resource grant, or the team. The instance
// database also needs the database policy, which keeps it with the root team
// admins.
func a20CanAccessResourceOf(ctx context.Context, user *models.User, resource a20IndexedResource) (bool, error) {
	if a20IsInstanceDatabase(resource) {
		row, err := policies.U26FindResource(ctx, resource.morphType, resource.id)
		if err != nil {
			return false, fmt.Errorf("load the instance database: %w", err)
		}
		if row == nil {
			return false, nil
		}
		allowed, err := auth.Allows(ctx, user, policies.UpdateDatabase(row))
		if err != nil || !allowed {
			return false, err
		}
	}

	_, project, environment, err := a20ResourceLocation(ctx, resource)
	if err != nil || project == nil {
		return false, err
	}

	return a20CanAccessResource(ctx, user, *project, *environment, resource.uuid, a20LevelWrite)
}

// a20IsInstanceDatabase is the isInstanceDatabase check of DatabasePolicy: a
// standalone database at id 0.
func a20IsInstanceDatabase(resource a20IndexedResource) bool {
	return resource.id == 0 && a20ResourceTable(resource.morphType) != "" &&
		resource.morphType != models.ApplicationMorphName && resource.morphType != models.ServiceMorphName
}

func a20ResourceLocation(ctx context.Context, resource a20IndexedResource) (int64, *models.Project, *models.Environment, error) {
	table := a20ResourceTable(resource.morphType)
	environmentID, err := db.Table(table).WhereEq("id", resource.id).Value[int64](ctx, "environment_id")
	if err != nil {
		return 0, nil, nil, fmt.Errorf("load the environment of %q: %w", resource.uuid, err)
	}
	environment, err := model.Query[models.Environment]().WhereEq("id", environmentID).First(ctx)
	if err != nil {
		return 0, nil, nil, fmt.Errorf("load environment %d: %w", environmentID, err)
	}
	project, err := model.Query[models.Project]().WhereEq("id", environment.ProjectID).First(ctx)
	if err != nil {
		return 0, nil, nil, fmt.Errorf("load project %d: %w", environment.ProjectID, err)
	}

	return project.TeamID, &project, &environment, nil
}

func a20ResourceTable(morphType string) string {
	tables := map[string]string{
		`App\Models\Application`:          "applications",
		`App\Models\Service`:              "services",
		`App\Models\StandalonePostgresql`: "standalone_postgresqls",
		`App\Models\StandaloneMysql`:      "standalone_mysqls",
		`App\Models\StandaloneMariadb`:    "standalone_mariadbs",
		`App\Models\StandaloneMongodb`:    "standalone_mongodbs",
		`App\Models\StandaloneRedis`:      "standalone_redis",
		`App\Models\StandaloneKeydb`:      "standalone_keydbs",
		`App\Models\StandaloneDragonfly`:  "standalone_dragonflies",
		`App\Models\StandaloneClickhouse`: "standalone_clickhouses",
		`App\Models\StandaloneSqlite`:     "standalone_sqlites",
	}

	return tables[morphType]
}

// a20FindSharedOwner loads the team, project, environment, or server of a
// shared variables canvas.
func a20FindSharedOwner(r *web.Request) (canvas.SharedVariableOwner, string, *web.Response) {
	teamID, ok := a20TeamID(r)
	if !ok {
		return canvas.SharedVariableOwner{}, "", a20InvalidToken()
	}
	scope := r.PathValue("scope")
	if scope == "" {
		scope = "team"
	}
	uuid := r.PathValue("uuid")

	switch scope {
	case "team":
		team, err := model.Query[models.Team]().WhereEq("id", teamID).First(r.Context())
		if db.IsNotFound(err) {
			return canvas.SharedVariableOwner{}, scope, a20Message(404, "Team not found.")
		}
		if err != nil {
			return canvas.SharedVariableOwner{}, scope, web.Fail(err)
		}

		return canvas.SharedVariableOwner{RowID: team.ID, TeamID: team.ID, Name: team.Name, UUID: strconv.FormatInt(team.ID, 10)}, scope, nil
	case "project":
		project, err := canvasProject(r.Context(), teamID, uuid)
		if db.IsNotFound(err) {
			return canvas.SharedVariableOwner{}, scope, a20Message(404, "Project not found.")
		}
		if err != nil {
			return canvas.SharedVariableOwner{}, scope, web.Fail(err)
		}

		return canvas.SharedVariableOwner{RowID: project.ID, TeamID: project.TeamID, Name: project.Name, UUID: project.UUID, ProjectUUID: project.UUID}, scope, nil
	case "environment":
		environment, err := model.Query[models.Environment]().
			WhereEq("uuid", uuid).
			WhereIn("project_id", model.Query[models.Project]().WhereEq("team_id", teamID).Select("id")).
			First(r.Context())
		if db.IsNotFound(err) {
			return canvas.SharedVariableOwner{}, scope, a20Message(404, "Environment not found.")
		}
		if err != nil {
			return canvas.SharedVariableOwner{}, scope, web.Fail(err)
		}
		project, err := model.Query[models.Project]().WhereEq("id", environment.ProjectID).First(r.Context())
		if err != nil {
			return canvas.SharedVariableOwner{}, scope, web.Fail(err)
		}

		return canvas.SharedVariableOwner{RowID: environment.ID, TeamID: project.TeamID, Name: environment.Name, ProjectName: project.Name, UUID: environment.UUID, ProjectUUID: project.UUID}, scope, nil
	case "server":
		server, err := a20TeamServer(r.Context(), teamID, uuid)
		if db.IsNotFound(err) {
			return canvas.SharedVariableOwner{}, scope, a20Message(404, "Server not found.")
		}
		if err != nil {
			return canvas.SharedVariableOwner{}, scope, web.Fail(err)
		}

		return canvas.SharedVariableOwner{RowID: server.ID, TeamID: server.TeamID, Name: server.Name, UUID: server.UUID}, scope, nil
	}

	return canvas.SharedVariableOwner{}, scope, a20Message(404, strings.Title(scope)+" not found.")
}

// a20OwnerVariable finds the shared variable a "variable:ID" node names.
func a20OwnerVariable(ctx context.Context, scope string, owner canvas.SharedVariableOwner, nodeID string) (*models.SharedEnvironmentVariable, error) {
	id, ok := canvas.A20VariableID(nodeID)
	if !ok {
		return nil, nil
	}
	query := model.Query[models.SharedEnvironmentVariable]().WhereEq("id", id).WhereEq("type", scope)
	switch scope {
	case "team":
		query = query.WhereEq("team_id", owner.RowID)
	case "project":
		query = query.WhereEq("project_id", owner.RowID)
	case "environment":
		query = query.WhereEq("environment_id", owner.RowID)
	case "server":
		query = query.WhereEq("server_id", owner.RowID)
	}
	variable, err := query.First(ctx)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load shared variable %d: %w", id, err)
	}

	return &variable, nil
}

// a20CanViewSharedVariables is the viewSharedVariables policy of each owner.
func a20CanViewSharedVariables(ctx context.Context, user *models.User, scope string, owner canvas.SharedVariableOwner) (bool, error) {
	if user == nil {
		return false, nil
	}
	switch scope {
	case "team", "server":
		grants, member, err := a20GrantsFor(ctx, user, owner.TeamID)
		if err != nil || !member {
			return false, err
		}

		return grants.allowsTeamWide(a20LevelRead), nil
	case "project":
		project, err := model.Query[models.Project]().WhereEq("id", owner.RowID).First(ctx)
		if err != nil {
			return false, fmt.Errorf("load project %d: %w", owner.RowID, err)
		}

		return a20CanAccessProject(ctx, user, project, a20LevelRead)
	case "environment":
		environment, err := model.Query[models.Environment]().WhereEq("id", owner.RowID).First(ctx)
		if err != nil {
			return false, fmt.Errorf("load environment %d: %w", owner.RowID, err)
		}
		project, err := model.Query[models.Project]().WhereEq("id", environment.ProjectID).First(ctx)
		if err != nil {
			return false, fmt.Errorf("load project %d: %w", environment.ProjectID, err)
		}

		return a20CanAccessEnvironment(ctx, user, project, environment, a20LevelRead)
	}

	return false, nil
}

// a20CanUpdateOwner is the update policy of the shared variable owner.
func a20CanUpdateOwner(ctx context.Context, user *models.User, scope string, owner canvas.SharedVariableOwner) (bool, error) {
	if user == nil {
		return false, nil
	}
	switch scope {
	case "team", "server":
		grants, member, err := a20GrantsFor(ctx, user, owner.TeamID)
		if err != nil || !member {
			return false, err
		}

		return grants.unrestricted && grants.allowsTeamWide(a20LevelWrite), nil
	case "project":
		project, err := model.Query[models.Project]().WhereEq("id", owner.RowID).First(ctx)
		if err != nil {
			return false, fmt.Errorf("load project %d: %w", owner.RowID, err)
		}

		return a20CanAccessProject(ctx, user, project, a20LevelWrite)
	case "environment":
		environment, err := model.Query[models.Environment]().WhereEq("id", owner.RowID).First(ctx)
		if err != nil {
			return false, fmt.Errorf("load environment %d: %w", owner.RowID, err)
		}
		project, err := model.Query[models.Project]().WhereEq("id", environment.ProjectID).First(ctx)
		if err != nil {
			return false, fmt.Errorf("load project %d: %w", environment.ProjectID, err)
		}

		return a20CanAccessEnvironment(ctx, user, project, environment, a20LevelWrite)
	}

	return false, nil
}

func a20String(value any) string {
	text, _ := value.(string)

	return text
}

func a20ContainsString(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}

	return false
}

func sortedKeys(values map[string]any) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	return keys
}
