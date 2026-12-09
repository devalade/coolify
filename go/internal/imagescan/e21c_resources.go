package imagescan

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"go.laravel.com/model"

	"app/models"
)

// E21cCurrentFor is ResourceScans::currentFor: the completed scan of the latest
// deployment that is not a preview, else the latest scan without a deployment,
// with the other images that deployment scanned.
func E21cCurrentFor(ctx context.Context, owner E21dOwner) ([]models.ImageScan, error) {
	deploymentIDs, err := model.Query[models.ApplicationDeploymentQueue]().WhereEq("pull_request_id", 0).Pluck[int64](ctx, "id")
	if err != nil {
		return nil, fmt.Errorf("load the deployments of %s %d: %w", owner.MorphType, e21cOwnerID(owner), err)
	}
	base := model.Query[models.ImageScan]().
		WhereEq("resource_type", owner.MorphType).
		WhereEq("resource_id", e21cOwnerID(owner)).
		WhereEq("status", string(models.ImageScanCompleted)).
		WhereGroup(func(q *model.Builder[models.ImageScan]) *model.Builder[models.ImageScan] {
			return q.WhereNull("deployment_queue_id").OrWhereGroup(func(q *model.Builder[models.ImageScan]) *model.Builder[models.ImageScan] {
				return q.WhereIn("deployment_queue_id", e21cAnySlice(deploymentIDs))
			})
		}).
		OrderByRaw(`case when deployment_queue_id is null then 1
			when (select status from application_deployment_queues where application_deployment_queues.id = image_scans.deployment_queue_id) = ? then 0
			else 2 end`, string(models.DeploymentFinished)).
		OrderByDesc("deployment_queue_id").
		OrderByDesc("scanned_at").
		OrderByDesc("id")

	rows, err := base.Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the current scans of %s %d: %w", owner.MorphType, e21cOwnerID(owner), err)
	}
	if len(rows) == 0 {
		return []models.ImageScan{}, nil
	}
	latest := rows[0]
	if latest.DeploymentQueueID == nil {
		return []models.ImageScan{latest}, nil
	}
	current := make([]models.ImageScan, 0, len(rows))
	for _, row := range rows {
		if row.DeploymentQueueID != nil && *row.DeploymentQueueID == *latest.DeploymentQueueID {
			current = append(current, row)
		}
	}

	return current, nil
}

// E21cCurrentForTeam is ResourceScans::currentForTeam.
func E21cCurrentForTeam(ctx context.Context, teamID int64) ([]models.ImageScan, error) {
	serverIDs, err := model.Query[models.Server]().WhereEq("team_id", teamID).Pluck[int64](ctx, "id")
	if err != nil {
		return nil, fmt.Errorf("load the servers of team %d: %w", teamID, err)
	}
	rows, err := model.Query[models.ImageScan]().
		WhereIn("server_id", e21cAnySlice(serverIDs)).
		Distinct().
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the scanned resources of team %d: %w", teamID, err)
	}
	seen := map[string]bool{}
	scans := []models.ImageScan{}
	for _, row := range rows {
		key := row.ResourceType + ":" + strconv.FormatInt(row.ResourceID, 10)
		if seen[key] {
			continue
		}
		seen[key] = true
		owner, err := E21cLoadOwner(ctx, row.ResourceType, row.ResourceID)
		if err != nil {
			continue
		}
		environmentID, err := e21cOwnerEnvironmentID(ctx, owner)
		if err != nil || environmentID == 0 {
			continue
		}
		ownerTeam, err := E21cTeamIDOfEnvironment(ctx, environmentID)
		if err != nil || ownerTeam != teamID {
			continue
		}
		current, err := E21cCurrentFor(ctx, owner)
		if err != nil {
			return nil, err
		}
		scans = append(scans, current...)
	}

	return scans, nil
}

// E21cRefreshSummaries is ResourceScans::refreshSummaries.
func E21cRefreshSummaries(ctx context.Context, scans []models.ImageScan) error {
	for index := range scans {
		scan := &scans[index]
		owner, err := E21cLoadOwner(ctx, scan.ResourceType, scan.ResourceID)
		if err != nil {
			continue
		}
		rules, err := E21cRulesFor(ctx, owner)
		if err != nil {
			return err
		}
		summary := map[string]any{}
		if scan.Summary != nil {
			for key, value := range scan.Summary.V {
				summary[key] = value
			}
		}
		eol, _ := summary["eol_distro"].(map[string]any)
		truncated, _ := summary["truncated"].(bool)
		if scan.Summary == nil {
			scan.Summary = e21bJSONMap(summary)
		}
		scan.Summary.V = E21dSummaryFor(E21dFindings(scan), rules.Ignores, e21dEOLFromMap(eol), truncated)
		E21dStoreSecurityStatus(scan, owner, rules, E21cNow(ctx))
		if err := model.Save(ctx, scan); err != nil {
			return fmt.Errorf("save the summary of scan %d: %w", scan.ID, err)
		}
	}

	return nil
}

func e21dEOLFromMap(value map[string]any) *E21dEOL {
	if value == nil {
		return nil
	}
	name, _ := value["name"].(string)
	version, _ := value["version"].(string)
	if name == "" && version == "" {
		return nil
	}

	return &E21dEOL{Name: name, Version: version}
}

// E21cScanTargets is ResourceScans::scanTargets: each scanned owner of a
// resource with the image it runs.
func E21cScanTargets(ctx context.Context, resource any) ([]E21cScanTarget, error) {
	owners, err := E21cOwnersOf(ctx, resource)
	if err != nil {
		return nil, err
	}
	targets := make([]E21cScanTarget, 0, len(owners))
	for _, owner := range owners {
		if !E21cIsScanTarget(owner) {
			continue
		}
		targets = append(targets, E21cScanTarget{Owner: owner, Image: E21cConfiguredImage(owner)})
	}

	return targets, nil
}

// E21cScanTarget is one image with the resource its result belongs to.
type E21cScanTarget struct {
	Owner E21dOwner
	Image string
}

// E21cOwnersOf is ResourceScans::owners: the applications and databases of a
// service, else the resource itself.
func E21cOwnersOf(ctx context.Context, resource any) ([]E21dOwner, error) {
	service, ok := resource.(*models.Service)
	if !ok {
		owner, err := E21cOwnerOf(ctx, resource)
		if err != nil {
			return nil, err
		}

		return []E21dOwner{owner}, nil
	}
	applications, err := model.Query[models.ServiceApplication]().WhereEq("service_id", service.ID).OrderBy("id").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the applications of service %d: %w", service.ID, err)
	}
	databases, err := model.Query[models.ServiceDatabase]().WhereEq("service_id", service.ID).OrderBy("id").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the databases of service %d: %w", service.ID, err)
	}
	owners := make([]E21dOwner, 0, len(applications)+len(databases))
	for index := range applications {
		owner, err := E21cOwnerOf(ctx, &applications[index])
		if err != nil {
			return nil, err
		}
		owners = append(owners, owner)
	}
	for index := range databases {
		owner, err := E21cOwnerOf(ctx, &databases[index])
		if err != nil {
			return nil, err
		}
		owners = append(owners, owner)
	}

	return owners, nil
}

// E21cIsScanTarget is ResourceScans::isScanTarget.
func E21cIsScanTarget(owner E21dOwner) bool {
	return !owner.ExcludedFromStatus && strings.TrimSpace(owner.Image) != "" && !owner.IsService()
}

// E21cConfiguredImage is ResourceScans::configuredImage.
func E21cConfiguredImage(owner E21dOwner) string {
	image := strings.TrimSpace(owner.Image)
	if !E21dHasComposeVariable(image) || !owner.IsServiceMember() || owner.Environment == nil {
		return image
	}
	values := map[string]string{}
	for _, key := range E21dComposeImageKeys(image) {
		if value, ok := owner.Environment[key]; ok {
			values[key] = value
		}
	}
	if resolved, ok := E21dInterpolateComposeImage(image, values); ok {
		return resolved
	}

	return image
}

// E21cComposeServiceNames is ResourceScans::composeServiceNames.
func E21cComposeServiceNames(owner E21dOwner) map[string]string {
	result := map[string]string{}
	if !owner.IsCompose() {
		return result
	}
	for service, image := range E21cComposeImages(owner) {
		name := ImageName(image)
		if _, exists := result[name]; !exists {
			result[name] = service
		}
	}

	return result
}

// E21cComposeImages is ResourceScans::composeImages for a loaded owner.
func E21cComposeImages(owner E21dOwner) map[string]string {
	compose, err := e21bParseCompose(owner.ComposeYAML)
	if err != nil {
		return map[string]string{}
	}
	images := map[string]string{}
	for service, definition := range e21bComposeServices(compose) {
		image := e21bMapString(definition, "image")
		if strings.TrimSpace(image) != "" {
			images[service] = image
		}
	}

	return E21dResolveComposeImages(owner, images)
}

// E21cResolveComposeImages is ResourceScans::resolveComposeImages: each
// variable in an image gets the environment variable of the application, else
// its default. A preview takes its preview variable first.
func E21cResolveComposeImages(ctx context.Context, application *models.Application, images map[string]string, preview bool) (map[string]string, error) {
	values := e21cEnvironmentValues(ctx, e21bMorphApplication, application.ID, false)
	if preview {
		for key, value := range e21cEnvironmentValues(ctx, e21bMorphApplication, application.ID, true) {
			values[key] = value
		}
	}
	resolved := map[string]string{}
	for name, image := range images {
		ref, ok := E21dInterpolateComposeImage(image, values)
		ref = strings.TrimSpace(ref)
		if !ok || ref == "" || E21dHasComposeVariable(ref) {
			continue
		}
		resolved[name] = ref
	}

	return resolved, nil
}

// E21cUncheckedComposeImages is ResourceScans::uncheckedComposeImages.
func E21cUncheckedComposeImages(ctx context.Context, owner E21dOwner, current []models.ImageScan) (int, error) {
	refs, err := E21cUncheckedComposeRefs(ctx, owner, current)
	if err != nil {
		return 0, err
	}

	return len(refs), nil
}

// E21cUncheckedComposeRef is one Compose image without a completed result.
type E21cUncheckedComposeRef struct {
	Name string
	Ref  string
}

// E21cUncheckedComposeRefs is ResourceScans::uncheckedComposeRefs.
func E21cUncheckedComposeRefs(ctx context.Context, owner E21dOwner, current []models.ImageScan) ([]E21cUncheckedComposeRef, error) {
	if !owner.IsCompose() {
		return []E21cUncheckedComposeRef{}, nil
	}
	var deploymentID *int64
	if len(current) > 0 {
		deploymentID = current[0].DeploymentQueueID
	}
	rows := current
	if deploymentID != nil {
		loaded, err := model.Query[models.ImageScan]().
			WhereEq("resource_type", e21bMorphApplication).
			WhereEq("resource_id", e21cOwnerID(owner)).
			WhereEq("deployment_queue_id", *deploymentID).
			Get(ctx)
		if err != nil {
			return nil, fmt.Errorf("load the deployment scans of %s %d: %w", owner.MorphType, e21cOwnerID(owner), err)
		}
		rows = loaded
	}
	images := E21cComposeImages(owner)
	serviceOf := E21cComposeServiceNames(owner)
	unchecked := []E21cUncheckedComposeRef{}
	if deploymentID != nil {
		for _, row := range rows {
			if row.Status == models.ImageScanCompleted {
				continue
			}
			name := serviceOf[ImageName(row.ImageRef)]
			unchecked = append(unchecked, E21cUncheckedComposeRef{Name: name, Ref: row.ImageRef})
		}
	}
	rowNames := map[string]bool{}
	for _, row := range rows {
		rowNames[ImageName(row.ImageRef)] = true
	}
	for name, ref := range serviceOf {
		if !rowNames[name] {
			unchecked = append(unchecked, E21cUncheckedComposeRef{Name: ref, Ref: strings.TrimSpace(images[ref])})
		}
	}

	return unchecked, nil
}

// E21cComposeServiceRefs is the unfiltered Compose image list of an
// application, for "Scan now" after a start.
func E21cComposeServiceRefs(ctx context.Context, application *models.Application) ([]string, error) {
	owner, err := E21cOwnerOf(ctx, application)
	if err != nil {
		return nil, err
	}
	images := E21cComposeImages(owner)
	refs := make([]string, 0, len(images))
	for _, image := range images {
		refs = append(refs, image)
	}

	return refs, nil
}

// E21cApplicationImageRef is ResourceScans::currentImageRef.
func E21cApplicationImageRef(ctx context.Context, application *models.Application) *string {
	var ref *string
	switch application.BuildPack {
	case models.BuildPackDockerCompose:
		return nil
	case models.BuildPackDockerImage:
		ref = e21cDockerImageRef(application)
	default:
		if application.Dockerfile != nil && strings.TrimSpace(*application.Dockerfile) != "" {
			name := application.UUID
			if application.DockerRegistryImageName != nil && *application.DockerRegistryImageName != "" {
				name = *application.DockerRegistryImageName
			}
			value := name + ":latest"
			ref = &value
		} else if commit := e21cLatestStartedDeployment(ctx, application.ID); commit != nil {
			name := application.UUID
			if application.DockerRegistryImageName != nil && *application.DockerRegistryImageName != "" {
				name = *application.DockerRegistryImageName
			}
			tag := *commit
			if len(tag) > 128 {
				tag = tag[:128]
			}
			value := name + ":" + tag
			ref = &value
		}
	}
	if ref == nil {
		return nil
	}
	if _, err := ParseImageRef(*ref); err != nil {
		return nil
	}

	return ref
}

func e21cDockerImageRef(application *models.Application) *string {
	name := ""
	if application.DockerRegistryImageName != nil {
		name = strings.TrimSpace(*application.DockerRegistryImageName)
	}
	if name == "" {
		return nil
	}
	tag := "latest"
	if application.DockerRegistryImageTag != nil && strings.TrimSpace(*application.DockerRegistryImageTag) != "" {
		tag = strings.TrimSpace(*application.DockerRegistryImageTag)
	}
	if strings.HasPrefix(tag, "sha256-") {
		value := name + "@sha256:" + strings.TrimPrefix(tag, "sha256-")

		return &value
	}
	value := name + ":" + tag

	return &value
}

// E21cLatestFinishedDeployment is the latest finished deployment of an
// application that is not a preview.
func E21cLatestFinishedDeployment(ctx context.Context, applicationID int64) (*models.ApplicationDeploymentQueue, error) {
	row, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("application_id", strconv.FormatInt(applicationID, 10)).
		WhereEq("pull_request_id", 0).
		WhereEq("status", string(models.DeploymentFinished)).
		OrderByDesc("id").
		First(ctx)
	if err != nil {
		if e21bIsNotFound(err) {
			return nil, nil
		}

		return nil, fmt.Errorf("load the latest deployment of application %d: %w", applicationID, err)
	}

	return &row, nil
}

// E21cIsPreviewDeployment reports whether a deployment is a preview.
func E21cIsPreviewDeployment(ctx context.Context, deploymentID int64) (bool, error) {
	value, err := model.Query[models.ApplicationDeploymentQueue]().WhereEq("id", deploymentID).Value[int64](ctx, "pull_request_id")
	if err != nil {
		if e21bIsNotFound(err) {
			return false, nil
		}

		return false, fmt.Errorf("load deployment %d: %w", deploymentID, err)
	}

	return value != 0, nil
}

// E21cDeploymentRunning reports a queued or running deployment of the
// application that is not a preview.
func E21cDeploymentRunning(ctx context.Context, applicationID int64) (bool, error) {
	return model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("application_id", strconv.FormatInt(applicationID, 10)).
		WhereEq("pull_request_id", 0).
		WhereIn("status", []any{string(models.DeploymentQueued), string(models.DeploymentInProgress)}).
		Exists(ctx)
}
