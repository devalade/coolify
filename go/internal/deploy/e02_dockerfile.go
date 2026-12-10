package deploy

import (
	"context"
	"fmt"
	"regexp"
	"strings"
)

// E-02: the Dockerfile build pack. The pipeline prepares the helper, reads the
// commit of the branch, clones the repository, builds the Dockerfile into an
// image, and then runs the same rolling update as the other build packs.

var (
	e02FilePathPattern = regexp.MustCompile(`\A/[a-zA-Z0-9._\-/~@+]+\z`)
	e02TargetPattern   = regexp.MustCompile(`\A[a-zA-Z0-9][a-zA-Z0-9._-]*\z`)
)

// e02ValidatePathField is validatePathField().
func e02ValidatePathField(value string, fieldName string) (string, error) {
	if !e02FilePathPattern.MatchString(value) {
		return "", e01NewDeploymentError("Invalid %s: contains forbidden characters.", fieldName)
	}
	if strings.Contains(value, "..") {
		return "", e01NewDeploymentError("Invalid %s: path traversal detected.", fieldName)
	}

	return value, nil
}

// e02DeployDockerfileBuildPack is deploy_dockerfile_buildpack().
func (e *Engine) e02DeployDockerfileBuildPack(ctx context.Context) error {
	e.log("Starting deployment of " + e.App.GitRepository + ":" + e.App.GitBranch + " to " + e.Server.Name + ".")

	if err := e.e02ResolveDockerfileLocation(); err != nil {
		return err
	}
	if err := e.prepareBuilderImage(ctx); err != nil {
		return err
	}
	if err := e.e02CheckGitIfBuildNeeded(ctx); err != nil {
		return err
	}
	e.e02GenerateImageNames()
	if err := e.CloneRepository(ctx, e.e02RepositoryImporter(), e02NoKnownHosts()); err != nil {
		return err
	}

	if !e.Deployment.ForceRebuild {
		found, err := e.e02CheckImageLocallyOrRemotely(ctx)
		if err != nil {
			return err
		}
		if found {
			buildRequired := false
			if e.Hooks.RequiresBuild != nil {
				buildRequired, err = e.Hooks.RequiresBuild(ctx)
				if err != nil {
					return fmt.Errorf("read the pending deployment configuration: %w", err)
				}
			}
			if !buildRequired {
				return e.e02SkipBuild(ctx)
			}
			e.log("Build configuration changed. Rebuilding image.")
		}
	}
	e.log("Image not found (" + e.productionImageName + "). Building new image.")
	if e.App.Settings.DisableBuildCache {
		e.Deployment.ForceRebuild = true
	}

	if err := e.validateDeploymentEnvironmentVariableKeys(); err != nil {
		return err
	}
	if err := e.e02CleanupGit(ctx); err != nil {
		return err
	}
	if err := e.generateComposeFile(ctx); err != nil {
		return err
	}
	if err := e.e02SaveBuildtimeEnvironmentVariables(ctx); err != nil {
		return err
	}
	buildArgs := e.e02BuildArgs()
	if err := e.e02AddBuildEnvVariablesToDockerfile(ctx); err != nil {
		return err
	}
	if err := e.e02BuildImage(ctx, buildArgs); err != nil {
		return err
	}
	if scan := e.Hooks.ImageScan; scan != nil {
		_ = scan.RememberDockerfileBaseImage(ctx, e.e02Dockerfile)
	}
	if err := e.saveRuntimeEnvironmentVariables(ctx); err != nil {
		return err
	}
	if err := e.e02PushToDockerRegistry(ctx); err != nil {
		return err
	}

	return e.rollingUpdate(ctx)
}

// e02SkipBuild is should_skip_build() for a server that already has the image:
// deploy what is on the server instead of building it again. The configuration
// diff of pendingDeploymentConfigurationDiff() is not ported yet, so a found
// image always skips the build.
func (e *Engine) e02SkipBuild(ctx context.Context) error {
	e.log("Image found (" + e.productionImageName + ") with the same Git Commit SHA. Build step skipped.")
	if err := e.generateComposeFile(ctx); err != nil {
		return err
	}
	if err := e.saveRuntimeEnvironmentVariables(ctx); err != nil {
		return err
	}
	if err := e.e02PushToDockerRegistry(ctx); err != nil {
		return err
	}

	return e.rollingUpdate(ctx)
}

// e02ResolveDockerfileLocation is the dockerfile_location of the deployment.
func (e *Engine) e02ResolveDockerfileLocation() error {
	if e.App.DockerfileLocation == "" {
		e.App.DockerfileLocation = "/Dockerfile"

		return nil
	}
	location, err := e02ValidatePathField(e.App.DockerfileLocation, "dockerfile_location")
	if err != nil {
		return err
	}
	e.App.DockerfileLocation = location

	return nil
}

// e02CheckGitIfBuildNeeded is check_git_if_build_needed(): read the head of the
// branch, accept the host key that SSH learned, and pin the commit to build.
func (e *Engine) e02CheckGitIfBuildNeeded(ctx context.Context) error {
	output, err := e.runOne(ctx, e01ExecuteInDocker(e.Deployment.UUID, e.e02LsRemoteCommand()))
	if err != nil {
		return fmt.Errorf("read the head of branch %s of %s: %w", e.App.GitBranch, e.App.GitRepository, err)
	}
	if _, err := e.runOne(ctx, e01ExecuteInDocker(e.Deployment.UUID, "cat "+e01GitKnownHostsFile(e.Deployment.UUID))); err != nil {
		e.logHidden("Could not read the SSH known hosts of the deployment: " + err.Error())
	}

	commit := strings.TrimSpace(e.Deployment.Commit)
	if commit == "" || commit == "HEAD" {
		if !e.Deployment.Rollback {
			if sha := e02BranchHeadSHA(output); sha != "" {
				e.Deployment.Commit = sha
			}
		}
	}
	e.e02SetCoolifyVariables()

	return nil
}

// e02SetCoolifyVariables is set_coolify_variables(): the COOLIFY_* assignment
// that the `docker compose up` of the deployment passes to Compose.
func (e *Engine) e02SetCoolifyVariables() {
	variables := ""
	if e.App.Settings.IncludeSourceCommitInBuild {
		variables += "SOURCE_COMMIT=" + e01EscapeShellValue(e.Deployment.Commit) + " "
	}
	if url, hosts := e.e02DomainVariables(); url != "" {
		if e.App.ComposeParsingVersion >= 3 {
			variables += "COOLIFY_URL=" + e01EscapeShellValue(url) + " "
			variables += "COOLIFY_FQDN=" + e01EscapeShellValue(hosts) + " "
		} else {
			variables += "COOLIFY_URL=" + e01EscapeShellValue(hosts) + " "
			variables += "COOLIFY_FQDN=" + e01EscapeShellValue(url) + " "
		}
	}
	if e.e07Branch() != "" {
		variables += "COOLIFY_BRANCH=" + e01EscapeShellValue(e.e07Branch()) + " "
	}
	variables += "COOLIFY_RESOURCE_UUID=" + e01EscapeShellValue(e.App.UUID) + " "

	e.coolifyVariables = variables
}

// e02DomainVariables are the COOLIFY_URL and COOLIFY_FQDN values: the domains
// without their port, and their host names.
func (e *Engine) e02DomainVariables() (string, string) {
	domains := e01SplitList(e.e07Domains())
	if len(domains) == 0 {
		return "", ""
	}
	urls := make([]string, 0, len(domains))
	for _, domain := range domains {
		urls = append(urls, e02WithoutPort(domain))
	}

	return strings.Join(urls, ","), e.hostsFromFqdn()
}

// e02WithoutPort is Url::withPort(null): the domain without its port.
func e02WithoutPort(domain string) string {
	scheme := ""
	rest := domain
	if index := strings.Index(rest, "://"); index >= 0 {
		scheme = rest[:index+3]
		rest = rest[index+3:]
	}
	end := len(rest)
	if index := strings.IndexAny(rest, "/?#"); index >= 0 {
		end = index
	}
	authority := rest[:end]
	tail := rest[end:]
	if index := strings.LastIndex(authority, ":"); index >= 0 && !strings.Contains(authority[index+1:], ":") {
		authority = authority[:index]
	}

	return scheme + authority + tail
}

// e02GenerateImageNames is generate_image_names() for a Dockerfile deployment
// without an inline Dockerfile: the commit is the tag.
func (e *Engine) e02GenerateImageNames() {
	tag := e.Deployment.Commit
	if len(tag) > 128 {
		tag = tag[:128]
	}
	e.dockerImageTag = tag
	name := e.App.UUID
	if e.App.DockerRegistryImageName != "" {
		name = e.App.DockerRegistryImageName
	}
	e.productionImageName = name + ":" + tag
}

// e02RepositoryImporter is the importer of the public clone of the build pack.
func (e *Engine) e02RepositoryImporter() RepositoryImporter {
	return func(_ context.Context, baseDir string, commit string) ([]string, error) {
		command := e.e02GitImportCommand(baseDir, commit)

		return []string{e01ExecuteInDocker(e.Deployment.UUID, command)}, nil
	}
}

// e02NoKnownHosts keeps the read of the known hosts of the clone, whose lines a
// source helper (P-13) saves on the application.
func e02NoKnownHosts() func([]string) error {
	return func([]string) error { return nil }
}

// e02CheckImageLocallyOrRemotely is check_image_locally_or_remotely().
func (e *Engine) e02CheckImageLocallyOrRemotely(ctx context.Context) (bool, error) {
	output, err := e.runOne(ctx, "docker images -q "+e.productionImageName+" 2>/dev/null")
	if err != nil {
		return false, fmt.Errorf("look for the image %s: %w", e.productionImageName, err)
	}
	if strings.TrimSpace(output) != "" {
		return true, nil
	}
	if e.App.DockerRegistryImageName == "" {
		return false, nil
	}

	e.log("Image (" + e.productionImageName + ") not found on the server. Pulling it from the Docker registry.")
	if _, err := e.runOne(ctx, "docker pull "+e01EscapeShellValue(e.productionImageName)+" 2>/dev/null"); err != nil {
		return false, nil
	}
	output, err = e.runOne(ctx, "docker images -q "+e.productionImageName+" 2>/dev/null")
	if err != nil {
		return false, fmt.Errorf("look for the pulled image %s: %w", e.productionImageName, err)
	}

	return strings.TrimSpace(output) != "", nil
}

// e02CleanupGit is cleanup_git().
func (e *Engine) e02CleanupGit(ctx context.Context) error {
	if _, err := e.runOne(ctx, e01ExecuteInDocker(e.Deployment.UUID, "rm -fr "+e.basedir+"/.git")); err != nil {
		return fmt.Errorf("remove the Git history of the checkout: %w", err)
	}

	return nil
}

// e02BuildImage is build_image() for the Dockerfile build pack.
func (e *Engine) e02BuildImage(ctx context.Context, buildArgs []string) error {
	if e.buildSecretsSupported {
		return e01NewDeploymentError("build secrets are not ported yet (E-02)")
	}

	e.log("----------------------------------------")
	if e.App.Settings.DisableBuildCache {
		e.log("Docker build cache is disabled. It will not be used during the build process.")
	}
	e.log("Building docker image started.")
	e.log("To check the current progress, click on Show Debug Logs.")

	buildTarget := ""
	if e.App.DockerfileTargetBuild != "" {
		target, err := e02ValidateDockerfileTarget(e.App.DockerfileTargetBuild)
		if err != nil {
			return err
		}
		buildTarget = " --target " + target + " "
	}
	args := strings.Join(buildArgs, " ")
	noCache := ""
	if e.Deployment.ForceRebuild {
		noCache = "--no-cache "
	}

	var command string
	switch {
	case e.buildKitSupported:
		command = "DOCKER_BUILDKIT=1 docker build " + noCache + buildTarget + " " + e.addHosts +
			" --network host -f " + e.workdir + e.App.DockerfileLocation +
			" --progress plain -t " + e.productionImageName + " " + args + " " + e.workdir
	default:
		command = "docker build " + noCache + buildTarget + " " + e.addHosts +
			" --network host -f " + e.workdir + e.App.DockerfileLocation +
			" " + args + " -t " + e.productionImageName + " " + e.workdir
	}
	// The build-time values come from the file that the build script sources.
	command = "export DOCKER_CONFIG=" + e02HelperDockerConfig + " && " + command
	command = "cd " + e.workdir + " && set -a && source " + e02BuildTimeEnvPath + " && set +a && " + command

	encoded := e01Base64Of(command)
	write := e01ExecuteInDocker(e.Deployment.UUID, "echo '"+encoded+"' | base64 -d | tee "+e02BuildScriptPath+" > /dev/null")
	if _, err := e.runOne(ctx, write); err != nil {
		return fmt.Errorf("write the build script: %w", err)
	}
	if _, err := e.runOne(ctx, e01ExecuteInDocker(e.Deployment.UUID, "cat "+e02BuildScriptPath)); err != nil {
		return fmt.Errorf("read the build script: %w", err)
	}
	if _, err := e.runOne(ctx, e01ExecuteInDocker(e.Deployment.UUID, "bash "+e02BuildScriptPath)); err != nil {
		return fmt.Errorf("build the Dockerfile image: %w", err)
	}
	e.log("Building docker image completed.")

	return nil
}

// e02ValidateDockerfileTarget is the dockerfile_target_build validation.
func e02ValidateDockerfileTarget(value string) (string, error) {
	if !e02TargetPattern.MatchString(value) {
		return "", e01NewDeploymentError("Invalid dockerfile_target_build: contains forbidden characters.")
	}

	return value, nil
}

// e02PushToDockerRegistry is push_to_docker_registry(): only an application with
// a registry image name pushes its build.
func (e *Engine) e02PushToDockerRegistry(ctx context.Context) error {
	if e.App.DockerRegistryImageName == "" || e.App.BuildPack == "dockerimage" {
		return nil
	}
	e.log("----------------------------------------")
	e.log("Pushing image to docker registry (" + e.productionImageName + ").")
	if _, err := e.runOne(ctx, e01ExecuteInDocker(e.Deployment.UUID, "docker push "+e01EscapeShellValue(e.productionImageName))); err != nil {
		return fmt.Errorf("push the image %s to the registry: %w", e.productionImageName, err)
	}
	if e.App.DockerRegistryImageTag == "" {
		return nil
	}
	tag := e.App.DockerRegistryImageName + ":" + e.App.DockerRegistryImageTag
	e.log("Tagging and pushing image with " + e.App.DockerRegistryImageTag + " tag.")
	if _, err := e.runOne(ctx, e01ExecuteInDocker(e.Deployment.UUID, "docker tag "+e01EscapeShellValue(e.productionImageName)+" "+e01EscapeShellValue(tag))); err != nil {
		e.logHidden("Could not tag the image " + tag + ": " + err.Error())
	}
	if _, err := e.runOne(ctx, e01ExecuteInDocker(e.Deployment.UUID, "docker push "+e01EscapeShellValue(tag))); err != nil {
		e.logHidden("Could not push the image " + tag + ": " + err.Error())
	}

	return nil
}
