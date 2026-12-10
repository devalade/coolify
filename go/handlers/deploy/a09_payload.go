package deploy

import (
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/web"

	"app/middleware"
	"app/models"
	"app/policies"
)

// a09DeploymentPayload is one ApplicationDeploymentQueue row as
// serializeApiResponse() returns it: every column except the encrypted
// configuration snapshot and diff, and the logs only for a reader that may see
// resource secrets.
func a09DeploymentPayload(deployment *models.ApplicationDeploymentQueue, includeLogs bool) map[string]any {
	payload := map[string]any{
		"id":                        deployment.ID,
		"application_id":            deployment.ApplicationID,
		"deployment_uuid":           deployment.DeploymentUUID,
		"pull_request_id":           deployment.PullRequestID,
		"force_rebuild":             deployment.ForceRebuild,
		"commit":                    deployment.Commit,
		"status":                    deployment.Status,
		"is_webhook":                deployment.IsWebhook,
		"created_at":                a09Time(deployment.CreatedAt),
		"updated_at":                a09Time(deployment.UpdatedAt),
		"current_process_id":        deployment.CurrentProcessID,
		"restart_only":              deployment.RestartOnly,
		"git_type":                  deployment.GitType,
		"server_id":                 deployment.ServerID,
		"application_name":          deployment.ApplicationName,
		"server_name":               deployment.ServerName,
		"deployment_url":            deployment.DeploymentURL,
		"destination_id":            deployment.DestinationID,
		"only_this_server":          deployment.OnlyThisServer,
		"rollback":                  deployment.Rollback,
		"commit_message":            deployment.CommitMessage,
		"is_api":                    deployment.IsAPI,
		"build_server_id":           deployment.BuildServerID,
		"horizon_job_id":            deployment.HorizonJobID,
		"horizon_job_worker":        deployment.HorizonJobWorker,
		"finished_at":               a09Time(deployment.FinishedAt),
		"docker_registry_image_tag": deployment.DockerRegistryImageTag,
		"configuration_hash":        deployment.ConfigurationHash,
		"parent_deployment_uuid":    deployment.ParentDeploymentUUID,
		"scan_gate_bypassed_by":     deployment.ScanGateBypassedBy,
		"deploy_started_at":         a09Time(deployment.DeployStartedAt),
		"is_mcp":                    deployment.IsMcp,
		"github_deployment_id":      deployment.GithubDeploymentID,
		"github_deployment_state":   deployment.GithubDeploymentState,
	}
	if deployment.ScanGateResult != nil {
		payload["scan_gate_result"] = deployment.ScanGateResult.V
	} else {
		payload["scan_gate_result"] = nil
	}
	if includeLogs {
		payload["logs"] = deployment.Logs
	}

	return payload
}

// a09Time formats a nullable timestamp as PHP serializes a datetime column, or
// nil for a column that holds no time.
func a09Time(value *time.Time) any {
	if value == nil {
		return nil
	}

	return value.UTC().Format("2006-01-02T15:04:05.000000Z")
}

// a09CanReadDeploymentSecrets is canReadResourceSecretsFromApi() for the
// application of a deployment.
func a09RequestCanReadSecrets(r *web.Request, application *models.Application) (bool, error) {
	flags, _ := middleware.SensitiveFlagsFrom(r.Context())
	if flags.CanReadSensitive {
		return true, nil
	}
	if !flags.HasReadSensitiveAbility || application == nil {
		return false, nil
	}
	if err := auth.Authorize(r.Context(), policies.ViewApplicationSensitive(application)); err != nil {
		return false, nil
	}

	return true, nil
}
