package imagescan

import (
	"context"

	"app/models"
)

// E21cIsFresh is RefreshCandidates::isFresh for a stored scan.
func E21cIsFresh(ctx context.Context, scan *models.ImageScan) bool {
	owner, err := e21bOwnerForRefresh(ctx, scan)
	if err != nil {
		return false
	}

	return e21cFresh(ctx, scan, owner)
}

// e21cFresh guards the candidate check of a scan that never ran.
func e21cFresh(ctx context.Context, scan *models.ImageScan, owner ScanOwner) bool {
	if scan == nil || scan.Candidates == nil {
		return false
	}

	return e21bIsFresh(ctx, scan, owner)
}

// E21cShouldRefresh is RefreshCandidates::shouldRefresh for a stored scan.
func E21cShouldRefresh(ctx context.Context, scan *models.ImageScan) bool {
	return ShouldRefresh(ctx, *scan)
}
