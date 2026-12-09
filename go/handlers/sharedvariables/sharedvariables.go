// Package sharedvariables answers the shared environment variable endpoints of
// the REST API: the variables of a team, a project, an environment, and a
// server. A value is hidden unless the token may read the resource's secrets,
// and a locked variable never shows its value again.
package sharedvariables

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/middleware"
	"app/models"
)

// allowedFields are the fields a create or update accepts, as
// SharedEnvironmentVariablesController::ALLOWED_FIELDS lists them.
var allowedFields = []string{"key", "value", "is_literal", "is_multiline", "is_shown_once", "comment"}

// variableResponse is one variable as serializeApiResponse() returns it: the
// hidden columns dropped, and the value only for a token that may read it.
type variableResponse struct {
	ID          int64      `json:"id"`
	Key         string     `json:"key"`
	IsShownOnce bool       `json:"is_shown_once"`
	Type        string     `json:"type"`
	CreatedAt   *time.Time `json:"created_at"`
	UpdatedAt   *time.Time `json:"updated_at"`
	IsMultiline bool       `json:"is_multiline"`
	IsLiteral   bool       `json:"is_literal"`
	Comment     *string    `json:"comment"`
	Value       *string    `json:"value,omitempty"`
}

// envInput is a create or update payload that passed its rules.
type envInput struct {
	Key         string
	HasKey      bool
	Value       *string
	IsLiteral   bool
	IsMultiline bool
	IsShownOnce bool
	Comment     *string
}

// TeamIndex lists the shared variables of the token team.
func TeamIndex(r *web.Request) *web.Response {
	teamID, failed := teamIDFromToken(r)
	if failed != nil {
		return failed
	}
	if err := requireReadAccess(r, teamID); err != nil {
		return web.Fail(err)
	}

	return listEnvironmentVariables(r, teamID, models.SharedVariableTypeTeam, scopedIDs{})
}

// TeamStore creates a shared variable of the token team.
func TeamStore(r *web.Request) *web.Response {
	teamID, failed := teamIDFromToken(r)
	if failed != nil {
		return failed
	}

	return createEnvironmentVariable(r, teamID, models.SharedVariableTypeTeam, scopedIDs{})
}

// TeamUpdate changes a shared variable of the token team.
func TeamUpdate(r *web.Request) *web.Response {
	teamID, failed := teamIDFromToken(r)
	if failed != nil {
		return failed
	}

	return updateEnvironmentVariable(r, teamID, r.PathValue("env_id"), models.SharedVariableTypeTeam, scopedIDs{})
}

// TeamDestroy deletes a shared variable of the token team.
func TeamDestroy(r *web.Request) *web.Response {
	teamID, failed := teamIDFromToken(r)
	if failed != nil {
		return failed
	}

	return deleteEnvironmentVariable(r, teamID, r.PathValue("env_id"), models.SharedVariableTypeTeam, scopedIDs{})
}

// ProjectIndex lists the shared variables of one project.
func ProjectIndex(r *web.Request) *web.Response {
	teamID, failed := teamIDFromToken(r)
	if failed != nil {
		return failed
	}
	project, failed := projectForTeam(r, teamID, r.PathValue("uuid"))
	if failed != nil {
		return failed
	}
	if err := requireReadAccess(r, teamID); err != nil {
		return web.Fail(err)
	}

	return listEnvironmentVariables(r, teamID, models.SharedVariableTypeProject, scopedIDs{project: project.ID})
}

// ProjectStore creates a shared variable of one project.
func ProjectStore(r *web.Request) *web.Response {
	teamID, failed := teamIDFromToken(r)
	if failed != nil {
		return failed
	}
	project, failed := projectForTeam(r, teamID, r.PathValue("uuid"))
	if failed != nil {
		return failed
	}
	if err := requireTeamAdmin(r, teamID); err != nil {
		return web.Fail(err)
	}

	return createEnvironmentVariable(r, teamID, models.SharedVariableTypeProject, scopedIDs{project: project.ID})
}

// ProjectUpdate changes a shared variable of one project.
func ProjectUpdate(r *web.Request) *web.Response {
	teamID, failed := teamIDFromToken(r)
	if failed != nil {
		return failed
	}
	project, failed := projectForTeam(r, teamID, r.PathValue("uuid"))
	if failed != nil {
		return failed
	}
	if err := requireReadAccess(r, teamID); err != nil {
		return web.Fail(err)
	}

	return updateEnvironmentVariable(r, teamID, r.PathValue("env_id"), models.SharedVariableTypeProject, scopedIDs{project: project.ID})
}

// ProjectDestroy deletes a shared variable of one project.
func ProjectDestroy(r *web.Request) *web.Response {
	teamID, failed := teamIDFromToken(r)
	if failed != nil {
		return failed
	}
	project, failed := projectForTeam(r, teamID, r.PathValue("uuid"))
	if failed != nil {
		return failed
	}
	if err := requireReadAccess(r, teamID); err != nil {
		return web.Fail(err)
	}

	return deleteEnvironmentVariable(r, teamID, r.PathValue("env_id"), models.SharedVariableTypeProject, scopedIDs{project: project.ID})
}

// EnvironmentIndex lists the shared variables of one environment.
func EnvironmentIndex(r *web.Request) *web.Response {
	teamID, failed := teamIDFromToken(r)
	if failed != nil {
		return failed
	}
	environment, failed := environmentForTeam(r, teamID)
	if failed != nil {
		return failed
	}
	if err := requireReadAccess(r, teamID); err != nil {
		return web.Fail(err)
	}

	return listEnvironmentVariables(r, teamID, models.SharedVariableTypeEnvironment, scopedIDs{environment: environment.ID})
}

// EnvironmentStore creates a shared variable of one environment.
func EnvironmentStore(r *web.Request) *web.Response {
	teamID, failed := teamIDFromToken(r)
	if failed != nil {
		return failed
	}
	environment, failed := environmentForTeam(r, teamID)
	if failed != nil {
		return failed
	}
	if err := requireTeamAdmin(r, teamID); err != nil {
		return web.Fail(err)
	}

	return createEnvironmentVariable(r, teamID, models.SharedVariableTypeEnvironment, scopedIDs{environment: environment.ID})
}

// EnvironmentUpdate changes a shared variable of one environment.
func EnvironmentUpdate(r *web.Request) *web.Response {
	teamID, failed := teamIDFromToken(r)
	if failed != nil {
		return failed
	}
	environment, failed := environmentForTeam(r, teamID)
	if failed != nil {
		return failed
	}
	if err := requireReadAccess(r, teamID); err != nil {
		return web.Fail(err)
	}

	return updateEnvironmentVariable(r, teamID, r.PathValue("env_id"), models.SharedVariableTypeEnvironment, scopedIDs{environment: environment.ID})
}

// EnvironmentDestroy deletes a shared variable of one environment.
func EnvironmentDestroy(r *web.Request) *web.Response {
	teamID, failed := teamIDFromToken(r)
	if failed != nil {
		return failed
	}
	environment, failed := environmentForTeam(r, teamID)
	if failed != nil {
		return failed
	}
	if err := requireReadAccess(r, teamID); err != nil {
		return web.Fail(err)
	}

	return deleteEnvironmentVariable(r, teamID, r.PathValue("env_id"), models.SharedVariableTypeEnvironment, scopedIDs{environment: environment.ID})
}

// ServerIndex lists the shared variables of one server.
func ServerIndex(r *web.Request) *web.Response {
	teamID, failed := teamIDFromToken(r)
	if failed != nil {
		return failed
	}
	server, failed := serverForTeam(r, teamID, r.PathValue("uuid"))
	if failed != nil {
		return failed
	}
	if err := requireReadAccess(r, teamID); err != nil {
		return web.Fail(err)
	}

	return listEnvironmentVariables(r, teamID, models.SharedVariableTypeServer, scopedIDs{server: server.ID})
}

// ServerStore creates a shared variable of one server.
func ServerStore(r *web.Request) *web.Response {
	teamID, failed := teamIDFromToken(r)
	if failed != nil {
		return failed
	}
	server, failed := serverForTeam(r, teamID, r.PathValue("uuid"))
	if failed != nil {
		return failed
	}
	if err := requireReadAccess(r, teamID); err != nil {
		return web.Fail(err)
	}

	return createEnvironmentVariable(r, teamID, models.SharedVariableTypeServer, scopedIDs{server: server.ID})
}

// ServerUpdate changes a shared variable of one server.
func ServerUpdate(r *web.Request) *web.Response {
	teamID, failed := teamIDFromToken(r)
	if failed != nil {
		return failed
	}
	server, failed := serverForTeam(r, teamID, r.PathValue("uuid"))
	if failed != nil {
		return failed
	}
	if err := requireReadAccess(r, teamID); err != nil {
		return web.Fail(err)
	}

	return updateEnvironmentVariable(r, teamID, r.PathValue("env_id"), models.SharedVariableTypeServer, scopedIDs{server: server.ID})
}

// ServerDestroy deletes a shared variable of one server.
func ServerDestroy(r *web.Request) *web.Response {
	teamID, failed := teamIDFromToken(r)
	if failed != nil {
		return failed
	}
	server, failed := serverForTeam(r, teamID, r.PathValue("uuid"))
	if failed != nil {
		return failed
	}
	if err := requireReadAccess(r, teamID); err != nil {
		return web.Fail(err)
	}

	return deleteEnvironmentVariable(r, teamID, r.PathValue("env_id"), models.SharedVariableTypeServer, scopedIDs{server: server.ID})
}

// scopedIDs names the column of the scope that a variable belongs to.
type scopedIDs struct {
	project     int64
	environment int64
	server      int64
}

func (s scopedIDs) columns() map[string]int64 {
	columns := map[string]int64{}
	if s.project != 0 {
		columns["project_id"] = s.project
	}
	if s.environment != 0 {
		columns["environment_id"] = s.environment
	}
	if s.server != 0 {
		columns["server_id"] = s.server
	}

	return columns
}

func teamIDFromToken(r *web.Request) (int64, *web.Response) {
	token := middleware.CurrentAPIToken(r.Context())
	if token == nil {
		return 0, web.Fail(auth.ErrUnauthenticated)
	}
	teamID, err := strconv.ParseInt(strings.TrimSpace(token.TeamID), 10, 64)
	if err != nil {
		return 0, web.JSON(map[string]string{
			"message": "Invalid token.",
			"docs":    "https://coolify.io/docs/api-reference/authorization",
		}).WithStatus(http.StatusBadRequest)
	}

	return teamID, nil
}

func listEnvironmentVariables(r *web.Request, teamID int64, variableType string, scope scopedIDs) *web.Response {
	query := model.Query[models.SharedEnvironmentVariable]().
		WhereEq("team_id", teamID).
		WhereEq("type", variableType).
		OrderBy("id")
	for column, value := range scope.columns() {
		query = query.WhereEq(column, value)
	}

	variables, err := query.Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("list %s shared variables of team %d: %w", variableType, teamID, err))
	}

	response := make([]variableResponse, 0, len(variables))
	for index := range variables {
		response = append(response, serializeEnvironmentVariable(r, &variables[index]))
	}

	return web.JSON(response)
}

func createEnvironmentVariable(r *web.Request, teamID int64, variableType string, scope scopedIDs) *web.Response {
	payload, failed := readPayload(r)
	if failed != nil {
		return failed
	}
	input, failed := validateEnvPayload(payload, true)
	if failed != nil {
		return failed
	}

	if variableType == models.SharedVariableTypeTeam || variableType == models.SharedVariableTypeServer {
		if err := requireTeamAdmin(r, teamID); err != nil {
			return web.Fail(err)
		}
	}

	exists, err := keyExistsInScope(r, teamID, input.Key, variableType, scope.columns(), 0)
	if err != nil {
		return web.Fail(err)
	}
	if exists {
		return alreadyExists()
	}

	value := ""
	if input.Value != nil {
		value = *input.Value
	}
	variable := models.SharedEnvironmentVariable{
		Key:         input.Key,
		Value:       crypt.NewEncrypted(value),
		IsLiteral:   input.IsLiteral,
		IsMultiline: input.IsMultiline,
		IsShownOnce: input.IsShownOnce,
		Comment:     input.Comment,
		Type:        variableType,
		TeamID:      teamID,
	}
	if scope.project != 0 {
		variable.ProjectID = &scope.project
	}
	if scope.environment != 0 {
		variable.EnvironmentID = &scope.environment
	}
	if scope.server != 0 {
		variable.ServerID = &scope.server
	}

	if err := model.Create(r, &variable); err != nil {
		if db.IsUniqueViolation(err) {
			return alreadyExists()
		}
		if errors.Is(err, models.ErrEnvironmentVariableValueHasNUL) {
			return rejectedValue()
		}

		return web.Fail(fmt.Errorf("create the %s shared variable of team %d: %w", variableType, teamID, err))
	}

	audit.LogRequest(r, "api.shared_env.created", map[string]any{
		"team_id": teamID,
		"env_id":  variable.ID,
		"env_key": variable.Key,
		"type":    variableType,
	}, models.AuditLevelInfo)

	return web.JSON(map[string]int64{"id": variable.ID}).WithStatus(http.StatusCreated)
}

func updateEnvironmentVariable(r *web.Request, teamID int64, rawID string, variableType string, scope scopedIDs) *web.Response {
	variable, failed := environmentVariableInScope(r, teamID, rawID, variableType, scope)
	if failed != nil {
		return failed
	}
	if err := requireEnvironmentVariableChange(r, variable); err != nil {
		return web.Fail(err)
	}

	payload, failed := readPayload(r)
	if failed != nil {
		return failed
	}
	input, failed := validateEnvPayload(payload, false)
	if failed != nil {
		return failed
	}

	values := db.Values{}
	if input.HasKey && input.Key != variable.Key {
		exists, err := keyExistsInScope(r, teamID, input.Key, variableType, scope.columns(), variable.ID)
		if err != nil {
			return web.Fail(err)
		}
		if exists {
			return conflict("Environment variable already exists with this key.")
		}
		values["key"] = input.Key
	}
	if input.Value != nil {
		values["value"] = *input.Value
	}
	if _, present := payload["is_literal"]; present {
		values["is_literal"] = input.IsLiteral
	}
	if _, present := payload["is_multiline"]; present {
		values["is_multiline"] = input.IsMultiline
	}
	if _, present := payload["is_shown_once"]; present {
		values["is_shown_once"] = input.IsShownOnce
	}
	if input.Comment != nil {
		values["comment"] = input.Comment
	}

	if len(values) > 0 {
		if err := model.Update(r, variable, values); err != nil {
			if errors.Is(err, models.ErrEnvironmentVariableValueHasNUL) {
				return rejectedValue()
			}

			return web.Fail(fmt.Errorf("update shared variable %d: %w", variable.ID, err))
		}
	}

	audit.LogRequest(r, "api.shared_env.updated", map[string]any{
		"team_id": teamID,
		"env_id":  variable.ID,
		"env_key": variable.Key,
		"type":    variableType,
	}, models.AuditLevelInfo)

	fresh, err := model.Find[models.SharedEnvironmentVariable](r, variable.ID)
	if err != nil {
		return web.Fail(fmt.Errorf("reload shared variable %d: %w", variable.ID, err))
	}

	return web.JSON(serializeEnvironmentVariable(r, &fresh))
}

func deleteEnvironmentVariable(r *web.Request, teamID int64, rawID string, variableType string, scope scopedIDs) *web.Response {
	variable, failed := environmentVariableInScope(r, teamID, rawID, variableType, scope)
	if failed != nil {
		return failed
	}
	if err := requireEnvironmentVariableChange(r, variable); err != nil {
		return web.Fail(err)
	}

	envID, envKey := variable.ID, variable.Key
	if err := model.Delete(r, variable); err != nil {
		return web.Fail(fmt.Errorf("delete shared variable %d: %w", variable.ID, err))
	}

	audit.LogRequest(r, "api.shared_env.deleted", map[string]any{
		"team_id": teamID,
		"env_id":  envID,
		"env_key": envKey,
		"type":    variableType,
	}, models.AuditLevelInfo)

	return web.JSON(map[string]string{"message": "Environment variable deleted."})
}

func environmentVariableInScope(r *web.Request, teamID int64, rawID string, variableType string, scope scopedIDs) (*models.SharedEnvironmentVariable, *web.Response) {
	envID, err := strconv.ParseInt(rawID, 10, 64)
	if err != nil {
		return nil, notFound("Environment variable not found.")
	}

	query := model.Query[models.SharedEnvironmentVariable]().
		WhereEq("team_id", teamID).
		WhereEq("type", variableType).
		WhereEq("id", envID)
	for column, value := range scope.columns() {
		query = query.WhereEq(column, value)
	}

	variable, err := query.First(r)
	if db.IsNotFound(err) {
		return nil, notFound("Environment variable not found.")
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("load shared variable %d: %w", envID, err))
	}

	return &variable, nil
}

func keyExistsInScope(r *web.Request, teamID int64, key string, variableType string, columns map[string]int64, exceptID int64) (bool, error) {
	query := model.Query[models.SharedEnvironmentVariable]().
		WhereEq("team_id", teamID).
		WhereEq("type", variableType).
		WhereEq("key", key)
	for _, column := range []string{"project_id", "environment_id", "server_id"} {
		if value, present := columns[column]; present {
			query = query.WhereEq(column, value)
		} else {
			query = query.WhereNull(column)
		}
	}
	if exceptID != 0 {
		query = query.WhereNe("id", exceptID)
	}

	exists, err := query.Exists(r)
	if err != nil {
		return false, fmt.Errorf("check the shared variable key %q of team %d: %w", key, teamID, err)
	}

	return exists, nil
}

func serializeEnvironmentVariable(r *web.Request, variable *models.SharedEnvironmentVariable) variableResponse {
	response := variableResponse{
		ID:          variable.ID,
		Key:         variable.Key,
		IsShownOnce: variable.IsShownOnce,
		Type:        variable.Type,
		CreatedAt:   variable.CreatedAt,
		UpdatedAt:   variable.UpdatedAt,
		IsMultiline: variable.IsMultiline,
		IsLiteral:   variable.IsLiteral,
		Comment:     variable.Comment,
	}
	if !variable.IsShownOnce && canReadValue(r, variable) {
		value := variable.Value.Value
		response.Value = &value
	}

	return response
}

func canReadValue(r *web.Request, variable *models.SharedEnvironmentVariable) bool {
	flags, ok := middleware.SensitiveFlagsFrom(r.Context())
	if !ok || !flags.HasReadSensitiveAbility {
		return false
	}
	if flags.CanReadSensitive {
		return true
	}
	if variable.Type != models.SharedVariableTypeProject && variable.Type != models.SharedVariableTypeEnvironment {
		return false
	}

	// A read:sensitive grant on the project or environment lets a member read
	// its values; until the access resolver of M-17 lands, only an admin does.
	user := models.CurrentUser(r.Context())
	if user == nil {
		return false
	}
	admin, err := user.IsAdminOfTeam(r.Context(), variable.TeamID)

	return err == nil && admin
}

func readPayload(r *web.Request) (map[string]any, *web.Response) {
	if !isJSONRequest(r) {
		return nil, invalidRequest("Content-Type must be application/json.")
	}

	body, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, web.Fail(fmt.Errorf("read the request body: %w", err))
	}
	decoded, err := decodeJSON(body)
	if err != nil || !phpTruthy(decoded) {
		return nil, invalidRequest("Invalid JSON.")
	}
	payload, ok := decoded.(map[string]any)
	if !ok || len(payload) == 0 {
		return nil, invalidRequest("Empty JSON.")
	}

	return payload, nil
}

func isJSONRequest(r *web.Request) bool {
	contentType := strings.ToLower(r.Header.Get("Content-Type"))

	return strings.Contains(contentType, "/json") || strings.Contains(contentType, "+json")
}

func decodeJSON(body []byte) (any, error) {
	decoder := json.NewDecoder(strings.NewReader(string(body)))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}

	return value, nil
}

// phpTruthy is PHP's truthiness for a decoded JSON document: json_decode() of
// null, false, 0, "", and [] is falsy, and validateIncomingRequest rejects it.
func phpTruthy(value any) bool {
	switch value := value.(type) {
	case nil:
		return false
	case bool:
		return value
	case json.Number:
		number, err := value.Float64()
		if err != nil {
			return false
		}

		return number != 0
	case string:
		return value != "" && value != "0"
	case []any:
		return len(value) > 0
	case map[string]any:
		return true
	}

	return true
}

func validateEnvPayload(payload map[string]any, requireKey bool) (envInput, *web.Response) {
	input := envInput{}
	errors := map[string][]string{}

	if raw, present := payload["key"]; present && raw != nil {
		if text, ok := raw.(string); ok {
			input.HasKey = true
			input.Key = strings.TrimSpace(text)
		} else {
			errors["key"] = append(errors["key"], "The key field must be a string.")
		}
	} else if requireKey {
		errors["key"] = append(errors["key"], "This field is required.")
	}

	if input.HasKey && input.Key != "" {
		if len([]rune(input.Key)) > 255 {
			errors["key"] = append(errors["key"], "The key field may not be greater than 255 characters.")
		}
		if !models.IsValidEnvironmentVariableKey(input.Key) {
			errors["key"] = append(errors["key"], "The key field format is invalid.")
		}
	} else if input.HasKey && requireKey {
		errors["key"] = append(errors["key"], "This field is required.")
	}

	if raw, present := payload["value"]; present && raw != nil {
		text, ok := raw.(string)
		if !ok {
			errors["value"] = append(errors["value"], "The value field must be a string.")
		} else {
			input.Value = &text
		}
	}

	for field, target := range map[string]*bool{
		"is_literal":    &input.IsLiteral,
		"is_multiline":  &input.IsMultiline,
		"is_shown_once": &input.IsShownOnce,
	} {
		raw, present := payload[field]
		if !present {
			continue
		}
		value, ok := phpBoolean(raw)
		if !ok {
			errors[field] = append(errors[field], "The "+strings.ReplaceAll(field, "_", " ")+" field must be true or false.")

			continue
		}
		*target = value
	}

	if raw, present := payload["comment"]; present && raw != nil {
		text, ok := raw.(string)
		if !ok {
			errors["comment"] = append(errors["comment"], "The comment field must be a string.")
		} else if len([]rune(text)) > 256 {
			errors["comment"] = append(errors["comment"], "The comment field may not be greater than 256 characters.")
		} else {
			input.Comment = &text
		}
	}

	for field := range payload {
		if !contains(allowedFields, field) {
			errors[field] = append(errors[field], "This field is not allowed.")
		}
	}

	if len(errors) > 0 {
		return input, web.JSON(map[string]any{
			"message": "Validation failed.",
			"errors":  errors,
		}).WithStatus(http.StatusUnprocessableEntity)
	}
	if !requireKey && len(payload) == 0 {
		return input, web.JSON(map[string]string{"message": "At least one field must be provided."}).
			WithStatus(http.StatusUnprocessableEntity)
	}

	return input, nil
}

// phpBoolean is Laravel's boolean rule: true, false, 0, 1, "0", or "1".
func phpBoolean(value any) (bool, bool) {
	switch value := value.(type) {
	case bool:
		return value, true
	case json.Number:
		number, err := value.Int64()
		if err != nil {
			return false, false
		}
		switch number {
		case 0:
			return false, true
		case 1:
			return true, true
		}
	case string:
		switch value {
		case "0":
			return false, true
		case "1":
			return true, true
		}
	}

	return false, false
}

func projectForTeam(r *web.Request, teamID int64, uuid string) (*models.Project, *web.Response) {
	project, err := model.Query[models.Project]().WhereEq("team_id", teamID).WhereEq("uuid", uuid).First(r)
	if db.IsNotFound(err) {
		return nil, notFound("Project not found.")
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("load project %q of team %d: %w", uuid, teamID, err))
	}

	return &project, nil
}

func environmentForTeam(r *web.Request, teamID int64) (*models.Environment, *web.Response) {
	project, failed := projectForTeam(r, teamID, r.PathValue("uuid"))
	if failed != nil {
		return nil, failed
	}

	nameOrUUID := r.PathValue("environment_name_or_uuid")
	environment, err := model.Query[models.Environment]().
		WhereEq("project_id", project.ID).
		WhereEq("name", nameOrUUID).
		First(r)
	if db.IsNotFound(err) {
		environment, err = model.Query[models.Environment]().
			WhereEq("project_id", project.ID).
			WhereEq("uuid", nameOrUUID).
			First(r)
	}
	if db.IsNotFound(err) {
		return nil, notFound("Environment not found.")
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("load environment %q of project %d: %w", nameOrUUID, project.ID, err))
	}

	return &environment, nil
}

func serverForTeam(r *web.Request, teamID int64, uuid string) (*models.Server, *web.Response) {
	server, err := model.Query[models.Server]().
		WhereEq("team_id", teamID).
		WhereEq("uuid", uuid).
		WhereNull("deleted_at").
		First(r)
	if db.IsNotFound(err) {
		return nil, notFound("Server not found.")
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("load server %q of team %d: %w", uuid, teamID, err))
	}

	return &server, nil
}

// requireReadAccess lets a member of the team read its shared variables.
func requireReadAccess(r *web.Request, teamID int64) error {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return auth.ErrUnauthenticated
	}
	role, err := user.RoleInTeam(r.Context(), teamID)
	if err != nil {
		return fmt.Errorf("load the role of user %d in team %d: %w", user.ID, teamID, err)
	}
	if role == "" {
		return forbidden()
	}

	return nil
}

func requireTeamAdmin(r *web.Request, teamID int64) error {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return auth.ErrUnauthenticated
	}
	admin, err := user.IsAdminOfTeam(r.Context(), teamID)
	if err != nil {
		return fmt.Errorf("load the admin flag of user %d in team %d: %w", user.ID, teamID, err)
	}
	if !admin {
		return forbidden()
	}

	return nil
}

// requireEnvironmentVariableChange applies SharedEnvironmentVariablePolicy: a
// project or environment variable follows the access on its project or
// environment, and a team or server variable needs an admin. Until the access
// grants of M-17 land, a write on a project or environment also needs an admin,
// which never grants more than PHP does.
func requireEnvironmentVariableChange(r *web.Request, variable *models.SharedEnvironmentVariable) error {
	return requireTeamAdmin(r, variable.TeamID)
}

func invalidRequest(message string) *web.Response {
	return web.JSON(map[string]string{
		"message": "Invalid request.",
		"error":   message,
	}).WithStatus(http.StatusBadRequest)
}

func notFound(message string) *web.Response {
	return web.Fail(&web.Error{Status: http.StatusNotFound, Message: message})
}

func forbidden() error {
	return &web.Error{Status: http.StatusForbidden, Message: "This action is unauthorized."}
}

func conflict(message string) *web.Response {
	return web.JSON(map[string]string{"message": message}).WithStatus(http.StatusConflict)
}

// rejectedValue is the ValidationException that the model hook throws for a
// value with a NUL byte, as the API renders it.
func rejectedValue() *web.Response {
	message := "The value cannot contain a NUL character."

	return web.JSON(map[string]any{
		"message": message,
		"errors":  map[string][]string{"value": {message}},
	}).WithStatus(http.StatusUnprocessableEntity)
}

func alreadyExists() *web.Response {
	return conflict("Environment variable already exists. Use PATCH request to update it.")
}

func contains(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}

	return false
}
