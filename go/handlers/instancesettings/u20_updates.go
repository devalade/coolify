package instancesettings

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"go.laravel.com/config"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"app/internal/containerfiles"
	"app/internal/proxy"
	"app/internal/serverchecks"
	"app/internal/ssh"
	"app/jobs"
	"app/models"
)

var (
	u20CustomTagPattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`)
	u20CronNames        = []string{"@hourly", "@daily", "@weekly", "@monthly", "@yearly"}
)

// u20UpdatesRequest is the updates form.
type u20UpdatesRequest struct {
	AutoUpdateFrequency  string  `json:"autoUpdateFrequency"`
	UpdateCheckFrequency string  `json:"updateCheckFrequency"`
	IsAutoUpdateEnabled  bool    `json:"isAutoUpdateEnabled"`
	DockerRegistryURL    string  `json:"dockerRegistryUrl"`
	UpdateChannel        string  `json:"updateChannel"`
	UpdateCustomTag      *string `json:"updateCustomTag"`
}

// u20CheckForUpdates runs the version check and reports whether this instance
// now sees a newer version. The tests replace it to stay off the network.
var u20CheckForUpdates = func(ctx context.Context) error {
	return jobs.CheckForUpdates{
		CDNTries: 1,
		IsDev:    config.From(ctx).App.Env == "local",
		IsCloud:  u20Cloud(),
	}.Handle(ctx)
}

// u20SyncRegistry writes REGISTRY_URL to the .env of the Coolify installation
// on the localhost server. The tests replace it to stay off SSH.
var u20SyncRegistry = func(ctx context.Context, server *models.Server, registryURL string) error {
	target, err := containerfiles.TargetForServer(ctx, server)
	if err != nil {
		return err
	}
	envFile := "/data/coolify/source/.env"
	sed := proxy.ShellQuote("s|^REGISTRY_URL=.*|REGISTRY_URL=" + registryURL + "|")
	line := proxy.ShellQuote("REGISTRY_URL=" + registryURL)
	commands := []string{
		"if grep -q '^REGISTRY_URL=' " + envFile + "; then",
		"    sed -i " + sed + " " + envFile,
		"else",
		"    printf '%s\\n' " + line + " | tee -a " + envFile + " > /dev/null",
		"fi",
	}
	_, err = ssh.NewRunner(ssh.DefaultOptions()).Run(ctx, target, commands, ssh.RunOptions{})

	return err
}

// U20Updates answers GET /settings/updates.
func U20Updates(r *web.Request) *web.Response {
	page, failure := u20Load(r)
	if failure != nil {
		return failure
	}
	settings := page.settings
	registry := settings.DockerRegistryURL
	if registry == "" {
		registry = "docker.io"
	}

	return inertia.Render("Settings/Updates", inertia.Props{
		"settings": map[string]any{
			"autoUpdateFrequency":  settings.AutoUpdateFrequency,
			"updateCheckFrequency": settings.UpdateCheckFrequency,
			"isAutoUpdateEnabled":  settings.IsAutoUpdateEnabled,
			"dockerRegistryUrl":    registry,
			"updateChannel":        settings.UpdateChannel,
			"updateCustomTag":      u20Text(settings.UpdateCustomTag),
			"newVersionAvailable":  settings.NewVersionAvailable,
		},
		"cloud": u20Cloud(),
	})
}

// U20UpdateUpdates answers PATCH /settings/updates.
func U20UpdateUpdates(r *web.Request) *web.Response {
	page, failure := u20Load(r)
	if failure != nil {
		return failure
	}
	form, err := r.Bind[u20UpdatesRequest]()
	if err != nil {
		return web.Fail(err)
	}

	form.AutoUpdateFrequency = strings.TrimSpace(form.AutoUpdateFrequency)
	form.UpdateCheckFrequency = strings.TrimSpace(form.UpdateCheckFrequency)
	tag := strings.TrimSpace(u20Text(form.UpdateCustomTag))

	var invalid validation.Errors
	if form.IsAutoUpdateEnabled && !u20CronValid(form.AutoUpdateFrequency) {
		invalid.Add("autoUpdateFrequency", "Invalid Cron / Human expression for Auto Update Frequency.")
	}
	if !u20CronValid(form.UpdateCheckFrequency) {
		invalid.Add("updateCheckFrequency", "Invalid Cron / Human expression for Update Check Frequency.")
	}
	if !slices.Contains([]string{"docker.io", "ghcr.io"}, form.DockerRegistryURL) {
		invalid.Add("dockerRegistryUrl", "The selected docker registry url is invalid.")
	}
	if !slices.Contains([]string{"stable", "preview", "nightly", "custom"}, form.UpdateChannel) {
		invalid.Add("updateChannel", "The selected update channel is invalid.")
	}
	switch {
	case form.UpdateChannel == "custom" && tag == "":
		invalid.Add("updateCustomTag", "The update custom tag field is required when update channel is custom.")
	case utf8.RuneCountInString(tag) > 128:
		invalid.Add("updateCustomTag", "The update custom tag may not be greater than 128 characters.")
	case tag != "" && !u20CustomTagPattern.MatchString(tag):
		invalid.Add("updateCustomTag", "The update custom tag format is invalid.")
	}
	if len(invalid) > 0 {
		return web.InvalidErrors(invalid)
	}

	settings := page.settings
	if registry := settings.DockerRegistryURL; registry != form.DockerRegistryURL && !u20Cloud() {
		server, err := model.Query[models.Server]().WhereEq("id", models.LocalhostServerID).With("settings").First(r)
		if err != nil {
			return web.Fail(fmt.Errorf("load the localhost server: %w", err))
		}
		if err := u20SyncRegistry(r, &server, form.DockerRegistryURL); err != nil {
			u20Toast(r, "error", "Failed to sync REGISTRY_URL to .env. Settings were not saved.")

			return web.Back()
		}
	}

	switched := *settings
	switched.SwitchUpdateChannel(form.UpdateChannel)

	change := newU20Change()
	change.plain("auto_update_frequency", settings.AutoUpdateFrequency, form.AutoUpdateFrequency)
	change.plain("update_check_frequency", settings.UpdateCheckFrequency, form.UpdateCheckFrequency)
	change.bool("is_auto_update_enabled", settings.IsAutoUpdateEnabled, form.IsAutoUpdateEnabled)
	change.plain("docker_registry_url", settings.DockerRegistryURL, form.DockerRegistryURL)
	change.plain("update_channel", settings.UpdateChannel, switched.UpdateChannel)
	change.text("update_custom_tag", settings.UpdateCustomTag, tag)
	change.text("previous_update_channel", settings.PreviousUpdateChannel, u20Text(switched.PreviousUpdateChannel))
	_, channelChanged := change.values["update_channel"]
	_, tagChanged := change.values["update_custom_tag"]

	if err := change.save(r, settings, "ui.instance.settings.updated", "updates"); err != nil {
		return web.Fail(fmt.Errorf("save the update settings: %w", err))
	}
	if channelChanged || tagChanged {
		if err := u20CheckForUpdates(r); err != nil {
			return web.Fail(fmt.Errorf("check for updates after a channel change: %w", err))
		}
	}
	u20Toast(r, "success", "Settings updated!")

	return web.Back()
}

// U20CheckUpdatesNow answers POST /settings/updates/check.
func U20CheckUpdatesNow(r *web.Request) *web.Response {
	if _, failure := u20Load(r); failure != nil {
		return failure
	}
	if err := u20CheckForUpdates(r); err != nil {
		u20Toast(r, "error", "Could not check for updates. Try again later.")

		return web.Back()
	}
	settings, err := models.InstanceSettingsFor(r)
	if err != nil {
		return web.Fail(err)
	}
	if settings.NewVersionAvailable {
		u20Toast(r, "success", "New version available!")
	} else {
		u20Toast(r, "success", "No new version available.")
	}

	return web.Back()
}

// u20CronValid is validate_cron_expression(): a cron expression or one of the
// names the schedules accept.
func u20CronValid(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" {
		return false
	}
	if slices.Contains(u20CronNames, value) {
		return true
	}
	if _, ok := serverchecks.ValidCronStrings[value]; ok {
		return true
	}
	_, err := serverchecks.ParseCron(value)

	return err == nil
}
