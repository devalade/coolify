package imagescan

import (
	"app/internal/audit"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
	yaml "go.yaml.in/yaml/v3"

	"app/models"
)

// DeploymentCommand is one command the deployment job runs. It mirrors the
// command arrays of ApplicationDeploymentJob::execute_remote_command.
type DeploymentCommand struct {
	Command string
	Input   *string
	Hidden  bool
	// IgnoreErrors keeps the deployment running when the command fails.
	IgnoreErrors bool
	// Save stores the output under this key of saved_outputs.
	Save string
	// Append keeps the earlier output of Save.
	Append bool
}

// DeploymentBlocked is the error of a gate that blocks the deploy. The headline
// is already in the deploy log.
type DeploymentBlocked struct {
	Message string
}

func (e *DeploymentBlocked) Error() string { return e.Message }

// DeploymentImageScan is the image scan steps of one application deployment
// (app/Services/ImageScan/DeploymentImageScan.php).
type DeploymentImageScan struct {
	Application *models.Application
	Deployment  *models.ApplicationDeploymentQueue
	Deps        Deps
	// Read returns a property of the deployment job, or nil.
	Read func(name string) any
	// Write sets a Compose property of the deployment job.
	Write func(name, value string)
	// Run executes remote commands in order.
	Run func(ctx context.Context, commands ...DeploymentCommand) error
	// SavedOutput is saved_outputs.get(name).
	SavedOutput func(name string) string
	// AddLog writes one deploy log line.
	AddLog func(message string, stderr bool)
	// CheckForCancellation stops the gate when the deployment was cancelled.
	CheckForCancellation func(ctx context.Context) error
	// QueueCandidates queues the version check of a scanned image.
	QueueCandidates func(ctx context.Context, scan *models.ImageScan) error
	// DispatchScan queues ScanResourceImagesJob after the start.
	DispatchScan func(ctx context.Context, application *models.Application, deploymentID int64, images []string, retryWhenImageMissing bool, pullWhenMissing bool, baseImageRef *string) error

	policy            *E21cPolicy
	policyServerID    *int64
	rollbackRanBefore *bool
	gateResult        map[string]any
	gateSettled       bool
	scannedImages     map[string]bool
	pinnedImage       *string
	startPinned       bool
	baseImageRef      *string
	checkedImages     map[string]bool
	reusedScans       map[int64]bool
	blockedIDs        *[]string
}

// E21cNewDeploymentImageScan builds the steps of one deployment.
func E21cNewDeploymentImageScan(application *models.Application, deployment *models.ApplicationDeploymentQueue, deps Deps) *DeploymentImageScan {
	return &DeploymentImageScan{
		Application:   application,
		Deployment:    deployment,
		Deps:          deps,
		scannedImages: map[string]bool{},
		checkedImages: map[string]bool{},
		reusedScans:   map[int64]bool{},
	}
}

func (d *DeploymentImageScan) now() time.Time {
	if d.Deps.Now != nil {
		return d.Deps.Now()
	}

	return time.Now().UTC()
}

func (d *DeploymentImageScan) property(name string) any {
	if d.Read == nil {
		return nil
	}

	return d.Read(name)
}

func (d *DeploymentImageScan) propertyString(name string) string {
	value := d.property(name)
	switch typed := value.(type) {
	case string:
		return typed
	case *string:
		if typed != nil {
			return *typed
		}
	}

	return ""
}

func (d *DeploymentImageScan) propertyBool(name string) bool {
	value, _ := d.property(name).(bool)

	return value
}

func (d *DeploymentImageScan) propertyInt(name string) int64 {
	switch typed := d.property(name).(type) {
	case int:
		return int64(typed)
	case int64:
		return typed
	case int32:
		return int64(typed)
	case float64:
		return int64(typed)
	case string:
		number, _ := strconv.ParseInt(typed, 10, 64)

		return number
	}

	return 0
}

func (d *DeploymentImageScan) propertyServer(name string) *models.Server {
	switch typed := d.property(name).(type) {
	case *models.Server:
		return typed
	case models.Server:
		return &typed
	}

	return nil
}

func (d *DeploymentImageScan) log(message string, stderr bool) {
	if d.AddLog == nil {
		return
	}
	d.AddLog(message, stderr)
}

func (d *DeploymentImageScan) pullRequestID() int32 {
	return int32(d.propertyInt("pull_request_id"))
}

// PinnedImage is the repo digest that the start uses instead of the tag.
func (d *DeploymentImageScan) PinnedImage() *string { return d.pinnedImage }

// StartPinned is true when the scanned build of a "Pull latest" security
// update already has the image tag.
func (d *DeploymentImageScan) StartPinned() bool { return d.startPinned }

// BaseImageRef is the base image of the final stage of a Dockerfile build.
func (d *DeploymentImageScan) BaseImageRef() *string { return d.baseImageRef }

// RefreshSecurity stores the security status again after the deployment
// finished.
func (d *DeploymentImageScan) RefreshSecurity(ctx context.Context) {
	if d.pullRequestID() != 0 {
		return
	}
	on, err := E21cIsScanOn(ctx, d.Application)
	if err != nil || !on {
		return
	}
	owner, err := E21cOwnerOf(ctx, d.Application)
	if err != nil {
		return
	}
	scans, err := E21cCurrentFor(ctx, owner)
	if err != nil {
		return
	}
	if err := E21cRefreshSummaries(ctx, scans); err != nil {
		slog.WarnContext(ctx, "could not refresh the image scan summaries", "application_id", d.Application.ID, "error", err)
	}
}

// ForgetStaleComposeImageOverrides removes the overrides whose image the
// Compose file no longer names.
func (d *DeploymentImageScan) ForgetStaleComposeImageOverrides(ctx context.Context) {
	if d.pullRequestID() != 0 || d.Application.DockerComposeImageOverrides == nil {
		return
	}
	stored := d.Application.DockerComposeImageOverrides.V
	if len(stored) == 0 {
		return
	}
	if _, err := e21bParseCompose(e21bStringValue(d.Application.DockerComposeRaw)); err != nil {
		return
	}
	active := e21cActiveOverrides(d.Application)
	if len(active) == len(stored) {
		return
	}
	if err := E21cSetOverrides(ctx, d.Application, active); err != nil {
		slog.WarnContext(ctx, "could not forget the stale compose image overrides", "application_id", d.Application.ID, "error", err)
	}
}

// CheckGate is the deploy gate (spec 15.8).
func (d *DeploymentImageScan) CheckGate(ctx context.Context, imageRef string) error {
	applies, err := d.GateApplies(ctx)
	if err != nil {
		return err
	}
	if d.gateSettled || !applies {
		return nil
	}
	if d.CheckForCancellation != nil {
		if err := d.CheckForCancellation(ctx); err != nil {
			return err
		}
	}
	if settled, err := d.settleGateForDeployment(ctx); err != nil {
		return err
	} else if settled {
		if err := d.pinBypassedImage(ctx); err != nil {
			return err
		}

		return nil
	}

	var pullError error
	if string(d.Application.BuildPack) == "dockerimage" && !d.startPinned {
		d.log("Pulling image ("+imageRef+") to scan it before the start.", false)
		pullCommand := "docker pull " + shellQuote(imageRef)
		if server := d.propertyServer("server"); server != nil {
			pullCommand = E21cServerDockerConfigPrefix(server) + pullCommand
		}
		if d.Run != nil {
			if err := d.Run(ctx, DeploymentCommand{Command: pullCommand, Hidden: true}); err != nil {
				pullError = err
			}
		}
	}
	image := d.inspectImageForScan(ctx, imageRef)
	if pullError != nil {
		if image == nil {
			return pullError
		}
		d.log("Could not pull the image ("+imageRef+") from the registry. Scanning the image that is already on the server.", true)
	}
	if image != nil && d.propertyBool("rollback") && d.imageRanBefore(ctx, image.id) {
		d.log("Rollback to an image that ran before. The image scan does not block it.", false)

		return nil
	}
	if image != nil {
		d.checkedImages[imageRef] = true
		if err := d.pinScannedImage(ctx, image.repoDigest); err != nil {
			return err
		}
	}

	if code, context := d.errorBeforeScan(ctx); code != nil {
		d.gateSettled = true
		return d.applyGate(ctx, nil, code, context, imageRef, ptrOrNil(image, func(value e21cInspectedImage) *string { return value.repoDigest }), nil, false, ptrOrNil(image, func(value e21cInspectedImage) *string { return &value.id }))
	}

	running := d.runningImageScan(ctx, imageRef)
	baselineMissing := false
	if running == nil && d.hasEarlierFinishedDeployment(ctx) {
		var imageID *string
		if image != nil {
			imageID = &image.id
		}
		running = d.latestEarlierImageScan(ctx, imageRef, imageID)
		baselineMissing = running == nil
		if image != nil {
			for _, blocked := range d.blockedImageIDs(ctx) {
				if blocked == image.id {
					baselineMissing = false

					break
				}
			}
		}
	}
	var reused *models.ImageScan
	if image != nil {
		reused = d.completedImageScan(ctx, image.id)
	}
	var scan *models.ImageScan
	if reused != nil {
		scan = reused
	} else {
		var err error
		scan, err = d.scanWhenLockFree(ctx, imageRef)
		if err != nil {
			var blocked *DeploymentBlocked
			if errors.As(err, &blocked) {
				return err
			}
			// An unexpected error is a scan that could not run.
			slog.WarnContext(ctx, "the deploy gate scan failed", "image", imageRef, "error", err)
			code := models.ImageScanErrorUnknown
			return d.applyGate(ctx, nil, &code, map[string]string{"server": d.serverName()}, imageRef, nil, nil, false, nil)
		}
	}
	if d.QueueCandidates != nil {
		d.QueueCandidates(ctx, scan)
	}
	var repoDigest, imageID *string
	if image != nil {
		repoDigest = image.repoDigest
		imageID = &image.id
	}
	if scan.ImageID != "" && imageID == nil {
		value := scan.ImageID
		imageID = &value
	}
	if err := d.applyGate(ctx, scan, nil, nil, imageRef, repoDigest, running, baselineMissing, imageID); err != nil {
		return err
	}
	if reused != nil {
		d.reusedScans[reused.ID] = true
	}

	return nil
}

type e21cInspectedImage struct {
	id         string
	repoDigest *string
}

func ptrOrNil[T any](value *T, pick func(T) *string) *string {
	if value == nil {
		return nil
	}

	return pick(*value)
}

func (d *DeploymentImageScan) scanWhenLockFree(ctx context.Context, imageRef string) (*models.ImageScan, error) {
	serverValue := d.propertyServer("server")
	if serverValue == nil {
		return nil, errors.New("the deployment has no server")
	}
	owner, err := E21cOwnerOf(ctx, d.Application)
	if err != nil {
		return nil, err
	}
	deadline := d.now().Add(time.Duration(d.gateLockWaitSeconds()) * time.Second)
	waitLogged := false
	scanOwner := E21cScanOwner(owner)
	for {
		remaining := deadline.Sub(d.now())
		wait := int(remaining.Seconds())
		if wait < 1 {
			wait = 1
		}
		if wait > int(e21bGateLockWaitSeconds) {
			wait = int(e21bGateLockWaitSeconds)
		}
		lastTry := !deadline.After(d.now().Add(time.Duration(wait) * time.Second))
		scan, err := ScanImage(ctx, d.Deps, ScanImageRequest{
			Server:              serverValue,
			Owner:               scanOwner,
			ImageRef:            imageRef,
			Deployment:          d.Deployment,
			LockWaitSeconds:     wait,
			BaseImageRef:        d.baseImageRef,
			QueueCandidateCheck: false,
			RetryWhenBusy:       !lastTry,
		})
		if err != nil {
			return nil, err
		}
		if lastTry || !LockWasBusy(&scan) {
			return &scan, nil
		}
		if !waitLogged {
			waitLogged = true
			minutes := int((deadline.Sub(d.now()) + time.Minute - 1) / time.Minute)
			d.log(fmt.Sprintf("Another image scan is running on %s. Waiting up to %d more minutes for it to finish.", serverValue.Name, minutes), false)
		}
		if d.CheckForCancellation != nil {
			if err := d.CheckForCancellation(ctx); err != nil {
				return nil, err
			}
		}
	}
}

func (d *DeploymentImageScan) gateLockWaitSeconds() int {
	startedAt := d.propertyInt("started_at")
	elapsed := int64(0)
	if startedAt > 0 {
		elapsed = d.now().Unix() - startedAt
		if elapsed < 0 {
			elapsed = 0
		}
	}
	server := d.propertyServer("server")
	reserve := int64(0)
	if server != nil {
		reserve = int64(GateScanReserveSeconds(server) / time.Second)
	}
	left := d.propertyInt("timeout") - elapsed - reserve
	ttl := int64(e21bLockTTL(server) / time.Second)
	if left < ttl {
		ttl = left
	}
	if ttl < int64(e21bGateLockWaitSeconds) {
		ttl = int64(e21bGateLockWaitSeconds)
	}

	return int(ttl)
}

// CheckComposeGate gates every image of a Compose deployment before the
// running containers stop.
func (d *DeploymentImageScan) CheckComposeGate(ctx context.Context) error {
	applies, err := d.GateApplies(ctx)
	if err != nil || !applies {
		return err
	}
	if d.usesCustomComposeCommand() {
		if !d.gateSettled {
			settled, err := d.settleGateForDeployment(ctx)
			if err != nil {
				return err
			}
			if !settled {
				d.gateSettled = true
				if code, context := d.errorBeforeScan(ctx); code != nil {
					return d.applyGate(ctx, nil, code, context, "", nil, nil, false, nil)
				}
			}
		}

		return nil
	}
	compose := map[string]any{}
	if err := yaml.Unmarshal([]byte(d.propertyString("generated_docker_compose")), &compose); err != nil {
		compose = map[string]any{}
	}
	images := d.composeServiceImages(ctx, compose)
	seen := map[string]bool{}
	for _, image := range images {
		if seen[image] {
			continue
		}
		seen[image] = true
		if err := d.CheckGate(ctx, image); err != nil {
			return err
		}
	}
	if !d.gateSettled {
		services := e21bComposeServices(compose)
		missing := false
		for name := range services {
			if _, ok := images[name]; !ok {
				missing = true

				break
			}
		}
		if missing {
			d.gateSettled = true
			code := models.ImageScanErrorUnknown
			if err := d.applyGate(ctx, nil, &code, nil, "", nil, nil, false, nil); err != nil {
				return err
			}
		}
	}
	if len(d.checkedImages) == 0 || (d.Application.Settings != nil && d.Application.Settings.IsRawComposeDeploymentEnabled) {
		return nil
	}
	for name, image := range images {
		if d.checkedImages[image] {
			services := e21bComposeServices(compose)
			if definition, ok := services[name]; ok {
				definition["pull_policy"] = "never"
				services[name] = definition
				compose["services"] = services
			}
		}
	}
	written, err := yaml.Marshal(compose)
	if err != nil {
		return err
	}
	yamlText := string(written)
	if d.Write != nil {
		d.Write("generated_docker_compose", yamlText)
	}
	if d.Run != nil {
		uuid := d.propertyString("deployment_uuid")
		path := d.propertyString("workdir") + d.propertyString("docker_compose_location")
		if err := d.Run(ctx,
			DeploymentCommand{Command: "docker exec " + uuid + " rm -f " + path, Hidden: true},
			DeploymentCommand{Command: "docker exec -i " + uuid + " tee " + path + " > /dev/null", Input: &yamlText, Hidden: true},
		); err != nil {
			return err
		}
	}

	return nil
}

// GateApplies is DeploymentImageScan::gateApplies.
func (d *DeploymentImageScan) GateApplies(ctx context.Context) (bool, error) {
	if !E21cAllowedFor(d.Application, nil) {
		return false, nil
	}
	policy, err := d.policyFor(ctx)
	if err != nil {
		return false, err
	}

	return policy.GateMode != models.ImageScanGateOff, nil
}

// LinkReusedScans links the stored scans the gate reused to this deployment.
func (d *DeploymentImageScan) LinkReusedScans(ctx context.Context) {
	if d.pullRequestID() != 0 || len(d.reusedScans) == 0 {
		return
	}
	status, err := model.Query[models.ApplicationDeploymentQueue]().WhereEq("id", d.Deployment.ID).Value[string](ctx, "status")
	if err != nil || status != string(models.DeploymentFinished) {
		return
	}
	ids := make([]any, 0, len(d.reusedScans))
	for id := range d.reusedScans {
		ids = append(ids, id)
	}
	if _, err := model.Query[models.ImageScan]().
		WhereEq("resource_type", e21bMorphApplication).
		WhereEq("resource_id", d.Application.ID).
		WhereIn("id", ids).
		WhereGroup(func(q *model.Builder[models.ImageScan]) *model.Builder[models.ImageScan] {
			return q.WhereNull("deployment_queue_id").OrWhereNe("deployment_queue_id", d.Deployment.ID)
		}).
		Update(ctx, db.Values{"deployment_queue_id": d.Deployment.ID}); err != nil {
		slog.WarnContext(ctx, "could not link the reused image scans", "deployment_id", d.Deployment.ID, "error", err)
	}
	d.reusedScans = map[int64]bool{}
}

// ApplyStartPin pulls the scanned build of a "Pull latest" security update.
func (d *DeploymentImageScan) ApplyStartPin(ctx context.Context) error {
	if string(d.Application.BuildPack) != "dockerimage" || d.pullRequestID() != 0 || d.propertyBool("rollback") {
		return nil
	}
	imageName := d.propertyString("production_image_name")
	server := d.propertyServer("server")
	if server == nil {
		return nil
	}
	owner, err := E21cOwnerOf(ctx, d.Application)
	if err != nil {
		return err
	}
	serverID := server.ID
	pins, err := E21cTakePins(ctx, owner, &serverID)
	if err != nil {
		return err
	}
	pins = E21cPinsFor(pins, []string{imageName})
	if len(pins) == 0 {
		return nil
	}
	d.log("Pulling the scanned build of "+imageName+".", false)
	commands := E21cPinCommands(pins, E21cServerDockerConfigPrefix(server))
	prepared := make([]DeploymentCommand, 0, len(commands))
	for _, command := range commands {
		prepared = append(prepared, DeploymentCommand{Command: command, Hidden: true})
	}
	if d.Run != nil {
		if err := d.Run(ctx, prepared...); err != nil {
			return err
		}
	}
	d.startPinned = true

	return nil
}

// ApplyComposeStartPins gives the scanned builds their tags again after the
// registry pull.
func (d *DeploymentImageScan) ApplyComposeStartPins(ctx context.Context) error {
	if d.pullRequestID() != 0 || d.propertyString("docker_compose_custom_build_command") != "" {
		return nil
	}
	server := d.propertyServer("server")
	if server == nil {
		return nil
	}
	owner, err := E21cOwnerOf(ctx, d.Application)
	if err != nil {
		return err
	}
	serverID := server.ID
	pins, err := E21cTakePins(ctx, owner, &serverID)
	if err != nil {
		return err
	}
	if len(pins) == 0 {
		return nil
	}
	d.log("Pulling the scanned builds of the security update.", false)
	commands := E21cPinCommands(pins, E21cServerDockerConfigPrefix(server))
	prepared := make([]DeploymentCommand, 0, len(commands))
	for _, command := range commands {
		prepared = append(prepared, DeploymentCommand{Command: command, Hidden: true})
	}
	if d.Run != nil {
		return d.Run(ctx, prepared...)
	}

	return nil
}

// RememberDockerfileBaseImage reads the base image of the final stage of a
// Dockerfile build.
func (d *DeploymentImageScan) RememberDockerfileBaseImage(ctx context.Context) {
	d.baseImageRef = nil
	if string(d.Application.BuildPack) != "dockerfile" || !E21cAllowedFor(d.Application, nil) {
		return
	}
	server := d.propertyServer("server")
	mainServer := d.propertyServer("mainServer")
	if server != nil {
		if off, err := E21cOffState(ctx, d.Application, server); err != nil || off != "" {
			if mainServer == nil {
				return
			}
			if off, err := E21cOffState(ctx, d.Application, mainServer); err != nil || off != "" {
				return
			}
		}
	}
	dockerfile := ""
	if d.Application.Dockerfile != nil && strings.TrimSpace(*d.Application.Dockerfile) != "" {
		dockerfile = *d.Application.Dockerfile
	} else if outputs, ok := d.property("saved_outputs").(map[string]string); ok {
		dockerfile = outputs["dockerfile_from_repo"]
	}
	d.baseImageRef = E21cDockerfileBaseImage(dockerfile, d.Application.DockerfileTargetBuild)
}

// DispatchScanAfterStart queues one scan of the started images.
func (d *DeploymentImageScan) DispatchScanAfterStart(ctx context.Context) error {
	if ((d.propertyBool("skip_build") || d.propertyBool("is_this_additional_server")) && !d.propertyBool("rollback")) || !E21cAllowedFor(d.Application, nil) {
		return nil
	}
	if server := d.propertyServer("mainServer"); server != nil {
		if off, err := E21cOffState(ctx, d.Application, server); err != nil || off != "" {
			return nil
		}
	}
	images := []string{}
	if string(d.Application.BuildPack) == "dockercompose" {
		compose := map[string]any{}
		if err := yaml.Unmarshal([]byte(d.propertyString("generated_docker_compose")), &compose); err != nil {
			return nil
		}
		resolved := d.composeServiceImages(ctx, compose)
		seen := map[string]bool{}
		for _, image := range resolved {
			if d.scannedImages[image] || seen[image] {
				continue
			}
			seen[image] = true
			images = append(images, image)
		}
	} else {
		imageName := d.propertyString("production_image_name")
		if imageName != "" && !d.scannedImages[imageName] {
			if d.pinnedImage != nil {
				images = append(images, *d.pinnedImage)
			} else {
				images = append(images, imageName)
			}
		}
	}
	if len(images) == 0 || d.DispatchScan == nil {
		return nil
	}

	return d.DispatchScan(ctx, d.Application, d.Deployment.ID, images, false, false, d.baseImageRef)
}

func (d *DeploymentImageScan) composeServiceImages(ctx context.Context, compose map[string]any) map[string]string {
	images := map[string]string{}
	for name, definition := range e21bComposeServices(compose) {
		image := e21bMapString(definition, "image")
		if strings.TrimSpace(image) != "" {
			images[name] = image
		}
	}
	resolved, err := E21cResolveComposeImages(ctx, d.Application, images, d.pullRequestID() != 0)
	if err != nil {
		return map[string]string{}
	}

	return resolved
}

func (d *DeploymentImageScan) policyFor(ctx context.Context) (E21cPolicy, error) {
	server := (*models.Server)(nil)
	if d.imageIsOnBuildServer() {
		server = d.propertyServer("build_server")
	}
	serverID := (*int64)(nil)
	if server != nil {
		value := server.ID
		serverID = &value
	}
	if d.policy == nil || (d.policyServerID == nil) != (serverID == nil) || (serverID != nil && *d.policyServerID != *serverID) {
		policy, err := E21cResolvePolicy(ctx, d.Application, server)
		if err != nil {
			return E21cPolicy{}, err
		}
		d.policy = &policy
		d.policyServerID = serverID
	}

	return *d.policy, nil
}

func (d *DeploymentImageScan) imageIsOnBuildServer() bool {
	if !d.propertyBool("use_build_server") {
		return false
	}
	buildServer := d.propertyServer("build_server")
	server := d.propertyServer("server")

	return buildServer != nil && server != nil && server.ID == buildServer.ID
}

func (d *DeploymentImageScan) usesCustomComposeCommand() bool {
	return d.propertyString("docker_compose_custom_start_command") != "" || d.propertyString("docker_compose_custom_build_command") != ""
}

func (d *DeploymentImageScan) settleGateForDeployment(ctx context.Context) (bool, error) {
	bypassedBy, err := d.gateBypassedBy(ctx)
	if err != nil {
		return false, err
	}
	if bypassedBy != nil {
		d.gateSettled = true
		d.logGateBypass(ctx, *bypassedBy)

		return true, nil
	}
	if d.propertyBool("rollback") && d.rollbackCommitRanBefore(ctx) {
		d.gateSettled = true
		d.log("Rollback to an image that ran before. The image scan does not block it.", false)

		return true, nil
	}

	return false, nil
}

func (d *DeploymentImageScan) errorBeforeScan(ctx context.Context) (*models.ImageScanErrorCode, map[string]string) {
	policy, err := d.policyFor(ctx)
	if err != nil {
		return nil, nil
	}
	if !policy.ScanEnabled {
		code := models.ImageScanErrorScanningOff
		if d.imageIsOnBuildServer() {
			code = models.ImageScanErrorBuildServerOff
		}
		name := d.serverName()
		if policy.ScanServer != nil {
			name = policy.ScanServer.Name
		}

		return &code, map[string]string{"server": name}
	}
	if d.usesCustomComposeCommand() {
		code := models.ImageScanErrorCustomCommand

		return &code, map[string]string{"server": d.serverName()}
	}

	return nil, nil
}

func (d *DeploymentImageScan) serverName() string {
	if server := d.propertyServer("server"); server != nil {
		return server.Name
	}

	return ""
}

func (d *DeploymentImageScan) rollbackCommitRanBefore(ctx context.Context) bool {
	if d.rollbackRanBefore != nil {
		return *d.rollbackRanBefore
	}
	commit := strings.TrimSpace(d.propertyString("commit"))
	if commit == "" || commit == "HEAD" {
		return false
	}
	found, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("application_id", strconv.FormatInt(d.Application.ID, 10)).
		WhereEq("status", string(models.DeploymentFinished)).
		WhereEq("commit", commit).
		WhereEq("pull_request_id", d.pullRequestID()).
		Exists(ctx)
	if err != nil {
		return false
	}
	d.rollbackRanBefore = &found

	return found
}

func (d *DeploymentImageScan) imageRanBefore(ctx context.Context, imageID string) bool {
	found, err := model.Query[models.ImageScan]().
		WhereEq("resource_type", e21bMorphApplication).
		WhereEq("resource_id", d.Application.ID).
		WhereEq("image_id", imageID).
		WhereIn("deployment_queue_id", e21cAnySlice(e21cFinishedDeploymentIDs(ctx, d.Application.ID))).
		Exists(ctx)
	if err != nil {
		return false
	}

	return found
}

func e21cFinishedDeploymentIDs(ctx context.Context, applicationID int64) []int64 {
	ids, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("application_id", strconv.FormatInt(applicationID, 10)).
		WhereEq("status", string(models.DeploymentFinished)).
		Pluck[int64](ctx, "id")
	if err != nil {
		return nil
	}

	return ids
}

func (d *DeploymentImageScan) completedImageScan(ctx context.Context, imageID string) *models.ImageScan {
	row, err := model.Query[models.ImageScan]().
		WhereEq("resource_type", e21bMorphApplication).
		WhereEq("resource_id", d.Application.ID).
		WhereEq("image_id", imageID).
		WhereEq("status", string(models.ImageScanCompleted)).
		OrderBy("id").
		First(ctx)
	if err != nil {
		return nil
	}

	return &row
}

func (d *DeploymentImageScan) inspectImageForScan(ctx context.Context, imageRef string) *e21cInspectedImage {
	ref, err := ParseImageRef(imageRef)
	if err != nil {
		return nil
	}
	command := "docker image inspect --format " + shellQuote("{{.Id}} {{range .RepoDigests}}{{.}} {{end}}") + " " + shellQuote(imageRef) + " 2>/dev/null"
	if d.Run != nil {
		_ = d.Run(ctx, DeploymentCommand{Command: command, Hidden: true, IgnoreErrors: true, Save: "image_scan_inspect", Append: false})
	}
	output := ""
	if d.SavedOutput != nil {
		output = d.SavedOutput("image_scan_inspect")
	}
	parts := strings.Fields(output)
	if len(parts) == 0 {
		return nil
	}
	id := parts[0]
	if !IsValidImageDigest(id) {
		return nil
	}
	var repoDigest *string
	for _, candidate := range parts[1:] {
		parsed, err := ParseImageRef(candidate)
		if err != nil {
			continue
		}
		if parsed.Digest != nil && parsed.QualifiedName() == ref.QualifiedName() {
			value := parsed.String()
			repoDigest = &value

			break
		}
	}

	return &e21cInspectedImage{id: id, repoDigest: repoDigest}
}

func (d *DeploymentImageScan) runningImageScan(ctx context.Context, imageRef string) *models.ImageScan {
	finished := e21cFinishedDeploymentIDs(ctx, d.Application.ID)
	query := model.Query[models.ImageScan]().
		WhereEq("resource_type", e21bMorphApplication).
		WhereEq("resource_id", d.Application.ID).
		WhereEq("status", string(models.ImageScanCompleted)).
		WhereIn("deployment_queue_id", e21cAnySlice(finished)).
		OrderByDesc("deployment_queue_id").
		OrderByDesc("scanned_at").
		OrderByDesc("id")
	rows, err := query.Get(ctx)
	if err != nil || len(rows) == 0 {
		return nil
	}
	if string(d.Application.BuildPack) != "dockercompose" {
		return &rows[0]
	}
	name := ImageName(imageRef)
	for index := range rows {
		if ImageName(rows[index].ImageRef) == name {
			return &rows[index]
		}
	}

	return nil
}

func (d *DeploymentImageScan) hasEarlierFinishedDeployment(ctx context.Context) bool {
	found, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("application_id", strconv.FormatInt(d.Application.ID, 10)).
		WhereEq("pull_request_id", 0).
		WhereEq("status", string(models.DeploymentFinished)).
		WhereNe("id", d.Deployment.ID).
		Exists(ctx)
	if err != nil {
		return false
	}

	return found
}

func (d *DeploymentImageScan) latestEarlierImageScan(ctx context.Context, imageRef string, imageID *string) *models.ImageScan {
	var name *string
	if string(d.Application.BuildPack) == "dockercompose" {
		value := ImageName(imageRef)
		name = &value
	}
	excluded := append([]string{}, d.blockedImageIDs(ctx)...)
	if imageID != nil && *imageID != "" {
		excluded = append(excluded, *imageID)
	}
	query := model.Query[models.ImageScan]().
		WhereEq("resource_type", e21bMorphApplication).
		WhereEq("resource_id", d.Application.ID).
		WhereEq("status", string(models.ImageScanCompleted)).
		WhereGroup(func(q *model.Builder[models.ImageScan]) *model.Builder[models.ImageScan] {
			return q.WhereNull("deployment_queue_id").OrWhereGroup(func(q *model.Builder[models.ImageScan]) *model.Builder[models.ImageScan] {
				return q.WhereIn("deployment_queue_id", e21cAnySlice(e21cEarlierFinishedDeploymentIDs(ctx, d.Application.ID, d.Deployment.ID))).WhereNe("deployment_queue_id", d.Deployment.ID)
			})
		}).
		WhereGroup(func(q *model.Builder[models.ImageScan]) *model.Builder[models.ImageScan] {
			return q.WhereNotIn("deployment_queue_id", e21cAnySlice(e21cBlockedDeploymentIDs(ctx, d.Application.ID, d.Deployment.ID)))
		}).
		OrderByDesc("scanned_at").
		OrderByDesc("id").
		Limit(50)
	if len(excluded) > 0 {
		query = query.WhereNotIn("image_id", e21cAnySlice(excluded))
	}
	rows, err := query.Get(ctx)
	if err != nil {
		return nil
	}
	for index := range rows {
		if name == nil || ImageName(rows[index].ImageRef) == *name {
			return &rows[index]
		}
	}

	return nil
}

func e21cEarlierFinishedDeploymentIDs(ctx context.Context, applicationID, exceptID int64) []int64 {
	ids, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("application_id", strconv.FormatInt(applicationID, 10)).
		WhereEq("pull_request_id", 0).
		WhereNe("id", exceptID).
		Pluck[int64](ctx, "id")
	if err != nil {
		return nil
	}

	return ids
}

func e21cBlockedDeploymentIDs(ctx context.Context, applicationID, exceptID int64) []int64 {
	rows, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("application_id", strconv.FormatInt(applicationID, 10)).
		WhereEq("pull_request_id", 0).
		WhereNe("id", exceptID).
		Get(ctx)
	if err != nil {
		return nil
	}
	ids := []int64{}
	for _, row := range rows {
		if row.ScanGateResult != nil {
			if blocked, ok := row.ScanGateResult.V["blocked"].(bool); ok && blocked {
				ids = append(ids, row.ID)
			}
		}
	}

	return ids
}

func (d *DeploymentImageScan) blockedImageIDs(ctx context.Context) []string {
	if d.blockedIDs != nil {
		return *d.blockedIDs
	}
	ids := []string{}
	seen := map[string]bool{}
	rows, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("application_id", strconv.FormatInt(d.Application.ID, 10)).
		WhereEq("pull_request_id", 0).
		WhereNe("id", d.Deployment.ID).
		Get(ctx)
	if err == nil {
		for _, row := range rows {
			if row.ScanGateResult == nil {
				continue
			}
			if blocked, ok := row.ScanGateResult.V["blocked"].(bool); ok && blocked {
				if imageID, ok := row.ScanGateResult.V["image_id"].(string); ok && imageID != "" && !seen[imageID] {
					seen[imageID] = true
					ids = append(ids, imageID)
				}
			}
		}
	}
	blockedDeployments := e21cBlockedDeploymentIDs(ctx, d.Application.ID, d.Deployment.ID)
	if len(blockedDeployments) > 0 {
		scans, err := model.Query[models.ImageScan]().
			WhereEq("resource_type", e21bMorphApplication).
			WhereEq("resource_id", d.Application.ID).
			WhereNotNull("image_id").
			WhereIn("deployment_queue_id", e21cAnySlice(blockedDeployments)).
			Pluck[string](ctx, "image_id")
		if err == nil {
			for _, imageID := range scans {
				if imageID != "" && !seen[imageID] {
					seen[imageID] = true
					ids = append(ids, imageID)
				}
			}
		}
	}
	d.blockedIDs = &ids

	return ids
}

func (d *DeploymentImageScan) pinBypassedImage(ctx context.Context) error {
	if string(d.Application.BuildPack) != "dockerimage" {
		return nil
	}
	bypassedBy, err := d.gateBypassedBy(ctx)
	if err != nil || bypassedBy == nil {
		return err
	}
	var pinned *string
	if d.Deployment.ScanGateResult != nil {
		if value, ok := d.Deployment.ScanGateResult.V["repo_digest"].(string); ok {
			pinned = &value
		}
	}
	if pinned == nil && d.Deployment.ParentDeploymentUUID != nil && *d.Deployment.ParentDeploymentUUID != "" {
		parent, err := model.Query[models.ApplicationDeploymentQueue]().
			WhereEq("deployment_uuid", *d.Deployment.ParentDeploymentUUID).
			WhereEq("application_id", d.Deployment.ApplicationID).
			First(ctx)
		if err == nil && parent.ScanGateResult != nil {
			if value, ok := parent.ScanGateResult.V["repo_digest"].(string); ok {
				pinned = &value
			}
		}
	}
	if pinned == nil {
		return nil
	}
	ref, err := ParseImageRef(*pinned)
	if err != nil {
		return nil
	}
	configured, err := ParseImageRef(d.propertyString("production_image_name"))
	if err != nil {
		return nil
	}
	if ref.Digest == nil || ref.QualifiedName() != configured.QualifiedName() {
		return nil
	}
	if !d.pinCompose(ctx, ref.String()) {
		return nil
	}
	d.log("Image scan: the deployment starts the blocked image "+ref.String()+".", false)

	return nil
}

func (d *DeploymentImageScan) pinScannedImage(ctx context.Context, repoDigest *string) error {
	if repoDigest == nil || string(d.Application.BuildPack) == "dockercompose" {
		return nil
	}
	mainServer := d.propertyServer("mainServer")
	if string(d.Application.BuildPack) != "dockerimage" && !d.propertyBool("use_build_server") && (mainServer == nil || !mainServer.IsSwarm()) {
		return nil
	}
	if !d.pinCompose(ctx, *repoDigest) {
		return nil
	}
	d.log("Image scan: the deployment starts "+*repoDigest+".", false)

	return nil
}

func (d *DeploymentImageScan) pinCompose(ctx context.Context, image string) bool {
	compose := map[string]any{}
	if err := yaml.Unmarshal([]byte(d.propertyString("docker_compose")), &compose); err != nil {
		return false
	}
	container := d.propertyString("container_name")
	services := e21bComposeServices(compose)
	if _, ok := services[container]; !ok {
		return false
	}
	definition := services[container]
	definition["image"] = image
	services[container] = definition
	compose["services"] = services
	written, err := yaml.Marshal(compose)
	if err != nil {
		return false
	}
	yamlText := string(written)
	if d.Write != nil {
		d.Write("generated_docker_compose", yamlText)
		d.Write("docker_compose", yamlText)
	}
	d.pinnedImage = &image

	return true
}

func (d *DeploymentImageScan) applyGate(ctx context.Context, scan *models.ImageScan, failure *models.ImageScanErrorCode, failureContext map[string]string, imageRef string, repoDigest *string, running *models.ImageScan, baselineMissing bool, imageID *string) error {
	policy, err := d.policyFor(ctx)
	if err != nil {
		return err
	}
	rules, err := E21cRulesFor(ctx, mustOwner(ctx, d.Application))
	if err != nil {
		return err
	}
	result := E21cEvaluateGate(scan, running, policy.GateMode, rules, failure, failureContext, policy.OnScanError, baselineMissing)
	stored := E21cStoredGateResult(result)
	completed := scan != nil && scan.Status == models.ImageScanCompleted
	if blocked, _ := stored["blocked"].(bool); blocked && completed {
		if action, err := E21cBlockedImageAction(ctx, scan); err == nil && action != nil {
			stored["action"] = action
		}
	}
	rank := func(value map[string]any) int {
		if value == nil {
			return -1
		}
		if blocked, _ := value["blocked"].(bool); blocked {
			return 2
		}
		if value["error"] != nil {
			return 1
		}

		return 0
	}
	if rank(stored) >= rank(d.gateResult) {
		merged := map[string]any{}
		for key, value := range stored {
			merged[key] = value
		}
		if repoDigest != nil {
			merged["repo_digest"] = *repoDigest
		}
		if imageID != nil && *imageID != "" {
			merged["image_id"] = *imageID
		}
		d.gateResult = merged
		if err := model.Update(ctx, d.Deployment, db.Values{"scan_gate_result": e21bJSONMap(merged)}); err != nil {
			return fmt.Errorf("store the gate result of deployment %d: %w", d.Deployment.ID, err)
		}
	}
	if result.ScanRan && imageRef != "" {
		d.scannedImages[imageRef] = true
	}
	failed := result.Blocked || result.Error != nil
	for index, line := range E21cGateLogLines(result) {
		d.log(line, failed || index > 0)
	}
	if result.Blocked {
		return &DeploymentBlocked{Message: result.Headline}
	}

	return nil
}

func mustOwner(ctx context.Context, application *models.Application) E21dOwner {
	owner, err := E21cOwnerOf(ctx, application)
	if err != nil {
		return E21dOwner{Kind: "application", Name: application.Name, MorphType: e21bMorphApplication, ID: application.ID, UUID: application.UUID}
	}

	return owner
}

func (d *DeploymentImageScan) gateBypassedBy(ctx context.Context) (*int64, error) {
	queue := d.Deployment
	if queue.ScanGateBypassedBy != nil {
		return queue.ScanGateBypassedBy, nil
	}
	if queue.ParentDeploymentUUID != nil && *queue.ParentDeploymentUUID != "" {
		parent, err := model.Query[models.ApplicationDeploymentQueue]().
			WhereEq("deployment_uuid", *queue.ParentDeploymentUUID).
			WhereEq("application_id", queue.ApplicationID).
			First(ctx)
		if err == nil && parent.ScanGateBypassedBy != nil {
			return parent.ScanGateBypassedBy, nil
		}
	}

	return nil, nil
}

func (d *DeploymentImageScan) logGateBypass(ctx context.Context, userID int64) {
	user, err := model.Find[models.User](ctx, userID)
	name := "a deleted user"
	if err == nil {
		name = user.Name
	}
	d.log("Deploy anyway by "+name+".", true)
	e21cAuditGateBypass(ctx, d.Application, d.Deployment, userID, &user)
}

// E21cServerDockerConfigPrefix is serverDockerConfigPrefix: the Docker config
// of a non-root SSH user.
func E21cServerDockerConfigPrefix(server *models.Server) string {
	if server == nil || !server.IsNonRoot() {
		return ""
	}

	return `DOCKER_CONTEXT=default DOCKER_CONFIG="$(find "$HOME/.docker/config.json" -maxdepth 0 -exec dirname {} \; 2>/dev/null)" `
}

func e21cAuditGateBypass(ctx context.Context, application *models.Application, deployment *models.ApplicationDeploymentQueue, userID int64, user *models.User) {
	teamID := int64(0)
	if value, err := E21cTeamIDOf(ctx, application); err == nil {
		teamID = value
	}
	attrs := map[string]any{
		"team_id":          teamID,
		"application_uuid": application.UUID,
		"deployment_uuid":  deployment.DeploymentUUID,
		"user_id":          userID,
	}
	if user != nil {
		attrs["actor_id"] = user.ID
		attrs["actor_name"] = user.Name
		attrs["actor_email"] = user.Email
	}
	audit.Log(ctx, "ui.application.image_scan_gate_bypassed", attrs, "info")
}
