package sourceui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/git"
	"app/jobs"
	"app/models"
	"app/policies"
)

const (
	// u22ManualAppID is the placeholder App ID and installation ID that the
	// manual setup stores, so the details can be filled in by hand.
	u22ManualAppID = 1234567890

	u22UnsupportedKeyMessage = "The selected private key format is not supported for GitHub Apps. Please use an RSA private key in PEM format (BEGIN RSA PRIVATE KEY). OpenSSH format keys (BEGIN OPENSSH PRIVATE KEY) are not supported."
)

// U22SetupState is what the cache keeps for one GitHub App setup state, in
// the shape of the PHP array.
type U22SetupState struct {
	Action      string `json:"action"`
	GithubAppID int64  `json:"github_app_id"`
	TeamID      int64  `json:"team_id"`
}

// U22GithubSetupStateKey is the cache key of a setup state.
func U22GithubSetupStateKey(state string) string {
	return "github-app-setup-state:" + u22Sha256(state)
}

// u22GithubSource is the GitHub App the page shows, as the editor sees it.
type u22GithubSource struct {
	UUID                string   `json:"uuid"`
	Name                string   `json:"name"`
	DisplayName         string   `json:"displayName"`
	Organization        string   `json:"organization"`
	APIURL              string   `json:"apiUrl"`
	HTMLURL             string   `json:"htmlUrl"`
	CustomUser          string   `json:"customUser"`
	CustomPort          int32    `json:"customPort"`
	AppID               *int32   `json:"appId"`
	InstallationID      *int32   `json:"installationId"`
	InstallationAccount string   `json:"installationAccount"`
	ClientID            string   `json:"clientId"`
	ClientSecretSet     bool     `json:"clientSecretSet"`
	WebhookSecretSet    bool     `json:"webhookSecretSet"`
	IsSystemWide        bool     `json:"isSystemWide"`
	IsPublic            bool     `json:"isPublic"`
	IsConnected         bool     `json:"isConnected"`
	OwnTeam             bool     `json:"ownTeam"`
	PrivateKeyID        *int64   `json:"privateKeyId"`
	Contents            string   `json:"contents"`
	Metadata            string   `json:"metadata"`
	PullRequests        string   `json:"pullRequests"`
	Deployments         string   `json:"deployments"`
	SelfHostedRunners   string   `json:"organizationSelfHostedRunners"`
	Actions             string   `json:"actions"`
	WebhookEvents       []string `json:"webhookEvents"`
}

// u22FindGithub loads the GitHub App of the path within the session team: its
// own and the instance-wide ones, as GithubApp::ownedByCurrentTeam() does.
func u22FindGithub(r *web.Request, page *u22Page) (*models.GithubApp, *web.Response) {
	app, err := model.Query[models.GithubApp]().
		Scope(models.GithubAppsOwnedByTeam(page.teamID)).
		WhereEq("uuid", r.PathValue("github_app_uuid")).
		First(r)
	if db.IsNotFound(err) {
		return nil, u22NotFound()
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("load GitHub App %s: %w", r.PathValue("github_app_uuid"), err))
	}
	if failure := u22Authorize(r, policies.ViewGithubApp(&app)); failure != nil {
		return nil, failure
	}

	return &app, nil
}

// u22FindGithubForWrite loads the App and requires the update policy.
func u22FindGithubForWrite(r *web.Request, page *u22Page) (*models.GithubApp, *web.Response) {
	app, failure := u22FindGithub(r, page)
	if failure != nil {
		return nil, failure
	}
	if failure := u22Authorize(r, policies.UpdateGithubApp(app)); failure != nil {
		return nil, failure
	}

	return app, nil
}

// U22ShowGithub answers GET /source/github/{github_app_uuid}.
func U22ShowGithub(r *web.Request) *web.Response { return u22ShowGithub(r, "general") }

// U22ShowGithubPermissions answers GET /source/github/{github_app_uuid}/permissions.
func U22ShowGithubPermissions(r *web.Request) *web.Response { return u22ShowGithub(r, "permissions") }

// U22ShowGithubResources answers GET /source/github/{github_app_uuid}/resources.
func U22ShowGithubResources(r *web.Request) *web.Response { return u22ShowGithub(r, "resources") }

// U22ShowGithubDanger answers GET /source/github/{github_app_uuid}/danger.
func U22ShowGithubDanger(r *web.Request) *web.Response { return u22ShowGithub(r, "danger") }

func u22ShowGithub(r *web.Request, tab string) *web.Response {
	page, failure := u22Load(r)
	if failure != nil {
		return failure
	}
	app, failure := u22FindGithub(r, page)
	if failure != nil {
		return failure
	}

	canUpdate, err := u22Can(r, policies.UpdateGithubApp(app))
	if err != nil {
		return web.Fail(err)
	}
	canDelete, err := u22Can(r, policies.DeleteGithubApp(app))
	if err != nil {
		return web.Fail(err)
	}
	canCreate, err := u22Can(r, policies.CreateGitApp(page.teamID))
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
	resources, err := u22Resources(r, models.GithubAppMorphName, app.ID, page.teamID)
	if err != nil {
		return web.Fail(err)
	}

	source := u22GithubView(app, page.teamID, canUpdate)
	props := inertia.Props{
		"source":            source,
		"activeTab":         tab,
		"canUpdate":         canUpdate,
		"canDelete":         canDelete,
		"canCreate":         canCreate,
		"canMakeSystemWide": canSystemWide,
		"isCloud":           u22Cloud(),
		"privateKeys":       keys,
		"resources":         resources,
		"missingDeployment": app.MissingDeploymentRequirements(),
		"missingRunner":     app.MissingRunnerRequirements(),
		"permissionsUrl":    git.GithubPermissionsPath(app),
		"settingsUrl":       u22GithubSettingsURL(app),
		"installUrl":        "",
	}

	if app.AppID != nil && canUpdate {
		state := u22NewState()
		if err := cache.Put(r, U22GithubSetupStateKey(state), U22SetupState{Action: "install", GithubAppID: app.ID, TeamID: app.TeamID}, u22SetupStateTTL); err != nil {
			return web.Fail(fmt.Errorf("store the install state of GitHub App %d: %w", app.ID, err))
		}
		installURL, err := git.GithubInstallationPath(app, state)
		if err != nil {
			return web.Fail(err)
		}
		props["installUrl"] = installURL
	}

	if app.AppID == nil {
		endpoints, err := u22LoadEndpoints(r)
		if err != nil {
			return web.Fail(err)
		}
		dev := u22Dev(r)
		query := r.URL.Query()
		props["registration"] = map[string]any{
			"endpointOptions":    endpoints.options(),
			"webhookEndpoint":    endpoints.selected(dev),
			"canChooseEndpoint":  endpoints.canChoose(dev),
			"hasPublicEndpoint":  endpoints.hasPublic(),
			"previews":           u22QueryBool(query.Get("previews"), true),
			"deploymentStatus":   true,
			"runners":            source.Organization != "" && u22QueryBool(query.Get("runners"), false),
			"mandatoryPermsHelp": "Contents: read · Metadata: read · Email: read",
		}
	}

	return inertia.Render("Sources/Github", props)
}

// u22QueryBool reads request()->boolean() for a query value.
func u22QueryBool(value string, fallback bool) bool {
	if value == "" {
		return fallback
	}
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "on", "yes":
		return true
	}

	return false
}

// u22GithubView builds the page's view of an App. The secrets never leave the
// server, and a viewer who may not change the App sees no credentials.
func u22GithubView(app *models.GithubApp, teamID int64, reveal bool) u22GithubSource {
	view := u22GithubSource{
		UUID:                app.UUID,
		Name:                app.Name,
		DisplayName:         git.U22Kebab(app.Name),
		Organization:        u22Text(app.Organization),
		APIURL:              app.APIURL,
		HTMLURL:             app.HTMLURL,
		CustomUser:          app.CustomUser,
		CustomPort:          app.CustomPort,
		InstallationAccount: u22Text(app.InstallationAccount),
		IsSystemWide:        app.IsSystemWide,
		IsPublic:            app.IsPublic,
		IsConnected:         app.IsConnected(),
		OwnTeam:             app.TeamID == teamID,
		Contents:            u22Text(app.Contents),
		Metadata:            u22Text(app.Metadata),
		PullRequests:        u22Text(app.PullRequests),
		Deployments:         u22Text(app.Deployments),
		SelfHostedRunners:   u22Text(app.OrganizationSelfHostedRunners),
		Actions:             u22Text(app.Actions),
		WebhookEvents:       []string{},
	}
	if app.WebhookEvents != nil {
		view.WebhookEvents = append(view.WebhookEvents, app.WebhookEvents.V...)
	}
	if reveal {
		view.AppID = app.AppID
		view.InstallationID = app.InstallationID
		view.ClientID = u22Text(app.ClientID)
		view.ClientSecretSet = filled(app.ClientSecret)
		view.WebhookSecretSet = filled(app.WebhookSecret)
		view.PrivateKeyID = app.PrivateKeyID
	} else if app.AppID != nil {
		// The page needs to know the App is registered, not which App it is.
		registered := *app.AppID
		view.AppID = &registered
	}

	return view
}

// u22GithubSettingsURL is settingsUrl(): the settings page of the App at GitHub.
func u22GithubSettingsURL(app *models.GithubApp) string {
	name := git.EncodeGithubPathSegment(app.Name)
	organization := git.NormalizeGithubOrganization(u22Text(app.Organization))
	base := strings.TrimRight(app.HTMLURL, "/")
	if organization != "" {
		return base + "/organizations/" + git.EncodeGithubPathSegment(organization) + "/settings/apps/" + name
	}

	return base + "/settings/apps/" + name
}

// u22UpdateGithubRequest is the General form. A secret left empty keeps the
// stored one, because the page never receives it.
type u22UpdateGithubRequest struct {
	Name           string  `json:"name"`
	Organization   *string `json:"organization"`
	APIURL         string  `json:"apiUrl"`
	HTMLURL        string  `json:"htmlUrl"`
	CustomUser     string  `json:"customUser"`
	CustomPort     int     `json:"customPort"`
	AppID          *int32  `json:"appId"`
	InstallationID *int32  `json:"installationId"`
	ClientID       *string `json:"clientId"`
	ClientSecret   *string `json:"clientSecret"`
	WebhookSecret  *string `json:"webhookSecret"`
	IsSystemWide   bool    `json:"isSystemWide"`
	PrivateKeyID   *int64  `json:"privateKeyId"`
}

// U22UpdateGithub answers PATCH /source/github/{github_app_uuid}.
func U22UpdateGithub(r *web.Request) *web.Response {
	page, failure := u22Load(r)
	if failure != nil {
		return failure
	}
	app, failure := u22FindGithubForWrite(r, page)
	if failure != nil {
		return failure
	}
	form, err := r.Bind[u22UpdateGithubRequest]()
	if err != nil {
		return web.Fail(err)
	}
	if form.IsSystemWide && !app.IsSystemWide {
		if failure := u22Authorize(r, policies.MakeGitAppSystemWide()); failure != nil {
			return failure
		}
	}

	organization := git.NormalizeGithubOrganization(u22Text(form.Organization))
	htmlURL := strings.TrimSpace(form.HTMLURL)
	apiURL := strings.TrimSpace(form.APIURL)
	if apiURL == "" && htmlURL != "" {
		if derived, err := git.GithubAPIURLFromHTMLURL(htmlURL); err == nil {
			apiURL = derived
		}
	}

	var invalid validation.Errors
	u22RequireText(&invalid, "name", "name", form.Name)
	if organization != "" && !u22OrganizationPattern.MatchString(organization) {
		invalid.Add("organization", "The organization field format is invalid.")
	}
	u22ValidateGitURL(r, &invalid, "apiUrl", "API URL", apiURL)
	u22ValidateGitURL(r, &invalid, "htmlUrl", "HTML URL", htmlURL)
	u22RequireText(&invalid, "customUser", "custom user", form.CustomUser)
	u22ValidatePort(&invalid, form.CustomPort)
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
		"name":            form.Name,
		"organization":    u22Nullable(organization),
		"api_url":         apiURL,
		"html_url":        htmlURL,
		"custom_user":     form.CustomUser,
		"custom_port":     int32(form.CustomPort),
		"app_id":          form.AppID,
		"installation_id": form.InstallationID,
		"client_id":       u22Nullable(strings.TrimSpace(u22Text(form.ClientID))),
		"is_system_wide":  form.IsSystemWide,
		"private_key_id":  form.PrivateKeyID,
	}
	if secret := u22Text(form.ClientSecret); secret != "" {
		values["client_secret"] = u22Encrypted(secret)
	}
	if secret := u22Text(form.WebhookSecret); secret != "" {
		values["webhook_secret"] = u22Encrypted(secret)
	}
	if err := models.F14Update(r, app, values); err != nil {
		return web.Fail(fmt.Errorf("update GitHub App %d: %w", app.ID, err))
	}

	audit.LogRequest(r, "ui.github_app.updated", map[string]any{
		"team_id":         app.TeamID,
		"github_app_uuid": app.UUID,
		"github_app_name": app.Name,
	}, "info")
	u22Toast(r, u22ToastSuccess, "Github App updated.")

	return web.Back()
}

// U22CreateGithubManually answers POST /source/github/{github_app_uuid}/manual.
func U22CreateGithubManually(r *web.Request) *web.Response {
	page, failure := u22Load(r)
	if failure != nil {
		return failure
	}
	app, failure := u22FindGithubForWrite(r, page)
	if failure != nil {
		return failure
	}

	if err := models.F14Update(r, app, db.Values{"app_id": int32(u22ManualAppID), "installation_id": int32(u22ManualAppID)}); err != nil {
		return web.Fail(fmt.Errorf("start the manual setup of GitHub App %d: %w", app.ID, err))
	}
	u22Toast(r, u22ToastSuccess, "Github App updated. You can now configure the details.")

	return web.Redirect("/source/github/" + app.UUID)
}

// U22DestroyGithub answers DELETE /source/github/{github_app_uuid}.
func U22DestroyGithub(r *web.Request) *web.Response {
	page, failure := u22Load(r)
	if failure != nil {
		return failure
	}
	app, failure := u22FindGithub(r, page)
	if failure != nil {
		return failure
	}
	if failure := u22Authorize(r, policies.DeleteGithubApp(app)); failure != nil {
		return failure
	}

	used, err := u22UsedByApplications(r, models.GithubAppMorphName, app.ID)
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
	audit.LogRequest(r, "ui.github_app.deleted", map[string]any{
		"team_id":         app.TeamID,
		"github_app_uuid": app.UUID,
		"github_app_name": app.Name,
	}, "info")

	return web.Redirect("/sources")
}

// u22GithubKey loads the private key of an App, which only counts when it
// belongs to the App's team.
func u22GithubKey(r *web.Request, app *models.GithubApp) *models.PrivateKey {
	if app.PrivateKeyID == nil {
		return nil
	}
	key, err := model.Find[models.PrivateKey](r, *app.PrivateKeyID)
	if err != nil {
		return nil
	}

	return git.GithubPrivateKey(app, &key)
}

// u22PlainMessage turns the HTML line breaks of a provider error into plain
// text for a toast.
func u22PlainMessage(message string) string {
	message = strings.ReplaceAll(message, "<br><br>", " ")
	message = strings.ReplaceAll(message, "<br>", " ")

	return strings.TrimSpace(message)
}

func u22KeyFormatError(err error) bool {
	message := err.Error()

	return strings.Contains(message, "parse GitHub App private key") ||
		strings.Contains(message, "not an RSA key") ||
		strings.Contains(message, "not a PEM block") ||
		strings.Contains(message, "block, not an RSA key")
}

// U22CheckGithubPermissions answers POST /source/github/{github_app_uuid}/check-permissions:
// it refreshes the permissions and webhook events GitHub records for the App.
func U22CheckGithubPermissions(r *web.Request) *web.Response {
	page, failure := u22Load(r)
	if failure != nil {
		return failure
	}
	app, failure := u22FindGithubForWrite(r, page)
	if failure != nil {
		return failure
	}

	var missing []string
	if app.AppID == nil {
		missing = append(missing, "App ID")
	}
	if app.PrivateKeyID == nil {
		missing = append(missing, "Private Key")
	}
	if len(missing) > 0 {
		u22Toast(r, u22ToastError, "Cannot fetch permissions. Please set the following required fields first: "+strings.Join(missing, ", "))

		return web.Back()
	}
	key := u22GithubKey(r, app)
	if key == nil {
		u22Toast(r, u22ToastError, "Private Key not found. Please select a valid private key.")

		return web.Back()
	}

	client := u22NewClient()
	if slug, err := git.GithubAppSlug(r, client, app, key, time.Now()); err == nil && slug != "" {
		if err := u22SaveSlug(r, app, key, slug); err != nil {
			return web.Fail(err)
		}
	}

	if err := (jobs.GithubAppPermission{GithubAppID: app.ID}).Handle(r.Context()); err != nil {
		if u22KeyFormatError(err) {
			u22Toast(r, u22ToastError, u22UnsupportedKeyMessage)
		} else {
			u22Toast(r, u22ToastError, u22PlainMessage(err.Error()))
		}

		return web.Back()
	}

	u22Toast(r, u22ToastSuccess, "Github App permissions updated.")

	return web.Back()
}

// u22SaveSlug stores the App name GitHub knows and renames its private key to
// match, as syncGithubAppName() does.
func u22SaveSlug(r *web.Request, app *models.GithubApp, key *models.PrivateKey, slug string) error {
	if err := models.F14Update(r, app, db.Values{"name": slug}); err != nil {
		return fmt.Errorf("rename GitHub App %d: %w", app.ID, err)
	}
	if err := models.F14Update(r, key, db.Values{"name": "github-app-" + slug}); err != nil {
		return fmt.Errorf("rename private key %d: %w", key.ID, err)
	}

	return nil
}

// u22SyncNameRequest carries the App ID and private key the form holds, which
// the sync uses before they are saved.
type u22SyncNameRequest struct {
	AppID        *int32 `json:"appId"`
	PrivateKeyID *int64 `json:"privateKeyId"`
}

// U22SyncGithubName answers POST /source/github/{github_app_uuid}/sync-name.
func U22SyncGithubName(r *web.Request) *web.Response {
	page, failure := u22Load(r)
	if failure != nil {
		return failure
	}
	app, failure := u22FindGithubForWrite(r, page)
	if failure != nil {
		return failure
	}
	form, err := r.Bind[u22SyncNameRequest]()
	if err != nil {
		return web.Fail(err)
	}

	app.AppID = form.AppID
	app.PrivateKeyID = form.PrivateKeyID
	if app.AppID == nil || *app.AppID == 0 {
		u22Toast(r, u22ToastError, "App ID is required before synchronizing the GitHub App name.")

		return web.Back()
	}
	var key *models.PrivateKey
	if form.PrivateKeyID != nil {
		found, err := model.Query[models.PrivateKey]().
			WhereEq("id", *form.PrivateKeyID).
			WhereEq("team_id", app.TeamID).
			First(r)
		if err != nil && !db.IsNotFound(err) {
			return web.Fail(fmt.Errorf("load private key %d: %w", *form.PrivateKeyID, err))
		}
		if err == nil {
			key = &found
		}
	}
	if key == nil {
		u22Toast(r, u22ToastError, "No private key found for this GitHub App.")

		return web.Back()
	}

	slug, err := git.GithubAppSlug(r, u22NewClient(), app, key, time.Now())
	if err != nil {
		if u22KeyFormatError(err) {
			u22Toast(r, u22ToastError, u22UnsupportedKeyMessage)
		} else {
			u22Toast(r, u22ToastError, u22PlainMessage(err.Error()))
		}

		return web.Back()
	}
	if slug == "" {
		u22Toast(r, u22ToastInfo, "Could not find App Name (slug) in GitHub response.")

		return web.Back()
	}

	if err := models.F14Update(r, app, db.Values{"app_id": form.AppID, "private_key_id": form.PrivateKeyID, "name": slug}); err != nil {
		return web.Fail(fmt.Errorf("rename GitHub App %d: %w", app.ID, err))
	}
	if err := models.F14Update(r, key, db.Values{"name": "github-app-" + slug}); err != nil {
		return web.Fail(fmt.Errorf("rename private key %d: %w", key.ID, err))
	}
	u22Toast(r, u22ToastSuccess, "GitHub App name and private key name synchronized successfully.")

	return web.Back()
}

// U22TestGithubConnection answers POST /source/github/{github_app_uuid}/test-connection.
func U22TestGithubConnection(r *web.Request) *web.Response {
	page, failure := u22Load(r)
	if failure != nil {
		return failure
	}
	app, failure := u22FindGithubForWrite(r, page)
	if failure != nil {
		return failure
	}

	if !app.IsConnected() {
		u22Toast(r, u22ToastError, "GitHub App is not fully set up. Please complete installation first.")

		return web.Back()
	}
	key := u22GithubKey(r, app)
	if key == nil {
		u22Toast(r, u22ToastError, "Private Key not found. Please select a valid private key.")

		return web.Back()
	}

	client := u22NewClient()
	now := time.Now()
	response, err := git.H01AppGet(r, client, app, key, "/app", 10*time.Second)
	if err != nil {
		return u22ProviderFailure(r, err)
	}
	if !response.Successful() {
		if clockErr := git.GithubAssertClockInSync(response, now); clockErr != nil {
			return u22ProviderFailure(r, clockErr)
		}
		message, known := response.JSONStringMember("message")
		if !known || message == "" {
			message = "Unknown error"
		}
		u22Toast(r, u22ToastError, "Connection failed: "+message)

		return web.Back()
	}

	if _, err := git.GithubInstallationToken(r, client, app, key, now, 10*time.Second); err != nil {
		return u22ProviderFailure(r, err)
	}

	name := response.JSONString("name")
	if name == "" {
		name = response.JSONString("slug")
	}
	if name == "" {
		name = "unknown"
	}
	u22Toast(r, u22ToastSuccess, "Connection successful! Authenticated as GitHub App: "+name)

	return web.Back()
}

// u22ProviderFailure shows what a provider call raised.
func u22ProviderFailure(r *web.Request, err error) *web.Response {
	if u22KeyFormatError(err) {
		u22Toast(r, u22ToastError, u22UnsupportedKeyMessage)
	} else {
		u22Toast(r, u22ToastError, u22PlainMessage(err.Error()))
	}

	return web.Back()
}

// u22ManifestRequest is the choice of the Register with GitHub button.
type u22ManifestRequest struct {
	WebhookEndpoint              string `json:"webhookEndpoint"`
	UseCustomWebhookEndpoint     bool   `json:"useCustomWebhookEndpoint"`
	CustomWebhookEndpoint        string `json:"customWebhookEndpoint"`
	PreviewDeploymentPermissions bool   `json:"previewDeploymentPermissions"`
	DeploymentStatusPermissions  bool   `json:"deploymentStatusPermissions"`
	GithubRunners                bool   `json:"githubRunners"`
}

func u22HasManifestCredentials(app *models.GithubApp) bool {
	return app.AppID != nil || u22Text(app.ClientID) != "" || filled(app.ClientSecret) || filled(app.WebhookSecret) || app.PrivateKeyID != nil
}

// U22GithubManifest answers POST /source/github/{github_app_uuid}/manifest.
// It builds the manifest and the GitHub address the browser posts it to, and
// stores the state that ties GitHub's answer to this request.
func U22GithubManifest(r *web.Request) *web.Response {
	page, failure := u22Load(r)
	if failure != nil {
		return failure
	}
	app, failure := u22FindGithubForWrite(r, page)
	if failure != nil {
		return failure
	}
	if u22HasManifestCredentials(app) {
		return u22ManifestError("GitHub App credentials are already configured.")
	}
	form, err := r.Bind[u22ManifestRequest]()
	if err != nil {
		return web.Fail(err)
	}

	endpoints, err := u22LoadEndpoints(r)
	if err != nil {
		return web.Fail(err)
	}
	dev := u22Dev(r)
	baseURL := endpoints.selected(dev)
	if endpoints.canChoose(dev) {
		if form.UseCustomWebhookEndpoint {
			baseURL = strings.TrimSpace(form.CustomWebhookEndpoint)
			if baseURL == "" {
				return u22ManifestError("Please enter a custom webhook endpoint.")
			}
		} else if selected := strings.TrimSpace(form.WebhookEndpoint); selected != "" {
			baseURL = selected
		} else {
			return u22ManifestError("Please enter a webhook endpoint.")
		}
	}
	baseURL = strings.TrimRight(baseURL, "/")
	if baseURL == "" || !isHTTPURL(baseURL) {
		return u22ManifestError("The webhook endpoint must be a valid URL.")
	}
	if dev {
		if webhook := strings.TrimRight(os.Getenv("SERVEO_URL"), "/"); webhook != "" {
			baseURL = webhook
		}
	}

	organization := git.NormalizeGithubOrganization(u22Text(app.Organization))
	permissions := map[string]string{
		"contents":       "read",
		"metadata":       "read",
		"emails":         "read",
		"administration": "read",
	}
	events := []string{"push"}
	if form.PreviewDeploymentPermissions {
		permissions["pull_requests"] = "write"
		events = append(events, "pull_request")
	}
	if form.DeploymentStatusPermissions {
		permissions["deployments"] = "write"
	}
	if form.GithubRunners && organization != "" {
		permissions["organization_self_hosted_runners"] = "write"
		permissions["actions"] = "write"
		events = append(events, "workflow_job")
	}

	webhookBase := baseURL + "/webhooks"
	manifest := map[string]any{
		"name": git.U22Kebab(app.Name),
		"url":  baseURL,
		"hook_attributes": map[string]any{
			"url":    webhookBase + "/source/github/events",
			"active": true,
		},
		"redirect_url":             webhookBase + "/source/github/redirect",
		"callback_urls":            []string{baseURL + "/login/github/app"},
		"public":                   false,
		"request_oauth_on_install": false,
		"setup_url":                webhookBase + "/source/github/install",
		"setup_on_update":          true,
		"default_permissions":      permissions,
		"default_events":           events,
	}
	encoded, err := json.Marshal(manifest)
	if err != nil {
		return web.Fail(fmt.Errorf("encode the manifest of GitHub App %d: %w", app.ID, err))
	}

	state := u22NewState()
	if err := cache.Put(r, U22GithubSetupStateKey(state), U22SetupState{Action: "manifest", GithubAppID: app.ID, TeamID: app.TeamID}, u22SetupStateTTL); err != nil {
		return web.Fail(fmt.Errorf("store the manifest state of GitHub App %d: %w", app.ID, err))
	}

	path := "settings/apps/new"
	if organization != "" {
		path = "organizations/" + git.EncodeGithubPathSegment(organization) + "/settings/apps/new"
	}

	return web.JSON(map[string]string{
		"action":   strings.TrimRight(app.HTMLURL, "/") + "/" + path + "?state=" + state,
		"manifest": string(encoded),
	})
}

func u22ManifestError(message string) *web.Response {
	return web.JSON(map[string]string{"message": message}).WithStatus(http.StatusUnprocessableEntity)
}

func isHTTPURL(value string) bool {
	return strings.HasPrefix(value, "http://") || strings.HasPrefix(value, "https://")
}

// u22Delete removes a source. A row at id 0 is deleted by key, because the
// model refuses a zero id; the model's own checks run in the delete's
// transaction either way.
func u22Delete[T any](r *web.Request, source *T) error {
	return models.F14Delete(r, source)
}

func filled(value *crypt.Encrypted[string]) bool { return value != nil && value.Value != "" }
