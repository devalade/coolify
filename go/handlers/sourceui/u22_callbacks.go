package sourceui

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/git"
	"app/internal/teamscope"
	"app/models"
	"app/policies"
)

// u22ExpectsJSON is $request->expectsJson().
func u22ExpectsJSON(r *web.Request) bool {
	accept := strings.ToLower(r.Header.Get("Accept"))

	return strings.Contains(accept, "/json") || strings.Contains(accept, "+json")
}

// u22RejectState answers a callback whose state is missing, spent, or for
// another action. A page request goes back to the source list.
func u22RejectState(r *web.Request) (*models.GithubApp, *web.Response) {
	if u22ExpectsJSON(r) {
		return nil, web.Abort(http.StatusNotFound)
	}

	return nil, web.Redirect("/sources")
}

// u22ConsumeGithubState spends the one-time state of a GitHub App setup step
// and returns the App it was made for. The state is bound to the team that
// started the setup; the user may have switched teams while on GitHub, so it
// checks membership of that team, not the session team.
func u22ConsumeGithubState(r *web.Request, user *models.User, state, action string) (*models.GithubApp, *web.Response) {
	if state == "" {
		return u22RejectState(r)
	}
	payload, found, err := cache.Pull[U22SetupState](r, U22GithubSetupStateKey(state))
	if err != nil {
		return nil, web.Fail(fmt.Errorf("read the GitHub App setup state: %w", err))
	}
	if !found || payload.Action != action {
		return u22RejectState(r)
	}

	role, err := user.RoleInTeam(r, payload.TeamID)
	if err != nil {
		return nil, web.Fail(err)
	}
	if role == "" {
		return nil, web.Abort(http.StatusForbidden)
	}

	app, err := model.Query[models.GithubApp]().
		WhereEq("id", payload.GithubAppID).
		WhereEq("team_id", payload.TeamID).
		First(r)
	if db.IsNotFound(err) {
		return nil, web.Abort(http.StatusNotFound)
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("load GitHub App %d: %w", payload.GithubAppID, err))
	}
	if failure := u22Authorize(r, policies.UpdateGithubApp(&app)); failure != nil {
		return nil, failure
	}

	if sessionTeam, ok := teamscope.U006SessionTeamID(r); !ok || sessionTeam != payload.TeamID {
		if _, err := teamscope.U006Switch(r, user, payload.TeamID); err != nil {
			return nil, web.Fail(err)
		}
	}

	return &app, nil
}

// U22GithubRedirect answers GET /webhooks/source/github/redirect, where GitHub
// sends the browser after the manifest flow with a code for the new App.
func U22GithubRedirect(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.RedirectRoute("login")
	}
	query := r.URL.Query()
	code := query.Get("code")
	if code == "" {
		return web.Abort(http.StatusUnprocessableEntity)
	}

	app, failure := u22ConsumeGithubState(r, user, query.Get("state"), "manifest")
	if failure != nil {
		return failure
	}
	if u22HasManifestCredentials(app) {
		return web.Abort(http.StatusForbidden)
	}

	response, err := git.U22ManifestConversion(r, u22NewClient(), app.APIURL, code)
	if err != nil {
		u22Toast(r, u22ToastError, "GitHub could not be reached to finish the registration: "+u22PlainMessage(err.Error()))

		return web.Redirect("/source/github/" + app.UUID)
	}
	if !response.Successful() {
		message := response.JSONString("message")
		if message == "" {
			message = "HTTP " + strconv.Itoa(response.StatusCode)
		}
		u22Toast(r, u22ToastError, "GitHub refused to finish the registration: "+message)

		return web.Redirect("/source/github/" + app.UUID)
	}

	data, _ := response.JSON().(map[string]any)
	id := u22JSONInt(data["id"])
	slug := u22JSONString(data["slug"])
	clientID := u22JSONString(data["client_id"])
	clientSecret := u22JSONString(data["client_secret"])
	pem := u22JSONString(data["pem"])
	webhookSecret := u22JSONString(data["webhook_secret"])
	if id == 0 || slug == "" || clientID == "" || clientSecret == "" || pem == "" || webhookSecret == "" {
		return web.Abort(http.StatusUnprocessableEntity)
	}

	key := models.PrivateKey{
		Name:         "github-app-" + slug,
		PrivateKey:   u22Encrypted(pem),
		IsGitRelated: true,
		TeamID:       app.TeamID,
	}
	if err := model.Create(r, &key); err != nil {
		u22Toast(r, u22ToastError, "The private key of the GitHub App could not be stored: "+u22PlainMessage(err.Error()))

		return web.Redirect("/source/github/" + app.UUID)
	}

	owner, _ := data["owner"].(map[string]any)
	organization, warning := u22SyncGithubOwner(u22Text(app.Organization), owner)
	values := dbValuesForManifest(slug, id, clientID, clientSecret, webhookSecret, key.ID)
	if owner != nil && u22JSONString(owner["login"]) != "" {
		values["organization"] = u22Nullable(organization)
	}
	if err := models.F14Update(r, app, values); err != nil {
		return web.Fail(fmt.Errorf("store the credentials of GitHub App %d: %w", app.ID, err))
	}

	audit.LogRequest(r, "ui.github_app.registered", map[string]any{
		"team_id":         app.TeamID,
		"github_app_uuid": app.UUID,
		"github_app_name": app.Name,
	}, "info")
	if warning != "" {
		u22Toast(r, u22ToastError, warning)
	}

	return web.Redirect("/source/github/" + app.UUID)
}

func dbValuesForManifest(slug string, id int64, clientID, clientSecret, webhookSecret string, keyID int64) db.Values {
	return db.Values{
		"name":           slug,
		"app_id":         int32(id),
		"client_id":      clientID,
		"client_secret":  u22Encrypted(clientSecret),
		"webhook_secret": u22Encrypted(webhookSecret),
		"private_key_id": keyID,
	}
}

// u22SyncGithubOwner stores the account GitHub registered the App on, which is
// not always the organization of the manifest address (for example when the
// user cannot manage the GitHub Apps of that organization). It returns the
// organization to store and a warning when the owner is not the one requested.
func u22SyncGithubOwner(requestedOrganization string, owner map[string]any) (string, string) {
	login := u22JSONString(owner["login"])
	if login == "" {
		return requestedOrganization, ""
	}

	requested := git.NormalizeGithubOrganization(requestedOrganization)
	isOrganization := u22JSONString(owner["type"]) == "Organization"
	organization := ""
	if isOrganization {
		organization = login
	}
	if requested == "" || (isOrganization && strings.EqualFold(requested, login)) {
		return organization, ""
	}

	account := "account " + login
	if u22JSONString(owner["type"]) == "User" {
		account = "personal account " + login
	}

	return organization, "GitHub registered this GitHub App on your " + account + ", not on the organization " + requested + ". " +
		"It can only be installed on " + login + ". Make sure that your GitHub user is an owner or a GitHub App manager of " + requested + ", " +
		"then delete this GitHub App on GitHub and in Coolify, and create it again."
}

func u22JSONString(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case float64:
		return strconv.FormatInt(int64(typed), 10)
	}

	return ""
}

func u22JSONInt(value any) int64 {
	switch typed := value.(type) {
	case float64:
		return int64(typed)
	case string:
		parsed, _ := strconv.ParseInt(typed, 10, 64)

		return parsed
	}

	return 0
}

// U22GithubInstall answers GET /webhooks/source/github/install, where GitHub
// sends the browser after the App is installed on an account or its
// installation changes.
func U22GithubInstall(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.RedirectRoute("login")
	}
	query := r.URL.Query()
	action := query.Get("setup_action")
	if action != "install" && action != "update" {
		return web.Abort(http.StatusUnprocessableEntity)
	}
	installationID := query.Get("installation_id")
	if installationID == "" || strings.Trim(installationID, "0123456789") != "" {
		return web.Abort(http.StatusUnprocessableEntity)
	}

	if action == "update" {
		return u22AfterInstallationUpdate(r, installationID)
	}

	app, failure := u22ConsumeGithubState(r, user, query.Get("state"), "install")
	if failure != nil {
		return failure
	}

	installation, reason := u22VerifiedInstallation(r, app, installationID)
	if reason != "" {
		message := "GitHub App installation could not be verified: " + reason
		if u22ExpectsJSON(r) {
			return web.Abort(http.StatusForbidden)
		}
		u22Toast(r, u22ToastError, message)

		return web.Redirect("/source/github/" + app.UUID)
	}

	source, failure := u22SourceForInstallation(r, user, app, installationID, installation)
	if failure != nil {
		return failure
	}

	id, err := strconv.ParseInt(installationID, 10, 32)
	if err != nil {
		return web.Abort(http.StatusUnprocessableEntity)
	}
	values := db.Values{
		"installation_id":      int32(id),
		"installation_account": u22Nullable(u22JSONString(u22Path(installation, "account", "login"))),
		"deployments":          u22Nullable(u22JSONString(u22Path(installation, "permissions", "deployments"))),
	}
	if err := models.F14Update(r, source, values); err != nil {
		return web.Fail(fmt.Errorf("store the installation of GitHub App %d: %w", source.ID, err))
	}

	audit.LogRequest(r, "ui.github_app.installed", map[string]any{
		"team_id":         source.TeamID,
		"github_app_uuid": source.UUID,
		"github_app_name": source.Name,
	}, "info")
	if source.ID != app.ID {
		u22Toast(r, u22ToastSuccess, "Added a new source for this installation. Each account that installs the GitHub App has its own source.")
	}

	return web.Redirect("/source/github/" + source.UUID)
}

func u22Path(value any, keys ...string) any {
	current := value
	for _, key := range keys {
		object, ok := current.(map[string]any)
		if !ok {
			return nil
		}
		current = object[key]
	}

	return current
}

// u22AfterInstallationUpdate sends the browser to the source whose
// installation changed, within the session team.
func u22AfterInstallationUpdate(r *web.Request, installationID string) *web.Response {
	teamID, ok := teamscope.U006SessionTeamID(r)
	if !ok {
		return web.RedirectRoute("team.select")
	}
	id, err := strconv.ParseInt(installationID, 10, 64)
	if err != nil {
		return web.Redirect("/sources")
	}
	app, err := model.Query[models.GithubApp]().
		Scope(models.GithubAppsOwnedByTeam(teamID)).
		WhereEq("installation_id", id).
		First(r)
	if db.IsNotFound(err) {
		return web.Redirect("/sources")
	}
	if err != nil {
		return web.Fail(fmt.Errorf("find the source of installation %s: %w", installationID, err))
	}

	return web.Redirect("/source/github/" + app.UUID)
}

// u22VerifiedInstallation confirms with GitHub that the installation id, which
// arrives as an untrusted query parameter, belongs to this App before it is
// stored. It returns the installation, or the reason it could not be verified.
func u22VerifiedInstallation(r *web.Request, app *models.GithubApp, installationID string) (map[string]any, string) {
	key := u22GithubKey(r, app)
	if app.AppID == nil || key == nil || key.PrivateKey == nil || key.PrivateKey.Value == "" {
		return nil, "The GitHub App ID or private key is missing."
	}

	response, err := git.H01AppGet(r, u22NewClient(), app, key, "/app/installations/"+installationID, 10*time.Second)
	if err != nil {
		return nil, u22PlainMessage(err.Error())
	}
	if !response.Successful() {
		if clockErr := git.GithubAssertClockInSync(response, time.Now()); clockErr != nil {
			return nil, u22PlainMessage(clockErr.Error())
		}
		message, known := response.JSONStringMember("message")
		if !known || message == "" {
			message = "no error message found"
		}

		return nil, "GitHub API returned HTTP " + strconv.Itoa(response.StatusCode) + ": " + message
	}

	installation, _ := response.JSON().(map[string]any)
	if installation == nil || u22JSONString(installation["app_id"]) != strconv.FormatInt(int64(*app.AppID), 10) {
		return nil, "The installation belongs to a different GitHub App."
	}

	return installation, ""
}

// u22SourceForInstallation picks the source an installation belongs to. One
// GitHub App can be installed on several accounts. Each installation is its own
// source, so an installation on another account must not replace the
// installation that applications already use.
func u22SourceForInstallation(r *web.Request, user *models.User, app *models.GithubApp, installationID string, installation map[string]any) (*models.GithubApp, *web.Response) {
	if u22InstallationReplaces(r, app, installationID, installation) {
		return app, nil
	}

	id, err := strconv.ParseInt(installationID, 10, 32)
	if err != nil {
		return nil, web.Abort(http.StatusUnprocessableEntity)
	}
	existing, err := model.Query[models.GithubApp]().
		WhereEq("team_id", app.TeamID).
		WhereEq("api_url", app.APIURL).
		WhereEq("app_id", app.AppID).
		WhereEq("installation_id", id).
		First(r)
	if err == nil {
		return &existing, nil
	}
	if !db.IsNotFound(err) {
		return nil, web.Fail(fmt.Errorf("look for the source of installation %s: %w", installationID, err))
	}

	// Runner groups and approved permissions belong to one installation.
	replica := *app
	replica.ID = 0
	replica.UUID = ""
	replica.InstallationID = nil
	replica.InstallationAccount = nil
	replica.Deployments = nil
	replica.RunnerGroupID = nil
	replica.CreatedAt = nil
	replica.UpdatedAt = nil
	replica.IsSystemWide = false
	if app.IsSystemWide {
		allowed, err := u22Can(r, policies.MakeGitAppSystemWide())
		if err != nil {
			return nil, web.Fail(err)
		}
		replica.IsSystemWide = allowed
	}
	if err := model.Create(r, &replica); err != nil {
		return nil, web.Fail(fmt.Errorf("add a source for installation %s: %w", installationID, err))
	}

	return &replica, nil
}

// u22InstallationReplaces reports whether the new installation takes the place
// of the one the source has: it has none, it is the same, GitHub no longer
// knows the old one, or the old one belongs to the same account.
func u22InstallationReplaces(r *web.Request, app *models.GithubApp, installationID string, installation map[string]any) bool {
	if app.InstallationID == nil || strconv.FormatInt(int64(*app.InstallationID), 10) == installationID {
		return true
	}

	key := u22GithubKey(r, app)
	response, err := git.H01AppGet(r, u22NewClient(), app, key, "/app/installations/"+strconv.FormatInt(int64(*app.InstallationID), 10), 10*time.Second)
	if err != nil {
		return false
	}
	if response.StatusCode == http.StatusNotFound {
		return true
	}
	if !response.Successful() {
		return false
	}
	current, _ := response.JSON().(map[string]any)

	return u22JSONString(u22Path(current, "account", "id")) != "" &&
		u22JSONString(u22Path(current, "account", "id")) == u22JSONString(u22Path(installation, "account", "id"))
}

// u22OAuthState checks the code and spends the one-time state of an OAuth
// callback. The state is bound to the team of the session, so a forged callback
// cannot overwrite the tokens of a source.
func u22OAuthState(r *web.Request, provider u22OAuthProvider) (U22OAuthState, string, *web.Response) {
	query := r.URL.Query()
	code, state := query.Get("code"), query.Get("state")
	if code == "" || state == "" {
		u22Toast(r, u22ToastError, "Invalid "+provider.label+" OAuth callback. Missing code or state.")

		return U22OAuthState{}, "", web.Redirect("/sources")
	}

	payload, found, err := cache.Pull[U22OAuthState](r, provider.stateKey(state))
	if err != nil {
		return U22OAuthState{}, "", web.Fail(fmt.Errorf("read the %s OAuth state: %w", provider.key, err))
	}
	teamID, hasTeam := teamscope.U006SessionTeamID(r)
	if !found || !hasTeam || payload.TeamID != teamID {
		u22Toast(r, u22ToastError, "Invalid or expired "+provider.label+" OAuth state. Please start the authorization again.")

		return U22OAuthState{}, "", web.Redirect("/sources")
	}

	return payload, code, nil
}

// u22OAuthTokens is the answer of a token exchange.
type u22OAuthTokens struct {
	AccessToken  string
	RefreshToken string
	ExpiresAt    int32
}

// u22ExchangeCode trades the authorization code for tokens. It returns the
// provider's reason when the exchange fails.
func u22ExchangeCode(r *web.Request, requestURL string, form url.Values, defaultTTL int64) (*u22OAuthTokens, string, error) {
	response, err := git.U22PostForm(r, u22NewClient(), requestURL, form)
	if err != nil {
		return nil, "", err
	}
	if !response.Successful() {
		reason := response.JSONString("error_description")
		if reason == "" {
			reason = "Token exchange failed"
		}

		return nil, reason, nil
	}

	data, _ := response.JSON().(map[string]any)
	access, refresh := u22JSONString(data["access_token"]), u22JSONString(data["refresh_token"])
	if access == "" || refresh == "" {
		return nil, "", fmt.Errorf("the provider answered without an access token or a refresh token")
	}
	ttl := defaultTTL
	if seconds, ok := data["expires_in"].(float64); ok && seconds > 0 {
		ttl = int64(seconds)
	}

	return &u22OAuthTokens{AccessToken: access, RefreshToken: refresh, ExpiresAt: u22ExpiresAt(time.Now(), ttl)}, "", nil
}

func (t *u22OAuthTokens) values() db.Values {
	return db.Values{
		"access_token":  u22Encrypted(t.AccessToken),
		"refresh_token": u22Encrypted(t.RefreshToken),
		"expires_at":    t.ExpiresAt,
	}
}

// U22GitlabRedirect answers GET /webhooks/source/gitlab/redirect, where GitLab
// sends the browser back after the user approves the OAuth application.
func U22GitlabRedirect(r *web.Request) *web.Response {
	if models.CurrentUser(r.Context()) == nil {
		return web.RedirectRoute("login")
	}
	state, code, failure := u22OAuthState(r, u22Gitlab)
	if failure != nil {
		return failure
	}

	app, err := model.Find[models.GitlabApp](r, state.GitlabAppID)
	if err != nil {
		u22Toast(r, u22ToastError, "The GitLab App of this authorization does not exist any more.")

		return web.Redirect("/sources")
	}
	if allowed, err := u22Can(r, policies.UpdateGitlabApp(&app)); err != nil || !allowed {
		u22Toast(r, u22ToastError, "You are not authorized to connect this GitLab App.")

		return web.Redirect("/sources")
	}

	base := strings.TrimRight(app.HTMLURL, "/")
	tokens, reason, err := u22ExchangeCode(r, base+"/oauth/token", url.Values{
		"client_id":     {u22Text(app.ClientID)},
		"client_secret": {u22Plain(app.ClientSecret)},
		"code":          {code},
		"grant_type":    {"authorization_code"},
		"redirect_uri":  {u22Text(app.RedirectURI)},
	}, 7200)
	if err != nil {
		u22Toast(r, u22ToastError, u22PlainMessage(err.Error()))

		return web.Redirect("/sources")
	}
	if tokens == nil {
		u22Toast(r, u22ToastError, "GitLab OAuth failed: "+reason)

		return web.Redirect("/source/gitlab/" + app.UUID)
	}

	if err := models.F14Update(r, &app, tokens.values()); err != nil {
		return web.Fail(fmt.Errorf("store the tokens of GitLab app %d: %w", app.ID, err))
	}
	audit.LogRequest(r, "ui.gitlab_app.connected", map[string]any{
		"team_id":         app.TeamID,
		"gitlab_app_uuid": app.UUID,
		"gitlab_app_name": app.Name,
	}, "info")

	return web.Redirect("/source/gitlab/" + app.UUID)
}

// U22GiteaRedirect answers GET /webhooks/source/gitea/redirect, where Gitea or
// Forgejo sends the browser back after the user approves the OAuth application.
func U22GiteaRedirect(r *web.Request) *web.Response {
	if models.CurrentUser(r.Context()) == nil {
		return web.RedirectRoute("login")
	}
	state, code, failure := u22OAuthState(r, u22Gitea)
	if failure != nil {
		return failure
	}

	app, err := model.Find[models.GiteaApp](r, state.GiteaAppID)
	if err != nil {
		u22Toast(r, u22ToastError, "The Gitea / Forgejo App of this authorization does not exist any more.")

		return web.Redirect("/sources")
	}
	if allowed, err := u22Can(r, policies.UpdateGiteaApp(&app)); err != nil || !allowed {
		u22Toast(r, u22ToastError, "You are not authorized to connect this Gitea / Forgejo App.")

		return web.Redirect("/sources")
	}

	base := strings.TrimRight(app.HTMLURL, "/")
	tokens, reason, err := u22ExchangeCode(r, base+"/login/oauth/access_token", url.Values{
		"client_id":     {u22Text(app.ClientID)},
		"client_secret": {u22Plain(app.ClientSecret)},
		"code":          {code},
		"grant_type":    {"authorization_code"},
		"redirect_uri":  {u22Text(app.RedirectURI)},
	}, 3600)
	if err != nil {
		u22Toast(r, u22ToastError, u22PlainMessage(err.Error()))

		return web.Redirect("/sources")
	}
	if tokens == nil {
		u22Toast(r, u22ToastError, "Gitea OAuth failed: "+reason)

		return web.Redirect("/source/gitea/" + app.UUID)
	}

	if err := models.F14Update(r, &app, tokens.values()); err != nil {
		return web.Fail(fmt.Errorf("store the tokens of Gitea app %d: %w", app.ID, err))
	}
	audit.LogRequest(r, "ui.gitea_app.connected", map[string]any{
		"team_id":        app.TeamID,
		"gitea_app_uuid": app.UUID,
		"gitea_app_name": app.Name,
	}, "info")

	return web.Redirect("/source/gitea/" + app.UUID)
}

// u22Plain reads an encrypted column.
func u22Plain(value *crypt.Encrypted[string]) string {
	if value == nil {
		return ""
	}

	return value.Value
}
