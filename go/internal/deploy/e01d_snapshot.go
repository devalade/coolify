package deploy

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

// E-01d: the configuration snapshot of a deployment. A successful deployment
// stores the configuration it deployed; the next deployment diffs its own
// configuration against that snapshot and rebuilds the image only when a build
// input changed. PHP: ApplicationConfigurationSnapshot and
// ConfigurationDiffer.

// E01DSnapshotSchemaVersion is ApplicationConfigurationSnapshot::SCHEMA_VERSION.
const E01DSnapshotSchemaVersion = 1

// e01dSingleLineLimit is SummarizesDiffText::SINGLE_LINE_LIMIT.
const e01dSingleLineLimit = 40

// e01dPreviewVolume is the preview volume suffix that a snapshot leaves out.
var e01dPreviewVolume = regexp.MustCompile(`[_-].+-pr-\d+$`)

// E01DConfigurationSnapshot is deploymentConfigurationSnapshot(): the sections
// of the configuration of an application. appKey is APP_KEY, the HMAC key of a
// sensitive value.
func E01DConfigurationSnapshot(ctx context.Context, application *models.Application, appKey string) (map[string]any, error) {
	if application.Settings == nil {
		settings, err := model.Query[models.ApplicationSetting]().WhereEq("application_id", application.ID).First(ctx)
		if err != nil && !db.IsNotFound(err) {
			return nil, fmt.Errorf("load the settings of application %d: %w", application.ID, err)
		}
		if err == nil {
			application.Settings = &settings
		}
	}

	variables, err := e01dEnvironmentVariables(ctx, application.ID)
	if err != nil {
		return nil, err
	}
	volumes, files, err := e01dStorage(ctx, application)
	if err != nil {
		return nil, err
	}

	return map[string]any{
		"schema_version": E01DSnapshotSchemaVersion,
		"resource_type":  models.ApplicationMorphName,
		"resource_id":    application.ID,
		"sections": map[string]any{
			"source": map[string]any{
				"label": "Source",
				"items": e01dSourceItems(application),
			},
			"build": map[string]any{
				"label": "Build",
				"items": e01dBuildItems(application),
			},
			"runtime": map[string]any{
				"label": "Runtime",
				"items": e01dRuntimeItems(application),
			},
			"domains": map[string]any{
				"label": "Domains & Proxy",
				"items": e01dDomainItems(application, appKey),
			},
			"environment": map[string]any{
				"label": "Environment Variables",
				"items": e01dEnvironmentItems(variables, appKey),
			},
			"storage": map[string]any{
				"label": "Storage",
				"items": e01dStorageItems(application, volumes, files),
			},
		},
	}, nil
}

// E01DWithoutPreviewVolumes is withoutPreviewVolumes(): older snapshots can
// carry the volumes of Compose preview deployments, which belong to no base
// deployment.
func E01DWithoutPreviewVolumes(snapshot map[string]any, applicationUUID string) map[string]any {
	sections := e01dMap(snapshot["sections"])
	storage := e01dItems(e01dMap(sections["storage"]))
	if storage == nil {
		return snapshot
	}
	kept := make([]map[string]any, 0, len(storage))
	for _, item := range storage {
		if strings.HasPrefix(e01dString(item["key"]), "volume_") {
			if value, ok := item["compare_value"].(map[string]any); ok {
				if source, ok := value["source"].(string); ok && e01dIsPreviewVolume(applicationUUID, source) {
					continue
				}
			}
		}
		kept = append(kept, item)
	}
	sectionsCopy := map[string]any{}
	for key, value := range sections {
		sectionsCopy[key] = value
	}
	storageCopy := e01dMap(sections["storage"])
	storageCopyCopy := map[string]any{}
	for key, value := range storageCopy {
		storageCopyCopy[key] = value
	}
	storageCopyCopy["items"] = kept
	sectionsCopy["storage"] = storageCopyCopy
	result := map[string]any{}
	for key, value := range snapshot {
		result[key] = value
	}
	result["sections"] = sectionsCopy

	return result
}

// E01DSnapshotHash is hashSnapshot(): the sha256 of the comparable shape.
func E01DSnapshotHash(snapshot map[string]any) string {
	sum := sha256.Sum256([]byte(e01dJSON(E01DComparableSnapshot(snapshot))))

	return hex.EncodeToString(sum[:])
}

// E01DComparableSnapshot is comparableSnapshot(): every item key with its
// compare value and impact, sorted.
func E01DComparableSnapshot(snapshot map[string]any) map[string]any {
	sections := map[string]any{}
	for sectionKey, sectionValue := range e01dMap(snapshot["sections"]) {
		items := map[string]any{}
		for _, item := range e01dItems(sectionValue) {
			items[e01dString(item["key"])] = map[string]any{
				"compare_value": item["compare_value"],
				"impact":        item["impact"],
			}
		}
		sections[sectionKey] = items
	}

	return map[string]any{
		"schema_version": snapshot["schema_version"],
		"sections":       sections,
	}
}

// E01DConfigurationDiff is the result of diffing two snapshots.
type E01DConfigurationDiff struct {
	changes        []map[string]any
	legacyFallback bool
}

// E01DLegacyConfigurationDiff is ConfigurationDiff::legacy(): the last
// deployment stored no snapshot, so the next deployment builds.
func E01DLegacyConfigurationDiff() E01DConfigurationDiff {
	return E01DConfigurationDiff{legacyFallback: true}
}

// Changed reports whether the configuration changed.
func (d E01DConfigurationDiff) Changed() bool {
	return len(d.changes) > 0
}

// RequiresBuild reports whether a build input changed.
func (d E01DConfigurationDiff) RequiresBuild() bool {
	if d.legacyFallback {
		return true
	}
	for _, change := range d.changes {
		if change["impact"] == "build" {
			return true
		}
	}

	return false
}

// ToArray is ConfigurationDiff::toArray(): the stored configuration_diff.
func (d E01DConfigurationDiff) ToArray() map[string]any {
	return map[string]any{
		"changed":           d.Changed(),
		"count":             len(d.changes),
		"requires_build":    d.RequiresBuild(),
		"build_reasons":     d.buildReasons(),
		"requires_redeploy": d.Changed(),
		"legacy_fallback":   d.legacyFallback,
		"changes":           d.changes,
	}
}

func (d E01DConfigurationDiff) buildReasons() []string {
	if d.legacyFallback {
		return []string{"The last deployment stored no configuration snapshot"}
	}
	reasons := []string{}
	for _, change := range d.changes {
		if change["impact"] != "build" {
			continue
		}
		label := e01dString(change["label"])
		if change["section"] == "environment" {
			label += " (build-time variable)"
		}
		reasons = append(reasons, label)
	}

	return reasons
}

// E01DDiffSnapshots is ConfigurationDiffer::diff().
func E01DDiffSnapshots(previous, current map[string]any) E01DConfigurationDiff {
	previousItems := e01dFlattenItems(previous)
	currentItems := e01dFlattenItems(current)
	keys := map[string]bool{}
	for key := range previousItems {
		keys[key] = true
	}
	for key := range currentItems {
		keys[key] = true
	}
	sorted := make([]string, 0, len(keys))
	for key := range keys {
		sorted = append(sorted, key)
	}
	sort.Strings(sorted)

	changes := []map[string]any{}
	for _, key := range sorted {
		if key == "build.docker_compose" {
			continue
		}
		previousItem, hadPrevious := previousItems[key]
		currentItem, hasCurrent := currentItems[key]
		if !hadPrevious && len(previousItems) > 0 && !e01dDynamicSection(e01dString(currentItem["section"])) {
			continue
		}
		if e01dSameValue(previousItem["compare_value"], currentItem["compare_value"]) {
			continue
		}

		item := currentItem
		changeType := "changed"
		switch {
		case !hadPrevious:
			changeType = "added"
		case !hasCurrent:
			changeType = "removed"
			item = previousItem
		}
		sensitive := e01dBool(previousItem["sensitive"]) || e01dBool(currentItem["sensitive"]) ||
			(changeType == "removed" && e01dString(item["section"]) == "environment")

		change := map[string]any{
			"key":               key,
			"section":           item["section"],
			"section_label":     item["section_label"],
			"label":             item["label"],
			"type":              changeType,
			"impact":            e01dOrString(item["impact"], "redeploy"),
			"sensitive":         sensitive,
			"old_display_value": e01dOrString(previousItem["display_value"], "-"),
			"new_display_value": e01dOrString(currentItem["display_value"], "-"),
			"old_full_value":    previousItem["display_full"],
			"new_full_value":    currentItem["display_full"],
			"expandable":        !sensitive && (e01dFilled(previousItem["display_full"]) || e01dFilled(currentItem["display_full"])),
		}
		if sensitive && changeType == "changed" {
			change["display_summary"] = "Changed"
		}
		changes = append(changes, change)
	}

	return E01DConfigurationDiff{changes: changes}
}

// e01dEnvironmentVariables is environment_variables(): every non-preview row of
// the application.
func e01dEnvironmentVariables(ctx context.Context, applicationID int64) ([]models.EnvironmentVariable, error) {
	rows, err := model.Query[models.EnvironmentVariable]().
		WhereEq("resourceable_type", models.ApplicationMorphName).
		WhereEq("resourceable_id", applicationID).
		WhereEq("is_preview", false).
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the environment variables of application %d: %w", applicationID, err)
	}

	return rows, nil
}

func e01dStorage(ctx context.Context, application *models.Application) ([]models.LocalPersistentVolume, []models.LocalFileVolume, error) {
	volumes, err := model.Query[models.LocalPersistentVolume]().
		WhereEq("resource_type", models.ApplicationMorphName).
		WhereEq("resource_id", application.ID).
		OrderBy("id").
		Get(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("load the volumes of application %d: %w", application.ID, err)
	}
	files, err := model.Query[models.LocalFileVolume]().
		WhereEq("resource_type", models.ApplicationMorphName).
		WhereEq("resource_id", application.ID).
		OrderBy("id").
		Get(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("load the file mounts of application %d: %w", application.ID, err)
	}

	return volumes, files, nil
}

func e01dSourceItems(application *models.Application) []map[string]any {
	return []map[string]any{
		e01dItem("git_repository", "Repository", application.GitRepository, "build", false, nil, nil),
		e01dItem("git_branch", "Branch", application.GitBranch, "build", false, nil, nil),
		e01dItem("git_commit_sha", "Commit SHA", application.GitCommitSha, "build", false, nil, nil),
		e01dItem("source_id", "Source ID", application.SourceID, "build", false, nil, nil),
		e01dItem("source_type", "Source type", application.SourceType, "build", false, nil, nil),
		e01dItem("private_key_id", "Private key", application.PrivateKeyID, "build", false, nil, nil),
	}
}

func e01dBuildItems(application *models.Application) []map[string]any {
	settings := application.Settings
	return []map[string]any{
		e01dItem("build_pack", "Build pack", application.BuildPack, "build", false, nil, nil),
		e01dItem("is_static", "Static site", e01dSetting(settings, func(s *models.ApplicationSetting) any { return s.IsStatic }), "build", false, nil, nil),
		e01dItem("is_spa", "Single-page application", e01dSetting(settings, func(s *models.ApplicationSetting) any { return s.IsSpa }), "build", false, nil, nil),
		e01dItem("static_image", "Static image", application.StaticImage, "build", false, nil, nil),
		e01dItem("base_directory", "Base directory", application.BaseDirectory, "build", false, nil, nil),
		e01dItem("publish_directory", "Publish directory", application.PublishDirectory, "build", false, nil, nil),
		e01dItem("install_command", "Install command", application.InstallCommand, "build", false, nil, nil),
		e01dItem("build_command", "Build command", application.BuildCommand, "build", false, nil, nil),
		e01dItem("dockerfile", "Dockerfile", application.Dockerfile, "build", false, nil, nil),
		e01dItem("dockerfile_location", "Dockerfile location", application.DockerfileLocation, "build", false, nil, nil),
		e01dItem("dockerfile_target_build", "Dockerfile target", application.DockerfileTargetBuild, "build", false, nil, nil),
		e01dItem("docker_compose_location", "Docker Compose location", application.DockerComposeLocation, "build", false, nil, nil),
		e01dItem("docker_compose_raw", "Docker Compose", application.DockerComposeRaw, "build", false, nil, nil),
		e01dItem("docker_compose_custom_build_command", "Docker Compose custom build command", application.DockerComposeCustomBuildCommand, "build", false, nil, nil),
		e01dItem("is_git_submodules_enabled", "Git submodules", e01dSetting(settings, func(s *models.ApplicationSetting) any { return s.IsGitSubmodulesEnabled }), "build", false, nil, nil),
		e01dItem("is_git_lfs_enabled", "Git LFS", e01dSetting(settings, func(s *models.ApplicationSetting) any { return s.IsGitLfsEnabled }), "build", false, nil, nil),
		e01dItem("is_git_shallow_clone_enabled", "Shallow clone", e01dSetting(settings, func(s *models.ApplicationSetting) any { return s.IsGitShallowCloneEnabled }), "build", false, nil, nil),
		e01dItem("is_env_sorting_enabled", "Sort environment variables", e01dSetting(settings, func(s *models.ApplicationSetting) any { return s.IsEnvSortingEnabled }), "build", false, nil, nil),
		e01dItem("custom_docker_run_options", "Custom Docker run options", application.CustomDockerRunOptions, "redeploy", false, nil, nil),
		e01dItem("use_build_secrets", "Use build secrets", e01dSetting(settings, func(s *models.ApplicationSetting) any { return s.UseBuildSecrets }), "build", false, nil, nil),
		e01dItem("inject_build_args_to_dockerfile", "Inject build args to Dockerfile", e01dSetting(settings, func(s *models.ApplicationSetting) any { return s.InjectBuildArgsToDockerfile }), "build", false, nil, nil),
		e01dItem("include_source_commit_in_build", "Include source commit in build", e01dSetting(settings, func(s *models.ApplicationSetting) any { return s.IncludeSourceCommitInBuild }), "build", false, nil, nil),
		e01dItem("include_network_hosts_in_build", "Include network hosts in build", e01dSetting(settings, func(s *models.ApplicationSetting) any { return s.IncludeNetworkHostsInBuild }), "build", false, nil, nil),
		e01dItem("disable_build_cache", "Disable build cache", e01dSetting(settings, func(s *models.ApplicationSetting) any { return s.DisableBuildCache }), "build", false, nil, nil),
		e01dItem("is_build_server_enabled", "Build server", e01dSetting(settings, func(s *models.ApplicationSetting) any { return s.IsBuildServerEnabled }), "build", false, nil, nil),
	}
}

func e01dRuntimeItems(application *models.Application) []map[string]any {
	settings := application.Settings
	items := []map[string]any{
		e01dItem("docker_registry_image_name", "Docker image", application.DockerRegistryImageName, "redeploy", false, nil, nil),
		e01dItem("docker_registry_image_tag", "Docker image tag or hash", application.DockerRegistryImageTag, "redeploy", false, nil, nil),
		e01dItem("start_command", "Start command", application.StartCommand, "redeploy", false, nil, nil),
		e01dItem("pre_deployment_command", "Pre-deployment command", application.PreDeploymentCommand, "redeploy", false, nil, nil),
		e01dItem("pre_deployment_command_container", "Pre-deployment command container", application.PreDeploymentCommandContainer, "redeploy", false, nil, nil),
		e01dItem("post_deployment_command", "Post-deployment command", application.PostDeploymentCommand, "redeploy", false, nil, nil),
		e01dItem("post_deployment_command_container", "Post-deployment command container", application.PostDeploymentCommandContainer, "redeploy", false, nil, nil),
		e01dItem("docker_compose_custom_start_command", "Docker Compose custom start command", application.DockerComposeCustomStartCommand, "redeploy", false, nil, nil),
		e01dItem("ports_exposes", "Exposed ports", application.PortsExposes, "redeploy", false, nil, nil),
		e01dItem("ports_mappings", "Port mappings", application.PortsMappings, "redeploy", false, nil, nil),
		e01dItem("custom_network_aliases", "Network aliases", application.CustomNetworkAliases, "redeploy", false, nil, nil),
		e01dItem("connect_to_docker_network", "Connect to Docker network", e01dSetting(settings, func(s *models.ApplicationSetting) any { return s.ConnectToDockerNetwork }), "redeploy", false, nil, nil),
		e01dItem("custom_internal_name", "Custom container name", e01dSetting(settings, func(s *models.ApplicationSetting) any { return s.CustomInternalName }), "redeploy", false, nil, nil),
		e01dItem("custom_container_name_prefix", "Container name prefix", e01dSetting(settings, func(s *models.ApplicationSetting) any { return s.CustomContainerNamePrefix }), "redeploy", false, nil, nil),
		e01dItem("is_consistent_container_name_enabled", "Consistent container name", e01dSetting(settings, func(s *models.ApplicationSetting) any { return s.IsConsistentContainerNameEnabled }), "redeploy", false, nil, nil),
		e01dItem("is_container_label_escape_enabled", "Escape container labels", e01dSetting(settings, func(s *models.ApplicationSetting) any { return s.IsContainerLabelEscapeEnabled }), "redeploy", false, nil, nil),
		e01dItem("is_container_label_readonly_enabled", "Read-only container labels", e01dSetting(settings, func(s *models.ApplicationSetting) any { return s.IsContainerLabelReadonlyEnabled }), "redeploy", false, nil, nil),
		e01dItem("is_log_drain_enabled", "Log drain", e01dSetting(settings, func(s *models.ApplicationSetting) any { return s.IsLogDrainEnabled }), "redeploy", false, nil, nil),
		e01dItem("is_swarm_only_worker_nodes", "Swarm worker nodes only", e01dSetting(settings, func(s *models.ApplicationSetting) any { return s.IsSwarmOnlyWorkerNodes }), "redeploy", false, nil, nil),
		e01dItem("stop_grace_period", "Stop grace period", e01dStopGracePeriod(settings), "redeploy", false, nil, nil),
		e01dItem("is_preserve_repository_enabled", "Preserve repository", e01dSetting(settings, func(s *models.ApplicationSetting) any { return s.IsPreserveRepositoryEnabled }), "redeploy", false, nil, nil),
		e01dItem("is_raw_compose_deployment_enabled", "Raw Compose deployment", e01dSetting(settings, func(s *models.ApplicationSetting) any { return s.IsRawComposeDeploymentEnabled }), "redeploy", false, nil, nil),
		e01dItem("is_gpu_enabled", "GPU enabled", e01dSetting(settings, func(s *models.ApplicationSetting) any { return s.IsGpuEnabled }), "redeploy", false, nil, nil),
		e01dItem("gpu_driver", "GPU driver", e01dSetting(settings, func(s *models.ApplicationSetting) any { return s.GpuDriver }), "redeploy", false, nil, nil),
		e01dItem("gpu_count", "GPU count", e01dSetting(settings, func(s *models.ApplicationSetting) any { return s.GpuCount }), "redeploy", false, nil, nil),
		e01dItem("gpu_device_ids", "GPU device IDs", e01dSetting(settings, func(s *models.ApplicationSetting) any { return s.GpuDeviceIds }), "redeploy", false, nil, nil),
		e01dItem("gpu_options", "GPU options", e01dSetting(settings, func(s *models.ApplicationSetting) any { return s.GpuOptions }), "redeploy", false, nil, nil),
	}

	for _, pair := range []struct {
		key   string
		label string
		value any
	}{
		{"health_check_enabled", "Health check enabled", application.HealthCheckEnabled},
		{"health_check_path", "Health check path", application.HealthCheckPath},
		{"health_check_port", "Health check port", application.HealthCheckPort},
		{"health_check_host", "Health check host", application.HealthCheckHost},
		{"health_check_method", "Health check method", application.HealthCheckMethod},
		{"health_check_return_code", "Health check return code", application.HealthCheckReturnCode},
		{"health_check_scheme", "Health check scheme", application.HealthCheckScheme},
		{"health_check_response_text", "Health check response text", application.HealthCheckResponseText},
		{"health_check_interval", "Health check interval", application.HealthCheckInterval},
		{"health_check_timeout", "Health check timeout", application.HealthCheckTimeout},
		{"health_check_retries", "Health check retries", application.HealthCheckRetries},
		{"health_check_start_period", "Health check start period", application.HealthCheckStartPeriod},
		{"health_check_type", "Health check type", application.HealthCheckType},
		{"health_check_command", "Health check command", application.HealthCheckCommand},
		{"limits_memory", "Memory limit", application.LimitsMemory},
		{"limits_memory_swap", "Memory swap limit", application.LimitsMemorySwap},
		{"limits_memory_swappiness", "Memory swappiness", application.LimitsMemorySwappiness},
		{"limits_memory_reservation", "Memory reservation", application.LimitsMemoryReservation},
		{"limits_cpus", "CPU limit", application.LimitsCpus},
		{"limits_cpuset", "CPU set", application.LimitsCpuset},
		{"limits_cpu_shares", "CPU shares", application.LimitsCPUShares},
		{"swarm_replicas", "Swarm replicas", application.SwarmReplicas},
		{"swarm_placement_constraints", "Swarm placement constraints", application.SwarmPlacementConstraints},
	} {
		items = append(items, e01dItem(pair.key, pair.label, pair.value, "redeploy", false, nil, nil))
	}

	return items
}

func e01dDomainItems(application *models.Application, appKey string) []map[string]any {
	settings := application.Settings
	return []map[string]any{
		e01dItem("fqdn", "Domains", application.FQDN, "redeploy", false, nil, nil),
		e01dItem("domain_port_overrides", "Domain port overrides", e01dPortOverrides(application), "redeploy", false, nil, nil),
		e01dItem("noindex_domains", "Search engine indexing", e01dNoindexDomains(application), "redeploy", false, nil, nil),
		e01dItem("docker_compose_domains", "Service domains", e01dComposeDomains(application), "redeploy", false, nil, nil),
		e01dItem("redirect", "Redirect", application.Redirect, "redeploy", false, nil, nil),
		e01dItem("custom_labels", "Container labels", application.CustomLabels, "redeploy", false, nil, nil),
		e01dItem("custom_nginx_configuration", "Custom Nginx configuration", application.NginxConfiguration(), "build", false, nil, nil),
		e01dItem("is_force_https_enabled", "Force HTTPS", e01dSetting(settings, func(s *models.ApplicationSetting) any { return s.IsForceHTTPSEnabled }), "redeploy", false, nil, nil),
		e01dItem("is_gzip_enabled", "Gzip", e01dSetting(settings, func(s *models.ApplicationSetting) any { return s.IsGzipEnabled }), "redeploy", false, nil, nil),
		e01dItem("is_stripprefix_enabled", "Strip prefix", e01dSetting(settings, func(s *models.ApplicationSetting) any { return s.IsStripprefixEnabled }), "redeploy", false, nil, nil),
		e01dItem("traefik_certificate_resolver", "Certificate resolver", e01dSetting(settings, func(s *models.ApplicationSetting) any { return s.TraefikCertificateResolver }), "redeploy", false, nil, nil),
		e01dItem("is_http_basic_auth_enabled", "HTTP basic auth", application.IsHTTPBasicAuthEnabled, "redeploy", false, nil, nil),
		e01dItem("http_basic_auth_username", "HTTP basic auth username", application.HTTPBasicAuthUsername, "redeploy", false, nil, nil),
		e01dSensitiveItem("http_basic_auth_password", "HTTP basic auth password", e01dHTTPPassword(application), "redeploy", appKey, ""),
		e01dItem("http_basic_auth_hash_algorithm", "HTTP basic auth hash algorithm", application.HTTPBasicAuthHashAlgorithm, "redeploy", false, nil, nil),
		e01dItem("http_basic_auth_bcrypt_cost", "HTTP basic auth bcrypt cost factor", application.HTTPBasicAuthBcryptCost, "redeploy", false, nil, nil),
		e01dItem("http_basic_auth_argon2id_memory_cost", "HTTP basic auth Argon2id memory (KiB)", application.HTTPBasicAuthArgon2idMemoryCost, "redeploy", false, nil, nil),
		e01dItem("http_basic_auth_argon2id_time_cost", "HTTP basic auth Argon2id iterations", application.HTTPBasicAuthArgon2idTimeCost, "redeploy", false, nil, nil),
	}
}

func e01dEnvironmentItems(variables []models.EnvironmentVariable, appKey string) []map[string]any {
	sorted := make([]models.EnvironmentVariable, len(variables))
	copy(sorted, variables)
	sort.SliceStable(sorted, func(i, j int) bool {
		return strings.ToLower(sorted[i].Key) < strings.ToLower(sorted[j].Key)
	})

	items := make([]map[string]any, 0, len(sorted))
	for index := range sorted {
		items = append(items, e01dEnvironmentItem(&sorted[index], appKey))
	}

	return items
}

func e01dEnvironmentItem(variable *models.EnvironmentVariable, appKey string) map[string]any {
	impact := "redeploy"
	if variable.IsBuildtime {
		impact = "build"
	}
	value := variable.PlainValue()
	compare := map[string]any{
		"value_hash":   e01dSensitiveHash(value, appKey),
		"is_multiline": variable.IsMultiline,
		"is_literal":   variable.IsLiteral,
		"is_buildtime": variable.IsBuildtime,
		"is_runtime":   variable.IsRuntime,
	}
	if variable.IsShownOnce {
		display := "Hidden"
		if flags := e01dEnvironmentFlags(variable); flags != "" {
			display = "Hidden (" + flags + ")"
		}

		return e01dSensitiveItem(variable.Key, variable.Key, compare, impact, appKey, display)
	}

	return e01dItem(variable.Key, variable.Key, e01dSensitiveHash(compare, appKey), impact, false,
		e01dSummarize(value), e01dStringPointerValue(e01dEnvironmentLines(variable)))
}

func e01dEnvironmentFlags(variable *models.EnvironmentVariable) string {
	flags := []string{}
	if variable.IsBuildtime {
		flags = append(flags, "build-time")
	}
	if variable.IsRuntime {
		flags = append(flags, "runtime")
	}
	if variable.IsMultiline {
		flags = append(flags, "multiline")
	}
	if variable.IsLiteral {
		flags = append(flags, "literal")
	}

	return strings.Join(flags, ", ")
}

func e01dEnvironmentLines(variable *models.EnvironmentVariable) string {
	lines := []string{}
	if value := variable.PlainValue(); value != "" {
		lines = append(lines, value)
	}
	lines = append(lines,
		"Available at build: "+e01dEnabled(variable.IsBuildtime),
		"Available at runtime: "+e01dEnabled(variable.IsRuntime),
		"Multiline: "+e01dEnabled(variable.IsMultiline),
		"Literal: "+e01dEnabled(variable.IsLiteral),
	)

	return strings.Join(lines, "\n")
}

func e01dStorageItems(application *models.Application, volumes []models.LocalPersistentVolume, files []models.LocalFileVolume) []map[string]any {
	items := []map[string]any{}
	for index := range volumes {
		volume := &volumes[index]
		hostPath := ""
		if volume.HostPath != nil {
			hostPath = *volume.HostPath
		}
		if hostPath == "" && e01dIsPreviewVolume(application.UUID, volume.Name) {
			continue
		}
		source := hostPath
		label := "Volume mount"
		if hostPath != "" {
			label = "Directory mount"
		} else {
			source = volume.Name
		}
		items = append(items, e01dItem("volume_"+fmt.Sprint(volume.ID), label,
			map[string]any{"source": source, "destination": volume.MountPath}, "redeploy", false,
			source+" → "+volume.MountPath, nil))
	}
	for index := range files {
		file := &files[index]
		label := "File mount"
		if file.IsDirectory {
			label = "Directory mount"
		}
		mountPath := ""
		if file.MountPath != nil {
			mountPath = *file.MountPath
		}
		items = append(items, e01dItem("file_"+fmt.Sprint(file.ID), label,
			map[string]any{"source": file.FsPath, "destination": mountPath}, "redeploy", false,
			file.FsPath+" → "+mountPath, nil))
	}

	return items
}

func e01dIsPreviewVolume(applicationUUID, name string) bool {
	if !strings.HasPrefix(name, applicationUUID) {
		return false
	}

	return e01dPreviewVolume.MatchString(name)
}

// e01dItem is ApplicationConfigurationSnapshot::item().
func e01dItem(key, label string, value any, impact string, sensitive bool, displayValue any, displayFull *string) map[string]any {
	normalized := e01dNormalizeValue(value)
	display := displayValue
	if display == nil {
		display = e01dDisplayValue(normalized)
	}
	full := any(nil)
	if !sensitive {
		if displayFull != nil {
			full = e01dExpandableText(*displayFull)
		} else {
			full = e01dExpandableText(e01dStringifyValue(normalized))
		}
	}

	return map[string]any{
		"key":           key,
		"label":         label,
		"impact":        impact,
		"sensitive":     sensitive,
		"diff_mode":     "default",
		"compare_value": normalized,
		"display_value": display,
		"display_full":  full,
	}
}

// e01dSensitiveItem is item() with a hidden value: only its HMAC is stored.
func e01dSensitiveItem(key, label string, value any, impact string, appKey string, displayValue string) map[string]any {
	return map[string]any{
		"key":           key,
		"label":         label,
		"impact":        impact,
		"sensitive":     true,
		"diff_mode":     "default",
		"compare_value": e01dSensitiveHash(e01dNormalizeValue(value), appKey),
		"display_value": displayValue,
		"display_full":  nil,
	}
}

// e01dSensitiveHash is sensitiveHash(): an HMAC over the JSON of the value.
func e01dSensitiveHash(value any, appKey string) string {
	mac := hmac.New(sha256.New, []byte(appKey))
	_, _ = mac.Write([]byte(e01dJSON(value)))

	return hex.EncodeToString(mac.Sum(nil))
}

func e01dNormalizeValue(value any) any {
	if value == nil {
		return nil
	}
	reflected := reflect.ValueOf(value)
	if reflected.Kind() == reflect.Pointer {
		if reflected.IsNil() {
			return nil
		}

		return e01dNormalizeValue(reflected.Elem().Interface())
	}

	switch typed := value.(type) {
	case string:
		if typed == "" {
			return nil
		}

		return typed
	case []string:
		values := make([]any, 0, len(typed))
		for _, entry := range typed {
			values = append(values, entry)
		}

		return values
	case map[string]int:
		values := map[string]any{}
		for key, entry := range typed {
			values[key] = entry
		}

		return values
	case []any, map[string]any:
		return e01dSortRecursive(typed)
	case bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
		return typed
	default:
		if text, ok := typed.(fmt.Stringer); ok {
			return text.String()
		}

		return fmt.Sprint(typed)
	}
}

// e01dSortRecursive is Arr::sortRecursive().
func e01dSortRecursive(value any) any {
	switch typed := value.(type) {
	case []any:
		sorted := make([]any, 0, len(typed))
		for _, entry := range typed {
			sorted = append(sorted, e01dSortRecursive(entry))
		}
		sort.SliceStable(sorted, func(i, j int) bool {
			return e01dJSON(sorted[i]) < e01dJSON(sorted[j])
		})

		return sorted
	case map[string]any:
		sorted := make(map[string]any, len(typed))
		for key, entry := range typed {
			sorted[key] = e01dSortRecursive(entry)
		}

		return sorted
	default:
		return typed
	}
}

func e01dDisplayValue(value any) string {
	switch typed := value.(type) {
	case nil:
		return "-"
	case bool:
		if typed {
			return "Enabled"
		}

		return "Disabled"
	case []any, map[string]any:
		return e01dSummarize(e01dJSON(typed))
	default:
		return e01dSummarize(fmt.Sprint(value))
	}
}

func e01dStringifyValue(value any) string {
	switch value.(type) {
	case nil, bool:
		return ""
	case []any, map[string]any:
		return e01dJSON(value)
	default:
		return fmt.Sprint(value)
	}
}

// e01dSummarize is summarizeText(): a truncation, and a line count for a
// multi-line value.
func e01dSummarize(value string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return "-"
	}
	if strings.Contains(trimmed, "\n") {
		return e01dLimit(trimmed, 80) + fmt.Sprintf(" (%d lines)", strings.Count(trimmed, "\n")+1)
	}

	return e01dLimit(trimmed, e01dSingleLineLimit)
}

// e01dExpandableText is expandableText(): a value worth expanding, or nil.
func e01dExpandableText(value string) any {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return nil
	}
	if strings.Contains(trimmed, "\n") || len([]rune(trimmed)) > e01dSingleLineLimit {
		return trimmed
	}

	return nil
}

func e01dLimit(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}

	return string(runes[:limit]) + "..."
}

func e01dFlattenItems(snapshot map[string]any) map[string]map[string]any {
	items := map[string]map[string]any{}
	for sectionKey, sectionValue := range e01dMap(snapshot["sections"]) {
		section := e01dMap(sectionValue)
		for _, item := range e01dItems(sectionValue) {
			entry := e01dMap(item)
			entry["section"] = sectionKey
			entry["section_label"] = section["label"]
			items[sectionKey+"."+e01dString(item["key"])] = entry
		}
	}

	return items
}

func e01dDynamicSection(section string) bool {
	return section == "environment" || section == "storage"
}

func e01dSameValue(left, right any) bool {
	return e01dJSON(e01dNormalizeValue(left)) == e01dJSON(e01dNormalizeValue(right))
}

// e01dJSON is json_encode() without HTML escaping, with an escaped slash.
func e01dJSON(value any) string {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return "null"
	}

	return strings.ReplaceAll(strings.TrimSuffix(buffer.String(), "\n"), "/", `\/`)
}

func e01dMap(value any) map[string]any {
	switch typed := value.(type) {
	case map[string]any:
		return typed
	default:
		return map[string]any{}
	}
}

func e01dItems(section any) []map[string]any {
	sectionMap := e01dMap(section)
	switch list := sectionMap["items"].(type) {
	case []map[string]any:
		return list
	case []any:
		items := make([]map[string]any, 0, len(list))
		for _, entry := range list {
			items = append(items, e01dMap(entry))
		}

		return items
	default:
		return nil
	}
}

func e01dSetting(settings *models.ApplicationSetting, read func(*models.ApplicationSetting) any) any {
	if settings == nil {
		return nil
	}

	return read(settings)
}

func e01dStopGracePeriod(settings *models.ApplicationSetting) any {
	if settings == nil || settings.StopGracePeriod == nil {
		return nil
	}
	if *settings.StopGracePeriod == 30 {
		return nil
	}

	return int(*settings.StopGracePeriod)
}

func e01dPortOverrides(application *models.Application) any {
	if application.DomainPortOverrides == nil {
		return nil
	}

	return application.DomainPortOverrides.V
}

func e01dNoindexDomains(application *models.Application) any {
	if application.NoindexDomains == nil {
		return nil
	}

	return application.NoindexDomains.V
}

func e01dComposeDomains(application *models.Application) any {
	if application.DockerComposeDomains == nil || strings.TrimSpace(*application.DockerComposeDomains) == "" {
		return nil
	}
	var decoded any
	if err := json.Unmarshal([]byte(*application.DockerComposeDomains), &decoded); err != nil {
		return nil
	}

	return decoded
}

func e01dHTTPPassword(application *models.Application) any {
	if application.HTTPBasicAuthPassword == nil {
		return nil
	}

	return application.HTTPBasicAuthPassword.Value
}

func e01dEnabled(value bool) string {
	if value {
		return "enabled"
	}

	return "disabled"
}

func e01dString(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case nil:
		return ""
	default:
		return fmt.Sprint(value)
	}
}

func e01dBool(value any) bool {
	typed, ok := value.(bool)

	return ok && typed
}

func e01dFilled(value any) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case string:
		return strings.TrimSpace(typed) != ""
	default:
		return true
	}
}

func e01dOrString(value any, fallback string) string {
	if !e01dFilled(value) {
		return fallback
	}

	return e01dString(value)
}

func e01dStringPointerValue(value string) *string {
	return &value
}
