package models

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.yaml.in/yaml/v3"
)

const (
	// DefaultStopGracePeriodSeconds is how long a container may take to stop.
	DefaultStopGracePeriodSeconds = 30
	// MinStopGracePeriodSeconds is the shortest graceful stop that a user may
	// set.
	MinStopGracePeriodSeconds = 1
	// MaxStopGracePeriodSeconds is the longest graceful stop that a user may
	// set.
	MaxStopGracePeriodSeconds = 3600
	// DefaultRollingUpdateDrainSeconds is the wait after a healthy new
	// container before the old ones stop.
	DefaultRollingUpdateDrainSeconds = 5
	// MaxRollingUpdateDrainSeconds is the longest rolling update drain.
	MaxRollingUpdateDrainSeconds = 300
	// MaxContainerNamePrefixLength keeps generated names well below the 63
	// character DNS label limit.
	MaxContainerNamePrefixLength = 30
)

// GpuDeviceReservation is the compose device reservation of the GPU settings.
type GpuDeviceReservation struct {
	Capabilities []string          `json:"capabilities"`
	Driver       string            `json:"driver,omitempty"`
	Count        any               `json:"count,omitempty"`
	DeviceIDs    []string          `json:"device_ids,omitempty"`
	Options      map[string]string `json:"options,omitempty"`
}

// ApplicationSetting is the settings row of an application. The flags here
// decide how a deployment builds and runs the container.
type ApplicationSetting struct {
	ID                                     int64      `json:"id" db:"id"`
	IsStatic                               bool       `json:"is_static" db:"is_static,default"`
	IsGitSubmodulesEnabled                 bool       `json:"is_git_submodules_enabled" db:"is_git_submodules_enabled,default"`
	IsGitLfsEnabled                        bool       `json:"is_git_lfs_enabled" db:"is_git_lfs_enabled,default"`
	IsAutoDeployEnabled                    bool       `json:"is_auto_deploy_enabled" db:"is_auto_deploy_enabled,default"`
	IsForceHTTPSEnabled                    bool       `json:"is_force_https_enabled" db:"is_force_https_enabled,default"`
	IsDebugEnabled                         bool       `json:"is_debug_enabled" db:"is_debug_enabled,default"`
	IsPreviewDeploymentsEnabled            bool       `json:"is_preview_deployments_enabled" db:"is_preview_deployments_enabled,default"`
	ApplicationID                          int64      `json:"application_id" db:"application_id"`
	CreatedAt                              *time.Time `json:"created_at" db:"created_at"`
	UpdatedAt                              *time.Time `json:"updated_at" db:"updated_at"`
	IsLogDrainEnabled                      bool       `json:"is_log_drain_enabled" db:"is_log_drain_enabled,default"`
	IsGpuEnabled                           bool       `json:"is_gpu_enabled" db:"is_gpu_enabled,default"`
	GpuDriver                              string     `json:"gpu_driver" db:"gpu_driver,default"`
	GpuCount                               *string    `json:"gpu_count" db:"gpu_count"`
	GpuDeviceIds                           *string    `json:"gpu_device_ids" db:"gpu_device_ids"`
	GpuOptions                             *string    `json:"gpu_options" db:"gpu_options"`
	IsIncludeTimestamps                    bool       `json:"is_include_timestamps" db:"is_include_timestamps,default"`
	IsSwarmOnlyWorkerNodes                 bool       `json:"is_swarm_only_worker_nodes" db:"is_swarm_only_worker_nodes,default"`
	IsRawComposeDeploymentEnabled          bool       `json:"is_raw_compose_deployment_enabled" db:"is_raw_compose_deployment_enabled,default"`
	IsBuildServerEnabled                   bool       `json:"is_build_server_enabled" db:"is_build_server_enabled,default"`
	IsConsistentContainerNameEnabled       bool       `json:"is_consistent_container_name_enabled" db:"is_consistent_container_name_enabled,default"`
	IsGzipEnabled                          bool       `json:"is_gzip_enabled" db:"is_gzip_enabled,default"`
	IsStripprefixEnabled                   bool       `json:"is_stripprefix_enabled" db:"is_stripprefix_enabled,default"`
	ConnectToDockerNetwork                 bool       `json:"connect_to_docker_network" db:"connect_to_docker_network,default"`
	CustomInternalName                     *string    `json:"custom_internal_name" db:"custom_internal_name"`
	IsContainerLabelEscapeEnabled          bool       `json:"is_container_label_escape_enabled" db:"is_container_label_escape_enabled,default"`
	IsEnvSortingEnabled                    bool       `json:"is_env_sorting_enabled" db:"is_env_sorting_enabled,default"`
	IsContainerLabelReadonlyEnabled        bool       `json:"is_container_label_readonly_enabled" db:"is_container_label_readonly_enabled,default"`
	IsPreserveRepositoryEnabled            bool       `json:"is_preserve_repository_enabled" db:"is_preserve_repository_enabled,default"`
	DisableBuildCache                      bool       `json:"disable_build_cache" db:"disable_build_cache,default"`
	IsSpa                                  bool       `json:"is_spa" db:"is_spa,default"`
	IsGitShallowCloneEnabled               bool       `json:"is_git_shallow_clone_enabled" db:"is_git_shallow_clone_enabled,default"`
	IsPrDeploymentsPublicEnabled           bool       `json:"is_pr_deployments_public_enabled" db:"is_pr_deployments_public_enabled,default"`
	UseBuildSecrets                        bool       `json:"use_build_secrets" db:"use_build_secrets,default"`
	StopGracePeriod                        *int32     `json:"stop_grace_period" db:"stop_grace_period"`
	InjectBuildArgsToDockerfile            bool       `json:"inject_build_args_to_dockerfile" db:"inject_build_args_to_dockerfile,default"`
	IncludeSourceCommitInBuild             bool       `json:"include_source_commit_in_build" db:"include_source_commit_in_build,default"`
	DockerImagesToKeep                     int32      `json:"docker_images_to_keep" db:"docker_images_to_keep,default"`
	CustomContainerNamePrefix              *string    `json:"custom_container_name_prefix" db:"custom_container_name_prefix"`
	RedactAllEnvValuesInLogs               bool       `json:"redact_all_env_values_in_logs" db:"redact_all_env_values_in_logs,default"`
	TraefikCertificateResolver             *string    `json:"traefik_certificate_resolver" db:"traefik_certificate_resolver"`
	IncludeCoolifyDefaultVariables         bool       `json:"include_coolify_default_variables" db:"include_coolify_default_variables,default"`
	IsPermanentRedirectEnabled             bool       `json:"is_permanent_redirect_enabled" db:"is_permanent_redirect_enabled,default"`
	RollingUpdateDrainSeconds              int32      `json:"rolling_update_drain_seconds" db:"rolling_update_drain_seconds,default"`
	IsImageScanEnabled                     bool       `json:"is_image_scan_enabled" db:"is_image_scan_enabled,default"`
	ImageBuildsByTeam                      *bool      `json:"image_builds_by_team" db:"image_builds_by_team"`
	IsAutoCancelQueuedDeploymentsEnabled   bool       `json:"is_auto_cancel_queued_deployments_enabled" db:"is_auto_cancel_queued_deployments_enabled,default"`
	IsAutoCancelBuildingDeploymentsEnabled bool       `json:"is_auto_cancel_building_deployments_enabled" db:"is_auto_cancel_building_deployments_enabled,default"`
	IncludeNetworkHostsInBuild             bool       `json:"include_network_hosts_in_build" db:"include_network_hosts_in_build,default"`

	Application *Application `json:"application,omitzero" model:"belongs_to"`
}

// Creating applies the PHP is_static setter to a new row: a static
// application publishes its first port.
func (s *ApplicationSetting) Creating(ctx context.Context) error {
	return s.publishStaticPort(ctx, s.IsStatic)
}

// Updating applies the PHP is_static setter: turning an application static
// publishes its first port.
func (s *ApplicationSetting) Updating(ctx context.Context, values db.Values) error {
	isStatic, ok := values["is_static"].(bool)
	if !ok || !isStatic {
		return nil
	}

	return s.publishStaticPort(ctx, true)
}

func (s *ApplicationSetting) publishStaticPort(ctx context.Context, isStatic bool) error {
	if !isStatic || s.ApplicationID == 0 {
		return nil
	}
	if _, err := model.Query[Application]().WhereEq("id", s.ApplicationID).Update(ctx, db.Values{"ports_exposes": "80"}); err != nil {
		return fmt.Errorf("publish port 80 for static application %d: %w", s.ApplicationID, err)
	}

	return nil
}

// HasPublicPrDeployments reports whether pull request previews deploy for
// anyone, which only applies while preview deployments are on.
func (s *ApplicationSetting) HasPublicPrDeployments() bool {
	return s.IsPreviewDeploymentsEnabled && s.IsPrDeploymentsPublicEnabled
}

// StopGracePeriodSeconds is the configured graceful stop, or the default when
// it is unset or out of range.
func (s *ApplicationSetting) StopGracePeriodSeconds() int {
	if s.StopGracePeriod != nil && *s.StopGracePeriod >= MinStopGracePeriodSeconds && *s.StopGracePeriod <= MaxStopGracePeriodSeconds {
		return int(*s.StopGracePeriod)
	}

	return DefaultStopGracePeriodSeconds
}

// RollingUpdateDrain is the drain time clamped to the range that the settings
// accept.
func (s *ApplicationSetting) RollingUpdateDrain() int {
	return min(max(int(s.RollingUpdateDrainSeconds), 0), MaxRollingUpdateDrainSeconds)
}

// DeploymentStopGracePeriodSeconds is the stop grace of a deployment. The
// development stack stops quickly so that a redeploy is not slowed by the
// default.
func (s *ApplicationSetting) DeploymentStopGracePeriodSeconds(isDev bool) int {
	if isDev && s.StopGracePeriod == nil {
		return MinStopGracePeriodSeconds
	}

	return s.StopGracePeriodSeconds()
}

// GpuDeviceReservation returns the compose device request of the GPU
// settings. A count wins over device IDs, and options that cannot be parsed
// are left out.
func (s *ApplicationSetting) GpuDeviceReservation() GpuDeviceReservation {
	device := GpuDeviceReservation{Capabilities: []string{"gpu"}}
	if driver := strings.TrimSpace(s.GpuDriver); driver != "" {
		device.Driver = driver
	}

	count := ""
	if s.GpuCount != nil {
		count = strings.TrimSpace(*s.GpuCount)
	}
	deviceIDs := make([]string, 0, 1)
	if s.GpuDeviceIds != nil {
		for _, id := range strings.Split(*s.GpuDeviceIds, ",") {
			if id = strings.TrimSpace(id); id != "" {
				deviceIDs = append(deviceIDs, id)
			}
		}
	}
	switch {
	case count != "":
		if count == "all" {
			device.Count = "all"
		} else if parsed, err := strconv.Atoi(count); err == nil {
			device.Count = parsed
		} else {
			device.Count = 0
		}
	case len(deviceIDs) > 0:
		device.DeviceIDs = deviceIDs
	}

	if options, ok := ParseGpuOptions(s.GpuOptions); ok && len(options) > 0 {
		device.Options = options
	}

	return device
}

// ParseGpuOptions reads GPU driver options written as a YAML mapping or as
// key=value pairs, one per line. It returns false when the value is not a flat
// mapping.
func ParseGpuOptions(options *string) (map[string]string, bool) {
	raw := ""
	if options != nil {
		raw = strings.TrimSpace(*options)
	}
	if raw == "" {
		return map[string]string{}, true
	}

	var parsed any
	if err := yaml.Unmarshal([]byte(raw), &parsed); err == nil {
		if mapping, ok := parsed.(map[string]any); ok && len(mapping) > 0 {
			result := make(map[string]string, len(mapping))
			for key, value := range mapping {
				text, ok := m05ScalarString(value)
				if !ok {
					return nil, false
				}
				result[key] = text
			}

			return result, true
		}
	}

	result := map[string]string{}
	for _, pair := range strings.FieldsFunc(raw, func(r rune) bool { return r == '\n' || r == '\r' }) {
		pair = strings.TrimSpace(pair)
		if pair == "" {
			continue
		}
		key, value, found := strings.Cut(pair, "=")
		if !found || strings.TrimSpace(key) == "" {
			return nil, false
		}
		result[strings.TrimSpace(key)] = strings.TrimSpace(value)
	}

	return result, true
}

func m05ScalarString(value any) (string, bool) {
	switch value := value.(type) {
	case string:
		return value, true
	case bool:
		if value {
			return "true", true
		}

		return "false", true
	case int:
		return strconv.Itoa(value), true
	case int64:
		return strconv.FormatInt(value, 10), true
	case float64:
		return strconv.FormatFloat(value, 'g', -1, 64), true
	}

	return "", false
}
