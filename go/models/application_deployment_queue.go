package models

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
)

// ApplicationDeploymentStatus is the life cycle state of one deployment.
type ApplicationDeploymentStatus string

const (
	DeploymentQueued          ApplicationDeploymentStatus = "queued"
	DeploymentInProgress      ApplicationDeploymentStatus = "in_progress"
	DeploymentFinished        ApplicationDeploymentStatus = "finished"
	DeploymentFailed          ApplicationDeploymentStatus = "failed"
	DeploymentCancelledByUser ApplicationDeploymentStatus = "cancelled-by-user"
	DeploymentSkipped         ApplicationDeploymentStatus = "skipped"
)

// IsFinal reports whether the deployment no longer runs, so it has an end
// time.
func (s ApplicationDeploymentStatus) IsFinal() bool {
	switch s {
	case DeploymentFinished, DeploymentFailed, DeploymentCancelledByUser, DeploymentSkipped:
		return true
	}

	return false
}

// ApplicationDeploymentQueue is one queued or finished deployment of an
// application.
type ApplicationDeploymentQueue struct {
	ID                     int64                       `json:"id" db:"id"`
	ApplicationID          string                      `json:"application_id" db:"application_id"`
	DeploymentUUID         string                      `json:"deployment_uuid" db:"deployment_uuid"`
	PullRequestID          int32                       `json:"pull_request_id" db:"pull_request_id,default"`
	ForceRebuild           bool                        `json:"force_rebuild" db:"force_rebuild,default"`
	Commit                 string                      `json:"commit" db:"commit,default"`
	Status                 ApplicationDeploymentStatus `json:"status" db:"status,default"`
	IsWebhook              bool                        `json:"is_webhook" db:"is_webhook,default"`
	CreatedAt              *time.Time                  `json:"created_at" db:"created_at"`
	UpdatedAt              *time.Time                  `json:"updated_at" db:"updated_at"`
	Logs                   *string                     `json:"-" db:"logs"`
	CurrentProcessID       *string                     `json:"current_process_id" db:"current_process_id"`
	RestartOnly            bool                        `json:"restart_only" db:"restart_only,default"`
	GitType                *string                     `json:"git_type" db:"git_type"`
	ServerID               *int32                      `json:"server_id" db:"server_id"`
	ApplicationName        *string                     `json:"application_name" db:"application_name"`
	ServerName             *string                     `json:"server_name" db:"server_name"`
	DeploymentURL          *string                     `json:"deployment_url" db:"deployment_url"`
	DestinationID          *string                     `json:"destination_id" db:"destination_id"`
	OnlyThisServer         bool                        `json:"only_this_server" db:"only_this_server,default"`
	Rollback               bool                        `json:"rollback" db:"rollback,default"`
	CommitMessage          *string                     `json:"commit_message" db:"commit_message"`
	IsAPI                  bool                        `json:"is_api" db:"is_api,default"`
	BuildServerID          *int32                      `json:"build_server_id" db:"build_server_id"`
	HorizonJobID           *string                     `json:"horizon_job_id" db:"horizon_job_id"`
	HorizonJobWorker       *string                     `json:"horizon_job_worker" db:"horizon_job_worker"`
	FinishedAt             *time.Time                  `json:"finished_at" db:"finished_at"`
	DockerRegistryImageTag *string                     `json:"docker_registry_image_tag" db:"docker_registry_image_tag"`
	ConfigurationHash      *string                     `json:"configuration_hash" db:"configuration_hash"`
	ConfigurationSnapshot  *crypt.Encrypted[any]       `json:"-" db:"configuration_snapshot"`
	ConfigurationDiff      *crypt.Encrypted[any]       `json:"-" db:"configuration_diff"`
	ParentDeploymentUUID   *string                     `json:"parent_deployment_uuid" db:"parent_deployment_uuid"`
	ScanGateResult         *db.JSON[map[string]any]    `json:"scan_gate_result" db:"scan_gate_result"`
	ScanGateBypassedBy     *int64                      `json:"scan_gate_bypassed_by" db:"scan_gate_bypassed_by"`
	DeployStartedAt        *time.Time                  `json:"deploy_started_at" db:"deploy_started_at"`
	IsMcp                  bool                        `json:"is_mcp" db:"is_mcp,default"`
	GithubDeploymentID     *int64                      `json:"github_deployment_id" db:"github_deployment_id"`
	GithubDeploymentState  *string                     `json:"github_deployment_state" db:"github_deployment_state"`

	Application *Application `json:"application,omitzero" model:"belongs_to"`
}

// Creating records the end time of a deployment that is created already
// finished, as the PHP saving hook does.
func (q *ApplicationDeploymentQueue) Creating(_ context.Context) error {
	if q.FinishedAt == nil && q.Status.IsFinal() {
		now := time.Now().UTC()
		q.FinishedAt = &now
	}

	return nil
}

// Updating records the end time when the status becomes final, so a worker
// that is killed before it writes one still has an end time.
func (q *ApplicationDeploymentQueue) Updating(_ context.Context, values db.Values) error {
	if q.FinishedAt != nil {
		return nil
	}
	status, ok := m05DeploymentStatus(values["status"])
	if !ok || !status.IsFinal() {
		return nil
	}
	values["finished_at"] = time.Now().UTC()

	return nil
}

// SetStatus writes a new status and lets the hook record the end time when it
// is final.
func (q *ApplicationDeploymentQueue) SetStatus(ctx context.Context, status ApplicationDeploymentStatus) error {
	return model.Update(ctx, q, db.Values{"status": status})
}

// Server returns the server of the deployment, or nil when it is unknown.
func (q *ApplicationDeploymentQueue) Server(ctx context.Context) (*Server, error) {
	if q.ServerID == nil {
		return nil, nil
	}
	server, err := model.Find[Server](ctx, int64(*q.ServerID))
	if err != nil {
		return nil, m05NotFoundOr(err)
	}

	return &server, nil
}

// GetOutput returns the output of the first log entry with this name, as the
// PHP helper does.
func (q *ApplicationDeploymentQueue) GetOutput(name string) *string {
	if q.Logs == nil || *q.Logs == "" {
		return nil
	}
	var entries []map[string]any
	if err := json.Unmarshal([]byte(*q.Logs), &entries); err != nil {
		return nil
	}
	for _, entry := range entries {
		if entryName, _ := entry["name"].(string); entryName == name {
			output, _ := entry["output"].(string)

			return &output
		}
	}

	return nil
}

// IsImageScanBlocked reports whether the image scan gate stopped the
// deployment. The status stays failed and the UI shows "Blocked".
func (q *ApplicationDeploymentQueue) IsImageScanBlocked() bool {
	if q.ScanGateResult == nil {
		return false
	}
	blocked, _ := q.ScanGateResult.V["blocked"].(bool)

	return blocked
}

// IsImageScanSkipped reports whether the image scan could not run and the
// deployment continued without it.
func (q *ApplicationDeploymentQueue) IsImageScanSkipped() bool {
	if q.IsImageScanBlocked() || q.ScanGateResult == nil {
		return false
	}
	message, _ := q.ScanGateResult.V["error"].(string)

	return message != ""
}

// CommitMessageValue returns the commit message, or nil when the deployment
// has none.
func (q *ApplicationDeploymentQueue) CommitMessageValue() *string {
	if q.CommitMessage == nil || *q.CommitMessage == "" {
		return nil
	}

	return q.CommitMessage
}

// ApplicationIDsOwnedByTeam returns the ids of a team's applications as
// strings, including deleted applications, to compare with the varchar
// application_id column.
func ApplicationIDsOwnedByTeam(ctx context.Context, teamID int64) ([]string, error) {
	applications, err := model.Query[Application]().
		WhereRelationEq("environment.project.team", "id", teamID).
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the applications of team %d: %w", teamID, err)
	}
	ids := make([]string, 0, len(applications))
	for _, application := range applications {
		ids = append(ids, strconv.FormatInt(application.ID, 10))
	}

	return ids, nil
}

// DeploymentQueuesForApplications keeps the deployments of the applications
// whose ids are given. Pass ApplicationIDsOwnedByTeam, because application_id
// is varchar and a join to the bigint key breaks on PostgreSQL.
func DeploymentQueuesForApplications(applicationIDs []string) func(*model.Builder[ApplicationDeploymentQueue]) *model.Builder[ApplicationDeploymentQueue] {
	return func(q *model.Builder[ApplicationDeploymentQueue]) *model.Builder[ApplicationDeploymentQueue] {
		return q.WhereIn("application_id", applicationIDs)
	}
}

// m05DeploymentStatus reads a status from db.Values, which may hold the named
// type or a plain string.
func m05DeploymentStatus(value any) (ApplicationDeploymentStatus, bool) {
	switch value := value.(type) {
	case ApplicationDeploymentStatus:
		return value, true
	case string:
		return ApplicationDeploymentStatus(value), true
	}

	return "", false
}
