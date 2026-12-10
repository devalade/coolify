package imagescan

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

// States of the scanner preparation job (PrepareImageScannerJob, E-21c).
const (
	ScannerStatePulling          = "pulling"
	ScannerStateUpdatingDatabase = "updating_database"
	ScannerStateReady            = "ready"
	ScannerStateFailed           = "failed"
)

// ImageScanningRefused is the error of a scan setting change on a server that
// another Coolify instance manages.
type ImageScanningRefused struct {
	Message string
}

func (e *ImageScanningRefused) Error() string { return e.Message }

// SetServerImageScanning turns image scanning of a server on or off. Turning it
// on gets the scanner on the server.
func SetServerImageScanning(ctx context.Context, deps Deps, server *models.Server, enabled bool) error {
	if !enabled {
		if err := e21bSaveScanSetting(ctx, server, false); err != nil {
			return err
		}
		if err := ForgetScannerState(ctx, server); err != nil {
			return err
		}

		return nil
	}

	if err := EnsureScanningManagedHere(server); err != nil {
		return err
	}
	if err := e21bSaveScanSetting(ctx, server, true); err != nil {
		return err
	}

	return PrepareScanner(ctx, deps, server)
}

// PrepareScanner gets the scanner on the server again, for a server that scans
// images.
func PrepareScanner(ctx context.Context, deps Deps, server *models.Server) error {
	if err := cache.Put(ctx, ScannerStateKey(server), ScannerStatePulling, time.Hour); err != nil {
		return fmt.Errorf("mark the scanner of server %d as pulling: %w", server.ID, err)
	}
	if deps.DispatchPrepareScanner == nil {
		return nil
	}
	if err := deps.DispatchPrepareScanner(ctx, server); err != nil {
		return fmt.Errorf("queue the scanner preparation of server %d: %w", server.ID, err)
	}

	return nil
}

// EnsureScanningManagedHere refuses a server that another Coolify instance
// manages.
func EnsureScanningManagedHere(server *models.Server) error {
	if server.IsTransferredAway() {
		return &ImageScanningRefused{Message: "This server is managed by another Coolify instance."}
	}

	return nil
}

// ScannerStateKey is PrepareImageScannerJob::stateCacheKey.
func ScannerStateKey(server *models.Server) string {
	return "image-scan-prepare:" + fmt.Sprintf("%d", server.ID)
}

// ScannerFailedStepKey is the failed step that the preparation job stores.
func ScannerFailedStepKey(server *models.Server) string {
	return ScannerStateKey(server) + ":failed-step"
}

// ScannerBuiltAtKey is the time the scanner data was last prepared.
func ScannerBuiltAtKey(server *models.Server) string {
	return ScannerStateKey(server) + ":built-at"
}

// ScannerDiskUsedKey is the disk that the scanner uses on the server.
func ScannerDiskUsedKey(server *models.Server) string {
	return ScannerStateKey(server) + ":disk-used"
}

// ForgetScannerState clears what the preparation job stores.
func ForgetScannerState(ctx context.Context, server *models.Server) error {
	var joined error
	for _, key := range []string{
		ScannerStateKey(server),
		ScannerFailedStepKey(server),
		ScannerBuiltAtKey(server),
		ScannerDiskUsedKey(server),
	} {
		if err := cache.Forget(ctx, key); err != nil {
			joined = errors.Join(joined, err)
		}
	}

	return joined
}

func e21bSaveScanSetting(ctx context.Context, server *models.Server, enabled bool) error {
	settings := server.Settings
	if settings == nil {
		loaded, err := model.Query[models.ServerSetting]().WhereEq("server_id", server.ID).First(ctx)
		if err != nil {
			return fmt.Errorf("load the settings of server %d: %w", server.ID, err)
		}
		settings = &loaded
		server.Settings = settings
	}
	if err := models.F14Update(ctx, settings, db.Values{"is_image_scan_enabled": enabled}); err != nil {
		return fmt.Errorf("save the scan setting of server %d: %w", server.ID, err)
	}

	return nil
}
