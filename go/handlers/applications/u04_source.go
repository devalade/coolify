package applications

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/models"
	"app/policies"
)

var (
	u04ScpURL     = regexp.MustCompile(`^[a-zA-Z0-9._-]+@(\[[0-9A-Fa-f:.]+\]|[a-zA-Z0-9.-]+):[a-zA-Z0-9\-_/.~%]+$`)
	u04SSHURL     = regexp.MustCompile(`^ssh://[a-zA-Z0-9._-]+@(\[[0-9A-Fa-f:.]+\]|[a-zA-Z0-9.-]+)(:[0-9]{1,5})?/[a-zA-Z0-9\-_/.~%]+$`)
	u04GitURL     = regexp.MustCompile(`^git://(\[[0-9A-Fa-f:.]+\]|[a-zA-Z0-9.-]+)(:[0-9]+)?[:/][a-zA-Z0-9\-_/.~%]+$`)
	u04RepoPath   = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9._-]*(/[a-zA-Z0-9._-]+)+$`)
	u04BranchName = regexp.MustCompile(`^[a-zA-Z0-9\-_/.]+$`)
	u04CommitSha  = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._\-/]*$`)
)

// U04PrivateKeyOption is one deploy key of the team.
type U04PrivateKeyOption struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Selected bool   `json:"selected"`
}

// U04GitSource is the Git provider App that clones the repository.
type U04GitSource struct {
	ID       int64  `json:"id"`
	Type     string `json:"type"`
	Name     string `json:"name"`
	Subtitle string `json:"subtitle"`
	Current  bool   `json:"current"`
}

// U04Source answers GET of the application source page.
func U04Source(r *web.Request) *web.Response {
	project, environment, application, failure := u04Route(r)
	if failure != nil {
		return failure
	}
	allowed, err := auth.Allows(r.Context(), u04User(r), policies.ViewApplication(application))
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return web.Abort(404)
	}

	screen, err := u04Screen(r, project, environment, application)
	if err != nil {
		return web.Fail(err)
	}
	canUseTeamCredentials, err := auth.Allows(r.Context(), u04User(r), policies.UseTeamCredentials(project.TeamID))
	if err != nil {
		return web.Fail(err)
	}
	privateKeys, privateKeyName, err := u04PrivateKeyOptions(r, project.TeamID, application.PrivateKeyID, canUseTeamCredentials)
	if err != nil {
		return web.Fail(err)
	}
	sources, err := u04GitSources(r, project.TeamID, application, canUseTeamCredentials)
	if err != nil {
		return web.Fail(err)
	}

	return inertia.Render("Project/Application/Source", inertia.Props{
		"screen":                screen,
		"canUseTeamCredentials": canUseTeamCredentials,
		"isGitBased":            application.GitBased(),
		"privateKeys":           privateKeys,
		"privateKeyName":        privateKeyName,
		"gitRepository":         application.GitRepository,
		"gitBranch":             application.GitBranch,
		"gitCommitSha":          application.GitCommitSha,
		"privateKeyId":          application.PrivateKeyID,
		"showHttps":             application.DeploymentType() == "other",
		"gitHttpsUsername":      u04String(application.GitHTTPSUsername),
		"hasGitHttpsPassword":   application.GitHTTPSPassword != nil && application.GitHTTPSPassword.Value != "",
		"sources":               sources,
	})
}

// U04SourceForm is the repository form of the Source screen.
type U04SourceForm struct {
	GitRepository    string  `json:"git_repository"`
	GitBranch        string  `json:"git_branch"`
	GitCommitSha     *string `json:"git_commit_sha"`
	PrivateKeyID     *int64  `json:"private_key_id"`
	GitHTTPSUsername *string `json:"git_https_username"`
	GitHTTPSPassword *string `json:"git_https_password"`
}

func (f *U04SourceForm) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.GitRepository, rule.Required, rule.Max(2048)),
		rule.Field(&f.GitBranch, rule.Required, rule.Max(255)),
		rule.Field(&f.GitCommitSha, rule.Max(255)),
		rule.Field(&f.GitHTTPSUsername, rule.Max(255), rule.Regex(u04GitUsernamePattern)),
		rule.Field(&f.GitHTTPSPassword, rule.Max(2048), rule.Regex(u04GitPasswordPattern)),
	)
}

const (
	u04GitUsernamePattern = `^[^:\r\n]*$`
	u04GitPasswordPattern = `^[^\r\n]*$`
)

// U04SourceUpdate answers POST of the Source screen: the repository, the
// branch, the commit, and the deploy key. The HTTPS username and password are
// written only when the application clones a custom Git host.
func U04SourceUpdate(r *web.Request) *web.Response {
	project, environment, application, failure := u04Route(r)
	if failure != nil {
		return failure
	}
	if failure := u04AuthorizeUpdate(r, application); failure != nil {
		return failure
	}

	form, err := r.Validate[U04SourceForm]()
	if err != nil {
		return web.Fail(err)
	}
	repository := strings.TrimSpace(form.GitRepository)
	branch := strings.TrimSpace(form.GitBranch)
	commit := strings.TrimSpace(u04String(form.GitCommitSha))

	if repository != application.GitRepository && !u04ValidGitRepository(repository) {
		return web.Invalid("git_repository", "The :attribute must start with https://, http://, git://, ssh://, be an SSH URL (user@host:path), or be a repository path (owner/name).")
	}
	if branch == "" || !u04ValidGitBranch(branch) {
		return web.Invalid("git_branch", "The :attribute contains invalid characters or patterns.")
	}
	if commit == "" {
		commit = "HEAD"
	}
	if !u04CommitSha.MatchString(commit) {
		return web.Invalid("git_commit_sha", "The :attribute contains invalid characters.")
	}
	if form.PrivateKeyID != nil && *form.PrivateKeyID != 0 {
		if !u04TeamOwnsPrivateKey(r, project.TeamID, *form.PrivateKeyID) {
			return web.Invalid("private_key_id", "You are not allowed to use this private key.")
		}
	}
	if application.DeploymentType() == "other" {
		username := strings.TrimSpace(u04String(form.GitHTTPSUsername))
		password := strings.TrimSpace(u04String(form.GitHTTPSPassword))
		if username != "" && password == "" && (application.GitHTTPSPassword == nil || application.GitHTTPSPassword.Value == "") {
			return web.Invalid("git_https_password", "Enter the password or token for this username.")
		}
	}

	privateKeyID := application.PrivateKeyID
	if form.PrivateKeyID != nil {
		privateKeyID = form.PrivateKeyID
	}
	values := db.Values{
		"git_repository": repository,
		"git_branch":     branch,
		"git_commit_sha": commit,
		"private_key_id": privateKeyID,
	}
	if application.DeploymentType() == "other" {
		values["git_https_username"] = u04Blank(u04String(form.GitHTTPSUsername))
		if password := strings.TrimSpace(u04String(form.GitHTTPSPassword)); password != "" {
			values["git_https_password"] = u04Blank(password)
		}
	}

	if err := model.Update(r, application, values); err != nil {
		return web.Fail(fmt.Errorf("update the source of application %q: %w", application.UUID, err))
	}

	u04FlashToast(r, "success", "Application source updated!")

	return web.Redirect(u04ApplicationHref(project.UUID, environment.UUID, application.UUID) + "/source")
}

// U04SourceRemoveHTTPS answers the "Remove credentials" action.
func U04SourceRemoveHTTPS(r *web.Request) *web.Response {
	project, environment, application, failure := u04Route(r)
	if failure != nil {
		return failure
	}
	if failure := u04AuthorizeUpdate(r, application); failure != nil {
		return failure
	}

	if err := model.Update(r, application, db.Values{
		"git_https_username": nil,
		"git_https_password": nil,
	}); err != nil {
		return web.Fail(fmt.Errorf("remove the HTTPS credentials of application %q: %w", application.UUID, err))
	}

	u04FlashToast(r, "success", "HTTPS credentials removed.")

	return web.Redirect(u04ApplicationHref(project.UUID, environment.UUID, application.UUID) + "/source")
}

// u04PrivateKeyOptions lists the deploy keys of the team, as the PHP component
// does: a user without team-wide write access sees no keys.
func u04PrivateKeyOptions(r *web.Request, teamID int64, current *int64, canUseTeamCredentials bool) ([]U04PrivateKeyOption, string, error) {
	if !canUseTeamCredentials {
		name, err := u04CurrentPrivateKeyName(r, current)
		if err != nil {
			return []U04PrivateKeyOption{}, name, err
		}

		return []U04PrivateKeyOption{}, name, nil
	}

	keys, err := model.Query[models.PrivateKey]().
		WhereEq("team_id", teamID).
		OrderByRaw("lower(name)").
		Get(r)
	if err != nil {
		return nil, "", fmt.Errorf("list the private keys of team %d: %w", teamID, err)
	}

	options := make([]U04PrivateKeyOption, 0, len(keys))
	name := ""
	for _, key := range keys {
		selected := current != nil && *current == key.ID
		if selected {
			name = key.Name
		}
		options = append(options, U04PrivateKeyOption{ID: key.ID, Name: key.Name, Selected: selected})
	}

	return options, name, nil
}

func u04CurrentPrivateKeyName(r *web.Request, current *int64) (string, error) {
	if current == nil {
		return "", nil
	}
	key, err := model.Query[models.PrivateKey]().WhereEq("id", *current).First(r)
	if db.IsNotFound(err) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("load private key %d: %w", *current, err)
	}

	return key.Name, nil
}

// u04GitSources lists the other Git provider Apps of the team.
func u04GitSources(r *web.Request, teamID int64, application *models.Application, canUseTeamCredentials bool) ([]U04GitSource, error) {
	if !canUseTeamCredentials {
		return []U04GitSource{}, nil
	}

	sources := []U04GitSource{}

	github, err := model.Query[models.GithubApp]().WhereEq("team_id", teamID).OrderByRaw("lower(name)").Get(r)
	if err != nil {
		return nil, fmt.Errorf("list the GitHub Apps of team %d: %w", teamID, err)
	}
	for i := range github {
		app := &github[i]
		if app.AppID == nil {
			continue
		}
		sources = append(sources, U04GitSource{
			ID:       app.ID,
			Type:     models.GithubAppMorphName,
			Name:     app.Name,
			Subtitle: "GitHub",
			Current:  u04IsCurrentSource(application, models.GithubAppMorphName, app.ID),
		})
	}

	gitlab, err := model.Query[models.GitlabApp]().WhereEq("team_id", teamID).OrderByRaw("lower(name)").Get(r)
	if err != nil {
		return nil, fmt.Errorf("list the GitLab Apps of team %d: %w", teamID, err)
	}
	for i := range gitlab {
		app := &gitlab[i]
		sources = append(sources, U04GitSource{
			ID:       app.ID,
			Type:     models.GitlabAppMorphName,
			Name:     app.Name,
			Subtitle: "GitLab",
			Current:  u04IsCurrentSource(application, models.GitlabAppMorphName, app.ID),
		})
	}

	gitea, err := model.Query[models.GiteaApp]().WhereEq("team_id", teamID).OrderByRaw("lower(name)").Get(r)
	if err != nil {
		return nil, fmt.Errorf("list the Gitea Apps of team %d: %w", teamID, err)
	}
	for i := range gitea {
		app := &gitea[i]
		sources = append(sources, U04GitSource{
			ID:       app.ID,
			Type:     models.GiteaAppMorphName,
			Name:     app.Name,
			Subtitle: "Gitea",
			Current:  u04IsCurrentSource(application, models.GiteaAppMorphName, app.ID),
		})
	}

	return sources, nil
}

func u04IsCurrentSource(application *models.Application, sourceType string, sourceID int64) bool {
	return application.SourceType != nil && application.SourceID != nil &&
		*application.SourceType == sourceType && *application.SourceID == sourceID
}

func u04TeamOwnsPrivateKey(r *web.Request, teamID, keyID int64) bool {
	count, err := model.Query[models.PrivateKey]().
		WhereEq("team_id", teamID).
		WhereEq("id", keyID).
		Count(r)

	return err == nil && count > 0
}

// u04ValidGitRepository ports ValidGitRepositoryUrl with the repository path
// that a Git source application stores.
func u04ValidGitRepository(value string) bool {
	switch {
	case u04ScpURL.MatchString(value), u04SSHURL.MatchString(value), u04GitURL.MatchString(value):
		return !u04DangerousGitCharacters(value)
	case strings.HasPrefix(value, "http://") || strings.HasPrefix(value, "https://"):
		return u04ValidHTTPRepository(value)
	case u04RepoPath.MatchString(value):
		return true
	default:
		return false
	}
}

func u04ValidHTTPRepository(value string) bool {
	if u04DangerousGitCharacters(value) {
		return false
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Hostname() == "" {
		return false
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return false
	}
	host := strings.ToLower(parsed.Hostname())
	for _, internal := range []string{"localhost", "127.0.0.1", "0.0.0.0", "::1"} {
		if host == internal || strings.HasSuffix(host, ".local") {
			return false
		}
	}

	return true
}

func u04DangerousGitCharacters(value string) bool {
	for _, char := range []string{";", "|", "&", "$", "`", "(", ")", "{", "}", "[", "]", "<", ">", "\n", "\r", "\x00", `"`, "'", `\`, "!", "?", "*", "^", "%", "=", "+", "#"} {
		if strings.Contains(value, char) {
			return true
		}
	}

	return false
}

// u04ValidGitBranch ports ValidGitBranch.
func u04ValidGitBranch(branch string) bool {
	if branch == "HEAD" || !u04BranchName.MatchString(branch) {
		return false
	}
	if strings.Contains(branch, "..") || strings.Contains(branch, "//") || strings.Contains(branch, "@{") {
		return false
	}
	if strings.HasPrefix(branch, "/") || strings.HasSuffix(branch, "/") ||
		strings.HasPrefix(branch, ".") || strings.HasSuffix(branch, ".") {
		return false
	}

	return !strings.HasSuffix(branch, ".lock")
}
