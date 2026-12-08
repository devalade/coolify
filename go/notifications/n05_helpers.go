package notifications

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"

	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

// n05BaseURL is PHP base_url(): the instance FQDN when an admin set one, else
// the public address of the instance, else APP_URL.
func n05BaseURL(ctx context.Context) string {
	if settings, err := models.InstanceSettingsFor(ctx); err == nil {
		if settings.FQDN != nil && *settings.FQDN != "" {
			return *settings.FQDN
		}

		port := os.Getenv("APP_PORT")
		if port == "" {
			port = "8000"
		}
		appConfig := config.From(ctx).App
		if settings.PublicIpv4 != nil && *settings.PublicIpv4 != "" {
			if appConfig.Env == config.Local {
				return "http://localhost:" + port
			}

			return "http://" + *settings.PublicIpv4 + ":" + port
		}
		if settings.PublicIpv6 != nil && *settings.PublicIpv6 != "" {
			return "http://[" + *settings.PublicIpv6 + "]:" + port
		}
	}

	return strings.TrimRight(config.From(ctx).App.URL, "/")
}

// n05FirstFQDN is the PHP first-domain read: the first stored domain, without
// trimming it.
func n05FirstFQDN(fqdn *string) *string {
	if fqdn == nil {
		return nil
	}

	first, _, _ := strings.Cut(*fqdn, ",")

	return &first
}

// n05PublicURLs is the PHP publicUrls(): the stored domains, trimmed and
// without the empty ones. The hosts of custom proxy labels are P-05's.
func n05PublicURLs(application *models.Application) []string {
	if application == nil || application.FQDN == nil {
		return nil
	}

	var urls []string
	for _, domain := range strings.Split(*application.FQDN, ",") {
		if domain = strings.TrimSpace(domain); domain != "" {
			urls = append(urls, domain)
		}
	}

	return urls
}

// n05FirstString returns the first value, or nil when the list is empty.
func n05FirstString(values []string) *string {
	if len(values) == 0 {
		return nil
	}

	return &values[0]
}

// n05ProjectName is the name of the project that holds the environment.
func n05ProjectName(environment *models.Environment) *string {
	if environment == nil || environment.Project == nil {
		return nil
	}

	return &environment.Project.Name
}

// n05ProjectUUID is the uuid of the project that holds the environment.
func n05ProjectUUID(environment *models.Environment) *string {
	if environment == nil || environment.Project == nil {
		return nil
	}

	return &environment.Project.UUID
}

// n05StringValue reads a nullable string for a message that interpolates it.
func n05StringValue(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

// n05StringPointer returns a pointer to value, or nil for the empty string.
func n05StringPointer(value string) *string {
	if value == "" {
		return nil
	}

	return &value
}

// n05Plain is App\Notifications\ImageScan\NotificationText::plain(): control and
// format characters become one space, then the text is trimmed. The full text
// helper arrives with N-08.
func n05Plain(value string) string {
	plain := n05ControlCharacters.ReplaceAllString(value, " ")
	return strings.Trim(plain, " \t\n\r\x00\x0B")
}

// n05SlackText is NotificationText::slack(): Slack's mrkdwn needs only &, < and
// > escaped.
func n05SlackText(value string) string {
	return strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
	).Replace(n05Plain(value))
}

// n05HTMLText is NotificationText::html() for a Pushover message with html=1.
func n05HTMLText(value string) string {
	return strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		`"`, "&quot;",
		"'", "&apos;",
	).Replace(n05Plain(value))
}

var (
	n05ControlCharacters = regexp.MustCompile(`[\p{Cc}\p{Cf}]+`)
	n05MarkdownSpecial   = regexp.MustCompile(`([\\` + "`" + `*_{}\[\]()#+\-.!|~=])`)
	n05CommitSHA         = regexp.MustCompile(`(?i)^[0-9a-f]{7,64}$`)
	n05GitCommitLinkSHA  = regexp.MustCompile(`(?i)^[0-9a-f]{4,64}$`)
	n05ScpGitRepository  = regexp.MustCompile(`^(?P<user>[A-Za-z0-9._-]+)@(?P<host>\[[0-9A-Fa-f:.]+\]|[^:\[\]]+):(?:(?P<port>\d+)/)?(?P<path>.+)$`)
	n05ImageScanHeadline = regexp.MustCompile(`\d`)
)

// n05MailMarkdown escapes the Markdown of an email body; Blade escapes the
// HTML afterwards.
func n05MailMarkdown(value string) string {
	return n05MarkdownSpecial.ReplaceAllString(n05Plain(value), `\$1`)
}

// n05Scrub replaces invalid UTF-8 bytes with the replacement character, as
// mb_scrub does.
func n05Scrub(value string) string {
	return strings.ToValidUTF8(value, "\uFFFD")
}

// n05Limit cuts a value the way Str::limit does, with "..." as the ending.
func n05Limit(value string, limit int) string {
	if utf8.RuneCountInString(value) <= limit {
		return value
	}

	runes := []rune(value)
	cut := strings.Trim(string(runes[:limit]), " \t\n\r\x00\x0B")

	return cut + "..."
}

// n05FormatCommitMessageForMail escapes each line of a commit message and keeps
// the paragraphs, as IncludesDeploymentCommitDetails does.
func n05FormatCommitMessageForMail(message string) string {
	message = strings.ReplaceAll(message, "\r\n", "\n")

	var paragraphs []string
	for _, paragraph := range n05ParagraphBreak.Split(message, -1) {
		var lines []string
		for _, line := range n05LineBreak.Split(paragraph, -1) {
			if line = strings.TrimSpace(line); line == "" {
				continue
			}
			lines = append(lines, n05MailMarkdown(line))
		}
		if len(lines) > 0 {
			paragraphs = append(paragraphs, strings.Join(lines, "\\\n"))
		}
	}

	return strings.Join(paragraphs, "\n\n")
}

var (
	n05ParagraphBreak = regexp.MustCompile(`(?:\r\n|\r|\n)\s*(?:\r\n|\r|\n)`)
	n05LineBreak      = regexp.MustCompile(`\r\n|\r|\n`)
)

// n05GitCommitLink is Application::gitCommitLink(): a web link to a commit, or
// nil when the repository and the commit do not form one.
func n05GitCommitLink(ctx context.Context, application *models.Application, commit string) (*string, error) {
	if !n05GitCommitLinkSHA.MatchString(commit) {
		return nil, nil
	}

	sourceURL, err := n05SourceHTMLURL(ctx, application)
	if err != nil {
		return nil, err
	}

	if sourceURL != nil && application.GitRepository != "" {
		repository := n05SourceRepositoryURL(application, *sourceURL)
		path := "commit"
		if strings.Contains(*sourceURL, "bitbucket") {
			path = "commits"
		}

		link := repository + "/" + path + "/" + commit

		return &link, nil
	}

	repository := application.GitRepository
	if https := n05SSHGitURLToHTTPS(repository); https != nil {
		repository = *https
	}

	parsed, err := url.Parse(repository)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, nil
	}
	parsed.User = nil
	parsed.Path = strings.TrimSuffix(parsed.Path, ".git")

	commitPath := "commit"
	if strings.Contains(repository, "bitbucket") {
		commitPath = "commits"
	}
	parsed.Path = strings.TrimSuffix(parsed.Path, "/") + "/" + commitPath + "/" + commit

	link := parsed.String()

	return &link, nil
}

// n05SourceHTMLURL is the html_url of the application's Git source, or nil when
// it has none. The morph map arrives with M-16, so the source is resolved from
// its stored type.
func n05SourceHTMLURL(ctx context.Context, application *models.Application) (*string, error) {
	if application.SourceID == nil || application.SourceType == nil {
		return nil, nil
	}

	switch *application.SourceType {
	case models.GithubAppMorphName:
		source, err := model.Find[models.GithubApp](ctx, *application.SourceID)
		if err != nil {
			return nil, fmt.Errorf("load the GitHub source %d: %w", *application.SourceID, err)
		}

		return &source.HTMLURL, nil
	case `App\Models\GitlabApp`:
		source, err := model.Find[models.GitlabApp](ctx, *application.SourceID)
		if err != nil {
			return nil, fmt.Errorf("load the GitLab source %d: %w", *application.SourceID, err)
		}

		return &source.HTMLURL, nil
	case `App\Models\GiteaApp`:
		source, err := model.Find[models.GiteaApp](ctx, *application.SourceID)
		if err != nil {
			return nil, fmt.Errorf("load the Gitea source %d: %w", *application.SourceID, err)
		}

		return &source.HTMLURL, nil
	}

	return nil, nil
}

// n05SourceRepositoryURL is Application::sourceRepositoryUrl().
func n05SourceRepositoryURL(application *models.Application, sourceURL string) string {
	if https := n05SSHGitURLToHTTPS(application.GitRepository); https != nil {
		return strings.TrimSuffix(*https, ".git")
	}

	if parsed, err := url.Parse(application.GitRepository); err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") {
		parsed.User = nil

		return strings.TrimSuffix(parsed.String(), ".git")
	}

	return sourceURL + "/" + application.GitRepository
}

// n05SSHGitURLToHTTPS is sshGitUrlToHttps(): an ssh:// or scp-style clone URL
// as its web URL, or nil for anything else.
func n05SSHGitURLToHTTPS(repository string) *string {
	if strings.HasPrefix(repository, "ssh://") {
		parsed, err := url.Parse(repository)
		if err != nil {
			return nil
		}
		host := parsed.Hostname()
		path := strings.TrimPrefix(parsed.Path, "/")
		if host == "" || path == "" {
			return nil
		}
		link := "https://" + host + "/" + path

		return &link
	}

	match := n05ScpGitRepository.FindStringSubmatch(repository)
	if match == nil {
		return nil
	}
	host := strings.TrimSpace(match[n05ScpGitRepository.SubexpIndex("host")])
	path := strings.TrimPrefix(match[n05ScpGitRepository.SubexpIndex("path")], "/")
	if host == "" || path == "" {
		return nil
	}
	link := "https://" + host + "/" + path

	return &link
}

// n05DeploymentCommit is the commit block of a deployment notification, kept as
// plain strings so building a message runs no query.
type n05DeploymentCommit struct {
	SHA     *string
	Message *string
	URL     *string
	Branch  *string
}

// n05ResolveDeploymentCommit is IncludesDeploymentCommitDetails::resolveDeploymentCommitDetails().
func n05ResolveDeploymentCommit(ctx context.Context, application *models.Application, deployment *models.ApplicationDeploymentQueue, preview *models.ApplicationPreview) (n05DeploymentCommit, error) {
	commit := n05DeploymentCommit{}
	if deployment == nil {
		return commit, nil
	}

	sha := strings.TrimSpace(deployment.Commit)
	if n05CommitSHA.MatchString(sha) {
		commit.SHA = &sha
		link, err := n05GitCommitLink(ctx, application, sha)
		if err != nil {
			return n05DeploymentCommit{}, err
		}
		commit.URL = link
	}

	message := strings.TrimSpace(n05Scrub(n05StringValue(deployment.CommitMessageValue())))
	if message != "" {
		limited := n05Limit(message, 1000)
		commit.Message = &limited
	}

	if preview == nil && strings.TrimSpace(application.GitBranch) != "" {
		branch := application.GitBranch
		commit.Branch = &branch
	}

	return commit, nil
}

// n05DeploymentCommitDetails builds the commit block of the email, or nil when
// the team turned the details off or the deployment has no commit.
func n05DeploymentCommitDetails(recipient *Recipient, commit n05DeploymentCommit) *DeploymentCommitDetails {
	if recipient == nil || recipient.Settings.Email == nil || !recipient.Settings.Email.DeploymentCommitDetailsEmailNotifications {
		return nil
	}
	if commit.SHA == nil && commit.Message == nil {
		return nil
	}

	details := &DeploymentCommitDetails{
		SHA:    commit.SHA,
		URL:    commit.URL,
		Branch: n05EscapedBranch(commit.Branch),
	}
	if commit.SHA != nil && len(*commit.SHA) >= 7 {
		short := (*commit.SHA)[:7]
		details.ShortSHA = &short
	}
	if commit.Message != nil {
		message := n05FormatCommitMessageForMail(*commit.Message)
		details.Message = &message
	}

	return details
}

// n05EscapedBranch escapes the branch as Markdown, as the email trait does.
func n05EscapedBranch(branch *string) *string {
	if branch == nil {
		return nil
	}

	escaped := n05MarkdownSpecial.ReplaceAllString(*branch, `\$1`)

	return &escaped
}

// n05ScanGateResult reads the image scan gate of a deployment, from the job's
// in-memory row when it is the one, else from the database, as PHP does.
func n05ScanGateResult(ctx context.Context, deployment *models.ApplicationDeploymentQueue, deploymentUUID string) (map[string]any, error) {
	if deployment != nil && deployment.DeploymentUUID == deploymentUUID {
		if deployment.ScanGateResult == nil {
			return nil, nil
		}

		return deployment.ScanGateResult.V, nil
	}

	row, err := model.Query[models.ApplicationDeploymentQueue]().WhereEq("deployment_uuid", deploymentUUID).First(ctx)
	if err != nil {
		var notFound *db.NotFoundError
		if errors.As(err, &notFound) {
			return nil, nil
		}

		return nil, fmt.Errorf("load deployment %s: %w", deploymentUUID, err)
	}
	if row.ScanGateResult == nil {
		return nil, nil
	}

	return row.ScanGateResult.V, nil
}

// n05BlockedTitle is DeploymentFailed::blockedTitle().
func n05BlockedTitle(headline string) string {
	runes := []rune(headline)
	if len(runes) > 300 {
		headline = string(runes[:300])
	}
	headline = strings.TrimRight(n05Plain(headline), ".")
	if headline == "" {
		return "Deploy blocked by the image scan"
	}
	if strings.HasPrefix(headline, "Deploy blocked") {
		return headline
	}

	return "Deploy blocked: " + headline
}

// n05BlockedTitles reads the email and chat titles of a blocked deployment.
func n05BlockedTitles(gate map[string]any) (*string, *string) {
	if gate == nil {
		return nil, nil
	}
	if blocked, _ := gate["blocked"].(bool); !blocked {
		return nil, nil
	}

	headline := n05StringOf(gate["headline"])
	title := n05BlockedTitle(headline)

	plain, hasPlain := gate["headline_plain"]
	chat := title
	switch {
	case hasPlain && plain != nil:
		chat = n05BlockedTitle(n05StringOf(plain))
	case n05ImageScanHeadline.MatchString(headline):
		chat = n05BlockedTitle("")
	}

	return &title, &chat
}

// n05StringOf reads a JSON value as the PHP (string) cast does.
func n05StringOf(value any) string {
	switch value := value.(type) {
	case nil:
		return ""
	case string:
		return value
	case float64:
		return fmt.Sprintf("%v", value)
	case bool:
		if value {
			return "1"
		}

		return ""
	default:
		return fmt.Sprintf("%v", value)
	}
}
