package commands

// J-07: the init and instance commands. app:init runs once at every boot, so
// it clears the state a restart interrupted; the other commands change the
// update channel, refresh the service image tags, migrate, inspect the
// deployment queue, check the Traefik versions, and clear the search cache.

import (
	"context"
	"os"
	"time"

	laravelconfig "go.laravel.com/config"
	"go.laravel.com/console"

	"app/internal/versions"
)

func init() {
	All = append(All,
		&Init{},
		&UpdateChannel{},
		&UpdateServiceVersions{},
		&Migration{},
		&CheckApplicationDeploymentQueue{},
		&CheckTraefikVersion{},
		&ClearGlobalSearchCache{},
	)
}

// j07Env reads an environment value with the PHP env() fallback: an empty
// value counts as set, so a caller passes the same default only when the name
// is missing.
func j07Env(name, fallback string) string {
	if value, ok := os.LookupEnv(name); ok {
		return value
	}

	return fallback
}

// j07CoolifyVersion is constants.coolify.version.
func j07CoolifyVersion() string {
	return j07Env("COOLIFY_VERSION", "")
}

// j07VersionAtLeast reports version_compare(min, current, '<=').
func j07VersionAtLeast(minimum string) bool {
	current := j07CoolifyVersion()
	if current == "" {
		return false
	}

	return versions.AtLeast(current, minimum)
}

// j07BasePath is base_path().
func j07BasePath(ctx context.Context) string {
	return laravelconfig.From(ctx).App.BasePath
}

// j07StoragePath is storage_path() joined with parts.
func j07StoragePath(ctx context.Context, parts ...string) string {
	return laravelconfig.From(ctx).App.StoragePath(parts...)
}

// j07Now is now() as a UTC instant with microsecond precision.
func j07Now() time.Time {
	return time.Now().UTC().Truncate(time.Microsecond)
}

// j07Map runs one step of app:init and reports a failure without stopping the
// boot, as the PHP command's try/catch blocks do.
func j07Map(con *console.Console, label string, step func() error) {
	if err := step(); err != nil {
		con.Linef("Could not %s: %v", label, err)
	}
}
