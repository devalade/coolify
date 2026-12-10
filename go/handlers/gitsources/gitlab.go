package gitsources

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/str"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/middleware"
	"app/models"
)

const (
	a17GitlabNotFoundMessage = "GitLab app not found."
	a17GitlabDeletedMessage  = "GitLab app deleted successfully"
)

// a17GitlabCreateFields are the fields a GitLab app payload may carry.
var a17GitlabCreateFields = map[string]bool{
	"name":           true,
	"html_url":       true,
	"api_url":        true,
	"custom_user":    true,
	"custom_port":    true,
	"group_name":     true,
	"client_id":      true,
	"client_secret":  true,
	"webhook_token":  true,
	"redirect_uri":   true,
	"is_system_wide": true,
}

// GitlabIndex answers GET /api/v1/gitlab-apps.
func GitlabIndex(r *web.Request) *web.Response {
	teamID, ok := a17TeamID(r)
	if !ok {
		return a17InvalidToken()
	}

	apps, err := model.Query[models.GitlabApp]().Scope(models.GitlabAppsOwnedByTeam(teamID)).Get(r)
	if err != nil {
		return web.Fail(err)
	}

	flags, _ := middleware.SensitiveFlagsFrom(r.Context())
	payloads := make([]map[string]any, 0, len(apps))
	for _, app := range apps {
		payload, err := a17GitlabPayload(r, app, flags.CanReadSensitive && app.TeamID == teamID)
		if err != nil {
			return web.Fail(err)
		}
		payloads = append(payloads, payload)
	}

	return web.JSON(payloads)
}

// GitlabStore answers POST /api/v1/gitlab-apps.
func GitlabStore(r *web.Request) *web.Response {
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

	errors := a17ValidateGitlabCreate(r, input)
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

	htmlURL := strings.TrimRight(a17Text(input, "html_url"), "/")
	apiURL, hasAPIURL := a17StringValue(input, "api_url")
	if hasAPIURL && apiURL != "" {
		apiURL = strings.TrimRight(apiURL, "/")
	} else {
		apiURL = a17GitlabAPIURLFromHTMLURL(htmlURL)
	}

	customUser, hasCustomUser := a17StringValue(input, "custom_user")
	if !hasCustomUser || customUser == "" {
		customUser = "git"
	}
	customPort := int64(22)
	if port, isInteger := a17IntegerValue(input, "custom_port"); isInteger {
		customPort = port
	}
	webhookToken, hasWebhookToken := a17StringValue(input, "webhook_token")
	if !hasWebhookToken || webhookToken == "" {
		webhookToken = str.Random(32)
	}

	app := models.GitlabApp{
		Name:         a17Text(input, "name"),
		HTMLURL:      htmlURL,
		APIURL:       apiURL,
		CustomUser:   customUser,
		CustomPort:   int32(customPort),
		GroupName:    a17OptionalStringPointer(a17Text(input, "group_name")),
		ClientID:     a17OptionalStringPointer(a17Text(input, "client_id")),
		ClientSecret: a17OptionalEncrypted(input, "client_secret"),
		RedirectURI:  a17OptionalStringPointer(a17Text(input, "redirect_uri")),
		IsSystemWide: systemWide,
		IsPublic:     false,
		TeamID:       teamID,
	}
	app.WebhookTokenRaw = &webhookToken
	if err := model.Create(r, &app); err != nil {
		return web.Fail(err)
	}

	audit.LogRequest(r, "api.gitlab_app.created", map[string]any{
		"team_id":         teamID,
		"gitlab_app_uuid": app.UUID,
		"gitlab_app_name": app.Name,
	}, "info")

	fresh, err := model.Find[models.GitlabApp](r.Context(), app.ID)
	if err != nil {
		return web.Fail(err)
	}
	payload, err := a17GitlabPayload(r, fresh, a17CanReadSensitive(r, fresh.TeamID))
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(payload).WithStatus(http.StatusCreated)
}

// GitlabUpdate answers PATCH /api/v1/gitlab-apps/{gitlab_app_id}.
func GitlabUpdate(r *web.Request) *web.Response {
	teamID, ok := a17TeamID(r)
	if !ok {
		return a17InvalidToken()
	}

	app, err := a17FindGitlabApp(r, teamID)
	if db.IsNotFound(err) {
		return a17NotFound(a17GitlabNotFoundMessage)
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

	errors := a17Errors{}
	values := db.Values{}

	if raw, present := input["name"]; present {
		if text, isText := raw.(string); isText {
			if len([]rune(text)) > 255 {
				a17MustNotExceedCharacters(errors, "name", 255)
			} else {
				values["name"] = text
			}
		} else {
			a17MustBeString(errors, "name")
		}
	}
	for _, field := range []string{"html_url", "api_url"} {
		raw, present := input[field]
		if !present {
			continue
		}
		text, isText := raw.(string)
		if !isText {
			a17MustBeString(errors, field)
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
		values[field] = strings.TrimRight(text, "/")
	}
	if raw, present := input["custom_user"]; present {
		if text, isText := raw.(string); isText && len([]rune(text)) <= 255 {
			values["custom_user"] = text
		} else if isText {
			a17MustNotExceedCharacters(errors, "custom_user", 255)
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
	if raw, present := input["group_name"]; present {
		if raw == nil {
			values["group_name"] = nil
		} else if text, isText := raw.(string); isText && len([]rune(text)) <= 255 {
			values["group_name"] = text
		} else if isText {
			a17MustNotExceedCharacters(errors, "group_name", 255)
		} else {
			a17MustBeString(errors, "group_name")
		}
	}
	if raw, present := input["client_id"]; present {
		if raw == nil {
			values["client_id"] = nil
		} else if text, isText := raw.(string); isText && len([]rune(text)) <= 255 {
			values["client_id"] = text
		} else if isText {
			a17MustNotExceedCharacters(errors, "client_id", 255)
		} else {
			a17MustBeString(errors, "client_id")
		}
	}
	for _, field := range []string{"client_secret", "webhook_token"} {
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
		if field == "webhook_token" {
			// GitlabApp.Updating encrypts a plaintext token before the write.
			values[field] = text
		} else {
			values[field] = crypt.NewEncrypted(text)
		}
	}
	if raw, present := input["redirect_uri"]; present {
		if raw == nil {
			values["redirect_uri"] = nil
		} else if text, isText := raw.(string); isText {
			if !a17IsURL(text) {
				a17MustBeURL(errors, "redirect_uri")
			} else {
				values["redirect_uri"] = text
			}
		} else {
			a17MustBeString(errors, "redirect_uri")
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
			values["api_url"] = a17GitlabAPIURLFromHTMLURL(htmlURL)
		}
	}

	if len(values) > 0 {
		if err := models.F14Update(r, &app, values); err != nil {
			return web.Fail(err)
		}
	}

	audit.LogRequest(r, "api.gitlab_app.updated", map[string]any{
		"team_id":         teamID,
		"gitlab_app_uuid": app.UUID,
		"gitlab_app_name": app.Name,
		"changed_fields":  a17GitlabChangedFields(input),
	}, "info")

	fresh, err := model.Find[models.GitlabApp](r.Context(), app.ID)
	if err != nil {
		return web.Fail(err)
	}
	payload, err := a17GitlabPayload(r, fresh, a17CanReadSensitive(r, fresh.TeamID))
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{
		"message": "GitLab app updated successfully",
		"data":    payload,
	})
}

// GitlabDestroy answers DELETE /api/v1/gitlab-apps/{gitlab_app_id}.
func GitlabDestroy(r *web.Request) *web.Response {
	teamID, ok := a17TeamID(r)
	if !ok {
		return a17InvalidToken()
	}

	app, err := a17FindGitlabApp(r, teamID)
	if db.IsNotFound(err) {
		return a17NotFound(a17GitlabNotFoundMessage)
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
		Where("source_type", "=", `App\Models\GitlabApp`).
		Where("source_id", "=", app.ID).
		WhereNull("deleted_at").
		Count(r)
	if err != nil {
		return web.Fail(err)
	}
	if applications > 0 {
		return a17Conflict(fmt.Sprintf(
			"This GitLab app is being used by %d application(s). Please delete all applications first.",
			applications,
		))
	}

	uuid, name := app.UUID, app.Name
	if err := models.F14Delete(r, &app); err != nil {
		return web.Fail(err)
	}

	audit.LogRequest(r, "api.gitlab_app.deleted", map[string]any{
		"team_id":         teamID,
		"gitlab_app_uuid": uuid,
		"gitlab_app_name": name,
	}, "info")

	return web.JSON(map[string]string{"message": a17GitlabDeletedMessage})
}

// a17FindGitlabApp loads the GitLab app of the path within the token's team.
func a17FindGitlabApp(r *web.Request, teamID int64) (models.GitlabApp, error) {
	id, err := strconv.ParseInt(r.PathValue("gitlab_app_id"), 10, 64)
	if err != nil {
		return models.GitlabApp{}, &db.NotFoundError{Table: "gitlab_apps"}
	}

	return model.Query[models.GitlabApp]().
		WhereEq("id", id).
		WhereEq("team_id", teamID).
		First(r)
}

// a17GitlabPayload serializes one GitLab app and adds the secrets only an admin
// with a sensitive token of its own team may read.
func a17GitlabPayload(r *web.Request, app models.GitlabApp, reveal bool) (map[string]any, error) {
	payload, err := a17ModelMap(app)
	if err != nil {
		return nil, err
	}
	if !reveal {
		return payload, nil
	}

	payload["client_secret"] = a17EncryptedString(app.ClientSecret)
	payload["access_token"] = a17EncryptedString(app.AccessToken)
	payload["refresh_token"] = a17EncryptedString(app.RefreshToken)
	if app.WebhookTokenRaw == nil {
		payload["webhook_token"] = nil
	} else {
		token, err := app.WebhookToken(r.Context())
		if err != nil {
			return nil, err
		}
		payload["webhook_token"] = token
	}

	return payload, nil
}

func a17ValidateGitlabCreate(r *web.Request, input map[string]any) a17Errors {
	errors := a17Errors{}

	if a17NullOrMissing(input, "name") {
		a17Required(errors, "name")
	} else if text, isText := a17StringValue(input, "name"); !isText {
		a17MustBeString(errors, "name")
	} else if len([]rune(text)) > 255 {
		a17MustNotExceedCharacters(errors, "name", 255)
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

	for _, field := range []string{"group_name", "client_id"} {
		if a17NullOrMissing(input, field) {
			continue
		}
		if text, isText := a17StringValue(input, field); !isText {
			a17MustBeString(errors, field)
		} else if len([]rune(text)) > 255 {
			a17MustNotExceedCharacters(errors, field, 255)
		}
	}

	for _, field := range []string{"client_secret", "webhook_token"} {
		if a17NullOrMissing(input, field) {
			continue
		}
		if _, isText := a17StringValue(input, field); !isText {
			a17MustBeString(errors, field)
		}
	}

	if !a17NullOrMissing(input, "redirect_uri") {
		if text, isText := a17StringValue(input, "redirect_uri"); !isText {
			a17MustBeString(errors, "redirect_uri")
		} else if !a17IsURL(text) {
			a17MustBeURL(errors, "redirect_uri")
		}
	}

	if raw, present := input["is_system_wide"]; present && raw != nil && !a17IsBooleanInput(raw) {
		a17MustBeBoolean(errors, "is_system_wide")
	}

	for field := range input {
		if !a17GitlabCreateFields[field] {
			errors.add(field, "This field is not allowed.")
		}
	}

	return errors
}

// a17GitlabChangedFields lists the fields the update audit event records: the
// fields the request sent, without the credentials.
func a17GitlabChangedFields(input map[string]any) []string {
	fields := make([]string, 0, len(input))
	for _, field := range []string{
		"name",
		"html_url",
		"api_url",
		"custom_user",
		"custom_port",
		"group_name",
		"client_id",
		"redirect_uri",
		"is_system_wide",
	} {
		if _, present := input[field]; present {
			fields = append(fields, field)
		}
	}

	return fields
}

// a17GitlabAPIURLFromHTMLURL derives the API root of a GitLab instance, as the
// controller does.
func a17GitlabAPIURLFromHTMLURL(htmlURL string) string {
	return strings.TrimRight(htmlURL, "/") + "/api/v4"
}

// a17Text returns a string input value or the empty string.
func a17Text(input map[string]any, key string) string {
	text, _ := a17StringValue(input, key)

	return text
}

// a17CanReadSensitive reports the sensitive flag of the request for a source
// of teamID, as removeSensitiveData() checks it.
func a17CanReadSensitive(r *web.Request, teamID int64) bool {
	flags, ok := middleware.SensitiveFlagsFrom(r.Context())

	return ok && flags.CanReadSensitive && teamID == a17TokenTeam(r)
}

func a17TokenTeam(r *web.Request) int64 {
	teamID, _ := a17TeamID(r)

	return teamID
}
