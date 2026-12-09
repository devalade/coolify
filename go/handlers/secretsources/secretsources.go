// Package secretsources answers the secret manager endpoints of the REST API:
// the source of an application, service, or database, its key names, and the
// {{vault.KEY}} reference variables made from it. Secret values never leave
// the secret manager; only key names reach the response.
package secretsources

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/secretmanagers"
	"app/middleware"
	"app/models"
)

// resourceMorphs are the resourceable_type values that a resource type of the
// route maps to, in the order queryDatabaseByUuidWithinTeam reads them.
var resourceMorphs = map[string][]struct{ table, morph string }{
	"applications": {{table: "applications", morph: models.ApplicationMorphName}},
	"services":     {{table: "services", morph: `App\Models\Service`}},
	"databases": {
		{table: "standalone_postgresqls", morph: `App\Models\StandalonePostgresql`},
		{table: "standalone_redis", morph: `App\Models\StandaloneRedis`},
		{table: "standalone_mongodbs", morph: `App\Models\StandaloneMongodb`},
		{table: "standalone_mysqls", morph: `App\Models\StandaloneMysql`},
		{table: "standalone_mariadbs", morph: `App\Models\StandaloneMariadb`},
		{table: "standalone_keydbs", morph: `App\Models\StandaloneKeydb`},
		{table: "standalone_dragonflies", morph: `App\Models\StandaloneDragonfly`},
		{table: "standalone_clickhouses", morph: `App\Models\StandaloneClickhouse`},
		{table: "standalone_sqlites", morph: `App\Models\StandaloneSqlite`},
	},
}

// resource is the application, service, or database of the route, resolved in
// the token team.
type resource struct {
	Type   string
	Morph  string
	ID     int64
	UUID   string
	Name   string
	TeamID int64
}

type sourceResponse struct {
	Linked               bool             `json:"linked"`
	IntegrationTokenUUID *string          `json:"integration_token_uuid"`
	Provider             *string          `json:"provider"`
	Settings             any              `json:"settings"`
	AvailableTokens      []availableToken `json:"available_tokens"`
}

type availableToken struct {
	UUID     string `json:"uuid"`
	Name     string `json:"name"`
	Provider string `json:"provider"`
}

// Show returns the source of the resource and the tokens it can link.
func Show(r *web.Request) *web.Response {
	found, failed := findResource(r, false)
	if failed != nil {
		return failed
	}

	return web.JSON(sourceData(r, found))
}

// Update links a secret manager token of the team, or changes the token or
// settings of the existing link.
func Update(r *web.Request) *web.Response {
	found, failed := findResource(r, true)
	if failed != nil {
		return failed
	}

	payload, failed := readPayload(r)
	if failed != nil {
		return failed
	}

	uuid, isString := payload["integration_token_uuid"].(string)
	if !isString {
		return notFound("Secret manager integration token not found.")
	}
	token, failed := findToken(r, found, uuid)
	if failed != nil {
		return failed
	}

	rules := secretmanagers.SettingsRules(token.Provider, token.DopplerTokenType())
	settings, failed := validateSourcePayload(payload, rules)
	if failed != nil {
		return failed
	}

	link, err := linkSource(r, found, token, settings)
	if err != nil {
		return web.Fail(err)
	}

	audit.LogRequest(r, sourceEvent(found, "source_updated"), sourceAuditContext(found, map[string]any{
		"integration_token_uuid": token.UUID,
		"provider":               token.Provider,
	}), models.AuditLevelInfo)

	return web.JSON(map[string]any{
		"integration_token_uuid": token.UUID,
		"provider":               token.Provider,
		"settings":               settingsValue(link),
	})
}

// Destroy removes the source of the resource.
func Destroy(r *web.Request) *web.Response {
	found, failed := findResource(r, true)
	if failed != nil {
		return failed
	}

	link, err := sourceLink(r, found)
	if err != nil {
		return web.Fail(err)
	}
	if link == nil {
		return noSource()
	}
	token := linkToken(r, link)

	if err := model.Delete(r, link); err != nil {
		return web.Fail(fmt.Errorf("delete the secret manager link of %s %d: %w", found.Type, found.ID, err))
	}

	attributes := map[string]any{}
	if token != nil {
		attributes["integration_token_uuid"] = token.UUID
		attributes["provider"] = token.Provider
	}
	audit.LogRequest(r, sourceEvent(found, "source_removed"), sourceAuditContext(found, attributes), models.AuditLevelInfo)

	return web.JSON(map[string]string{
		"message": "Secret manager source removed. Existing {{vault.*}} variables fail the next deployment until they are removed.",
	})
}

// Keys lists the key names of the linked source.
func Keys(r *web.Request) *web.Response {
	found, failed := findResource(r, true)
	if failed != nil {
		return failed
	}

	link, err := sourceLink(r, found)
	if err != nil {
		return web.Fail(err)
	}
	if link == nil {
		return noSource()
	}

	keys, err := sourceFor(r, found, link).KeyNames(r)
	if err != nil {
		return couldNotFetchKeys(err)
	}

	audit.LogRequest(r, sourceEvent(found, "keys_viewed"), sourceAuditContext(found, map[string]any{
		"key_count": len(keys),
	}), models.AuditLevelInfo)

	return web.JSON(map[string][]string{"keys": keys})
}

// StoreReference adds one {{vault.KEY}} variable for a key of the linked
// source.
func StoreReference(r *web.Request) *web.Response {
	found, failed := findResource(r, true)
	if failed != nil {
		return failed
	}

	link, err := sourceLink(r, found)
	if err != nil {
		return web.Fail(err)
	}
	if link == nil {
		return noSource()
	}

	payload, failed := readPayload(r)
	if failed != nil {
		return failed
	}
	key, failed := validateReferencePayload(payload)
	if failed != nil {
		return failed
	}

	keys, err := sourceFor(r, found, link).KeyNames(r)
	if err != nil {
		return couldNotFetchKeys(err)
	}
	if !contains(keys, key) {
		return validationFailed(map[string][]string{
			"key": {key + " is not a key of the secret manager source."},
		})
	}

	if err := addReference(r, found, key); err != nil {
		if fieldErrors, ok := err.(fieldError); ok {
			return validationFailed(map[string][]string{"key": {fieldErrors.message}})
		}

		return web.Fail(fmt.Errorf("add the reference variable %q: %w", key, err))
	}

	audit.LogRequest(r, sourceEvent(found, "reference_created"), sourceAuditContext(found, map[string]any{
		"secret_key": key,
	}), models.AuditLevelInfo)

	return web.JSON(map[string]string{
		"key":   key,
		"value": secretmanagers.ReferenceValue(key),
	}).WithStatus(http.StatusCreated)
}

// StoreImport adds a {{vault.KEY}} variable for every key of the linked source
// that has no variable yet.
func StoreImport(r *web.Request) *web.Response {
	found, failed := findResource(r, true)
	if failed != nil {
		return failed
	}

	link, err := sourceLink(r, found)
	if err != nil {
		return web.Fail(err)
	}
	if link == nil {
		return noSource()
	}

	keys, err := sourceFor(r, found, link).KeyNames(r)
	if err != nil {
		return couldNotFetchKeys(err)
	}
	existing, err := referenceKeys(r, found)
	if err != nil {
		return web.Fail(err)
	}
	plan := secretmanagers.PlanImport(keys, existing)

	for _, key := range plan.Imported {
		if err := createReference(r, found, key); err != nil {
			return web.Fail(fmt.Errorf("import the reference variable %q: %w", key, err))
		}
	}

	audit.LogRequest(r, sourceEvent(found, "references_imported"), sourceAuditContext(found, map[string]any{
		"key_count":         len(plan.Imported),
		"secret_keys":       plan.Imported,
		"skipped_key_count": len(plan.Skipped),
	}), models.AuditLevelInfo)

	return web.JSON(map[string][]string{
		"imported": plan.Imported,
		"skipped":  plan.Skipped,
	})
}

func findResource(r *web.Request, write bool) (*resource, *web.Response) {
	token := middleware.CurrentAPIToken(r.Context())
	if token == nil {
		return nil, web.Fail(auth.ErrUnauthenticated)
	}
	teamID, err := strconv.ParseInt(strings.TrimSpace(token.TeamID), 10, 64)
	if err != nil {
		return nil, web.JSON(map[string]string{
			"message": "Invalid token.",
			"docs":    "https://coolify.io/docs/api-reference/authorization",
		}).WithStatus(http.StatusBadRequest)
	}

	resourceType := r.PathValue("resource_type")
	if resourceType == "" {
		resourceType = resourceTypeFromPath(r)
	}
	uuid := r.PathValue("uuid")

	found, err := resourceInTeam(r, resourceType, uuid, teamID)
	if err != nil {
		return nil, web.Fail(err)
	}
	if found == nil {
		return nil, notFound(resourceName(resourceType) + " not found.")
	}

	if write {
		if err := requireTeamAdmin(r, found.TeamID); err != nil {
			return nil, web.Fail(err)
		}
	} else if err := requireReadAccess(r, found.TeamID); err != nil {
		return nil, web.Fail(err)
	}

	return found, nil
}

// resourceTypeFromPath reads the resource type of a route that names it in the
// path, such as /api/v1/applications/{uuid}/secret-manager.
func resourceTypeFromPath(r *web.Request) string {
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/")
	segment, _, _ := strings.Cut(path, "/")

	return segment
}

func resourceInTeam(r *web.Request, resourceType, uuid string, teamID int64) (*resource, error) {
	candidates, ok := resourceMorphs[resourceType]
	if !ok {
		return nil, nil
	}

	environments := db.Table("environments").
		WhereIn("project_id", db.Table("projects").WhereEq("team_id", teamID).Select("id")).
		Select("id")

	for _, candidate := range candidates {
		row, err := db.Table(candidate.table).
			WhereEq("uuid", uuid).
			WhereIn("environment_id", environments).
			WhereNull("deleted_at").
			First[resourceRow](r)
		if db.IsNotFound(err) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("load %s %q: %w", candidate.table, uuid, err)
		}

		return &resource{
			Type:   resourceTypeName(candidate.morph),
			Morph:  candidate.morph,
			ID:     row.ID,
			UUID:   row.UUID,
			Name:   row.Name,
			TeamID: teamID,
		}, nil
	}

	return nil, nil
}

type resourceRow struct {
	ID   int64  `db:"id"`
	UUID string `db:"uuid"`
	Name string `db:"name"`
}

// sourceLink returns the link of the resource, or nil when it has none.
func sourceLink(r *web.Request, found *resource) (*models.SecretManagerLink, error) {
	link, err := model.Query[models.SecretManagerLink]().
		WhereEq("resourceable_type", found.Morph).
		WhereEq("resourceable_id", found.ID).
		First(r)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load the secret manager link of %s %d: %w", found.Type, found.ID, err)
	}

	return &link, nil
}

func linkToken(r *web.Request, link *models.SecretManagerLink) *models.IntegrationToken {
	token, err := model.Find[models.IntegrationToken](r, link.IntegrationTokenID)
	if err != nil {
		return nil
	}

	return &token
}

// findToken returns the secret-capable token of the resource team with the
// given public id.
func findToken(r *web.Request, found *resource, uuid string) (*models.IntegrationToken, *web.Response) {
	tokens, err := teamSecretTokens(r, found.TeamID)
	if err != nil {
		return nil, web.Fail(err)
	}

	token := secretmanagers.FindToken(tokens, uuid)
	if token == nil {
		return nil, notFound("Secret manager integration token not found.")
	}

	return token, nil
}

func teamSecretTokens(r *web.Request, teamID int64) ([]models.IntegrationToken, error) {
	tokens, err := model.Query[models.IntegrationToken]().
		WhereEq("team_id", teamID).
		WhereIn("provider", secretmanagers.SecretManagerProviders).
		OrderBy("id").
		Get(r)
	if err != nil {
		return nil, fmt.Errorf("load the secret manager tokens of team %d: %w", teamID, err)
	}

	return tokens, nil
}

// sourceData is SecretManagerController::sourceData.
func sourceData(r *web.Request, found *resource) sourceResponse {
	response := sourceResponse{AvailableTokens: []availableToken{}}

	link, _ := sourceLink(r, found)
	var linkedToken *models.IntegrationToken
	if link != nil {
		linkedToken = linkToken(r, link)
		response.Linked = true
		if linkedToken != nil {
			response.IntegrationTokenUUID = &linkedToken.UUID
			response.Provider = &linkedToken.Provider
		}
		response.Settings = settingsValue(link)
	}

	teamWide := false
	user := models.CurrentUser(r.Context())
	if user != nil {
		admin, err := user.IsAdminOfTeam(r.Context(), found.TeamID)
		teamWide = err == nil && admin
	}
	tokens, err := teamSecretTokens(r, found.TeamID)
	if err == nil {
		var linkedTokenID *int64
		if link != nil {
			linkedTokenID = &link.IntegrationTokenID
		}
		for _, token := range secretmanagers.AvailableTokens(tokens, linkedTokenID, teamWide) {
			response.AvailableTokens = append(response.AvailableTokens, availableToken{
				UUID:     token.UUID,
				Name:     token.Name,
				Provider: token.Provider,
			})
		}
	}

	return response
}

// linkSource stores the token and settings as the source of the resource,
// replacing the source that is already there.
func linkSource(r *web.Request, found *resource, token *models.IntegrationToken, settings map[string]any) (*models.SecretManagerLink, error) {
	settings = secretmanagers.NormalizeSettings(settings)
	var value *db.JSON[any]
	if settings != nil {
		column := db.NewJSON[any](settings)
		value = &column
	}

	link, err := sourceLink(r, found)
	if err != nil {
		return nil, err
	}
	if link == nil {
		created := models.SecretManagerLink{
			ResourceableType:   found.Morph,
			ResourceableID:     found.ID,
			IntegrationTokenID: token.ID,
			Settings:           value,
		}
		if err := model.Create(r, &created); err != nil {
			return nil, fmt.Errorf("create the secret manager link of %s %d: %w", found.Type, found.ID, err)
		}

		return &created, nil
	}

	values := db.Values{"integration_token_id": token.ID}
	if value != nil {
		values["settings"] = *value
	} else {
		values["settings"] = nil
	}
	if err := model.Update(r, link, values); err != nil {
		return nil, fmt.Errorf("update the secret manager link of %s %d: %w", found.Type, found.ID, err)
	}

	return link, nil
}

// settingsValue is the settings column of a link as JSON: null when the link
// has none, which a nil map would otherwise encode as {}.
func settingsValue(link *models.SecretManagerLink) any {
	if link == nil {
		return nil
	}
	settings := link.SettingsMap()
	if settings == nil {
		return nil
	}

	return settings
}

func sourceFor(r *web.Request, found *resource, link *models.SecretManagerLink) secretmanagers.Source {
	token := linkToken(r, link)
	teamID := found.TeamID

	return secretmanagers.SourceFor(token, link.SettingsMap(), &teamID)
}

func referenceKeys(r *web.Request, found *resource) (map[string]struct{}, error) {
	rows, err := db.Table("environment_variables").
		Where("resourceable_type", "=", found.Morph).
		Where("resourceable_id", "=", found.ID).
		Where("is_preview", "=", false).
		Select("key").
		Get[struct {
		Key string `db:"key"`
	}](r)
	if err != nil {
		return nil, fmt.Errorf("load the environment variables of %s %d: %w", found.Type, found.ID, err)
	}

	keys := make(map[string]struct{}, len(rows))
	for _, row := range rows {
		keys[row.Key] = struct{}{}
	}

	return keys, nil
}

// fieldError is a validation message for the key field.
type fieldError struct {
	message string
}

func (e fieldError) Error() string {
	return e.message
}

func addReference(r *web.Request, found *resource, key string) error {
	existing, err := referenceKeys(r, found)
	if err != nil {
		return err
	}
	if err := secretmanagers.ReferenceKeyError(key, existing); err != nil {
		return fieldError{message: err.Error()}
	}

	return createReference(r, found, key)
}

func createReference(r *web.Request, found *resource, key string) error {
	value := secretmanagers.ReferenceValue(key)
	morph := found.Morph
	id := found.ID
	variable := models.EnvironmentVariable{
		Key:              key,
		Value:            &crypt.Encrypted[string]{Value: value},
		ResourceableType: &morph,
		ResourceableID:   &id,
	}
	if err := model.Create(r, &variable); err != nil {
		return fmt.Errorf("create the environment variable %q: %w", key, err)
	}

	return nil
}

// validateSourcePayload validates the body of an update against the allowed
// fields and the settings rules of the token provider.
func validateSourcePayload(payload map[string]any, rules map[string][]string) (map[string]any, *web.Response) {
	errors := map[string][]string{}
	settings, isMap := payload["settings"].(map[string]any)
	if _, present := payload["settings"]; present && !isMap {
		errors["settings"] = append(errors["settings"], "The settings field must be an array.")
	}

	settingsKeys := make([]string, 0, len(rules))
	for field, fieldRules := range rules {
		name := strings.TrimPrefix(field, "settings.")
		settingsKeys = append(settingsKeys, name)
		raw, present := settings[name]
		if !present || raw == nil {
			if contains(fieldRules, "required") {
				errors[field] = append(errors[field], "This field is required.")
			}

			continue
		}
		if _, ok := raw.(string); !ok && containsString(fieldRules, "string") {
			errors[field] = append(errors[field], "The "+field+" field must be a string.")
		}
	}

	for field := range payload {
		if field != "integration_token_uuid" && field != "settings" {
			errors[field] = append(errors[field], "This field is not allowed.")
		}
	}

	if len(errors) > 0 {
		return nil, validationFailed(errors)
	}

	settings = only(settings, settingsKeys)

	return settings, nil
}

func validateReferencePayload(payload map[string]any) (string, *web.Response) {
	errors := map[string][]string{}
	raw, present := payload["key"]
	key := ""
	if !present || raw == nil {
		errors["key"] = append(errors["key"], "This field is required.")
	} else if text, ok := raw.(string); ok {
		key = text
		if len([]rune(text)) > 255 {
			errors["key"] = append(errors["key"], "The key field may not be greater than 255 characters.")
		}
	} else {
		errors["key"] = append(errors["key"], "The key field must be a string.")
	}

	for field := range payload {
		if field != "key" {
			errors[field] = append(errors[field], "This field is not allowed.")
		}
	}

	if len(errors) > 0 {
		return "", validationFailed(errors)
	}

	return key, nil
}

func only(settings map[string]any, keys []string) map[string]any {
	selected := make(map[string]any, len(keys))
	for _, key := range keys {
		if value, present := settings[key]; present {
			selected[key] = value
		}
	}

	return selected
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

// sourceEvent names one secret manager audit event of a resource.
func sourceEvent(found *resource, action string) string {
	return fmt.Sprintf("api.%s.secret_manager.%s", found.Type, action)
}

func sourceAuditContext(found *resource, extra map[string]any) map[string]any {
	attributes := map[string]any{
		"team_id":            found.TeamID,
		found.Type + "_uuid": found.UUID,
		found.Type + "_name": found.Name,
	}
	for key, value := range extra {
		attributes[key] = value
	}

	return attributes
}

// resourceTypeName is the snake form of the PHP class basename, which the
// audit event names.
func resourceTypeName(morph string) string {
	basename := morph[strings.LastIndex(morph, `\`)+1:]
	name := make([]rune, 0, len(basename))
	for index, char := range basename {
		if char >= 'A' && char <= 'Z' {
			if index > 0 {
				name = append(name, '_')
			}
			name = append(name, char+'a'-'A')

			continue
		}
		name = append(name, char)
	}

	return string(name)
}

func resourceName(resourceType string) string {
	switch resourceType {
	case "applications":
		return "Application"
	case "services":
		return "Service"
	default:
		return "Database"
	}
}

func validationFailed(errors map[string][]string) *web.Response {
	return web.JSON(map[string]any{
		"message": "Validation failed.",
		"errors":  errors,
	}).WithStatus(http.StatusUnprocessableEntity)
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

func noSource() *web.Response {
	return notFound("The resource has no secret manager source.")
}

func couldNotFetchKeys(err error) *web.Response {
	return web.JSON(map[string]string{
		"message": "Could not fetch keys: " + err.Error(),
	}).WithStatus(http.StatusBadRequest)
}

func forbidden() error {
	return &web.Error{Status: http.StatusForbidden, Message: "This action is unauthorized."}
}

func contains(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}

	return false
}

func containsString(values []string, value string) bool {
	return contains(values, value)
}
