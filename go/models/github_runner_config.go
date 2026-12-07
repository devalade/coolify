package models

import (
	"context"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
)

// GithubRunnerDockerMode is how a runner container reaches Docker.
type GithubRunnerDockerMode string

const (
	// RunnerDockerDind gives each job a privileged Docker daemon in a sidecar.
	RunnerDockerDind GithubRunnerDockerMode = "dind"
	// RunnerDockerSysbox gives each job an unprivileged Docker daemon in a
	// Sysbox sidecar.
	RunnerDockerSysbox GithubRunnerDockerMode = "sysbox"
	// RunnerDockerNone gives a job no Docker access.
	RunnerDockerNone GithubRunnerDockerMode = "none"
)

// DefaultGithubRunnerImage is config('constants.github_runner.image').
const DefaultGithubRunnerImage = "ghcr.io/actions/actions-runner:latest"

// RunnerDefaultLabels are the labels every Coolify runner registers in
// addition to its custom labels. Do not modify the slice.
var RunnerDefaultLabels = []string{"self-hosted", "linux"}

// GithubRunnerConfig holds how one server runs GitHub Actions runners for a
// GitHub App.
type GithubRunnerConfig struct {
	ID                  int64                  `json:"id"`
	UUID                string                 `json:"uuid"`
	ServerID            int64                  `json:"server_id"`
	GithubAppID         int64                  `json:"github_app_id"`
	Labels              db.JSON[[]string]      `json:"labels"`
	IsEnabled           *bool                  `json:"is_enabled" db:",default"`
	IsDedicated         bool                   `json:"is_dedicated" db:",default"`
	MaxRunners          int32                  `json:"max_runners" db:",default"`
	DockerMode          GithubRunnerDockerMode `json:"docker_mode" db:",default"`
	RunnerImage         *string                `json:"runner_image"`
	CPULimit            *string                `json:"cpu_limit"`
	MemoryLimit         *string                `json:"memory_limit"`
	CapacityWaitTimeout int32                  `json:"capacity_wait_timeout" db:",default"`
	IdleTimeout         int32                  `json:"idle_timeout" db:",default"`
	JobTimeout          int32                  `json:"job_timeout" db:",default"`
	CreatedAt           *time.Time             `json:"created_at"`
	UpdatedAt           *time.Time             `json:"updated_at"`
	AllowPullRequests   bool                   `json:"allow_pull_requests" db:",default"`

	GithubApp  *GithubApp              `json:"github_app,omitzero" model:"belongs_to"`
	Executions []GithubRunnerExecution `json:"executions,omitzero" model:"has_many"`
}

// Creating gives the row the public id the PHP BaseModel sets on insert and
// stores an empty label list as [] rather than NULL.
func (c *GithubRunnerConfig) Creating(_ context.Context) error {
	if c.UUID == "" {
		c.UUID = newPublicID()
	}
	if c.Labels.V == nil {
		c.Labels.V = []string{}
	}

	return nil
}

// Enabled reports whether runners may start from this config. A new config
// counts as enabled, which is the column default.
func (c *GithubRunnerConfig) Enabled() bool {
	return c.IsEnabled == nil || *c.IsEnabled
}

// AllowsPullRequests reports whether runners may take pull request jobs.
func (c *GithubRunnerConfig) AllowsPullRequests() bool {
	return c.AllowPullRequests
}

// RegisteredLabels returns the labels a runner registers at GitHub.
func (c *GithubRunnerConfig) RegisteredLabels() []string {
	labels := make([]string, 0, len(RunnerDefaultLabels)+len(c.Labels.V))
	seen := make(map[string]bool, cap(labels))
	add := func(label string) {
		if !seen[label] {
			seen[label] = true
			labels = append(labels, label)
		}
	}
	for _, label := range RunnerDefaultLabels {
		add(label)
	}
	for _, label := range c.Labels.V {
		add(strings.ToLower(label))
	}

	return labels
}

// MatchesLabels reports whether a job's requested labels should run on this
// config. A job matches when it asks for at least one custom label and every
// label it asks for is registered, so jobs that only ask for generic labels
// such as "self-hosted" are left for other runners.
func (c *GithubRunnerConfig) MatchesLabels(requestedLabels []string) bool {
	requested := lowerAll(requestedLabels)
	custom := lowerAll(c.Labels.V)

	sharesCustom := false
	for _, label := range requested {
		if containsString(custom, label) {
			sharesCustom = true

			break
		}
	}
	if !sharesCustom {
		return false
	}

	registered := c.RegisteredLabels()
	for _, label := range requested {
		if !containsString(registered, label) {
			return false
		}
	}

	return true
}

// OccupiedRunnerCount counts the runner containers of this config that are
// provisioning, idle or running.
func (c *GithubRunnerConfig) OccupiedRunnerCount(ctx context.Context) (int, error) {
	return model.Related[GithubRunnerExecution](c, "executions").
		WhereIn("status", OccupyingRunnerStatuses()).
		Count(ctx)
}

// RunnerImageOrDefault returns the image to run, or the instance default when
// the config does not pin a tag.
func (c *GithubRunnerConfig) RunnerImageOrDefault() string {
	if c.RunnerImage != nil && *c.RunnerImage != "" {
		return *c.RunnerImage
	}

	return DefaultGithubRunnerImage
}

func lowerAll(values []string) []string {
	lowered := make([]string, len(values))
	for i, value := range values {
		lowered[i] = strings.ToLower(value)
	}

	return lowered
}

func containsString(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}

	return false
}
