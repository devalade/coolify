package serveractions

// This file ports UpdateCoolify: it compares the running version with the CDN,
// refuses a downgrade or a second upgrade, backs the database up, and runs the
// upgrade script on the localhost server.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"app/internal/versions"
	"app/models"
)

// E17bUpdateCoolifyOptions carry the instance state of one update.
type E17bUpdateCoolifyOptions struct {
	// Manual is true when a user pressed Upgrade.
	Manual bool
	// IsDev is isDev(); a development instance only backs the database up.
	IsDev bool
	// Server is the localhost server (id 0).
	Server *models.Server
	// Settings is the instance settings row.
	Settings *models.InstanceSettings
	Exec     Executor
	// CurrentVersion is constants.coolify.version.
	CurrentVersion string
	// DefaultUpgradeScriptURL is constants.coolify.upgrade_script_url.
	DefaultUpgradeScriptURL string
	// RegistryURL is coolifyRegistryUrl(); empty falls back to docker.io.
	RegistryURL string
	// HelperVersion is getHelperVersion().
	HelperVersion string
	// Latest fetches versions.json. Nil answers like an unreachable CDN.
	Latest func(ctx context.Context, tries int) (*versions.Latest, error)
	// CachedLatest is the local versions.json snapshot.
	CachedLatest func(ctx context.Context) (version, upgradeScriptURL string)
	// BackupDatabase runs the backup before update. Nil skips it.
	BackupDatabase func(ctx context.Context) error
	// AutoUpdateSaveAttempt records the target version before the script runs.
	AutoUpdateSaveAttempt func(ctx context.Context, targetVersion string) error
	// AutoUpdateStarted tells the team that the automatic update started.
	AutoUpdateStarted func(ctx context.Context, currentVersion, targetVersion string) error
	// SaveSettings stores new_version_available = false.
	SaveSettings func(ctx context.Context, newVersionAvailable bool) error
	// Sleep waits in the development branch. Nil uses time.Sleep.
	Sleep func(ctx context.Context, duration time.Duration) error
}

// E17bUpdateCoolifyError is a failure that the user sees. It is separate from an
// error of a dependency, whose message is wrapped.
type E17bUpdateCoolifyError struct{ Message string }

func (e *E17bUpdateCoolifyError) Error() string { return e.Message }

// UpdateCoolify runs one update, manual or automatic.
func UpdateCoolify(ctx context.Context, options E17bUpdateCoolifyOptions) error {
	if options.IsDev {
		if err := e17bBackupDatabase(ctx, options); err != nil {
			return err
		}
		e17bSleep(ctx, options.Sleep, 10*time.Second)

		return nil
	}
	if options.Settings == nil {
		return errors.New("the instance settings row is missing")
	}
	if options.Server == nil {
		return nil
	}

	settings := options.Settings
	if settings.UpdateChannel == "custom" {
		if options.Manual && settings.UpdateCustomTag != nil && *settings.UpdateCustomTag != "" {
			return e17bUpdateAndStore(ctx, options, *settings.UpdateCustomTag, "ghcr.io", options.DefaultUpgradeScriptURL)
		}

		return nil
	}

	latestVersion, upgradeScriptURL, err := e17bLatestVersion(ctx, options)
	if err != nil {
		return err
	}

	if !options.Manual {
		if !settings.IsAutoUpdateEnabled {
			return nil
		}
		if latestVersion == options.CurrentVersion {
			return nil
		}
		if versions.Compare(latestVersion, options.CurrentVersion) < 0 {
			return nil
		}
	}

	// Always check for downgrades, also for a manual update.
	if versions.Compare(latestVersion, options.CurrentVersion) < 0 {
		slog.ErrorContext(ctx, "downgrade prevented", "target_version", latestVersion, "current_version", options.CurrentVersion, "manual_update", options.Manual)

		return &E17bUpdateCoolifyError{Message: "Cannot downgrade from " + options.CurrentVersion + " to " + latestVersion + ". If you need to downgrade, please do so manually via Docker commands."}
	}

	if err := e17bBackupDatabase(ctx, options); err != nil {
		return err
	}
	// Check the lock before the attempt is saved, so a running upgrade keeps its
	// own saved attempt.
	if err := e17bEnsureNoUpgradeIsRunning(ctx, options); err != nil {
		return err
	}
	if !options.Manual && options.AutoUpdateSaveAttempt != nil {
		if err := options.AutoUpdateSaveAttempt(ctx, latestVersion); err != nil {
			return fmt.Errorf("save the automatic update attempt: %w", err)
		}
	}
	if err := e17bRunUpgradeScript(ctx, options, latestVersion, upgradeScriptURL, e17bRegistryURL(options)); err != nil {
		return err
	}
	if !options.Manual && options.AutoUpdateStarted != nil {
		if err := options.AutoUpdateStarted(ctx, options.CurrentVersion, latestVersion); err != nil {
			slog.WarnContext(ctx, "could not notify the team that the update started", "error", err)
		}
	}
	if options.SaveSettings != nil {
		if err := options.SaveSettings(ctx, false); err != nil {
			return fmt.Errorf("store new_version_available: %w", err)
		}
	}

	return nil
}

// e17bUpdateAndStore runs the custom-image update. The custom channel keeps
// new_version_available, as the PHP action does.
func e17bUpdateAndStore(ctx context.Context, options E17bUpdateCoolifyOptions, version, registry, upgradeScriptURL string) error {
	if err := e17bBackupDatabase(ctx, options); err != nil {
		return err
	}
	if err := e17bEnsureNoUpgradeIsRunning(ctx, options); err != nil {
		return err
	}

	return e17bRunUpgradeScript(ctx, options, version, upgradeScriptURL, registry)
}

func e17bLatestVersion(ctx context.Context, options E17bUpdateCoolifyOptions) (string, string, error) {
	tries := 3
	if options.Manual {
		// A manual update runs in the web request, so it does not wait for a retry.
		tries = 1
	}

	var latest *versions.Latest
	var fetchErr error
	if options.Latest != nil {
		latest, fetchErr = options.Latest(ctx, tries)
	}
	if fetchErr == nil && latest != nil {
		return latest.Versions.Coolify.Version, latest.UpgradeScriptURL, nil
	}

	cachedVersion, cachedScript := "", ""
	if options.CachedLatest != nil {
		cachedVersion, cachedScript = options.CachedLatest(ctx)
	}
	if cachedVersion != "" && versions.Compare(cachedVersion, options.CurrentVersion) < 0 {
		slog.ErrorContext(ctx, "failed to fetch a fresh version from the CDN and the cache is older than the running version",
			"cached_version", cachedVersion, "current_version", options.CurrentVersion)
		message := "Cannot determine latest version: CDN unavailable and cache version (" + cachedVersion + ") is older than running version (" + options.CurrentVersion + ")"
		if fetchErr != nil {
			slog.WarnContext(ctx, "failed to fetch a fresh version from the CDN", "error", fetchErr)
		}

		return "", "", &E17bUpdateCoolifyError{Message: message}
	}
	slog.WarnContext(ctx, "failed to fetch a fresh version from the CDN, using the validated cache", "version", cachedVersion)

	if cachedScript == "" {
		cachedScript = options.DefaultUpgradeScriptURL
	}

	return cachedVersion, cachedScript, nil
}

func e17bBackupDatabase(ctx context.Context, options E17bUpdateCoolifyOptions) error {
	if options.BackupDatabase == nil {
		return nil
	}
	if err := options.BackupDatabase(ctx); err != nil {
		return &E17bUpdateCoolifyError{Message: "The database backup failed, so the update was not started. Error: " + err.Error() + " You can turn off \"Backup before update\" in Settings > Backup to update without a backup."}
	}

	return nil
}

func e17bEnsureNoUpgradeIsRunning(ctx context.Context, options E17bUpdateCoolifyOptions) error {
	if options.Server == nil {
		return nil
	}
	status, _ := options.Exec.Execute(ctx, []string{"cat " + versions.UpgradeStatusFile + " 2>/dev/null || true"}, ExecOptions{})
	if versions.IsUpgradeRunning(strings.TrimSpace(status), time.Now()) {
		return &E17bUpdateCoolifyError{Message: "Another Coolify upgrade is already running. Wait for it to finish. If it has stopped, you can upgrade again 15 minutes after its last status update."}
	}

	return nil
}

func e17bRunUpgradeScript(ctx context.Context, options E17bUpdateCoolifyOptions, latestVersion, upgradeScriptURL, registryURL string) error {
	if options.Server == nil || options.Exec == nil {
		return errors.New("the localhost server or its remote transport is missing")
	}
	if upgradeScriptURL == "" {
		upgradeScriptURL = options.DefaultUpgradeScriptURL
	}
	commands := []string{
		"curl -fsSL " + upgradeScriptURL + " -o /data/coolify/source/upgrade.sh",
		"bash /data/coolify/source/upgrade.sh " + quote(latestVersion) + " " + quote(options.HelperVersion) + " " + quote(registryURL),
	}
	if _, err := options.Exec.Execute(ctx, commands, ExecOptions{}); err != nil {
		return fmt.Errorf("run the upgrade script on server %d: %w", options.Server.ID, err)
	}

	return nil
}

func e17bRegistryURL(options E17bUpdateCoolifyOptions) string {
	if options.RegistryURL != "" {
		return options.RegistryURL
	}

	return "docker.io"
}

func e17bSleep(ctx context.Context, sleep func(context.Context, time.Duration) error, duration time.Duration) {
	if sleep == nil {
		sleep = func(ctx context.Context, duration time.Duration) error {
			timer := time.NewTimer(duration)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-timer.C:
				return nil
			}
		}
	}
	_ = sleep(ctx, duration)
}
