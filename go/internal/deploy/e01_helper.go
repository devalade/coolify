package deploy

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
)

// deployDockerImage is deploy_dockerimage_buildpack(): the image is deployed as
// it is, without a build.
func (e *Engine) deployDockerImage(ctx context.Context) error {
	e.dockerImage = e.App.DockerRegistryImageName
	e.dockerImageTag = e.resolveDockerImageTag()

	displayName := e.dockerImage + ":" + e.dockerImageTag
	if strings.HasPrefix(e.dockerImageTag, "sha256-") {
		displayName = e.dockerImage + "@sha256:" + strings.TrimPrefix(e.dockerImageTag, "sha256-")
	}
	e.log("Starting deployment of " + displayName + " to " + e.Server.Name + ".")

	e.generateImageNames()
	if err := e.prepareBuilderImage(ctx); err != nil {
		return err
	}
	if err := e.generateComposeFile(ctx); err != nil {
		return err
	}
	if err := e.saveRuntimeEnvironmentVariables(ctx); err != nil {
		return err
	}

	return e.rollingUpdate(ctx)
}

// resolveDockerImageTag is resolveDockerImageTag().
func (e *Engine) resolveDockerImageTag() string {
	if e.Deployment.PullRequestID != 0 && e.Deployment.DockerRegistryImageTag != "" {
		return e.Deployment.DockerRegistryImageTag
	}
	if (e.Deployment.Rollback || e.Deployment.RestartOnly) && e.Deployment.Commit != "" && e.Deployment.Commit != "HEAD" {
		return e.Deployment.Commit
	}
	if e.App.DockerRegistryImageTag != "" {
		return e.App.DockerRegistryImageTag
	}

	return "latest"
}

// generateImageNames is generate_image_names() for the docker image build pack.
func (e *Engine) generateImageNames() {
	if strings.HasPrefix(e.dockerImageTag, "sha256-") {
		e.productionImageName = e.dockerImage + "@sha256:" + strings.TrimPrefix(e.dockerImageTag, "sha256-")

		return
	}
	e.productionImageName = e.dockerImage + ":" + e.dockerImageTag
}

// prepareBuilderImage starts the helper container and prepares the checkout.
func (e *Engine) prepareBuilderImage(ctx context.Context) error {
	if err := e.checkForCancellation(); err != nil {
		return err
	}
	helperImage := HelperImage + ":" + e.Versions.Helper

	home, err := e.run(ctx, "echo $HOME")
	if err != nil {
		return fmt.Errorf("read the home directory of the SSH user: %w", err)
	}
	e.serverUserHomeDir = strings.TrimSpace(home)
	if e.serverUserHomeDir == "" {
		e.serverUserHomeDir = "/root"
	}
	if _, err := e.run(ctx, "mkdir -p "+e.serverUserHomeDir+"/.docker/buildx"); err != nil {
		return fmt.Errorf("create the buildx directory: %w", err)
	}

	e.dockerConfigPath, err = e.dockerConfigPathOf(ctx)
	if err != nil {
		return err
	}

	buildxVolume := "-v " + e.serverUserHomeDir + "/.docker/buildx:/root/.docker/buildx"
	caMount, err := e.hostCaBundleMount(ctx)
	if err != nil {
		return err
	}

	network := e01EscapeShellValue(e.Destination.Network)
	runCommand := "docker run -d --network " + network + " --name " + e.Deployment.UUID + "  --rm " + buildxVolume + caMount + " -v /var/run/docker.sock:/var/run/docker.sock  " + helperImage
	if e.dockerConfigPath != nil {
		runCommand = "docker run -d --network " + network + " --name " + e.Deployment.UUID + "  --rm -v " + *e.dockerConfigPath + ":/root/.docker/config.json:ro " + buildxVolume + caMount + " -v /var/run/docker.sock:/var/run/docker.sock  " + helperImage
	}

	e.log("Preparing container with helper image: " + helperImage)

	if err := e.removeContainerWithTimeout(ctx, e.Deployment.UUID); err != nil {
		return err
	}
	if _, err := e.runOne(ctx, runCommand); err != nil {
		return fmt.Errorf("start the helper container: %w", err)
	}
	if caMount != "" {
		if _, err := e.runOne(ctx, e01ExecuteInDocker(e.Deployment.UUID, "cat "+e01HelperHostCABundlePath+" >> "+e01HelperCABundlePath)); err != nil {
			return err
		}
	}
	if _, err := e.runOne(ctx, e01ExecuteInDocker(e.Deployment.UUID, "mkdir -p "+e.basedir)); err != nil {
		return fmt.Errorf("create the deployment directory: %w", err)
	}
	if _, err := e.runOne(ctx, e01ExecuteInDocker(e.Deployment.UUID, e01GitSshSetupCommand(e.Deployment.UUID))); err != nil {
		return fmt.Errorf("write the SSH config of the helper: %w", err)
	}

	return e.runPreDeploymentCommand(ctx)
}

// dockerConfigPathOf is dockerConfigPath(): the config of the SSH user, or the
// config of root where `sudo docker login` saves it.
func (e *Engine) dockerConfigPathOf(ctx context.Context) (*string, error) {
	candidates := []string{e.serverUserHomeDir + "/.docker/config.json"}
	if e.Server.IsNonRoot() {
		candidates = append(candidates, "/root/.docker/config.json")
	}
	for _, path := range candidates {
		output, err := e.run(ctx, "test -f "+path+" && echo 'OK' || echo 'NOK'")
		if err != nil {
			return nil, fmt.Errorf("test for the Docker config %s: %w", path, err)
		}
		if strings.TrimSpace(output) == "OK" {
			return &path, nil
		}
	}

	return nil, nil
}

// hostCaBundleMount is hostCaBundleMount(): a bind mount of the server CA
// bundle, so the helper trusts the same registries as the Docker daemon.
func (e *Engine) hostCaBundleMount(ctx context.Context) (string, error) {
	paths := strings.Join(e01HostCABundlePaths, " ")
	output, err := e.run(ctx, "for f in "+paths+"; do if [ -f \"$f\" ]; then echo \"$f\"; break; fi; done")
	if err != nil {
		return "", nil
	}
	bundle := strings.TrimSpace(output)
	for _, path := range e01HostCABundlePaths {
		if path == bundle {
			return " --mount type=bind,source=" + bundle + ",target=" + e01HelperHostCABundlePath + ",readonly", nil
		}
	}

	return "", nil
}

// removeContainerWithTimeout is removeContainerWithTimeout(); a timed out
// removal leaves the container for the cleanup job.
func (e *Engine) removeContainerWithTimeout(ctx context.Context, name string) error {
	output, err := e.runOne(ctx, removeContainerWithTimeout(name))
	if err != nil {
		return err
	}
	if strings.Contains(output, e01ContainerRemoveTimeout) {
		e.logStderr("Warning: Removing container " + name + " timed out after 60 seconds. The deployment will continue and cleanup will be retried in 5 minutes.")
	}

	return nil
}

// gracefulShutdownContainer is graceful_shutdown_container().
func (e *Engine) gracefulShutdownContainer(ctx context.Context, name string) error {
	timeout := e.stopGracePeriod()
	if _, err := e.runOne(ctx, e01DockerStopCommand(timeout, name, e.Server.DockerVersion)); err != nil {
		return err
	}
	if name == e.Deployment.UUID {
		// The helper runs with --rm, so stopping it is all that is needed.
		return nil
	}

	return e.removeContainerWithTimeout(ctx, name)
}

func (e *Engine) stopGracePeriod() int {
	if e.App.Settings.StopGracePeriod != nil {
		value := *e.App.Settings.StopGracePeriod
		if value >= 1 && value <= 3600 {
			return value
		}
	}

	return e01DefaultStopGracePeriodSeconds
}

// rollingUpdate is rolling_update().
func (e *Engine) rollingUpdate(ctx context.Context) error {
	if scan := e.Hooks.ImageScan; scan != nil {
		if err := scan.ApplyStartPin(ctx); err != nil {
			return err
		}
		if err := scan.CheckGate(ctx, e.productionImageName); err != nil {
			return err
		}
	}

	if err := e.startDeployPhase(ctx); err != nil {
		return err
	}
	if err := e.writeComposeFileToWorkdir(ctx); err != nil {
		return err
	}
	if e.Server.IsSwarm {
		e.log("Rolling update started.")
		if _, err := e.runOne(ctx, e01ExecuteInDocker(e.Deployment.UUID, "docker stack deploy --detach=true --with-registry-auth -c "+e.workdir+"/docker-compose.yaml "+e.App.UUID)); err != nil {
			return err
		}
		e.log("Rolling update completed.")

		return nil
	}

	portsMapped := len(e01SplitList(e.App.PortsMappings)) > 0
	customIP := strings.Contains(e.App.CustomDockerRunOptions, "--ip") || strings.Contains(e.App.CustomDockerRunOptions, "--ip6")
	if portsMapped || e.App.Settings.IsConsistentContainerName || e.Deployment.PullRequestID != 0 || customIP {
		e.log("----------------------------------------")
		if portsMapped {
			e.log("Application has ports mapped to the host system, rolling update is not supported.")
		}
		if e.App.Settings.IsConsistentContainerName {
			e.log("Consistent container name feature enabled, rolling update is not supported.")
		}
		if e.Deployment.PullRequestID != 0 {
			e.log("Pull request deployment, rolling update is not supported.")
		}
		if customIP {
			e.log("Custom IP address is set, rolling update is not supported.")
		}
		if e.Deployment.PullRequestID != 0 {
			if err := e.e07StopPreviewContainer(ctx); err != nil {
				return err
			}

			return e.startByComposeFile(ctx)
		}
		if err := e.stopRunningContainer(ctx, true); err != nil {
			return err
		}

		return e.startByComposeFile(ctx)
	}

	e.log("----------------------------------------")
	e.log("Rolling update started.")
	before, err := e.currentApplicationContainers(ctx)
	if err != nil {
		return err
	}
	e.containerNamesBeforeRollingUpdate = e01ContainerNames(before)
	if err := e.startByComposeFile(ctx); err != nil {
		return err
	}
	if err := e.healthCheck(ctx); err != nil {
		return err
	}
	if err := e.waitForProxyToRouteNewContainer(ctx); err != nil {
		return err
	}
	if err := e.stopRunningContainer(ctx, false); err != nil {
		return err
	}
	e.log("Rolling update completed.")

	return nil
}

// startDeployPhase marks the first moment that the deployment changes
// containers, so a newer webhook deployment does not cancel it.
func (e *Engine) startDeployPhase(ctx context.Context) error {
	if e.deploymentStarted() {
		return e.checkForCancellation()
	}
	if err := e.Queue.SetDeployStartedAt(e.Now); err != nil {
		return fmt.Errorf("record the deploy start: %w", err)
	}

	return e.checkForCancellation()
}

func (e *Engine) deploymentStarted() bool {
	return e.Queue.DeployStartedAt() != nil
}

// stopRunningContainer is stop_running_container().
func (e *Engine) stopRunningContainer(ctx context.Context, force bool) error {
	e.log("Removing old containers.")
	if !e.newVersionHealthy && !force {
		e.log("----------------------------------------")
		e.logStderr("WARNING: Dockerfile or Docker Image based deployment detected. The healthcheck needs a curl or wget command to check the health of the application. Please make sure that it is available in the image or turn off healthcheck on Coolify's UI.")
		e.log("----------------------------------------")
		e.log("New container is not healthy, rolling back to the old container.")
		if setErr := e.Queue.SetStatus(StatusFailed); setErr != nil {
			return setErr
		}

		return e.gracefulShutdownContainer(ctx, e.containerName)
	}

	containers, err := e.currentApplicationContainers(ctx)
	if err != nil {
		return err
	}
	for _, name := range e.oldGeneratedContainerNames(containers) {
		if err := e.gracefulShutdownContainer(ctx, name); err != nil {
			return err
		}
	}

	return nil
}

// oldGeneratedContainerNames keeps the containers that ran before the new one
// started; after a rolling update that is the set that the update replaces.
func (e *Engine) oldGeneratedContainerNames(containers []map[string]any) []string {
	names := []string{}
	for _, container := range containers {
		name, _ := container["Names"].(string)
		if name == "" {
			continue
		}
		if name == e.containerName {
			continue
		}
		if e.containerNamesBeforeRollingUpdate != nil && !e01ContainsString(e.containerNamesBeforeRollingUpdate, name) {
			continue
		}
		names = append(names, name)
	}

	return names
}

func e01ContainerNames(containers []map[string]any) []string {
	names := make([]string, 0, len(containers))
	for _, container := range containers {
		if name, ok := container["Names"].(string); ok && name != "" {
			names = append(names, name)
		}
	}

	return names
}

func e01ContainsString(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}

	return false
}

// currentApplicationContainers is getCurrentApplicationContainerStatus().
func (e *Engine) currentApplicationContainers(ctx context.Context) ([]map[string]any, error) {
	output, err := e.run(ctx, e01DockerPsByOwnerCommands(e.App.UUID)...)
	if err != nil {
		return nil, fmt.Errorf("list the containers of the application: %w", err)
	}
	containers, err := e01DecodeDockerJSONList(output)
	if err != nil {
		return nil, fmt.Errorf("read the container list: %w", err)
	}
	unique := []map[string]any{}
	seen := map[string]bool{}
	for _, container := range containers {
		id, _ := container["ID"].(string)
		if id != "" && seen[id] {
			continue
		}
		seen[id] = true
		labels, _ := container["Labels"].(string)
		pullRequestID, hasPullRequest := e01PullRequestIDLabel(labels)
		isBase := !hasPullRequest || pullRequestID == 0
		if e.Deployment.PullRequestID != 0 && isBase {
			continue
		}
		if !isBase && int32(pullRequestID) != e.Deployment.PullRequestID {
			continue
		}
		unique = append(unique, container)
	}

	return unique, nil
}

func e01PullRequestIDLabel(labels string) (int, bool) {
	if !strings.Contains(labels, "coolify.pullRequestId=") {
		return 0, false
	}
	rest := labels[strings.Index(labels, "coolify.pullRequestId=")+len("coolify.pullRequestId="):]
	value := 0
	for _, char := range rest {
		if char < '0' || char > '9' {
			break
		}
		value = value*10 + int(char-'0')
	}

	return value, true
}

// startByComposeFile is start_by_compose_file().
func (e *Engine) startByComposeFile(ctx context.Context) error {
	if err := e.writeMissingContentFiles(ctx); err != nil {
		return err
	}

	if _, err := e.runOne(ctx, "touch "+e.configurationDir+"/.env"); err != nil {
		return err
	}
	if _, err := e.runOne(ctx, e01ProxyConnectCommand(e.Destination.Network)); err != nil {
		return err
	}

	if e.App.BuildPack == "dockerimage" {
		up := e01ExecuteInDocker(e.Deployment.UUID, e.coolifyVariables+" docker compose --project-name "+e.composeProjectName()+" --project-directory "+e.workdir+" up --build -d")
		if e.imageScanPinned() {
			if _, err := e.runOne(ctx, up); err != nil {
				return err
			}
		} else {
			if err := e.pullDockerImage(ctx); err != nil {
				return err
			}
			if _, err := e.runOne(ctx, up); err != nil {
				return err
			}
		}
	} else {
		up := e01ExecuteInDocker(e.Deployment.UUID, e.coolifyVariables+" docker compose --project-name "+e.composeProjectName()+" --project-directory "+e.workdir+" -f "+e.workdir+"/docker-compose.yaml up --build -d")
		if _, err := e.runOne(ctx, up); err != nil {
			return err
		}
	}
	e.log("New container started.")

	return nil
}

func (e *Engine) imageScanPinned() bool {
	scan := e.Hooks.ImageScan
	if scan == nil {
		return false
	}

	return scan.PinnedImage() != nil || scan.StartPinned()
}

// pullDockerImage is pull_docker_image(): an image that exists only on the
// server still starts when the registry pull fails.
func (e *Engine) pullDockerImage(ctx context.Context) error {
	e.log("Pulling latest images from the registry.")
	pull := e01ExecuteInDocker(e.Deployment.UUID, "docker compose --project-name "+e.composeProjectName()+" --project-directory "+e.workdir+" pull")
	if _, err := e.runOne(ctx, pull); err != nil {
		output, inspectErr := e.runOne(ctx, e01ExecuteInDocker(e.Deployment.UUID, "docker image inspect --format '{{.Id}}' "+e01EscapeShellValue(e.productionImageName)+" 2>/dev/null || true"))
		if inspectErr != nil || strings.TrimSpace(output) == "" {
			return err
		}
		e.logStderr("Could not pull the image (" + e.productionImageName + ") from the registry. Using the image that is already on the server.")
	}

	return nil
}

func (e *Engine) composeProjectName() string {
	return e01ApplyPreviewSuffix(e.App.UUID, e.Deployment.PullRequestID)
}

// healthCheck is health_check().
func (e *Engine) healthCheck(ctx context.Context) error {
	if e.Server.IsSwarm {
		return nil
	}
	if !e.App.HealthCheckEnabled {
		e.newVersionHealthy = true

		return nil
	}
	if e.containerName == "" {
		return nil
	}

	e.log("Waiting for healthcheck to pass on the new container.")
	e.log(fmt.Sprintf("Waiting for the start period (%d seconds) before starting healthcheck.", e.healthCheckStartPeriod()))
	for slept := 0; slept < e.healthCheckStartPeriod(); slept++ {
		if err := e.sleep(ctx, 1); err != nil {
			return err
		}
	}

	escaped := e01EscapeShellValue(e.containerName)
	status := ""
	for counter := 1; counter <= e.healthCheckRetries(); counter++ {
		statusOutput, err := e.runOne(ctx, "docker inspect --format='{{json .State.Health.Status}}' "+escaped)
		if err != nil {
			return err
		}
		logsOutput, err := e.runOne(ctx, "docker inspect --format='{{json .State.Health.Log}}' "+escaped)
		if err != nil {
			return err
		}
		e.log(fmt.Sprintf("Attempt %d of %d | Healthcheck status: %s", counter, e.healthCheckRetries(), strings.TrimSpace(statusOutput)))
		if logs := e01LastHealthLog(logsOutput); logs != "" {
			e.log("Healthcheck logs: " + logs)
		}

		status = strings.ReplaceAll(strings.TrimSpace(statusOutput), `"`, "")
		switch status {
		case "healthy":
			e.newVersionHealthy = true
			e.log("New container is healthy.")

			return nil
		case "unhealthy":
			e.newVersionHealthy = false
			e.logStderr("New container is unhealthy.")
			e.queryLogs(ctx)

			return nil
		}
		for slept := 0; slept < e.healthCheckInterval(); slept++ {
			if err := e.sleep(ctx, 1); err != nil {
				return err
			}
		}
	}
	if status == "starting" {
		e.queryLogs(ctx)
	}

	return nil
}

func (e *Engine) sleep(ctx context.Context, seconds int) error {
	if e.Sleep != nil {
		return e.Sleep(ctx, seconds)
	}
	timer := time.NewTimer(time.Duration(seconds) * time.Second)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// queryLogs is query_logs().
func (e *Engine) queryLogs(ctx context.Context) {
	e.log("----------------------------------------")
	e.log("Container logs:")
	_, _ = e.runOne(ctx, "timeout -k 5s 30s docker logs -n 100 "+e01EscapeShellValue(e.containerName))
	e.log("----------------------------------------")
}

// waitForProxyToRouteNewContainer is wait_for_proxy_to_route_new_container().
func (e *Engine) waitForProxyToRouteNewContainer(ctx context.Context) error {
	seconds := e.rollingUpdateDrainSeconds()
	if seconds == 0 || !e.newVersionHealthy {
		return nil
	}
	containers, err := e.currentApplicationContainers(ctx)
	if err != nil {
		return err
	}
	old := []string{}
	for _, container := range containers {
		state, _ := container["State"].(string)
		name, _ := container["Names"].(string)
		if state == "running" && name != e.containerName && name != "" {
			old = append(old, name)
		}
	}
	if len(old) == 0 {
		return nil
	}
	changed, err := e.proxyLabelsChanged(ctx, old)
	if err != nil {
		return err
	}
	if changed {
		e.log("The proxy labels changed, so the old containers stop without waiting.")

		return nil
	}
	e.log(fmt.Sprintf("Waiting %d seconds for the proxy to send traffic to the new container.", seconds))

	return e.sleep(ctx, seconds)
}

func (e *Engine) proxyLabelsChanged(ctx context.Context, old []string) (bool, error) {
	names := make([]string, 0, len(old)+1)
	names = append(names, e01EscapeShellValue(e.containerName))
	for _, name := range old {
		names = append(names, e01EscapeShellValue(name))
	}
	output, err := e.runOne(ctx, "docker inspect --format '{{json .Config.Labels}}' "+strings.Join(names, " "))
	if err != nil {
		return false, err
	}
	var seen []string
	changed := false
	for _, line := range strings.Split(strings.TrimSpace(output), "\n") {
		var labels map[string]any
		if json.Unmarshal([]byte(line), &labels) != nil {
			continue
		}
		filtered := map[string]string{}
		for key, value := range labels {
			if strings.HasPrefix(key, "traefik.") || strings.HasPrefix(key, "caddy") {
				text, _ := value.(string)
				filtered[key] = text
			}
		}
		encoded, _ := json.Marshal(e01SortedMap(filtered))
		text := string(encoded)
		if len(seen) > 0 && seen[0] != text {
			changed = true
		}
		seen = append(seen, text)
	}

	return changed, nil
}

// writeMissingContentFiles is write_missing_content_files(); content files of
// the application are written by U-10's storage engine.
func (e *Engine) writeMissingContentFiles(_ context.Context) error {
	return nil
}

// runPreDeploymentCommand is run_pre_deployment_command().
func (e *Engine) runPreDeploymentCommand(ctx context.Context) error {
	return e.runContainerCommand(ctx, e.App.PreDeploymentCommand, e.App.PreDeploymentCommandContainer, "Pre-deployment", false)
}

// runPostDeploymentCommand is run_post_deployment_command().
func (e *Engine) runPostDeploymentCommand(ctx context.Context) error {
	return e.runContainerCommand(ctx, e.App.PostDeploymentCommand, e.App.PostDeploymentCommandContainer, "Post-deployment", true)
}

func (e *Engine) runContainerCommand(ctx context.Context, command string, specifiedContainer string, label string, ignoreErrors bool) error {
	if command == "" {
		return nil
	}
	containers, err := e.currentApplicationContainers(ctx)
	if err != nil {
		return err
	}
	if len(containers) == 0 {
		e.log(label + " command: No running containers found. Skipping.")

		return nil
	}
	name, err := e01ResolveCommandContainer(containers, specifiedContainer, label, e.App.UUID, e.log)
	if err != nil {
		return err
	}
	if name == "" {
		return nil
	}
	normalized := strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ").Replace(command)
	exec := "docker exec " + name + " sh -c '" + strings.ReplaceAll(normalized, "'", `'\''`) + "'"
	if _, err := e.runOne(ctx, exec); err != nil {
		if ignoreErrors {
			e.logStderr("Post-deployment command failed: " + err.Error())

			return nil
		}

		return err
	}

	return nil
}

func e01ResolveCommandContainer(containers []map[string]any, specified string, label string, applicationUUID string, log func(string)) (string, error) {
	if len(containers) == 1 {
		name, _ := containers[0]["Names"].(string)

		return name, nil
	}
	if specified == "" {
		available := make([]string, 0, len(containers))
		for _, container := range containers {
			name, _ := container["Names"].(string)
			available = append(available, name)
		}
		log(label + " command: Multiple containers found but no container name specified. Available: " + strings.Join(available, ", "))

		return "", nil
	}
	prefix := specified + "-" + applicationUUID
	for _, container := range containers {
		name, _ := container["Names"].(string)
		if strings.HasPrefix(name, prefix) {
			return name, nil
		}
	}
	log(label + " command: Container '" + specified + "' not found.")

	return "", nil
}

func (e *Engine) healthCheckStartPeriod() int {
	if e.App.HealthCheckStartPeriod > 0 {
		return int(e.App.HealthCheckStartPeriod)
	}

	return 5
}

func (e *Engine) healthCheckInterval() int {
	if e.App.HealthCheckInterval > 0 {
		return int(e.App.HealthCheckInterval)
	}

	return 5
}

func (e *Engine) healthCheckRetries() int {
	if e.App.HealthCheckRetries > 0 {
		return int(e.App.HealthCheckRetries)
	}

	return 10
}

// rollingUpdateDrainSeconds is rollingUpdateDrainSeconds(): the wait that lets
// the proxy route to the new container before the old one stops. 0 turns it off.
func (e *Engine) rollingUpdateDrainSeconds() int {
	seconds := e.App.Settings.RollingUpdateDrainSeconds
	if seconds < 0 {
		return 0
	}
	if seconds > 300 {
		return 300
	}

	return seconds
}

// e01LastHealthLog is the Output of the last health log entry, when it has one.
func e01LastHealthLog(output string) string {
	var entries []map[string]any
	if json.Unmarshal([]byte(strings.TrimSpace(output)), &entries) != nil || len(entries) == 0 {
		return ""
	}
	last := entries[len(entries)-1]
	message, _ := last["Output"].(string)

	return strings.TrimSpace(message)
}

// e01SortedMap returns the map with its keys in a stable order, so two label sets
// compare the same way on every run.
func e01SortedMap(values map[string]string) map[string]string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	sorted := make(map[string]string, len(values))
	for _, key := range keys {
		sorted[key] = values[key]
	}

	return sorted
}

func e01SplitList(value string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	parts := strings.Split(value, ",")
	list := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" {
			list = append(list, part)
		}
	}

	return list
}
