package servers

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"app/internal/githubrunner"
	"app/internal/serverops"
	"app/jobs"
	"app/models"
)

// U15b's GitHub runner page: App\Livewire\Server\GithubRunners,
// GithubRunnerExecutions and SysboxStatus.

var (
	u15bDockerImageName = regexp.MustCompile(`^(?:[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*(?:/[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*)*)$`)
	u15bDockerTag       = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)
	u15bCPULimit        = regexp.MustCompile(`^\d+(\.\d+)?$`)
	u15bMemoryLimit     = regexp.MustCompile(`(?i)^\d+[bkmg]?$`)
	u15bRunnerLabel     = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,99}$`)
)

// u15bReservedRunnerLabels cannot select a Coolify runner on their own.
var u15bReservedRunnerLabels = map[string]bool{
	"self-hosted": true, "linux": true, "x64": true, "arm64": true, "arm": true, "windows": true, "macos": true,
}

// U15bGithubAppView is one organization App of the picker.
type U15bGithubAppView struct {
	ID           int64    `json:"id"`
	UUID         string   `json:"uuid"`
	Name         string   `json:"name"`
	Organization string   `json:"organization"`
	Missing      []string `json:"missing"`
	Permissions  string   `json:"permissionsPath"`
}

// U15bRunnerConfigView is the saved runner configuration.
type U15bRunnerConfigView struct {
	GithubAppID         int64  `json:"githubAppId"`
	Labels              string `json:"labels"`
	MaxRunners          int32  `json:"maxRunners"`
	DockerMode          string `json:"dockerMode"`
	RunnerImage         string `json:"runnerImage"`
	CPULimit            string `json:"cpuLimit"`
	MemoryLimit         string `json:"memoryLimit"`
	CapacityWaitTimeout int32  `json:"capacityWaitTimeout"`
	IdleTimeout         int32  `json:"idleTimeout"`
	JobTimeout          int32  `json:"jobTimeout"`
	IsDedicated         bool   `json:"isDedicated"`
	AllowPullRequests   bool   `json:"allowPullRequests"`
	Enabled             bool   `json:"enabled"`
}

// U15bRunnerExecutionView is one row of the recent runners list.
type U15bRunnerExecutionView struct {
	ID           int64  `json:"id"`
	UUID         string `json:"uuid"`
	Status       string `json:"status"`
	StatusType   string `json:"statusType"`
	Repository   string `json:"repository"`
	Workflow     string `json:"workflow"`
	Job          string `json:"job"`
	Created      string `json:"created"`
	CreatedHuman string `json:"createdHuman"`
	Duration     string `json:"duration"`
	Conclusion   string `json:"conclusion"`
	Error        string `json:"errorMessage"`
	URL          string `json:"url"`
	Active       bool   `json:"active"`
}

// U15GithubRunners answers GET /server/{server_uuid}/github-runners.
func U15GithubRunners(r *web.Request) *web.Response {
	server, failure := u15bPageServer(r)
	if failure != nil {
		return failure
	}
	if failure := u15bRequireView(r, server); failure != nil {
		return failure
	}
	if server.IsLocalhost() {
		return web.Redirect("/server/" + server.UUID)
	}
	canManage, err := u15bCanManage(r, server)
	if err != nil {
		return web.Fail(err)
	}

	apps, err := u15bRunnerApps(r.Context(), server.TeamID)
	if err != nil {
		return web.Fail(err)
	}
	config, err := u15bRunnerConfig(r.Context(), server.ID)
	if err != nil {
		return web.Fail(err)
	}
	executions, err := u15bRunnerExecutions(r.Context(), server, config)
	if err != nil {
		return web.Fail(err)
	}

	configView := u15bRunnerDefaultConfig(apps)
	enabled := false
	if config != nil {
		configView = u15bRunnerConfigView(config)
		enabled = config.Enabled()
	} else {
		configView.Enabled = false
	}

	return inertia.Render("Server/GithubRunners", inertia.Props{
		"server":          u13Summary(server),
		"canManage":       canManage,
		"canBuild":        server.CanBuildApplications(),
		"isBuildServer":   server.IsBuildServer(),
		"apps":            apps,
		"config":          configView,
		"enabled":         enabled,
		"executions":      executions,
		// Optional, like the lazy SysboxStatus component of PHP: the SSH check runs
		// only when the page asks for it, that is when Docker mode is Sysbox.
		"sysboxInstalled": inertia.Optional(func(ctx context.Context) (bool, error) {
			return u15bSysboxInstalled(ctx, server), nil
		}),
		"defaultImage":    models.DefaultGithubRunnerImage,
		"runLabels":       models.RunnerDefaultLabels,
	})
}

// u15bRunnerApps lists the organization GitHub Apps of the team.
func u15bRunnerApps(ctx context.Context, teamID int64) ([]U15bGithubAppView, error) {
	apps, err := model.Query[models.GithubApp]().
		WhereEq("team_id", teamID).
		WhereNotNull("app_id").
		WhereNotNull("installation_id").
		WhereNotNull("organization").
		Where("organization", "!=", "").
		OrderBy("name").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the GitHub Apps of team %d: %w", teamID, err)
	}
	views := make([]U15bGithubAppView, 0, len(apps))
	for index := range apps {
		app := &apps[index]
		organization := u15bOptionalText(app.Organization)
		views = append(views, U15bGithubAppView{
			ID:           app.ID,
			UUID:         app.UUID,
			Name:         app.Name,
			Organization: organization,
			Missing:      app.MissingRunnerRequirements(),
			Permissions:  u15bPermissionsPath(app),
		})
	}

	return views, nil
}

// u15bPermissionsPath is getPermissionsPath().
func u15bPermissionsPath(app *models.GithubApp) string {
	name := url.PathEscape(u15bKebab(app.Name))
	organization := u15bOptionalText(app.Organization)
	base := strings.TrimSuffix(app.HTMLURL, "/")
	if organization != "" {
		return base + "/organizations/" + url.PathEscape(organization) + "/settings/apps/" + name + "/permissions"
	}

	return base + "/settings/apps/" + name + "/permissions"
}

// u15bKebab is Str::kebab().
func u15bKebab(value string) string {
	lower := strings.ToLower(strings.TrimSpace(value))
	lower = strings.NewReplacer(" ", "-", "_", "-").Replace(lower)

	return lower
}

// u15bRunnerConfig reads the config of the server.
func u15bRunnerConfig(ctx context.Context, serverID int64) (*models.GithubRunnerConfig, error) {
	config, err := model.Query[models.GithubRunnerConfig]().WhereEq("server_id", serverID).First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return nil, nil
		}

		return nil, fmt.Errorf("load the runner config of server %d: %w", serverID, err)
	}

	return &config, nil
}

// u15bRunnerDefaultConfig is the form of a server without a saved config.
func u15bRunnerDefaultConfig(apps []U15bGithubAppView) U15bRunnerConfigView {
	config := U15bRunnerConfigView{
		Labels:              "coolify",
		MaxRunners:          2,
		DockerMode:          string(models.RunnerDockerNone),
		CapacityWaitTimeout: 60,
		IdleTimeout:         10,
		JobTimeout:          360,
	}
	for _, app := range apps {
		config.GithubAppID = app.ID
		if len(app.Missing) == 0 {
			break
		}
	}

	return config
}

// u15bRunnerConfigView reads a saved config into the form.
func u15bRunnerConfigView(config *models.GithubRunnerConfig) U15bRunnerConfigView {
	return U15bRunnerConfigView{
		GithubAppID:         config.GithubAppID,
		Labels:              strings.Join(config.Labels.V, ", "),
		MaxRunners:          config.MaxRunners,
		DockerMode:          string(config.DockerMode),
		RunnerImage:         u15bOptionalText(config.RunnerImage),
		CPULimit:            u15bOptionalText(config.CPULimit),
		MemoryLimit:         u15bOptionalText(config.MemoryLimit),
		CapacityWaitTimeout: config.CapacityWaitTimeout,
		IdleTimeout:         config.IdleTimeout,
		JobTimeout:          config.JobTimeout,
		IsDedicated:         config.IsDedicated,
		AllowPullRequests:   config.AllowPullRequests,
		Enabled:             config.Enabled(),
	}
}

// u15bRunnerExecutions lists the runners of the server and the queued jobs of
// its App, newest first.
func u15bRunnerExecutions(ctx context.Context, server *models.Server, config *models.GithubRunnerConfig) ([]U15bRunnerExecutionView, error) {
	query := model.Query[models.GithubRunnerExecution]().OrderByDesc("id").Limit(25)
	appID := int64(0)
	if config != nil {
		appID = config.GithubAppID
	}
	rows, err := query.WhereGroup(func(q *model.Builder[models.GithubRunnerExecution]) *model.Builder[models.GithubRunnerExecution] {
		q = q.WhereEq("server_id", server.ID)
		if appID != 0 {
			q = q.OrWhereGroup(func(queued *model.Builder[models.GithubRunnerExecution]) *model.Builder[models.GithubRunnerExecution] {
				return queued.WhereNull("server_id").WhereEq("status", models.RunnerQueued).WhereEq("github_app_id", appID)
			})
		}

		return q
	}).Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the runner executions of server %d: %w", server.ID, err)
	}

	views := make([]U15bRunnerExecutionView, 0, len(rows))
	for index := range rows {
		views = append(views, u15bRunnerExecutionView(&rows[index]))
	}

	return views, nil
}

// u15bRunnerExecutionView is one row of the runner list.
func u15bRunnerExecutionView(execution *models.GithubRunnerExecution) U15bRunnerExecutionView {
	view := U15bRunnerExecutionView{
		ID:         execution.ID,
		UUID:       execution.UUID,
		Status:     execution.Status.Label(),
		StatusType: u15bRunnerStatusType(execution),
		Repository: u15bOptionalText(execution.RepositoryFullName),
		Workflow:   u15bOptionalText(execution.WorkflowName),
		Job:        u15bOptionalText(execution.JobName),
		Conclusion: u15bOptionalText(execution.Conclusion),
		Error:      u15bOptionalText(execution.ErrorMessage),
		Active:     execution.IsActive(),
	}
	if execution.CreatedAt != nil {
		view.Created = execution.CreatedAt.UTC().Format(time.RFC3339)
		view.CreatedHuman = u15bRelative(*execution.CreatedAt)
	}
	if execution.StartedAt != nil {
		end := time.Now()
		if execution.CompletedAt != nil {
			end = *execution.CompletedAt
		}
		view.Duration = u15bHumanDuration(end.Sub(*execution.StartedAt))
	}
	if execution.WorkflowJobHTMLURL != nil && strings.HasPrefix(strings.TrimSpace(*execution.WorkflowJobHTMLURL), "https://") {
		view.URL = strings.TrimSpace(*execution.WorkflowJobHTMLURL)
	}

	return view
}

// u15bRunnerStatusType is the badge type of a runner row.
func u15bRunnerStatusType(execution *models.GithubRunnerExecution) string {
	switch execution.Status {
	case models.RunnerCompleted:
		if u15bOptionalText(execution.Conclusion) == "success" {
			return "success"
		}

		return "neutral"
	case models.RunnerFailed, models.RunnerTimedOut:
		return "error"
	case models.RunnerCancelled:
		return "neutral"
	default:
		return "warning"
	}
}

// u15bRelative is diffForHumans() for a past instant.
func u15bRelative(at time.Time) string {
	return u15bHumanDuration(time.Since(at)) + " ago"
}

// u15bHumanDuration renders a duration as "3 minutes" or "1 hour".
func u15bHumanDuration(duration time.Duration) string {
	seconds := int64(duration.Seconds())
	if seconds < 0 {
		seconds = 0
	}
	switch {
	case seconds < 60:
		return u15bCount(seconds, "second")
	case seconds < 3600:
		return u15bCount(seconds/60, "minute")
	case seconds < 86400:
		return u15bCount(seconds/3600, "hour")
	default:
		return u15bCount(seconds/86400, "day")
	}
}

// u15bCount renders "1 minute" or "2 minutes".
func u15bCount(value int64, unit string) string {
	if value == 1 {
		return fmt.Sprintf("1 %s", unit)
	}

	return fmt.Sprintf("%d %ss", value, unit)
}

// U15bRunnerRequest is the runner settings form.
type U15bRunnerRequest struct {
	GithubAppID         int64  `json:"githubAppId"`
	Labels              string `json:"labels"`
	MaxRunners          int32  `json:"maxRunners"`
	DockerMode          string `json:"dockerMode"`
	RunnerImage         string `json:"runnerImage"`
	CPULimit            string `json:"cpuLimit"`
	MemoryLimit         string `json:"memoryLimit"`
	CapacityWaitTimeout int32  `json:"capacityWaitTimeout"`
	IdleTimeout         int32  `json:"idleTimeout"`
	JobTimeout          int32  `json:"jobTimeout"`
	IsDedicated         bool   `json:"isDedicated"`
	AllowPullRequests   bool   `json:"allowPullRequests"`
}

// U15GithubRunnersSave answers POST /server/{server_uuid}/github-runners:
// submit().
func U15GithubRunnersSave(r *web.Request) *web.Response {
	server, failure := u15bPageServer(r)
	if failure != nil {
		return failure
	}
	if failure := u15bRequireManage(r, server); failure != nil {
		return failure
	}
	form, err := r.Validate[U15bRunnerRequest]()
	if err != nil {
		return web.Fail(err)
	}

	return u15bSaveRunner(r, server, form, false)
}

// U15GithubRunnersToggle answers POST /server/{server_uuid}/github-runners/toggle:
// toggleEnabled(). Without a saved config it saves the submitted settings.
func U15GithubRunnersToggle(r *web.Request) *web.Response {
	server, failure := u15bPageServer(r)
	if failure != nil {
		return failure
	}
	if failure := u15bRequireManage(r, server); failure != nil {
		return failure
	}
	config, err := u15bRunnerConfig(r.Context(), server.ID)
	if err != nil {
		return web.Fail(err)
	}
	if config == nil {
		apps, err := u15bRunnerApps(r.Context(), server.TeamID)
		if err != nil {
			return web.Fail(err)
		}
		defaults := u15bRunnerDefaultConfig(apps)

		return u15bSaveRunner(r, server, U15bRunnerRequest{
			GithubAppID:         defaults.GithubAppID,
			Labels:              defaults.Labels,
			MaxRunners:          defaults.MaxRunners,
			DockerMode:          defaults.DockerMode,
			CapacityWaitTimeout: defaults.CapacityWaitTimeout,
			IdleTimeout:         defaults.IdleTimeout,
			JobTimeout:          defaults.JobTimeout,
		}, true)
	}

	if config.Enabled() {
		disabled := false
		if err := models.F14Update(r.Context(), config, db.Values{"is_enabled": disabled}); err != nil {
			return web.Fail(fmt.Errorf("disable the runners of server %d: %w", server.ID, err))
		}
		u15bAudit(r, server, "ui.server.github_runners.disabled", nil)
		idle, err := model.Query[models.GithubRunnerExecution]().
			WhereEq("server_id", server.ID).
			WhereEq("status", models.RunnerIdle).
			Get(r.Context())
		if err != nil {
			return web.Fail(fmt.Errorf("list the idle runners of server %d: %w", server.ID, err))
		}
		message := "Runners were disabled on this server."
		for index := range idle {
			execution := &idle[index]
			if err := execution.Finish(r.Context(), models.RunnerCancelled, &message); err != nil {
				return web.Fail(fmt.Errorf("cancel runner %d: %w", execution.ID, err))
			}
			if _, err := queue.Dispatch(r, jobs.CleanupGithubRunner{ExecutionID: execution.ID}); err != nil {
				return web.Fail(fmt.Errorf("queue the cleanup of runner %d: %w", execution.ID, err))
			}
		}
		u13FlashToast(r, "success", "GitHub runners disabled. Running jobs continue until they finish.")

		return web.Back()
	}

	if !server.CanBuildApplications() {
		u13FlashToast(r, "error", "GitHub Actions runners need a server with the Builds only or Deployments and builds role.")

		return web.Back()
	}
	app, err := u15bRunnerApp(r.Context(), server.TeamID, config.GithubAppID)
	if err != nil {
		return web.Fail(err)
	}
	if app == nil {
		u13FlashToast(r, "error", "Select an organization GitHub App of this team.")

		return web.Back()
	}
	u15bPrepareRunnerGroup(r, app)
	if err := models.F14Update(r.Context(), config, db.Values{"is_enabled": true}); err != nil {
		return web.Fail(fmt.Errorf("enable the runners of server %d: %w", server.ID, err))
	}
	u15bAudit(r, server, "ui.server.github_runners.enabled", nil)
	if err := u15bDispatchQueuedRunners(r.Context(), app.ID); err != nil {
		return web.Fail(fmt.Errorf("queue the runner provision of App %d: %w", app.ID, err))
	}
	u13FlashToast(r, "success", "GitHub runners enabled.")

	return web.Back()
}

// u15bDispatchQueuedRunners starts the queued executions of one App, as
// ProvisionGithubRunnerJob::dispatchQueued() does.
func u15bDispatchQueuedRunners(ctx context.Context, appID int64) error {
	service := &githubrunner.Service{
		Remote: githubrunner.NewSSHRunner(),
		DispatchProvision: func(ctx context.Context, executionID int64, delay time.Duration) error {
			return u15bDispatchRunnerJob(ctx, jobs.ProvisionGithubRunner{ExecutionID: executionID}, delay)
		},
		DispatchCleanup: func(ctx context.Context, executionID int64, delay time.Duration) error {
			return u15bDispatchRunnerJob(ctx, jobs.CleanupGithubRunner{ExecutionID: executionID}, delay)
		},
		DispatchDeregister: func(ctx context.Context, githubAppID, runnerID int64, delay time.Duration) error {
			return u15bDispatchRunnerJob(ctx, jobs.DeregisterGithubRunner{GithubAppID: githubAppID, RunnerID: runnerID}, delay)
		},
	}

	return service.DispatchQueued(ctx, appID)
}

// u15bDispatchRunnerJob queues a runner job, delayed when asked.
func u15bDispatchRunnerJob(ctx context.Context, job any, delay time.Duration) error {
	if delay <= 0 {
		_, err := queue.Dispatch(ctx, job)

		return err
	}
	_, err := queue.Delay(delay).Dispatch(ctx, job)

	return err
}

// u15bSaveRunner validates and stores the runner settings.
func u15bSaveRunner(r *web.Request, server *models.Server, form U15bRunnerRequest, enable bool) *web.Response {
	apps, err := u15bRunnerApps(r.Context(), server.TeamID)
	if err != nil {
		return web.Fail(err)
	}
	appIDs := make([]int64, 0, len(apps))
	for _, app := range apps {
		appIDs = append(appIDs, app.ID)
	}
	errors := validation.Errors{}
	if form.GithubAppID == 0 || !u15bContainsInt64(appIDs, form.GithubAppID) {
		errors.Add("githubAppId", "The selected GitHub App is invalid.")
	}
	if strings.TrimSpace(form.Labels) == "" {
		errors.Add("labels", "The labels field is required.")
	} else if len(form.Labels) > 1000 {
		errors.Add("labels", "The labels field must not be greater than 1000 characters.")
	}
	if form.MaxRunners < 1 || form.MaxRunners > 32 {
		errors.Add("maxRunners", "The parallel runners field must be between 1 and 32.")
	}
	if form.DockerMode != string(models.RunnerDockerDind) && form.DockerMode != string(models.RunnerDockerSysbox) && form.DockerMode != string(models.RunnerDockerNone) {
		errors.Add("dockerMode", "The Docker in jobs field is invalid.")
	}
	if form.RunnerImage != "" {
		if len(form.RunnerImage) > 255 {
			errors.Add("runnerImage", "The runner image field must not be greater than 255 characters.")
		} else if !u15bValidDockerImage(form.RunnerImage) {
			errors.Add("runnerImage", "The runner image format is invalid. Use image:tag or image@sha256:hash format.")
		}
	}
	if form.CPULimit != "" && !u15bCPULimit.MatchString(form.CPULimit) {
		errors.Add("cpuLimit", "The CPU limit field format is invalid.")
	}
	if form.MemoryLimit != "" && !u15bMemoryLimit.MatchString(form.MemoryLimit) {
		errors.Add("memoryLimit", "The memory limit field format is invalid.")
	}
	if form.CapacityWaitTimeout < 1 || form.CapacityWaitTimeout > 1440 {
		errors.Add("capacityWaitTimeout", "The queue wait field must be between 1 and 1440.")
	}
	if form.IdleTimeout < 1 || form.IdleTimeout > 1440 {
		errors.Add("idleTimeout", "The idle runner field must be between 1 and 1440.")
	}
	if form.JobTimeout < 1 || form.JobTimeout > 7200 {
		errors.Add("jobTimeout", "The job field must be between 1 and 7200.")
	}
	labels, labelError := u15bParseRunnerLabels(form.Labels)
	if labelError != "" {
		errors.Add("labels", labelError)
	}
	if len(errors) > 0 {
		return web.InvalidErrors(errors)
	}

	app, err := u15bRunnerApp(r.Context(), server.TeamID, form.GithubAppID)
	if err != nil {
		return web.Fail(err)
	}
	if app == nil {
		return web.Invalid("githubAppId", "The selected GitHub App is invalid.")
	}
	if form.DockerMode == string(models.RunnerDockerSysbox) && !u15bSysboxInstalled(r.Context(), server) {
		return web.Invalid("dockerMode", "Sysbox is not installed on this server. Install it, then save again.")
	}
	if !server.CanBuildApplications() {
		u13FlashToast(r, "error", "GitHub Actions runners need a server with the Builds only or Deployments and builds role.")

		return web.Back()
	}

	config, err := u15bRunnerConfig(r.Context(), server.ID)
	if err != nil {
		return web.Fail(err)
	}
	if config == nil || config.Enabled() || enable {
		u15bPrepareRunnerGroup(r, app)
	}
	values := db.Values{
		"github_app_id":         app.ID,
		"labels":                db.NewJSON(labels),
		"max_runners":           form.MaxRunners,
		"docker_mode":           form.DockerMode,
		"runner_image":          u15bOptionalString(form.RunnerImage),
		"cpu_limit":             u15bOptionalString(form.CPULimit),
		"memory_limit":          u15bOptionalLower(form.MemoryLimit),
		"capacity_wait_timeout": form.CapacityWaitTimeout,
		"idle_timeout":          form.IdleTimeout,
		"job_timeout":           form.JobTimeout,
		"is_dedicated":          form.IsDedicated,
		"allow_pull_requests":   form.AllowPullRequests,
	}
	if config == nil {
		created := models.GithubRunnerConfig{
			ServerID:            server.ID,
			GithubAppID:         app.ID,
			Labels:              db.NewJSON(labels),
			MaxRunners:          form.MaxRunners,
			DockerMode:          models.GithubRunnerDockerMode(form.DockerMode),
			RunnerImage:         u15bOptionalString(form.RunnerImage),
			CPULimit:            u15bOptionalString(form.CPULimit),
			MemoryLimit:         u15bOptionalLower(form.MemoryLimit),
			CapacityWaitTimeout: form.CapacityWaitTimeout,
			IdleTimeout:         form.IdleTimeout,
			JobTimeout:          form.JobTimeout,
			IsDedicated:         form.IsDedicated,
			AllowPullRequests:   form.AllowPullRequests,
		}
		enabled := true
		created.IsEnabled = &enabled
		if err := model.Create(r.Context(), &created); err != nil {
			return web.Fail(fmt.Errorf("create the runner config of server %d: %w", server.ID, err))
		}
		u15bAudit(r, server, "ui.server.github_runners.created", map[string]any{
			"github_app_uuid": app.UUID,
			"github_app_name": app.Name,
		})
	} else {
		if err := models.F14Update(r.Context(), config, values); err != nil {
			return web.Fail(fmt.Errorf("update the runner config of server %d: %w", server.ID, err))
		}
		u15bAudit(r, server, "ui.server.github_runners.updated", map[string]any{
			"github_app_uuid": app.UUID,
			"github_app_name": app.Name,
			"changed_fields":  u15bSortedKeys(values),
		})
	}
	u13FlashToast(r, "success", "GitHub runner settings saved.")

	return web.Back()
}

// u15bOptionalLower stores a lower-case optional value.
func u15bOptionalLower(value string) *string {
	return u15bOptionalString(strings.ToLower(strings.TrimSpace(value)))
}

// u15bSortedKeys lists the keys of a column set.
func u15bSortedKeys(values db.Values) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}

	return keys
}

// u15bContainsInt64 reports whether list holds value.
func u15bContainsInt64(list []int64, value int64) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}

	return false
}

// u15bParseRunnerLabels turns the comma-separated field into custom labels, as
// parseLabels() does.
func u15bParseRunnerLabels(value string) ([]string, string) {
	seen := map[string]bool{}
	labels := make([]string, 0, 4)
	for _, part := range strings.Split(value, ",") {
		label := strings.ToLower(strings.TrimSpace(part))
		if label == "" || seen[label] {
			continue
		}
		seen[label] = true
		if !u15bRunnerLabel.MatchString(label) {
			return nil, fmt.Sprintf("The label \"%s\" can only contain letters, numbers, dots, dashes, and underscores.", label)
		}
		if !u15bReservedRunnerLabels[label] {
			labels = append(labels, label)
		}
	}
	if len(labels) == 0 {
		return nil, `Add at least one custom label, for example "coolify". Coolify only takes jobs that ask for a custom label.`
	}

	return labels, ""
}

// u15bValidDockerImage ports the DockerImageFormat rule.
func u15bValidDockerImage(value string) bool {
	if strings.Contains(strings.ToLower(value), ":sha") {
		return false
	}
	name := value
	if index := strings.LastIndex(value, "@sha256:"); index >= 0 && len(value[index+8:]) == 64 {
		name = value[:index]
	} else if slash := strings.LastIndex(value, "/"); strings.Contains(value[max(slash, 0):], ":") {
		colon := strings.Index(value[max(slash, 0):], ":") + max(slash, 0)
		name = value[:colon]
		if !u15bDockerTag.MatchString(value[colon+1:]) {
			return false
		}
	}

	return len(name) <= 255 && u15bDockerImageName.MatchString(name)
}

// u15bRunnerApp finds one organization App of the team.
func u15bRunnerApp(ctx context.Context, teamID, appID int64) (*models.GithubApp, error) {
	app, err := model.Query[models.GithubApp]().WhereEq("id", appID).WhereEq("team_id", teamID).First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return nil, nil
		}

		return nil, fmt.Errorf("load GitHub App %d: %w", appID, err)
	}

	return &app, nil
}

// u15bPrepareRunnerGroup finds or creates the runner group, warning about an
// App that is not ready and about the Default group.
func u15bPrepareRunnerGroup(r *web.Request, app *models.GithubApp) {
	if len(app.MissingRunnerRequirements()) > 0 {
		u13FlashToast(r, "warning", "The GitHub App is not ready for runners. Coolify cannot take workflow jobs until you update its permissions on GitHub.")

		return
	}
	api, err := githubrunner.NewAPI(r.Context(), app, time.Now())
	if err != nil {
		u13FlashToast(r, "error", err.Error())

		return
	}
	group, err := api.EnsureRunnerGroup(r.Context())
	if err != nil {
		u13FlashToast(r, "error", err.Error())

		return
	}
	if group.IsDefault {
		u13FlashToast(r, "warning", "Runners use the Default runner group of the organization. Check which repositories can use that group on GitHub.")
	}
}

// U15GithubRunnersCancel answers POST
// /server/{server_uuid}/github-runners/executions/{execution_id}/cancel:
// cancel().
func U15GithubRunnersCancel(r *web.Request) *web.Response {
	server, failure := u15bPageServer(r)
	if failure != nil {
		return failure
	}
	if failure := u15bRequireManage(r, server); failure != nil {
		return failure
	}
	executionID, err := u15bIntPath(r, "execution_id")
	if err != nil {
		return web.Abort(404)
	}
	config, err := u15bRunnerConfig(r.Context(), server.ID)
	if err != nil {
		return web.Fail(err)
	}
	execution, err := model.Query[models.GithubRunnerExecution]().WhereEq("id", executionID).First(r.Context())
	if err != nil {
		if db.IsNotFound(err) {
			return web.Abort(404)
		}

		return web.Fail(err)
	}
	if execution.ServerID == nil || *execution.ServerID != server.ID {
		appID := int64(0)
		if config != nil {
			appID = config.GithubAppID
		}
		if execution.ServerID != nil || execution.Status != models.RunnerQueued || execution.GithubAppID != appID {
			return web.Abort(404)
		}
	}
	if !execution.IsActive() {
		return web.Back()
	}
	hadServer := execution.ServerID != nil
	message := "Cancelled by a user."
	if err := execution.Finish(r.Context(), models.RunnerCancelled, &message); err != nil {
		return web.Fail(fmt.Errorf("cancel runner %d: %w", execution.ID, err))
	}
	if hadServer {
		if _, err := queue.Dispatch(r, jobs.CleanupGithubRunner{ExecutionID: execution.ID}); err != nil {
			return web.Fail(fmt.Errorf("queue the cleanup of runner %d: %w", execution.ID, err))
		}
	}
	u13FlashToast(r, "success", "Runner cancelled.")

	return web.Back()
}

// u15bIntPath reads an integer path parameter.
func u15bIntPath(r *web.Request, key string) (int64, error) {
	return strconv.ParseInt(r.PathValue(key), 10, 64)
}

// U15bSysbox answers POST /server/{server_uuid}/github-runners/sysbox: the
// SysboxStatus checkSysbox().
func U15bSysbox(r *web.Request) *web.Response {
	server, failure := u15bPageServer(r)
	if failure != nil {
		return failure
	}
	if failure := u15bRequireView(r, server); failure != nil {
		return failure
	}

	return web.JSON(map[string]bool{"installed": u15bSysboxInstalled(r.Context(), server)})
}

// U15bSysboxInstall answers POST /server/{server_uuid}/github-runners/sysbox/install:
// installSysbox().
func U15bSysboxInstall(r *web.Request) *web.Response {
	server, failure := u15bPageServer(r)
	if failure != nil {
		return failure
	}
	if failure := u15bRequireManage(r, server); failure != nil {
		return failure
	}
	exec, err := u15bServeropsExecutor(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	if err := serverops.InstallSysbox(r.Context(), exec); err != nil {
		return web.Fail(fmt.Errorf("install Sysbox on server %d: %w", server.ID, err))
	}
	u13FlashToast(r, "success", "Sysbox installed.")

	return web.Back()
}

// u15bSysboxInstalled checks the Docker runtime of the server.
func u15bSysboxInstalled(ctx context.Context, server *models.Server) bool {
	exec, err := u15bServeropsExecutor(ctx, server)
	if err != nil {
		return false
	}

	return serverops.SysboxIsInstalled(ctx, exec)
}

// u15bServeropsExecutor adapts the SSH runner to the serverops transport.
func u15bServeropsExecutor(ctx context.Context, server *models.Server) (serverops.Executor, error) {
	sshTarget, runner, err := u13SSHTarget(ctx, server)
	if err != nil {
		return nil, err
	}

	return u15bSentinelExecutor{runner: runner, target: sshTarget}, nil
}
