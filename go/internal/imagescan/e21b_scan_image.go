package imagescan

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/model"

	"app/models"
)

// ScanImageRequest is one scan of one local image on a server for one resource
// (app/Actions/ImageScan/ScanImage::handle).
type ScanImageRequest struct {
	Server   *models.Server
	Owner    ScanOwner
	ImageRef string
	// Deployment is the deploy that asked for the scan; nil for a background
	// scan or "Scan now".
	Deployment *models.ApplicationDeploymentQueue
	// LockWaitSeconds lets a deploy gate wait for the server lock. Zero tries
	// once, as background scans do.
	LockWaitSeconds int
	// BaseImageRef is the base image of a Dockerfile build (spec 7.4).
	BaseImageRef        *string
	QueueCandidateCheck bool
	// RetryWhenBusy reports a busy lock as LockBusy without storing it.
	RetryWhenBusy bool
	// PullWhenMissing pulls an image that is not on the server ("Scan now").
	PullWhenMissing bool
	// ImageID is the image ID a container of the resource runs. The scan
	// inspects this ID, not ImageRef, because the tag can point to another
	// image by now.
	ImageID *string
}

// ScanImage scans one local image with Syft and Grype and stores the result for
// a resource. It never throws for scan problems: a failure is an unsaved scan
// with status Failed and an error code. A Failed row is saved only when no row
// exists yet for the inspected image.
func ScanImage(ctx context.Context, deps Deps, request ScanImageRequest) (models.ImageScan, error) {
	server := request.Server
	owner := request.Owner
	runID := RunIDLower(deps)
	ttl := e21bLockTTL(server)
	startedAt := deps.now()

	if server.IsTransferredAway() || !e21bScanEnabled(owner, server) {
		return e21bUnsavedFailure(deps, server, owner, request.ImageRef, nil, models.ImageScanErrorScanningOff, map[string]any{"server": server.Name}, nil), nil
	}

	if _, err := ParseImageRef(request.ImageRef); err != nil {
		failure := &ScanFailed{Code: models.ImageScanErrorUnknown, Detail: e21bStringPointer("invalid image reference '" + request.ImageRef + "' of " + owner.Name + ": " + err.Error())}
		failure.Log(deps.logger(), server, request.ImageRef)

		return e21bFailBeforeRow(ctx, deps, server, owner, request.ImageRef, nil, failure.Code, failure.ErrorContext(map[string]string{"server": server.Name}), runID), nil
	}
	if request.ImageID != nil && !e21bImageIDPattern.MatchString(*request.ImageID) {
		failure := &ScanFailed{Code: models.ImageScanErrorUnknown, Detail: e21bStringPointer("invalid image ID")}
		failure.Log(deps.logger(), server, request.ImageRef)

		return e21bFailBeforeRow(ctx, deps, server, owner, request.ImageRef, nil, failure.Code, failure.ErrorContext(map[string]string{"server": server.Name}), runID), nil
	}

	release, acquired, err := e21bAcquireServerLock(ctx, deps, server, time.Duration(request.LockWaitSeconds)*time.Second)
	if err != nil {
		return models.ImageScan{}, fmt.Errorf("acquire the scan lock of server %d: %w", server.ID, err)
	}
	if !acquired {
		context := map[string]any{"server": server.Name}
		if request.RetryWhenBusy {
			return e21bUnsavedFailure(deps, server, owner, request.ImageRef, request.ImageID, models.ImageScanErrorLockBusy, context, nil), nil
		}

		return e21bFailBeforeRow(ctx, deps, server, owner, request.ImageRef, request.ImageID, models.ImageScanErrorLockBusy, context, runID), nil
	}
	defer release(ctx)

	scan, err := e21bRunScan(ctx, deps, scanRun{
		server:          server,
		owner:           owner,
		imageRef:        request.ImageRef,
		deployment:      request.Deployment,
		baseImageRef:    e21bValidBaseImageRef(request.BaseImageRef),
		imageID:         request.ImageID,
		pullWhenMissing: request.PullWhenMissing,
		runID:           runID,
		ttl:             ttl,
		startedAt:       startedAt,
	})
	if err != nil {
		return models.ImageScan{}, err
	}

	e21bNotifyAfterScan(ctx, deps, &scan, e21bDeploymentIDPtr(request.Deployment), false)
	if request.QueueCandidateCheck {
		e21bQueueCandidateCheck(ctx, deps, &scan)
	}

	return scan, nil
}

type scanRun struct {
	server          *models.Server
	owner           ScanOwner
	imageRef        string
	deployment      *models.ApplicationDeploymentQueue
	baseImageRef    *string
	imageID         *string
	pullWhenMissing bool
	runID           string
	ttl             time.Duration
	startedAt       time.Time
}

func e21bValidBaseImageRef(ref *string) *string {
	if ref == nil || len(*ref) > 512 {
		return nil
	}
	if _, err := ParseImageRef(*ref); err != nil {
		return nil
	}

	return ref
}

func e21bRunScan(ctx context.Context, deps Deps, run scanRun) (models.ImageScan, error) {
	scanner, err := NewScannerCommands(run.server, run.runID)
	if err != nil {
		return models.ImageScan{}, err
	}

	scan, inspected, err := e21bScanOnce(ctx, deps, scanner, run)
	if err != nil {
		var failure *ScanFailed
		if errors.As(err, &failure) {
			failure.Log(deps.logger(), run.server, run.imageRef)
			context := failure.ErrorContext(map[string]string{"server": run.server.Name})
			if inspected != nil {
				if failed, ok, rowErr := e21bFailAfterInspect(ctx, deps, run, inspected, failure.Code, context, run.runID); ok || rowErr != nil {
					return failed, rowErr
				}
			}

			return e21bFailBeforeRow(ctx, deps, run.server, run.owner, run.imageRef, nil, failure.Code, context, run.runID), nil
		}
		context := map[string]any{"server": run.server.Name, "detail": err.Error()}
		e21bRememberError(ctx, deps, run.owner, models.ImageScanErrorUnknown, context)
		e21bForgetProgress(ctx, run.owner, run.runID)

		return models.ImageScan{}, err
	}

	return scan, nil
}

func e21bScanOnce(ctx context.Context, deps Deps, scanner *ScannerCommands, run scanRun) (models.ImageScan, *e21bInspectedImage, error) {
	progress := func(stage string) error {
		return e21bProgress(ctx, deps, run.owner, run.runID, stage, run.startedAt, run.ttl)
	}
	baseline, err := e21bIsBaseline(ctx, run.owner)
	if err != nil {
		return models.ImageScan{}, nil, err
	}
	var image *e21bInspectedImage
	defer func() {
		_, _ = deps.remote().Run(context.WithoutCancel(ctx), run.server, scanner.Cleanup(), e21bTimeoutDefault)
		e21bForgetProgress(ctx, run.owner, run.runID)
	}()

	if err := progress("database"); err != nil {
		return models.ImageScan{}, nil, err
	}
	databaseBuiltAt, err := e21bDatabaseBuiltAt(ctx, deps, scanner)
	if err != nil {
		return models.ImageScan{}, nil, err
	}
	if err := progress("inspect"); err != nil {
		return models.ImageScan{}, nil, err
	}
	if run.imageID == nil {
		image, err = e21bInspectOrPull(ctx, deps, scanner, run)
	} else {
		image, err = e21bInspectImage(ctx, deps, scanner, *run.imageID)
	}
	if err != nil {
		return models.ImageScan{}, image, err
	}
	if err := progress("sbom"); err != nil {
		return models.ImageScan{}, image, err
	}
	sbom, grype, err := e21bSBOMAndReport(ctx, deps, scanner, image, progress)
	if err != nil {
		return models.ImageScan{}, image, err
	}
	findings, eol, truncated := e21bGrypeReport(grype)
	scan, err := e21bComplete(ctx, deps, run, image, sbom, findings, eol, truncated, databaseBuiltAt, baseline)

	return scan, image, err
}

func e21bIsBaseline(ctx context.Context, owner ScanOwner) (bool, error) {
	exists, err := model.Query[models.ImageScan]().
		WhereEq("resource_type", owner.Type).
		WhereEq("resource_id", owner.ID).
		WhereEq("status", string(models.ImageScanCompleted)).
		Exists(ctx)
	if err != nil {
		return false, fmt.Errorf("check the completed scans of %s %d: %w", owner.Type, owner.ID, err)
	}

	return !exists, nil
}

// e21bDatabaseBuiltAt updates a missing vulnerability database once. Grype
// refuses a database older than 5 days.
func e21bDatabaseBuiltAt(ctx context.Context, deps Deps, scanner *ScannerCommands) (time.Time, error) {
	builtAt, err := e21bDatabaseStatus(ctx, deps, scanner)
	if err != nil {
		return time.Time{}, err
	}
	if builtAt == nil {
		_, _ = deps.remote().Run(ctx, scanner.Server, scanner.DBUpdate(), e21bTimeoutDBUpdate)
		builtAt, err = e21bDatabaseStatus(ctx, deps, scanner)
		if err != nil {
			return time.Time{}, err
		}
		if builtAt == nil {
			return time.Time{}, &ScanFailed{Code: models.ImageScanErrorDBMissing, Detail: e21bStringPointer("no valid vulnerability database after the update")}
		}
	}
	now := deps.now()
	if builtAt.Before(now.Add(-e21bDBMaxAge)) {
		days := int(now.Sub(*builtAt).Hours() / 24)

		return time.Time{}, &ScanFailed{Code: models.ImageScanErrorDBTooOld, Context: map[string]string{"n": fmt.Sprintf("%d", days)}}
	}

	return *builtAt, nil
}

func e21bDatabaseStatus(ctx context.Context, deps Deps, scanner *ScannerCommands) (*time.Time, error) {
	result, err := e21bRunStep(ctx, deps, scanner.Server, scanner.DBStatus(), "db-status", GrypeStepTimeout(scanner.Server))
	if err != nil {
		var failure *ScanFailed
		if errors.As(err, &failure) {
			return nil, failure
		}

		return nil, err
	}
	if e21bIsTimeout(result.Code) {
		return nil, &ScanFailed{Code: models.ImageScanErrorTimeout, Context: map[string]string{"step": "db-status"}, Detail: e21bStringPointer(fmt.Sprintf("step db-status exited with code %d (timeout)", result.Code))}
	}
	if result.Code != 0 {
		return nil, nil
	}
	var status struct {
		Valid bool   `json:"valid"`
		Built string `json:"built"`
	}
	if err := json.Unmarshal([]byte(result.Payload), &status); err != nil || !status.Valid || status.Built == "" || !e21bBuiltAtLine.MatchString(status.Built) {
		return nil, nil
	}
	built, err := time.Parse(time.RFC3339, status.Built)
	if err != nil {
		return nil, nil
	}

	return &built, nil
}

// e21bInspectedImage is what docker image inspect prints for one image.
type e21bInspectedImage struct {
	ID         string
	Hex        string
	RepoDigest *string
	Platform   string
	Size       int64
}

func e21bInspectOrPull(ctx context.Context, deps Deps, scanner *ScannerCommands, run scanRun) (*e21bInspectedImage, error) {
	image, err := e21bInspect(ctx, deps, scanner, run.imageRef)
	if err == nil {
		return image, nil
	}
	var failure *ScanFailed
	if !errors.As(err, &failure) || failure.Code != models.ImageScanErrorImageMissing || !run.pullWhenMissing || e21bBuildsImage(run.owner, run.imageRef) {
		return nil, err
	}

	if err := e21bProgress(ctx, deps, run.owner, run.runID, "pull", run.startedAt, run.ttl); err != nil {
		return nil, err
	}
	commands, err := scanner.Pull(run.imageRef)
	if err != nil {
		return nil, err
	}
	result, err := e21bRunStep(ctx, deps, scanner.Server, commands, "pull", e21bTimeoutPull)
	if err != nil {
		return nil, err
	}
	if result.Code != 0 {
		code := models.ImageScanErrorPullFailed
		if e21bIsTimeout(result.Code) {
			code = models.ImageScanErrorTimeout
		}

		return nil, &ScanFailed{Code: code, Detail: e21bStringPointer(fmt.Sprintf("step pull exited with code %d", result.Code))}
	}
	if err := e21bProgress(ctx, deps, run.owner, run.runID, "inspect", run.startedAt, run.ttl); err != nil {
		return nil, err
	}

	return e21bInspect(ctx, deps, scanner, run.imageRef)
}

func e21bInspectImage(ctx context.Context, deps Deps, scanner *ScannerCommands, imageID string) (*e21bInspectedImage, error) {
	image, err := e21bInspect(ctx, deps, scanner, imageID)
	if err != nil {
		return nil, err
	}
	if image.ID != imageID {
		return nil, &ScanFailed{Code: models.ImageScanErrorImageMissing}
	}

	return image, nil
}

func e21bInspect(ctx context.Context, deps Deps, scanner *ScannerCommands, imageRef string) (*e21bInspectedImage, error) {
	commands, err := scanner.Inspect(imageRef)
	if err != nil {
		return nil, err
	}
	result, err := e21bRunStep(ctx, deps, scanner.Server, commands, "inspect", e21bTimeoutDefault)
	if err != nil {
		return nil, err
	}
	if result.Code != 0 {
		return nil, &ScanFailed{Code: models.ImageScanErrorImageMissing, Detail: e21bStringPointer(fmt.Sprintf("step inspect exited with code %d", result.Code))}
	}

	parts := strings.Split(strings.TrimSpace(result.Payload), "|")
	if len(parts) != 4 || !e21bImageIDPattern.MatchString(parts[0]) || !e21bPlatformLine.MatchString(parts[2]) || !e21bSizeLine.MatchString(parts[3]) {
		return nil, &ScanFailed{Code: models.ImageScanErrorUnknown, Detail: e21bStringPointer("unexpected docker image inspect output: " + ScanFailedOutputTail(result.Payload))}
	}
	repoDigest := ""
	if at := strings.LastIndex(parts[1], "@"); at >= 0 {
		repoDigest = parts[1][at+1:]
	}
	var digest *string
	if strings.Contains(parts[1], "@") && IsValidImageDigest(repoDigest) {
		digest = &repoDigest
	}

	return &e21bInspectedImage{
		ID:         parts[0],
		Hex:        parts[0][len("sha256:"):],
		RepoDigest: digest,
		Platform:   parts[2],
		Size:       e21bParseInt(parts[3]),
	}, nil
}

// e21bSBOMAndReport reuses the SBOM of the image on this server. When its file
// is gone, Grype cannot mount it: the file is created once more and the row is
// updated in place.
func e21bSBOMAndReport(ctx context.Context, deps Deps, scanner *ScannerCommands, image *e21bInspectedImage, progress func(string) error) (*models.ImageSbom, ScanStepResult, error) {
	sbom, err := e21bFindSBOM(ctx, scanner.Server.ID, image.ID)
	if err != nil {
		return nil, ScanStepResult{}, err
	}
	if sbom != nil {
		if err := progress("vulnerabilities"); err != nil {
			return nil, ScanStepResult{}, err
		}
		grype, err := e21bRunGrype(ctx, deps, scanner, image)
		if err != nil {
			return nil, ScanStepResult{}, err
		}
		if grype.Code != e21bExitDockerRun {
			if err := AssertSucceeded(grype, "grype"); err != nil {
				return nil, ScanStepResult{}, err
			}
			sbom.LastUsedAt = deps.now()
			if err := model.Save(ctx, sbom); err != nil {
				return nil, ScanStepResult{}, fmt.Errorf("mark SBOM %d as used: %w", sbom.ID, err)
			}

			return sbom, grype, nil
		}
	}

	sbom, err = e21bCreateSBOM(ctx, deps, scanner, image, sbom)
	if err != nil {
		return nil, ScanStepResult{}, err
	}
	grype, err := e21bRunGrype(ctx, deps, scanner, image)
	if err != nil {
		return nil, ScanStepResult{}, err
	}
	if err := AssertSucceeded(grype, "grype"); err != nil {
		return nil, ScanStepResult{}, err
	}

	return sbom, grype, nil
}

func e21bRunGrype(ctx context.Context, deps Deps, scanner *ScannerCommands, image *e21bInspectedImage) (ScanStepResult, error) {
	commands, err := scanner.Grype(image.Hex)
	if err != nil {
		return ScanStepResult{}, err
	}

	return e21bRunStep(ctx, deps, scanner.Server, commands, "grype", GrypeStepTimeout(scanner.Server))
}

func e21bCreateSBOM(ctx context.Context, deps Deps, scanner *ScannerCommands, image *e21bInspectedImage, sbom *models.ImageSbom) (*models.ImageSbom, error) {
	if err := CheckDiskSpace(ctx, deps, scanner, image.Size); err != nil {
		return nil, err
	}

	commands, err := scanner.SBOMFromLocal(image.ID, image.Hex)
	if err != nil {
		return nil, err
	}
	save, err := e21bRunStep(ctx, deps, scanner.Server, commands, "save", SBOMStepTimeout(scanner.Server))
	if err != nil {
		return nil, err
	}
	if err := AssertSucceeded(save, "save"); err != nil {
		return nil, err
	}
	if err := AssertSucceeded(save, "sbom"); err != nil {
		return nil, err
	}

	packageCommands, err := scanner.Packages(image.Hex)
	if err != nil {
		return nil, err
	}
	packages, err := e21bRunStep(ctx, deps, scanner.Server, packageCommands, "packages", e21bTimeoutPackages)
	if err != nil {
		return nil, err
	}
	if err := AssertSucceeded(packages, "packages"); err != nil {
		return nil, err
	}
	payload, cut := ReadPayload(packages)
	parsed := ParseSyft(payload, DefaultSyftLimit)
	rows := make([]map[string]any, 0, len(parsed.Packages))
	for _, item := range parsed.Packages {
		rows = append(rows, e21bPackageArray(item))
	}

	if sbom != nil {
		sbom.Platform = image.Platform
		sbom.Packages = e21bPackageJSON(rows)
		sbom.PackagesTruncated = parsed.Truncated || cut
		sbom.LastUsedAt = deps.now()
		if err := model.Save(ctx, sbom); err != nil {
			return nil, fmt.Errorf("update SBOM %d: %w", sbom.ID, err)
		}

		return sbom, nil
	}

	created := &models.ImageSbom{
		ServerID:          scanner.Server.ID,
		ImageID:           image.ID,
		Platform:          image.Platform,
		Packages:          e21bPackageJSON(rows),
		PackagesTruncated: parsed.Truncated || cut,
		LastUsedAt:        deps.now(),
	}
	if err := model.Create(ctx, created); err != nil {
		return nil, fmt.Errorf("create the SBOM of image %s: %w", image.ID, err)
	}

	return created, nil
}

func e21bPackageArray(pkg Package) map[string]any {
	return map[string]any{
		"id":       pkg.ID,
		"name":     pkg.Name,
		"version":  pkg.Version,
		"type":     pkg.Type,
		"licenses": pkg.Licenses,
		"purl":     pkg.PURL,
		"layerId":  pkg.LayerID,
	}
}

func e21bFindSBOM(ctx context.Context, serverID int64, imageID string) (*models.ImageSbom, error) {
	sbom, err := model.Query[models.ImageSbom]().
		WhereEq("server_id", serverID).
		WhereEq("image_id", imageID).
		First(ctx)
	if err != nil {
		if e21bIsNotFound(err) {
			return nil, nil
		}

		return nil, fmt.Errorf("load the SBOM of image %s: %w", imageID, err)
	}

	return &sbom, nil
}

// e21bGrypeReport parses the findings of the Grype output, sorted by risk.
func e21bGrypeReport(grype ScanStepResult) ([]Finding, *EOL, bool) {
	payload, cut := ReadPayload(grype)
	report := ParseGrype(payload, DefaultGrypeLimit)
	findings := append([]Finding(nil), report.Findings...)
	e21bSortFindingsByRisk(findings)

	return findings, report.EOL, report.Truncated || cut
}

func e21bComplete(ctx context.Context, deps Deps, run scanRun, image *e21bInspectedImage, sbom *models.ImageSbom, findings []Finding, eol *EOL, truncated bool, databaseBuiltAt time.Time, baseline bool) (models.ImageScan, error) {
	ignores, err := e21bLoadIgnores(ctx, run.owner)
	if err != nil {
		return models.ImageScan{}, err
	}
	summary := e21bSummaryFor(findings, NewIgnoreMatcher(ignores, deps.now()), eol, truncated)
	existing, err := e21bFindScan(ctx, run.owner, image.ID)
	if err != nil {
		return models.ImageScan{}, err
	}
	link, err := e21bScanDeploymentLink(ctx, run.owner, existing, run.deployment)
	if err != nil {
		return models.ImageScan{}, err
	}

	values := map[string]any{
		"server_id":         run.server.ID,
		"image_sbom_id":     sbom.ID,
		"repo_digest":       image.RepoDigest,
		"image_ref":         e21bTruncate(run.imageRef, 512),
		"status":            string(models.ImageScanCompleted),
		"error_code":        nil,
		"error_context":     nil,
		"summary":           summary,
		"findings":          findings,
		"builds_image":      e21bBuildsImage(run.owner, run.imageRef),
		"is_baseline":       baseline,
		"grype_db_built_at": databaseBuiltAt,
		"scanned_at":        deps.now(),
	}
	for key, value := range link {
		values[key] = value
	}
	if run.baseImageRef != nil {
		values["base_image_ref"] = *run.baseImageRef
	}

	scan, err := e21bSaveScan(ctx, run.owner, image.ID, values, existing)
	if err != nil {
		return models.ImageScan{}, err
	}

	if deps.StoreSecurity != nil {
		if err := deps.StoreSecurity(ctx, &scan); err != nil {
			deps.logger().Warn("could not store the security status of a scan", "scan", scan.ID, "error", err)
		} else if err := model.Save(ctx, &scan); err != nil {
			return models.ImageScan{}, fmt.Errorf("save the security status of scan %d: %w", scan.ID, err)
		}
	}

	_ = cache.Forget(ctx, LastErrorCacheKey(run.owner))
	e21bForgetProgress(ctx, run.owner, run.runID)

	return scan, nil
}

func e21bFindScan(ctx context.Context, owner ScanOwner, imageID string) (*models.ImageScan, error) {
	scan, err := model.Query[models.ImageScan]().
		WhereEq("resource_type", owner.Type).
		WhereEq("resource_id", owner.ID).
		WhereEq("image_id", imageID).
		First(ctx)
	if err != nil {
		if e21bIsNotFound(err) {
			return nil, nil
		}

		return nil, fmt.Errorf("load the scan of %s: %w", imageID, err)
	}

	return &scan, nil
}

// e21bSaveScan creates or updates the row of (resource, image ID).
func e21bSaveScan(ctx context.Context, owner ScanOwner, imageID string, values map[string]any, existing *models.ImageScan) (models.ImageScan, error) {
	scan := existing
	if scan == nil {
		scan = &models.ImageScan{ResourceType: owner.Type, ResourceID: owner.ID, ImageID: imageID}
	}
	e21bApplyScanValues(scan, values)
	if scan.ID == 0 {
		if err := model.Create(ctx, scan); err != nil {
			if found, findErr := e21bFindScan(ctx, owner, imageID); findErr == nil && found != nil {
				e21bApplyScanValues(found, values)
				if saveErr := model.Save(ctx, found); saveErr != nil {
					return models.ImageScan{}, fmt.Errorf("save the scan of %s: %w", imageID, saveErr)
				}

				return *found, nil
			}

			return models.ImageScan{}, fmt.Errorf("create the scan of %s: %w", imageID, err)
		}

		return *scan, nil
	}
	if err := model.Save(ctx, scan); err != nil {
		return models.ImageScan{}, fmt.Errorf("update the scan of %s: %w", imageID, err)
	}

	return *scan, nil
}

func e21bApplyScanValues(scan *models.ImageScan, values map[string]any) {
	for key, value := range values {
		switch key {
		case "server_id":
			scan.ServerID = e21bAnyInt64(value)
		case "image_sbom_id":
			scan.ImageSbomID = e21bAnyInt64Pointer(value)
		case "repo_digest":
			scan.RepoDigest = e21bAnyStringPointer(value)
		case "image_ref":
			scan.ImageRef = e21bAnyString(value)
		case "deployment_queue_id":
			scan.DeploymentQueueID = e21bAnyInt64Pointer(value)
		case "status":
			scan.Status = models.ImageScanStatus(e21bAnyString(value))
		case "error_code":
			scan.ErrorCode = e21bAnyErrorCode(value)
		case "error_context":
			scan.ErrorContext = e21bAnyMapJSON(value)
		case "summary":
			if summary, ok := value.(map[string]any); ok {
				scan.Summary = e21bJSONMap(summary)
			} else {
				scan.Summary = nil
			}
		case "findings":
			if findings, ok := value.([]Finding); ok {
				scan.Findings = e21bJSONFindings(findings)
			}
		case "builds_image":
			scan.BuildsImage = e21bAnyBool(value)
		case "is_baseline":
			scan.IsBaseline = e21bAnyBool(value)
		case "grype_db_built_at":
			scan.GrypeDBBuiltAt = e21bAnyTimePointer(value)
		case "scanned_at":
			scan.ScannedAt = e21bAnyTimePointer(value)
		case "base_image_ref":
			scan.BaseImageRef = e21bAnyStringPointer(value)
		}
	}
}

// e21bFailAfterInspect keeps an existing row of the image and its results.
func e21bFailAfterInspect(ctx context.Context, deps Deps, run scanRun, image *e21bInspectedImage, code models.ImageScanErrorCode, context map[string]any, runID string) (models.ImageScan, bool, error) {
	values := map[string]any{
		"server_id":     run.server.ID,
		"repo_digest":   image.RepoDigest,
		"image_ref":     e21bTruncate(run.imageRef, 512),
		"status":        string(models.ImageScanFailed),
		"error_code":    code,
		"error_context": context,
		"builds_image":  e21bBuildsImage(run.owner, run.imageRef),
	}
	if run.deployment != nil {
		values["deployment_queue_id"] = run.deployment.ID
	}

	existing, err := e21bFindScan(ctx, run.owner, image.ID)
	if err != nil {
		return models.ImageScan{}, false, err
	}
	if existing != nil {
		return e21bFailBeforeRow(ctx, deps, run.server, run.owner, run.imageRef, &image.ID, code, context, runID), false, nil
	}
	scan, err := e21bSaveScan(ctx, run.owner, image.ID, values, nil)
	if err != nil {
		return models.ImageScan{}, false, err
	}
	e21bRememberError(ctx, deps, run.owner, code, context)
	e21bForgetProgress(ctx, run.owner, runID)

	return scan, true, nil
}

// e21bFailBeforeRow returns an unsaved Failed scan. The other run of the
// resource keeps its progress, and a busy lock is not recorded as its error.
func e21bFailBeforeRow(ctx context.Context, deps Deps, server *models.Server, owner ScanOwner, imageRef string, imageID *string, code models.ImageScanErrorCode, context map[string]any, runID string) models.ImageScan {
	scan := e21bUnsavedFailure(deps, server, owner, imageRef, imageID, code, context, nil)
	otherRun := e21bCurrentProgressRun(ctx, owner)
	if !(otherRun != "" && otherRun != runID && code == models.ImageScanErrorLockBusy) {
		e21bRememberError(ctx, deps, owner, code, context)
	}
	e21bForgetProgress(ctx, owner, runID)

	return scan
}

func e21bUnsavedFailure(deps Deps, server *models.Server, owner ScanOwner, imageRef string, imageID *string, code models.ImageScanErrorCode, context map[string]any, repoDigest *string) models.ImageScan {
	codeValue := code
	summary := e21bJSONMap(context)

	return models.ImageScan{
		ServerID:     server.ID,
		ResourceType: owner.Type,
		ResourceID:   owner.ID,
		ImageID:      e21bAnyStringValue(imageID),
		RepoDigest:   repoDigest,
		ImageRef:     e21bTruncate(imageRef, 512),
		Status:       models.ImageScanFailed,
		ErrorCode:    &codeValue,
		ErrorContext: summary,
	}
}

func e21bCurrentProgressRun(ctx context.Context, owner ScanOwner) string {
	value, ok, err := cache.Get[map[string]any](ctx, ProgressCacheKey(owner))
	if err != nil || !ok {
		return ""
	}
	runID, _ := value["run_id"].(string)

	return runID
}

// e21bNotifyAfterScan records what the notifications covered and alerts for
// new problems. A failure never fails the deploy.
func e21bNotifyAfterScan(ctx context.Context, deps Deps, scan *models.ImageScan, deploymentID *int64, candidateCheck bool) {
	if deps.Notify == nil {
		return
	}
	if err := deps.Notify(ctx, scan, deploymentID, candidateCheck); err != nil {
		deps.logger().Warn("could not send the image scan notification", "scan", scan.ID, "error", err)
	}
}

func e21bQueueCandidateCheck(ctx context.Context, deps Deps, scan *models.ImageScan) {
	if deps.QueueCandidates == nil || !ShouldRefresh(ctx, *scan) {
		return
	}
	if err := deps.QueueCandidates(ctx, scan); err != nil {
		deps.logger().Warn("could not queue the version check of a scan", "scan", scan.ID, "error", err)
	}
}

func e21bDeploymentIDPtr(deployment *models.ApplicationDeploymentQueue) *int64 {
	if deployment == nil || deployment.ID == 0 {
		return nil
	}

	value := deployment.ID

	return &value
}

// Rescan rescans one local image for every resource that runs it on the
// server: one SBOM and one Grype run, then the row of each resource.
func Rescan(ctx context.Context, deps Deps, server *models.Server, imageID string, targets []ScanImageTarget, lockWaitSeconds int, retryWhenBusy bool) ([]models.ImageScan, error) {
	runID := RunIDLower(deps)
	ttl := e21bLockTTL(server)
	startedAt := deps.now()
	context := map[string]any{"server": server.Name}

	if server.IsTransferredAway() {
		return nil, nil
	}

	enabled := make([]ScanImageTarget, 0, len(targets))
	for _, target := range targets {
		if e21bScanEnabled(target.Owner, server) {
			enabled = append(enabled, target)
		}
	}
	if len(enabled) == 0 {
		return nil, nil
	}

	if !e21bImageIDPattern.MatchString(imageID) {
		failure := &ScanFailed{Code: models.ImageScanErrorUnknown, Detail: e21bStringPointer("invalid image ID")}
		failure.Log(deps.logger(), server, imageID)
		failures := make([]models.ImageScan, 0, len(enabled))
		for _, target := range enabled {
			failures = append(failures, e21bFailBeforeRow(ctx, deps, server, target.Owner, target.ImageRef, nil, failure.Code, failure.ErrorContext(map[string]string{"server": server.Name}), runID))
		}

		return failures, nil
	}

	release, acquired, err := e21bAcquireServerLock(ctx, deps, server, time.Duration(lockWaitSeconds)*time.Second)
	if err != nil {
		return nil, fmt.Errorf("acquire the scan lock of server %d: %w", server.ID, err)
	}
	if !acquired {
		scans := make([]models.ImageScan, 0, len(enabled))
		for _, target := range enabled {
			if retryWhenBusy {
				scans = append(scans, e21bUnsavedFailure(deps, server, target.Owner, target.ImageRef, &imageID, models.ImageScanErrorLockBusy, context, nil))
			} else {
				scans = append(scans, e21bFailBeforeRow(ctx, deps, server, target.Owner, target.ImageRef, &imageID, models.ImageScanErrorLockBusy, context, runID))
			}
		}

		return scans, nil
	}
	defer release(ctx)

	scans, err := e21bRescanShared(ctx, deps, server, imageID, enabled, runID, ttl, startedAt)
	if err != nil {
		return nil, err
	}
	for index := range scans {
		e21bNotifyAfterScan(ctx, deps, &scans[index], nil, false)
	}

	return scans, nil
}

// ScanImageTarget is one resource with the image reference of its container.
type ScanImageTarget struct {
	Owner    ScanOwner
	ImageRef string
}

func e21bRescanShared(ctx context.Context, deps Deps, server *models.Server, imageID string, targets []ScanImageTarget, runID string, ttl time.Duration, startedAt time.Time) ([]models.ImageScan, error) {
	scanner, err := NewScannerCommands(server, runID)
	if err != nil {
		return nil, err
	}
	baselines := make([]bool, len(targets))
	for index, target := range targets {
		baseline, err := e21bIsBaseline(ctx, target.Owner)
		if err != nil {
			return nil, err
		}
		baselines[index] = baseline
	}
	defer func() {
		_, _ = deps.remote().Run(context.WithoutCancel(ctx), server, scanner.Cleanup(), e21bTimeoutDefault)
		for _, target := range targets {
			e21bForgetProgress(ctx, target.Owner, runID)
		}
	}()
	progressAll := func(stage string) error {
		for _, target := range targets {
			if err := e21bProgress(ctx, deps, target.Owner, runID, stage, startedAt, ttl); err != nil {
				return err
			}
		}

		return nil
	}

	if err := progressAll("database"); err != nil {
		return nil, err
	}
	databaseBuiltAt, err := e21bDatabaseBuiltAt(ctx, deps, scanner)
	if err != nil {
		return e21bRescanFailure(ctx, deps, server, imageID, targets, runID, nil, err)
	}
	if err := progressAll("inspect"); err != nil {
		return nil, err
	}
	image, err := e21bInspectImage(ctx, deps, scanner, imageID)
	if err != nil {
		return e21bRescanFailure(ctx, deps, server, imageID, targets, runID, nil, err)
	}
	if err := progressAll("sbom"); err != nil {
		return nil, err
	}
	sbom, grype, err := e21bSBOMAndReport(ctx, deps, scanner, image, progressAll)
	_ = sbom
	if err != nil {
		return e21bRescanFailure(ctx, deps, server, imageID, targets, runID, image, err)
	}
	findings, eol, truncated := e21bGrypeReport(grype)

	results := make([]models.ImageScan, 0, len(targets))
	for index, target := range targets {
		serverCopy := *server
		run := scanRun{server: &serverCopy, owner: target.Owner, imageRef: target.ImageRef, runID: runID, ttl: ttl, startedAt: startedAt}
		scan, err := e21bComplete(ctx, deps, run, image, sbom, findings, eol, truncated, databaseBuiltAt, baselines[index])
		if err != nil {
			return nil, err
		}
		results = append(results, scan)
	}

	return results, nil
}

func e21bRescanFailure(ctx context.Context, deps Deps, server *models.Server, imageID string, targets []ScanImageTarget, runID string, image *e21bInspectedImage, err error) ([]models.ImageScan, error) {
	var failure *ScanFailed
	if !errors.As(err, &failure) {
		return nil, err
	}
	failure.Log(deps.logger(), server, imageID)
	context := failure.ErrorContext(map[string]string{"server": server.Name})
	scans := make([]models.ImageScan, 0, len(targets))
	for _, target := range targets {
		run := scanRun{server: server, owner: target.Owner, imageRef: target.ImageRef, runID: runID}
		if image == nil {
			scans = append(scans, e21bFailBeforeRow(ctx, deps, server, target.Owner, target.ImageRef, nil, failure.Code, context, runID))
		} else if scan, ok, rowErr := e21bFailAfterInspect(ctx, deps, run, image, failure.Code, context, runID); rowErr != nil {
			return nil, rowErr
		} else if ok {
			scans = append(scans, scan)
		} else {
			scans = append(scans, e21bFailBeforeRow(ctx, deps, server, target.Owner, target.ImageRef, nil, failure.Code, context, runID))
		}
	}

	return scans, nil
}
