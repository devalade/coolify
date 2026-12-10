package gitsources

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/git"
	"app/middleware"
	"app/models"
)

const (
	a17GithubNotFoundMessage = "GitHub app not found."
	a17GithubDeletedMessage  = "GitHub app deleted successfully"
)

// a17GithubCreateFields are the fields a GitHub App payload may carry.
var a17GithubCreateFields = map[string]bool{
	"name":             true,
	"organization":     true,
	"api_url":          true,
	"html_url":         true,
	"custom_user":      true,
	"custom_port":      true,
	"app_id":           true,
	"installation_id":  true,
	"client_id":        true,
	"client_secret":    true,
	"webhook_secret":   true,
	"private_key_uuid": true,
	"is_system_wide":   true,
}

var a17OrganizationPattern = regexp.MustCompile(`^[^\s/?#]+$`)

var a17GithubPathSegmentPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

// GithubIndex answers GET /api/v1/github-apps with the team's GitHub Apps and
// the instance-wide ones, hiding the secrets the token may not read.
func GithubIndex(r *web.Request) *web.Response {
	teamID, ok := a17TeamID(r)
	if !ok {
		return a17InvalidToken()
	}

	apps, err := model.Query[models.GithubApp]().Scope(models.GithubAppsOwnedByTeam(teamID)).Get(r)
	if err != nil {
		return web.Fail(err)
	}

	flags, _ := middleware.SensitiveFlagsFrom(r.Context())
	payloads := make([]map[string]any, 0, len(apps))
	for _, app := range apps {
		payload, err := a17GithubPayload(r, app, flags.CanReadSensitive && app.TeamID == teamID)
		if err != nil {
			return web.Fail(err)
		}
		payloads = append(payloads, payload)
	}

	return web.JSON(payloads)
}

// GithubStore answers POST /api/v1/github-apps.
func GithubStore(r *web.Request) *web.Response {
	teamID, ok := a17TeamID(r)
	if !ok {
		return a17InvalidToken()
	}

	admin, err := a17UserIsAdmin(r, teamID)
	if err != nil {
		return web.Fail(err)
	}
	if !admin {
		return a17Unauthorized()
	}

	input, bad := a17Input(r)
	if bad != nil {
		return bad
	}

	if raw, present := input["organization"]; present && raw != nil {
		if text, isText := raw.(string); isText {
			input["organization"] = a17NormalizeOrganization(text)
		}
	}

	errors := a17ValidateGithubCreate(r, input)
	if !errors.empty() {
		return errors.validationFailed("Validation failed.")
	}

	systemWide := a17BoolValue(input, "is_system_wide")
	if !a17InstanceIsCloud(r) && systemWide {
		allowed, err := a17CanManageSystemSources(r)
		if err != nil {
			return web.Fail(err)
		}
		if !allowed {
			return a17Unauthorized()
		}
	}

	privateKeyUUID, _ := a17StringValue(input, "private_key_uuid")
	privateKey, err := model.Query[models.PrivateKey]().
		WhereEq("uuid", privateKeyUUID).
		WhereEq("team_id", teamID).
		First(r)
	if db.IsNotFound(err) {
		return a17NotFound("Private key not found or does not belong to your team.")
	}
	if err != nil {
		return web.Fail(err)
	}

	htmlURL, _ := a17StringValue(input, "html_url")
	apiURL, hasAPIURL := a17StringValue(input, "api_url")
	if !hasAPIURL || apiURL == "" {
		apiURL, err = git.GithubAPIURLFromHTMLURL(htmlURL)
		if err != nil {
			return web.Fail(err)
		}
	}

	organization, _ := a17StringValue(input, "organization")
	customUser, hasCustomUser := a17StringValue(input, "custom_user")
	if !hasCustomUser || customUser == "" {
		customUser = "git"
	}
	customPort := int64(22)
	if port, isInteger := a17IntegerValue(input, "custom_port"); isInteger {
		customPort = port
	}
	appID, _ := a17IntegerValue(input, "app_id")
	installationID, _ := a17IntegerValue(input, "installation_id")
	clientID, _ := a17StringValue(input, "client_id")
	clientSecret, _ := a17StringValue(input, "client_secret")
	webhookSecret, _ := a17StringValue(input, "webhook_secret")
	name, _ := a17StringValue(input, "name")

	app := models.GithubApp{
		Name:           name,
		Organization:   a17OptionalStringPointer(organization),
		APIURL:         apiURL,
		HTMLURL:        htmlURL,
		CustomUser:     customUser,
		CustomPort:     int32(customPort),
		AppID:          a17Int32Pointer(appID),
		InstallationID: a17Int32Pointer(installationID),
		ClientID:       &clientID,
		ClientSecret:   a17Encrypted(clientSecret),
		WebhookSecret:  a17Encrypted(webhookSecret),
		IsSystemWide:   systemWide,
		IsPublic:       false,
		PrivateKeyID:   &privateKey.ID,
		TeamID:         teamID,
	}
	if err := model.Create(r, &app); err != nil {
		return web.Fail(err)
	}

	audit.LogRequest(r, "api.github_app.created", map[string]any{
		"team_id":         teamID,
		"github_app_uuid": app.UUID,
		"github_app_name": app.Name,
	}, "info")

	// The PHP controller answers with the model it just built, so the columns
	// the payload did not set are absent and team_id keeps the token's text.
	payload := map[string]any{
		"id":              app.ID,
		"uuid":            app.UUID,
		"name":            app.Name,
		"organization":    nil,
		"api_url":         app.APIURL,
		"html_url":        app.HTMLURL,
		"custom_user":     app.CustomUser,
		"custom_port":     app.CustomPort,
		"app_id":          app.AppID,
		"installation_id": app.InstallationID,
		"client_id":       app.ClientID,
		"private_key_id":  app.PrivateKeyID,
		"is_public":       app.IsPublic,
		"team_id":         a17TeamIDValue(r),
		"created_at":      app.CreatedAt,
		"updated_at":      app.UpdatedAt,
		"type":            "github",
	}
	if app.Organization != nil {
		payload["organization"] = *app.Organization
	}
	if !a17InstanceIsCloud(r) {
		payload["is_system_wide"] = app.IsSystemWide
	}

	return web.JSON(payload).WithStatus(http.StatusCreated)
}

// GithubUpdate answers PATCH /api/v1/github-apps/{github_app_id}.
func GithubUpdate(r *web.Request) *web.Response {
	teamID, ok := a17TeamID(r)
	if !ok {
		return a17InvalidToken()
	}

	app, err := a17FindGithubApp(r, teamID)
	if db.IsNotFound(err) {
		return a17NotFound(a17GithubNotFoundMessage)
	}
	if err != nil {
		return web.Fail(err)
	}

	allowed, err := a17CanManage(r, app.TeamID, app.IsSystemWide)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return a17Unauthorized()
	}

	input, bad := a17Input(r)
	if bad != nil {
		return bad
	}

	if raw, present := input["organization"]; present && raw != nil {
		if text, isText := raw.(string); isText {
			input["organization"] = a17NormalizeOrganization(text)
		}
	}

	errors := a17Errors{}
	values := db.Values{}

	if raw, present := input["name"]; present {
		if text, isText := raw.(string); isText {
			values["name"] = text
		} else {
			a17MustBeString(errors, "name")
		}
	}
	if raw, present := input["organization"]; present {
		if raw == nil {
			values["organization"] = nil
		} else if text, isText := raw.(string); isText {
			if !a17OrganizationPattern.MatchString(text) {
				a17FormatInvalid(errors, "organization")
			} else {
				values["organization"] = text
			}
		} else {
			a17MustBeString(errors, "organization")
		}
	}
	for _, field := range []string{"api_url", "html_url"} {
		raw, present := input[field]
		if !present {
			continue
		}
		text, isText := raw.(string)
		if !isText {
			a17MustBeURL(errors, field)
			a17MustBeSafeURL(errors, field)
			continue
		}
		if !a17IsURL(text) {
			a17MustBeURL(errors, field)
			a17MustBeSafeURL(errors, field)
			continue
		}
		if err := a17CheckGitURL(r, text); err != nil {
			a17SafeURLMessage(r, errors, field, err)
			continue
		}
		values[field] = text
	}
	if raw, present := input["custom_user"]; present {
		if text, isText := raw.(string); isText {
			values["custom_user"] = text
		} else {
			a17MustBeString(errors, "custom_user")
		}
	}
	if _, present := input["custom_port"]; present {
		if port, isInteger := a17IntegerValue(input, "custom_port"); !isInteger {
			a17MustBeInteger(errors, "custom_port")
		} else if port < 1 {
			a17MustBeAtLeast(errors, "custom_port", 1)
		} else if port > 65535 {
			a17MustNotExceedNumber(errors, "custom_port", 65535)
		} else {
			values["custom_port"] = int32(port)
		}
	}
	for _, field := range []string{"app_id", "installation_id"} {
		if _, present := input[field]; !present {
			continue
		}
		if id, isInteger := a17IntegerValue(input, field); isInteger {
			values[field] = int32(id)
		} else {
			a17MustBeInteger(errors, field)
		}
	}
	if raw, present := input["client_id"]; present {
		if text, isText := raw.(string); isText {
			values["client_id"] = text
		} else {
			a17MustBeString(errors, "client_id")
		}
	}
	for _, field := range []string{"client_secret", "webhook_secret"} {
		raw, present := input[field]
		if !present {
			continue
		}
		if raw == nil {
			values[field] = nil
			continue
		}
		text, isText := raw.(string)
		if !isText {
			a17MustBeString(errors, field)
			continue
		}
		values[field] = crypt.NewEncrypted(text)
	}
	if raw, present := input["private_key_uuid"]; present {
		if text, isText := raw.(string); isText {
			values["private_key_uuid"] = text
		} else {
			a17MustBeString(errors, "private_key_uuid")
		}
	}
	if _, present := input["is_system_wide"]; present && !a17InstanceIsCloud(r) {
		if a17IsBooleanInput(input["is_system_wide"]) {
			values["is_system_wide"] = a17BoolValue(input, "is_system_wide")
		} else {
			a17MustBeBoolean(errors, "is_system_wide")
		}
	}

	if !errors.empty() {
		return errors.validationFailed("Validation error")
	}

	if !a17InstanceIsCloud(r) && a17BoolValue(input, "is_system_wide") && !app.IsSystemWide {
		allowed, err := a17CanManageSystemSources(r)
		if err != nil {
			return web.Fail(err)
		}
		if !allowed {
			return a17Unauthorized()
		}
	}

	if htmlURL, isText := values["html_url"].(string); isText {
		if apiURL, hasAPIURL := values["api_url"].(string); !hasAPIURL || apiURL == "" {
			derived, err := git.GithubAPIURLFromHTMLURL(htmlURL)
			if err != nil {
				return web.Fail(err)
			}
			values["api_url"] = derived
		}
	}

	if uuid, isText := values["private_key_uuid"].(string); isText {
		privateKey, err := model.Query[models.PrivateKey]().
			WhereEq("uuid", uuid).
			WhereEq("team_id", teamID).
			First(r)
		if db.IsNotFound(err) {
			return a17NotFound("Private key not found or does not belong to your team")
		}
		if err != nil {
			return web.Fail(err)
		}
		delete(values, "private_key_uuid")
		values["private_key_id"] = privateKey.ID
	}

	if len(values) > 0 {
		if err := models.F14Update(r, &app, values); err != nil {
			return web.Fail(err)
		}
	}

	audit.LogRequest(r, "api.github_app.updated", map[string]any{
		"team_id":         teamID,
		"github_app_uuid": app.UUID,
		"github_app_name": app.Name,
		"changed_fields":  a17GithubUpdateFields(r),
	}, "info")

	payload, err := a17ModelMap(app)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{
		"message": "GitHub app updated successfully",
		"data":    payload,
	})
}

// GithubDestroy answers DELETE /api/v1/github-apps/{github_app_id}.
func GithubDestroy(r *web.Request) *web.Response {
	teamID, ok := a17TeamID(r)
	if !ok {
		return a17InvalidToken()
	}

	app, err := a17FindGithubApp(r, teamID)
	if db.IsNotFound(err) {
		return a17NotFound(a17GithubNotFoundMessage)
	}
	if err != nil {
		return web.Fail(err)
	}

	allowed, err := a17CanManage(r, app.TeamID, app.IsSystemWide)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return a17Unauthorized()
	}

	applications, err := db.Table("applications").
		Where("source_type", "=", models.GithubAppMorphName).
		Where("source_id", "=", app.ID).
		WhereNull("deleted_at").
		Count(r)
	if err != nil {
		return web.Fail(err)
	}
	if applications > 0 {
		return a17Conflict(fmt.Sprintf(
			"This GitHub app is being used by %d application(s). Please delete all applications first.",
			applications,
		))
	}

	uuid, name := app.UUID, app.Name
	if err := models.F14Delete(r, &app); err != nil {
		return web.Fail(err)
	}

	audit.LogRequest(r, "api.github_app.deleted", map[string]any{
		"team_id":         teamID,
		"github_app_uuid": uuid,
		"github_app_name": name,
	}, "info")

	return web.JSON(map[string]string{"message": a17GithubDeletedMessage})
}

// GithubRepositories answers GET /api/v1/github-apps/{github_app_id}/repositories.
func GithubRepositories(r *web.Request) *web.Response {
	teamID, ok := a17TeamID(r)
	if !ok {
		return a17InvalidToken()
	}

	app, err := a17FindGithubApp(r, teamID)
	if db.IsNotFound(err) {
		return a17NotFound(a17GithubNotFoundMessage)
	}
	if err != nil {
		return web.Fail(err)
	}

	client := git.NewClient()
	token, err := git.GithubInstallationToken(r.Context(), client, &app, a17PrivateKey(r, app), time.Now(), 20*time.Second)
	if err != nil {
		return web.Fail(err)
	}

	repositories := make([]any, 0, 16)
	for page := 1; page <= 100; page++ {
		response, err := git.A17GithubRead(
			r.Context(), client, &app, token,
			fmt.Sprintf("/installation/repositories?per_page=100&page=%d", page),
		)
		if err != nil {
			return web.Fail(err)
		}
		if response.StatusCode != http.StatusOK {
			message, known := response.JSONStringMember("message")
			if !known || message == "" {
				message = "Failed to load repositories"
			}

			return web.JSON(map[string]string{"message": message}).WithStatus(response.StatusCode)
		}

		var answer struct {
			Repositories []any `json:"repositories"`
		}
		if err := json.Unmarshal(response.Body, &answer); err != nil {
			return web.Fail(fmt.Errorf("decode the repositories of %s: %w", app.Name, err))
		}
		if len(answer.Repositories) == 0 {
			break
		}
		repositories = append(repositories, answer.Repositories...)
	}

	sort.SliceStable(repositories, func(i, j int) bool {
		return a17NameOf(repositories[i]) < a17NameOf(repositories[j])
	})

	return web.JSON(map[string]any{"repositories": repositories})
}

// GithubBranches answers GET
// /api/v1/github-apps/{github_app_id}/repositories/{owner}/{repo}/branches.
func GithubBranches(r *web.Request) *web.Response {
	teamID, ok := a17TeamID(r)
	if !ok {
		return a17InvalidToken()
	}

	owner := r.PathValue("owner")
	repo := r.PathValue("repo")
	errors := a17Errors{}
	for _, field := range []struct {
		name  string
		value string
	}{{"owner", owner}, {"repo", repo}} {
		if !a17GithubPathSegmentPattern.MatchString(field.value) || field.value == "." || field.value == ".." {
			errors.add(field.name, "The "+field.name+" is invalid.")
		}
	}
	if !errors.empty() {
		return errors.validationFailed("Validation failed.")
	}

	app, err := a17FindGithubApp(r, teamID)
	if db.IsNotFound(err) {
		return a17NotFound(a17GithubNotFoundMessage)
	}
	if err != nil {
		return web.Fail(err)
	}

	client := git.NewClient()
	token, err := git.GithubInstallationToken(r.Context(), client, &app, a17PrivateKey(r, app), time.Now(), 20*time.Second)
	if err != nil {
		return web.Fail(err)
	}

	endpoint := "/repos/" + git.EncodeGithubPathSegment(owner) + "/" + git.EncodeGithubPathSegment(repo) + "/branches"
	response, err := git.A17GithubRead(r.Context(), client, &app, token, endpoint)
	if err != nil {
		return web.Fail(err)
	}
	if response.StatusCode != http.StatusOK {
		message, _ := response.JSONStringMember("message")

		return web.JSON(map[string]any{
			"message": "Error loading branches from GitHub.",
			"error":   a17JSONOrNull(message),
		}).WithStatus(response.StatusCode)
	}

	var branches any
	if err := json.Unmarshal(response.Body, &branches); err != nil {
		branches = nil
	}

	return web.JSON(map[string]any{"branches": branches})
}

// a17FindGithubApp loads the GitHub App of the path within the token's team.
func a17FindGithubApp(r *web.Request, teamID int64) (models.GithubApp, error) {
	id, err := strconv.ParseInt(r.PathValue("github_app_id"), 10, 64)
	if err != nil {
		return models.GithubApp{}, &db.NotFoundError{Table: "github_apps"}
	}

	return model.Query[models.GithubApp]().
		WhereEq("id", id).
		WhereEq("team_id", teamID).
		First(r)
}

// a17PrivateKey loads the key that signs the App's installation token.
func a17PrivateKey(r *web.Request, app models.GithubApp) *models.PrivateKey {
	if app.PrivateKeyID == nil {
		return nil
	}

	key, err := model.Find[models.PrivateKey](r.Context(), *app.PrivateKeyID)
	if err != nil {
		return nil
	}

	return &key
}

// a17GithubPayload serializes one App and adds the secrets only an admin with a
// sensitive token of its own team may read.
func a17GithubPayload(r *web.Request, app models.GithubApp, reveal bool) (map[string]any, error) {
	payload, err := a17ModelMap(app)
	if err != nil {
		return nil, err
	}
	if reveal {
		payload["client_secret"] = a17EncryptedString(app.ClientSecret)
		payload["webhook_secret"] = a17EncryptedString(app.WebhookSecret)
	}

	return payload, nil
}

func a17ValidateGithubCreate(r *web.Request, input map[string]any) a17Errors {
	errors := a17Errors{}

	if a17NullOrMissing(input, "name") {
		a17Required(errors, "name")
	} else if text, isText := a17StringValue(input, "name"); !isText {
		a17MustBeString(errors, "name")
	} else if len([]rune(text)) > 255 {
		a17MustNotExceedCharacters(errors, "name", 255)
	}

	if !a17NullOrMissing(input, "organization") {
		if text, isText := a17StringValue(input, "organization"); !isText {
			a17MustBeString(errors, "organization")
		} else {
			if len([]rune(text)) > 255 {
				a17MustNotExceedCharacters(errors, "organization", 255)
			}
			if text != "" && !a17OrganizationPattern.MatchString(text) {
				a17FormatInvalid(errors, "organization")
			}
		}
	}

	if !a17NullOrMissing(input, "api_url") {
		if text, isText := a17StringValue(input, "api_url"); !isText {
			a17MustBeString(errors, "api_url")
		} else if !a17IsURL(text) {
			a17MustBeURL(errors, "api_url")
			a17MustBeSafeURL(errors, "api_url")
		} else if err := a17CheckGitURL(r, text); err != nil {
			a17SafeURLMessage(r, errors, "api_url", err)
		}
	}

	if a17NullOrMissing(input, "html_url") {
		a17Required(errors, "html_url")
	} else if text, isText := a17StringValue(input, "html_url"); !isText {
		a17MustBeString(errors, "html_url")
	} else if !a17IsURL(text) {
		a17MustBeURL(errors, "html_url")
		a17MustBeSafeURL(errors, "html_url")
	} else if err := a17CheckGitURL(r, text); err != nil {
		a17SafeURLMessage(r, errors, "html_url", err)
	}

	if !a17NullOrMissing(input, "custom_user") {
		if text, isText := a17StringValue(input, "custom_user"); !isText {
			a17MustBeString(errors, "custom_user")
		} else if len([]rune(text)) > 255 {
			a17MustNotExceedCharacters(errors, "custom_user", 255)
		}
	}

	if !a17NullOrMissing(input, "custom_port") {
		if port, isInteger := a17IntegerValue(input, "custom_port"); !isInteger {
			a17MustBeInteger(errors, "custom_port")
		} else if port < 1 {
			a17MustBeAtLeast(errors, "custom_port", 1)
		} else if port > 65535 {
			a17MustNotExceedNumber(errors, "custom_port", 65535)
		}
	}

	for _, field := range []string{"app_id", "installation_id"} {
		if a17NullOrMissing(input, field) {
			a17Required(errors, field)
			continue
		}
		if _, isInteger := a17IntegerValue(input, field); !isInteger {
			a17MustBeInteger(errors, field)
		}
	}

	for _, field := range []string{"client_id", "client_secret", "webhook_secret", "private_key_uuid"} {
		if a17NullOrMissing(input, field) {
			a17Required(errors, field)
			continue
		}
		text, isText := a17StringValue(input, field)
		if !isText {
			a17MustBeString(errors, field)
			continue
		}
		if field == "client_id" && len([]rune(text)) > 255 {
			a17MustNotExceedCharacters(errors, field, 255)
		}
	}

	if raw, present := input["is_system_wide"]; present && raw != nil && !a17IsBooleanInput(raw) {
		a17MustBeBoolean(errors, "is_system_wide")
	}

	for field := range input {
		if !a17GithubCreateFields[field] {
			errors.add(field, "This field is not allowed.")
		}
	}

	return errors
}

// a17GithubUpdateFields is the field list the update audit event records: the
// allowed fields without the credentials.
func a17GithubUpdateFields(r *web.Request) []string {
	fields := []string{
		"name",
		"organization",
		"api_url",
		"html_url",
		"custom_user",
		"custom_port",
		"app_id",
		"installation_id",
		"client_id",
	}
	if !a17InstanceIsCloud(r) {
		fields = append(fields, "is_system_wide")
	}

	return fields
}

func a17NameOf(repository any) string {
	object, ok := repository.(map[string]any)
	if !ok {
		return ""
	}
	name, _ := object["name"].(string)

	return name
}

func a17JSONOrNull(value string) any {
	if value == "" {
		return nil
	}

	return value
}

func a17Int32Pointer(value int64) *int32 {
	if value == 0 {
		return nil
	}
	converted := int32(value)

	return &converted
}

func a17OptionalStringPointer(value string) *string {
	if value == "" {
		return nil
	}

	return &value
}

// a17NormalizeOrganization trims the slashes and whitespace around a GitHub
// organization slug, as normalizeGithubOrganization() does.
func a17NormalizeOrganization(organization string) any {
	trimmed := strings.Trim(organization, "/ \t\n\r\x00\x0B")
	if trimmed == "" {
		return nil
	}

	return trimmed
}

func a17IsBooleanInput(value any) bool {
	switch typed := value.(type) {
	case bool:
		return true
	case float64:
		return typed == 0 || typed == 1
	case string:
		return typed == "0" || typed == "1"
	}

	return false
}

// a17InstanceIsCloud reports whether the instance runs on Coolify Cloud, where
// the is_system_wide option does not exist.
func a17InstanceIsCloud(*web.Request) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("SELF_HOSTED"))) {
	case "false", "0":
		return true
	default:
		return false
	}
}
