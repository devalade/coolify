package webhook

import (
	"context"
	"fmt"
	"strings"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/web"

	"app/internal/githubrunner"
	"app/jobs"
	"app/models"
)

// h01RunnerColumnLength is the varchar(255) of the runner columns. A value
// that a cut would break (a URL) is not stored at all.
const h01RunnerColumnLength = 255

// h01WorkflowJob handles GitHub Actions runner demand, as handleWorkflowJob()
// does. Every lookup is scoped to the App whose signature was verified.
func h01WorkflowJob(r *web.Request, app *models.GithubApp, payload map[string]any) *web.Response {
	action, _ := h02Value(payload, "action").(string)
	jobID, _ := h02Integer(h02Value(payload, "workflow_job.id"))
	if jobID <= 0 {
		return web.Text("Nothing to do. No workflow job found.")
	}
	runnerName := h01StringValue(h02StringValue(payload, "workflow_job.runner_name"))

	// A public App can be installed by other accounts; only its own
	// installation may use the runners.
	installationID, numeric := h02Integer(h02Value(payload, "installation.id"))
	if app.InstallationID == nil || *app.InstallationID == 0 || !numeric || installationID != int64(*app.InstallationID) {
		return web.Text("Nothing to do. The job belongs to another installation of the GitHub App.")
	}

	details := h01WorkflowJobDetails(payload, jobID)

	if action == "queued" {
		return h01QueuedWorkflowJob(r, app, payload, jobID, details)
	}

	var execution *models.GithubRunnerExecution
	if runnerName != "" {
		found, err := model.Query[models.GithubRunnerExecution]().
			WhereEq("github_app_id", app.ID).
			WhereEq("runner_name", runnerName).
			First(r)
		if err != nil && !db.IsNotFound(err) {
			return web.Fail(fmt.Errorf("load runner %s of GitHub App %d: %w", runnerName, app.ID, err))
		}
		if err == nil {
			execution = &found
		}
	}

	// The completed hook can arrive before the in_progress hook.
	if execution != nil && (action == "in_progress" || action == "completed") &&
		(execution.Status == models.RunnerProvisioning || execution.Status == models.RunnerIdle) {
		replacement, err := h01AssignRunnerJob(r, execution, jobID, details)
		if err != nil {
			return web.Fail(err)
		}
		if replacement != nil {
			if _, err := queue.Dispatch(r, jobs.ProvisionGithubRunner{ExecutionID: replacement.ID}); err != nil {
				return web.Fail(fmt.Errorf("queue the replacement runner %d: %w", replacement.ID, err))
			}
		}
		if action == "in_progress" {
			return web.Text("Runner marked running.")
		}
	}

	if action == "completed" {
		if execution != nil {
			values := db.Values{}
			for key, value := range details {
				values[key] = value
			}
			if conclusion := h02StringValue(payload, "workflow_job.conclusion"); conclusion != nil {
				values["conclusion"] = h01LimitRunnerColumn(*conclusion)
			}
			if err := model.Update(r, execution, values); err != nil {
				return web.Fail(fmt.Errorf("record the completed job of runner %d: %w", execution.ID, err))
			}
			// A run that Coolify cancelled after the runner container failed
			// stays failed.
			if execution.IsActive() || (execution.Status == models.RunnerFailed && h01StringValue(execution.Conclusion) != "cancelled") {
				if err := execution.Finish(r, models.RunnerCompleted, nil); err != nil {
					return web.Fail(fmt.Errorf("finish runner %d: %w", execution.ID, err))
				}
				if _, err := queue.Dispatch(r, jobs.CleanupGithubRunner{ExecutionID: execution.ID}); err != nil {
					return web.Fail(fmt.Errorf("queue the cleanup of runner %d: %w", execution.ID, err))
				}
			}

			return web.Text("Runner cleanup queued.")
		}

		// The job ended without a Coolify runner, so its queued runner is no
		// longer needed.
		queued, err := model.Query[models.GithubRunnerExecution]().
			WhereEq("github_app_id", app.ID).
			WhereEq("trigger_workflow_job_id", jobID).
			WhereEq("status", string(models.RunnerQueued)).
			First(r)
		if err != nil && !db.IsNotFound(err) {
			return web.Fail(fmt.Errorf("load the queued runner of job %d: %w", jobID, err))
		}
		if err == nil {
			message := "The job ended before a runner started."
			if err := queued.Finish(r, models.RunnerCancelled, &message); err != nil {
				return web.Fail(fmt.Errorf("cancel queued runner %d: %w", queued.ID, err))
			}
		}

		return web.Text("Queued runner cancelled.")
	}

	return web.Text("Nothing to do.")
}

// h01QueuedWorkflowJob starts a runner for a queued job that a configuration
// takes.
func h01QueuedWorkflowJob(r *web.Request, app *models.GithubApp, payload map[string]any, jobID int64, details map[string]any) *web.Response {
	labels := []string{}
	if entries, ok := h02Value(payload, "workflow_job.labels").([]any); ok {
		for _, entry := range entries {
			if label, ok := entry.(string); ok {
				labels = append(labels, label)
			}
		}
	}

	configs, err := model.Query[models.GithubRunnerConfig]().
		WhereEq("github_app_id", app.ID).
		WhereEq("is_enabled", true).
		Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("list the runner configs of GitHub App %d: %w", app.ID, err))
	}

	matching := make([]models.GithubRunnerConfig, 0, len(configs))
	for index := range configs {
		if configs[index].MatchesLabels(labels) {
			matching = append(matching, configs[index])
		}
	}
	if len(matching) == 0 {
		return web.Text("Nothing to do. No runner configuration matches the job labels.")
	}

	allowsPullRequests := false
	refusesPullRequests := false
	for index := range matching {
		if matching[index].AllowsPullRequests() {
			allowsPullRequests = true
		} else {
			refusesPullRequests = true
		}
	}
	isPullRequest := false
	if refusesPullRequests {
		isPullRequest = h01IsPullRequestWorkflowJob(r, app, payload)
	}
	if isPullRequest && !allowsPullRequests {
		return web.Text("Nothing to do. The runner configuration does not allow pull request jobs.")
	}

	values := db.Values{
		"labels":          db.NewJSON(labels),
		"is_pull_request": isPullRequest,
		"status":          models.RunnerQueued,
		"queued_at":       date.Now(r),
	}
	for key, value := range details {
		values[key] = value
	}
	execution, created, err := model.FirstOrCreate[models.GithubRunnerExecution](r, db.Values{
		"github_app_id":           app.ID,
		"trigger_workflow_job_id": jobID,
	}, values)
	if err != nil {
		return web.Fail(fmt.Errorf("record the queued job %d of GitHub App %d: %w", jobID, app.ID, err))
	}
	if created {
		if _, err := queue.Dispatch(r, jobs.ProvisionGithubRunner{ExecutionID: execution.ID}); err != nil {
			return web.Fail(fmt.Errorf("queue the runner of execution %d: %w", execution.ID, err))
		}
	}

	return web.Text("Runner queued.")
}

// h01WorkflowJobDetails are the job columns of a workflow_job delivery. A URL
// longer than the column is a broken link, so it is left out.
func h01WorkflowJobDetails(payload map[string]any, jobID int64) map[string]any {
	details := map[string]any{"workflow_job_id": jobID}
	if htmlURL := h02StringValue(payload, "workflow_job.html_url"); htmlURL != nil && len([]rune(*htmlURL)) <= h01RunnerColumnLength {
		details["workflow_job_html_url"] = *htmlURL
	}
	for column, path := range map[string]string{
		"workflow_name":        "workflow_job.workflow_name",
		"job_name":             "workflow_job.name",
		"repository_full_name": "repository.full_name",
	} {
		if value := h02StringValue(payload, path); value != nil {
			details[column] = h01LimitRunnerColumn(*value)
		}
	}

	return details
}

// h01LimitRunnerColumn cuts a value to the varchar(255) of the runner tables.
func h01LimitRunnerColumn(value string) string {
	runes := []rune(value)
	if len(runes) <= h01RunnerColumnLength {
		return value
	}

	return string(runes[:h01RunnerColumnLength])
}

// h01IsPullRequestWorkflowJob reports whether a queued job belongs to a
// workflow run started by a pull request. The payload has no event, so the run
// is read from GitHub; a failed read counts as no pull request job.
func h01IsPullRequestWorkflowJob(r *web.Request, app *models.GithubApp, payload map[string]any) bool {
	runID, _ := h02Integer(h02Value(payload, "workflow_job.run_id"))
	repository := h01StringValue(h02StringValue(payload, "repository.full_name"))
	if runID <= 0 || !strings.Contains(repository, "/") {
		return false
	}

	api, err := githubrunner.NewAPI(r, app, date.Now(r))
	if err != nil {
		return false
	}
	event, err := api.WorkflowRunEvent(r, repository, runID)
	if err != nil {
		return false
	}

	for _, pullRequestEvent := range githubrunner.PullRequestEvents {
		if event == pullRequestEvent {
			return true
		}
	}

	return false
}

// h01AssignRunnerJob moves the job that a runner took onto the runner, and
// returns the queued runner that continues a job Coolify already had demand
// for, as GithubRunnerExecution::assignJob() does.
func h01AssignRunnerJob(ctx context.Context, execution *models.GithubRunnerExecution, jobID int64, details map[string]any) (*models.GithubRunnerExecution, error) {
	replacement, err := h01AssignRunnerJobTransaction(ctx, execution, jobID, details)
	if err != nil {
		return nil, err
	}

	fresh, err := model.Find[models.GithubRunnerExecution](ctx, execution.ID)
	if err != nil {
		return nil, fmt.Errorf("reload runner %d: %w", execution.ID, err)
	}
	*execution = fresh

	return replacement, nil
}

func h01AssignRunnerJobTransaction(ctx context.Context, execution *models.GithubRunnerExecution, jobID int64, details map[string]any) (replacement *models.GithubRunnerExecution, err error) {
	err = db.Transaction(ctx, func(ctx context.Context) error {
		current, err := model.Query[models.GithubRunnerExecution]().WhereEq("id", execution.ID).LockForUpdate().First(ctx)
		if err != nil {
			if db.IsNotFound(err) {
				return nil
			}

			return fmt.Errorf("lock runner %d: %w", execution.ID, err)
		}
		if current.Status != models.RunnerProvisioning && current.Status != models.RunnerIdle {
			return nil
		}

		running := db.Values{
			"workflow_job_id": jobID,
			"status":          models.RunnerRunning,
			"started_at":      date.Now(ctx),
		}
		for key, value := range details {
			running[key] = value
		}

		var jobExecution *models.GithubRunnerExecution
		if current.TriggerWorkflowJobID == jobID {
			jobExecution = &current
		} else {
			found, err := model.Query[models.GithubRunnerExecution]().
				WhereEq("github_app_id", current.GithubAppID).
				WhereEq("trigger_workflow_job_id", jobID).
				LockForUpdate().
				First(ctx)
			if err != nil && !db.IsNotFound(err) {
				return fmt.Errorf("load the demand of job %d: %w", jobID, err)
			}
			if err == nil {
				jobExecution = &found
			}
		}
		if jobExecution != nil && h01RunnerOccupying(jobExecution.Status) {
			if err := model.Update(ctx, &current, running); err != nil {
				return fmt.Errorf("mark runner %d running: %w", current.ID, err)
			}

			return nil
		}

		// The runner served a job that Coolify already had demand for (queued,
		// timed out, or failed). That demand moves to the original job instead
		// of being dropped by the attempt limit.
		servedKnownJob := jobExecution != nil
		labels := []string{}
		if current.Labels != nil {
			labels = current.Labels.V
		}

		if jobExecution != nil && jobExecution.ID != current.ID {
			if err := model.Delete(ctx, jobExecution); err != nil {
				return fmt.Errorf("drop the superseded runner %d: %w", jobExecution.ID, err)
			}
		}
		running["trigger_workflow_job_id"] = jobID
		if err := model.Update(ctx, &current, running); err != nil {
			return fmt.Errorf("mark runner %d running: %w", current.ID, err)
		}

		if !servedKnownJob && current.ProvisionAttempts >= githubrunner.MaxAttempts {
			return nil
		}

		hasMatchingConfig, err := h01RunnerConfigTakes(ctx, current.GithubAppID, labels, current.IsPullRequest)
		if err != nil {
			return err
		}
		if !hasMatchingConfig {
			return nil
		}

		created, err := h01CreateQueuedExecution(ctx, current, labels)
		if err != nil {
			return err
		}
		replacement = created

		return nil
	})
	if err != nil {
		return nil, err
	}

	return replacement, nil
}

// h01RunnerConfigTakes reports whether an enabled configuration of the App
// takes a job with these labels.
func h01RunnerConfigTakes(ctx context.Context, appID int64, labels []string, isPullRequest bool) (bool, error) {
	configs, err := model.Query[models.GithubRunnerConfig]().
		WhereEq("github_app_id", appID).
		WhereEq("is_enabled", true).
		Get(ctx)
	if err != nil {
		return false, fmt.Errorf("list the runner configs of GitHub App %d: %w", appID, err)
	}
	for index := range configs {
		if configs[index].MatchesLabels(labels) && (configs[index].AllowsPullRequests() || !isPullRequest) {
			return true, nil
		}
	}

	return false, nil
}

// h01CreateQueuedExecution inserts the queued runner that continues a known
// job, copied from the runner that took it.
func h01CreateQueuedExecution(ctx context.Context, current models.GithubRunnerExecution, labels []string) (*models.GithubRunnerExecution, error) {
	now := date.Now(ctx)
	trigger := current.TriggerWorkflowJobID
	queued := models.GithubRunnerExecution{
		GithubAppID:          current.GithubAppID,
		TriggerWorkflowJobID: trigger,
		WorkflowJobID:        &trigger,
		Status:               models.RunnerQueued,
		QueuedAt:             &now,
		ProvisionAttempts:    current.ProvisionAttempts,
		IsPullRequest:        current.IsPullRequest,
		WorkflowJobHTMLURL:   current.WorkflowJobHTMLURL,
		WorkflowName:         current.WorkflowName,
		JobName:              current.JobName,
		RepositoryFullName:   current.RepositoryFullName,
	}
	column := db.NewJSON(labels)
	queued.Labels = &column
	if err := model.Create(ctx, &queued); err != nil {
		return nil, fmt.Errorf("create the queued runner: %w", err)
	}

	return &queued, nil
}

// h01RunnerOccupying reports whether a runner container of that status exists
// on a server and uses its capacity.
func h01RunnerOccupying(status models.GithubRunnerStatus) bool {
	for _, occupying := range models.OccupyingRunnerStatuses() {
		if status == occupying {
			return true
		}
	}

	return false
}
