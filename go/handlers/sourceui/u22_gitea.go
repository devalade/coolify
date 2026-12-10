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

// u22GiteaSource is the Gitea / Forgejo app the page shows. The secrets never leave
// the server; the page sees whether they are set.
type u22GiteaSource struct {
	UUID             string `json:"uuid"`
	Name             string `json:"name"`
	APIURL           string `json:"apiUrl"`
	HTMLURL          string `json:"htmlUrl"`
	CustomUser       string `json:"customUser"`
	CustomPort       int32  `json:"customPort"`
	ClientID         string `json:"clientId"`
	ClientSecretSet  bool   `json:"clientSecretSet"`
	WebhookSecretSet bool   `json:"webhookSecretSet"`
	Organization     string `json:"organization"`
	IsSystemWide     bool   `json:"isSystemWide"`
	IsPublic         bool   `json:"isPublic"`
	IsConnected      bool   `json:"isConnected"`
	OwnTeam          bool   `json:"ownTeam"`
	PrivateKeyID     *int64 `json:"privateKeyId"`
}

// u22FindGitea loads the Gitea / Forgejo app of the path within the session team: its
// own and the instance-wide ones.
func u22FindGitea(r *web.Request, page *u22Page) (*models.GiteaApp, *web.Response) {
	app, err := model.Query[models.GiteaApp]().
		Scope(models.GiteaAppsOwnedByTeam(page.teamID)).
		WhereEq("uuid", r.PathValue("gitea_app_uuid")).
		First(r)
	if db.IsNotFound(err) {
		return nil, u22NotFound()
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("load Gitea / Forgejo app %s: %w", r.PathValue("gitea_app_uuid"), err))
	}
	if failure := u22Authorize(r, policies.ViewGiteaApp(&app)); failure != nil {
		return nil, failure
	}

	return &app, nil
}

func u22FindGiteaForWrite(r *web.Request, page *u22Page) (*models.GiteaApp, *web.Response) {
	app, failure := u22FindGitea(r, page)
	if failure != nil {
		return nil, failure
	}
	if failure := u22Authorize(r, policies.UpdateGiteaApp(app)); failure != nil {
		return nil, failure
	}

	return app, nil
}

// U22ShowGitea answers GET /source/gitea/{gitea_app_uuid}.
func U22ShowGitea(r *web.Request) *web.Response {
	page, failure := u22Load(r)
	if failure != nil {
		return failure
	}
	app, failure := u22FindGitea(r, page)
	if failure != nil {
		return failure
	}

	canUpdate, err := u22Can(r, policies.UpdateGiteaApp(app))
	if err != nil {
		return web.Fail(err)
	}
	canDelete, err := u22Can(r, policies.DeleteGiteaApp(app))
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
	resources, err := u22Resources(r, models.GiteaAppMorphName, app.ID, page.teamID)
	if err != nil {
		return web.Fail(err)
	}
	endpoints, err := u22LoadEndpoints(r)
	if err != nil {
		return web.Fail(err)
	}

	view := u22GiteaSource{
		UUID:         app.UUID,
		Name:         app.Name,
		APIURL:       app.APIURL,
		HTMLURL:      app.HTMLURL,
		CustomUser:   app.CustomUser,
		CustomPort:   app.CustomPort,
		Organization: u22Text(app.Organization),
		IsSystemWide: app.IsSystemWide,
		IsPublic:     app.IsPublic,
		IsConnected:  app.IsConnected(),
		OwnTeam:      app.TeamID == page.teamID,
	}
	if canUpdate {
		view.ClientID = u22Text(app.ClientID)
		view.ClientSecretSet = filled(app.ClientSecret)
		view.WebhookSecretSet = filled(app.WebhookSecret)
		view.PrivateKeyID = app.PrivateKeyID
	}

	dev := u22Dev(r)
	choice := u22Gitea.choice(endpoints, dev, u22Text(app.RedirectURI))
	base := u22Gitea.publicBase(endpoints, dev, choice.Selected, choice.UseCustom, choice.Custom)
	redirectURI := u22Gitea.redirectURI(base)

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
		"webhookUrl":  base + u22Gitea.eventsPath,
		"oauthUrl":    "",
	}

	if canUpdate && view.ClientID != "" {
		saved := u22Text(app.RedirectURI)
		if saved == "" {
			saved = redirectURI
		}
		state, err := u22Gitea.storeState(r, app.ID, page.teamID)
		if err != nil {
			return web.Fail(err)
		}
		props["oauthUrl"] = u22Gitea.authorizeURL(app.HTMLURL, view.ClientID, saved, state)
	}

	return inertia.Render("Sources/Gitea", props)
}

// u22UpdateGiteaRequest is the settings form. A secret left empty keeps the
// stored one, because the page never receives it.
type u22UpdateGiteaRequest struct {
	Name                     string  `json:"name"`
	APIURL                   string  `json:"apiUrl"`
	HTMLURL                  string  `json:"htmlUrl"`
	CustomUser               string  `json:"customUser"`
	CustomPort               int     `json:"customPort"`
	ClientID                 *string `json:"clientId"`
	ClientSecret             *string `json:"clientSecret"`
	WebhookSecret            *string `json:"webhookSecret"`
	Organization             *string `json:"organization"`
	IsSystemWide             bool    `json:"isSystemWide"`
	PrivateKeyID             *int64  `json:"privateKeyId"`
	WebhookEndpoint          string  `json:"webhookEndpoint"`
	UseCustomWebhookEndpoint bool    `json:"useCustomWebhookEndpoint"`
	CustomWebhookEndpoint    string  `json:"customWebhookEndpoint"`
}

// U22UpdateGitea answers PATCH /source/gitea/{gitea_app_uuid}.
func U22UpdateGitea(r *web.Request) *web.Response {
	page, failure := u22Load(r)
	if failure != nil {
		return failure
	}
	app, failure := u22FindGiteaForWrite(r, page)
	if failure != nil {
		return failure
	}
	form, err := r.Bind[u22UpdateGiteaRequest]()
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
	base := u22Gitea.publicBase(endpoints, dev, form.WebhookEndpoint, form.UseCustomWebhookEndpoint, form.CustomWebhookEndpoint)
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
		"organization":   u22Nullable(strings.TrimSpace(u22Text(form.Organization))),
		"is_system_wide": form.IsSystemWide,
		"private_key_id": form.PrivateKeyID,
		"redirect_uri":   u22Gitea.redirectURI(base),
	}
	if secret := u22Text(form.ClientSecret); secret != "" {
		values["client_secret"] = u22Encrypted(secret)
	}
	if secret := u22Text(form.WebhookSecret); secret != "" {
		values["webhook_secret"] = u22Encrypted(secret)
	}
	if err := models.F14Update(r, app, values); err != nil {
		return web.Fail(fmt.Errorf("update Gitea / Forgejo app %d: %w", app.ID, err))
	}

	audit.LogRequest(r, "ui.gitea_app.updated", map[string]any{
		"team_id":        app.TeamID,
		"gitea_app_uuid": app.UUID,
		"gitea_app_name": app.Name,
	}, "info")
	u22Toast(r, u22ToastSuccess, "Gitea / Forgejo App updated.")

	return web.Back()
}

// U22RegenerateGiteaSecret answers POST /source/gitea/{gitea_app_uuid}/webhook-secret.
// The old secret cannot be shown again, so this makes a new one and shows it
// once.
func U22RegenerateGiteaSecret(r *web.Request) *web.Response {
	page, failure := u22Load(r)
	if failure != nil {
		return failure
	}
	app, failure := u22FindGiteaForWrite(r, page)
	if failure != nil {
		return failure
	}

	secret := str.Random(32)
	if err := models.F14Update(r, app, db.Values{"webhook_secret": u22Encrypted(secret)}); err != nil {
		return web.Fail(fmt.Errorf("replace the webhook secret of Gitea app %d: %w", app.ID, err))
	}
	audit.LogRequest(r, "ui.gitea_app.updated", map[string]any{
		"team_id":        app.TeamID,
		"gitea_app_uuid": app.UUID,
		"gitea_app_name": app.Name,
		"changed_fields": []string{"webhook_secret"},
	}, "info")
	inertia.Flash(r, "newSecret", map[string]string{"label": "Webhook secret", "value": secret})
	u22Toast(r, u22ToastSuccess, "Gitea / Forgejo App updated.")

	return web.Back()
}

// U22TestGiteaConnection answers POST /source/gitea/{gitea_app_uuid}/test-connection.
func U22TestGiteaConnection(r *web.Request) *web.Response {
	page, failure := u22Load(r)
	if failure != nil {
		return failure
	}
	app, failure := u22FindGitea(r, page)
	if failure != nil {
		return failure
	}

	if !app.IsConnected() {
		u22Toast(r, u22ToastError, "Gitea / Forgejo App is not connected. Please complete the OAuth flow first.")

		return web.Back()
	}

	client := u22NewClient()
	now := time.Now()
	tokens, err := git.RefreshGiteaToken(r, client, app, now)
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
			return web.Fail(fmt.Errorf("save the refreshed tokens of Gitea / Forgejo app %d: %w", app.ID, err))
		}
	}

	result, err := git.GiteaAPI(r, client, app, "/user", "get", nil, now)
	if err != nil {
		u22Toast(r, u22ToastError, "Connection failed: "+strings.TrimPrefix(u22PlainMessage(err.Error()), "Gitea API call failed: "))

		return web.Back()
	}

	login := "unknown"
	if user, ok := result.Data.(map[string]any); ok {
		if name, ok := user["login"].(string); ok && name != "" {
			login = name
		}
	}
	u22Toast(r, u22ToastSuccess, "Connection successful! Authenticated as: "+login)

	return web.Back()
}

// U22DestroyGitea answers DELETE /source/gitea/{gitea_app_uuid}.
func U22DestroyGitea(r *web.Request) *web.Response {
	page, failure := u22Load(r)
	if failure != nil {
		return failure
	}
	app, failure := u22FindGitea(r, page)
	if failure != nil {
		return failure
	}
	if failure := u22Authorize(r, policies.DeleteGiteaApp(app)); failure != nil {
		return failure
	}

	used, err := u22UsedByApplications(r, models.GiteaAppMorphName, app.ID)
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
	audit.LogRequest(r, "ui.gitea_app.deleted", map[string]any{
		"team_id":        app.TeamID,
		"gitea_app_uuid": app.UUID,
		"gitea_app_name": app.Name,
	}, "info")

	return web.Redirect("/sources")
}
