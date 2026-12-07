package models

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
)

// GithubAppMorphName is the source_type Coolify stores for an application that
// deploys from a GitHub App.
const GithubAppMorphName = `App\Models\GithubApp`

// GithubApp is a GitHub App a team connects to deploy its repositories.
// Installation tokens come from P-13's git provider helpers, so this model
// keeps only what the rows hold.
type GithubApp struct {
	ID                            int64                    `json:"id"`
	UUID                          string                   `json:"uuid"`
	Name                          string                   `json:"name"`
	Organization                  *string                  `json:"organization"`
	APIURL                        string                   `json:"api_url" db:"api_url"`
	HTMLURL                       string                   `json:"html_url" db:"html_url"`
	CustomUser                    string                   `json:"custom_user" db:",default"`
	CustomPort                    int32                    `json:"custom_port" db:",default"`
	AppID                         *int32                   `json:"app_id"`
	InstallationID                *int32                   `json:"installation_id"`
	ClientID                      *string                  `json:"client_id"`
	ClientSecret                  *crypt.Encrypted[string] `json:"-"`
	WebhookSecret                 *crypt.Encrypted[string] `json:"-"`
	IsSystemWide                  bool                     `json:"is_system_wide" db:",default"`
	IsPublic                      bool                     `json:"is_public" db:",default"`
	PrivateKeyID                  *int64                   `json:"private_key_id"`
	TeamID                        int64                    `json:"team_id"`
	CreatedAt                     *time.Time               `json:"created_at"`
	UpdatedAt                     *time.Time               `json:"updated_at"`
	Contents                      *string                  `json:"contents"`
	Metadata                      *string                  `json:"metadata"`
	PullRequests                  *string                  `json:"pull_requests"`
	Administration                *string                  `json:"administration"`
	OrganizationSelfHostedRunners *string                  `json:"organization_self_hosted_runners"`
	Actions                       *string                  `json:"actions"`
	WebhookEvents                 *db.JSON[[]string]       `json:"webhook_events"`
	RunnerGroupID                 *int64                   `json:"runner_group_id"`
	Deployments                   *string                  `json:"deployments"`
	InstallationAccount           *string                  `json:"installation_account"`

	Team          *Team                `json:"team,omitzero" model:"belongs_to"`
	RunnerConfigs []GithubRunnerConfig `json:"runner_configs,omitzero" model:"has_many"`
}

// MarshalJSON adds the "type" value the PHP model appends to every GitHub App.
func (a GithubApp) MarshalJSON() ([]byte, error) {
	type source GithubApp

	return json.Marshal(struct {
		source
		Type string `json:"type"`
	}{source(a), "github"})
}

// Creating gives the row the public id the PHP BaseModel sets on insert.
func (a *GithubApp) Creating(_ context.Context) error {
	if a.UUID == "" {
		a.UUID = newPublicID()
	}

	return nil
}

// Deleting keeps an App that resources still use, because deleting it would
// leave their deployments without credentials. It also refuses while servers
// run GitHub Actions runners from it: the runner rows cascade with the App, so
// live runner containers would lose their cleanup and keep taking jobs.
func (a *GithubApp) Deleting(ctx context.Context) error {
	applications, err := db.Table("applications").
		Where("source_type", "=", GithubAppMorphName).
		Where("source_id", "=", a.ID).
		WhereNull("deleted_at").
		Count(ctx)
	if err != nil {
		return fmt.Errorf("count the applications of GitHub App %d: %w", a.ID, err)
	}
	if applications > 0 {
		return fmt.Errorf("you cannot delete this GitHub App because it is in use by %d application(s). Delete them first", applications)
	}

	configs, err := model.Query[GithubRunnerConfig]().
		WhereEq("github_app_id", a.ID).
		WhereEq("is_enabled", true).
		Exists(ctx)
	if err != nil {
		return fmt.Errorf("check the runners of GitHub App %d: %w", a.ID, err)
	}

	executions, err := model.Query[GithubRunnerExecution]().
		WhereEq("github_app_id", a.ID).
		WhereIn("status", OccupyingRunnerStatuses()).
		Exists(ctx)
	if err != nil {
		return fmt.Errorf("check the runner executions of GitHub App %d: %w", a.ID, err)
	}
	if configs || executions {
		return errors.New("you cannot delete this GitHub App because servers use it for GitHub Actions runners. Disable the runners on these servers and wait for running jobs to finish first")
	}

	return a.deletePrivateKeyWhenUnused(ctx)
}

// deletePrivateKeyWhenUnused removes the App's private key once no other
// server, application or source uses it, like the PHP deleting hook.
func (a *GithubApp) deletePrivateKeyWhenUnused(ctx context.Context) error {
	if a.PrivateKeyID == nil {
		return nil
	}
	keyID := *a.PrivateKeyID

	checks := []struct {
		table string
		where func(q *db.Query) *db.Query
	}{
		{"servers", func(q *db.Query) *db.Query { return q.WhereNull("deleted_at") }},
		{"applications", func(q *db.Query) *db.Query { return q.WhereNull("deleted_at") }},
		{"github_apps", func(q *db.Query) *db.Query { return q.Where("id", "!=", a.ID) }},
		{"gitlab_apps", func(q *db.Query) *db.Query { return q }},
		{"gitea_apps", func(q *db.Query) *db.Query { return q }},
	}
	for _, check := range checks {
		used, err := check.where(db.Table(check.table).Where("private_key_id", "=", keyID)).Exists(ctx)
		if err != nil {
			return fmt.Errorf("check private key %d on %s: %w", keyID, check.table, err)
		}
		if used {
			return nil
		}
	}

	if _, err := db.Table("private_keys").Where("id", "=", keyID).Delete(ctx); err != nil {
		return fmt.Errorf("delete private key %d: %w", keyID, err)
	}

	return nil
}

// GithubAppsOwnedByTeam keeps a team's GitHub Apps and the instance-wide ones.
func GithubAppsOwnedByTeam(teamID int64) func(*model.Builder[GithubApp]) *model.Builder[GithubApp] {
	return func(q *model.Builder[GithubApp]) *model.Builder[GithubApp] {
		return q.WhereGroup(func(group *model.Builder[GithubApp]) *model.Builder[GithubApp] {
			return group.WhereEq("team_id", teamID).OrWhereEq("is_system_wide", true)
		})
	}
}

// CanSyncDeployments reports whether Coolify can create GitHub Deployments and
// their statuses with this App.
func (a *GithubApp) CanSyncDeployments() bool {
	return !a.IsPublic && len(a.MissingDeploymentRequirements()) == 0
}

// MissingDeploymentRequirements returns the permissions GitHub deployments need
// but the App does not have.
func (a *GithubApp) MissingDeploymentRequirements() []string {
	if a.Deployments != nil && *a.Deployments == "write" {
		return nil
	}

	return []string{`Repository permission "Deployments": write`}
}

// MissingRunnerRequirements returns the permissions and webhook events GitHub
// Actions runners need but the App does not have.
func (a *GithubApp) MissingRunnerRequirements() []string {
	var missing []string
	if a.Organization == nil || *a.Organization == "" {
		missing = append(missing, "An organization (runners are registered at organization level)")
	}
	if a.OrganizationSelfHostedRunners == nil || *a.OrganizationSelfHostedRunners != "write" {
		missing = append(missing, `Organization permission "Self-hosted runners": write`)
	}
	if a.Actions == nil || (*a.Actions != "read" && *a.Actions != "write") {
		missing = append(missing, `Repository permission "Actions": read`)
	}
	if a.WebhookEvents == nil || !slices.Contains(a.WebhookEvents.V, "workflow_job") {
		missing = append(missing, `Webhook event "Workflow job"`)
	}

	return missing
}

// IsConnected reports whether the App has been registered and installed. A
// public source needs no installation credentials.
func (a *GithubApp) IsConnected() bool {
	if a.IsPublic {
		return true
	}

	return a.AppID != nil && a.InstallationID != nil
}
