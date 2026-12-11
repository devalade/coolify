package imagescan

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/cache"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.yaml.in/yaml/v3"

	"app/models"
)

// ImageUpdateRefused is the error of a security update that Coolify cannot
// apply.
type ImageUpdateRefused struct{ Message string }

func (e *ImageUpdateRefused) Error() string { return e.Message }

// ErrCoolifyOwnResource is the 403 of an image update of a resource with the
// key 0, which is Coolify itself, as the AuthorizationException of PHP.
var ErrCoolifyOwnResource = auth.Deny("Coolify does not change the images of its own resources.")

const e21bNoComposeService = "No service of the compose file runs this image in a way Coolify can change. Change the version in the compose file."

// ImageUpdateDeps are the actions that UpdateResourceImage calls. A nil field
// refuses the update with an error, so a golden or unit test runs the
// configuration changes without the deployment engines.
type ImageUpdateDeps struct {
	// Deploy queues a deployment of an application and returns its status
	// (queued, skipped, ...) and message.
	Deploy func(ctx context.Context, application *models.Application) (string, string, error)
	// RestartDatabase restarts a standalone database. A non-nil error is a
	// failure; a non-empty message is a refusal.
	// restore is what puts the old image back. A caller that queues the
	// restart hands it to the job, which applies it when the restart fails to
	// start, as the inline run of PHP does.
	RestartDatabase func(ctx context.Context, database any, restore *ImageRestore) (string, error)
	RestartService  func(ctx context.Context, service *models.Service, restore *ImageRestore) error
	// StartRunning reports whether a start of the service is still running.
	StartRunning func(ctx context.Context, serviceUUID string) bool
	// Authorize checks that the user may update the resource.
	Authorize func(ctx context.Context, target any, user *models.User) error
	Audit     func(ctx context.Context, values map[string]any) error
	Now       func() time.Time
}

func (d ImageUpdateDeps) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}

	return time.Now().UTC()
}

func (d ImageUpdateDeps) deploy(ctx context.Context, application *models.Application) (string, string, error) {
	if d.Deploy == nil {
		return "skipped", "The deploy could not be queued.", errors.New("no deploy engine")
	}

	return d.Deploy(ctx, application)
}

func (d ImageUpdateDeps) restartDatabase(ctx context.Context, database any, restore *ImageRestore) (string, error) {
	if d.RestartDatabase == nil {
		return "", errors.New("no database start engine")
	}

	return d.RestartDatabase(ctx, database, restore)
}

func (d ImageUpdateDeps) restartService(ctx context.Context, service *models.Service, restore *ImageRestore) error {
	if d.RestartService == nil {
		return errors.New("no service start engine")
	}

	return d.RestartService(ctx, service, restore)
}

// ImageChange is one image change: the owner, the scanned image, the new tag,
// and for a newer build of the same tag its digest.
type e21bImageChange struct {
	owner   ScanOwner
	old     string
	tag     string
	sameTag bool
	digest  *string
}

// ImageUpdatePart is one image of a merged service update.
type ImageUpdatePart struct {
	Owner any
	Ref   string
}

// UpdateResourceImage switches a resource to a candidate image that fixes
// vulnerabilities. Only a better candidate of the resource's current scan is
// accepted. A major version is never accepted.
func UpdateResourceImage(ctx context.Context, deps ImageUpdateDeps, resource any, newRef string, user *models.User) error {
	service, _ := e21bServiceOf(ctx, resource)
	target := resource
	if service != nil {
		target = service
	}
	if err := e21bAuthorizeImageUpdate(ctx, deps, target, resource, user); err != nil {
		return err
	}

	owner, err := NewScanOwner(resource)
	if err != nil {
		return &ImageUpdateRefused{Message: "Coolify cannot update the image of this resource."}
	}
	if owner.HasApplication && owner.BuildPack != models.BuildPackDockerImage && owner.BuildPack != models.BuildPackDockerCompose {
		return &ImageUpdateRefused{Message: "Coolify builds the image of this app, so there is no image to update."}
	}
	if !owner.HasApplication && service == nil && !e21bIsStandaloneDatabase(owner.Type) {
		return &ImageUpdateRefused{Message: "Coolify cannot update the image of this resource."}
	}

	owners := []ScanOwner{owner}
	if service != nil && e21bIsServiceType(owner.Type) {
		owners, err = e21bServiceOwners(ctx, service)
		if err != nil {
			return err
		}
	}
	foundOwner, scan, candidate, err := e21bUpdateCandidate(ctx, owners, newRef)
	if err != nil {
		return err
	}
	change, err := e21bChangeFor(foundOwner, scan, candidate, newRef)
	if err != nil {
		return err
	}
	oldRef := scan.ImageRef

	var updated []string
	switch {
	case service != nil:
		updated, err = e21bUpdateServiceImages(ctx, deps, service, []e21bImageChange{change})
	case foundOwner.HasApplication && foundOwner.BuildPack == models.BuildPackDockerCompose:
		updated, err = e21bUpdateComposeApplication(ctx, deps, foundOwner, []e21bImageChange{change})
	case foundOwner.HasApplication:
		updated, err = e21bUpdateApplicationImage(ctx, deps, foundOwner, change)
	default:
		updated, err = e21bUpdateDatabaseImage(ctx, deps, foundOwner, change)
	}
	if err != nil {
		return err
	}

	return e21bAuditImageUpdate(ctx, deps, foundOwner, user, updated, []map[string]any{{"old_ref": oldRef, "new_ref": newRef, "kind": candidate["kind"]}})
}

// UpdateResourceImageParts updates several images of one service in one change
// and one restart.
func UpdateResourceImageParts(ctx context.Context, deps ImageUpdateDeps, service *models.Service, parts []ImageUpdatePart, user *models.User) error {
	if err := e21bAuthorizeImageUpdate(ctx, deps, service, service, user); err != nil {
		return err
	}
	if len(parts) == 0 {
		return &ImageUpdateRefused{Message: "This update has no images."}
	}
	owners, err := e21bServiceOwners(ctx, service)
	if err != nil {
		return err
	}

	changes := make([]e21bImageChange, 0, len(parts))
	log := make([]map[string]any, 0, len(parts))
	for _, part := range parts {
		owner, err := NewScanOwner(part.Owner)
		if err != nil {
			return err
		}
		found := false
		for _, candidate := range owners {
			if candidate.Type == owner.Type && candidate.ID == owner.ID {
				owner = candidate
				found = true
				break
			}
		}
		if !found {
			return &ImageUpdateRefused{Message: "An image of this update does not belong to this service."}
		}
		_, scan, entry, err := e21bUpdateCandidate(ctx, []ScanOwner{owner}, part.Ref)
		if err != nil {
			return err
		}
		change, err := e21bChangeFor(owner, scan, entry, part.Ref)
		if err != nil {
			return err
		}
		changes = append(changes, change)
		log = append(log, map[string]any{"old_ref": scan.ImageRef, "new_ref": part.Ref, "kind": entry["kind"]})
	}

	updated, err := e21bUpdateServiceImages(ctx, deps, service, changes)
	if err != nil {
		return err
	}
	owner, err := NewScanOwner(service)
	if err != nil {
		return err
	}

	return e21bAuditImageUpdate(ctx, deps, owner, user, updated, log)
}

// e21bAuthorizeImageUpdate is authorizeFor of PHP: the update policy of the
// target, then a refusal for Coolify itself. The key 0 of the resource counts
// as well as the key 0 of the service it belongs to.
func e21bAuthorizeImageUpdate(ctx context.Context, deps ImageUpdateDeps, target, resource any, user *models.User) error {
	if deps.Authorize != nil {
		if err := deps.Authorize(ctx, target, user); err != nil {
			return err
		}
	}
	for _, subject := range []any{target, resource} {
		if owner, err := NewScanOwner(subject); err == nil && owner.ID == 0 {
			return ErrCoolifyOwnResource
		}
	}

	return nil
}

// e21bUpdateCandidate finds the current scan of an owner with the candidate
// entry that matches the ref.
func e21bUpdateCandidate(ctx context.Context, owners []ScanOwner, newRef string) (ScanOwner, *models.ImageScan, map[string]any, error) {
	for _, owner := range owners {
		scans, err := e21bCurrentScans(ctx, owner)
		if err != nil {
			return ScanOwner{}, nil, nil, err
		}
		for _, scan := range scans {
			for _, entry := range scan.UpdateCandidates() {
				if ref, _ := entry["ref"].(string); ref != newRef {
					continue
				}
				blocked, err := e21bBlockedReason(ctx, &scan, owner)
				if err != nil {
					return ScanOwner{}, nil, nil, err
				}
				if blocked != nil {
					return ScanOwner{}, nil, nil, &ImageUpdateRefused{Message: *blocked}
				}

				return owner, &scan, entry, nil
			}
		}
	}

	return ScanOwner{}, nil, nil, &ImageUpdateRefused{Message: "This version is not one that fixes vulnerabilities of the current image."}
}

// e21bCurrentScans is ResourceScans::currentFor: the scans of the latest
// deployment, or the latest scans without a deployment.
func e21bCurrentScans(ctx context.Context, owner ScanOwner) ([]models.ImageScan, error) {
	base := model.Query[models.ImageScan]().
		WhereEq("resource_type", owner.Type).
		WhereEq("resource_id", owner.ID).
		WhereEq("status", string(models.ImageScanCompleted))
	rows, err := base.OrderByDesc("scanned_at").OrderByDesc("id").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the scans of %s %d: %w", owner.Type, owner.ID, err)
	}
	current := make([]models.ImageScan, 0, len(rows))
	var deploymentID *int64
	for _, row := range rows {
		if row.DeploymentQueueID != nil {
			if e21bDeploymentIsPreview(ctx, *row.DeploymentQueueID) {
				continue
			}
		}
		if deploymentID == nil {
			deploymentID = row.DeploymentQueueID
		}
		if row.DeploymentQueueID == nil || deploymentID == nil || *row.DeploymentQueueID == *deploymentID {
			current = append(current, row)
		}
		if deploymentID == nil {
			break
		}
	}
	if len(current) == 0 && len(rows) > 0 {
		return []models.ImageScan{rows[0]}, nil
	}

	return current, nil
}

// e21bBlockedReason explains why Coolify cannot switch the image of a scan.
func e21bBlockedReason(ctx context.Context, scan *models.ImageScan, owner ScanOwner) (*string, error) {
	if owner.HasApplication && owner.BuildPack == models.BuildPackDockerCompose {
		if refused := e21bComposeRefusal(owner); refused != nil {
			return refused, nil
		}
		services, err := e21bComposeServiceImages(owner.DockerComposeRaw)
		if err != nil {
			message := err.Error()

			return &message, nil
		}
		overrides := e21bActiveOverrides(owner)
		if matches := e21bComposeMatches(ctx, owner, services, overrides, scan.ImageRef); len(matches) == 0 {
			message := e21bNoComposeService

			return &message, nil
		}
	}

	if variable := e21bParseComposeVariable(owner.Image); e21bComposeHasVariable(owner.Image) && variable == nil {
		message := "The compose file sets this image in a way Coolify cannot change. Change the version in the compose file."

		return &message, nil
	}
	if e21bRunsOtherImage(ctx, scan, owner) {
		message := "The running image is not the scanned image. Scan it again to check for newer versions."

		return &message, nil
	}

	return nil, nil
}

func e21bChangeFor(owner ScanOwner, scan *models.ImageScan, candidate map[string]any, newRef string) (e21bImageChange, error) {
	ref, err := ParseImageRef(newRef)
	if err != nil || ref.Tag == nil {
		return e21bImageChange{}, &ImageUpdateRefused{Message: "Coolify cannot update to this version."}
	}
	digest, _ := candidate["digest"].(string)
	var digestPointer *string
	if digest != "" {
		digestPointer = &digest
	}

	return e21bImageChange{owner: owner, old: scan.ImageRef, tag: *ref.Tag, sameTag: candidate["kind"] == "same_tag", digest: digestPointer}, nil
}

// e21bPin waits the scanned build of a newer build of the same tag for the
// next start of the owner.
func e21bPin(ctx context.Context, owner ScanOwner, change e21bImageChange) error {
	if change.digest == nil || !IsValidImageDigest(*change.digest) {
		return &ImageUpdateRefused{Message: "Coolify does not know the digest of the newer build. Check for newer versions again."}
	}
	ref, err := ParseImageRef(change.old)
	if err != nil || ref.Digest != nil {
		return &ImageUpdateRefused{Message: "Coolify does not know the digest of the newer build. Check for newer versions again."}
	}
	key := e21bPinKey(owner)
	pins := map[string]map[string]string{}
	if stored, ok, _ := cache.Get[map[string]map[string]string](ctx, key); ok {
		pins = stored
	}
	pins[e21bPinNormalize(change.old)] = map[string]string{"ref": change.old, "pull": ref.QualifiedName() + "@" + *change.digest}
	if err := cache.Put(ctx, key, pins, 6*time.Hour); err != nil {
		return fmt.Errorf("pin the scanned build of %s: %w", change.old, err)
	}

	return nil
}

func e21bForgetPin(ctx context.Context, owner ScanOwner) {
	_ = cache.Forget(ctx, e21bPinKey(owner))
}

func e21bPinKey(owner ScanOwner) string {
	return "image-scan:start-pin:" + owner.Type + ":" + strconv.FormatInt(owner.ID, 10)
}

func e21bPinNormalize(ref string) string {
	image, err := ParseImageRef(strings.TrimSpace(ref))
	if err != nil {
		return strings.TrimSpace(ref)
	}
	if image.Digest != nil {
		return image.QualifiedName() + "@" + *image.Digest
	}
	tag := "latest"
	if image.Tag != nil {
		tag = *image.Tag
	}

	return image.QualifiedName() + ":" + tag
}

func e21bUpdateApplicationImage(ctx context.Context, deps ImageUpdateDeps, owner ScanOwner, change e21bImageChange) ([]string, error) {
	application, err := model.Find[models.Application](ctx, owner.ID)
	if err != nil {
		return nil, fmt.Errorf("load application %d: %w", owner.ID, err)
	}
	oldTag := application.DockerRegistryImageTag
	if change.sameTag {
		if err := e21bPin(ctx, owner, change); err != nil {
			return nil, err
		}
	} else {
		application.DockerRegistryImageTag = &change.tag
		if err := model.Save(ctx, &application); err != nil {
			return nil, fmt.Errorf("save application %d: %w", application.ID, err)
		}
	}

	status, message, err := deps.deploy(ctx, &application)
	if err != nil || status != "queued" {
		if !change.sameTag {
			application.DockerRegistryImageTag = oldTag
			_ = model.Save(ctx, &application)
		}
		e21bForgetPin(ctx, owner)
		if err != nil {
			return nil, &ImageUpdateRefused{Message: "The deploy could not start. Coolify kept the old image."}
		}
		if status == "skipped" {
			return nil, &ImageUpdateRefused{Message: "A deploy of this app is already queued. Try again when it is done."}
		}
		if message == "" {
			message = "The deploy could not be queued."
		}

		return nil, &ImageUpdateRefused{Message: message}
	}

	return []string{application.UUID}, nil
}

func e21bUpdateDatabaseImage(ctx context.Context, deps ImageUpdateDeps, owner ScanOwner, change e21bImageChange) ([]string, error) {
	database, err := e21bLoadStandalone(ctx, owner)
	if err != nil {
		return nil, err
	}
	oldImage := owner.Image
	restore := &ImageRestore{PinKeys: []string{e21bPinKey(owner)}}
	if !change.sameTag {
		restore.Images = []RestoreImage{{Type: owner.Type, ID: owner.ID, Image: oldImage}}
	}
	if change.sameTag {
		if err := e21bPin(ctx, owner, change); err != nil {
			return nil, err
		}
	} else {
		if err := e21bSaveStandaloneImage(ctx, owner, e21bWithTag(oldImage, change.tag)); err != nil {
			return nil, err
		}
	}

	message, restartErr := deps.restartDatabase(ctx, database, restore)
	if restartErr != nil {
		restore.Apply(ctx)

		return nil, &ImageUpdateRefused{Message: "The restart failed. Coolify kept the old image."}
	}
	if message != "" {
		restore.Apply(ctx)

		return nil, &ImageUpdateRefused{Message: message}
	}

	return []string{owner.UUID}, nil
}

func e21bLoadStandalone(ctx context.Context, owner ScanOwner) (any, error) {
	switch owner.Type {
	case e21bMorphPostgresql:
		row, err := model.Find[models.StandalonePostgresql](ctx, owner.ID)

		return &row, e21bWrapLoad(err)
	case e21bMorphMysql:
		row, err := model.Find[models.StandaloneMysql](ctx, owner.ID)

		return &row, e21bWrapLoad(err)
	case e21bMorphMariadb:
		row, err := model.Find[models.StandaloneMariadb](ctx, owner.ID)

		return &row, e21bWrapLoad(err)
	case e21bMorphMongodb:
		row, err := model.Find[models.StandaloneMongodb](ctx, owner.ID)

		return &row, e21bWrapLoad(err)
	case e21bMorphRedis:
		row, err := model.Find[models.StandaloneRedis](ctx, owner.ID)

		return &row, e21bWrapLoad(err)
	case e21bMorphKeydb:
		row, err := model.Find[models.StandaloneKeydb](ctx, owner.ID)

		return &row, e21bWrapLoad(err)
	case e21bMorphDragonfly:
		row, err := model.Find[models.StandaloneDragonfly](ctx, owner.ID)

		return &row, e21bWrapLoad(err)
	case e21bMorphClickhouse:
		row, err := model.Find[models.StandaloneClickhouse](ctx, owner.ID)

		return &row, e21bWrapLoad(err)
	case e21bMorphSqlite:
		row, err := model.Find[models.StandaloneSqlite](ctx, owner.ID)

		return &row, e21bWrapLoad(err)
	default:
		return nil, &ImageUpdateRefused{Message: "Coolify cannot update the image of this resource."}
	}
}

func e21bWrapLoad(err error) error {
	if err == nil {
		return nil
	}

	return fmt.Errorf("load the database: %w", err)
}

func e21bSaveStandaloneImage(ctx context.Context, owner ScanOwner, image string) error {
	database, err := e21bLoadStandalone(ctx, owner)
	if err != nil {
		return err
	}
	switch row := database.(type) {
	case *models.StandalonePostgresql:
		row.Image = image

		return model.Save(ctx, row)
	case *models.StandaloneMysql:
		row.Image = image

		return model.Save(ctx, row)
	case *models.StandaloneMariadb:
		row.Image = image

		return model.Save(ctx, row)
	case *models.StandaloneMongodb:
		row.Image = image

		return model.Save(ctx, row)
	case *models.StandaloneRedis:
		row.Image = image

		return model.Save(ctx, row)
	case *models.StandaloneKeydb:
		row.Image = image

		return model.Save(ctx, row)
	case *models.StandaloneDragonfly:
		row.Image = image

		return model.Save(ctx, row)
	case *models.StandaloneClickhouse:
		row.Image = image

		return model.Save(ctx, row)
	case *models.StandaloneSqlite:
		row.Image = image

		return model.Save(ctx, row)
	default:
		return &ImageUpdateRefused{Message: "Coolify cannot update the image of this resource."}
	}
}

// e21bUpdateComposeApplication changes the image overrides or the environment
// variables of a Compose app, then deploys it.
func e21bUpdateComposeApplication(ctx context.Context, deps ImageUpdateDeps, owner ScanOwner, changes []e21bImageChange) ([]string, error) {
	application, err := model.Find[models.Application](ctx, owner.ID)
	if err != nil {
		return nil, fmt.Errorf("load application %d: %w", owner.ID, err)
	}
	owner.DockerComposeRaw = e21bStringValue(application.DockerComposeRaw)
	if refused := e21bComposeRefusal(owner); refused != nil {
		return nil, &ImageUpdateRefused{Message: *refused}
	}

	services, err := e21bComposeServiceImages(owner.DockerComposeRaw)
	if err != nil {
		return nil, err
	}
	oldOverrides := application.DockerComposeImageOverrides
	overrides := e21bActiveOverrides(owner)
	variables := map[string]string{}
	variableServices := map[string]string{}
	pinned := false

	for _, change := range changes {
		if change.sameTag {
			if err := e21bPin(ctx, owner, change); err != nil {
				return nil, err
			}
			pinned = true

			continue
		}
		matches := e21bComposeMatches(ctx, owner, services, overrides, change.old)
		if len(matches) == 0 {
			return nil, &ImageUpdateRefused{Message: e21bNoComposeService}
		}
		for name, match := range matches {
			if match.variable != nil {
				if err := e21bAddVariable(variables, match.variable.key, match.variable.valueFor(match.current, change.tag)); err != nil {
					return nil, err
				}
				variableServices[name] = match.variable.key
			} else {
				overrides[name] = e21bOverride{from: services[name], to: e21bWithTag(match.current, change.tag)}
			}
		}
	}

	for name, image := range services {
		variable := e21bParseComposeVariable(image)
		if variable != nil {
			if _, ok := variables[variable.key]; ok {
				if _, changed := variableServices[name]; !changed {
					return nil, &ImageUpdateRefused{Message: "The variable " + variable.key + " also sets the image of " + name + ". Change the versions in the compose file."}
				}
			}
		}
	}
	if err := e21bRefuseOtherVariableUses(owner.DockerComposeRaw, variableServices); err != nil {
		return nil, err
	}

	stored := map[string]any{}
	for name, override := range overrides {
		stored[name] = map[string]any{"from": override.from, "to": override.to}
	}
	if len(stored) == 0 {
		application.DockerComposeImageOverrides = nil
	} else {
		encoded := db.NewJSON(stored)
		application.DockerComposeImageOverrides = &encoded
	}
	if err := model.Save(ctx, &application); err != nil {
		return nil, fmt.Errorf("save application %d: %w", application.ID, err)
	}
	restoreVariables, err := e21bSetVariables(ctx, e21bApplicationVariableOwner(application), variables)
	if err != nil {
		return nil, err
	}

	status, message, deployErr := deps.deploy(ctx, &application)
	if deployErr != nil || status != "queued" {
		application.DockerComposeImageOverrides = oldOverrides
		_ = model.Save(ctx, &application)
		e21bRestoreVariables(ctx, restoreVariables)
		if pinned {
			e21bForgetPin(ctx, owner)
		}
		if deployErr != nil {
			return nil, &ImageUpdateRefused{Message: "The deploy could not start. Coolify kept the old image."}
		}
		if status == "skipped" {
			return nil, &ImageUpdateRefused{Message: "A deploy of this app is already queued. Try again when it is done."}
		}
		if message == "" {
			message = "The deploy could not be queued."
		}

		return nil, &ImageUpdateRefused{Message: message}
	}

	return []string{application.UUID}, nil
}

// e21bUpdateServiceImages changes the images of a service and restarts it once.
func e21bUpdateServiceImages(ctx context.Context, deps ImageUpdateDeps, service *models.Service, changes []e21bImageChange) ([]string, error) {
	if deps.StartRunning != nil && deps.StartRunning(ctx, service.UUID) {
		return nil, &ImageUpdateRefused{Message: "A start of this service is running. Try again when it is done."}
	}
	serviceOwner, err := NewScanOwner(service)
	if err != nil {
		return nil, err
	}
	if serviceOwner.TeamID == 0 && serviceOwner.EnvironmentID != 0 {
		if teamID, err := e21bTeamID(ctx, serviceOwner); err == nil {
			serviceOwner.TeamID = teamID
		}
	}

	targets := map[string]e21bServiceTarget{}
	variables := map[string]string{}
	variableOwners := []string{}
	variableServices := map[string]string{}
	pinned := false
	for _, change := range changes {
		if change.sameTag {
			if err := e21bPin(ctx, serviceOwner, change); err != nil {
				return nil, err
			}
			pinned = true

			continue
		}

		raw := change.owner.Image
		if e21bComposeHasVariable(raw) {
			variable := e21bParseComposeVariable(raw)
			current, err := e21bConfiguredImage(ctx, change.owner)
			if err != nil {
				return nil, err
			}
			if variable == nil || !e21bSameImage(current, change.old) {
				return nil, &ImageUpdateRefused{Message: "The compose file sets this image in a way Coolify cannot change. Change the version in the compose file."}
			}
			if err := e21bRefuseSharedVariable(ctx, service, variable.key, changes); err != nil {
				return nil, err
			}
			if err := e21bAddVariable(variables, variable.key, variable.valueFor(current, change.tag)); err != nil {
				return nil, err
			}
			variableOwners = append(variableOwners, change.owner.UUID)
			variableServices[change.owner.Name] = variable.key

			continue
		}

		subResources, err := e21bSubResourcesUsing(ctx, service, change.old)
		if err != nil {
			return nil, err
		}
		if len(subResources) == 0 {
			return nil, &ImageUpdateRefused{Message: "No application or database of this service runs this image."}
		}
		for _, subResource := range subResources {
			targets[subResource.Type+":"+strconv.FormatInt(subResource.ID, 10)] = e21bServiceTarget{owner: subResource, tag: change.tag}
		}
	}

	if err := e21bRefuseOtherVariableUses(service.DockerComposeRaw, variableServices); err != nil {
		return nil, err
	}

	oldCompose := service.DockerComposeRaw
	oldImages := map[string]string{}
	for key, target := range targets {
		oldImages[key] = target.owner.Image
	}
	if len(targets) > 0 {
		compose, err := e21bComposeWithImages(service, targets)
		if err != nil {
			return nil, err
		}
		for key, target := range targets {
			subResource, err := e21bLoadServicePart(ctx, target.owner)
			if err != nil {
				return nil, err
			}
			if err := e21bSaveServicePartImage(ctx, subResource, e21bWithTag(target.owner.Image, target.tag)); err != nil {
				return nil, err
			}
			_ = key
		}
		dumped, err := yaml.Marshal(compose)
		if err != nil {
			return nil, fmt.Errorf("write the compose file of service %d: %w", service.ID, err)
		}
		service.DockerComposeRaw = string(dumped)
		if err := model.Save(ctx, service); err != nil {
			return nil, fmt.Errorf("save service %d: %w", service.ID, err)
		}
	}
	restoreVariables, err := e21bSetVariables(ctx, e21bServiceVariableOwner(service), variables)
	if err != nil {
		return nil, err
	}

	restore := &ImageRestore{Variables: restoreVariables}
	if pinned {
		restore.PinKeys = []string{e21bPinKey(serviceOwner)}
	}
	if len(targets) > 0 {
		restore.Compose = &RestoreCompose{ServiceID: service.ID, Raw: oldCompose}
		for key, target := range targets {
			restore.Images = append(restore.Images, RestoreImage{Type: target.owner.Type, ID: target.owner.ID, Image: oldImages[key]})
		}
	}
	if err := deps.restartService(ctx, service, restore); err != nil {
		restore.Apply(ctx)

		return nil, &ImageUpdateRefused{Message: "The restart failed. Coolify kept the old image."}
	}

	uuids := map[string]bool{}
	result := []string{}
	for _, target := range targets {
		if !uuids[target.owner.UUID] {
			uuids[target.owner.UUID] = true
			result = append(result, target.owner.UUID)
		}
	}
	for _, uuid := range variableOwners {
		if !uuids[uuid] {
			uuids[uuid] = true
			result = append(result, uuid)
		}
	}

	return result, nil
}

type e21bServiceTarget struct {
	owner ScanOwner
	tag   string
}

func e21bAuditImageUpdate(ctx context.Context, deps ImageUpdateDeps, owner ScanOwner, user *models.User, updated []string, changes []map[string]any) error {
	if deps.Audit == nil {
		return nil
	}
	values := map[string]any{
		"resource_type": owner.Type,
		"resource_uuid": owner.UUID,
		"resource_name": owner.Name,
		"updated_uuids": updated,
		"changes":       changes,
	}
	if user != nil {
		values["user_id"] = user.ID
		values["actor_id"] = user.ID
		values["actor_name"] = user.Name
		values["actor_email"] = user.Email
	}
	if len(changes) == 1 {
		values["old_ref"] = changes[0]["old_ref"]
		values["new_ref"] = changes[0]["new_ref"]
		values["kind"] = changes[0]["kind"]
	}

	return deps.Audit(ctx, values)
}

// Helpers for the update ----------------------------------------------------

func e21bServiceOf(ctx context.Context, resource any) (*models.Service, bool) {
	switch value := resource.(type) {
	case *models.Service:
		return value, false
	case *models.ServiceApplication:
		if value.Service != nil {
			return value.Service, true
		}
		if value.ServiceID != 0 {
			service, err := model.Find[models.Service](ctx, value.ServiceID)
			if err == nil {
				return &service, true
			}
		}

		return nil, true
	case *models.ServiceDatabase:
		if value.Service != nil {
			return value.Service, true
		}
		if value.ServiceID != 0 {
			service, err := model.Find[models.Service](ctx, value.ServiceID)
			if err == nil {
				return &service, true
			}
		}

		return nil, true
	default:
		return nil, false
	}
}

func e21bIsServiceType(morph string) bool {
	return morph == e21bMorphService || morph == e21bMorphServiceApplication || morph == e21bMorphServiceDatabase
}

func e21bIsStandaloneDatabase(morph string) bool {
	switch morph {
	case e21bMorphPostgresql, e21bMorphMysql, e21bMorphMariadb, e21bMorphMongodb, e21bMorphRedis,
		e21bMorphKeydb, e21bMorphDragonfly, e21bMorphClickhouse, e21bMorphSqlite:
		return true
	}

	return false
}

func e21bServiceOwners(ctx context.Context, service *models.Service) ([]ScanOwner, error) {
	applications, err := model.Query[models.ServiceApplication]().WhereEq("service_id", service.ID).OrderBy("id").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the applications of service %d: %w", service.ID, err)
	}
	databases, err := model.Query[models.ServiceDatabase]().WhereEq("service_id", service.ID).OrderBy("id").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the databases of service %d: %w", service.ID, err)
	}
	owners := make([]ScanOwner, 0, len(applications)+len(databases))
	for index := range applications {
		applications[index].Service = service
		owner, err := NewScanOwner(&applications[index])
		if err != nil {
			return nil, err
		}
		if teamID, teamErr := e21bTeamID(ctx, owner); teamErr == nil {
			owner.TeamID = teamID
		}
		owners = append(owners, owner)
	}
	for index := range databases {
		databases[index].Service = service
		owner, err := NewScanOwner(&databases[index])
		if err != nil {
			return nil, err
		}
		if teamID, teamErr := e21bTeamID(ctx, owner); teamErr == nil {
			owner.TeamID = teamID
		}
		owners = append(owners, owner)
	}

	return owners, nil
}

func e21bSubResourcesUsing(ctx context.Context, service *models.Service, imageRef string) ([]ScanOwner, error) {
	owners, err := e21bServiceOwners(ctx, service)
	if err != nil {
		return nil, err
	}
	scanned, err := ParseImageRef(imageRef)
	if err != nil {
		return nil, nil
	}
	result := make([]ScanOwner, 0, len(owners))
	for _, owner := range owners {
		current, err := e21bConfiguredImage(ctx, owner)
		if err != nil {
			return nil, err
		}
		image, err := ParseImageRef(strings.TrimSpace(current))
		if err != nil {
			continue
		}
		if image.Digest == nil && scanned.Digest == nil && image.QualifiedName() == scanned.QualifiedName() &&
			e21bTag(image) == e21bTag(scanned) {
			result = append(result, owner)
		}
	}

	return result, nil
}

// e21bConfiguredImage is the image of a service part with the Coolify variables
// of the service resolved when they set it.
func e21bConfiguredImage(ctx context.Context, owner ScanOwner) (string, error) {
	image := strings.TrimSpace(owner.Image)
	if !e21bComposeHasVariable(image) || (owner.Type != e21bMorphServiceApplication && owner.Type != e21bMorphServiceDatabase) {
		return image, nil
	}
	part, err := e21bLoadServicePart(ctx, owner)
	if err != nil {
		return "", err
	}
	serviceID := e21bServiceIDOf(part)
	if serviceID == 0 {
		return image, nil
	}
	keys := e21bComposeVariableKeys(image)
	if len(keys) == 0 {
		return image, nil
	}
	builder := models.EnvironmentVariablesForResourceKey(e21bMorphService, serviceID, false, keys[0])
	if len(keys) > 1 {
		builder = model.Query[models.EnvironmentVariable]().
			WhereEq("resourceable_type", e21bMorphService).
			WhereEq("resourceable_id", serviceID).
			WhereIn("key", keys).
			WhereEq("is_preview", false)
	}
	rows, err := builder.Get(ctx)
	if err != nil {
		return "", fmt.Errorf("load the image variables of service %d: %w", serviceID, err)
	}
	values := map[string]*string{}
	for _, row := range rows {
		value := row.PlainValue()
		values[row.Key] = &value
	}
	resolved, ok := e21bInterpolateImage(image, values)
	if !ok || resolved == nil {
		return image, nil
	}

	return *resolved, nil
}

func e21bTag(image ImageRef) string {
	if image.Tag == nil || *image.Tag == "" {
		return "latest"
	}

	return *image.Tag
}

func e21bSameImage(first, second string) bool {
	a, errA := ParseImageRef(strings.TrimSpace(first))
	b, errB := ParseImageRef(strings.TrimSpace(second))
	if errA != nil || errB != nil {
		return false
	}

	return a.Digest == nil && b.Digest == nil && a.QualifiedName() == b.QualifiedName() && e21bTag(a) == e21bTag(b)
}

func e21bRunsOtherImage(ctx context.Context, scan *models.ImageScan, owner ScanOwner) bool {
	if owner.HasApplication {
		switch owner.BuildPack {
		case models.BuildPackDockerCompose:
			return false
		case models.BuildPackDockerImage:
			return !e21bSameImage(owner.Image, scan.ImageRef)
		default:
			return false
		}
	}
	configured, err := e21bConfiguredImage(ctx, owner)
	if err != nil {
		return true
	}

	return !e21bSameImage(configured, scan.ImageRef)
}

// e21bWithTag keeps how the user wrote the name and replaces the tag.
func e21bWithTag(image, tag string) string {
	image = strings.TrimSpace(image)
	name := image
	if colon := strings.LastIndex(image, ":"); colon >= 0 && colon > strings.LastIndex(image, "/") {
		name = image[:colon]
	}

	return name + ":" + tag
}

// Compose helpers -----------------------------------------------------------

func e21bComposeRefusal(owner ScanOwner) *string {
	if owner.HasApplication {
		if application, err := model.Find[models.Application](context.Background(), owner.ID); err == nil {
			if application.Settings != nil && application.Settings.IsRawComposeDeploymentEnabled {
				message := "This app deploys its compose file as written. Change the version in the compose file, then redeploy."

				return &message
			}
			version, _ := strconv.Atoi(application.ComposeParsingVersion)
			if version < 3 {
				message := "Change the version in the compose file of this app, then redeploy."

				return &message
			}
			if e21bStringValue(application.DockerComposeCustomBuildCommand) != "" {
				message := "This app uses a custom build command, so Coolify cannot choose the image. Change the image in your compose file."

				return &message
			}
			if e21bStringValue(application.DockerComposeCustomStartCommand) != "" {
				message := "This app uses a custom start command, so Coolify cannot choose the image. Change the image in your compose file."

				return &message
			}
		}
	}

	return nil
}

type e21bOverride struct {
	from string
	to   string
}

func e21bActiveOverrides(owner ScanOwner) map[string]e21bOverride {
	active := map[string]e21bOverride{}
	application, err := model.Find[models.Application](context.Background(), owner.ID)
	if err != nil || application.DockerComposeImageOverrides == nil {
		return active
	}
	raw := e21bStringValue(application.DockerComposeRaw)
	services, err := e21bComposeServiceImages(raw)
	if err != nil {
		return active
	}
	for name, value := range application.DockerComposeImageOverrides.V {
		entry, ok := value.(map[string]any)
		if !ok {
			continue
		}
		from, _ := entry["from"].(string)
		to, _ := entry["to"].(string)
		image, named := services[name]
		if !named || image != from {
			continue
		}
		active[name] = e21bOverride{from: from, to: to}
	}

	return active
}

func e21bComposeServiceImages(raw string) (map[string]string, error) {
	compose, err := e21bParseCompose(raw)
	if err != nil {
		return nil, &ImageUpdateRefused{Message: "The compose file of this app is not valid."}
	}
	services := map[string]string{}
	for name, service := range e21bComposeServices(compose) {
		if image := e21bMapString(service, "image"); image != "" {
			services[name] = image
		}
	}

	return services, nil
}

type e21bComposeMatch struct {
	variable *e21bComposeVariable
	current  string
}

func e21bComposeMatches(ctx context.Context, owner ScanOwner, services map[string]string, overrides map[string]e21bOverride, imageRef string) map[string]e21bComposeMatch {
	matches := map[string]e21bComposeMatch{}
	for name, image := range services {
		variable := e21bParseComposeVariable(image)
		var current *string
		if variable != nil {
			value, err := e21bVariableValue(ctx, owner, variable.key)
			if err != nil {
				continue
			}
			resolved := variable.resolve(value)
			current = resolved
		} else if !e21bComposeHasVariable(image) {
			if override, ok := overrides[name]; ok {
				value := override.to
				current = &value
			} else {
				value := image
				current = &value
			}
		}

		if current != nil && e21bSameImage(*current, imageRef) {
			matches[name] = e21bComposeMatch{variable: variable, current: *current}
		}
	}

	return matches
}

func e21bComposeWithImages(service *models.Service, targets map[string]e21bServiceTarget) (map[string]any, error) {
	compose, err := e21bParseCompose(service.DockerComposeRaw)
	if err != nil || compose == nil {
		return nil, &ImageUpdateRefused{Message: "The compose file of this service is not valid."}
	}
	services, ok := compose["services"].(map[string]any)
	if !ok {
		return nil, &ImageUpdateRefused{Message: "The compose file of this service is not valid."}
	}
	for _, target := range targets {
		name := target.owner.Name
		entry, ok := services[name].(map[string]any)
		if !ok {
			return nil, &ImageUpdateRefused{Message: "The compose file sets the image of " + name + " in another way. Change it in the compose file."}
		}
		configured := e21bMapString(entry, "image")
		if configured != strings.TrimSpace(target.owner.Image) {
			return nil, &ImageUpdateRefused{Message: "The compose file sets the image of " + name + " in another way. Change it in the compose file."}
		}
		entry["image"] = e21bWithTag(target.owner.Image, target.tag)
	}

	return compose, nil
}

// Variable helpers ----------------------------------------------------------

type e21bComposeVariable struct {
	key     string
	tagOnly bool
	prefix  string
	def     *string
}

var (
	e21bVariablePattern = `\$\{(?P<key>[A-Za-z_][A-Za-z0-9_]*)(?:(?P<op>:?[-?+])(?P<default>[^}]*))?\}|\$(?P<bare>[A-Za-z_][A-Za-z0-9_]*)`
	e21bWholeVariable   = regexp.MustCompile(`^` + e21bVariablePattern + `$`)
	e21bTagVariable     = regexp.MustCompile(`^(?P<prefix>[^$:@\s]+(?::[0-9]+)?(?:/[^$:@\s]+)*):(?:` + e21bVariablePattern + `)$`)
	e21bAnyVariable     = regexp.MustCompile(`\$\{[A-Za-z_][A-Za-z0-9_]*(?::?[-?+][^}]*)?\}|\$[A-Za-z_][A-Za-z0-9_]*`)
)

func e21bComposeHasVariable(image string) bool {
	return strings.Contains(image, "$")
}

func e21bComposeVariableKeys(image string) []string {
	keys := []string{}
	seen := map[string]bool{}
	for _, match := range regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)|\$([A-Za-z_][A-Za-z0-9_]*)`).FindAllStringSubmatch(image, -1) {
		key := match[1]
		if key == "" {
			key = match[2]
		}
		if !seen[key] {
			seen[key] = true
			keys = append(keys, key)
		}
	}

	return keys
}

func e21bParseComposeVariable(image string) *e21bComposeVariable {
	image = strings.TrimSpace(image)
	if !e21bComposeHasVariable(image) {
		return nil
	}
	if match := e21bWholeVariable.FindStringSubmatch(image); match != nil {
		return e21bVariableFromMatch(match, false, "")
	}
	if match := e21bTagVariable.FindStringSubmatch(image); match != nil {
		return e21bVariableFromMatch(match, true, match[1])
	}

	return nil
}

func e21bVariableFromMatch(match []string, tagOnly bool, prefix string) *e21bComposeVariable {
	offset := 0
	if tagOnly {
		offset = 1
	}
	key := match[offset+1]
	if key == "" {
		key = match[offset+4]
	}
	op := match[offset+2]
	def := match[offset+3]
	if strings.HasSuffix(op, "+") {
		return nil
	}
	variable := &e21bComposeVariable{key: key, tagOnly: tagOnly, prefix: prefix}
	if op != "" || def != "" {
		value := def
		variable.def = &value
	}

	return variable
}

func (v *e21bComposeVariable) resolve(value *string) *string {
	if value != nil && *value != "" {
		if v.tagOnly {
			resolved := v.prefix + ":" + *value

			return &resolved
		}

		return value
	}
	if v.def != nil {
		if v.tagOnly {
			resolved := v.prefix + ":" + *v.def

			return &resolved
		}

		return v.def
	}

	return nil
}

func (v *e21bComposeVariable) valueFor(current, tag string) string {
	if v.tagOnly {
		return tag
	}
	if image, err := ParseImageRef(current); err == nil && image.Tag != nil {
		return e21bWithTag(current, tag)[strings.LastIndex(e21bWithTag(current, tag), ":")+1:]
	}

	return tag
}

func e21bVariableValue(ctx context.Context, owner ScanOwner, key string) (*string, error) {
	resourceType, resourceID := e21bVariableOwner(ctx, owner)
	rows, err := models.EnvironmentVariablesForResourceKey(resourceType, resourceID, false, key).Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load variable %s: %w", key, err)
	}
	if len(rows) == 0 {
		return nil, nil
	}
	value := rows[0].PlainValue()

	return &value, nil
}

func e21bVariableOwner(ctx context.Context, owner ScanOwner) (string, int64) {
	switch owner.Type {
	case e21bMorphServiceApplication, e21bMorphServiceDatabase:
		service, err := e21bLoadServicePart(ctx, owner)
		if err == nil {
			return e21bMorphService, e21bServiceIDOf(service)
		}
	}

	return owner.Type, owner.ID
}

func e21bAddVariable(variables map[string]string, key, value string) error {
	if existing, ok := variables[key]; ok && existing != value {
		return &ImageUpdateRefused{Message: "The variable " + key + " sets more than one of these images. Change the versions in the compose file."}
	}
	variables[key] = value

	return nil
}

func e21bRefuseSharedVariable(ctx context.Context, service *models.Service, key string, changes []e21bImageChange) error {
	changing := map[string]bool{}
	for _, change := range changes {
		changing[change.owner.Type+":"+strconv.FormatInt(change.owner.ID, 10)] = true
	}
	owners, err := e21bServiceOwners(ctx, service)
	if err != nil {
		return err
	}
	for _, owner := range owners {
		variable := e21bParseComposeVariable(owner.Image)
		if variable != nil && variable.key == key && !changing[owner.Type+":"+strconv.FormatInt(owner.ID, 10)] {
			return &ImageUpdateRefused{Message: "The variable " + key + " also sets the image of " + owner.Name + ". Change the versions in the compose file."}
		}
	}

	return nil
}

func e21bRefuseOtherVariableUses(rawCompose string, variableServices map[string]string) error {
	if len(variableServices) == 0 {
		return nil
	}
	compose, err := e21bParseCompose(rawCompose)
	if err != nil || compose == nil {
		return &ImageUpdateRefused{Message: "The compose file is not valid."}
	}
	if services, ok := compose["services"].(map[string]any); ok {
		for name := range variableServices {
			if entry, ok := services[name].(map[string]any); ok {
				delete(entry, "image")
			}
		}
	}
	rest, err := json.Marshal(compose)
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	for _, key := range variableServices {
		if seen[key] {
			continue
		}
		seen[key] = true
		pattern := regexp.MustCompile(`\$\{?` + regexp.QuoteMeta(key) + `(?![A-Za-z0-9_])`)
		if pattern.MatchString(string(rest)) {
			return &ImageUpdateRefused{Message: "The compose file uses the variable " + key + " in another place too. Change the version in the compose file."}
		}
	}

	return nil
}

// Environment variables of an application or a service ----------------------

type e21bVariableOwnerRef struct {
	resourceType string
	resourceID   int64
}

func e21bApplicationVariableOwner(application models.Application) e21bVariableOwnerRef {
	return e21bVariableOwnerRef{resourceType: e21bMorphApplication, resourceID: application.ID}
}

func e21bServiceVariableOwner(service *models.Service) e21bVariableOwnerRef {
	return e21bVariableOwnerRef{resourceType: e21bMorphService, resourceID: service.ID}
}

// e21bSetVariables writes the variables and returns what puts the old values
// back.
func e21bSetVariables(ctx context.Context, owner e21bVariableOwnerRef, variables map[string]string) ([]RestoreVariable, error) {
	if len(variables) == 0 {
		return nil, nil
	}
	type oldValue struct {
		row     models.EnvironmentVariable
		value   string
		created bool
	}
	old := map[string]oldValue{}
	for key := range variables {
		rows, err := models.EnvironmentVariablesForResourceKey(owner.resourceType, owner.resourceID, false, key).Get(ctx)
		if err != nil {
			return nil, fmt.Errorf("load variable %s: %w", key, err)
		}
		if len(rows) > 0 {
			row := rows[0]
			if row.IsShownOnce {
				return nil, &ImageUpdateRefused{Message: "The variable " + key + " is locked, so Coolify does not change it."}
			}
			plain := row.PlainValue()
			if strings.Contains(plain, "{{") {
				return nil, &ImageUpdateRefused{Message: "The variable " + key + " refers to another variable. Change the version there."}
			}
			old[key] = oldValue{row: row, value: plain}
		} else {
			old[key] = oldValue{created: true}
		}
	}

	restore := make([]RestoreVariable, 0, len(variables))
	for key, value := range variables {
		entry := old[key]
		restore = append(restore, RestoreVariable{ResourceType: owner.resourceType, ResourceID: owner.resourceID, Key: key, Value: entry.value, Created: entry.created})
		if entry.created {
			encrypted := crypt.Encrypted[string]{Value: value}
			row := models.EnvironmentVariable{Key: key, Value: &encrypted, ResourceableType: &owner.resourceType, ResourceableID: &owner.resourceID}
			row.IsPreview = false
			if err := model.Create(ctx, &row); err != nil {
				e21bRestoreVariables(ctx, restore)

				return nil, fmt.Errorf("create variable %s: %w", key, err)
			}

			continue
		}
		if err := model.Update(ctx, &entry.row, db.Values{"value": value}); err != nil {
			e21bRestoreVariables(ctx, restore)

			return nil, fmt.Errorf("save variable %s: %w", key, err)
		}
	}

	return restore, nil
}

// Service parts -------------------------------------------------------------

func e21bLoadServicePart(ctx context.Context, owner ScanOwner) (any, error) {
	switch owner.Type {
	case e21bMorphServiceApplication:
		row, err := model.Find[models.ServiceApplication](ctx, owner.ID)

		return &row, err
	case e21bMorphServiceDatabase:
		row, err := model.Find[models.ServiceDatabase](ctx, owner.ID)

		return &row, err
	default:
		return nil, fmt.Errorf("image scan: %s is not a service part", owner.Type)
	}
}

func e21bServiceIDOf(part any) int64 {
	switch row := part.(type) {
	case *models.ServiceApplication:
		return row.ServiceID
	case *models.ServiceDatabase:
		return row.ServiceID
	default:
		return 0
	}
}

func e21bSaveServicePartImage(ctx context.Context, part any, image string) error {
	switch row := part.(type) {
	case *models.ServiceApplication:
		row.Image = &image

		return model.Save(ctx, row)
	case *models.ServiceDatabase:
		row.Image = &image

		return model.Save(ctx, row)
	default:
		return fmt.Errorf("image scan: not a service part")
	}
}

// e21bInterpolateImage resolves every variable of an image, with the Coolify
// values. False when a variable has no value and no default.
func e21bInterpolateImage(image string, values map[string]*string) (*string, bool) {
	unresolved := false
	pattern := regexp.MustCompile(`\$\$|` + e21bVariablePattern)
	result := pattern.ReplaceAllStringFunc(image, func(match string) string {
		if match == "$$" {
			return "$"
		}
		groups := pattern.FindStringSubmatch(match)
		if groups == nil {
			return match
		}
		names := pattern.SubexpNames()
		key := ""
		op := ""
		def := ""
		for index, name := range names {
			if index == 0 || index >= len(groups) {
				continue
			}
			switch name {
			case "key":
				if groups[index] != "" {
					key = groups[index]
				}
			case "bare":
				if groups[index] != "" {
					key = groups[index]
				}
			case "op":
				op = groups[index]
			case "default":
				def = groups[index]
			}
		}
		value := values[key]
		isSet := value != nil && *value != ""
		if strings.HasSuffix(op, "+") {
			if isSet {
				return def
			}

			return ""
		}
		if isSet {
			return *value
		}
		if strings.HasSuffix(op, "-") {
			return def
		}
		unresolved = true

		return ""
	})
	if unresolved {
		return nil, false
	}

	return &result, true
}
