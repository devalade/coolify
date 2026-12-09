package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/event"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/events"
	"app/internal/imagescan"
	"app/models"
	"app/notifications"
)

// ImageRescan is the daily rescan of the images that run on a server.
type ImageRescan struct {
	ServerID int64
}

// JobOptions matches ImageRescanJob.
func (ImageRescan) JobOptions() queue.Options {
	return queue.Options{Queue: "go-default", Tries: imagescan.E21cScanMaxAttempts, MaxErrors: 1, Timeout: 10 * time.Hour, DebounceFor: 10 * time.Hour}
}

// Handle rescans the running images of the server.
func (j ImageRescan) Handle(ctx context.Context) error {
	serverValue, err := model.Find[models.Server](ctx, j.ServerID)
	if err != nil {
		return nil
	}
	server := &serverValue
	settings, err := model.Query[models.ServerSetting]().WhereEq("server_id", server.ID).First(ctx)
	if err != nil {
		return nil
	}
	server.Settings = &settings
	attempt := queue.AttemptOf(ctx)
	delay, err := imagescan.E21cRescanServerImages(ctx, e21cJobDeps(), server, attempt.Number(), imagescan.E21cScanMaxAttempts, string(attempt.ID()), imagescan.E21cRescanHooks{
		OnHostPackages: func(ctx context.Context, server *models.Server) error {
			return e21cDispatchHostScan(ctx, server, false)
		},
	})
	if err != nil {
		return err
	}
	if delay != nil {
		return queue.Release(*delay)
	}

	return nil
}

// PrepareImageScanner pulls the scanner images and updates the Grype database.
type PrepareImageScanner struct {
	ServerID int64
}

const (
	e21cPrepareTimeout = 1900*time.Second + 960*time.Second + 3600*time.Second + 60*time.Second + 240*time.Second
	e21cScannerUUID    = "prepare"
)

// JobOptions matches PrepareImageScannerJob.
func (PrepareImageScanner) JobOptions() queue.Options {
	return queue.Options{Queue: "go-default", Tries: imagescan.E21cScanMaxAttempts, MaxErrors: 1, Timeout: e21cPrepareTimeout, DebounceFor: e21cPrepareTimeout}
}

// Handle prepares the scanner on the server.
func (j PrepareImageScanner) Handle(ctx context.Context) error {
	serverValue, err := model.Find[models.Server](ctx, j.ServerID)
	if err != nil {
		return nil
	}
	server := &serverValue
	attempt := queue.AttemptOf(ctx)
	delay, err := imagescan.E21cPrepareImageScanner(ctx, e21cJobDeps(), server, attempt.Number(), imagescan.E21cScanMaxAttempts)
	if err != nil {
		_ = imagescan.E21cSetScannerStateWithEmitter(ctx, e21cJobDeps(), server, imagescan.ScannerStateFailed, "connection", e21cScannerEvent)
		slog.WarnContext(ctx, "the scanner preparation failed", "server_id", server.ID, "error", err)

		return nil
	}
	if delay != nil {
		return queue.Release(*delay)
	}

	return nil
}

// Failed records a failed scanner preparation.
func (j PrepareImageScanner) Failed(ctx context.Context, _ error) error {
	serverValue, err := model.Find[models.Server](ctx, j.ServerID)
	if err != nil {
		return nil
	}

	return imagescan.E21cSetScannerStateWithEmitter(ctx, e21cJobDeps(), &serverValue, imagescan.ScannerStateFailed, "", e21cScannerEvent)
}

// ScanHostPackages scans the OS packages of a server.
type ScanHostPackages struct {
	ServerID int64
}

// JobOptions matches ScanHostPackagesJob.
func (ScanHostPackages) JobOptions() queue.Options {
	return queue.Options{Queue: "go-default", Tries: 6, MaxErrors: 1, Timeout: imagescan.E21cMaxLockTTL(), DebounceFor: imagescan.E21cMaxLockTTL()}
}

// Handle scans the server packages.
func (j ScanHostPackages) Handle(ctx context.Context) error {
	serverValue, err := model.Find[models.Server](ctx, j.ServerID)
	if err != nil {
		return nil
	}
	server := &serverValue
	settings, err := model.Query[models.ServerSetting]().WhereEq("server_id", server.ID).First(ctx)
	if err == nil {
		server.Settings = &settings
	}
	key := E21cHostScanRunningKey(server.ID)
	request, _, _ := cache.Get[string](ctx, key)
	ok, err := imagescan.ScanHostPackages(ctx, e21cJobDeps(), server)
	if err != nil {
		return err
	}
	attempt := queue.AttemptOf(ctx)
	if !ok {
		if attempt.Number() < 6 {
			return queue.Release(300 * time.Second)
		}
		if err := imagescan.RecordHostScanFailure(ctx, server, models.ImageScanErrorLockBusy, map[string]any{"server": server.Name}); err != nil {
			return err
		}
	}
	current, _, _ := cache.Get[string](ctx, key)
	if current == request {
		_ = cache.Forget(ctx, key)
	}
	e21cDispatchEvent(ctx, events.ServerPatchCheckFinished{TeamID: &server.TeamID, ServerUUID: &server.UUID})

	return nil
}

// Failed clears the running mark of a failed host scan.
func (j ScanHostPackages) Failed(ctx context.Context, _ error) error {
	return cache.Forget(ctx, E21cHostScanRunningKey(j.ServerID))
}

// E21cHostScanRunningKey is ScanHostPackagesJob::runningCacheKey.
func E21cHostScanRunningKey(serverID int64) string {
	return "server-host-scan-running:" + strconv.FormatInt(serverID, 10)
}

// DispatchHostScanManual queues a scan and marks it as running.
func DispatchHostScanManual(ctx context.Context, server *models.Server) error {
	token := strconv.FormatInt(time.Now().UnixNano(), 10)
	_ = cache.Put(ctx, E21cHostScanRunningKey(server.ID), token, 2*imagescan.E21cMaxLockTTL())

	return e21cDispatchHostScan(ctx, server, true)
}

func e21cDispatchHostScan(ctx context.Context, server *models.Server, _ bool) error {
	_, err := queue.Dispatch(ctx, ScanHostPackages{ServerID: server.ID})

	return err
}

// ScanResourceImages scans the images of a resource after it started.
type ScanResourceImages struct {
	ResourceType          string
	ResourceID            int64
	DeploymentQueueID     *int64
	ImageRefs             []string
	RetryWhenImageMissing bool
	BaseImageRef          *string
	PullWhenMissing       bool
}

// JobOptions matches ScanResourceImagesJob.
func (j ScanResourceImages) JobOptions() queue.Options {
	timeout := time.Duration(len(j.ImageRefs)+imagescan.E21cMaxDerivedImages) * imagescan.E21cMaxLockTTL()
	if timeout < imagescan.E21cMaxLockTTL() {
		timeout = imagescan.E21cMaxLockTTL()
	}

	return queue.Options{Queue: "go-default", Tries: imagescan.E21cScanMaxAttempts, MaxErrors: 1, Timeout: timeout}
}

// Handle scans the images one at a time.
func (j ScanResourceImages) Handle(ctx context.Context) error {
	resource, err := e21cLoadScannedResource(ctx, j.ResourceType, j.ResourceID)
	if err != nil {
		return queue.Delete()
	}
	attempt := queue.AttemptOf(ctx)
	delay, err := imagescan.E21cScanResourceImages(ctx, e21cJobDeps(), resource, j.DeploymentQueueID, j.ImageRefs, j.RetryWhenImageMissing, j.BaseImageRef, j.PullWhenMissing, attempt.Number(), imagescan.E21cScanMaxAttempts, string(attempt.ID()))
	if err != nil {
		return err
	}
	if delay != nil {
		return queue.Release(*delay)
	}

	return nil
}

// Failed clears the queued marks that no scan replaced.
func (j ScanResourceImages) Failed(ctx context.Context, _ error) error {
	resource, err := e21cLoadScannedResource(ctx, j.ResourceType, j.ResourceID)
	if err != nil {
		return nil
	}
	imagescan.E21cClearQueuedMarks(ctx, resource, j.ImageRefs)

	return nil
}

// DispatchScanAfterStart queues the scan of a service or database that started.
func DispatchScanAfterStart(ctx context.Context, resourceType string, resourceID int64) error {
	delay := time.Duration(imagescan.E21cStartDelaySeconds) * time.Second
	_, err := queue.Delay(delay).Dispatch(ctx, ScanResourceImages{ResourceType: resourceType, ResourceID: resourceID, RetryWhenImageMissing: true})

	return err
}

func e21cLoadScannedResource(ctx context.Context, resourceType string, resourceID int64) (any, error) {
	switch resourceType {
	case `App\Models\Application`:
		row, err := model.Find[models.Application](ctx, resourceID)
		if err != nil {
			return nil, err
		}

		return &row, nil
	case `App\Models\Service`:
		row, err := model.Find[models.Service](ctx, resourceID)
		if err != nil {
			return nil, err
		}

		return &row, nil
	case `App\Models\ServiceApplication`:
		row, err := model.Find[models.ServiceApplication](ctx, resourceID)
		if err != nil {
			return nil, err
		}

		return &row, nil
	case `App\Models\ServiceDatabase`:
		row, err := model.Find[models.ServiceDatabase](ctx, resourceID)
		if err != nil {
			return nil, err
		}

		return &row, nil
	case `App\Models\StandalonePostgresql`:
		row, err := model.Find[models.StandalonePostgresql](ctx, resourceID)
		if err != nil {
			return nil, err
		}

		return &row, nil
	case `App\Models\StandaloneMysql`:
		row, err := model.Find[models.StandaloneMysql](ctx, resourceID)
		if err != nil {
			return nil, err
		}

		return &row, nil
	case `App\Models\StandaloneMariadb`:
		row, err := model.Find[models.StandaloneMariadb](ctx, resourceID)
		if err != nil {
			return nil, err
		}

		return &row, nil
	case `App\Models\StandaloneMongodb`:
		row, err := model.Find[models.StandaloneMongodb](ctx, resourceID)
		if err != nil {
			return nil, err
		}

		return &row, nil
	case `App\Models\StandaloneRedis`:
		row, err := model.Find[models.StandaloneRedis](ctx, resourceID)
		if err != nil {
			return nil, err
		}

		return &row, nil
	case `App\Models\StandaloneKeydb`:
		row, err := model.Find[models.StandaloneKeydb](ctx, resourceID)
		if err != nil {
			return nil, err
		}

		return &row, nil
	case `App\Models\StandaloneDragonfly`:
		row, err := model.Find[models.StandaloneDragonfly](ctx, resourceID)
		if err != nil {
			return nil, err
		}

		return &row, nil
	case `App\Models\StandaloneClickhouse`:
		row, err := model.Find[models.StandaloneClickhouse](ctx, resourceID)
		if err != nil {
			return nil, err
		}

		return &row, nil
	case `App\Models\StandaloneSqlite`:
		row, err := model.Find[models.StandaloneSqlite](ctx, resourceID)
		if err != nil {
			return nil, err
		}

		return &row, nil
	}

	return nil, fmt.Errorf("image scan: unknown resource type %q", resourceType)
}

// RefreshCandidates checks a scanned image for newer versions.
type RefreshCandidates struct {
	ScanID int64
}

const e21cCandidatesTimeout = (imagescan.MaxCandidateScans + 1) * 3900 * time.Second

// JobOptions matches RefreshCandidatesJob.
func (RefreshCandidates) JobOptions() queue.Options {
	return queue.Options{Queue: "go-default", Tries: imagescan.E21cScanMaxAttempts, MaxErrors: 1, Timeout: e21cCandidatesTimeout, DebounceFor: e21cCandidatesTimeout}
}

// Handle looks for newer versions of the scanned image.
func (j RefreshCandidates) Handle(ctx context.Context) error {
	scan, err := model.Find[models.ImageScan](ctx, j.ScanID)
	if err != nil {
		return nil
	}
	attempt := queue.AttemptOf(ctx)
	if imagescan.E21cIsFresh(ctx, &scan) {
		imagescan.ForgetCandidatesQueued(ctx, &scan)

		return nil
	}
	err = imagescan.RefreshCandidates(ctx, e21cJobDeps(), scan.ID, 0, attempt.Number() < imagescan.E21cScanMaxAttempts)
	var busy *imagescan.ScanLockBusy
	if errors.As(err, &busy) {
		return queue.Release(imagescan.E21cLockRetryDelay(attempt.Number()))
	}
	if err != nil {
		return err
	}
	imagescan.ForgetCandidatesQueued(ctx, &scan)

	return nil
}

// Failed sends the alert of a scan whose version check gave up.
func (j RefreshCandidates) Failed(ctx context.Context, _ error) error {
	scan, err := model.Find[models.ImageScan](ctx, j.ScanID)
	if err != nil {
		return nil
	}
	imagescan.ForgetCandidatesQueued(ctx, &scan)
	imagescan.E21cReevaluate(ctx, &scan, true)
	if updated, err := model.Find[models.ImageScan](ctx, j.ScanID); err == nil {
		if owner, err := imagescan.E21cLoadOwner(ctx, updated.ResourceType, updated.ResourceID); err == nil {
			if teamID, err := imagescan.E21cTeamIDOfOwner(ctx, owner); err == nil {
				e21cDispatchEvent(ctx, events.ImageScanUpdated{TeamID: &teamID, ResourceUUID: owner.UUID, ScanUUID: updated.UUID, Final: true})
			}
		}
	}

	return nil
}

// RefreshImageScanSummaries writes the stored summaries of a team again.
type RefreshImageScanSummaries struct {
	TeamID int64
}

// JobOptions matches RefreshImageScanSummariesJob.
func (RefreshImageScanSummaries) JobOptions() queue.Options {
	return queue.Options{Queue: "go-default", Tries: 1, Timeout: 10 * time.Minute}
}

// Handle refreshes the current scans of every resource of the team.
func (j RefreshImageScanSummaries) Handle(ctx context.Context) error {
	scans, err := imagescan.E21cCurrentForTeam(ctx, j.TeamID)
	if err != nil {
		return err
	}

	return imagescan.E21cRefreshSummaries(ctx, scans)
}

// ImageScanAlertCheck looks again at the alert of a scan whose exploited
// problems waited for the version check.
type ImageScanAlertCheck struct {
	ScanID    int64
	ScannedAt *string
}

// JobOptions matches ImageScanAlertCheckJob.
func (ImageScanAlertCheck) JobOptions() queue.Options {
	return queue.Options{Queue: "go-high", Tries: 3, Timeout: time.Minute, Backoff: []time.Duration{60 * time.Second, 300 * time.Second}, DebounceFor: 2 * time.Hour}
}

// Handle reassesses the alert.
func (j ImageScanAlertCheck) Handle(ctx context.Context) error {
	scan, err := model.Find[models.ImageScan](ctx, j.ScanID)
	if err != nil {
		return nil
	}

	return imagescan.E21cAfterScan(ctx, &scan, nil, true, false, nil)
}

// ImageScanDigest is the daily security digest of one team.
type ImageScanDigest struct {
	TeamID int64
}

// JobOptions matches ImageScanDigestJob.
func (ImageScanDigest) JobOptions() queue.Options {
	return queue.Options{Queue: "go-default", Tries: 1, Timeout: time.Hour, DebounceFor: time.Hour}
}

// Handle sends one digest when something changed.
func (j ImageScanDigest) Handle(ctx context.Context) error {
	team, err := model.Find[models.Team](ctx, j.TeamID)
	if err != nil {
		return nil
	}
	outcome, err := imagescan.E21cBuildDigest(ctx, &team)
	if err != nil {
		return err
	}
	if outcome.Sendable() {
		digest := notifications.NewVulnerabilityDigest(notifications.VulnerabilityDigestData{
			Resources: outcome.Resources,
			Ignores:   outcome.Ignores,
			Servers:   outcome.Servers,
		}, imagescan.E21cBaseURL(ctx))
		if err := notifications.Send(ctx, &team, digest); err != nil {
			return err
		}
		imagescan.E21cMarkDigestNotified(ctx, outcome)
	}
	for _, mark := range outcome.Marks {
		if err := imagescan.E21cApplyDigest(ctx, mark); err != nil {
			slog.WarnContext(ctx, "the digest state could not be written", "team_id", j.TeamID, "error", err)
		}
	}

	return nil
}

// e21cJobDeps wires the scan actions to the jobs of this package.
func e21cJobDeps() imagescan.Deps {
	return imagescan.Deps{
		Notify: func(ctx context.Context, scan *models.ImageScan, deploymentID *int64, candidateCheck bool) error {
			return imagescan.E21cAfterScan(ctx, scan, deploymentID, candidateCheck, false, e21cDispatchAlertCheck)
		},
		StoreSecurity: func(ctx context.Context, scan *models.ImageScan) error {
			return imagescan.E21cStoreStatus(ctx, scan)
		},
		QueueCandidates: func(ctx context.Context, scan *models.ImageScan) error {
			if imagescan.CandidatesQueued(ctx, scan) {
				return nil
			}
			_ = imagescan.MarkCandidatesQueued(ctx, scan, e21cCandidatesTimeout)
			_, err := queue.Dispatch(ctx, RefreshCandidates{ScanID: scan.ID})

			return err
		},
		DispatchPrepareScanner: func(ctx context.Context, server *models.Server) error {
			_, err := queue.Dispatch(ctx, PrepareImageScanner{ServerID: server.ID})

			return err
		},
	}
}

func e21cDispatchAlertCheck(ctx context.Context, scanID int64, scannedAt *time.Time) error {
	var value *string
	if scannedAt != nil {
		formatted := scannedAt.UTC().Format(time.RFC3339)
		value = &formatted
	}
	_, err := queue.Delay(61*time.Minute).Dispatch(ctx, ImageScanAlertCheck{ScanID: scanID, ScannedAt: value})

	return err
}

func e21cScannerEvent(ctx context.Context, server *models.Server) {
	e21cDispatchEvent(ctx, events.ImageScanUpdated{TeamID: &server.TeamID, ResourceUUID: server.UUID, ScanUUID: e21cScannerUUID, Final: true})
}

func e21cDispatchEvent(ctx context.Context, value any) {
	if err := event.Dispatch(ctx, value); err != nil {
		slog.WarnContext(ctx, "could not dispatch an event", "error", err)
	}
}

func init() {
	imagescan.E21cRefreshImageScanSummariesHook = func(ctx context.Context, teamID int64) error {
		_, err := queue.Dispatch(ctx, RefreshImageScanSummaries{TeamID: teamID})

		return err
	}
	imagescan.E21cImageScanUpdatedHook = func(ctx context.Context, teamID int64, resourceUUID, scanUUID string, final bool) error {
		return event.Dispatch(ctx, events.ImageScanUpdated{TeamID: &teamID, ResourceUUID: resourceUUID, ScanUUID: scanUUID, Final: final})
	}
}
