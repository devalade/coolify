package applications

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/models"
	"app/policies"
)

var (
	u04ContainerNamePrefix = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
	u04GpuCount            = regexp.MustCompile(`^(?:all|[1-9][0-9]*)$`)
	u04ResolverName        = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
)

// u04CertificateResolverNone is the resolver name that turns HTTPS off for a
// resource, as ServerSetting::TRAEFIK_CERTIFICATE_RESOLVER_NONE.
const u04CertificateResolverNone = "none"

// U04AdvancedValues is the current value of every field of the Advanced page.
type U04AdvancedValues struct {
	DisableBuildCache         bool   `json:"disableBuildCache"`
	InjectBuildArgs           bool   `json:"injectBuildArgs"`
	IncludeSourceCommit       bool   `json:"includeSourceCommit"`
	IncludeNetworkHosts       bool   `json:"includeNetworkHosts"`
	IsAutoDeployEnabled       bool   `json:"isAutoDeployEnabled"`
	IsAutoCancelQueued        bool   `json:"isAutoCancelQueued"`
	IsAutoCancelBuilding      bool   `json:"isAutoCancelBuilding"`
	IsGitSubmodulesEnabled    bool   `json:"isGitSubmodulesEnabled"`
	IsGitLfsEnabled           bool   `json:"isGitLfsEnabled"`
	IsGitShallowCloneEnabled  bool   `json:"isGitShallowCloneEnabled"`
	IsRawComposeDeployment    bool   `json:"isRawComposeDeployment"`
	IsConnectToDockerNetwork  bool   `json:"isConnectToDockerNetwork"`
	IsConsistentContainerName bool   `json:"isConsistentContainerName"`
	CustomInternalName        string `json:"customInternalName"`
	CustomContainerNamePrefix string `json:"customContainerNamePrefix"`
	StopGracePeriod           string `json:"stopGracePeriod"`
	RollingUpdateDrainSeconds int    `json:"rollingUpdateDrainSeconds"`
	MaxRestartCount           int    `json:"maxRestartCount"`
	IsLogDrainEnabled         bool   `json:"isLogDrainEnabled"`
	IsGpuEnabled              bool   `json:"isGpuEnabled"`
	GpuDriver                 string `json:"gpuDriver"`
	GpuCount                  string `json:"gpuCount"`
	GpuDeviceIDs              string `json:"gpuDeviceIds"`
	GpuOptions                string `json:"gpuOptions"`
	IsForceHTTPSEnabled       bool   `json:"isForceHttpsEnabled"`
	IsGzipEnabled             bool   `json:"isGzipEnabled"`
	IsStripprefixEnabled      bool   `json:"isStripprefixEnabled"`
	CertificateResolverMode   string `json:"certificateResolverMode"`
	CertificateResolverName   string `json:"certificateResolverName"`
	ServerCertificateResolver string `json:"serverCertificateResolver"`
	IsTraefikProxy            bool   `json:"isTraefikProxy"`
	ServerSupportsLogDrain    bool   `json:"serverSupportsLogDrain"`
}

// U04AdvancedForm is the Advanced screen. Every listbox and field posts its
// value, so one save writes the settings row in a single request.
type U04AdvancedForm struct {
	DisableBuildCache         bool    `json:"disable_build_cache"`
	InjectBuildArgs           bool    `json:"inject_build_args"`
	IncludeSourceCommit       bool    `json:"include_source_commit"`
	IncludeNetworkHosts       bool    `json:"include_network_hosts"`
	IsAutoDeployEnabled       bool    `json:"is_auto_deploy_enabled"`
	IsAutoCancelQueued        bool    `json:"is_auto_cancel_queued"`
	IsAutoCancelBuilding      bool    `json:"is_auto_cancel_building"`
	IsGitSubmodulesEnabled    bool    `json:"is_git_submodules_enabled"`
	IsGitLfsEnabled           bool    `json:"is_git_lfs_enabled"`
	IsGitShallowCloneEnabled  bool    `json:"is_git_shallow_clone_enabled"`
	IsRawComposeDeployment    bool    `json:"is_raw_compose_deployment"`
	IsConnectToDockerNetwork  bool    `json:"is_connect_to_docker_network"`
	IsConsistentContainerName bool    `json:"is_consistent_container_name"`
	CustomInternalName        *string `json:"custom_internal_name"`
	CustomContainerNamePrefix *string `json:"custom_container_name_prefix"`
	StopGracePeriod           *int64  `json:"stop_grace_period"`
	RollingUpdateDrainSeconds int64   `json:"rolling_update_drain_seconds"`
	MaxRestartCount           int64   `json:"max_restart_count"`
	IsLogDrainEnabled         bool    `json:"is_log_drain_enabled"`
	IsGpuEnabled              bool    `json:"is_gpu_enabled"`
	GpuDriver                 *string `json:"gpu_driver"`
	GpuCount                  *string `json:"gpu_count"`
	GpuDeviceIDs              *string `json:"gpu_device_ids"`
	GpuOptions                *string `json:"gpu_options"`
	IsForceHTTPSEnabled       bool    `json:"is_force_https_enabled"`
	IsGzipEnabled             bool    `json:"is_gzip_enabled"`
	IsStripprefixEnabled      bool    `json:"is_stripprefix_enabled"`
	CertificateResolverMode   string  `json:"certificate_resolver_mode"`
	CertificateResolverName   *string `json:"certificate_resolver_name"`
}

func (f *U04AdvancedForm) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.CustomInternalName, rule.Max(255)),
		rule.Field(&f.CustomContainerNamePrefix, rule.Max(models.MaxContainerNamePrefixLength)),
		rule.Field(&f.StopGracePeriod, rule.Min(models.MinStopGracePeriodSeconds), rule.Max(models.MaxStopGracePeriodSeconds)),
		rule.Field(&f.RollingUpdateDrainSeconds, rule.Min(0), rule.Max(models.MaxRollingUpdateDrainSeconds)),
		rule.Field(&f.MaxRestartCount, rule.Min(0)),
		rule.Field(&f.CertificateResolverMode, rule.Required, rule.In("server", "none", "custom")),
		rule.Field(&f.CertificateResolverName, rule.Max(255), rule.Regex(u04ResolverName.String())),
	)
}

// U04Advanced answers GET of the Advanced screen.
func U04Advanced(r *web.Request) *web.Response {
	project, environment, application, failure := u04Route(r)
	if failure != nil {
		return failure
	}
	allowed, err := auth.Allows(r.Context(), u04User(r), policies.ViewApplication(application))
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return web.Abort(404)
	}
	screen, err := u04Screen(r, project, environment, application)
	if err != nil {
		return web.Fail(err)
	}
	server, _, err := u04Destination(r, application)
	if err != nil {
		return web.Fail(err)
	}

	values, err := u04AdvancedValuesOf(r, application, server)
	if err != nil {
		return web.Fail(err)
	}

	return inertia.Render("Project/Application/Advanced", inertia.Props{
		"screen": screen,
		"form":   values,
	})
}

// U04AdvancedUpdate answers POST of the Advanced screen.
func U04AdvancedUpdate(r *web.Request) *web.Response {
	project, environment, application, failure := u04Route(r)
	if failure != nil {
		return failure
	}
	if failure := u04AuthorizeUpdate(r, application); failure != nil {
		return failure
	}
	if application.Settings == nil {
		return web.Fail(fmt.Errorf("application %d has no settings row", application.ID))
	}

	form, err := r.Validate[U04AdvancedForm]()
	if err != nil {
		return web.Fail(err)
	}

	internalName := u04Slug(form.CustomInternalName)
	if internalName == nil && strings.TrimSpace(u04String(form.CustomInternalName)) != "" {
		return web.Invalid("custom_internal_name", "The custom container name must contain at least one letter or number.")
	}
	if prefix := strings.TrimSpace(u04String(form.CustomContainerNamePrefix)); prefix != "" &&
		prefix != u04String(application.Settings.CustomContainerNamePrefix) && !u04ContainerNamePrefix.MatchString(prefix) {
		return web.Invalid("custom_container_name_prefix", "The container name prefix may only contain lowercase letters, numbers, and single hyphens between them.")
	}
	if u04GpuSelectionChanged(application.Settings, &form) {
		if u04Filled(form.GpuCount) && u04Filled(form.GpuDeviceIDs) {
			return web.Invalid("gpu_count", "You cannot set both GPU count and GPU device IDs.")
		}
		if u04Filled(form.GpuCount) && !u04GpuCount.MatchString(strings.TrimSpace(*form.GpuCount)) {
			return web.Invalid("gpu_count", "GPU count must be a number or \"all\".")
		}
		if u04GpuOptionsChanged(application.Settings, &form) {
			if _, ok := models.ParseGpuOptions(form.GpuOptions); !ok {
				return web.Invalid("gpu_options", "GPU options must be key=value pairs (one per line) or a YAML mapping.")
			}
		}
	}
	if form.IsLogDrainEnabled && !u04LogDrainAvailable(r, application, project.TeamID) {
		return web.Invalid("is_log_drain_enabled", "Log drain is not enabled on this server.")
	}
	resolver := u04ResolverValue(&form)
	if form.CertificateResolverMode == "custom" && resolver == nil {
		return web.Invalid("certificate_resolver_name", "The resolver name field is required when the mode is custom.")
	}
	if resolver != nil && *resolver == u04CertificateResolverNone && form.CertificateResolverMode == "custom" {
		return web.Invalid("certificate_resolver_name", "Choose \"None\" instead of a custom resolver named \"none\".")
	}

	autoCancelQueued := form.IsAutoCancelQueued || form.IsAutoCancelBuilding
	values := db.Values{
		"disable_build_cache":                         form.DisableBuildCache,
		"inject_build_args_to_dockerfile":             form.InjectBuildArgs,
		"include_source_commit_in_build":              form.IncludeSourceCommit,
		"include_network_hosts_in_build":              form.IncludeNetworkHosts,
		"is_auto_deploy_enabled":                      form.IsAutoDeployEnabled,
		"is_auto_cancel_queued_deployments_enabled":   autoCancelQueued,
		"is_auto_cancel_building_deployments_enabled": form.IsAutoCancelBuilding,
		"is_git_submodules_enabled":                   form.IsGitSubmodulesEnabled,
		"is_git_lfs_enabled":                          form.IsGitLfsEnabled,
		"is_git_shallow_clone_enabled":                form.IsGitShallowCloneEnabled,
		"is_raw_compose_deployment_enabled":           form.IsRawComposeDeployment,
		"connect_to_docker_network":                   form.IsConnectToDockerNetwork,
		"is_consistent_container_name_enabled":        form.IsConsistentContainerName,
		"custom_internal_name":                        internalName,
		"custom_container_name_prefix":                u04Prefix(form.CustomContainerNamePrefix),
		"stop_grace_period":                           u04StopGracePeriod(form.StopGracePeriod),
		"rolling_update_drain_seconds":                int32(form.RollingUpdateDrainSeconds),
		"is_log_drain_enabled":                        form.IsLogDrainEnabled,
		"is_gpu_enabled":                              form.IsGpuEnabled,
		"gpu_driver":                                  strings.TrimSpace(u04String(form.GpuDriver)),
		"gpu_count":                                   u04Trimmed(form.GpuCount),
		"gpu_device_ids":                              u04Trimmed(form.GpuDeviceIDs),
		"gpu_options":                                 u04Trimmed(form.GpuOptions),
		"is_force_https_enabled":                      form.IsForceHTTPSEnabled,
		"is_gzip_enabled":                             form.IsGzipEnabled,
		"is_stripprefix_enabled":                      form.IsStripprefixEnabled,
		"traefik_certificate_resolver":                resolver,
	}

	if err := u04UpdateSettings(r, application, values); err != nil {
		return web.Fail(err)
	}
	if err := model.Update(r, application, db.Values{"max_restart_count": int32(form.MaxRestartCount)}); err != nil {
		return web.Fail(fmt.Errorf("update the restart count of application %q: %w", application.UUID, err))
	}

	u04FlashToast(r, "success", "Settings saved.")

	return web.Redirect(u04ApplicationHref(project.UUID, environment.UUID, application.UUID) + "/advanced")
}

// u04AdvancedValuesOf reads the Advanced form.
func u04AdvancedValuesOf(r *web.Request, application *models.Application, server *models.Server) (U04AdvancedValues, error) {
	settings := application.Settings
	if settings == nil {
		return U04AdvancedValues{}, fmt.Errorf("application %d has no settings row", application.ID)
	}

	mode, name := u04ResolverMode(settings.TraefikCertificateResolver)
	values := U04AdvancedValues{
		DisableBuildCache:         settings.DisableBuildCache,
		InjectBuildArgs:           settings.InjectBuildArgsToDockerfile,
		IncludeSourceCommit:       settings.IncludeSourceCommitInBuild,
		IncludeNetworkHosts:       settings.IncludeNetworkHostsInBuild,
		IsAutoDeployEnabled:       settings.IsAutoDeployEnabled,
		IsAutoCancelQueued:        settings.IsAutoCancelQueuedDeploymentsEnabled,
		IsAutoCancelBuilding:      settings.IsAutoCancelBuildingDeploymentsEnabled,
		IsGitSubmodulesEnabled:    settings.IsGitSubmodulesEnabled,
		IsGitLfsEnabled:           settings.IsGitLfsEnabled,
		IsGitShallowCloneEnabled:  settings.IsGitShallowCloneEnabled,
		IsRawComposeDeployment:    settings.IsRawComposeDeploymentEnabled,
		IsConnectToDockerNetwork:  settings.ConnectToDockerNetwork,
		IsConsistentContainerName: settings.IsConsistentContainerNameEnabled,
		CustomInternalName:        u04String(settings.CustomInternalName),
		CustomContainerNamePrefix: u04String(settings.CustomContainerNamePrefix),
		RollingUpdateDrainSeconds: settings.RollingUpdateDrain(),
		MaxRestartCount:           int(application.MaxRestartCount),
		IsLogDrainEnabled:         settings.IsLogDrainEnabled,
		IsGpuEnabled:              settings.IsGpuEnabled,
		GpuDriver:                 settings.GpuDriver,
		GpuCount:                  u04String(settings.GpuCount),
		GpuDeviceIDs:              u04String(settings.GpuDeviceIds),
		GpuOptions:                u04String(settings.GpuOptions),
		IsForceHTTPSEnabled:       settings.IsForceHTTPSEnabled,
		IsGzipEnabled:             settings.IsGzipEnabled,
		IsStripprefixEnabled:      settings.IsStripprefixEnabled,
		CertificateResolverMode:   mode,
		CertificateResolverName:   name,
		ServerSupportsLogDrain:    server != nil && server.IsLogDrainEnabled(),
	}
	if settings.StopGracePeriod != nil {
		values.StopGracePeriod = strconv.Itoa(int(*settings.StopGracePeriod))
	}
	if server != nil {
		values.IsTraefikProxy = server.ProxyType() == models.ProxyTraefik
		values.ServerCertificateResolver = u04String(server.TraefikCertificateResolver(nil))
		if values.ServerCertificateResolver == "" {
			values.ServerCertificateResolver = u04CertificateResolverNone
		}
	} else {
		values.ServerCertificateResolver = u04CertificateResolverNone
	}

	return values, nil
}

func u04ResolverMode(resolver *string) (string, string) {
	if resolver == nil || strings.TrimSpace(*resolver) == "" {
		return "server", ""
	}
	if *resolver == u04CertificateResolverNone {
		return "none", ""
	}

	return "custom", *resolver
}

func u04ResolverValue(form *U04AdvancedForm) *string {
	switch form.CertificateResolverMode {
	case "none":
		return u04StringPointer(u04CertificateResolverNone)
	case "custom":
		return u04Blank(u04String(form.CertificateResolverName))
	default:
		return nil
	}
}

func u04GpuSelectionChanged(settings *models.ApplicationSetting, form *U04AdvancedForm) bool {
	return u04String(settings.GpuCount) != strings.TrimSpace(u04String(form.GpuCount)) ||
		u04String(settings.GpuDeviceIds) != strings.TrimSpace(u04String(form.GpuDeviceIDs))
}

func u04GpuOptionsChanged(settings *models.ApplicationSetting, form *U04AdvancedForm) bool {
	return u04String(settings.GpuOptions) != strings.TrimSpace(u04String(form.GpuOptions))
}

func u04LogDrainAvailable(r *web.Request, application *models.Application, teamID int64) bool {
	server, _, err := u04Destination(r, application)
	if err != nil {
		return false
	}

	return server != nil && server.IsLogDrainEnabled()
}

func u04Filled(value *string) bool {
	return value != nil && strings.TrimSpace(*value) != ""
}

func u04Trimmed(value *string) *string {
	if value == nil {
		return nil
	}
	trimmed := strings.TrimSpace(*value)
	if trimmed == "" {
		return nil
	}

	return &trimmed
}

// u04Slug is the PHP str()->slug() that the custom internal name uses.
func u04Slug(value *string) *string {
	trimmed := strings.ToLower(strings.TrimSpace(u04String(value)))
	if trimmed == "" {
		return nil
	}
	var builder strings.Builder
	dash := false
	for _, char := range trimmed {
		switch {
		case char >= 'a' && char <= 'z', char >= '0' && char <= '9':
			builder.WriteRune(char)
			dash = false
		case !dash && builder.Len() > 0:
			builder.WriteByte('-')
			dash = true
		}
	}
	slug := strings.Trim(builder.String(), "-")
	if slug == "" {
		return nil
	}

	return &slug
}

// u04Prefix slugs an unchanged stored prefix, so older values do not block
// other settings, as the PHP component skips them.
func u04Prefix(value *string) *string {
	trimmed := strings.ToLower(strings.TrimSpace(u04String(value)))
	if trimmed == "" {
		return nil
	}
	var builder strings.Builder
	for _, char := range trimmed {
		if (char >= 'a' && char <= 'z') || (char >= '0' && char <= '9') || char == '-' || char == '_' || char == '.' {
			builder.WriteRune(char)
		} else {
			builder.WriteByte('-')
		}
	}
	prefix := strings.Trim(builder.String(), "-")
	if prefix == "" {
		return nil
	}

	return &prefix
}

func u04StopGracePeriod(value *int64) *int32 {
	if value == nil {
		return nil
	}
	converted := int32(*value)

	return &converted
}
