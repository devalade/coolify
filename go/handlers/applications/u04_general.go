package applications

import (
	"context"
	"fmt"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/internal/domains"
	"app/models"
	"app/policies"
)

// The patterns of ValidationPatterns that this screen checks. Go regular
// expressions have no lookahead, so a few PHP patterns are simplified.
const (
	u04NamePattern          = `^[\p{L}\p{M}\p{N}\s\-_.@/&()#,:+]+$`
	u04DescriptionPattern   = `^[\p{L}\p{M}\p{N}\s\-_.,!?()'"+=*@/&]+$`
	u04DirectoryPattern     = `^/([a-zA-Z0-9._\-/~@+]*)?$`
	u04FilePathPattern      = `^/[a-zA-Z0-9._\-/~@+]+$`
	u04DockerTargetPattern  = `^[a-zA-Z0-9._-]*$`
	u04ContainerNamePattern = `^[a-zA-Z0-9][a-zA-Z0-9._-]*$`
	u04CommandPattern       = `^(?:[ \t]+|&&|\|\||"[^"$\x60\\\n\r]*"|'[^'\n\r]*'|[a-zA-Z0-9._\-\/=:@,+\[\]{}#%^~*?!]+)+$`
)

// U04GeneralForm is the General screen: the application details plus its build
// and deploy settings, as App\Livewire\Project\Application\General holds them.
type U04GeneralForm struct {
	Name                      string  `json:"name"`
	Description               *string `json:"description"`
	BuildPack                 string  `json:"build_pack"`
	StaticImage               string  `json:"static_image"`
	SiteType                  string  `json:"site_type"`
	BaseDirectory             string  `json:"base_directory"`
	PublishDirectory          *string `json:"publish_directory"`
	DockerfileLocation        *string `json:"dockerfile_location"`
	DockerComposeLocation     *string `json:"docker_compose_location"`
	DockerfileTargetBuild     *string `json:"dockerfile_target_build"`
	InstallCommand            *string `json:"install_command"`
	BuildCommand              *string `json:"build_command"`
	StartCommand              *string `json:"start_command"`
	WatchPaths                *string `json:"watch_paths"`
	PortsExposes              *string `json:"ports_exposes"`
	PortsMappings             *string `json:"ports_mappings"`
	CustomNetworkAliases      *string `json:"custom_network_aliases"`
	Dockerfile                *string `json:"dockerfile"`
	DockerImageName           *string `json:"docker_registry_image_name"`
	DockerImageTag            *string `json:"docker_registry_image_tag"`
	IsBuildServerEnabled      bool    `json:"is_build_server_enabled"`
	IsPreserveRepository      bool    `json:"is_preserve_repository_enabled"`
	PreDeploymentCommand      *string `json:"pre_deployment_command"`
	PreDeploymentContainer    *string `json:"pre_deployment_command_container"`
	PostDeploymentCommand     *string `json:"post_deployment_command"`
	PostDeploymentContainer   *string `json:"post_deployment_command_container"`
	CustomDockerRunOptions    *string `json:"custom_docker_run_options"`
	CustomNginxConfiguration  *string `json:"custom_nginx_configuration"`
	ComposeCustomBuildCommand *string `json:"docker_compose_custom_build_command"`
	ComposeCustomStartCommand *string `json:"docker_compose_custom_start_command"`
}

func (f *U04GeneralForm) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Name, rule.Required, rule.Max(255), rule.Regex(u04NamePattern)),
		rule.Field(&f.Description, rule.Max(255), rule.Regex(u04DescriptionPattern)),
		rule.Field(&f.BuildPack, rule.Required, rule.In(
			string(models.BuildPackRailpack), string(models.BuildPackNixpacks), string(models.BuildPackStatic),
			string(models.BuildPackDockerfile), string(models.BuildPackDockerCompose), string(models.BuildPackDockerImage),
		)),
		rule.Field(&f.SiteType, rule.Required, rule.In("dynamic", "static", "spa")),
		rule.Field(&f.BaseDirectory, rule.Required, rule.Regex(u04DirectoryPattern)),
		rule.Field(&f.PublishDirectory, rule.Regex(u04DirectoryPattern)),
		rule.Field(&f.DockerfileLocation, rule.Regex(u04FilePathPattern)),
		rule.Field(&f.DockerComposeLocation, rule.Regex(u04FilePathPattern)),
		rule.Field(&f.DockerfileTargetBuild, rule.Regex(u04DockerTargetPattern)),
		rule.Field(&f.InstallCommand, rule.Max(1000), rule.Regex(u04CommandPattern)),
		rule.Field(&f.BuildCommand, rule.Max(1000), rule.Regex(u04CommandPattern)),
		rule.Field(&f.StartCommand, rule.Max(1000), rule.Regex(u04CommandPattern)),
		rule.Field(&f.PreDeploymentContainer, rule.Regex(u04ContainerNamePattern)),
		rule.Field(&f.PostDeploymentContainer, rule.Regex(u04ContainerNamePattern)),
		rule.Field(&f.PortsExposes, rule.Func(u04ExposedPortsRule)),
		rule.Field(&f.PortsMappings, rule.Func(u04PortMappingsRule)),
		rule.Field(&f.ComposeCustomBuildCommand, rule.Max(1000), rule.Regex(u04CommandPattern)),
		rule.Field(&f.ComposeCustomStartCommand, rule.Max(1000), rule.Regex(u04CommandPattern)),
	)
}

// U04GeneralValues is the current value of every field of the page.
type U04GeneralValues struct {
	Name                      string `json:"name"`
	Description               string `json:"description"`
	BuildPack                 string `json:"buildPack"`
	StaticImage               string `json:"staticImage"`
	SiteType                  string `json:"siteType"`
	BaseDirectory             string `json:"baseDirectory"`
	PublishDirectory          string `json:"publishDirectory"`
	DockerfileLocation        string `json:"dockerfileLocation"`
	DockerComposeLocation     string `json:"dockerComposeLocation"`
	DockerfileTargetBuild     string `json:"dockerfileTargetBuild"`
	InstallCommand            string `json:"installCommand"`
	BuildCommand              string `json:"buildCommand"`
	StartCommand              string `json:"startCommand"`
	WatchPaths                string `json:"watchPaths"`
	PortsExposes              string `json:"portsExposes"`
	PortsMappings             string `json:"portsMappings"`
	CustomNetworkAliases      string `json:"customNetworkAliases"`
	Dockerfile                string `json:"dockerfile"`
	DockerImageName           string `json:"dockerImageName"`
	DockerImageTag            string `json:"dockerImageTag"`
	PreDeploymentCommand      string `json:"preDeploymentCommand"`
	PreDeploymentContainer    string `json:"preDeploymentCommandContainer"`
	PostDeploymentCommand     string `json:"postDeploymentCommand"`
	PostDeploymentContainer   string `json:"postDeploymentCommandContainer"`
	CustomDockerRunOptions    string `json:"customDockerRunOptions"`
	CustomNginxConfiguration  string `json:"customNginxConfiguration"`
	ComposeCustomBuildCommand string `json:"dockerComposeCustomBuildCommand"`
	ComposeCustomStartCommand string `json:"dockerComposeCustomStartCommand"`
	IsBuildServerEnabled      bool   `json:"isBuildServerEnabled"`
	IsPreserveRepository      bool   `json:"isPreserveRepository"`
}

// U04GeneralOptions are the switches that decide which fields the page shows.
type U04GeneralOptions struct {
	IsDockerImage       bool `json:"isDockerImage"`
	IsCompose           bool `json:"isCompose"`
	IsStaticSite        bool `json:"isStaticSite"`
	HasDockerfile       bool `json:"hasDockerfile"`
	CanSetBuildCommands bool `json:"canSetBuildCommands"`
	SupportsWatchPaths  bool `json:"supportsWatchPaths"`
	CanChooseBuildPack  bool `json:"canChooseBuildPack"`
}

// U04General answers GET of the application configuration page.
func U04General(r *web.Request) *web.Response {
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
	_, isSwarm, err := u04Destination(r, application)
	if err != nil {
		return web.Fail(err)
	}
	canUseBuildServers, err := auth.Allows(r.Context(), u04User(r), policies.UseBuildServers(project.TeamID))
	if err != nil {
		return web.Fail(err)
	}
	hasBuildServers, err := u04HasBuildServers(r, project.TeamID)
	if err != nil {
		return web.Fail(err)
	}
	supportsWatchPaths, err := application.SupportsWatchPaths(r)
	if err != nil {
		return web.Fail(err)
	}

	return inertia.Render("Project/Application/General", inertia.Props{
		"screen":             screen,
		"canUseBuildServers": canUseBuildServers,
		"hasBuildServers":    hasBuildServers,
		"isSwarm":            isSwarm,
		"form":               u04GeneralValues(application, screen.CanUpdate, supportsWatchPaths),
		"options": U04GeneralOptions{
			IsDockerImage:       application.BuildPack == models.BuildPackDockerImage,
			IsCompose:           application.BuildPack == models.BuildPackDockerCompose,
			IsStaticSite:        application.Settings != nil && application.Settings.IsStatic,
			HasDockerfile:       application.Dockerfile != nil && *application.Dockerfile != "",
			CanSetBuildCommands: application.CouldSetBuildCommands(),
			SupportsWatchPaths:  supportsWatchPaths,
			CanChooseBuildPack:  (application.Dockerfile == nil || *application.Dockerfile == "") && screen.CanUpdate,
		},
	})
}

// U04GeneralUpdate answers POST of the configuration page. It writes the
// application details, the build and deploy settings, and the settings row.
func U04GeneralUpdate(r *web.Request) *web.Response {
	project, environment, application, failure := u04Route(r)
	if failure != nil {
		return failure
	}
	if failure := u04AuthorizeUpdate(r, application); failure != nil {
		return failure
	}

	form, err := r.Validate[U04GeneralForm]()
	if err != nil {
		return web.Fail(err)
	}

	buildPack := models.BuildPackType(form.BuildPack)
	if application.BuildPack == models.BuildPackDockerImage || (application.Dockerfile != nil && *application.Dockerfile != "") {
		buildPack = application.BuildPack
	}
	settings := u04SiteSettings(form.SiteType)
	if buildPack != models.BuildPackRailpack && buildPack != models.BuildPackNixpacks {
		settings["is_static"] = buildPack == models.BuildPackStatic
		settings["is_spa"] = false
	}
	if form.IsBuildServerEnabled && (application.Settings == nil || !application.Settings.IsBuildServerEnabled) {
		if err := auth.Authorize(r.Context(), policies.UseBuildServers(project.TeamID)); err != nil {
			return web.Fail(err)
		}
	}

	portsExposes := u04Blank(u04String(form.PortsExposes))
	if buildPack == models.BuildPackStatic && portsExposes == nil {
		portsExposes = u04StringPointer("80")
	}

	values := db.Values{
		"name":                                strings.TrimSpace(form.Name),
		"description":                         u04Blank(u04String(form.Description)),
		"build_pack":                          buildPack,
		"static_image":                        u04StaticImage(form.StaticImage),
		"base_directory":                      strings.TrimSpace(form.BaseDirectory),
		"publish_directory":                   u04Blank(u04String(form.PublishDirectory)),
		"dockerfile_location":                 u04Blank(u04String(form.DockerfileLocation)),
		"docker_compose_location":             u04Blank(u04String(form.DockerComposeLocation)),
		"dockerfile_target_build":             u04Blank(u04String(form.DockerfileTargetBuild)),
		"install_command":                     u04Blank(u04String(form.InstallCommand)),
		"build_command":                       u04Blank(u04String(form.BuildCommand)),
		"start_command":                       u04Blank(u04String(form.StartCommand)),
		"watch_paths":                         u04Blank(u04String(form.WatchPaths)),
		"ports_exposes":                       portsExposes,
		"ports_mappings":                      u04Blank(u04String(form.PortsMappings)),
		"custom_network_aliases":              u04Blank(u04String(form.CustomNetworkAliases)),
		"dockerfile":                          u04Blank(u04String(form.Dockerfile)),
		"docker_registry_image_name":          u04Blank(u04String(form.DockerImageName)),
		"docker_registry_image_tag":           u04Blank(u04String(form.DockerImageTag)),
		"pre_deployment_command":              u04Blank(u04String(form.PreDeploymentCommand)),
		"pre_deployment_command_container":    u04Blank(u04String(form.PreDeploymentContainer)),
		"post_deployment_command":             u04Blank(u04String(form.PostDeploymentCommand)),
		"post_deployment_command_container":   u04Blank(u04String(form.PostDeploymentContainer)),
		"custom_docker_run_options":           u04Blank(u04String(form.CustomDockerRunOptions)),
		"custom_nginx_configuration":          u04Blank(u04String(form.CustomNginxConfiguration)),
		"docker_compose_custom_build_command": u04Blank(u04String(form.ComposeCustomBuildCommand)),
		"docker_compose_custom_start_command": u04Blank(u04String(form.ComposeCustomStartCommand)),
	}
	settings["is_build_server_enabled"] = form.IsBuildServerEnabled
	settings["is_preserve_repository_enabled"] = form.IsPreserveRepository

	if buildPack == models.BuildPackDockerfile && values["dockerfile_location"] == nil {
		values["dockerfile_location"] = "/Dockerfile"
	}
	if buildPack == models.BuildPackDockerCompose && values["docker_compose_location"] == nil {
		values["docker_compose_location"] = "/docker-compose.yaml"
	}

	if err := model.Update(r, application, values); err != nil {
		return web.Fail(fmt.Errorf("update application %q: %w", application.UUID, err))
	}
	if err := u04UpdateSettings(r, application, settings); err != nil {
		return web.Fail(err)
	}

	u04FlashToast(r, "success", "Application settings updated!")

	return web.Redirect(u04ApplicationHref(project.UUID, environment.UUID, application.UUID))
}

// u04GeneralValues reads the form from the application. Commands, the
// Dockerfile, and the Nginx configuration may hold credentials, so only a user
// who may update the application receives them.
func u04GeneralValues(application *models.Application, canViewSecrets, supportsWatchPaths bool) U04GeneralValues {
	values := U04GeneralValues{
		Name:                    application.Name,
		Description:             u04String(application.Description),
		BuildPack:               string(application.BuildPack),
		StaticImage:             application.StaticImage,
		SiteType:                u04SiteType(application.Settings),
		BaseDirectory:           application.BaseDirectory,
		PortsExposes:            u04String(application.PortsExposes),
		PortsMappings:           u04String(application.PortsMappings),
		CustomNetworkAliases:    u04String(application.CustomNetworkAliases),
		DockerImageName:         u04String(application.DockerRegistryImageName),
		DockerImageTag:          u04String(application.DockerRegistryImageTag),
		PreDeploymentContainer:  u04String(application.PreDeploymentCommandContainer),
		PostDeploymentContainer: u04String(application.PostDeploymentCommandContainer),
	}
	if values.StaticImage == "" {
		values.StaticImage = "nginx:alpine"
	}
	values.PublishDirectory = u04String(application.PublishDirectory)
	values.DockerfileLocation = u04String(application.DockerfileLocation)
	if values.DockerfileLocation == "" && application.BuildPack == models.BuildPackDockerfile {
		values.DockerfileLocation = "/Dockerfile"
	}
	values.DockerComposeLocation = u04String(application.DockerComposeLocation)
	values.DockerfileTargetBuild = u04String(application.DockerfileTargetBuild)
	if supportsWatchPaths {
		values.WatchPaths = u04String(application.WatchPaths)
	}
	if canViewSecrets {
		values.InstallCommand = u04String(application.InstallCommand)
		values.BuildCommand = u04String(application.BuildCommand)
		values.StartCommand = u04String(application.StartCommand)
		values.Dockerfile = u04String(application.Dockerfile)
		values.PreDeploymentCommand = u04String(application.PreDeploymentCommand)
		values.PostDeploymentCommand = u04String(application.PostDeploymentCommand)
		values.CustomDockerRunOptions = u04String(application.CustomDockerRunOptions)
		values.CustomNginxConfiguration = u04String(application.NginxConfiguration())
	}

	return values
}

// u04SiteSettings turns the site type of the page into the two settings that
// the deployment reads.
func u04SiteSettings(siteType string) db.Values {
	return db.Values{
		"is_static": siteType != "dynamic",
		"is_spa":    siteType == "spa",
	}
}

func u04StaticImage(value string) string {
	switch value {
	case "apache:alpine":
		return value
	default:
		return "nginx:alpine"
	}
}

func u04ExposedPortsRule(_ context.Context, field validation.Field) error {
	value := strings.ReplaceAll(strings.TrimSpace(field.String()), " ", "")
	if value == "" || domains.IsValidExposedPorts(value) {
		return nil
	}

	return field.Fail("The :attribute must be a comma-separated list of port numbers.")
}

func u04PortMappingsRule(_ context.Context, field validation.Field) error {
	value := strings.ReplaceAll(strings.TrimSpace(field.String()), " ", "")
	if value == "" || domains.IsValidPortMapping(value) {
		return nil
	}

	return field.Fail("The :attribute must be a comma-separated list of host:container ports.")
}

func u04HasBuildServers(r *web.Request, teamID int64) (bool, error) {
	count, err := models.BuildServers(teamID)(model.Query[models.Server]()).Count(r)
	if err != nil {
		return false, fmt.Errorf("count the build servers of team %d: %w", teamID, err)
	}

	return count > 0, nil
}

func u04ApplicationHref(projectUUID, environmentUUID, applicationUUID string) string {
	return "/project/" + projectUUID + "/environment/" + environmentUUID + "/application/" + applicationUUID
}
