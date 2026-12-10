package sourceui

import (
	"fmt"
	"math/rand/v2"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"go.laravel.com/crypt"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/str"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"app/handlers/gitsources"
	"app/internal/audit"
	"app/internal/git"
	"app/models"
	"app/policies"
)

// U22Source is one row of the source list.
type U22Source struct {
	Type         string `json:"type"`
	UUID         string `json:"uuid"`
	Name         string `json:"name"`
	Provider     string `json:"provider"`
	Account      string `json:"account"`
	Connected    bool   `json:"connected"`
	IsSystemWide bool   `json:"isSystemWide"`
	OwnTeam      bool   `json:"ownTeam"`
	Href         string `json:"href"`
}

// U22Index answers GET /sources: the private Git sources the team can use,
// which are its own and the instance-wide ones, as Team::sources() lists them.
func U22Index(r *web.Request) *web.Response {
	page, failure := u22Load(r)
	if failure != nil {
		return failure
	}

	rows := []U22Source{}

	github, err := model.Query[models.GithubApp]().
		Scope(models.GithubAppsOwnedByTeam(page.teamID)).
		WhereEq("is_public", false).
		OrderBy("id").
		Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("list the GitHub Apps of team %d: %w", page.teamID, err))
	}
	for _, app := range github {
		account := u22GithubAccount(&app)
		rows = append(rows, U22Source{
			Type: "github", UUID: app.UUID, Name: app.Name, Provider: "GitHub", Account: account,
			Connected: app.IsConnected(), IsSystemWide: app.IsSystemWide, OwnTeam: app.TeamID == page.teamID,
			Href: "/source/github/" + app.UUID,
		})
	}

	gitlab, err := model.Query[models.GitlabApp]().
		Scope(models.GitlabAppsOwnedByTeam(page.teamID)).
		WhereEq("is_public", false).
		OrderBy("id").
		Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("list the GitLab apps of team %d: %w", page.teamID, err))
	}
	for _, app := range gitlab {
		rows = append(rows, U22Source{
			Type: "gitlab", UUID: app.UUID, Name: app.Name, Provider: "GitLab", Account: u22Text(app.GroupName),
			Connected: app.IsConnected(), IsSystemWide: app.IsSystemWide, OwnTeam: app.TeamID == page.teamID,
			Href: "/source/gitlab/" + app.UUID,
		})
	}

	gitea, err := model.Query[models.GiteaApp]().
		Scope(models.GiteaAppsOwnedByTeam(page.teamID)).
		WhereEq("is_public", false).
		OrderBy("id").
		Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("list the Gitea apps of team %d: %w", page.teamID, err))
	}
	for _, app := range gitea {
		rows = append(rows, U22Source{
			Type: "gitea", UUID: app.UUID, Name: app.Name, Provider: "Gitea / Forgejo", Account: u22Text(app.Organization),
			Connected: app.IsConnected(), IsSystemWide: app.IsSystemWide, OwnTeam: app.TeamID == page.teamID,
			Href: "/source/gitea/" + app.UUID,
		})
	}

	canCreate, err := u22Can(r, policies.CreateGitApp(page.teamID))
	if err != nil {
		return web.Fail(err)
	}
	canSystemWide, err := u22Can(r, policies.MakeGitAppSystemWide())
	if err != nil {
		return web.Fail(err)
	}

	return inertia.Render("Sources/Index", inertia.Props{
		"sources":           rows,
		"canCreate":         canCreate,
		"canMakeSystemWide": canSystemWide && !u22Cloud(),
		"defaults": map[string]string{
			"githubName": u22RandomName(),
			"gitlabName": u22RandomName(),
			"giteaName":  u22RandomName(),
		},
	})
}

// u22GithubAccount is accountName(): the account that installed the App, or
// the organization that owns it until the installation is known.
func u22GithubAccount(app *models.GithubApp) string {
	if account := u22Text(app.InstallationAccount); account != "" {
		return account
	}

	return git.NormalizeGithubOrganization(u22Text(app.Organization))
}

var u22Adjectives = []string{
	"bright", "calm", "clever", "eager", "gentle", "kind", "lively", "merry",
	"noble", "proud", "quick", "sunny", "tidy", "vivid", "warm", "wise",
}

var u22Nouns = []string{
	"badger", "cedar", "falcon", "harbor", "island", "juniper", "kestrel", "lantern",
	"meadow", "otter", "pebble", "quartz", "river", "summit", "thistle", "willow",
}

// u22RandomName is substr(generate_random_name(), 0, 30): two words and a
// public id.
func u22RandomName() string {
	name := u22Adjectives[rand.IntN(len(u22Adjectives))] + "-" + u22Nouns[rand.IntN(len(u22Nouns))] + "-" + strings.ToLower(str.Random(24))
	if len(name) > 30 {
		name = name[:30]
	}

	return name
}

// u22OrganizationPattern is the regex of the organization rule.
var u22OrganizationPattern = regexp.MustCompile(`^[^\s/?#]+$`)

// u22RequireText adds the messages of required|string|max:255.
func u22RequireText(invalid *validation.Errors, field, label, value string) {
	switch {
	case strings.TrimSpace(value) == "":
		invalid.Add(field, "The "+label+" field is required.")
	case utf8.RuneCountInString(value) > 255:
		invalid.Add(field, "The "+label+" field must not be greater than 255 characters.")
	}
}

// u22ValidateGitURL adds the messages of required|string|url plus the
// SafeExternalUrl::forGitSource rule.
func u22ValidateGitURL(r *web.Request, invalid *validation.Errors, field, label, value string) {
	switch {
	case strings.TrimSpace(value) == "":
		invalid.Add(field, "The "+label+" field is required.")
	case !gitsources.U22IsURL(value):
		invalid.Add(field, "The "+label+" field must be a valid URL.")
	default:
		for _, message := range gitsources.U22SafeGitURLMessages(r, field, value) {
			invalid.Add(field, message)
		}
	}
}

// u22ValidatePort adds the messages of required|int.
func u22ValidatePort(invalid *validation.Errors, port int) {
	if port <= 0 || port > 65535 {
		invalid.Add("customPort", "The custom port field must be a port between 1 and 65535.")
	}
}

// u22CreateGithubRequest is the New GitHub App form.
type u22CreateGithubRequest struct {
	Name                      string  `json:"name"`
	Organization              *string `json:"organization"`
	APIURL                    string  `json:"apiUrl"`
	HTMLURL                   string  `json:"htmlUrl"`
	CustomUser                string  `json:"customUser"`
	CustomPort                int     `json:"customPort"`
	IsSystemWide              bool    `json:"isSystemWide"`
	UseForPullRequestPreviews bool    `json:"useForPullRequestPreviews"`
	UseForGithubRunners       bool    `json:"useForGithubRunners"`
}

// U22StoreGithub answers POST /sources/github.
func U22StoreGithub(r *web.Request) *web.Response {
	page, failure := u22Load(r)
	if failure != nil {
		return failure
	}
	if failure := u22Authorize(r, policies.CreateGitApp(page.teamID)); failure != nil {
		return failure
	}
	form, err := r.Bind[u22CreateGithubRequest]()
	if err != nil {
		return web.Fail(err)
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
	switch {
	case organization == "" && form.UseForGithubRunners:
		invalid.Add("organization", "GitHub Actions runners are registered at organization level. Enter the organization.")
	case organization != "" && !u22OrganizationPattern.MatchString(organization):
		invalid.Add("organization", "The organization field format is invalid.")
	}
	u22ValidateGitURL(r, &invalid, "apiUrl", "API URL", apiURL)
	u22ValidateGitURL(r, &invalid, "htmlUrl", "HTML URL", htmlURL)
	u22RequireText(&invalid, "customUser", "custom user", form.CustomUser)
	u22ValidatePort(&invalid, form.CustomPort)
	if len(invalid) > 0 {
		return web.InvalidErrors(invalid)
	}
	if form.IsSystemWide {
		if failure := u22Authorize(r, policies.MakeGitAppSystemWide()); failure != nil {
			return failure
		}
	}

	app := models.GithubApp{
		Name:         form.Name,
		APIURL:       apiURL,
		HTMLURL:      htmlURL,
		CustomUser:   form.CustomUser,
		CustomPort:   int32(form.CustomPort),
		IsSystemWide: form.IsSystemWide,
		TeamID:       page.teamID,
	}
	if organization != "" {
		app.Organization = &organization
	}
	if err := model.Create(r, &app); err != nil {
		return web.Fail(fmt.Errorf("create a GitHub App in team %d: %w", page.teamID, err))
	}

	audit.LogRequest(r, "ui.github_app.created", map[string]any{
		"team_id":         page.teamID,
		"github_app_uuid": app.UUID,
		"github_app_name": app.Name,
	}, "info")

	previews, runners := "0", "0"
	if form.UseForPullRequestPreviews {
		previews = "1"
	}
	if form.UseForGithubRunners {
		runners = "1"
	}

	return web.Redirect("/source/github/" + app.UUID + "?previews=" + previews + "&runners=" + runners)
}

// u22CreateGitlabRequest is the New GitLab App form.
type u22CreateGitlabRequest struct {
	Name         string  `json:"name"`
	HTMLURL      string  `json:"htmlUrl"`
	APIURL       string  `json:"apiUrl"`
	CustomUser   string  `json:"customUser"`
	CustomPort   int     `json:"customPort"`
	IsSystemWide bool    `json:"isSystemWide"`
	GroupName    *string `json:"groupName"`
}

// U22StoreGitlab answers POST /sources/gitlab.
func U22StoreGitlab(r *web.Request) *web.Response {
	page, failure := u22Load(r)
	if failure != nil {
		return failure
	}
	if failure := u22Authorize(r, policies.CreateGitApp(page.teamID)); failure != nil {
		return failure
	}
	form, err := r.Bind[u22CreateGitlabRequest]()
	if err != nil {
		return web.Fail(err)
	}

	htmlURL := strings.TrimRight(strings.TrimSpace(form.HTMLURL), "/")
	apiURL := strings.TrimRight(strings.TrimSpace(form.APIURL), "/")
	if apiURL == "" {
		apiURL = htmlURL + "/api/v4"
	}

	var invalid validation.Errors
	u22RequireText(&invalid, "name", "name", form.Name)
	u22ValidateGitURL(r, &invalid, "htmlUrl", "HTML URL", htmlURL)
	u22ValidateGitURL(r, &invalid, "apiUrl", "API URL", apiURL)
	u22RequireText(&invalid, "customUser", "custom user", form.CustomUser)
	u22ValidatePort(&invalid, form.CustomPort)
	if len(invalid) > 0 {
		return web.InvalidErrors(invalid)
	}
	if form.IsSystemWide {
		if failure := u22Authorize(r, policies.MakeGitAppSystemWide()); failure != nil {
			return failure
		}
	}

	token := str.Random(32)
	app := models.GitlabApp{
		Name:            form.Name,
		APIURL:          apiURL,
		HTMLURL:         htmlURL,
		CustomUser:      form.CustomUser,
		CustomPort:      int32(form.CustomPort),
		IsSystemWide:    form.IsSystemWide,
		WebhookTokenRaw: &token,
		TeamID:          page.teamID,
	}
	if group := strings.TrimSpace(u22Text(form.GroupName)); group != "" {
		app.GroupName = &group
	}
	if err := model.Create(r, &app); err != nil {
		return web.Fail(fmt.Errorf("create a GitLab app in team %d: %w", page.teamID, err))
	}

	audit.LogRequest(r, "ui.gitlab_app.created", map[string]any{
		"team_id":         page.teamID,
		"gitlab_app_uuid": app.UUID,
		"gitlab_app_name": app.Name,
	}, "info")
	inertia.Flash(r, "newSecret", map[string]string{"label": "Webhook secret token", "value": token})

	return web.Redirect("/source/gitlab/" + app.UUID)
}

// u22CreateGiteaRequest is the New Gitea / Forgejo App form.
type u22CreateGiteaRequest struct {
	Name         string  `json:"name"`
	HTMLURL      string  `json:"htmlUrl"`
	APIURL       string  `json:"apiUrl"`
	CustomUser   string  `json:"customUser"`
	CustomPort   int     `json:"customPort"`
	IsSystemWide bool    `json:"isSystemWide"`
	Organization *string `json:"organization"`
}

// U22StoreGitea answers POST /sources/gitea.
func U22StoreGitea(r *web.Request) *web.Response {
	page, failure := u22Load(r)
	if failure != nil {
		return failure
	}
	if failure := u22Authorize(r, policies.CreateGitApp(page.teamID)); failure != nil {
		return failure
	}
	form, err := r.Bind[u22CreateGiteaRequest]()
	if err != nil {
		return web.Fail(err)
	}

	htmlURL := strings.TrimRight(strings.TrimSpace(form.HTMLURL), "/")
	apiURL := strings.TrimRight(strings.TrimSpace(form.APIURL), "/")
	if apiURL == "" {
		apiURL = htmlURL + "/api/v1"
	}

	var invalid validation.Errors
	u22RequireText(&invalid, "name", "name", form.Name)
	u22ValidateGitURL(r, &invalid, "htmlUrl", "HTML URL", htmlURL)
	u22ValidateGitURL(r, &invalid, "apiUrl", "API URL", apiURL)
	u22RequireText(&invalid, "customUser", "custom user", form.CustomUser)
	u22ValidatePort(&invalid, form.CustomPort)
	if len(invalid) > 0 {
		return web.InvalidErrors(invalid)
	}
	if form.IsSystemWide {
		if failure := u22Authorize(r, policies.MakeGitAppSystemWide()); failure != nil {
			return failure
		}
	}

	secret := str.Random(32)
	app := models.GiteaApp{
		Name:          form.Name,
		APIURL:        apiURL,
		HTMLURL:       htmlURL,
		CustomUser:    form.CustomUser,
		CustomPort:    int32(form.CustomPort),
		IsSystemWide:  form.IsSystemWide,
		WebhookSecret: u22Encrypted(secret),
		TeamID:        page.teamID,
	}
	if organization := strings.TrimSpace(u22Text(form.Organization)); organization != "" {
		app.Organization = &organization
	}
	if err := model.Create(r, &app); err != nil {
		return web.Fail(fmt.Errorf("create a Gitea app in team %d: %w", page.teamID, err))
	}

	audit.LogRequest(r, "ui.gitea_app.created", map[string]any{
		"team_id":        page.teamID,
		"gitea_app_uuid": app.UUID,
		"gitea_app_name": app.Name,
	}, "info")
	inertia.Flash(r, "newSecret", map[string]string{"label": "Webhook secret", "value": secret})

	return web.Redirect("/source/gitea/" + app.UUID)
}

// u22Encrypted wraps a secret for a column the PHP model stores encrypted.
func u22Encrypted(value string) *crypt.Encrypted[string] {
	encrypted := crypt.NewEncrypted(value)

	return &encrypted
}

// u22NotFound answers a missing or foreign source.
func u22NotFound() *web.Response {
	return web.Abort(http.StatusNotFound)
}
