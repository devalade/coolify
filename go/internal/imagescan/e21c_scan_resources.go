package imagescan

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/model"

	"app/models"
)

// Constants of ScanResourceImagesJob.
const (
	E21cScanMaxAttempts   = 10
	E21cMaxDerivedImages  = 5
	E21cStartDelaySeconds = 30
	E21cStartMaxAttempts  = 3
	E21cStartRetrySeconds = 120
	E21cQueuedStage       = "queued"
)

// E21cScanResourceImages is ScanResourceImagesJob::handle. It scans the images
// of one resource one at a time and returns the wait before the next attempt
// when the scan lock is busy or an image is still being pulled.
func E21cScanResourceImages(ctx context.Context, deps Deps, resource any, deploymentQueueID *int64, imageRefs []string, retryWhenImageMissing bool, baseImageRef *string, pullWhenMissing bool, attempt, tries int, jobID string) (*time.Duration, error) {
	deployment, err := e21cDeploymentFor(ctx, resource, deploymentQueueID)
	if err != nil {
		return nil, err
	}
	server, err := e21cServerForResource(ctx, resource, deployment)
	if err != nil || server == nil {
		E21cClearQueuedMarks(ctx, resource, imageRefs)

		return nil, err
	}
	done := e21cDoneTargets(ctx, jobID)
	missing := []string{}
	lastAttempt := attempt >= tries
	targets, err := e21cJobScanTargets(ctx, deps, resource, server, deployment, imageRefs)
	if err != nil {
		return nil, err
	}
	if deployment == nil {
		if application, ok := resource.(*models.Application); ok {
			runningIDs := []string{}
			for _, target := range targets {
				if target.imageID != nil {
					runningIDs = append(runningIDs, *target.imageID)
				}
			}
			e21cUnlinkStoppedImages(ctx, server, application, runningIDs)
		}
	}
	ownerCache := map[string]ScanOwner{}
	for _, target := range targets {
		key := e21cTargetKey(target)
		if e21cStringInList(key, done) {
			continue
		}
		owner, ok := ownerCache[target.ownerKey]
		if !ok {
			owner, err = NewScanOwner(target.resource)
			if err != nil {
				continue
			}
			ownerCache[target.ownerKey] = owner
		}
		var targetBase *string
		if target.resource == resource {
			if _, ok := resource.(*models.Application); ok {
				targetBase = baseImageRef
			}
		}
		scan, err := ScanImage(ctx, deps, ScanImageRequest{
			Server:          server,
			Owner:           owner,
			ImageRef:        target.imageRef,
			Deployment:      deployment,
			LockWaitSeconds: 0,
			BaseImageRef:    targetBase,
			RetryWhenBusy:   !lastAttempt,
			PullWhenMissing: pullWhenMissing,
			ImageID:         target.imageID,
		})
		if err != nil {
			return nil, err
		}
		if !lastAttempt && LockWasBusy(&scan) {
			e21cRememberDoneTargets(ctx, jobID, done)
			delay := E21cLockRetryDelay(attempt)

			return &delay, nil
		}
		if retryWhenImageMissing && attempt < minInt(E21cStartMaxAttempts, tries) &&
			scan.Status == models.ImageScanFailed && scan.ErrorCode != nil && *scan.ErrorCode == models.ImageScanErrorImageMissing {
			_ = cache.Forget(ctx, LastErrorCacheKey(owner))
			missing = append(missing, key)

			continue
		}
		done = append(done, key)
	}
	if len(missing) > 0 {
		e21cRememberDoneTargets(ctx, jobID, done)
		delay := time.Duration(E21cStartRetrySeconds) * time.Second

		return &delay, nil
	}
	E21cClearQueuedMarks(ctx, resource, imageRefs)

	return nil, nil
}

type e21cJobScanTarget struct {
	resource any
	ownerKey string
	imageRef string
	imageID  *string
}

func e21cTargetKey(target e21cJobScanTarget) string {
	morph := e21cMorphOf(target.resource)
	id := e21cModelID(target.resource)
	key := morph + ":" + strconv.FormatInt(id, 10) + ":" + target.imageRef
	if target.imageID != nil {
		key += "@" + *target.imageID
	}

	return key
}

func e21cMorphOf(resource any) string {
	switch resource.(type) {
	case *models.Application:
		return e21bMorphApplication
	case *models.Service:
		return e21bMorphService
	case *models.ServiceApplication:
		return e21bMorphServiceApplication
	case *models.ServiceDatabase:
		return e21bMorphServiceDatabase
	case *models.StandalonePostgresql:
		return e21bMorphPostgresql
	case *models.StandaloneMysql:
		return e21bMorphMysql
	case *models.StandaloneMariadb:
		return e21bMorphMariadb
	case *models.StandaloneMongodb:
		return e21bMorphMongodb
	case *models.StandaloneRedis:
		return e21bMorphRedis
	case *models.StandaloneKeydb:
		return e21bMorphKeydb
	case *models.StandaloneDragonfly:
		return e21bMorphDragonfly
	case *models.StandaloneClickhouse:
		return e21bMorphClickhouse
	case *models.StandaloneSqlite:
		return e21bMorphSqlite
	}

	return ""
}

func e21cModelID(resource any) int64 {
	switch value := resource.(type) {
	case *models.Application:
		return value.ID
	case *models.Service:
		return value.ID
	case *models.ServiceApplication:
		return value.ID
	case *models.ServiceDatabase:
		return value.ID
	case *models.StandalonePostgresql:
		return value.ID
	case *models.StandaloneMysql:
		return value.ID
	case *models.StandaloneMariadb:
		return value.ID
	case *models.StandaloneMongodb:
		return value.ID
	case *models.StandaloneRedis:
		return value.ID
	case *models.StandaloneKeydb:
		return value.ID
	case *models.StandaloneDragonfly:
		return value.ID
	case *models.StandaloneClickhouse:
		return value.ID
	case *models.StandaloneSqlite:
		return value.ID
	}

	return 0
}

func e21cDeploymentFor(ctx context.Context, resource any, deploymentQueueID *int64) (*models.ApplicationDeploymentQueue, error) {
	application, ok := resource.(*models.Application)
	if !ok || deploymentQueueID == nil {
		return nil, nil
	}
	row, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("id", *deploymentQueueID).
		WhereEq("application_id", strconv.FormatInt(application.ID, 10)).
		First(ctx)
	if err != nil {
		if e21bIsNotFound(err) {
			return nil, nil
		}

		return nil, fmt.Errorf("load deployment %d: %w", *deploymentQueueID, err)
	}

	return &row, nil
}

func e21cServerForResource(ctx context.Context, resource any, deployment *models.ApplicationDeploymentQueue) (*models.Server, error) {
	if deployment != nil {
		server, err := deployment.Server(ctx)
		if err != nil || server != nil {
			return server, err
		}
	}

	return E21cMainServerOf(ctx, resource)
}

func e21cJobScanTargets(ctx context.Context, deps Deps, resource any, server *models.Server, deployment *models.ApplicationDeploymentQueue, imageRefs []string) ([]e21cJobScanTarget, error) {
	targets := []e21cJobScanTarget{}
	switch value := resource.(type) {
	case *models.Application:
		applicationTargets, err := e21cApplicationJobTargets(ctx, deps, value, server, deployment, imageRefs)
		if err != nil {
			return nil, err
		}
		targets = applicationTargets
	default:
		if len(imageRefs) > 0 {
			for _, ref := range imageRefs {
				targets = append(targets, e21cJobScanTarget{resource: resource, ownerKey: e21cMorphOf(resource) + ":" + strconv.FormatInt(e21cModelID(resource), 10), imageRef: ref})
			}
		} else {
			scanTargets, err := E21cScanTargets(ctx, resource)
			if err != nil {
				return nil, err
			}
			for _, target := range scanTargets {
				modelRef := e21cOwnerModelRef(target.Owner)
				if modelRef == nil {
					continue
				}
				targets = append(targets, e21cJobScanTarget{
					resource: modelRef,
					ownerKey: target.Owner.MorphType + ":" + strconv.FormatInt(e21cOwnerID(target.Owner), 10),
					imageRef: target.Image,
				})
			}
		}
	}

	seen := map[string]bool{}
	result := []e21cJobScanTarget{}
	for _, target := range targets {
		if strings.TrimSpace(target.imageRef) == "" {
			continue
		}
		key := e21cTargetKey(target)
		if seen[key] {
			continue
		}
		seen[key] = true
		result = append(result, target)
	}

	return result, nil
}

func e21cApplicationJobTargets(ctx context.Context, deps Deps, application *models.Application, server *models.Server, deployment *models.ApplicationDeploymentQueue, imageRefs []string) ([]e21cJobScanTarget, error) {
	pullRequestID := int32(0)
	if deployment != nil {
		pullRequestID = deployment.PullRequestID
	}
	containers := e21cApplicationContainerImages(ctx, deps, application, server, pullRequestID)
	if deployment == nil && len(containers) > 0 {
		result := make([]e21cJobScanTarget, 0, len(containers))
		for _, container := range containers {
			id := container.id
			result = append(result, e21cJobScanTarget{resource: application, ownerKey: e21bMorphApplication + ":" + strconv.FormatInt(application.ID, 10), imageRef: container.ref, imageID: &id})
		}

		return result, nil
	}
	refs := imageRefs
	if len(refs) == 0 {
		refs = e21cApplicationImageRefs(ctx, application)
	}
	result := make([]e21cJobScanTarget, 0, len(refs))
	for _, ref := range refs {
		var imageID *string
		for _, container := range containers {
			if container.ref == ref {
				value := container.id
				imageID = &value

				break
			}
		}
		result = append(result, e21cJobScanTarget{resource: application, ownerKey: e21bMorphApplication + ":" + strconv.FormatInt(application.ID, 10), imageRef: ref, imageID: imageID})
	}

	return result, nil
}

func e21cApplicationImageRefs(ctx context.Context, application *models.Application) []string {
	rows, err := model.Query[models.ImageScan]().
		WhereEq("resource_type", e21bMorphApplication).
		WhereEq("resource_id", application.ID).
		WhereEq("status", string(models.ImageScanCompleted)).
		OrderByDesc("scanned_at").
		OrderByDesc("id").
		Get(ctx)
	if err != nil {
		return nil
	}
	refs := []string{}
	seen := map[string]bool{}
	for _, row := range rows {
		if seen[row.ImageRef] {
			continue
		}
		seen[row.ImageRef] = true
		refs = append(refs, row.ImageRef)
		if len(refs) >= E21cMaxDerivedImages {
			break
		}
	}

	return refs
}

type e21cContainerImage struct {
	id  string
	ref string
}

var e21cImageIDLine = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)

func e21cApplicationContainerImages(ctx context.Context, deps Deps, application *models.Application, server *models.Server, pullRequestID int32) []e21cContainerImage {
	if server == nil {
		return nil
	}
	script := e21cContainerIDsByOwnerScript("application", application.UUID, []string{"label=coolify.pullRequestId=" + strconv.Itoa(int(pullRequestID))}) +
		`; [ -z "$container_ids" ] || docker container inspect --format '{{.Image}} {{.Config.Image}}' $container_ids`
	output, err := deps.remote().Run(ctx, server, []string{"sh -c " + shellQuote(script)}, e21bTimeoutDefault)
	if err != nil {
		return nil
	}
	images := []e21cContainerImage{}
	seen := map[string]bool{}
	for _, line := range strings.Split(output, "\n") {
		parts := strings.Fields(strings.TrimSpace(line))
		if len(parts) == 0 || !e21cImageIDLine.MatchString(parts[0]) || seen[parts[0]] {
			continue
		}
		seen[parts[0]] = true
		ref := parts[0]
		if len(parts) > 1 && strings.TrimSpace(parts[1]) != "" {
			ref = strings.TrimSpace(parts[1])
		}
		images = append(images, e21cContainerImage{id: parts[0], ref: ref})
	}

	return images
}

func e21cContainerIDsByOwnerScript(kind, uuid string, extraFilters []string) string {
	base := "docker ps -a"
	format := "--format '{{.ID}}'"
	filters := func(values []string) string {
		parts := make([]string, 0, len(values))
		for _, value := range values {
			parts = append(parts, "--filter "+shellQuote(value))
		}

		return strings.Join(parts, " ")
	}
	commands := []string{
		base + " " + filters(append([]string{"label=coolify." + kind + "Uuid=" + uuid}, extraFilters...)) + " " + format,
		base + " " + filters(append([]string{"label=coolify." + kind + "Id", "label=com.docker.compose.project=" + uuid}, extraFilters...)) + " " + format,
	}
	if kind == "application" {
		commands = append(commands, base+" "+filters(append([]string{"label=coolify.applicationId", "name=" + uuid}, extraFilters...))+" "+format)
	}
	return "container_ids=$({ " + strings.Join(commands, "; ") + "; } | sort -u)"
}

func e21cUnlinkStoppedImages(ctx context.Context, server *models.Server, application *models.Application, runningImageIDs []string) {
	if len(runningImageIDs) == 0 {
		return
	}
	latest, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("application_id", strconv.FormatInt(application.ID, 10)).
		WhereEq("pull_request_id", 0).
		WhereEq("status", string(models.DeploymentFinished)).
		Max[int64](ctx, "id")
	if err != nil || latest == 0 {
		return
	}
	query := model.Query[models.ImageScan]().
		WhereEq("resource_type", e21bMorphApplication).
		WhereEq("resource_id", application.ID).
		WhereEq("server_id", server.ID).
		WhereEq("deployment_queue_id", latest)
	if len(runningImageIDs) > 0 {
		query = query.WhereNotIn("image_id", e21cAnySlice(runningImageIDs))
	}
	_, _ = query.Update(ctx, map[string]any{"deployment_queue_id": nil})
}

// E21cMarkQueued is ScanResourceImagesJob::markQueued.
func E21cMarkQueued(ctx context.Context, deps Deps, resource any, imageRefs []string) {
	for _, owner := range e21cMarkedOwners(ctx, resource, imageRefs) {
		_ = cache.Put(ctx, ProgressCacheKey(owner), map[string]any{
			"run_id":     E21cQueuedStage,
			"stage":      E21cQueuedStage,
			"started_at": E21cNow(ctx).Format(time.RFC3339),
		}, e21bLockTTLWithoutScanners())
		_ = cache.Forget(ctx, LastErrorCacheKey(owner))
	}
}

// E21cClearQueuedMarks removes the queued marks that no scan replaced.
func E21cClearQueuedMarks(ctx context.Context, resource any, imageRefs []string) {
	for _, owner := range e21cMarkedOwners(ctx, resource, imageRefs) {
		key := ProgressCacheKey(owner)
		value, ok, _ := cache.Get[map[string]any](ctx, key)
		if !ok {
			continue
		}
		if stage, _ := value["stage"].(string); stage != E21cQueuedStage {
			continue
		}
		_ = cache.Forget(ctx, key)
		if E21cImageScanUpdatedHook != nil {
			_ = E21cImageScanUpdatedHook(ctx, e21cTeamIDOfOwnerSecurity(ctx, owner), owner.UUID, E21cQueuedStage, false)
		}
	}
}

func e21cMarkedOwners(ctx context.Context, resource any, imageRefs []string) []ScanOwner {
	if application, ok := resource.(*models.Application); ok {
		if len(imageRefs) == 0 {
			return nil
		}
		owner, err := NewScanOwner(application)
		if err != nil {
			return nil
		}

		return []ScanOwner{owner}
	}
	targets, err := E21cScanTargets(ctx, resource)
	if err != nil {
		return nil
	}
	owners := make([]ScanOwner, 0, len(targets))
	for _, target := range targets {
		modelRef := e21cOwnerModelRef(target.Owner)
		if modelRef == nil {
			continue
		}
		owner, err := NewScanOwner(modelRef)
		if err != nil {
			continue
		}
		owners = append(owners, owner)
	}

	return owners
}

// E21cImageScanUpdatedHook tells the pages that a scan progressed. The jobs
// package sets it to the broadcast event.
var E21cImageScanUpdatedHook func(ctx context.Context, teamID int64, resourceUUID, scanUUID string, final bool) error

func e21cTeamIDOfOwnerSecurity(ctx context.Context, owner ScanOwner) int64 {
	teamID, err := E21cTeamIDOf(ctx, e21cOwnerModelRefForScan(owner))
	if err != nil {
		return 0
	}

	return teamID
}

func e21cOwnerModelRefForScan(owner ScanOwner) any {
	switch owner.Type {
	case e21bMorphApplication:
		return &models.Application{ID: owner.ID}
	case e21bMorphService:
		return &models.Service{ID: owner.ID}
	case e21bMorphServiceApplication:
		return &models.ServiceApplication{ID: owner.ID}
	case e21bMorphServiceDatabase:
		return &models.ServiceDatabase{ID: owner.ID}
	}

	return nil
}

func e21cDoneTargets(ctx context.Context, jobID string) []string {
	if jobID == "" {
		return []string{}
	}
	done, ok, _ := cache.Get[[]string](ctx, "image-scan:start-done:"+jobID)
	if !ok {
		return []string{}
	}

	return done
}

func e21cRememberDoneTargets(ctx context.Context, jobID string, done []string) {
	if jobID == "" {
		return
	}
	_ = cache.Put(ctx, "image-scan:start-done:"+jobID, done, 2*time.Hour)
}

func minInt(first, second int) int {
	if first < second {
		return first
	}

	return second
}
