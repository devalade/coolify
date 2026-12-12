package deploy

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Engine runs one queued deployment.
type Engine struct {
	App         Application
	Server      Server
	Destination Destination
	Deployment  Deployment
	Versions    Versions
	Now         time.Time
	Queue       Queue
	Transport   Transport
	Hooks       Hooks

	// Preview is the preview row of a preview deployment (E-07). A preview
	// deployment fills it before Run; nil lets the engine build a default one.
	Preview *Preview

	// AppKey is the APP_KEY of the instance. The Railpack build hashes its
	// build-time variables with it, so the Docker build cache survives a
	// deployment.
	AppKey string

	// Sleep waits between health checks. Nil uses a real timer.
	Sleep func(ctx context.Context, seconds int) error

	// SecretsHashKey is APP_KEY. The build secrets hash uses it as its key, so a
	// changed build value changes the hash. Empty keeps the hash deterministic;
	// it then differs from the hash that PHP writes.
	SecretsHashKey string

	// e02Dockerfile is the Dockerfile that generate_compose_file() reads for the
	// Dockerfile build pack, so the image scan can read its base image.
	e02Dockerfile string

	containerName    string
	basedir          string
	workdir          string
	configurationDir string
	coolifyVariables string

	buildKitSupported     bool
	buildxAvailable       bool
	buildSecretsSupported bool

	useBuildServer bool
	buildServer    *Server

	serverUserHomeDir string
	dockerConfigPath  *string
	addHosts          string

	dockerImage         string
	dockerImageTag      string
	productionImageName string

	dockerCompose          string
	generatedDockerCompose string

	containerNamesBeforeRollingUpdate []string
	newVersionHealthy                 bool

	batch int

	e03UseBuildtimeEnvironmentLauncher bool

	// e05 is the state of the Docker Compose build pack.
	e05 *e05State
}

// NewEngine builds the engine for one deployment. It is the constructor of the
// PHP job: it derives the container name and the three directories.
func NewEngine(
	app Application,
	server Server,
	destination Destination,
	deployment Deployment,
	versions Versions,
	now time.Time,
	queue Queue,
	transport Transport,
	hooks Hooks,
) *Engine {
	if destination.Network == "" {
		destination.Network = "coolify"
	}
	basedir := "/artifacts/" + deployment.UUID
	workdir := basedir + strings.TrimRight(e01BaseDirectory(app.BaseDirectory), "/")

	end := &Engine{
		App:              app,
		Server:           server,
		Destination:      destination,
		Deployment:       deployment,
		Versions:         versions,
		Now:              now.UTC(),
		Queue:            queue,
		Transport:        transport,
		Hooks:            hooks,
		containerName:    e01ContainerName(app, deployment.PullRequestID, now.UTC().Format("20060102T150405")),
		basedir:          basedir,
		workdir:          workdir,
		configurationDir: "/data/coolify/applications/" + e01ApplyPreviewSuffix(app.UUID, deployment.PullRequestID),
	}

	return end
}

func e01BaseDirectory(value string) string {
	if value == "" {
		return "/"
	}

	return value
}

// ContainerName is the name of the container of this deployment.
func (e *Engine) ContainerName() string { return e.containerName }

// Run is the handle() of the deployment job.
func (e *Engine) Run(ctx context.Context) error {
	if done, err := e.checkCancelledBeforeStart(ctx); err != nil || done {
		return err
	}

	if err := e.validateDeploymentEnvironmentVariableKeys(); err != nil {
		return e.fail(ctx, err)
	}

	if err := e.Queue.SetStatus(StatusInProgress); err != nil {
		return fmt.Errorf("mark the deployment in progress: %w", err)
	}
	if done, err := e.checkCancelledBeforeStart(ctx); err != nil || done {
		return err
	}
	if !e.Server.Functional {
		e.log("Server is not functional.")

		return e.fail(ctx, e01NewDeploymentError("Server is not functional."))
	}

	err := e.deploy(ctx)

	finishErr := e.Queue.SetFinishedAt(e.Now)
	if finishErr != nil {
		e.logWarning("Failed to update finished_at: " + finishErr.Error())
	}

	if writeErr := e.writeDeploymentConfigurations(ctx); writeErr != nil {
		e.logWarning("Failed to write deployment configurations: " + writeErr.Error())
	}

	if stopErr := e.gracefulShutdownContainer(ctx, e.Deployment.UUID); stopErr != nil {
		e.logWarning("Failed to shutdown container " + e.Deployment.UUID + ": " + stopErr.Error())
	}

	if e.Hooks.StatusChanged != nil {
		_ = e.Hooks.StatusChanged(ctx, e.Queue.Status())
	}

	return err
}

func (e *Engine) deploy(ctx context.Context) error {
	if e.Hooks.StorePrivateKey != nil {
		if err := e.Hooks.StorePrivateKey(ctx); err != nil {
			return e.fail(ctx, fmt.Errorf("store the server private key: %w", err))
		}
	}

	if err := e.selectBuildServer(); err != nil {
		return e.fail(ctx, err)
	}

	addHosts, err := e.networkHostFlags(ctx)
	if err != nil {
		return e.fail(ctx, err)
	}
	e.addHosts = addHosts

	if err := e.detectBuildKitCapabilities(ctx); err != nil {
		return e.fail(ctx, err)
	}

	if e.Deployment.PullRequestID != 0 {
		return e.e07DeployPreview(ctx)
	}

	var deployErr error
	switch e.App.BuildPack {
	case "dockerimage":
		deployErr = e.deployDockerImage(ctx)
	case "dockerfile":
		deployErr = e.e02DeployDockerfileBuildPack(ctx)
	case "railpack":
		deployErr = e.e03DeployRailpack(ctx)
	case "static":
		deployErr = e.e04DeployStaticBuildPack(ctx)
	case "dockercompose":
		deployErr = e.e05DeployDockerComposeBuildPack(ctx)
	default:
		deployErr = e01NewDeploymentError("the %s build pack is not ported yet", e.App.BuildPack)
	}
	if deployErr != nil {
		return e.fail(ctx, deployErr)
	}

	return e.postDeployment(ctx)
}

func (e *Engine) checkCancelledBeforeStart(ctx context.Context) (bool, error) {
	if e.Queue.Status() != StatusCancelled {
		return false, nil
	}
	e.log("Deployment was cancelled before starting.")
	e.handleCancelledDeployment(ctx)

	return true, nil
}

// handleCancelledDeployment runs the side effect of a cancelled deployment,
// which only a multi-server parent has.
func (e *Engine) handleCancelledDeployment(ctx context.Context) {
	if e.Deployment.ParentDeploymentUUID == "" || e.Hooks.CancelledDeployment == nil {
		return
	}
	if err := e.Hooks.CancelledDeployment(ctx); err != nil {
		e.logWarning("Cancelled deployment side effect failed: " + err.Error())
	}
}

func (e *Engine) postDeployment(ctx context.Context) error {
	if err := e.Queue.SetStatus(StatusFinished); err != nil {
		return fmt.Errorf("mark the deployment finished: %w", err)
	}
	if scan := e.Hooks.ImageScan; scan != nil {
		scan.LinkReusedScans(ctx)
	}
	if e.Hooks.ContainersStatus != nil {
		if err := e.Hooks.ContainersStatus(ctx); err != nil {
			e.logWarning("Container status refresh failed: " + err.Error())
		}
	}
	if err := e.runPostDeploymentCommand(ctx); err != nil {
		e.logWarning("Post deployment command failed: " + err.Error())
	}
	if e.Deployment.PullRequestID == 0 && e.Hooks.MaintenancePage != nil {
		if err := e.Hooks.MaintenancePage(ctx); err != nil {
			e.logWarning("Maintenance page update failed for " + e.Deployment.UUID + ": " + err.Error())
		}
	}
	if scan := e.Hooks.ImageScan; scan != nil {
		if err := scan.DispatchScanAfterStart(ctx); err != nil {
			e.logWarning("Image scan dispatch failed: " + err.Error())
		}
		scan.RefreshSecurity(ctx)
	}
	if e.Hooks.NextDeployment != nil {
		if err := e.Hooks.NextDeployment(ctx); err != nil {
			e.logWarning("Starting the next queued deployment failed: " + err.Error())
		}
	}
	if e.Deployment.PullRequestID != 0 {
		e.e07Status(ctx, "finished")
	}

	return nil
}

// fail is failDeployment() plus the error lines that the user reads.
func (e *Engine) fail(ctx context.Context, err error) error {
	var deploymentError *DeploymentError
	if errors.As(err, &deploymentError) && deploymentError.Message == ErrCancelled.Error() {
		return err
	}
	if e.Queue.Status().IsFinal() {
		return err
	}
	if setErr := e.Queue.SetStatus(StatusFailed); setErr != nil {
		return fmt.Errorf("mark the deployment failed: %w", setErr)
	}
	if e.App.BuildPack != "dockercompose" {
		e.logStderr("Deployment failed. Removing the new version of your application.")
		if removeErr := e.removeContainerWithTimeout(ctx, e.containerName); removeErr != nil {
			e.logWarning("Could not remove the new container: " + removeErr.Error())
		}
	}
	if e.Hooks.NextDeployment != nil {
		if nextErr := e.Hooks.NextDeployment(ctx); nextErr != nil {
			e.logWarning("Starting the next queued deployment failed: " + nextErr.Error())
		}
	}

	return err
}

// checkForCancellation is the check that every step runs before it changes the
// server.
func (e *Engine) checkForCancellation() error {
	if e.Queue.Status() == StatusCancelled {
		e.log("Deployment cancelled by user, stopping execution.")
		if err := e.Queue.SetStatus(StatusCancelled); err != nil {
			return err
		}

		return e01NewDeploymentError("%s", ErrCancelled)
	}

	return nil
}

// selectBuildServer chooses where the image is built. The build-server
// admission of the platform decides which server has a free slot; this core
// only handles the branches that do not need a build server.
func (e *Engine) selectBuildServer() error {
	e.buildServer = nil
	e.useBuildServer = false

	if e.App.BuildPack == "dockerimage" || e.App.BuildPack == "dockercompose" {
		return nil
	}
	if !e.App.Settings.IsBuildServerEnabled {
		return nil
	}

	return e01NewDeploymentError("dedicated build servers are not ported yet")
}

// networkHostFlags is networkHostFlags(): the --add-host flags of the
// containers on the destination network.
func (e *Engine) networkHostFlags(ctx context.Context) (string, error) {
	if !e.App.Settings.IncludeNetworkHostsInBuild {
		return "", nil
	}
	allContainers, err := e.run(ctx, "docker network inspect "+e01EscapeShellValue(e.Destination.Network)+" -f '{{json .Containers}}' ")
	if err != nil {
		return "", fmt.Errorf("list the containers of network %s: %w", e.Destination.Network, err)
	}
	if strings.TrimSpace(allContainers) == "" || strings.TrimSpace(allContainers) == "null" {
		return "", nil
	}

	return e.addHostFlags(allContainers), nil
}

// addHostFlags leaves out the short-lived containers, so a build cache does not
// depend on them.
func (e *Engine) addHostFlags(output string) string {
	containers, err := e01DecodeDockerJSONList(output)
	if err != nil {
		return ""
	}
	flags := []string{}
	for _, container := range containers {
		name, _ := container["Name"].(string)
		ip, _ := container["IPv4Address"].(string)
		if name == "" || ip == "" {
			continue
		}
		if name == "coolify-proxy" || name == "coolify-sentinel" || name == "coolify-proxy-errorpage" {
			continue
		}
		if e01IsGeneratedContainerName(name) {
			continue
		}
		if regexp.MustCompile(`-pr-\d+$`).MatchString(name) {
			continue
		}
		if strings.HasPrefix(name, "backup-of-") || strings.HasPrefix(name, "s3-restore-") {
			continue
		}
		flags = append(flags, "--add-host "+name+":"+strings.SplitN(ip, "/", 2)[0])
	}

	return strings.Join(flags, " ")
}

// detectBuildKitCapabilities is detectBuildKitCapabilities().
func (e *Engine) detectBuildKitCapabilities(ctx context.Context) error {
	server := e.buildServerOrSelf()
	name := "deployment server (" + server.Name + ")"
	if e.useBuildServer {
		name = "build server (" + server.Name + ")"
	}

	version, err := e.run(ctx, "docker version --format '{{.Server.Version}}'")
	if err != nil {
		e.log("Could not detect BuildKit capabilities on " + name + ": " + err.Error())
		e.buildKitSupported = false
		e.buildxAvailable = false
		e.buildSecretsSupported = false

		return nil
	}
	e.Server.DockerVersion = strings.TrimSpace(version)

	if !e01DockerVersionAtLeast(e.Server.DockerVersion, 18, 9) {
		e.log(fmt.Sprintf("Docker %s on %s does not support BuildKit (requires 18.09+).", e.Server.DockerVersion, name))

		return nil
	}

	buildx, err := e.run(ctx, "docker buildx version >/dev/null 2>&1 && echo 'available' || echo 'not-available'")
	if err == nil && strings.TrimSpace(buildx) == "available" {
		e.buildKitSupported = true
		e.buildxAvailable = true
		e.log(fmt.Sprintf("Docker %s with BuildKit and Buildx detected on %s.", e.Server.DockerVersion, name))

		return nil
	}

	test, err := e.run(ctx, "DOCKER_BUILDKIT=1 docker build --help 2>&1 | grep -q '\\-\\-progress' && echo 'supported' || echo 'not-supported'")
	if err == nil && strings.TrimSpace(test) == "supported" {
		e.buildKitSupported = true
		e.log(fmt.Sprintf("Docker %s with BuildKit support detected on %s.", e.Server.DockerVersion, name))

		return nil
	}
	e.log(fmt.Sprintf("Docker %s on %s does not support BuildKit. Build output progress will be limited.", e.Server.DockerVersion, name))

	return nil
}

func (e *Engine) buildServerOrSelf() *Server {
	if e.useBuildServer && e.buildServer != nil {
		return e.buildServer
	}

	return &e.Server
}

func (e *Engine) run(ctx context.Context, lines ...string) (string, error) {
	if len(lines) == 0 {
		return "", nil
	}
	if e.Transport == nil {
		return "", errors.New("deploy: no transport")
	}
	e.batch++

	return e.Transport.Run(ctx, lines)
}

func (e *Engine) runOne(ctx context.Context, command string) (string, error) {
	if e.Transport == nil {
		return "", errors.New("deploy: no transport")
	}
	e.batch++

	return e.Transport.RunCommand(ctx, command)
}

func (e *Engine) writeHostFile(ctx context.Context, path string, content string) error {
	if e.Transport == nil {
		return errors.New("deploy: no transport")
	}

	return e.Transport.WriteFile(ctx, path, content)
}

func (e *Engine) writeHelperFile(ctx context.Context, path string, content string) error {
	if e.Transport == nil {
		return errors.New("deploy: no transport")
	}

	return e.Transport.WriteHelperFile(ctx, e.Deployment.UUID, path, content)
}

func (e *Engine) log(message string) {
	e.logAt(message, "stdout", false)
}

func (e *Engine) logStderr(message string) {
	e.logAt(message, "stderr", false)
}

func (e *Engine) logHidden(message string) {
	e.logAt(message, "stdout", true)
}

func (e *Engine) logWarning(message string) {
	e.logAt(message, "stderr", true)
}

func (e *Engine) logAt(message string, entryType string, hidden bool) {
	if e.Queue == nil {
		return
	}
	_ = e.Queue.AppendLog(LogEntry{
		Output:    strings.TrimSpace(message),
		Type:      entryType,
		Timestamp: e.Now,
		Hidden:    hidden,
		Batch:     e.batch,
	})
}

// validateDeploymentEnvironmentVariableKeys warns about keys that the shell
// cannot read, without stopping the deployment.
func (e *Engine) validateDeploymentEnvironmentVariableKeys() error {
	validKey := regexp.MustCompile(`\A[A-Za-z_][A-Za-z0-9_.]*\z`)
	for _, variable := range e.App.EnvironmentVariables {
		if validKey.MatchString(variable.Key) {
			continue
		}
		suggested := regexp.MustCompile(`[^A-Za-z0-9_]`).ReplaceAllString(variable.Key, "_")
		if suggested != "" && suggested[0] >= '0' && suggested[0] <= '9' {
			suggested = "_" + suggested
		}
		if variable.IsBuildtime {
			e.logStderr("⚠️ Build-time variable " + variable.Key + " uses a name that new variables cannot use. It is skipped during the build.")
		} else if variable.IsRuntime {
			e.logStderr("⚠️ Runtime variable " + variable.Key + " uses a name that new variables cannot use. It is still passed to the container, but shell scripts cannot read it.")
		}
		e.log("   Suggested name: " + suggested)
	}

	return nil
}

func e01IsGeneratedContainerName(name string) bool {
	return regexp.MustCompile(`\A(.+)-[0-9]{8}T[0-9]{6}\z`).MatchString(name)
}
