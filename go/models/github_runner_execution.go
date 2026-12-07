package models

import (
	"context"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
)

// GithubRunnerStatus is where a runner execution stands.
type GithubRunnerStatus string

const (
	RunnerQueued       GithubRunnerStatus = "queued"
	RunnerProvisioning GithubRunnerStatus = "provisioning"
	RunnerIdle         GithubRunnerStatus = "idle"
	RunnerRunning      GithubRunnerStatus = "running"
	RunnerCompleted    GithubRunnerStatus = "completed"
	RunnerFailed       GithubRunnerStatus = "failed"
	RunnerCancelled    GithubRunnerStatus = "cancelled"
	RunnerTimedOut     GithubRunnerStatus = "timed_out"
)

// ActiveRunnerStatuses are the states that still need work from Coolify.
func ActiveRunnerStatuses() []GithubRunnerStatus {
	return []GithubRunnerStatus{RunnerQueued, RunnerProvisioning, RunnerIdle, RunnerRunning}
}

// OccupyingRunnerStatuses are the states in which a runner container exists on
// a server and uses its capacity.
func OccupyingRunnerStatuses() []GithubRunnerStatus {
	return []GithubRunnerStatus{RunnerProvisioning, RunnerIdle, RunnerRunning}
}

// IsActive reports whether the execution still needs work from Coolify.
func (s GithubRunnerStatus) IsActive() bool {
	return containsStatus(ActiveRunnerStatuses(), s)
}

// Label is the text the UI shows for the state.
func (s GithubRunnerStatus) Label() string {
	switch s {
	case RunnerIdle:
		return "Waiting for job"
	case RunnerTimedOut:
		return "Timed out"
	case "":
		return ""
	default:
		return strings.ToUpper(string(s)[:1]) + string(s)[1:]
	}
}

// GithubRunnerExecution is one runner container: the job it was started for,
// the job it took, and where it stands.
type GithubRunnerExecution struct {
	ID                   int64              `json:"id"`
	UUID                 string             `json:"uuid"`
	GithubAppID          int64              `json:"github_app_id"`
	GithubRunnerConfigID *int64             `json:"github_runner_config_id"`
	ServerID             *int64             `json:"server_id"`
	Status               GithubRunnerStatus `json:"status" db:",default"`
	TriggerWorkflowJobID int64              `json:"trigger_workflow_job_id"`
	WorkflowJobID        *int64             `json:"workflow_job_id"`
	WorkflowJobHTMLURL   *string            `json:"workflow_job_html_url" db:"workflow_job_html_url"`
	WorkflowName         *string            `json:"workflow_name"`
	JobName              *string            `json:"job_name"`
	RepositoryFullName   *string            `json:"repository_full_name"`
	Labels               *db.JSON[[]string] `json:"labels"`
	RunnerName           *string            `json:"runner_name"`
	RunnerID             *int64             `json:"runner_id"`
	Conclusion           *string            `json:"conclusion"`
	ErrorMessage         *string            `json:"error_message"`
	ProvisionAttempts    int32              `json:"provision_attempts" db:",default"`
	QueuedAt             *time.Time         `json:"queued_at"`
	ReadyAt              *time.Time         `json:"ready_at"`
	StartedAt            *time.Time         `json:"started_at"`
	CompletedAt          *time.Time         `json:"completed_at"`
	CreatedAt            *time.Time         `json:"created_at"`
	UpdatedAt            *time.Time         `json:"updated_at"`
	IsPullRequest        bool               `json:"is_pull_request" db:",default"`

	GithubApp *GithubApp          `json:"github_app,omitzero" model:"belongs_to"`
	Config    *GithubRunnerConfig `json:"config,omitzero" model:"belongs_to,foreign_key=github_runner_config_id"`
}

// Creating gives the row the public id the PHP BaseModel sets on insert.
func (e *GithubRunnerExecution) Creating(_ context.Context) error {
	if e.UUID == "" {
		e.UUID = newPublicID()
	}

	return nil
}

// IsActive reports whether the execution still needs work from Coolify.
func (e *GithubRunnerExecution) IsActive() bool {
	return e.Status.IsActive()
}

// ContainerName is the base name of the Docker resources of this runner.
func (e *GithubRunnerExecution) ContainerName() string {
	return "coolify-runner-" + e.UUID
}

// Finish marks the runner as finished and keeps the first completion time.
func (e *GithubRunnerExecution) Finish(ctx context.Context, status GithubRunnerStatus, errorMessage *string) error {
	completedAt := e.CompletedAt
	if completedAt == nil {
		now := date.Now(ctx)
		completedAt = &now
	}

	return model.Update(ctx, e, db.Values{
		"status":        status,
		"error_message": errorMessage,
		"completed_at":  completedAt,
	})
}

// WorkflowJobURL returns the job's GitHub page when the stored URL is a secure
// absolute URL.
func (e *GithubRunnerExecution) WorkflowJobURL() string {
	url := strings.TrimSpace(derefString(e.WorkflowJobHTMLURL))
	if !strings.HasPrefix(url, "https://") {
		return ""
	}

	return url
}

func containsStatus(statuses []GithubRunnerStatus, status GithubRunnerStatus) bool {
	for _, candidate := range statuses {
		if candidate == status {
			return true
		}
	}

	return false
}
