package jobs

// J-04: CheckForUpdatesJob and UpdateCoolifyJob. The jobs only read and write
// the local versions copy and instance_settings; the upgrade itself is
// internal/serveractions.UpdateCoolify (E-17b).

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	laravelconfig "go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/internal/serveractions"
	"app/internal/versions"
	"app/models"
)

// CheckForUpdates asks the CDN for versions.json, stores the copy, and records
// whether a newer Coolify version is available. It is the Go port of
// CheckForUpdatesJob.
type CheckForUpdates struct {
	// CDNTries is the number of CDN attempts. A manual check runs in the web
	// request, so it passes 1 and does not wait for retries.
	CDNTries int `json:"cdn_tries"`
	// IsDev and IsCloud are isDev() and isCloud(). A development or cloud
	// instance does not check the CDN.
	IsDev   bool `json:"is_dev"`
	IsCloud bool `json:"is_cloud"`
	// CurrentVersion is constants.coolify.version.
	CurrentVersion string `json:"current_version"`
	// Refresh downloads the versions file. Nil uses the CDN client.
	Refresh func(ctx context.Context, tries int) (*versions.Snapshot, error) `json:"-"`
	// CheckAutoUpdateResult reports the result of an earlier automatic update.
	// AutoUpdateNotifier has no Go port yet, so a nil hook only logs.
	CheckAutoUpdateResult func(ctx context.Context) error `json:"-"`
	// DispatchTraefikCheck queues CheckTraefikVersionJob. That job belongs to
	// E-14 and has no Go job yet, so a nil hook only logs.
	DispatchTraefikCheck func(ctx context.Context) error `json:"-"`
}

func (CheckForUpdates) JobOptions() queue.Options {
	return queue.Options{Queue: "go-default", Tries: 1, Timeout: 60 * time.Second}
}

// Handle reports whether the check finished, so new_version_available is up to
// date. The PHP job also swallows every error and returns false.
func (j CheckForUpdates) Handle(ctx context.Context) error {
	if j.IsDev || j.IsCloud || laravelconfig.From(ctx).App.Env == "local" || !j04SelfHosted() {
		return nil
	}

	if j.CheckAutoUpdateResult != nil {
		if err := j.CheckAutoUpdateResult(ctx); err != nil {
			slog.WarnContext(ctx, "could not report the automatic update result", "error", err)
		}
	} else {
		slog.DebugContext(ctx, "automatic update result reporting has no Go port yet")
	}

	tries := j.CDNTries
	if tries <= 0 {
		tries = 3
	}
	refresh := j.Refresh
	if refresh == nil {
		refresh = j04RefreshVersions()
	}
	snapshot, err := refresh(ctx, tries)
	if err != nil {
		slog.WarnContext(ctx, "could not check for Coolify updates", "error", err)

		return nil
	}
	if snapshot == nil {
		return nil
	}

	if j.DispatchTraefikCheck != nil {
		if err := j.DispatchTraefikCheck(ctx); err != nil {
			slog.WarnContext(ctx, "could not queue the Traefik version check", "error", err)
		}
	}

	settings, err := models.InstanceSettingsFor(ctx)
	if err != nil {
		return fmt.Errorf("load the instance settings: %w", err)
	}

	available := j04NewVersionAvailable(settings.UpdateChannel, snapshot.Coolify.Version, j04CurrentVersion(j.CurrentVersion))
	if settings.NewVersionAvailable == available {
		return nil
	}
	if err := settings.Update(ctx, db.Values{"new_version_available": available}); err != nil {
		return fmt.Errorf("store new_version_available: %w", err)
	}

	return nil
}

// j04NewVersionAvailable is the decision of CheckForUpdatesJob. A custom
// channel never reports a new version, because the image tag is chosen by the
// user.
func j04NewVersionAvailable(channel, latestVersion, currentVersion string) bool {
	return channel != "custom" && versions.Higher(latestVersion, currentVersion)
}

func j04CurrentVersion(override string) string {
	if override != "" {
		return override
	}

	return j04CoolifyVersion()
}

// j04RefreshVersions returns the refresh the scheduled job runs: the CDN copy
// becomes the local file, and the stored helper version follows it.
func j04RefreshVersions() func(ctx context.Context, tries int) (*versions.Snapshot, error) {
	return func(ctx context.Context, tries int) (*versions.Snapshot, error) {
		refresher := versions.Refresher{
			CDN:          &versions.CDNClient{Tries: tries},
			Config:       j04VersionsConfig(ctx),
			VersionsPath: j04VersionsPath(ctx),
			UpstreamPath: j04UpstreamPath(ctx),
			Settings:     j04SettingsStore{},
		}

		return refresher.Refresh(ctx)
	}
}

// j04UpdateCoolify runs one automatic update. It is the Go port of
// UpdateCoolifyJob: it checks for a new version first, then hands the upgrade to
// the E-17b action.
type UpdateCoolify struct {
	// IsDev is isDev().
	IsDev bool `json:"is_dev"`
	// Check runs CheckForUpdatesJob synchronously.
	Check func(ctx context.Context) error `json:"-"`
	// Exec is the remote transport of the localhost server. Nil gets SSH.
	Exec serveractions.Executor `json:"-"`
	// AutoUpdateStarted tells the root team that the update started.
	// AutoUpdateNotifier has no Go port yet, so a nil hook only logs.
	AutoUpdateStarted func(ctx context.Context, currentVersion, targetVersion string) error `json:"-"`
}

func (UpdateCoolify) JobOptions() queue.Options {
	return queue.Options{Queue: "go-high", Tries: 1, Timeout: 10 * time.Minute}
}

func (j UpdateCoolify) Handle(ctx context.Context) error {
	check := j.Check
	if check == nil {
		check = CheckForUpdates{IsDev: j.IsDev, CurrentVersion: j04CurrentVersion("")}.Handle
	}
	if err := check(ctx); err != nil {
		slog.WarnContext(ctx, "could not check for updates before the automatic update", "error", err)
	}

	settings, err := models.InstanceSettingsFor(ctx)
	if err != nil {
		j04UpdateFailed(ctx, fmt.Errorf("load the instance settings: %w", err))

		return nil
	}
	if !settings.NewVersionAvailable {
		slog.InfoContext(ctx, "no new version available; skipping the automatic update")

		return nil
	}

	server, err := model.Find[models.Server](ctx, models.LocalhostServerID)
	if err != nil {
		j04UpdateFailed(ctx, fmt.Errorf("load the localhost server: %w", err))

		return nil
	}

	exec := j.Exec
	if exec == nil {
		exec, err = e17ExecutorFor(&server)
		if err != nil {
			j04UpdateFailed(ctx, fmt.Errorf("connect to the localhost server: %w", err))

			return nil
		}
	}

	slog.InfoContext(ctx, "starting the Coolify update process")
	err = serveractions.UpdateCoolify(ctx, serveractions.E17bUpdateCoolifyOptions{
		Manual:                  false,
		IsDev:                   j.IsDev,
		Server:                  &server,
		Settings:                settings,
		Exec:                    exec,
		CurrentVersion:          j04CurrentVersion(""),
		DefaultUpgradeScriptURL: j04UpgradeScriptURL(),
		RegistryURL:             e17RegistryURL(ctx),
		HelperVersion:           j04HelperVersion(ctx, settings),
		Latest:                  j04LatestVersion,
		CachedLatest:            j04CachedLatest,
		AutoUpdateSaveAttempt: func(ctx context.Context, targetVersion string) error {
			return settings.Update(ctx, db.Values{
				"auto_update_target_version": targetVersion,
				"auto_update_started_at":     time.Now(),
			})
		},
		AutoUpdateStarted: func(ctx context.Context, currentVersion, targetVersion string) error {
			if j.AutoUpdateStarted == nil {
				slog.DebugContext(ctx, "the automatic update started patch note has no Go port yet")

				return nil
			}

			return j.AutoUpdateStarted(ctx, currentVersion, targetVersion)
		},
		SaveSettings: func(ctx context.Context, available bool) error {
			return settings.Update(ctx, db.Values{"new_version_available": available})
		},
	})
	if err != nil {
		var userFacing *serveractions.E17bUpdateCoolifyError
		if errors.As(err, &userFacing) && strings.Contains(userFacing.Message, "Another Coolify upgrade is already running") {
			// A running upgrade keeps its saved attempt, so its result is still
			// reported. The PHP job only warns in this case.
			slog.WarnContext(ctx, "automatic update skipped", "error", userFacing.Message)

			return nil
		}
		j04UpdateFailed(ctx, err)

		return nil
	}

	slog.InfoContext(ctx, "the Coolify upgrade script started", "status_file", versions.UpgradeStatusFile)

	return nil
}

// j04UpdateFailed logs the error, writes it to the upgrade status file and
// clears the saved attempt, as the PHP job does.
func j04UpdateFailed(ctx context.Context, cause error) {
	slog.ErrorContext(ctx, "the automatic update failed", "error", cause)

	if server, err := model.Find[models.Server](ctx, models.LocalhostServerID); err == nil {
		exec, execErr := e17ExecutorFor(&server)
		if execErr != nil {
			slog.WarnContext(ctx, "could not reach the localhost server to report the failure", "error", execErr)
		} else if err := j04WriteUpgradeError(ctx, exec, cause.Error()); err != nil {
			slog.WarnContext(ctx, "could not write the upgrade status", "error", err)
		}
	}

	if settings, err := models.InstanceSettingsFor(ctx); err == nil {
		if err := settings.Update(ctx, db.Values{"auto_update_target_version": nil, "auto_update_started_at": nil}); err != nil {
			slog.WarnContext(ctx, "could not clear the automatic update attempt", "error", err)
		}
	}
	slog.DebugContext(ctx, "the automatic update failure notification has no Go port yet")
}

// j04WriteUpgradeError writes an error line to the status file unless an
// upgrade is running, as CoolifyUpgradeStatus::writeError does.
func j04WriteUpgradeError(ctx context.Context, exec serveractions.Executor, message string) error {
	current, _ := exec.Execute(ctx, []string{"cat " + versions.UpgradeStatusFile + " 2>/dev/null || true"}, serveractions.ExecOptions{})
	if versions.IsUpgradeRunning(current, time.Now()) {
		return nil
	}

	line := versions.UpgradeErrorLine(message, time.Now())
	_, err := exec.Execute(ctx, []string{versions.CompareAndWriteCommand(current, line)}, serveractions.ExecOptions{NoSudo: true})

	return err
}
