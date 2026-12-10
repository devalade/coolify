package imagescan

import (
	"context"

	"app/models"
)

// U24AcquireServerLock takes the scan lock of a server without waiting, as
// ScanImage::acquireServerLock($lock, $server, 0) does. The release function is
// nil when a scan or a scanner update holds the lock.
func U24AcquireServerLock(ctx context.Context, server *models.Server) (func(context.Context), bool, error) {
	return e21bAcquireServerLock(ctx, Deps{}, server, 0)
}

// U24VersionCompare orders two package versions like PHP version_compare.
func U24VersionCompare(a, b string) int {
	return e21dVersionCompare(a, b)
}
