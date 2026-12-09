package jobs

// J-04 version helpers. The app config object is not attached to a job context
// yet (F-02 follow-up), so the values of config/constants.php that the update
// jobs read come from the same environment variables, with the same defaults.

import (
	"context"
	"fmt"
	"os"

	laravelconfig "go.laravel.com/config"
	"go.laravel.com/db"

	"app/internal/versions"
	"app/models"
)

// j04Env reads an environment variable, falling back to the PHP default.
func j04Env(name, fallback string) string {
	if value, ok := os.LookupEnv(name); ok && value != "" {
		return value
	}

	return fallback
}

// j04SelfHosted is constants.coolify.self_hosted; isCloud() is its negation.
func j04SelfHosted() bool {
	value, ok := os.LookupEnv("SELF_HOSTED")
	if !ok || value == "" {
		return true
	}

	return value != "false" && value != "0"
}

// j04CoolifyVersion is constants.coolify.version.
func j04CoolifyVersion() string {
	return j04Env("COOLIFY_VERSION", "")
}

// j04VersionsURL is constants.coolify.versions_url.
func j04VersionsURL() string {
	return j04Env("VERSIONS_URL", j04Env("CDN_URL", "https://cdn.coollabs.io")+"/coolify/versions.json")
}

// j04UpgradeScriptURL is constants.coolify.upgrade_script_url.
func j04UpgradeScriptURL() string {
	return j04Env("UPGRADE_SCRIPT_URL", j04Env("CDN_URL", "https://cdn.coollabs.io")+"/coolify/upgrade.sh")
}

// j04ConfiguredHelperVersion is constants.coolify.helper_version: the
// HELPER_VERSION of the environment, else the helper pin of upstream.json, else
// the pin this repository currently ships.
func j04ConfiguredHelperVersion(ctx context.Context) string {
	if value := os.Getenv("HELPER_VERSION"); value != "" {
		return value
	}
	if upstream, err := versions.ReadUpstream(j04UpstreamPath(ctx)); err == nil {
		best := ""
		for _, pin := range upstream["helper"] {
			if versions.Higher(pin.Version, best) {
				best = pin.Version
			}
		}
		if best != "" {
			return best
		}
	}

	return "1.0.19"
}

// j04ServiceTemplatesURL is constants.services.official.
func j04ServiceTemplatesURL() string {
	return j04Env("SERVICE_TEMPLATES_URL", "https://cdn.coollabs.io/coolify/service-templates-latest.json")
}

// j04BasePath is base_path().
func j04BasePath(ctx context.Context) string {
	return laravelconfig.From(ctx).App.BasePath
}

// j04VersionsPath is storage_path('app/versions.json').
func j04VersionsPath(ctx context.Context) string {
	return laravelconfig.From(ctx).App.StoragePath("app", "versions.json")
}

// j04UpstreamPath is base_path('upstream.json').
func j04UpstreamPath(ctx context.Context) string {
	return j04BasePath(ctx) + "/upstream.json"
}

// j04VersionsConfig is the part of the instance that resolves versions.json.
func j04VersionsConfig(ctx context.Context) versions.Config {
	return versions.Config{
		CurrentVersion:         j04CoolifyVersion(),
		VersionsURL:            j04VersionsURL(),
		StableUpgradeScriptURL: j04UpgradeScriptURL(),
	}
}

// j04HelperVersion is getHelperVersion(): the development override, then the
// fetched version when it is newer than the configured one.
func j04HelperVersion(ctx context.Context, settings *models.InstanceSettings) string {
	configured := j04ConfiguredHelperVersion(ctx)

	if laravelconfig.From(ctx).App.Env == "local" && settings != nil && settings.DevHelperVersion != nil && *settings.DevHelperVersion != "" {
		return *settings.DevHelperVersion
	}
	if settings != nil && settings.HelperVersion != "" && versions.Higher(settings.HelperVersion, configured) {
		return settings.HelperVersion
	}

	return configured
}

// j04LatestVersion fetches versions.json for the E-17b update action.
func j04LatestVersion(ctx context.Context, tries int) (*versions.Latest, error) {
	settings, err := models.InstanceSettingsFor(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the instance settings: %w", err)
	}

	client := &versions.CDNClient{Tries: tries}

	return client.FetchLatest(ctx, j04VersionsConfig(ctx), j04SettingsOf(settings))
}

// j04CachedLatest reads the local versions.json snapshot, which the action
// falls back to when the CDN is unreachable.
func j04CachedLatest(ctx context.Context) (string, string) {
	settings, err := models.InstanceSettingsFor(ctx)
	if err != nil {
		return "", ""
	}

	upstream, err := versions.ReadUpstream(j04UpstreamPath(ctx))
	if err != nil {
		return "", ""
	}

	snapshot, err := j04VersionsConfig(ctx).Load(j04VersionsPath(ctx), j04SettingsOf(settings), upstream)
	if err != nil {
		return "", ""
	}

	return snapshot.Coolify.Version, snapshot.UpgradeScriptURL
}

func j04SettingsOf(settings *models.InstanceSettings) versions.Settings {
	previous := ""
	if settings.PreviousUpdateChannel != nil {
		previous = *settings.PreviousUpdateChannel
	}

	return versions.Settings{
		UpdateChannel:         settings.UpdateChannel,
		PreviousUpdateChannel: previous,
		HelperVersion:         settings.HelperVersion,
	}
}

// j04SettingsStore is the versions.SettingsStore of the instance row.
type j04SettingsStore struct{}

func (j04SettingsStore) Settings(ctx context.Context) (versions.Settings, error) {
	settings, err := models.InstanceSettingsFor(ctx)
	if err != nil {
		return versions.Settings{}, err
	}

	return j04SettingsOf(settings), nil
}

func (j04SettingsStore) SetHelperVersion(ctx context.Context, version string) error {
	settings, err := models.InstanceSettingsFor(ctx)
	if err != nil {
		return err
	}

	return settings.Update(ctx, db.Values{"helper_version": version})
}
