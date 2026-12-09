package imagescan

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/model"

	"app/models"
)

const (
	e21cTimeoutPrepare   = 1900 * time.Second
	e21cTimeoutDBUpdate  = 960 * time.Second
	e21cTimeoutDetails   = 120 * time.Second
	e21cScannerCacheLife = 7 * 24 * time.Hour
	e21cFailureCacheLife = 7 * 24 * time.Hour
)

// E21cPrepareImageScanner is PrepareImageScannerJob::handle. It returns the
// delay before the next attempt when the scan lock is busy. It runs every step
// under the scan lock of the server.
func E21cPrepareImageScanner(ctx context.Context, deps Deps, server *models.Server, attempt, tries int) (*time.Duration, error) {
	if server == nil || server.IsTransferredAway() {
		return nil, nil
	}
	settings, err := e21cServerSettings(ctx, server)
	if err != nil {
		return nil, err
	}
	server.Settings = settings
	if settings == nil || !settings.IsImageScanEnabled {
		return nil, nil
	}

	runID := RunIDLower(deps)
	commands, err := NewScannerCommands(server, runID)
	if err != nil {
		return nil, err
	}

	if err := e21cSetScannerState(ctx, deps, server, ScannerStatePulling, ""); err != nil {
		return nil, err
	}
	release, acquired, err := e21bAcquireServerLock(ctx, deps, server, 0)
	if err != nil {
		return nil, fmt.Errorf("acquire the scan lock of server %d: %w", server.ID, err)
	}
	if !acquired {
		if attempt >= tries {
			_ = e21cSetScannerState(ctx, deps, server, ScannerStateFailed, "")

			return nil, nil
		}
		delay := E21cLockRetryDelay(attempt)

		return &delay, nil
	}
	defer release(ctx)

	return nil, e21cPrepareLocked(ctx, deps, server, commands)
}

func e21cPrepareLocked(ctx context.Context, deps Deps, server *models.Server, commands *ScannerCommands) error {
	enabled, err := e21cScanEnabledNow(ctx, server)
	if err != nil || !enabled {
		return err
	}
	pulled, err := E21cRunScannerBatch(ctx, deps, server, commands.Prepare(), "", e21cTimeoutPrepare)
	if err != nil {
		_ = e21cSetScannerState(ctx, deps, server, ScannerStateFailed, "connection")

		return nil
	}
	if len(pulled.ExitCodes) == 0 {
		_ = e21cSetScannerState(ctx, deps, server, ScannerStateFailed, "connection")

		return nil
	}
	for _, step := range []string{"pull-syft", "pull-grype", "pull-regctl", "pull-init"} {
		if code, ok := pulled.ExitCodes[step]; !ok || code != 0 {
			_ = e21cSetScannerState(ctx, deps, server, ScannerStateFailed, "pulling")

			return nil
		}
	}
	if code, ok := pulled.ExitCodes["db-volume"]; !ok || code != 0 {
		_ = e21cSetScannerState(ctx, deps, server, ScannerStateFailed, "setup")

		return nil
	}

	enabled, err = e21cScanEnabledNow(ctx, server)
	if err != nil || !enabled {
		return err
	}
	if err := e21cSetScannerState(ctx, deps, server, ScannerStateUpdatingDatabase, ""); err != nil {
		return err
	}
	updated, err := E21cRunScannerBatch(ctx, deps, server, commands.DBUpdate(), "", e21cTimeoutDBUpdate)
	if err != nil {
		_ = e21cSetScannerState(ctx, deps, server, ScannerStateFailed, "")

		return nil
	}
	if code, ok := updated.ExitCodes["db-update"]; !ok || code != 0 {
		_ = e21cSetScannerState(ctx, deps, server, ScannerStateFailed, "")

		return nil
	}

	enabled, err = e21cScanEnabledNow(ctx, server)
	if err != nil || !enabled {
		return err
	}
	E21cStoreScannerDetails(ctx, deps, server, commands, nil)
	_ = e21cSetScannerState(ctx, deps, server, ScannerStateReady, "")

	return nil
}

// E21cRunScannerBatch runs one scanner command batch with throwError false.
func E21cRunScannerBatch(ctx context.Context, deps Deps, server *models.Server, commands []string, _ string, timeout time.Duration) (ScannerOutput, error) {
	output, err := deps.remote().Run(ctx, server, commands, timeout)
	if err != nil {
		return ScannerOutput{}, err
	}

	return ParseScannerOutput(&output), nil
}

// E21cStoreScannerDetails is PrepareImageScannerJob::storeDetails. It caches
// the database build date and the scanner disk use, and marks the scanner ready
// when a valid database and all images are on the server.
func E21cStoreScannerDetails(ctx context.Context, deps Deps, server *models.Server, commands *ScannerCommands, emit func(ctx context.Context, server *models.Server)) {
	_ = cache.Forget(ctx, ScannerBuiltAtKey(server))
	_ = cache.Forget(ctx, ScannerDiskUsedKey(server))

	status, err := E21cRunScannerBatch(ctx, deps, server, commands.DBStatus(), "", GrypeStepTimeout(server))
	if err == nil {
		if code, ok := status.ExitCodes["db-status"]; ok && code == 0 {
			var report struct {
				Valid bool   `json:"valid"`
				Built string `json:"built"`
			}
			if json.Unmarshal([]byte(status.Payload), &report) == nil && report.Valid && report.Built != "" {
				if moment, err := time.Parse(time.RFC3339, report.Built); err == nil {
					_ = cache.Put(ctx, ScannerBuiltAtKey(server), moment.UTC().Format("2006-01-02T15:04:05Z"), e21cScannerCacheLife)
					state, _, _ := cache.Get[string](ctx, ScannerStateKey(server))
					if state != ScannerStatePulling && state != ScannerStateUpdatingDatabase {
						images, err := E21cRunScannerBatch(ctx, deps, server, commands.ScannerImages(), "", e21cTimeoutDetails)
						if err == nil {
							if code, ok := images.ExitCodes["scanner-images"]; ok && code == 0 {
								_ = cache.Forget(ctx, ScannerFailedStepKey(server))
								_ = cache.Put(ctx, ScannerStateKey(server), ScannerStateReady, e21cScannerCacheLife)
								if emit != nil {
									emit(ctx, server)
								}
							}
						}
					}
				}
			}
		}
	}

	usage, err := E21cRunScannerBatch(ctx, deps, server, commands.DiskUsage(), "", e21cTimeoutDetails)
	if err == nil {
		db, dbOK := usage.Sizes["disk-db"]
		sboms, sbomsOK := usage.Sizes["disk-sboms"]
		if dbOK || sbomsOK {
			_ = cache.Put(ctx, ScannerDiskUsedKey(server), db+sboms, e21cScannerCacheLife)
		}
	}
}

// E21cSetScannerState is PrepareImageScannerJob::setState.
func E21cSetScannerState(ctx context.Context, deps Deps, server *models.Server, state, failedStep string) error {
	return e21cSetScannerState(ctx, deps, server, state, failedStep)
}

func e21cSetScannerState(ctx context.Context, deps Deps, server *models.Server, state, failedStep string) error {
	return e21cSetScannerStateWithEvent(ctx, deps, server, state, failedStep, nil)
}

func e21cSetScannerStateWithEvent(ctx context.Context, deps Deps, server *models.Server, state, failedStep string, emit func(ctx context.Context, server *models.Server)) error {
	running := state == ScannerStatePulling || state == ScannerStateUpdatingDatabase
	previous, _, _ := cache.Get[string](ctx, ScannerStateKey(server))
	if failedStep == "" && (previous == ScannerStatePulling || previous == ScannerStateUpdatingDatabase) {
		failedStep = previous
	}
	if state == ScannerStateFailed && failedStep != "" {
		_ = cache.Put(ctx, ScannerFailedStepKey(server), failedStep, e21cFailureCacheLife)
	} else if running {
		_ = cache.Forget(ctx, ScannerFailedStepKey(server))
	}
	ttl := e21cScannerCacheLife
	if running {
		ttl = time.Hour
	}
	if err := cache.Put(ctx, ScannerStateKey(server), state, ttl); err != nil {
		return fmt.Errorf("store the scanner state of server %d: %w", server.ID, err)
	}
	if emit != nil {
		emit(ctx, server)
	}

	return nil
}

// E21cSetScannerStateWithEmitter is E21cSetScannerState that tells pages.
func E21cSetScannerStateWithEmitter(ctx context.Context, deps Deps, server *models.Server, state, failedStep string, emit func(ctx context.Context, server *models.Server)) error {
	return e21cSetScannerStateWithEvent(ctx, deps, server, state, failedStep, emit)
}

// E21cLockRetryDelay is ScanResourceImagesJob::lockRetryDelay.
func E21cLockRetryDelay(attempt int) time.Duration {
	delays := []time.Duration{60 * time.Second, 120 * time.Second, 300 * time.Second}
	index := attempt
	if index < 1 {
		index = 1
	}
	if index > len(delays) {
		index = len(delays)
	}

	return delays[index-1]
}

func e21cScanEnabledNow(ctx context.Context, server *models.Server) (bool, error) {
	value, err := model.Query[models.ServerSetting]().WhereEq("server_id", server.ID).Value[bool](ctx, "is_image_scan_enabled")
	if err != nil {
		if e21bIsNotFound(err) {
			return false, nil
		}

		return false, fmt.Errorf("read the scan setting of server %d: %w", server.ID, err)
	}
	if !value {
		_ = ForgetScannerState(ctx, server)
	}

	return value, nil
}

// E21cScannerState reads the cached state of the scanner preparation.
func E21cScannerState(ctx context.Context, server *models.Server) (string, string) {
	state, _, _ := cache.Get[string](ctx, ScannerStateKey(server))
	failed, _, _ := cache.Get[string](ctx, ScannerFailedStepKey(server))

	return state, strings.TrimSpace(failed)
}

// E21cScannerDiskUsedBytes is PrepareImageScannerJob::diskUsedBytes.
func E21cScannerDiskUsedBytes(ctx context.Context, server *models.Server) *int64 {
	value, ok, err := cache.Get[int64](ctx, ScannerDiskUsedKey(server))
	if err != nil || !ok {
		return nil
	}

	return &value
}
