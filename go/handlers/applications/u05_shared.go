package applications

// U-05: the deployment history, the deployment logs with their actions, the
// preview deployments, and the rollback screen of an application. It ports
// App\Livewire\Project\Application\Deployment\*, Previews, Rollback, and
// Preview\Form onto Inertia pages.

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	_ "time/tzdata"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	deployengine "app/internal/deploy"
	"app/internal/scheduledjobs"
	"app/jobs"
	"app/models"
	"app/policies"
)

const u05PerPage = 10

// u05MaxPerPage caps the page size that the URL may ask for.
const u05MaxPerPage = 100

// u05GitRef is the shape validateGitRef() accepts: an alphanumeric first
// character, then alphanumerics, dots, hyphens, underscores, and slashes.
var u05GitRef = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._/-]*$`)

// u05CommitPattern is the hexadecimal commit that the PHP checks before it
// builds a commit link.
var u05CommitPattern = regexp.MustCompile(`^[0-9a-fA-F]{4,64}$`)

// u05PrivateKeyBegin finds the first line of a private key block.
var u05PrivateKeyBegin = regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`)

// u05PrivateKeyEnd finds the last line of a private key block.
var u05PrivateKeyEnd = regexp.MustCompile(`-----END [A-Z ]*PRIVATE KEY-----`)

// u05PullRequestTag is the pull request image tag of a preview, pr-<id>.
var u05PullRequestTag = regexp.MustCompile(`^pr-[0-9]+$`)

// u05Page is the resolved application of a U-05 route.
type u05Page struct {
	Project     *models.Project
	Environment *models.Environment
	Application *models.Application
	User        *models.User
	Screen      U04Screen
	Server      *models.Server
}

// u05Load resolves the project, environment, and application of the route, and
// refuses a user who may not view the application with a 404, as the U-04
// screens do.
func u05Load(r *web.Request) (*u05Page, *web.Response) {
	project, environment, application, failure := u04Route(r)
	if failure != nil {
		return nil, failure
	}
	allowed, err := auth.Allows(r.Context(), u04User(r), policies.ViewApplication(application))
	if err != nil {
		return nil, web.Fail(err)
	}
	if !allowed {
		return nil, web.Abort(404)
	}
	screen, err := u04Screen(r, project, environment, application)
	if err != nil {
		return nil, web.Fail(err)
	}
	server, _, err := u04Destination(r, application)
	if err != nil {
		return nil, web.Fail(err)
	}
	application.Environment = environment
	environment.Project = project

	return &u05Page{
		Project:     project,
		Environment: environment,
		Application: application,
		User:        u04User(r),
		Screen:      screen,
		Server:      server,
	}, nil
}

// u05RequireUpdate refuses a write of a user who may not update the application.
func u05RequireUpdate(r *web.Request, page *u05Page) *web.Response {
	if err := auth.Authorize(r.Context(), policies.UpdateApplication(page.Application)); err != nil {
		return web.Fail(err)
	}

	return nil
}

// u05RequireDeploy refuses a deployment action of a user who may not deploy.
func u05RequireDeploy(r *web.Request, page *u05Page) *web.Response {
	if err := auth.Authorize(r.Context(), policies.DeployApplication(page.Application)); err != nil {
		return web.Fail(err)
	}

	return nil
}

// u05RequireDelete refuses an action of a user who may not delete the
// application.
func u05RequireDelete(r *web.Request, page *u05Page) *web.Response {
	if err := auth.Authorize(r.Context(), policies.DeleteApplication(page.Application)); err != nil {
		return web.Fail(err)
	}

	return nil
}

// u05Base is the URL of the application screens.
func (p *u05Page) Base() string {
	return u04ApplicationHref(p.Project.UUID, p.Environment.UUID, p.Application.UUID)
}

// u05DeploymentHref is the URL of one deployment of the page.
func (p *u05Page) DeploymentHref(uuid string) string {
	return p.Base() + "/deployment/" + uuid
}

// u05DeploymentsQuery is the URL state of the deployment history.
type u05DeploymentsQuery struct {
	Search        string `json:"search"`
	Filters       string `json:"filters"`
	PullRequestID string `json:"pull_request_id"`
	Sort          string `json:"sort"`
	Page          int    `json:"page"`
	PerPage       int    `json:"per_page"`
}

// u05DeploymentList is one page of the deployment history.
type u05DeploymentList struct {
	Rows          []u05DeploymentRow `json:"rows"`
	Count         int                `json:"count"`
	Page          int                `json:"page"`
	LastPage      int                `json:"lastPage"`
	PerPage       int                `json:"perPage"`
	FirstRow      int                `json:"firstRow"`
	LastRow       int                `json:"lastRow"`
	HasPrev       bool               `json:"hasPrev"`
	Search        string             `json:"search"`
	Filters       []string           `json:"filters"`
	PullRequestID *int32             `json:"pullRequestId"`
	Sort          string             `json:"sort"`
	Statuses      []u05Option        `json:"statuses"`
	Sources       []u05Option        `json:"sources"`
	Servers       []u05Option        `json:"servers"`
	PullRequests  []u05Option        `json:"pullRequests"`
}

// u05Option is one filter entry of the toolbar.
type u05Option struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// u05DeploymentRow is one deployment of the history list.
type u05DeploymentRow struct {
	UUID               string     `json:"uuid"`
	Status             string     `json:"status"`
	StatusLabel        string     `json:"statusLabel"`
	StatusType         string     `json:"statusType"`
	IsImageScanBlocked bool       `json:"isImageScanBlocked"`
	SourceLabel        string     `json:"sourceLabel"`
	SourceKey          string     `json:"sourceKey"`
	Commit             string     `json:"commit"`
	CommitShort        string     `json:"commitShort"`
	CommitMessage      string     `json:"commitMessage"`
	CommitURL          *string    `json:"commitUrl"`
	ServerID           *int32     `json:"serverId"`
	ServerName         string     `json:"serverName"`
	PullRequestID      int32      `json:"pullRequestId"`
	CreatedAt          *time.Time `json:"createdAt"`
	FinishedAt         *time.Time `json:"finishedAt"`
	Duration           string     `json:"duration"`
	IsWebhook          bool       `json:"isWebhook"`
	IsAPI              bool       `json:"isApi"`
	IsMcp              bool       `json:"isMcp"`
	Rollback           bool       `json:"rollback"`
}

// u05ParseDeploymentsQuery reads the toolbar state from the URL.
func u05ParseDeploymentsQuery(r *web.Request) u05DeploymentsQuery {
	var query u05DeploymentsQuery
	if err := r.QueryInto(&query); err != nil {
		return u05DeploymentsQuery{}
	}
	if query.Page < 1 {
		query.Page = 1
	}
	if query.PerPage < 1 {
		query.PerPage = u05PerPage
	}
	if query.PerPage > u05MaxPerPage {
		query.PerPage = u05MaxPerPage
	}
	if query.Sort != "oldest" {
		query.Sort = "newest"
	}
	query.Search = strings.TrimSpace(query.Search)

	return query
}

// u05PullRequestID keeps a positive pull request id and drops the rest, as the
// Livewire component sanitizes its query string.
func u05PullRequestID(value string) *int32 {
	value = strings.TrimSpace(value)
	if value == "" || !isDigits(value) {
		return nil
	}
	var number int64
	for _, digit := range value {
		number = number*10 + int64(digit-'0')
		if number > 1<<31-1 {
			return nil
		}
	}
	if number < 1 {
		return nil
	}
	id := int32(number)

	return &id
}

func isDigits(value string) bool {
	if value == "" {
		return false
	}
	for _, digit := range value {
		if digit < '0' || digit > '9' {
			return false
		}
	}

	return true
}

// u05FilterValues splits the comma-separated filters of the URL.
func u05FilterValues(filters string) []string {
	values := []string{}
	for _, value := range strings.Split(filters, ",") {
		value = strings.TrimSpace(value)
		if value != "" {
			values = append(values, value)
		}
	}

	return values
}

// u05Deployments is the history of App\Livewire\Project\Application\Deployment\Index.
func u05Deployments(ctx context.Context, application *models.Application, query u05DeploymentsQuery) (u05DeploymentList, error) {
	filters := u05FilterValues(query.Filters)
	pullRequestID := u05PullRequestID(query.PullRequestID)
	base := u05DeploymentQuery(application, query.Search, filters, pullRequestID)

	count, err := base.Count(ctx)
	if err != nil {
		return u05DeploymentList{}, fmt.Errorf("count the deployments of application %d: %w", application.ID, err)
	}

	lastPage := 1
	if count > 0 {
		lastPage = (count + query.PerPage - 1) / query.PerPage
	}
	page := query.Page
	if page > lastPage {
		page = lastPage
	}
	if page < 1 {
		page = 1
	}
	skip := (page - 1) * query.PerPage

	order := db.Desc
	if query.Sort == "oldest" {
		order = db.Asc
	}
	deployments, err := base.
		OrderByDirection("created_at", order).
		OrderByDirection("id", order).
		Offset(skip).
		Limit(query.PerPage).
		Get(ctx)
	if err != nil {
		return u05DeploymentList{}, fmt.Errorf("list the deployments of application %d: %w", application.ID, err)
	}

	rows := make([]u05DeploymentRow, 0, len(deployments))
	for index := range deployments {
		rows = append(rows, u05DeploymentRowOf(application, &deployments[index]))
	}

	list := u05DeploymentList{
		Rows:          rows,
		Count:         count,
		Page:          page,
		LastPage:      lastPage,
		PerPage:       query.PerPage,
		HasPrev:       page > 1,
		Search:        query.Search,
		Filters:       filters,
		PullRequestID: pullRequestID,
		Sort:          query.Sort,
	}
	if count > 0 {
		list.FirstRow = skip + 1
		list.LastRow = min(skip+len(rows), count)
	}
	statuses, err := u05StatusOptions(ctx, application.ID)
	if err != nil {
		return u05DeploymentList{}, err
	}
	sources, err := u05SourceOptions(ctx, application.ID)
	if err != nil {
		return u05DeploymentList{}, err
	}
	servers, err := u05ServerOptions(ctx, application.ID)
	if err != nil {
		return u05DeploymentList{}, err
	}
	pullRequests, err := u05PullRequestOptions(ctx, application)
	if err != nil {
		return u05DeploymentList{}, err
	}
	list.Statuses = statuses
	list.Sources = sources
	list.Servers = servers
	list.PullRequests = pullRequests

	return list, nil
}

// u05DeploymentQuery applies the search and the filters of the toolbar, as
// Application::deployments() does.
func u05DeploymentQuery(application *models.Application, search string, filters []string, pullRequestID *int32) *model.Builder[models.ApplicationDeploymentQueue] {
	query := model.Query[models.ApplicationDeploymentQueue]().WhereEq("application_id", fmt.Sprint(application.ID))
	if pullRequestID != nil {
		query = query.WhereEq("pull_request_id", *pullRequestID)
	}
	if search != "" {
		normalized := strings.ToLower(search)
		pattern := "%" + search + "%"
		query = query.WhereGroup(func(q *model.Builder[models.ApplicationDeploymentQueue]) *model.Builder[models.ApplicationDeploymentQueue] {
			group := q.WhereLike("deployment_uuid", pattern, false).
				OrWhereLike("commit", pattern, false).
				OrWhereLike("commit_message", pattern, false).
				OrWhereLike("server_name", pattern, false).
				OrWhereLike("status", pattern, false)
			aliases := map[string]string{
				"success":     string(models.DeploymentFinished),
				"in progress": string(models.DeploymentInProgress),
				"cancelled":   string(models.DeploymentCancelledByUser),
			}
			if status, ok := aliases[normalized]; ok {
				group = group.OrWhereEq("status", status)
			}
			if isDigits(search) && search != "0" {
				group = group.OrWhereEq("pull_request_id", search)
			}
			switch normalized {
			case "pull request", "pull requests", "pr":
				group = group.OrWhereGt("pull_request_id", 0)
			case "webhook", "webhooks":
				group = group.OrWhereEq("is_webhook", true)
			case "rollback", "rollbacks":
				group = group.OrWhereEq("rollback", true)
			case "api":
				group = group.OrWhereEq("is_api", true)
			case "mcp":
				group = group.OrWhereEq("is_mcp", true)
			case "manual":
				group = group.OrWhereGroup(func(q *model.Builder[models.ApplicationDeploymentQueue]) *model.Builder[models.ApplicationDeploymentQueue] {
					return q.WhereLe("pull_request_id", 0).
						WhereEq("is_webhook", false).
						WhereEq("rollback", false).
						WhereEq("is_api", false).
						WhereEq("is_mcp", false)
				})
			}

			return group
		})
	}

	statuses := []string{}
	sources := []string{}
	servers := []int64{}
	for _, filter := range filters {
		switch {
		case strings.HasPrefix(filter, "status:"):
			statuses = append(statuses, strings.TrimPrefix(filter, "status:"))
		case strings.HasPrefix(filter, "source:"):
			sources = append(sources, strings.TrimPrefix(filter, "source:"))
		case strings.HasPrefix(filter, "server:"):
			value := strings.TrimPrefix(filter, "server:")
			if isDigits(value) {
				servers = append(servers, int64(parseDigits(value)))
			}
		}
	}
	if len(statuses) > 0 {
		query = query.WhereIn("status", statuses)
	}
	if len(sources) > 0 {
		query = query.WhereGroup(func(q *model.Builder[models.ApplicationDeploymentQueue]) *model.Builder[models.ApplicationDeploymentQueue] {
			for _, source := range sources {
				switch source {
				case "pull-request":
					q = q.OrWhereGt("pull_request_id", 0)
				case "webhook":
					q = q.OrWhereGroup(func(inner *model.Builder[models.ApplicationDeploymentQueue]) *model.Builder[models.ApplicationDeploymentQueue] {
						return inner.WhereLe("pull_request_id", 0).WhereEq("is_webhook", true)
					})
				case "rollback":
					q = q.OrWhereGroup(func(inner *model.Builder[models.ApplicationDeploymentQueue]) *model.Builder[models.ApplicationDeploymentQueue] {
						return inner.WhereLe("pull_request_id", 0).WhereEq("is_webhook", false).WhereEq("rollback", true)
					})
				case "api":
					q = q.OrWhereGroup(func(inner *model.Builder[models.ApplicationDeploymentQueue]) *model.Builder[models.ApplicationDeploymentQueue] {
						return inner.WhereLe("pull_request_id", 0).WhereEq("is_webhook", false).WhereEq("rollback", false).WhereEq("is_api", true)
					})
				case "mcp":
					q = q.OrWhereGroup(func(inner *model.Builder[models.ApplicationDeploymentQueue]) *model.Builder[models.ApplicationDeploymentQueue] {
						return inner.WhereLe("pull_request_id", 0).WhereEq("is_webhook", false).WhereEq("rollback", false).WhereEq("is_mcp", true)
					})
				case "manual":
					q = q.OrWhereGroup(func(inner *model.Builder[models.ApplicationDeploymentQueue]) *model.Builder[models.ApplicationDeploymentQueue] {
						return inner.WhereLe("pull_request_id", 0).WhereEq("is_webhook", false).WhereEq("rollback", false).WhereEq("is_api", false).WhereEq("is_mcp", false)
					})
				default:
					q = q.OrWhereEq("id", -1)
				}
			}

			return q
		})
	}
	if len(servers) > 0 {
		query = query.WhereIn("server_id", servers)
	}

	return query
}

func parseDigits(value string) int64 {
	var number int64
	for _, digit := range value {
		number = number*10 + int64(digit-'0')
	}

	return number
}

// u05DeploymentRowOf is the display row of one deployment, as the history blade
// builds it.
func u05DeploymentRowOf(application *models.Application, deployment *models.ApplicationDeploymentQueue) u05DeploymentRow {
	status := string(deployment.Status)
	label, kind := u05DeploymentStatus(status)
	if deployment.IsImageScanBlocked() {
		label = "Blocked"
		kind = "error"
	}
	sourceLabel, sourceKey := u05DeploymentSource(deployment)

	commit := deployment.Commit
	commitShort := commit
	if len(commitShort) > 7 {
		commitShort = commitShort[:7]
	}
	message := ""
	if deployment.CommitMessage != nil {
		message = strings.TrimSpace(strings.Split(*deployment.CommitMessage, "\n")[0])
	}
	serverName := ""
	if deployment.ServerName != nil {
		serverName = *deployment.ServerName
	}

	duration := "-"
	switch deployment.Status {
	case models.DeploymentQueued:
		duration = "Waiting"
	case models.DeploymentInProgress:
		duration = u05Duration(deployment.CreatedAt, nil)
	default:
		if deployment.FinishedAt != nil {
			duration = u05Duration(deployment.CreatedAt, deployment.FinishedAt)
		}
	}

	return u05DeploymentRow{
		UUID:               deployment.DeploymentUUID,
		Status:             status,
		StatusLabel:        label,
		StatusType:         kind,
		IsImageScanBlocked: deployment.IsImageScanBlocked(),
		SourceLabel:        sourceLabel,
		SourceKey:          sourceKey,
		Commit:             commit,
		CommitShort:        commitShort,
		CommitMessage:      message,
		CommitURL:          u05CommitURL(application, commit),
		ServerID:           deployment.ServerID,
		ServerName:         serverName,
		PullRequestID:      deployment.PullRequestID,
		CreatedAt:          deployment.CreatedAt,
		FinishedAt:         deployment.FinishedAt,
		Duration:           duration,
		IsWebhook:          deployment.IsWebhook,
		IsAPI:              deployment.IsAPI,
		IsMcp:              deployment.IsMcp,
		Rollback:           deployment.Rollback,
	}
}

// u05DeploymentStatus is the label and the badge type of a stored status.
func u05DeploymentStatus(status string) (string, string) {
	switch status {
	case string(models.DeploymentFinished):
		return "Success", "success"
	case string(models.DeploymentInProgress):
		return "In progress", "warning"
	case string(models.DeploymentQueued):
		return "Queued", "warning"
	case string(models.DeploymentFailed):
		return "Failed", "error"
	case string(models.DeploymentCancelledByUser):
		return "Cancelled", "neutral"
	case string(models.DeploymentSkipped):
		return "Skipped", "neutral"
	}
	if status == "" {
		return "Unknown", "neutral"
	}

	words := strings.Split(strings.NewReplacer("-", " ", "_", " ").Replace(status), " ")
	for index, word := range words {
		if word == "" {
			continue
		}
		words[index] = strings.ToUpper(word[:1]) + word[1:]
	}

	return strings.Join(words, " "), "neutral"
}

// u05DeploymentSource is the source cell of a deployment.
func u05DeploymentSource(deployment *models.ApplicationDeploymentQueue) (string, string) {
	switch {
	case deployment.IsWebhook && deployment.PullRequestID > 0:
		return fmt.Sprintf("Webhook · PR #%d", deployment.PullRequestID), "pull-request"
	case deployment.IsWebhook:
		return "Webhook", "webhook"
	case deployment.PullRequestID > 0:
		return fmt.Sprintf("Pull request #%d", deployment.PullRequestID), "pull-request"
	case deployment.Rollback:
		return "Rollback", "rollback"
	case deployment.IsMcp:
		return "MCP", "mcp"
	case deployment.IsAPI:
		return "API", "api"
	default:
		return "Manual", "manual"
	}
}

// u05Duration is calculateDuration(): days, hours, minutes, and seconds between
// two times.
func u05Duration(start, end *time.Time) string {
	if start == nil || end == nil {
		return "-"
	}
	if end.Before(*start) {
		start, end = end, start
	}
	total := end.Sub(*start)
	days := int(total / (24 * time.Hour))
	total -= time.Duration(days) * 24 * time.Hour
	hours := int(total / time.Hour)
	total -= time.Duration(hours) * time.Hour
	minutes := int(total / time.Minute)
	seconds := int((total - time.Duration(minutes)*time.Minute) / time.Second)
	switch {
	case days > 0:
		return fmt.Sprintf("%dd %02dh %02dm %02ds", days, hours, minutes, seconds)
	case hours > 0:
		return fmt.Sprintf("%02dh %02dm %02ds", hours, minutes, seconds)
	default:
		return fmt.Sprintf("%02dm %02ds", minutes, seconds)
	}
}

// u05StatusOptions lists the statuses that the application's deployments have.
func u05StatusOptions(ctx context.Context, applicationID int64) ([]u05Option, error) {
	present, err := db.Table("application_deployment_queues").
		WhereEq("application_id", fmt.Sprint(applicationID)).
		Distinct().
		Pluck[string](ctx, "status")
	if err != nil {
		return nil, fmt.Errorf("list the deployment statuses of application %d: %w", applicationID, err)
	}
	seen := map[string]bool{}
	for _, status := range present {
		seen[status] = true
	}
	labels := []struct {
		status string
		label  string
	}{
		{string(models.DeploymentFinished), "Success"},
		{string(models.DeploymentFailed), "Failed"},
		{string(models.DeploymentInProgress), "In progress"},
		{string(models.DeploymentQueued), "Queued"},
		{string(models.DeploymentCancelledByUser), "Cancelled"},
		{string(models.DeploymentSkipped), "Skipped"},
	}
	options := []u05Option{}
	for _, entry := range labels {
		if seen[entry.status] {
			options = append(options, u05Option{Value: "status:" + entry.status, Label: entry.label})
		}
	}

	return options, nil
}

// u05SourceOptions lists the sources that the application's deployments have.
func u05SourceOptions(ctx context.Context, applicationID int64) ([]u05Option, error) {
	type sourceRow struct {
		SourceKey string `db:"source_key"`
	}
	rows, err := db.Table("application_deployment_queues").
		WhereEq("application_id", fmt.Sprint(applicationID)).
		SelectRaw(`
			CASE
				WHEN pull_request_id > 0 THEN 'pull-request'
				WHEN is_webhook THEN 'webhook'
				WHEN rollback THEN 'rollback'
				WHEN is_mcp THEN 'mcp'
				WHEN is_api THEN 'api'
				ELSE 'manual'
			END AS source_key`).
		Distinct().
		Get[sourceRow](ctx)
	if err != nil {
		return nil, fmt.Errorf("list the deployment sources of application %d: %w", applicationID, err)
	}
	seen := map[string]bool{}
	for _, row := range rows {
		seen[row.SourceKey] = true
	}
	labels := []struct {
		source string
		label  string
	}{
		{"manual", "Manual"},
		{"pull-request", "Pull requests"},
		{"webhook", "Webhooks"},
		{"api", "API"},
		{"mcp", "MCP"},
		{"rollback", "Rollbacks"},
	}
	options := []u05Option{}
	for _, entry := range labels {
		if seen[entry.source] {
			options = append(options, u05Option{Value: "source:" + entry.source, Label: entry.label})
		}
	}

	return options, nil
}

// u05ServerOptions lists the servers that ran the application's deployments.
func u05ServerOptions(ctx context.Context, applicationID int64) ([]u05Option, error) {
	type serverRow struct {
		ServerID   int32   `db:"server_id"`
		ServerName *string `db:"server_name"`
	}
	rows, err := db.Table("application_deployment_queues").
		WhereEq("application_id", fmt.Sprint(applicationID)).
		WhereNotNull("server_id").
		Select("server_id", "server_name").
		Distinct().
		OrderBy("server_name").
		Get[serverRow](ctx)
	if err != nil {
		return nil, fmt.Errorf("list the deployment servers of application %d: %w", applicationID, err)
	}
	options := []u05Option{}
	seen := map[int32]bool{}
	for _, row := range rows {
		if seen[row.ServerID] {
			continue
		}
		seen[row.ServerID] = true
		label := fmt.Sprintf("Server #%d", row.ServerID)
		if row.ServerName != nil && *row.ServerName != "" {
			label = *row.ServerName
		}
		options = append(options, u05Option{Value: fmt.Sprintf("server:%d", row.ServerID), Label: label})
	}

	return options, nil
}

// u05PullRequestOptions lists every pull request that the application deployed
// or configured, newest number first.
func u05PullRequestOptions(ctx context.Context, application *models.Application) ([]u05Option, error) {
	ids := []int64{}
	deployments, err := db.Table("application_deployment_queues").
		WhereEq("application_id", fmt.Sprint(application.ID)).
		WhereGt("pull_request_id", 0).
		Distinct().
		Pluck[int32](ctx, "pull_request_id")
	if err != nil {
		return nil, fmt.Errorf("list the pull requests of application %d: %w", application.ID, err)
	}
	for _, id := range deployments {
		ids = append(ids, int64(id))
	}
	previews, err := model.Query[models.ApplicationPreview]().
		WhereEq("application_id", application.ID).
		WhereNull("deleted_at").
		Pluck[int32](ctx, "pull_request_id")
	if err != nil {
		return nil, fmt.Errorf("list the previews of application %d: %w", application.ID, err)
	}
	seen := map[int64]bool{}
	for _, id := range previews {
		ids = append(ids, int64(id))
	}
	unique := []int64{}
	for _, id := range ids {
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		unique = append(unique, id)
	}
	for left := 0; left < len(unique); left++ {
		for right := left + 1; right < len(unique); right++ {
			if unique[right] > unique[left] {
				unique[left], unique[right] = unique[right], unique[left]
			}
		}
	}

	options := make([]u05Option, 0, len(unique)+1)
	options = append(options, u05Option{Value: "", Label: "All deployments"})
	for _, id := range unique {
		options = append(options, u05Option{Value: fmt.Sprint(id), Label: fmt.Sprintf("Pull request #%d", id)})
	}

	return options, nil
}

// u05CommitURL is Application::gitCommitLink() for a repository stored as a
// URL. A repository in owner/name form has no web URL without the Git source
// row, so the commit is not linked.
func u05CommitURL(application *models.Application, commit string) *string {
	if !u05CommitPattern.MatchString(commit) {
		return nil
	}
	repository := strings.TrimSpace(application.GitRepository)
	if !strings.HasPrefix(repository, "http://") && !strings.HasPrefix(repository, "https://") {
		return nil
	}
	repository = strings.TrimSuffix(repository, ".git")
	path := "/commit/"
	if strings.Contains(repository, "bitbucket") {
		path = "/commits/"
	}
	url := repository + path + commit

	return &url
}

// u05LogLine is one displayed line of a deployment log.
type u05LogLine struct {
	Line      string `json:"line"`
	Timestamp string `json:"timestamp"`
	Stderr    bool   `json:"stderr"`
	Hidden    bool   `json:"hidden"`
	Command   bool   `json:"command"`
}

// u05DecodeLogs is decode_remote_command_output(): the stored entries become
// display lines, with the debug lines only for a caller who may see them.
func u05DecodeLogs(ctx context.Context, application *models.Application, deployment *models.ApplicationDeploymentQueue, includeHidden bool) ([]u05LogLine, error) {
	if deployment.Logs == nil || strings.TrimSpace(*deployment.Logs) == "" {
		return []u05LogLine{}, nil
	}
	var entries []map[string]any
	if err := json.Unmarshal([]byte(*deployment.Logs), &entries); err != nil {
		return []u05LogLine{}, nil
	}
	timezone := "UTC"
	if server, err := application.DestinationServer(ctx); err == nil && server != nil && server.Settings != nil && server.Settings.ServerTimezone != "" {
		if _, err := time.LoadLocation(server.Settings.ServerTimezone); err == nil {
			timezone = server.Settings.ServerTimezone
		}
	}

	lines := make([]u05LogLine, 0, len(entries))
	seen := map[string]bool{}
	for _, entry := range u05SortLogEntries(entries) {
		hidden, _ := entry["hidden"].(bool)
		if hidden && !includeHidden {
			continue
		}
		stderr := entry["type"] == "stderr"
		timestamp := u05LogTimestamp(entry["timestamp"], timezone)
		command, hasCommand := entry["command"].(string)
		batch := fmt.Sprint(entry["batch"])
		if hasCommand && command != "" {
			key := command + "\x00" + batch
			if !seen[key] {
				seen[key] = true
				lines = append(lines, u05LogLine{Line: command, Timestamp: timestamp, Stderr: stderr, Hidden: hidden, Command: true})
			}
		}
		output, _ := entry["output"].(string)
		for _, line := range strings.Split(output, "\n") {
			lines = append(lines, u05LogLine{Line: line, Timestamp: timestamp, Stderr: stderr, Hidden: hidden})
		}
	}

	return lines, nil
}

// u05SortLogEntries orders the stored entries by their order key.
func u05SortLogEntries(entries []map[string]any) []map[string]any {
	ordered := make([]map[string]any, len(entries))
	copy(ordered, entries)
	for left := 0; left < len(ordered); left++ {
		for right := left + 1; right < len(ordered); right++ {
			if u05EntryOrder(ordered[right]) < u05EntryOrder(ordered[left]) {
				ordered[left], ordered[right] = ordered[right], ordered[left]
			}
		}
	}

	return ordered
}

func u05EntryOrder(entry map[string]any) float64 {
	switch order := entry["order"].(type) {
	case float64:
		return order
	case int:
		return float64(order)
	case string:
		var number float64
		_, err := fmt.Sscanf(order, "%f", &number)
		if err == nil {
			return number
		}
	}

	return 0
}

// u05LogTimestamp formats the stored timestamp in the timezone of the server.
func u05LogTimestamp(value any, timezone string) string {
	text, _ := value.(string)
	if text == "" {
		return ""
	}
	parsed, err := time.Parse(time.RFC3339Nano, text)
	if err != nil {
		parsed, err = time.Parse("2006-01-02 15:04:05", text)
	}
	if err != nil {
		return text
	}
	location, err := time.LoadLocation(timezone)
	if err != nil {
		location = time.UTC
	}

	return parsed.In(location).Format("2006-Jan-02 15:04:05")
}

// u05RedactLogs hides the secrets of the application and turns a private key
// block into one redacted line.
func u05RedactLogs(ctx context.Context, application *models.Application, deployment *models.ApplicationDeploymentQueue, lines []u05LogLine) ([]u05LogLine, error) {
	secrets, err := u05LogSecrets(ctx, application, deployment.PullRequestID > 0)
	if err != nil {
		return nil, err
	}
	redacted := make([]u05LogLine, 0, len(lines))
	insidePrivateKey := false
	for _, line := range lines {
		text := line.Line
		if insidePrivateKey {
			match := u05PrivateKeyEnd.FindStringIndex(text)
			if match == nil {
				continue
			}
			insidePrivateKey = false
			text = text[match[1]:]
			if strings.TrimSpace(text) == "" {
				continue
			}
		}
		if match := u05PrivateKeyBegin.FindStringIndex(text); match != nil {
			insidePrivateKey = true
			text = text[:match[0]] + scheduledjobs.Redacted
		}
		line.Line = secrets.Redact(text)
		redacted = append(redacted, line)
	}

	return redacted, nil
}

// u05LogSecrets are the values that a deployment log hides: the environment
// variables that the application locks or hides in logs, the resolved shared
// values, and its Git HTTPS password.
func u05LogSecrets(ctx context.Context, application *models.Application, includePreview bool) (scheduledjobs.Secrets, error) {
	secrets := scheduledjobs.Secrets{}
	if application.GitHTTPSPassword != nil && application.GitHTTPSPassword.Value != "" {
		secrets.Locked = append(secrets.Locked, application.GitHTTPSPassword.Value)
		if application.GitHTTPSUsername != nil {
			basic := base64.StdEncoding.EncodeToString([]byte(*application.GitHTTPSUsername + ":" + application.GitHTTPSPassword.Value))
			secrets.Locked = append(secrets.Locked, basic)
		}
	}
	variables, err := model.Query[models.EnvironmentVariable]().
		WhereEq("resourceable_type", models.ApplicationMorphName).
		WhereEq("resourceable_id", application.ID).
		Get(ctx)
	if err != nil {
		return secrets, fmt.Errorf("load the environment variables of application %d: %w", application.ID, err)
	}
	if len(variables) == 0 {
		return secrets, nil
	}
	scope := models.SharedVariableScope{
		EnvironmentID: application.EnvironmentID,
		ProjectID:     application.EnvironmentID,
		TeamID:        application.EnvironmentID,
	}
	if application.Environment != nil {
		scope.ProjectID = application.Environment.ProjectID
	}
	if application.Environment != nil && application.Environment.Project != nil {
		scope.TeamID = application.Environment.Project.TeamID
	}
	if application.DestinationID != nil {
		if server, err := application.DestinationServer(ctx); err == nil && server != nil {
			id := server.ID
			scope.ServerID = &id
		}
	}
	redactAll := application.RedactsAllEnvValuesInLogs()
	for index := range variables {
		variable := &variables[index]
		if variable.IsPreview && !includePreview {
			continue
		}
		value, err := variable.RealValue(ctx, scope, true)
		if err != nil {
			return secrets, err
		}
		if strings.TrimSpace(value) == "" {
			continue
		}
		if variable.IsShownOnce {
			secrets.Locked = append(secrets.Locked, value)
		} else if redactAll {
			secrets.Known = append(secrets.Known, value)
		}
	}

	return secrets, nil
}

// u05AllLogsText is downloadAllLogs(): every line, the debug ones included.
func u05AllLogsText(lines []u05LogLine) string {
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		text := strings.TrimSpace(line.Line)
		if line.Command {
			text = "[CMD]: " + text
		}
		prefix := ""
		if line.Hidden {
			prefix = "[DEBUG] "
		}
		out = append(out, line.Timestamp+" "+prefix+text)
	}

	return strings.Join(out, "\n")
}

// u05QueueOptions are the admission fields of u05QueueDeployment.
type u05QueueOptions struct {
	DeploymentUUID      string
	PullRequestID       int32
	Commit              string
	ForceRebuild        bool
	Rollback            bool
	GitType             *string
	DockerRegistryTag   *string
	ScanGateBypassedBy  *int64
	ScanGatePinnedImage *string
	// Server, Destination and OnlyThisServer are the server, destination
	// and only_this_server arguments of queue_application_deployment(). Nil
	// means the main server and destination of the application.
	Server         *models.Server
	Destination    *models.StandaloneDocker
	OnlyThisServer bool
}

// u05QueueDeployment admits one deployment of the page, like
// queue_application_deployment(). The deploy API's helper A09QueueApplication
// has no rollback or image scan gate field, so the UI queues its own row.
func u05QueueDeployment(ctx context.Context, application *models.Application, options u05QueueOptions) (string, error) {
	commit := strings.TrimSpace(options.Commit)
	if commit == "" {
		commit = strings.TrimSpace(application.GitCommitSha)
	}
	if commit == "" {
		commit = "HEAD"
	}
	if commit != "HEAD" && (!u05GitRef.MatchString(commit) || strings.HasPrefix(commit, "-")) {
		return "", fmt.Errorf("invalid deployment commit %q", commit)
	}
	server := options.Server
	if server == nil {
		var err error
		server, err = application.DestinationServer(ctx)
		if err != nil {
			return "", err
		}
	}
	if server == nil {
		return "", fmt.Errorf("application %s has no destination server", application.UUID)
	}
	if application.Environment == nil || application.Environment.Project == nil {
		loaded, err := model.Query[models.Application]().With("environment.project").WhereEq("id", application.ID).First(ctx)
		if err != nil {
			return "", fmt.Errorf("load the place of application %d: %w", application.ID, err)
		}
		application = &loaded
	}

	deploymentURL := ""
	if application.Environment != nil && application.Environment.Project != nil {
		deploymentURL = "/project/" + application.Environment.Project.UUID +
			"/environment/" + application.Environment.UUID +
			"/application/" + application.UUID +
			"/deployment/" + options.DeploymentUUID
	}
	applicationID := fmt.Sprint(application.ID)
	result := ""
	started := false
	startedID := int64(0)

	err := db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := model.Query[models.Application]().WhereEq("id", application.ID).LockForUpdate().First(ctx); err != nil && !db.IsNotFound(err) {
			return fmt.Errorf("lock application %d: %w", application.ID, err)
		}
		if _, err := model.Query[models.Server]().WhereEq("id", server.ID).LockForUpdate().First(ctx); err != nil && !db.IsNotFound(err) {
			return fmt.Errorf("lock server %d: %w", server.ID, err)
		}
		limit := 25
		if server.Settings != nil && server.Settings.DeploymentQueueLimit > 0 {
			limit = int(server.Settings.DeploymentQueueLimit)
		}
		queued, err := model.Query[models.ApplicationDeploymentQueue]().
			WhereEq("server_id", server.ID).
			WhereEq("status", string(models.DeploymentQueued)).
			Count(ctx)
		if err != nil {
			return fmt.Errorf("count the queued deployments of server %d: %w", server.ID, err)
		}
		if queued >= limit {
			result = "queue_full"

			return nil
		}

		existingQuery := model.Query[models.ApplicationDeploymentQueue]().
			WhereEq("application_id", applicationID).
			WhereEq("commit", commit).
			WhereEq("pull_request_id", options.PullRequestID).
			WhereIn("status", []string{string(models.DeploymentQueued), string(models.DeploymentInProgress)})
		if options.DockerRegistryTag == nil {
			existingQuery = existingQuery.WhereNull("docker_registry_image_tag")
		} else {
			existingQuery = existingQuery.WhereEq("docker_registry_image_tag", *options.DockerRegistryTag)
		}
		existing, err := existingQuery.First(ctx)
		if err != nil && !db.IsNotFound(err) {
			return fmt.Errorf("look for a queued deployment of application %d: %w", application.ID, err)
		}
		if err == nil && !options.ForceRebuild {
			result = "skipped:" + existing.DeploymentUUID

			return nil
		}

		serverID := int32(server.ID)
		destinationID := ""
		if application.DestinationID != nil {
			destinationID = fmt.Sprint(*application.DestinationID)
		}
		if options.Destination != nil {
			destinationID = fmt.Sprint(options.Destination.ID)
		}
		row := models.ApplicationDeploymentQueue{
			ApplicationID:          applicationID,
			DeploymentUUID:         options.DeploymentUUID,
			PullRequestID:          options.PullRequestID,
			Commit:                 commit,
			Status:                 models.DeploymentQueued,
			ForceRebuild:           options.ForceRebuild,
			Rollback:               options.Rollback,
			ServerID:               &serverID,
			ApplicationName:        u04StringPointer(application.Name),
			ServerName:             u04StringPointer(server.Name),
			GitType:                options.GitType,
			DockerRegistryImageTag: options.DockerRegistryTag,
			ScanGateBypassedBy:     options.ScanGateBypassedBy,
			OnlyThisServer:         options.OnlyThisServer,
		}
		if deploymentURL != "" {
			row.DeploymentURL = &deploymentURL
		}
		if destinationID != "" {
			row.DestinationID = &destinationID
		}
		if options.ScanGatePinnedImage != nil {
			gate := db.NewJSON(map[string]any{"repo_digest": *options.ScanGatePinnedImage})
			row.ScanGateResult = &gate
		}
		if err := model.Create(ctx, &row); err != nil {
			return fmt.Errorf("queue the deployment of application %d: %w", application.ID, err)
		}
		if deployengine.E01DIsNextQueuable(ctx, &row, server) {
			if _, err := model.Query[models.ApplicationDeploymentQueue]().
				WhereEq("id", row.ID).
				WhereEq("status", string(models.DeploymentQueued)).
				Update(ctx, db.Values{"status": string(models.DeploymentInProgress)}); err != nil {
				return fmt.Errorf("start deployment %s: %w", row.DeploymentUUID, err)
			}
			started = true
			startedID = row.ID
		}
		result = "queued"

		return nil
	})
	if err != nil {
		return "", err
	}
	if started {
		if err := jobs.E01BQueueDeploymentJob(ctx, startedID); err != nil {
			return "", err
		}
	}

	return result, nil
}

// u05NewID is new_public_id(): 24 lower-case random characters.
func u05NewID() (string, error) {
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	buffer := make([]byte, 24)
	if _, err := rand.Read(buffer); err != nil {
		return "", fmt.Errorf("generate a public id: %w", err)
	}
	for index := range buffer {
		buffer[index] = alphabet[int(buffer[index])%len(alphabet)]
	}

	return string(buffer), nil
}

// u05DeploymentOf loads one deployment of the application.
func u05DeploymentOf(r *web.Request, page *u05Page) (*models.ApplicationDeploymentQueue, *web.Response) {
	deployment, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("deployment_uuid", r.PathValue("deployment_uuid")).
		WhereEq("application_id", fmt.Sprint(page.Application.ID)).
		First(r)
	if db.IsNotFound(err) {
		return nil, web.Redirect(page.Base() + "/deployment")
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("load deployment %q: %w", r.PathValue("deployment_uuid"), err))
	}

	return &deployment, nil
}

// u05IsDone reports whether the deployment no longer runs, the value that
// stops the log poll.
func u05IsDone(deployment *models.ApplicationDeploymentQueue) bool {
	switch deployment.Status {
	case models.DeploymentFinished, models.DeploymentFailed, models.DeploymentSkipped:
		return true
	}

	return false
}

// u05ErrNotFound reports whether err is a missing row.
func u05ErrNotFound(err error) bool {
	var missing *db.NotFoundError

	return errors.As(err, &missing)
}
