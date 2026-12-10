package sourceui

import (
	"fmt"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/str"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/git"
	"app/models"
	"app/policies"
)

// u22GitlabSource is the GitLab app the page shows. The secrets never leave
// the server; the page sees whether they are set.
type u22GitlabSource struct {
	UUID            string `json:"uuid"`
	Name            string `json:"name"`
	APIURL          string `json:"apiUrl"`
	HTMLURL         string `json:"htmlUrl"`
	CustomUser      string `json:"customUser"`
	CustomPort      int32  `json:"customPort"`
	ClientID        string `json:"clientId"`
	ClientSecretSet bool   `json:"clientSecretSet"`
	WebhookTokenSet bool   `json:"webhookTokenSet"`
	GroupName       string `json:"groupName"`
	IsSystemWide    bool   `json:"isSystemWide"`
	IsPublic        bool   `json:"isPublic"`
	IsConnected     bool   `json:"isConnected"`
	OwnTeam         bool   `json:"ownTeam"`
	PrivateKeyID    *int64 `json:"privateKeyId"`
}

// u22FindGitlab loads the GitLab app of the path within the session team: its
// own and the instance-wide ones.
func u22FindGitlab(r *web.Request, page *u22Page) (*models.GitlabApp, *web.Response) {
	app, err := model.Query[models.GitlabApp]().
		Scope(models.GitlabAppsOwnedByTeam(page.teamID)).
		WhereEq("uuid", r.PathValue("gitlab_app_uuid")).
		First(r)
	if db.IsNotFound(err) {
		return nil, u22NotFound()
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("load GitLab app %s: %w", r.PathValue("gitlab_app_uuid"), err))
	}
	if failure := u22Authorize(r, policies.ViewGitlabApp(&app)); failure != nil {
		return nil, failure
	}

	return &app, nil
}

func u22FindGitlabForWrite(r *web.Request, page *u22Page) (*models.GitlabApp, *web.Response) {
	app, failure := u22FindGitlab(r, page)
	if failure != nil {
		return nil, failure
	}
	if failure := u22Authorize(r, policies.UpdateGitlabApp(app)); failure != nil {
		return nil, failure
	}

	return app, nil
}

// U22ShowGitlab answers GET /source/gitlab/{gitlab_app_uuid}.
func U22ShowGitlab(r *web.Request) *web.Response {
	page, failure := u22Load(r)
	if failure != nil {
		return failure
	}
	app, failure := u22FindGitlab(r, page)
	if failure != nil {
		return failure
	}

	canUpdate, err := u22Can(r, policies.UpdateGitlabApp(app))
	if err != nil {
		return web.Fail(err)
	}
	canDelete, err := u22Can(r, policies.DeleteGitlabApp(app))
	if err != nil {
		return web.Fail(err)
	}
	canSystemWide, err := u22Can(r, policies.MakeGitAppSystemWide())
	if err != nil {
		return web.Fail(err)
	}
	keys, err := u22PrivateKeys(r, page.teamID)
	if err != nil {
		return web.Fail(err)
	}
	resources, err := u22Resources(r, models.GitlabAppMorphName, app.ID, page.teamID)
	if err != nil {
		return web.Fail(err)
	}
	endpoints, err := u22LoadEndpoints(r)
	if err != nil {
		return web.Fail(err)
	}

	view := u22GitlabSource{
		UUID:         app.UUID,
		Name:         app.Name,
		APIURL:       app.APIURL,
		HTMLURL:      app.HTMLURL,
		CustomUser:   app.CustomUser,
		CustomPort:   app.CustomPort,
		GroupName:    u22Text(app.GroupName),
		IsSystemWide: app.IsSystemWide,
		IsPublic:     app.IsPublic,
		IsConnected:  app.IsConnected(),
		OwnTeam:      app.TeamID == page.teamID,
	}
	if canUpdate {
		view.ClientID = u22Text(app.ClientID)
		view.ClientSecretSet = filled(app.ClientSecret)
		view.WebhookTokenSet = u22Text(app.WebhookTokenRaw) != ""
		view.PrivateKeyID = app.PrivateKeyID
	}

	dev := u22Dev(r)
	choice := u22Gitlab.choice(endpoints, dev, u22Text(app.RedirectURI))
	base := u22Gitlab.publicBase(endpoints, dev, choice.Selected, choice.UseCustom, choice.Custom)
	redirectURI := u22Gitlab.redirectURI(base)

	props := inertia.Props{
		"source":            view,
		"canUpdate":         canUpdate,
		"canDelete":         canDelete,
		"canMakeSystemWide": canSystemWide,
		"isCloud":           u22Cloud(),
		"privateKeys":       keys,
		"resources":         resources,
		"endpoints": map[string]any{
			"options":   endpoints.options(),
			"selected":  choice.Selected,
			"useCustom": choice.UseCustom,
			"custom":    choice.Custom,
			"canChoose": endpoints.canChoose(dev),
		},
		"redirectUri": redirectURI,
		"webhookUrl":  base + u22Gitlab.eventsPath,
		"oauthUrl":    "",
	}

	if canUpdate && view.ClientID != "" {
		saved := u22Text(app.RedirectURI)
		if saved == "" {
			saved = redirectURI
		}
		state, err := u22Gitlab.storeState(r, app.ID, page.teamID)
		if err != nil {
			return web.Fail(err)
		}
		props["oauthUrl"] = u22Gitlab.authorizeURL(app.HTMLURL, view.ClientID, saved, state)
	}

	return inertia.Render("Sources/Gitlab", props)
}

// u22UpdateGitlabRequest is the settings form. A secret left empty keeps the
// stored one, because the page never receives it.
type u22UpdateGitlabRequest struct {
	Name                     string  `json:"name"`
	APIURL                   string  `json:"apiUrl"`
	HTMLURL                  string  `json:"htmlUrl"`
	CustomUser               string  `json:"customUser"`
	CustomPort               int     `json:"customPort"`
	ClientID                 *string `json:"clientId"`
	ClientSecret             *string `json:"clientSecret"`
	WebhookToken             *string `json:"webhookToken"`
	GroupName                *string `json:"groupName"`
	IsSystemWide             bool    `json:"isSystemWide"`
	PrivateKeyID             *int64  `json:"privateKeyId"`
	WebhookEndpoint          string  `json:"webhookEndpoint"`
	UseCustomWebhookEndpoint bool    `json:"useCustomWebhookEndpoint"`
	CustomWebhookEndpoint    string  `json:"customWebhookEndpoint"`
}

// U22UpdateGitlab answers PATCH /source/gitlab/{gitlab_app_uuid}.
func U22UpdateGitlab(r *web.Request) *web.Response {
	page, failure := u22Load(r)
	if failure != nil {
		return failure
	}
	app, failure := u22FindGitlabForWrite(r, page)
	if failure != nil {
		return failure
	}
	form, err := r.Bind[u22UpdateGitlabRequest]()
	if err != nil {
		return web.Fail(err)
	}
	if form.IsSystemWide && !app.IsSystemWide {
		if failure := u22Authorize(r, policies.MakeGitAppSystemWide()); failure != nil {
			return failure
		}
	}

	endpoints, err := u22LoadEndpoints(r)
	if err != nil {
		return web.Fail(err)
	}
	dev := u22Dev(r)
	base := u22Gitlab.publicBase(endpoints, dev, form.WebhookEndpoint, form.UseCustomWebhookEndpoint, form.CustomWebhookEndpoint)
	htmlURL := strings.TrimRight(strings.TrimSpace(form.HTMLURL), "/")
	apiURL := strings.TrimSpace(form.APIURL)

	var invalid validation.Errors
	u22RequireText(&invalid, "name", "name", form.Name)
	u22ValidateGitURL(r, &invalid, "apiUrl", "API URL", apiURL)
	u22ValidateGitURL(r, &invalid, "htmlUrl", "HTML URL", htmlURL)
	u22RequireText(&invalid, "customUser", "custom user", form.CustomUser)
	u22ValidatePort(&invalid, form.CustomPort)
	u22ValidateEndpoint(&invalid, base, form.UseCustomWebhookEndpoint)
	if form.PrivateKeyID != nil {
		belongs, err := u22PrivateKeyBelongs(r, *form.PrivateKeyID, app.TeamID)
		if err != nil {
			return web.Fail(err)
		}
		if !belongs {
			invalid.Add("privateKeyId", "The selected private key id is invalid.")
		}
	}
	if len(invalid) > 0 {
		return web.InvalidErrors(invalid)
	}

	values := db.Values{
		"name":           form.Name,
		"api_url":        apiURL,
		"html_url":       htmlURL,
		"custom_user":    form.CustomUser,
		"custom_port":    int32(form.CustomPort),
		"client_id":      u22Nullable(strings.TrimSpace(u22Text(form.ClientID))),
		"group_name":     u22Nullable(strings.TrimSpace(u22Text(form.GroupName))),
		"is_system_wide": form.IsSystemWide,
		"private_key_id": form.PrivateKeyID,
		"redirect_uri":   u22Gitlab.redirectURI(base),
	}
	if secret := u22Text(form.ClientSecret); secret != "" {
		values["client_secret"] = u22Encrypted(secret)
	}
	if token := u22Text(form.WebhookToken); token != "" {
		values["webhook_token"] = token
	}
	if err := models.F14Update(r, app, values); err != nil {
		return web.Fail(fmt.Errorf("update GitLab app %d: %w", app.ID, err))
	}

	audit.LogRequest(r, "ui.gitlab_app.updated", map[string]any{
		"team_id":         app.TeamID,
		"gitlab_app_uuid": app.UUID,
		"gitlab_app_name": app.Name,
	}, "info")
	u22Toast(r, u22ToastSuccess, "GitLab App updated.")

	return web.Back()
}

// u22ValidateEndpoint adds the messages of the webhook endpoint rules.
func u22ValidateEndpoint(invalid *validation.Errors, base string, custom bool) {
	field := "webhookEndpoint"
	if custom {
		field = "customWebhookEndpoint"
	}
	switch {
	case base == "":
		invalid.Add(field, "Please enter a webhook endpoint.")
	case !isHTTPURL(base):
		invalid.Add(field, "The webhook endpoint must be a valid URL.")
	}
}

// U22RegenerateGitlabToken answers POST /source/gitlab/{gitlab_app_uuid}/webhook-secret.
// The old token cannot be shown again, so this makes a new one and shows it
// once.
func U22RegenerateGitlabToken(r *web.Request) *web.Response {
	page, failure := u22Load(r)
	if failure != nil {
		return failure
	}
	app, failure := u22FindGitlabForWrite(r, page)
	if failure != nil {
		return failure
	}

	token := str.Random(32)
	if err := models.F14Update(r, app, db.Values{"webhook_token": token}); err != nil {
		return web.Fail(fmt.Errorf("replace the webhook token of GitLab app %d: %w", app.ID, err))
	}
	audit.LogRequest(r, "ui.gitlab_app.updated", map[string]any{
		"team_id":         app.TeamID,
		"gitlab_app_uuid": app.UUID,
		"gitlab_app_name": app.Name,
		"changed_fields":  []string{"webhook_token"},
	}, "info")
	inertia.Flash(r, "newSecret", map[string]string{"label": "Webhook secret token", "value": token})
	u22Toast(r, u22ToastSuccess, "GitLab App updated.")

	return web.Back()
}

// U22TestGitlabConnection answers POST /source/gitlab/{gitlab_app_uuid}/test-connection.
func U22TestGitlabConnection(r *web.Request) *web.Response {
	page, failure := u22Load(r)
	if failure != nil {
		return failure
	}
	app, failure := u22FindGitlab(r, page)
	if failure != nil {
		return failure
	}

	if !app.IsConnected() {
		u22Toast(r, u22ToastError, "GitLab App is not connected. Please complete the OAuth flow first.")

		return web.Back()
	}

	client := u22NewClient()
	now := time.Now()
	tokens, err := git.RefreshGitlabToken(r, client, app, now)
	if err != nil {
		u22Toast(r, u22ToastError, u22PlainMessage(err.Error()))

		return web.Back()
	}
	if tokens != nil {
		values := db.Values{
			"access_token":  u22Encrypted(tokens.AccessToken),
			"refresh_token": u22Encrypted(tokens.RefreshToken),
			"expires_at":    int32(tokens.ExpiresAt),
		}
		if err := models.F14Update(r, app, values); err != nil {
			return web.Fail(fmt.Errorf("save the refreshed tokens of GitLab app %d: %w", app.ID, err))
		}
	}

	result, err := git.GitlabAPI(r, client, app, "/user", "get", nil, now)
	if err != nil {
		u22Toast(r, u22ToastError, "Connection failed: "+strings.TrimPrefix(u22PlainMessage(err.Error()), "GitLab API call failed: "))

		return web.Back()
	}

	username := "unknown"
	if user, ok := result.Data.(map[string]any); ok {
		if name, ok := user["username"].(string); ok && name != "" {
			username = name
		}
	}
	u22Toast(r, u22ToastSuccess, "Connection successful! Authenticated as: "+username)

	return web.Back()
}

// U22DestroyGitlab answers DELETE /source/gitlab/{gitlab_app_uuid}.
func U22DestroyGitlab(r *web.Request) *web.Response {
	page, failure := u22Load(r)
	if failure != nil {
		return failure
	}
	app, failure := u22FindGitlab(r, page)
	if failure != nil {
		return failure
	}
	if failure := u22Authorize(r, policies.DeleteGitlabApp(app)); failure != nil {
		return failure
	}

	used, err := u22UsedByApplications(r, models.GitlabAppMorphName, app.ID)
	if err != nil {
		return web.Fail(err)
	}
	if used > 0 {
		u22Toast(r, u22ToastError, "This source is being used by an application. Please delete all applications first.")

		return web.Back()
	}
	if err := u22Delete(r, app); err != nil {
		u22Toast(r, u22ToastError, u22PlainMessage(err.Error()))

		return web.Back()
	}
	audit.LogRequest(r, "ui.gitlab_app.deleted", map[string]any{
		"team_id":         app.TeamID,
		"gitlab_app_uuid": app.UUID,
		"gitlab_app_name": app.Name,
	}, "info")

	return web.Redirect("/sources")
}
