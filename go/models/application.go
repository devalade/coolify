package models

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/str"

	"app/internal/domains"
)

// ApplicationParserVersion is the compose parser version that a new
// application records, as the PHP creating hook sets it.
const ApplicationParserVersion = "5"

// BuildPackType is the build pack that turns an application into a container.
type BuildPackType string

const (
	BuildPackNixpacks      BuildPackType = "nixpacks"
	BuildPackRailpack      BuildPackType = "railpack"
	BuildPackStatic        BuildPackType = "static"
	BuildPackDockerfile    BuildPackType = "dockerfile"
	BuildPackDockerCompose BuildPackType = "dockercompose"
	BuildPackDockerImage   BuildPackType = "dockerimage"
)

// HTTPBasicAuthHashAlgorithm is how the proxy hashes the HTTP basic auth
// password.
type HTTPBasicAuthHashAlgorithm string

const (
	HTTPBasicAuthBcrypt   HTTPBasicAuthHashAlgorithm = "bcrypt"
	HTTPBasicAuthArgon2id HTTPBasicAuthHashAlgorithm = "argon2id"
)

// Application is a deployed app of an environment. Its settings row holds the
// flags that every screen reads, and its destination and source columns point
// at the proxy network and the Git provider.
type Application struct {
	ID                              int64                      `json:"id" db:"id"`
	RepositoryProjectID             *int32                     `json:"repository_project_id" db:"repository_project_id"`
	UUID                            string                     `json:"uuid" db:"uuid"`
	Name                            string                     `json:"name" db:"name"`
	FQDN                            *string                    `json:"fqdn" db:"fqdn"`
	ConfigHash                      *string                    `json:"config_hash" db:"config_hash"`
	GitRepository                   string                     `json:"git_repository" db:"git_repository"`
	GitBranch                       string                     `json:"git_branch" db:"git_branch"`
	GitCommitSha                    string                     `json:"git_commit_sha" db:"git_commit_sha,default"`
	GitFullURL                      *string                    `json:"git_full_url" db:"git_full_url"`
	DockerRegistryImageName         *string                    `json:"docker_registry_image_name" db:"docker_registry_image_name"`
	DockerRegistryImageTag          *string                    `json:"docker_registry_image_tag" db:"docker_registry_image_tag"`
	BuildPack                       BuildPackType              `json:"build_pack" db:"build_pack"`
	StaticImage                     string                     `json:"static_image" db:"static_image,default"`
	InstallCommand                  *string                    `json:"-" db:"install_command"`
	BuildCommand                    *string                    `json:"-" db:"build_command"`
	StartCommand                    *string                    `json:"-" db:"start_command"`
	PortsExposes                    *string                    `json:"ports_exposes" db:"ports_exposes"`
	PortsMappings                   *string                    `json:"ports_mappings" db:"ports_mappings"`
	BaseDirectory                   string                     `json:"base_directory" db:"base_directory,default"`
	PublishDirectory                *string                    `json:"publish_directory" db:"publish_directory"`
	HealthCheckPath                 string                     `json:"health_check_path" db:"health_check_path,default"`
	HealthCheckPort                 *string                    `json:"health_check_port" db:"health_check_port"`
	HealthCheckHost                 string                     `json:"health_check_host" db:"health_check_host,default"`
	HealthCheckMethod               string                     `json:"health_check_method" db:"health_check_method,default"`
	HealthCheckReturnCode           int32                      `json:"health_check_return_code" db:"health_check_return_code,default"`
	HealthCheckScheme               string                     `json:"health_check_scheme" db:"health_check_scheme,default"`
	HealthCheckResponseText         *string                    `json:"-" db:"health_check_response_text"`
	HealthCheckInterval             int32                      `json:"health_check_interval" db:"health_check_interval,default"`
	HealthCheckTimeout              int32                      `json:"health_check_timeout" db:"health_check_timeout,default"`
	HealthCheckRetries              int32                      `json:"health_check_retries" db:"health_check_retries,default"`
	HealthCheckStartPeriod          int32                      `json:"health_check_start_period" db:"health_check_start_period,default"`
	LimitsMemory                    string                     `json:"limits_memory" db:"limits_memory,default"`
	LimitsMemorySwap                string                     `json:"limits_memory_swap" db:"limits_memory_swap,default"`
	LimitsMemorySwappiness          int32                      `json:"limits_memory_swappiness" db:"limits_memory_swappiness,default"`
	LimitsMemoryReservation         string                     `json:"limits_memory_reservation" db:"limits_memory_reservation,default"`
	LimitsCpus                      string                     `json:"limits_cpus" db:"limits_cpus,default"`
	LimitsCpuset                    *string                    `json:"limits_cpuset" db:"limits_cpuset"`
	LimitsCPUShares                 int32                      `json:"limits_cpu_shares" db:"limits_cpu_shares,default"`
	Status                          string                     `json:"status" db:"status,default"`
	PreviewURLTemplate              string                     `json:"preview_url_template" db:"preview_url_template,default"`
	DestinationType                 *string                    `json:"destination_type" db:"destination_type"`
	DestinationID                   *int64                     `json:"destination_id" db:"destination_id"`
	SourceType                      *string                    `json:"source_type" db:"source_type"`
	SourceID                        *int64                     `json:"source_id" db:"source_id"`
	PrivateKeyID                    *int64                     `json:"private_key_id" db:"private_key_id"`
	EnvironmentID                   int64                      `json:"environment_id" db:"environment_id"`
	CreatedAt                       *time.Time                 `json:"created_at" db:"created_at"`
	UpdatedAt                       *time.Time                 `json:"updated_at" db:"updated_at"`
	Description                     *string                    `json:"description" db:"description"`
	Dockerfile                      *string                    `json:"-" db:"dockerfile"`
	HealthCheckEnabled              bool                       `json:"health_check_enabled" db:"health_check_enabled,default"`
	DockerfileLocation              *string                    `json:"dockerfile_location" db:"dockerfile_location"`
	CustomLabels                    *string                    `json:"-" db:"custom_labels"`
	DockerfileTargetBuild           *string                    `json:"dockerfile_target_build" db:"dockerfile_target_build"`
	ManualWebhookSecretGithub       *crypt.Encrypted[string]   `json:"-" db:"manual_webhook_secret_github"`
	ManualWebhookSecretGitlab       *crypt.Encrypted[string]   `json:"-" db:"manual_webhook_secret_gitlab"`
	DockerComposeLocation           *string                    `json:"docker_compose_location" db:"docker_compose_location,default"`
	DockerCompose                   *string                    `json:"-" db:"docker_compose"`
	DockerComposeRaw                *string                    `json:"-" db:"docker_compose_raw"`
	DockerComposeDomains            *string                    `json:"docker_compose_domains" db:"docker_compose_domains"`
	DeletedAt                       *time.Time                 `json:"deleted_at" db:"deleted_at"`
	DockerComposeCustomStartCommand *string                    `json:"-" db:"docker_compose_custom_start_command"`
	DockerComposeCustomBuildCommand *string                    `json:"-" db:"docker_compose_custom_build_command"`
	SwarmReplicas                   int32                      `json:"swarm_replicas" db:"swarm_replicas,default"`
	SwarmPlacementConstraints       *string                    `json:"swarm_placement_constraints" db:"swarm_placement_constraints"`
	ManualWebhookSecretBitbucket    *crypt.Encrypted[string]   `json:"-" db:"manual_webhook_secret_bitbucket"`
	CustomDockerRunOptions          *string                    `json:"-" db:"custom_docker_run_options"`
	PostDeploymentCommand           *string                    `json:"-" db:"post_deployment_command"`
	PostDeploymentCommandContainer  *string                    `json:"post_deployment_command_container" db:"post_deployment_command_container"`
	PreDeploymentCommand            *string                    `json:"-" db:"pre_deployment_command"`
	PreDeploymentCommandContainer   *string                    `json:"pre_deployment_command_container" db:"pre_deployment_command_container"`
	WatchPaths                      *string                    `json:"watch_paths" db:"watch_paths"`
	CustomHealthcheckFound          bool                       `json:"custom_healthcheck_found" db:"custom_healthcheck_found,default"`
	ManualWebhookSecretGitea        *crypt.Encrypted[string]   `json:"-" db:"manual_webhook_secret_gitea"`
	Redirect                        string                     `json:"redirect" db:"redirect,default"`
	ComposeParsingVersion           string                     `json:"compose_parsing_version" db:"compose_parsing_version,default"`
	LastOnlineAt                    time.Time                  `json:"last_online_at" db:"last_online_at,default"`
	CustomNginxConfiguration        *string                    `json:"-" db:"custom_nginx_configuration"`
	CustomNetworkAliases            *string                    `json:"custom_network_aliases" db:"custom_network_aliases"`
	IsHTTPBasicAuthEnabled          bool                       `json:"is_http_basic_auth_enabled" db:"is_http_basic_auth_enabled,default"`
	HTTPBasicAuthUsername           *string                    `json:"http_basic_auth_username" db:"http_basic_auth_username"`
	HTTPBasicAuthPassword           *crypt.Encrypted[string]   `json:"-" db:"http_basic_auth_password"`
	RestartCount                    int32                      `json:"restart_count" db:"restart_count,default"`
	LastRestartAt                   *time.Time                 `json:"last_restart_at" db:"last_restart_at"`
	LastRestartType                 *string                    `json:"last_restart_type" db:"last_restart_type"`
	HealthCheckType                 string                     `json:"health_check_type" db:"health_check_type,default"`
	HealthCheckCommand              *string                    `json:"-" db:"health_check_command"`
	MaxRestartCount                 int32                      `json:"max_restart_count" db:"max_restart_count,default"`
	NoindexDomains                  *db.JSON[[]string]         `json:"-" db:"noindex_domains"`
	DomainDNSStatuses               *db.JSON[map[string]any]   `json:"-" db:"domain_dns_statuses"`
	ContainerPresent                *bool                      `json:"container_present" db:"container_present"`
	RestartLimitReached             bool                       `json:"restart_limit_reached" db:"restart_limit_reached,default"`
	DomainPortOverrides             *db.JSON[map[string]int]   `json:"-" db:"domain_port_overrides"`
	IsMaintenanceEnabled            bool                       `json:"is_maintenance_enabled" db:"is_maintenance_enabled,default"`
	MaintenancePage                 *string                    `json:"maintenance_page" db:"maintenance_page"`
	HTTPBasicAuthHashAlgorithm      HTTPBasicAuthHashAlgorithm `json:"http_basic_auth_hash_algorithm" db:"http_basic_auth_hash_algorithm,default"`
	HTTPBasicAuthBcryptCost         int16                      `json:"http_basic_auth_bcrypt_cost" db:"http_basic_auth_bcrypt_cost,default"`
	HTTPBasicAuthArgon2idMemoryCost int32                      `json:"http_basic_auth_argon2id_memory_cost" db:"http_basic_auth_argon2id_memory_cost,default"`
	HTTPBasicAuthArgon2idTimeCost   int16                      `json:"http_basic_auth_argon2id_time_cost" db:"http_basic_auth_argon2id_time_cost,default"`
	GitHTTPSUsername                *string                    `json:"git_https_username" db:"git_https_username"`
	GitHTTPSPassword                *crypt.Encrypted[string]   `json:"-" db:"git_https_password"`
	DockerComposeImageOverrides     *db.JSON[map[string]any]   `json:"-" db:"docker_compose_image_overrides"`
	GitSSHKnownHosts                *string                    `json:"git_ssh_known_hosts" db:"git_ssh_known_hosts"`

	Settings           *ApplicationSetting            `json:"settings,omitzero" model:"has_one"`
	Environment        *Environment                   `json:"environment,omitzero" model:"belongs_to"`
	PrivateKey         *PrivateKey                    `json:"private_key,omitzero" model:"belongs_to"`
	Previews           []ApplicationPreview           `json:"previews,omitzero" model:"has_many,scope=M05PreviewsNewestFirst"`
	AdditionalServers  []ApplicationAdditionalServer  `json:"additional_servers,omitzero" model:"belongs_to_many,table=additional_destinations,parent_column=application_id,related_column=server_id"`
	AdditionalNetworks []ApplicationAdditionalNetwork `json:"additional_networks,omitzero" model:"belongs_to_many,table=additional_destinations,parent_column=application_id,related_column=standalone_docker_id"`
}

// ApplicationAdditionalDestination is the row of additional_destinations that
// links an application to a second server or network.
type ApplicationAdditionalDestination struct {
	StandaloneDockerID int64      `json:"standalone_docker_id"`
	ServerID           int64      `json:"server_id"`
	Status             string     `json:"status"`
	CreatedAt          *time.Time `json:"created_at"`
	UpdatedAt          *time.Time `json:"updated_at"`
}

// ApplicationAdditionalServer is a second server of an application, with the
// link row that holds its deployment status.
type ApplicationAdditionalServer struct {
	Server
	Join ApplicationAdditionalDestination `json:"pivot" model:"join"`
}

// ApplicationAdditionalNetwork is a second Docker network of an application,
// with the link row that holds its deployment status.
type ApplicationAdditionalNetwork struct {
	StandaloneDocker
	Join ApplicationAdditionalDestination `json:"pivot" model:"join"`
}

var (
	m05GitlabAppMorph = `App\Models\GitlabApp`
	m05GiteaAppMorph  = `App\Models\GiteaApp`
)

// Creating gives the row its public id, the manual webhook secrets, and the
// parser version that the PHP creating hook sets. It also applies the setters
// that a create would otherwise skip.
func (a *Application) Creating(_ context.Context) error {
	a.UUID = ensurePublicID(a.UUID)
	if a.ManualWebhookSecretGithub == nil {
		a.ManualWebhookSecretGithub = m05EncryptedSecret()
	}
	if a.ManualWebhookSecretGitlab == nil {
		a.ManualWebhookSecretGitlab = m05EncryptedSecret()
	}
	if a.ManualWebhookSecretBitbucket == nil {
		a.ManualWebhookSecretBitbucket = m05EncryptedSecret()
	}
	if a.ManualWebhookSecretGitea == nil {
		a.ManualWebhookSecretGitea = m05EncryptedSecret()
	}
	a.ComposeParsingVersion = ApplicationParserVersion

	a.GitRepository = strings.TrimSpace(a.GitRepository)
	a.GitBranch = strings.TrimSpace(a.GitBranch)
	a.GitCommitSha = strings.TrimSpace(a.GitCommitSha)
	a.InstallCommand = m05TrimStringPointer(a.InstallCommand)
	a.BuildCommand = m05TrimStringPointer(a.BuildCommand)
	a.StartCommand = m05TrimStringPointer(a.StartCommand)
	a.BaseDirectory = NormalizeBaseDirectory(a.BaseDirectory)
	if a.PublishDirectory != nil {
		a.PublishDirectory = NormalizePublishDirectory(*a.PublishDirectory)
	}
	a.DockerfileLocation = m05NormalizeDockerfileLocation(a.DockerfileLocation, a.BuildPack)
	a.DockerComposeLocation = NormalizeDockerComposeLocation(a.DockerComposeLocation)
	if a.CustomNginxConfiguration != nil {
		encoded := base64.StdEncoding.EncodeToString([]byte(*a.CustomNginxConfiguration))
		a.CustomNginxConfiguration = &encoded
	}
	if a.WatchPaths != nil {
		a.WatchPaths = NormalizeWatchPaths(*a.WatchPaths)
	}
	a.CustomNetworkAliases = NormalizeCustomNetworkAliases(a.CustomNetworkAliases)
	a.normalizeFQDN()
	if a.Status != "" {
		a.Status = m05NormalizeApplicationStatus(a.Status)
		a.LastOnlineAt = time.Now().UTC()
	}

	return nil
}

// Updating applies the PHP saving hook to an update: it trims the commands and
// Git fields, normalizes the domains, stores the derived forms of the fields
// with an accessor, and refreshes last_online_at when the status changes.
func (a *Application) Updating(_ context.Context, values db.Values) error {
	for _, column := range []string{"git_repository", "git_branch", "git_commit_sha"} {
		if value, ok := values[column].(string); ok {
			values[column] = strings.TrimSpace(value)
		}
	}
	for _, column := range []string{"install_command", "build_command", "start_command"} {
		if value, ok := values[column].(string); ok {
			values[column] = strings.TrimSpace(value)
		}
	}
	if value, ok := values["base_directory"].(string); ok {
		values["base_directory"] = NormalizeBaseDirectory(value)
	}
	if value, ok := values["publish_directory"].(string); ok {
		if value == "" {
			values["publish_directory"] = nil
		} else {
			values["publish_directory"] = NormalizePublishDirectory(value)
		}
	}
	if value, ok := values["dockerfile_location"].(string); ok {
		values["dockerfile_location"] = m05NormalizeDockerfileLocation(&value, a.BuildPack)
	}
	if value, ok := values["docker_compose_location"].(string); ok {
		values["docker_compose_location"] = NormalizeDockerComposeLocation(&value)
	}
	if raw, ok := values["fqdn"]; ok {
		value, _ := raw.(string)
		existing := map[string]int{}
		if a.DomainPortOverrides != nil {
			existing = a.DomainPortOverrides.V
		}
		normalized := domains.NormalizePortOverrides(value, existing)
		values["fqdn"] = normalized.FQDN
		if normalized.Overrides != nil {
			values["domain_port_overrides"] = db.NewJSON(normalized.Overrides)
		} else {
			values["domain_port_overrides"] = nil
		}
		values["noindex_domains"] = a.syncedNoindexDomains(values)
	}
	if value, ok := values["custom_nginx_configuration"]; ok {
		switch value := value.(type) {
		case nil:
			values["custom_nginx_configuration"] = nil
		case string:
			if value == "" {
				values["custom_nginx_configuration"] = nil
			} else {
				values["custom_nginx_configuration"] = base64.StdEncoding.EncodeToString([]byte(value))
			}
		}
	}
	if value, ok := values["watch_paths"].(string); ok {
		values["watch_paths"] = NormalizeWatchPaths(value)
	}
	if value, ok := values["custom_network_aliases"]; ok {
		switch value := value.(type) {
		case nil:
			values["custom_network_aliases"] = nil
		case string:
			values["custom_network_aliases"] = NormalizeCustomNetworkAliases(&value)
		}
	}
	if status, ok := values["status"].(string); ok {
		normalized := m05NormalizeApplicationStatus(status)
		values["status"] = normalized
		if normalized != a.Status {
			values["last_online_at"] = time.Now().UTC()
		}
	}
	if buildPack, ok := values["build_pack"].(BuildPackType); ok {
		m05ClearFieldsOfOldBuildPack(values, a.BuildPack, buildPack)
	} else if buildPack, ok := values["build_pack"].(string); ok {
		m05ClearFieldsOfOldBuildPack(values, a.BuildPack, BuildPackType(buildPack))
	}

	return nil
}

// Trashed reports whether the application is soft-deleted. Laravel Go has no
// soft-delete scope, so a list applies ApplicationsNotDeleted.
func (a *Application) Trashed() bool {
	return a.DeletedAt != nil
}

// Type is the resource type that an application reports in audits and logs.
func (a *Application) Type() string {
	return "application"
}

// FQDNs splits the stored domain list the way the PHP fqdns accessor does.
func (a *Application) FQDNs() []string {
	if a.FQDN == nil {
		return nil
	}

	return strings.Split(*a.FQDN, ",")
}

// PortsExposesArray splits the exposed ports.
func (a *Application) PortsExposesArray() []string {
	if a.PortsExposes == nil {
		return nil
	}

	return strings.Split(*a.PortsExposes, ",")
}

// PortsMappingsArray splits the published ports.
func (a *Application) PortsMappingsArray() []string {
	if a.PortsMappings == nil {
		return nil
	}

	return strings.Split(*a.PortsMappings, ",")
}

// IsRunning reports whether Docker says the container runs.
func (a *Application) IsRunning() bool {
	return strings.HasPrefix(a.Status, "running")
}

// IsExited reports whether Docker says the container stopped.
func (a *Application) IsExited() bool {
	return strings.HasPrefix(a.Status, "exited")
}

// RealStatus is the stored status value, before the status accessor adds a
// health suffix.
func (a *Application) RealStatus() string {
	return a.Status
}

// NormalizedStatus returns the "status:health" form of the PHP status
// accessor for an application without additional servers.
func (a *Application) NormalizedStatus() string {
	return m05NormalizeApplicationStatus(a.Status)
}

// NormalizedStatusWith returns the "status:health" form of the PHP status
// accessor, including the statuses of the additional servers. A different
// status on one of them makes the status degraded, and a different health
// makes the health unhealthy.
func (a *Application) NormalizedStatusWith(additional []string) string {
	if len(additional) == 0 {
		return m05NormalizeApplicationStatus(a.Status)
	}

	complexStatus := a.Status
	complexHealth := "unhealthy"
	if status, health, ok := m05SplitApplicationStatus(a.Status); ok {
		complexStatus, complexHealth = status, health
	}
	mainStatus, mainHealth := complexStatus, complexHealth
	for _, value := range additional {
		status, health, ok := m05SplitApplicationStatus(value)
		if !ok {
			status, health = value, ""
		}
		if status != mainStatus {
			complexStatus = "degraded"
		}
		if health != "" && health != mainHealth {
			complexHealth = "unhealthy"
		}
	}

	return complexStatus + ":" + complexHealth
}

// StoppedAfterRestartLimit reports whether Coolify stopped a container that
// reached its restart limit.
func (a *Application) StoppedAfterRestartLimit() bool {
	return strings.HasPrefix(a.Status, "exited") && a.ContainerPresent != nil && *a.ContainerPresent && a.RestartLimitReached
}

// RestartLimitMaximum is the restart count after which Coolify stops the
// container.
func (a *Application) RestartLimitMaximum() int {
	return int(a.MaxRestartCount)
}

// IsForceHTTPSEnabled reports whether the proxy redirects http to https.
func (a *Application) IsForceHTTPSEnabled() bool {
	return a.Settings != nil && a.Settings.IsForceHTTPSEnabled
}

// IsPermanentRedirectEnabled reports whether proxy redirects use a permanent
// status code.
func (a *Application) IsPermanentRedirectEnabled() bool {
	return a.Settings != nil && a.Settings.IsPermanentRedirectEnabled
}

// IsStripprefixEnabled reports whether the proxy strips a path prefix.
func (a *Application) IsStripprefixEnabled() bool {
	if a.Settings == nil {
		return true
	}

	return a.Settings.IsStripprefixEnabled
}

// IsGzipEnabled reports whether the proxy compresses responses.
func (a *Application) IsGzipEnabled() bool {
	if a.Settings == nil {
		return true
	}

	return a.Settings.IsGzipEnabled
}

// IsLogDrainEnabled reports whether the application sends logs to a drain.
func (a *Application) IsLogDrainEnabled() bool {
	return a.Settings != nil && a.Settings.IsLogDrainEnabled
}

// RedactsAllEnvValuesInLogs reports whether deployment logs hide every
// environment value or only the locked ones.
func (a *Application) RedactsAllEnvValuesInLogs() bool {
	if a.Settings == nil {
		return true
	}

	return a.Settings.RedactAllEnvValuesInLogs
}

// IsDeployable reports whether a Git webhook deploys a new commit.
func (a *Application) IsDeployable() bool {
	return a.Settings != nil && a.Settings.IsAutoDeployEnabled
}

// IsPRDeployable reports whether a webhook deploys a pull request preview.
func (a *Application) IsPRDeployable() bool {
	return a.Settings != nil && a.Settings.IsPreviewDeploymentsEnabled
}

// IsHealthcheckDisabled reports whether the application turns the container
// health check off.
func (a *Application) IsHealthcheckDisabled() bool {
	return !a.HealthCheckEnabled
}

// GitBased reports whether a deployment clones a repository.
func (a *Application) GitBased() bool {
	if a.Dockerfile != nil && *a.Dockerfile != "" {
		return false
	}

	return a.BuildPack != BuildPackDockerImage
}

// CouldSetBuildCommands reports whether the build pack lets the user override
// the install and build commands.
func (a *Application) CouldSetBuildCommands() bool {
	return a.BuildPack == BuildPackNixpacks || a.BuildPack == BuildPackRailpack
}

// SupportsBuildServer reports whether a dedicated build server can build the
// application. A Docker image application builds nothing and a Compose
// application never uses a build server.
func (a *Application) SupportsBuildServer() bool {
	return a.BuildPack != BuildPackDockerImage && a.BuildPack != BuildPackDockerCompose
}

// IsBuildServerEnabled reports whether the setting asks for a build server and
// the build pack supports one.
func (a *Application) IsBuildServerEnabled() bool {
	return a.SupportsBuildServer() && a.Settings != nil && a.Settings.IsBuildServerEnabled
}

// MustBuildOnBuildServer reports whether a deployments-only server cannot
// build the application, so a build server must.
func (a *Application) MustBuildOnBuildServer(server *Server) bool {
	return !server.CanBuildApplications() && a.SupportsBuildServer()
}

// DeploymentType names the credential a deployment clones with: a private key,
// a Git App source, or neither.
func (a *Application) DeploymentType() string {
	if a.PrivateKeyID != nil && *a.PrivateKeyID > 0 {
		return "deploy_key"
	}
	if a.SourceID != nil && a.SourceType != nil {
		return "source"
	}
	if a.PrivateKeyID != nil && *a.PrivateKeyID == 0 {
		return "deploy_key"
	}

	return "other"
}

// IsGithubAppSource reports whether the application deploys through a GitHub
// App.
func (a *Application) IsGithubAppSource() bool {
	return a.SourceID != nil && a.SourceType != nil && *a.SourceType == GithubAppMorphName
}

// IsPublicRepository loads the application's source and reports whether the
// repository is public. A deploy-key application has no source, so it is not
// public.
// A missing source row counts as private, as PHP's data_get('source.is_public') does.
func (a *Application) IsPublicRepository(ctx context.Context) (bool, error) {
	if a.SourceID == nil || a.SourceType == nil {
		return false, nil
	}

	switch *a.SourceType {
	case GithubAppMorphName:
		source, err := model.Find[GithubApp](ctx, *a.SourceID)
		if db.IsNotFound(err) {
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("load the GitHub source %d: %w", *a.SourceID, err)
		}

		return source.IsPublic, nil
	case m05GitlabAppMorph:
		source, err := model.Find[GitlabApp](ctx, *a.SourceID)
		if db.IsNotFound(err) {
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("load the GitLab source %d: %w", *a.SourceID, err)
		}

		return source.IsPublic, nil
	case m05GiteaAppMorph:
		source, err := model.Find[GiteaApp](ctx, *a.SourceID)
		if db.IsNotFound(err) {
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("load the Gitea source %d: %w", *a.SourceID, err)
		}

		return source.IsPublic, nil
	}

	return false, nil
}

// SupportsWatchPaths reports whether a Git webhook can filter deployments by
// watch paths. A public repository gets no webhook, and a deploy-key
// application has no source but still receives manual webhooks.
func (a *Application) SupportsWatchPaths(ctx context.Context) (bool, error) {
	if !a.GitBased() {
		return false, nil
	}
	public, err := a.IsPublicRepository(ctx)
	if err != nil {
		return false, err
	}

	return !public, nil
}

// DeploymentQueueRecords returns the deployments of the application. The
// application_id column is varchar, and Laravel Go binds an int key as int8, so
// this is a method instead of a has_many relationship: it compares the id as
// text.
func (a *Application) DeploymentQueueRecords(ctx context.Context) ([]ApplicationDeploymentQueue, error) {
	return model.Query[ApplicationDeploymentQueue]().
		WhereEq("application_id", fmt.Sprint(a.ID)).
		OrderByDesc("created_at").
		OrderByDesc("id").
		Get(ctx)
}

// IsDeploymentInProgress reports whether a deployment of the application is
// queued or running.
func (a *Application) IsDeploymentInProgress(ctx context.Context) (bool, error) {
	return model.Query[ApplicationDeploymentQueue]().
		WhereEq("application_id", fmt.Sprint(a.ID)).
		WhereIn("status", []string{string(DeploymentQueued), string(DeploymentInProgress)}).
		Exists(ctx)
}

// LastSuccessfulDeployment returns the newest finished deployment of the
// application itself, without a pull request.
func (a *Application) LastSuccessfulDeployment(ctx context.Context) (*ApplicationDeploymentQueue, error) {
	deployment, err := model.Query[ApplicationDeploymentQueue]().
		WhereEq("application_id", fmt.Sprint(a.ID)).
		WhereEq("status", string(DeploymentFinished)).
		WhereEq("pull_request_id", 0).
		OrderByDesc("created_at").
		OrderByDesc("id").
		First(ctx)
	if err != nil {
		return nil, m05NotFoundOr(err)
	}

	return &deployment, nil
}

// HasDeploymentsInLastDays reports whether the application deployed within the
// given number of days.
func (a *Application) HasDeploymentsInLastDays(ctx context.Context, days int) (bool, error) {
	return model.Query[ApplicationDeploymentQueue]().
		WhereEq("application_id", fmt.Sprint(a.ID)).
		WhereGe("created_at", time.Now().UTC().AddDate(0, 0, -days)).
		Exists(ctx)
}

// DestinationServer returns the server of the destination network, or nil
// when the destination is missing. The destination is polymorphic in PHP, so
// it is resolved through destination_type until the morph map of M-16.
func (a *Application) DestinationServer(ctx context.Context) (*Server, error) {
	if a.DestinationID == nil || a.DestinationType == nil {
		return nil, nil
	}

	var serverID int64
	switch *a.DestinationType {
	case `App\Models\StandaloneDocker`:
		destination, err := model.Find[StandaloneDocker](ctx, *a.DestinationID)
		if err != nil {
			return nil, m05NotFoundOr(err)
		}
		serverID = destination.ServerID
	case `App\Models\SwarmDocker`:
		destination, err := model.Find[SwarmDocker](ctx, *a.DestinationID)
		if err != nil {
			return nil, m05NotFoundOr(err)
		}
		serverID = destination.ServerID
	default:
		return nil, nil
	}

	server, err := model.Query[Server]().With("settings").Find(ctx, serverID)
	if err != nil {
		return nil, fmt.Errorf("load destination server %d: %w", serverID, err)
	}

	return &server, nil
}

// AdditionalServerRecords returns the second servers of the application.
func (a *Application) AdditionalServerRecords(ctx context.Context) ([]Server, error) {
	return model.Related[Server](a, "additional_servers").Get(ctx)
}

// MaintenanceServers returns the primary and the additional servers of the
// application, each once.
func (a *Application) MaintenanceServers(ctx context.Context) ([]Server, error) {
	server, err := a.DestinationServer(ctx)
	if err != nil {
		return nil, err
	}
	additional, err := a.AdditionalServerRecords(ctx)
	if err != nil {
		return nil, err
	}

	servers := make([]Server, 0, len(additional)+1)
	if server != nil {
		servers = append(servers, *server)
	}
	for _, candidate := range additional {
		if !slices.ContainsFunc(servers, func(existing Server) bool { return existing.ID == candidate.ID }) {
			servers = append(servers, candidate)
		}
	}

	return servers, nil
}

// ServerStatus reports whether the primary server and every additional server
// are functional, the value the PHP server_status attribute appends.
func (a *Application) ServerStatus(ctx context.Context) (bool, error) {
	server, err := a.DestinationServer(ctx)
	if err != nil {
		return false, err
	}
	if server == nil || !server.IsFunctional() {
		return false, nil
	}

	additional, err := a.AdditionalServerRecords(ctx)
	if err != nil {
		return false, err
	}
	if err := model.LoadMany(ctx, additional, "settings"); err != nil {
		return false, fmt.Errorf("load the additional server settings: %w", err)
	}
	for i := range additional {
		if !additional[i].IsFunctional() {
			return false, nil
		}
	}

	return true, nil
}

// DeploymentServer returns the server of a deployment when it is the
// destination server or an additional server of the application.
func (a *Application) DeploymentServer(ctx context.Context, deployment *ApplicationDeploymentQueue) (*Server, error) {
	if deployment.ServerID == nil {
		return nil, nil
	}
	servers, err := a.MaintenanceServers(ctx)
	if err != nil {
		return nil, err
	}
	for i := range servers {
		if servers[i].ID == int64(*deployment.ServerID) {
			return &servers[i], nil
		}
	}

	return nil, nil
}

// NginxConfiguration decodes the stored base64 custom Nginx configuration, as
// the PHP accessor does.
func (a *Application) NginxConfiguration() *string {
	if a.CustomNginxConfiguration == nil {
		return nil
	}
	decoded, err := base64.StdEncoding.DecodeString(*a.CustomNginxConfiguration)
	if err != nil {
		return a.CustomNginxConfiguration
	}
	value := string(decoded)

	return &value
}

// CustomNetworkAliasesValue returns the aliases as the comma-separated string
// that the PHP accessor shows.
func (a *Application) CustomNetworkAliasesValue() *string {
	aliases := a.CustomNetworkAliasesList()
	if aliases == nil {
		return nil
	}
	value := strings.Join(aliases, ",")

	return &value
}

// CustomNetworkAliasesList returns the stored aliases as a list, or nil when
// the column is NULL.
func (a *Application) CustomNetworkAliasesList() []string {
	if a.CustomNetworkAliases == nil {
		return nil
	}
	var aliases []string
	if err := json.Unmarshal([]byte(*a.CustomNetworkAliases), &aliases); err != nil {
		return nil
	}

	return aliases
}

// NoindexDomainsList returns the domains that carry the noindex header.
func (a *Application) NoindexDomainsList() []string {
	if a.NoindexDomains == nil {
		return nil
	}

	return a.NoindexDomains.V
}

// IsDomainNoindexed reports whether the domain carries the X-Robots-Tag
// noindex header.
func (a *Application) IsDomainNoindexed(domain string) bool {
	normalized := m05NormalizeNoindexDomain(domain)
	for _, candidate := range a.NoindexDomainsList() {
		if m05NormalizeNoindexDomain(candidate) == normalized {
			return true
		}
	}

	return false
}

// normalizeFQDN applies the PHP saving hook to the domains of the struct.
func (a *Application) normalizeFQDN() {
	if a.FQDN == nil {
		return
	}
	normalized := a.normalizedFQDN(*a.FQDN)
	a.FQDN = normalized
}

// normalizedFQDN drops the ports from the domains and keeps them in the
// override map, unless a Compose application has no domain at all.
func (a *Application) normalizedFQDN(value string) *string {
	if value == "" {
		return nil
	}
	existing := map[string]int{}
	if a.DomainPortOverrides != nil {
		existing = a.DomainPortOverrides.V
	}
	normalized := domains.NormalizePortOverrides(value, existing)
	if normalized.Overrides != nil {
		a.DomainPortOverrides = m05AsJSONColumn(normalized.Overrides)
	} else {
		a.DomainPortOverrides = nil
	}

	return normalized.FQDN
}

// syncedNoindexDomains drops the noindex flags of domains that the update
// removed, so re-adding a domain later does not restore an old flag.
func (a *Application) syncedNoindexDomains(values db.Values) *db.JSON[[]string] {
	if a.NoindexDomains == nil {
		return a.NoindexDomains
	}
	fqdn, _ := values["fqdn"].(*string)
	current := map[string]struct{}{}
	if fqdn != nil {
		for _, domain := range domains.ApplicationDomainList(*fqdn) {
			current[m05NormalizeNoindexDomain(domain)] = struct{}{}
		}
	}
	if a.DockerComposeDomains != nil {
		var compose map[string]any
		if err := json.Unmarshal([]byte(*a.DockerComposeDomains), &compose); err == nil {
			for _, entry := range compose {
				if text, ok := domains.ComposeDomainEntryString(entry); ok {
					for _, domain := range domains.ApplicationDomainList(text) {
						current[m05NormalizeNoindexDomain(domain)] = struct{}{}
					}
				}
			}
		}
	}

	kept := make([]string, 0, len(a.NoindexDomains.V))
	seen := map[string]struct{}{}
	for _, domain := range a.NoindexDomains.V {
		normalized := m05NormalizeNoindexDomain(domain)
		if _, ok := current[normalized]; !ok {
			continue
		}
		if _, ok := seen[normalized]; ok {
			continue
		}
		seen[normalized] = struct{}{}
		kept = append(kept, normalized)
	}
	if len(kept) == 0 {
		return nil
	}
	column := db.NewJSON(kept)

	return &column
}

// ApplicationsOwnedByTeam lists a team's applications by name, as the PHP
// ownedByCurrentTeam scope with its soft-delete filter does.
func ApplicationsOwnedByTeam(teamID int64) *model.Builder[Application] {
	return model.Query[Application]().
		WhereRelationEq("environment.project.team", "id", teamID).
		WhereNull("deleted_at").
		OrderBy("name")
}

// ApplicationsNotDeleted keeps the applications that are not soft-deleted.
func ApplicationsNotDeleted(q *model.Builder[Application]) *model.Builder[Application] {
	return q.WhereNull("deleted_at")
}

// ApplicationsOfEnvironment lists the applications of one environment.
func ApplicationsOfEnvironment(environmentID int64) *model.Builder[Application] {
	return model.Query[Application]().WhereEq("environment_id", environmentID).OrderBy("name")
}

// MatchWatchPaths keeps the changed files that the watch patterns select. The
// last matching pattern wins, a pattern starting with "!" excludes, and when
// only exclusions are given every file that no exclusion matches stays.
func MatchWatchPaths(files []string, patterns []string) []string {
	if len(patterns) == 0 {
		return nil
	}
	hasInclusion := false
	for _, pattern := range patterns {
		if !strings.HasPrefix(strings.TrimSpace(pattern), "!") {
			hasInclusion = true
			break
		}
	}

	matches := make([]string, 0, len(files))
	for _, file := range files {
		var decision *bool
		for _, pattern := range patterns {
			pattern = strings.TrimSpace(pattern)
			if pattern == "" {
				continue
			}
			exclusion := strings.HasPrefix(pattern, "!")
			candidate := pattern
			if exclusion {
				candidate = strings.TrimPrefix(pattern, "!")
			}
			if GlobMatch(candidate, file) {
				include := !exclusion
				decision = &include
			}
		}
		switch {
		case decision == nil:
			if !hasInclusion {
				matches = append(matches, file)
			}
		case *decision:
			matches = append(matches, file)
		}
	}

	return matches
}

// GlobMatch reports whether a path matches a glob pattern with "*", "**", "?",
// and character classes.
func GlobMatch(pattern, path string) bool {
	expression, err := regexp.Compile(m05GlobToRegex(pattern))
	if err != nil {
		return false
	}

	return expression.MatchString(path)
}

// m05GlobToRegex converts a glob pattern to the anchored regular expression that
// the PHP model builds.
func m05GlobToRegex(pattern string) string {
	var builder strings.Builder
	builder.WriteString("^")
	runes := []rune(pattern)
	inGroup := false
	for i := 0; i < len(runes); i++ {
		c := runes[i]
		switch c {
		case '*':
			if i+1 < len(runes) && runes[i+1] == '*' {
				builder.WriteString(".*")
				i++
				if i+1 < len(runes) && runes[i+1] == '/' {
					i++
				}
			} else {
				builder.WriteString("[^/]*")
			}
		case '?':
			builder.WriteString("[^/]")
		case '[':
			inGroup = true
			builder.WriteString("[")
			if i+1 < len(runes) && (runes[i+1] == '!' || runes[i+1] == '^') {
				builder.WriteString("^")
				i++
			}
		case ']':
			if inGroup {
				inGroup = false
				builder.WriteString("]")
			} else {
				builder.WriteString(regexp.QuoteMeta(string(c)))
			}
		case '.', '(', ')', '+', '{', '}', '$', '^', '|', '\\':
			builder.WriteString("\\")
			builder.WriteRune(c)
		default:
			builder.WriteRune(c)
		}
	}
	builder.WriteString("$")

	return builder.String()
}

// NormalizeWatchPaths trims the watch paths, removes leading slashes, and
// keeps an exclusion prefix.
func NormalizeWatchPaths(value string) *string {
	if value == "" {
		return nil
	}
	lines := strings.Split(value, "\n")
	paths := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "!") {
			paths = append(paths, "!"+strings.TrimLeft(strings.TrimSpace(strings.TrimPrefix(line, "!")), "/"))
			continue
		}
		paths = append(paths, strings.TrimLeft(line, "/"))
	}
	normalized := strings.TrimSpace(strings.Join(paths, "\n"))
	if normalized == "" {
		return nil
	}

	return &normalized
}

// IsWatchPathsTriggered reports whether any changed file matches the stored
// watch paths.
func (a *Application) IsWatchPathsTriggered(files []string) bool {
	if a.WatchPaths == nil {
		return false
	}
	patterns := strings.Split(*a.WatchPaths, "\n")

	return len(MatchWatchPaths(files, patterns)) > 0
}

// NormalizeCustomNetworkAliases turns a comma-separated string or a JSON list
// into the JSON list that the column stores. It mirrors the PHP setter:
// spaces become hyphens, empty values drop, and duplicates collapse.
func NormalizeCustomNetworkAliases(value *string) *string {
	if value == nil || *value == "" {
		return nil
	}
	var aliases []string
	raw := *value
	if err := json.Unmarshal([]byte(raw), &aliases); err != nil {
		aliases = strings.Split(raw, ",")
	}

	seen := map[string]struct{}{}
	kept := make([]string, 0, len(aliases))
	for _, alias := range aliases {
		alias = strings.ReplaceAll(strings.TrimSpace(alias), " ", "-")
		if alias == "" {
			continue
		}
		if _, ok := seen[alias]; ok {
			continue
		}
		seen[alias] = struct{}{}
		kept = append(kept, alias)
	}
	if len(kept) == 0 {
		return nil
	}
	encoded, err := json.Marshal(kept)
	if err != nil {
		return nil
	}
	column := string(encoded)

	return &column
}

// NormalizeBaseDirectory stores a base directory with a leading slash.
func NormalizeBaseDirectory(value string) string {
	return "/" + strings.TrimPrefix(value, "/")
}

// NormalizePublishDirectory stores a publish directory with a leading slash,
// or nil when it is empty.
func NormalizePublishDirectory(value string) *string {
	if value == "" {
		return nil
	}
	normalized := "/" + strings.TrimPrefix(value, "/")

	return &normalized
}

// NormalizeDockerComposeLocation stores a Compose file path with a leading
// slash, and defaults to /docker-compose.yaml.
func NormalizeDockerComposeLocation(value *string) *string {
	if value == nil || *value == "" {
		defaulted := "/docker-compose.yaml"

		return &defaulted
	}
	if *value == "/" {
		root := "/"

		return &root
	}
	normalized := "/" + strings.TrimSuffix(strings.TrimPrefix(*value, "/"), "/")

	return &normalized
}

// m05NormalizeDockerfileLocation stores a Dockerfile path with a leading slash,
// and defaults to /Dockerfile for a Dockerfile application.
func m05NormalizeDockerfileLocation(value *string, buildPack BuildPackType) *string {
	if value == nil || *value == "" {
		if buildPack == BuildPackDockerfile {
			defaulted := "/Dockerfile"

			return &defaulted
		}

		return nil
	}
	if *value == "/" {
		root := "/"

		return &root
	}
	normalized := "/" + strings.TrimPrefix(strings.TrimSuffix(*value, "/"), "/")

	return &normalized
}

func m05EncryptedSecret() *crypt.Encrypted[string] {
	return &crypt.Encrypted[string]{Value: str.Random(40)}
}

func m05TrimStringPointer(value *string) *string {
	if value == nil {
		return nil
	}
	trimmed := strings.TrimSpace(*value)
	if trimmed == "" {
		return nil
	}

	return &trimmed
}

func m05SplitApplicationStatus(value string) (status, health string, ok bool) {
	if index := strings.Index(value, "("); index >= 0 {
		status = strings.TrimSpace(value[:index])
		rest := value[index+1:]
		if end := strings.Index(rest, ")"); end >= 0 {
			health = strings.TrimSpace(rest[:end])
		} else {
			health = strings.TrimSpace(rest)
		}

		return status, health, true
	}
	if index := strings.Index(value, ":"); index >= 0 {
		return strings.TrimSpace(value[:index]), strings.TrimSpace(value[index+1:]), true
	}

	return "", "", false
}

func m05NormalizeApplicationStatus(value string) string {
	status, health, ok := m05SplitApplicationStatus(value)
	if !ok {
		return value + ":unhealthy"
	}

	return status + ":" + health
}

func m05NormalizeNoindexDomain(domain string) string {
	return domains.WithoutPort(domains.NormalizeDomainURL(domain))
}

// m05AsJSONColumn wraps a value in the nullable JSON column type.
func m05AsJSONColumn[T any](value T) *db.JSON[T] {
	column := db.NewJSON(value)

	return &column
}

// m05ClearFieldsOfOldBuildPack drops the data that belonged to the old build
// pack, as the PHP saving hook does. Removing the SERVICE_FQDN_* and
// SERVICE_URL_* environment variables waits for the EnvironmentVariable model
// (M-06).
func m05ClearFieldsOfOldBuildPack(values db.Values, oldBuildPack, newBuildPack BuildPackType) {
	if oldBuildPack == newBuildPack {
		return
	}
	if oldBuildPack == BuildPackDockerCompose {
		values["docker_compose_domains"] = nil
		values["docker_compose_raw"] = nil
	}
	if oldBuildPack == BuildPackDockerfile {
		values["dockerfile"] = nil
		values["dockerfile_location"] = nil
		values["dockerfile_target_build"] = nil
		values["custom_healthcheck_found"] = false
	}
}

// m05NotFoundOr returns nil for a missing row, so a helper that asks for an
// optional deployment or destination reads cleanly.
func m05NotFoundOr(err error) error {
	var missing *db.NotFoundError
	if errors.As(err, &missing) {
		return nil
	}

	return err
}
