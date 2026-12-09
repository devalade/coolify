package imagescan

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/model"

	"app/models"
)

// Constants of ImageRescanJob.
const (
	E21cKeepLatestScans = 5
	E21cSBOMUnusedDays  = 30
	E21cMaxSBOMDeletes  = 500
)

// E21cRescanProgress is what earlier attempts of the daily rescan did.
type E21cRescanProgress struct {
	Database  bool     `json:"database"`
	Done      []string `json:"done"`
	Scanned   int      `json:"scanned"`
	Completed int      `json:"completed"`
	Errors    int      `json:"errors"`
}

// E21cRescanHooks are the steps a rescan queues for other jobs.
type E21cRescanHooks struct {
	OnHostPackages func(ctx context.Context, server *models.Server) error
}

// E21cCanRunRescan is ImageRescanJob::canRunOn.
func E21cCanRunRescan(server *models.Server) bool {
	if server == nil || server.Settings == nil {
		return false
	}

	return CanRunScanOn(server)
}

// E21cRescanServerImages is ImageRescanJob::handle. jobID keeps the progress of
// a released job.
func E21cRescanServerImages(ctx context.Context, deps Deps, server *models.Server, attempt, tries int, jobID string, hooks E21cRescanHooks) (*time.Duration, error) {
	if !E21cCanRunRescan(server) {
		return nil, nil
	}
	runID := RunIDLower(deps)
	commands, err := NewScannerCommands(server, runID)
	if err != nil {
		return nil, err
	}
	lastAttempt := attempt >= tries
	progress := e21cRescanProgress(ctx, jobID)
	if !progress.Database {
		updated, err := e21cUpdateScanDatabase(ctx, deps, server, commands)
		if err != nil {
			return nil, err
		}
		if !updated && !lastAttempt {
			delay := E21cRetryRescanLater(ctx, jobID, progress, attempt)

			return &delay, nil
		}
		progress.Database = true
	}

	listing, err := e21cRunningContainers(ctx, deps, server, commands)
	if err != nil {
		return nil, err
	}
	if listing == nil {
		E21cRecordRescanResult(ctx, server, false)
		e21cForgetRescanProgress(ctx, jobID)
		if hooks.OnHostPackages != nil {
			if err := hooks.OnHostPackages(ctx, server); err != nil {
				return nil, err
			}
		}

		return nil, nil
	}

	targets, runningRefs := e21cScanTargetsFromContainers(ctx, server, listing.containers)
	imageIDs := make([]string, 0, len(targets))
	for imageID := range targets {
		imageIDs = append(imageIDs, imageID)
	}
	sort.Strings(imageIDs)
	for _, imageID := range imageIDs {
		if e21cStringInList(imageID, progress.Done) {
			continue
		}
		scans, err := Rescan(ctx, deps, server, imageID, targets[imageID], 0, !lastAttempt)
		if err != nil {
			progress.Errors++
			deps.logger().Warn("the daily rescan of an image failed", "server", server.ID, "image_id", imageID, "error", err)

			continue
		}
		busy := true
		for index := range scans {
			if !LockWasBusy(&scans[index]) {
				busy = false

				break
			}
		}
		if !lastAttempt && len(scans) > 0 && busy {
			delay := E21cRetryRescanLater(ctx, jobID, progress, attempt)

			return &delay, nil
		}
		progress.Scanned += len(scans)
		for _, scan := range scans {
			if scan.Status == models.ImageScanCompleted {
				progress.Completed++
			}
		}
		e21cRefreshCandidatesAfterRescan(ctx, deps, scans)
		progress.Done = append(progress.Done, imageID)
	}
	succeeded := progress.Completed > 0 || (progress.Scanned == 0 && progress.Errors == 0)
	E21cRecordRescanResult(ctx, server, succeeded)
	e21cForgetRescanProgress(ctx, jobID)
	e21cRefreshCountsAfterEndedIgnores(ctx, server)
	if !listing.truncated {
		e21cCleanUpScans(ctx, deps, server, commands, targets, runningRefs)
	}
	if hooks.OnHostPackages != nil {
		if err := hooks.OnHostPackages(ctx, server); err != nil {
			return nil, err
		}
	}

	return nil, nil
}

func e21cUpdateScanDatabase(ctx context.Context, deps Deps, server *models.Server, commands *ScannerCommands) (bool, error) {
	release, acquired, err := e21bAcquireServerLock(ctx, deps, server, 0)
	if err != nil {
		return false, fmt.Errorf("acquire the scan lock of server %d: %w", server.ID, err)
	}
	if !acquired {
		return false, nil
	}
	defer release(ctx)

	output, err := deps.remote().Run(ctx, server, commands.DBUpdate(), e21cTimeoutDBUpdate)
	if err != nil {
		deps.logger().Warn("the vulnerability database update failed", "server", server.ID, "error", err)

		return true, nil
	}
	parsed := ParseScannerOutput(&output)
	if code, ok := parsed.ExitCodes["db-update"]; ok && code == 0 {
		E21cStoreScannerDetails(ctx, deps, server, commands, nil)
	}

	return true, nil
}

type e21cContainersListing struct {
	containers []e21cContainer
	truncated  bool
}

type e21cContainer struct {
	ID     string
	Ref    string
	Labels map[string]string
}

func e21cRunningContainers(ctx context.Context, deps Deps, server *models.Server, commands *ScannerCommands) (*e21cContainersListing, error) {
	output, err := deps.remote().Run(ctx, server, commands.RunningContainers(), e21bTimeoutDefault)
	if err != nil {
		return nil, nil //nolint:nilerr // the rescan records a failed day, not an error
	}
	parsed := ParseScannerOutput(&output)
	if code, ok := parsed.ExitCodes["containers"]; !ok || code != 0 {
		return nil, nil
	}
	payload := parsed.Payload
	truncated := len(payload) > OutputLimit
	if truncated {
		cut := payload[:OutputLimit]
		if index := strings.LastIndex(cut, "\n"); index >= 0 {
			payload = cut[:index]
		} else {
			payload = cut
		}
	}
	containers := []e21cContainer{}
	for _, line := range strings.Split(payload, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var row struct {
			ID     string          `json:"id"`
			Ref    string          `json:"ref"`
			Labels json.RawMessage `json:"labels"`
		}
		if json.Unmarshal([]byte(line), &row) != nil {
			continue
		}
		if !e21bImageIDPattern.MatchString(row.ID) {
			continue
		}
		labels := map[string]string{}
		if len(row.Labels) > 0 {
			var object map[string]any
			if json.Unmarshal(row.Labels, &object) == nil {
				for key, value := range object {
					if scalar, ok := value.(string); ok {
						labels[key] = scalar
					} else if value != nil {
						labels[key] = fmt.Sprintf("%v", value)
					}
				}
			} else {
				var list []any
				if json.Unmarshal(row.Labels, &list) == nil {
					for _, value := range list {
						if text, ok := value.(string); ok {
							parts := strings.SplitN(text, "=", 2)
							if len(parts) == 2 {
								labels[parts[0]] = parts[1]
							}
						}
					}
				}
			}
		}
		containers = append(containers, e21cContainer{ID: row.ID, Ref: row.Ref, Labels: labels})
	}

	return &e21cContainersListing{containers: containers, truncated: truncated}, nil
}

func e21cScanTargetsFromContainers(ctx context.Context, server *models.Server, containers []e21cContainer) (map[string][]ScanImageTarget, map[string][]string) {
	applications, services, databases := e21cServerResources(ctx, server)
	targets := map[string][]ScanImageTarget{}
	runningRefs := map[string][]string{}
	for _, container := range containers {
		if strings.EqualFold(container.Labels["com.docker.compose.oneoff"], "true") {
			continue
		}
		owner, ok := e21cContainerOwner(ctx, container.Labels, applications, services, databases)
		if !ok {
			continue
		}
		key := owner.Type + ":" + strconv.FormatInt(owner.ID, 10)
		ref := container.Ref
		if ref == "" {
			ref = container.ID
		}
		found := false
		for _, target := range targets[container.ID] {
			if target.Owner.Type == owner.Type && target.Owner.ID == owner.ID {
				found = true

				break
			}
		}
		if !found {
			targets[container.ID] = append(targets[container.ID], ScanImageTarget{Owner: owner, ImageRef: ref})
		}
		runningRefs[key] = append(runningRefs[key], container.Ref)
	}

	return targets, runningRefs
}

func e21cServerResources(ctx context.Context, server *models.Server) ([]models.Application, []models.Service, []any) {
	destinationIDs := e21cServerDestinationIDs(ctx, server)
	applications, _ := model.Query[models.Application]().WhereIn("destination_id", e21cAnySlice(destinationIDs)).Get(ctx)
	services, _ := model.Query[models.Service]().WhereEq("server_id", server.ID).Get(ctx)
	databases, _ := e21cDatabasesOfServer(ctx, server)
	kept := []models.Service{}
	for index := range services {
		if services[index].ServerID != nil && *services[index].ServerID == server.ID {
			kept = append(kept, services[index])

			continue
		}
		if services[index].DestinationID != nil && e21cInt64InList(*services[index].DestinationID, destinationIDs) {
			kept = append(kept, services[index])
		}
	}

	return applications, kept, databases
}

func e21cServerDestinationIDs(ctx context.Context, server *models.Server) []int64 {
	docker, err := model.Query[models.StandaloneDocker]().WhereEq("server_id", server.ID).Pluck[int64](ctx, "id")
	if err != nil {
		return nil
	}
	swarm, err := model.Query[models.SwarmDocker]().WhereEq("server_id", server.ID).Pluck[int64](ctx, "id")
	if err == nil {
		docker = append(docker, swarm...)
	}

	return docker
}

func e21cDatabasesOfServer(ctx context.Context, server *models.Server) ([]any, error) {
	destinationIDs := e21cServerDestinationIDs(ctx, server)
	result := []any{}
	postgres, err := model.Query[models.StandalonePostgresql]().WhereIn("destination_id", e21cAnySlice(destinationIDs)).Get(ctx)
	if err != nil {
		return nil, err
	}
	for index := range postgres {
		result = append(result, &postgres[index])
	}
	mysql, err := model.Query[models.StandaloneMysql]().WhereIn("destination_id", e21cAnySlice(destinationIDs)).Get(ctx)
	if err != nil {
		return nil, err
	}
	for index := range mysql {
		result = append(result, &mysql[index])
	}
	mariadb, err := model.Query[models.StandaloneMariadb]().WhereIn("destination_id", e21cAnySlice(destinationIDs)).Get(ctx)
	if err != nil {
		return nil, err
	}
	for index := range mariadb {
		result = append(result, &mariadb[index])
	}
	mongodb, err := model.Query[models.StandaloneMongodb]().WhereIn("destination_id", e21cAnySlice(destinationIDs)).Get(ctx)
	if err != nil {
		return nil, err
	}
	for index := range mongodb {
		result = append(result, &mongodb[index])
	}
	redis, err := model.Query[models.StandaloneRedis]().WhereIn("destination_id", e21cAnySlice(destinationIDs)).Get(ctx)
	if err != nil {
		return nil, err
	}
	for index := range redis {
		result = append(result, &redis[index])
	}
	keydb, err := model.Query[models.StandaloneKeydb]().WhereIn("destination_id", e21cAnySlice(destinationIDs)).Get(ctx)
	if err != nil {
		return nil, err
	}
	for index := range keydb {
		result = append(result, &keydb[index])
	}
	dragonfly, err := model.Query[models.StandaloneDragonfly]().WhereIn("destination_id", e21cAnySlice(destinationIDs)).Get(ctx)
	if err != nil {
		return nil, err
	}
	for index := range dragonfly {
		result = append(result, &dragonfly[index])
	}
	clickhouse, err := model.Query[models.StandaloneClickhouse]().WhereIn("destination_id", e21cAnySlice(destinationIDs)).Get(ctx)
	if err != nil {
		return nil, err
	}
	for index := range clickhouse {
		result = append(result, &clickhouse[index])
	}
	sqlite, err := model.Query[models.StandaloneSqlite]().WhereIn("destination_id", e21cAnySlice(destinationIDs)).Get(ctx)
	if err != nil {
		return nil, err
	}
	for index := range sqlite {
		result = append(result, &sqlite[index])
	}

	return result, nil
}

func e21cContainerOwner(ctx context.Context, labels map[string]string, applications []models.Application, services []models.Service, databases []any) (ScanOwner, bool) {
	switch {
	case e21cIsContainerOfType(labels, "application"):
		application := e21cResolveApplicationOwner(ctx, applications, labels)
		if application == nil {
			return ScanOwner{}, false
		}
		owner, err := NewScanOwner(application)
		if err != nil {
			return ScanOwner{}, false
		}

		return owner, true
	case e21cIsContainerOfType(labels, "service"):
		service := e21cResolveServiceOwner(services, labels)
		if service == nil {
			return ScanOwner{}, false
		}
		part := e21cResolveServicePart(service, labels)
		if part == nil {
			return ScanOwner{}, false
		}
		owner, err := NewScanOwner(part)
		if err != nil {
			return ScanOwner{}, false
		}

		return owner, true
	case e21cIsContainerOfType(labels, "database"):
		database := e21cResolveDatabaseOwner(databases, labels)
		if database == nil {
			return ScanOwner{}, false
		}
		owner, err := NewScanOwner(database)
		if err != nil {
			return ScanOwner{}, false
		}

		return owner, true
	}

	return ScanOwner{}, false
}

func e21cIsContainerOfType(labels map[string]string, kind string) bool {
	return labels["coolify."+kind+"Uuid"] != "" || labels["coolify."+kind+"Id"] != ""
}

func e21cContainerOwnerUUID(labels map[string]string, kind string) string {
	if value := labels["coolify."+kind+"Uuid"]; value != "" {
		return value
	}
	if _, ok := labels["coolify."+kind+"Id"]; !ok {
		return ""
	}
	if value := labels["com.docker.compose.project"]; value != "" {
		return value
	}

	return labels["com.docker.stack.namespace"]
}

func e21cResolveApplicationOwner(ctx context.Context, applications []models.Application, labels map[string]string) *models.Application {
	uuid := e21cContainerOwnerUUID(labels, "application")
	for index := range applications {
		if applications[index].UUID == uuid {
			return &applications[index]
		}
	}
	if uuid != "" || labels["coolify.applicationUuid"] != "" || labels["coolify.applicationId"] == "" {
		return nil
	}
	names := []string{labels["com.docker.compose.service"], labels["coolify.name"]}
	for index := range applications {
		for _, name := range names {
			if applications[index].UUID != "" && name != "" && strings.Contains(name, applications[index].UUID) {
				return &applications[index]
			}
		}
	}

	return nil
}

func e21cResolveServiceOwner(services []models.Service, labels map[string]string) *models.Service {
	uuid := e21cContainerOwnerUUID(labels, "service")
	for index := range services {
		if services[index].UUID == uuid {
			return &services[index]
		}
	}

	return nil
}

func e21cResolveServicePart(service *models.Service, labels map[string]string) any {
	subType := labels["coolify.service.subType"]
	subUUID := labels["coolify.service.subUuid"]
	parts := e21cServiceParts(service)
	if subUUID != "" {
		for _, part := range parts {
			if e21cPartUUID(part) == subUUID {
				return part
			}
		}
	}
	name := labels["com.docker.compose.service"]
	for _, part := range parts {
		if name != "" && e21cPartName(part) == name {
			return part
		}
	}
	if legacy := labels["coolify.service.subId"]; subUUID == "" && legacy != "" {
		number, _ := strconv.ParseInt(legacy, 10, 64)
		for _, part := range parts {
			if e21cPartID(part) == number {
				return part
			}
		}
	}
	_ = subType

	return nil
}

func e21cServiceParts(service *models.Service) []any {
	result := []any{}
	applications, _ := model.Query[models.ServiceApplication]().WhereEq("service_id", service.ID).Get(context.Background())
	for index := range applications {
		result = append(result, &applications[index])
	}
	databases, _ := model.Query[models.ServiceDatabase]().WhereEq("service_id", service.ID).Get(context.Background())
	for index := range databases {
		result = append(result, &databases[index])
	}

	return result
}

func e21cPartUUID(part any) string {
	switch value := part.(type) {
	case *models.ServiceApplication:
		return value.UUID
	case *models.ServiceDatabase:
		return value.UUID
	}

	return ""
}

func e21cPartName(part any) string {
	switch value := part.(type) {
	case *models.ServiceApplication:
		return value.Name
	case *models.ServiceDatabase:
		return value.Name
	}

	return ""
}

func e21cPartID(part any) int64 {
	switch value := part.(type) {
	case *models.ServiceApplication:
		return value.ID
	case *models.ServiceDatabase:
		return value.ID
	}

	return 0
}

func e21cResolveDatabaseOwner(databases []any, labels map[string]string) any {
	uuid := e21cContainerOwnerUUID(labels, "database")
	for _, database := range databases {
		if e21cDatabaseUUID(database) == uuid {
			return database
		}
	}

	return nil
}

func e21cDatabaseUUID(database any) string {
	switch value := database.(type) {
	case *models.StandalonePostgresql:
		return value.UUID
	case *models.StandaloneMysql:
		return value.UUID
	case *models.StandaloneMariadb:
		return value.UUID
	case *models.StandaloneMongodb:
		return value.UUID
	case *models.StandaloneRedis:
		return value.UUID
	case *models.StandaloneKeydb:
		return value.UUID
	case *models.StandaloneDragonfly:
		return value.UUID
	case *models.StandaloneClickhouse:
		return value.UUID
	case *models.StandaloneSqlite:
		return value.UUID
	}

	return ""
}

func e21cRefreshCandidatesAfterRescan(ctx context.Context, deps Deps, scans []models.ImageScan) {
	for index := range scans {
		scan := &scans[index]
		if !ShouldRefresh(ctx, *scan) {
			continue
		}
		if CandidatesQueued(ctx, scan) {
			continue
		}
		_ = MarkCandidatesQueued(ctx, scan, time.Hour)
		err := RefreshCandidates(ctx, deps, scan.ID, 0, true)
		var busy *ScanLockBusy
		if errors.As(err, &busy) {
			if deps.QueueCandidates != nil {
				_ = deps.QueueCandidates(ctx, scan)
			}
		}
		ForgetCandidatesQueued(ctx, scan)
	}
}

func e21cRefreshCountsAfterEndedIgnores(ctx context.Context, server *models.Server) {
	signalLimit := E21cNow(ctx).AddDate(0, 0, -E21cExploitSignalIgnoreDays)
	rows, err := model.Query[models.ImageScanIgnore]().WhereEq("team_id", server.TeamID).Get(ctx)
	if err != nil {
		return
	}
	ended := []models.ImageScanIgnore{}
	recent := E21cNow(ctx).AddDate(0, 0, -2)
	for _, row := range rows {
		if row.ExpiresAt != nil && !row.ExpiresAt.After(E21cNow(ctx)) && row.ExpiresAt.After(recent) {
			ended = append(ended, row)

			continue
		}
		if row.CreatedAt != nil && !row.CreatedAt.After(signalLimit) && row.CreatedAt.After(signalLimit.AddDate(0, 0, -2)) {
			if row.ExpiresAt == nil || row.ExpiresAt.After(recent) {
				ended = append(ended, row)
			}
		}
	}
	if len(ended) == 0 {
		return
	}
	added, err := cache.Add(ctx, "image-scan:ended-ignores:"+strconv.FormatInt(server.TeamID, 10)+":"+E21cNow(ctx).Format("2006-01-02"), true, 24*time.Hour)
	if err != nil || !added {
		return
	}
	teamWide := false
	for _, ignore := range ended {
		if ignore.ResourceID == nil || ignore.ResourceType == nil {
			teamWide = true

			break
		}
	}
	if teamWide {
		if E21cRefreshImageScanSummariesHook != nil {
			_ = E21cRefreshImageScanSummariesHook(ctx, server.TeamID)
		}

		return
	}
	seen := map[string]bool{}
	for _, ignore := range ended {
		if ignore.ResourceType == nil || ignore.ResourceID == nil {
			continue
		}
		key := *ignore.ResourceType + ":" + strconv.FormatInt(*ignore.ResourceID, 10)
		if seen[key] {
			continue
		}
		seen[key] = true
		owner, err := E21cLoadOwner(ctx, *ignore.ResourceType, *ignore.ResourceID)
		if err != nil {
			continue
		}
		scans, err := E21cCurrentFor(ctx, owner)
		if err != nil {
			continue
		}
		_ = E21cRefreshSummaries(ctx, scans)
	}
}

// E21cRefreshImageScanSummariesHook queues RefreshImageScanSummariesJob for a
// team-wide ignore that ended.
var E21cRefreshImageScanSummariesHook func(ctx context.Context, teamID int64) error

func e21cCleanUpScans(ctx context.Context, deps Deps, server *models.Server, commands *ScannerCommands, targets map[string][]ScanImageTarget, runningRefs map[string][]string) {
	release, acquired, err := e21bAcquireServerLock(ctx, deps, server, 0)
	if err != nil || !acquired {
		return
	}
	defer release(ctx)

	e21cApplyRetention(ctx, server, targets, runningRefs)
	e21cDeleteUnusedSBOMs(ctx, deps, server, commands)
}

func e21cApplyRetention(ctx context.Context, server *models.Server, targets map[string][]ScanImageTarget, runningRefs map[string][]string) {
	running := map[string]bool{}
	for imageID, entries := range targets {
		for _, target := range entries {
			running[target.Owner.Type+":"+strconv.FormatInt(target.Owner.ID, 10)+":"+imageID] = true
		}
	}
	groups, err := model.Query[models.ImageScan]().WhereEq("server_id", server.ID).Get(ctx)
	if err != nil {
		return
	}
	type groupKey struct {
		resourceType string
		resourceID   int64
	}
	keys := []groupKey{}
	seen := map[groupKey]bool{}
	for _, row := range groups {
		key := groupKey{row.ResourceType, row.ResourceID}
		if !seen[key] {
			seen[key] = true
			keys = append(keys, key)
		}
	}
	for _, key := range keys {
		scans, err := model.Query[models.ImageScan]().
			WhereEq("server_id", server.ID).
			WhereEq("resource_type", key.resourceType).
			WhereEq("resource_id", key.resourceID).
			OrderByRaw("coalesce(scanned_at, updated_at) desc").
			OrderByDesc("id").
			Get(ctx)
		if err != nil {
			continue
		}
		application := (*models.Application)(nil)
		if key.resourceType == e21bMorphApplication {
			if row, err := model.Find[models.Application](ctx, key.resourceID); err == nil {
				application = &row
			}
		}
		rollbackDeployments := []int64{}
		rollbackRefs := []string{}
		previews := []int32{}
		if application != nil {
			rollbackDeployments, rollbackRefs = e21cRollbackList(ctx, server, application, runningRefs[key.resourceType+":"+strconv.FormatInt(key.resourceID, 10)])
			previews = e21cExistingPreviews(ctx, application.ID)
		}
		deletes := []int64{}
		for index, scan := range scans {
			pullRequestID := e21cPreviewPullRequestID(&scan, application)
			previewGone := pullRequestID != nil && !e21cInt32InList(*pullRequestID, previews)
			isRunning := running[scan.ResourceType+":"+strconv.FormatInt(scan.ResourceID, 10)+":"+scan.ImageID]
			keep := index < E21cKeepLatestScans
			if scan.DeploymentQueueID != nil && e21cInt64InList(*scan.DeploymentQueueID, rollbackDeployments) {
				keep = true
			}
			if e21cStringInList(scan.ImageRef, rollbackRefs) {
				keep = true
			}
			if !isRunning && (previewGone || !keep) {
				deletes = append(deletes, scan.ID)
			}
		}
		if len(deletes) > 0 {
			_, _ = model.Query[models.ImageScan]().WhereEq("server_id", server.ID).WhereIn("id", e21cAnySlice(deletes)).Delete(ctx)
		}
	}
}

func e21cRollbackList(ctx context.Context, server *models.Server, application *models.Application, runningRefs []string) ([]int64, []string) {
	keep := 0
	if server.Settings == nil || !server.Settings.DisableApplicationImageRetention {
		if application.Settings != nil {
			keep = int(application.Settings.DockerImagesToKeep)
		} else {
			keep = 2
		}
		if keep < 0 {
			keep = 0
		}
	}
	if keep == 0 {
		return nil, nil
	}
	deployments, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("application_id", strconv.FormatInt(application.ID, 10)).
		WhereEq("pull_request_id", 0).
		WhereEq("status", string(models.DeploymentFinished)).
		OrderByDesc("created_at").
		OrderByDesc("id").
		Get(ctx)
	if err != nil {
		return nil, nil
	}
	repository := application.UUID
	if application.DockerRegistryImageName != nil && *application.DockerRegistryImageName != "" {
		repository = *application.DockerRegistryImageName
	}
	commits := []string{}
	commitSet := map[string]bool{}
	for _, deployment := range deployments {
		commit := strings.TrimSpace(deployment.Commit)
		if commit == "" || commitSet[commit] {
			continue
		}
		tag := commit
		if len(tag) > 128 {
			tag = tag[:128]
		}
		ref := repository + ":" + tag
		if e21cStringInList(ref, runningRefs) {
			continue
		}
		commitSet[commit] = true
		commits = append(commits, commit)
		if len(commits) >= keep {
			break
		}
	}
	ids := []int64{}
	refs := []string{}
	for _, deployment := range deployments {
		for _, commit := range commits {
			if deployment.Commit == commit {
				ids = append(ids, deployment.ID)
				tag := commit
				if len(tag) > 128 {
					tag = tag[:128]
				}
				if !e21cStringInList(repository+":"+tag, refs) {
					refs = append(refs, repository+":"+tag)
				}

				break
			}
		}
	}

	return ids, refs
}

func e21cExistingPreviews(ctx context.Context, applicationID int64) []int32 {
	rows, err := model.Query[models.ApplicationPreview]().WhereEq("application_id", applicationID).Get(ctx)
	if err != nil {
		return nil
	}
	result := make([]int32, 0, len(rows))
	for _, row := range rows {
		result = append(result, row.PullRequestID)
	}

	return result
}

var e21cPreviewTagPattern = regexp.MustCompile(`:pr-([0-9]+)-`)

func e21cPreviewPullRequestID(scan *models.ImageScan, application *models.Application) *int32 {
	if application == nil {
		return nil
	}
	if scan.DeploymentQueue != nil && scan.DeploymentQueue.PullRequestID > 0 {
		value := scan.DeploymentQueue.PullRequestID

		return &value
	}
	repository := application.UUID
	if application.DockerRegistryImageName != nil && *application.DockerRegistryImageName != "" {
		repository = *application.DockerRegistryImageName
	}
	pattern := regexp.MustCompile("^" + regexp.QuoteMeta(repository) + `:pr-([0-9]+)-`)
	match := pattern.FindStringSubmatch(scan.ImageRef)
	if len(match) == 2 {
		number, _ := strconv.Atoi(match[1])
		value := int32(number)

		return &value
	}
	_ = e21cPreviewTagPattern

	return nil
}

func e21cDeleteUnusedSBOMs(ctx context.Context, deps Deps, server *models.Server, commands *ScannerCommands) {
	sboms, err := model.Query[models.ImageSbom]().
		WhereEq("server_id", server.ID).
		WhereLt("last_used_at", E21cNow(ctx).AddDate(0, 0, -E21cSBOMUnusedDays)).
		OrderBy("id").
		Limit(E21cMaxSBOMDeletes).
		Get(ctx)
	if err != nil || len(sboms) == 0 {
		return
	}
	ids := []string{}
	for _, sbom := range sboms {
		if !e21bImageIDPattern.MatchString(sbom.ImageID) {
			continue
		}
		used, err := model.Query[models.ImageScan]().WhereEq("image_sbom_id", sbom.ID).Exists(ctx)
		if err != nil || used {
			continue
		}
		ids = append(ids, sbom.ImageID)
	}
	if len(ids) == 0 {
		return
	}
	command, err := commands.DeleteSBOMs(ids)
	if err != nil {
		return
	}
	output, err := deps.remote().Run(ctx, server, command, e21bTimeoutDefault)
	if err != nil {
		return
	}
	parsed := ParseScannerOutput(&output)
	if code, ok := parsed.ExitCodes["sbom-delete"]; !ok || code != 0 {
		return
	}
	for _, id := range ids {
		row, err := model.Query[models.ImageSbom]().WhereEq("server_id", server.ID).WhereEq("image_id", id).First(ctx)
		if err != nil {
			continue
		}
		used, err := model.Query[models.ImageScan]().WhereEq("image_sbom_id", row.ID).Exists(ctx)
		if err != nil || used {
			continue
		}
		_, _ = model.Query[models.ImageSbom]().WhereEq("id", row.ID).Delete(ctx)
	}
}

// E21cRecordRescanResult is ImageRescanJob::recordRescanResult.
func E21cRecordRescanResult(ctx context.Context, server *models.Server, succeeded bool) {
	key := e21cFailuresCacheKey(server)
	if succeeded {
		_ = cache.Forget(ctx, key)

		return
	}
	state, ok, _ := cache.Get[map[string]any](ctx, key)
	today := E21cNow(ctx).Format("2006-01-02")
	last := ""
	if ok {
		last, _ = state["last"].(string)
	}
	var next map[string]any
	switch {
	case !ok:
		next = map[string]any{"days": float64(1), "last": today, "notified": false}
	case last == today:
		next = state
	case last == E21cNow(ctx).AddDate(0, 0, -1).Format("2006-01-02"):
		days := int64(0)
		if value, ok := state["days"].(float64); ok {
			days = int64(value)
		}
		next = map[string]any{"days": float64(days + 1), "last": today, "notified": state["notified"]}
	default:
		next = map[string]any{"days": float64(1), "last": today, "notified": false}
	}
	_ = cache.Put(ctx, key, next, e21cFailureCacheLife)
}

// E21cFailedRescanDays is ImageRescanJob::failedDays.
func E21cFailedRescanDays(ctx context.Context, server *models.Server) int {
	state, ok, _ := cache.Get[map[string]any](ctx, e21cFailuresCacheKey(server))
	if !ok {
		return 0
	}
	if value, ok := state["days"].(float64); ok {
		return int(value)
	}

	return 0
}

// E21cRescanFailureNotified is ImageRescanJob::isFailureNotified.
func E21cRescanFailureNotified(ctx context.Context, server *models.Server) bool {
	state, ok, _ := cache.Get[map[string]any](ctx, e21cFailuresCacheKey(server))
	if !ok {
		return false
	}
	value, _ := state["notified"].(bool)

	return value
}

// E21cMarkRescanFailureNotified is ImageRescanJob::markFailureNotified.
func E21cMarkRescanFailureNotified(ctx context.Context, server *models.Server) {
	state, ok, _ := cache.Get[map[string]any](ctx, e21cFailuresCacheKey(server))
	if !ok {
		return
	}
	state["notified"] = true
	_ = cache.Put(ctx, e21cFailuresCacheKey(server), state, e21cFailureCacheLife)
}

func e21cFailuresCacheKey(server *models.Server) string {
	return "image-rescan:failures:" + strconv.FormatInt(server.ID, 10)
}

func e21cRescanProgress(ctx context.Context, jobID string) E21cRescanProgress {
	progress := E21cRescanProgress{Done: []string{}}
	if jobID == "" {
		return progress
	}
	stored, ok, _ := cache.Get[E21cRescanProgress](ctx, "image-rescan:progress:"+jobID)
	if ok {
		progress = stored
		if progress.Done == nil {
			progress.Done = []string{}
		}
	}

	return progress
}

// E21cRetryRescanLater stores the progress and returns the wait before the next
// attempt.
func E21cRetryRescanLater(ctx context.Context, jobID string, progress E21cRescanProgress, attempt int) time.Duration {
	if jobID != "" {
		_ = cache.Put(ctx, "image-rescan:progress:"+jobID, progress, 12*time.Hour)
	}

	return E21cLockRetryDelay(attempt)
}

func e21cForgetRescanProgress(ctx context.Context, jobID string) {
	if jobID != "" {
		_ = cache.Forget(ctx, "image-rescan:progress:"+jobID)
	}
}

func e21cInt64InList(value int64, values []int64) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}

	return false
}

func e21cInt32InList(value int32, values []int32) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}

	return false
}
