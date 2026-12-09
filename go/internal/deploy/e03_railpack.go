package deploy

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"app/internal/docker"
)

const (
	e03RailpackRepositoryConfigPath = "railpack.json"
	e03RailpackGeneratedConfigPath  = ".coolify/railpack.generated.json"
	e03BuildScriptPath              = "/artifacts/build.sh"
	e03RailpackBuilderName          = "coolify-railpack"
)

// e03ReservedDockerClientEnvKeys are DOCKER_CLIENT_ENV_KEYS: a build-time
// variable with one of these names would move the Docker CLI away from the
// helper's plugins, so a Railpack build leaves it out.
var e03ReservedDockerClientEnvKeys = map[string]bool{
	"BUILDKIT_HOST": true, "BUILDX_BUILDER": true, "BUILDX_CONFIG": true,
	"DOCKER_API_VERSION": true, "DOCKER_BUILDKIT": true, "DOCKER_CERT_PATH": true,
	"DOCKER_CLI_EXPERIMENTAL": true, "DOCKER_CONFIG": true, "DOCKER_CONTEXT": true,
	"DOCKER_HOST": true, "DOCKER_TLS": true, "DOCKER_TLS_VERIFY": true,
}

func e03IsReservedDockerClientEnvKey(key string) bool {
	return e03ReservedDockerClientEnvKeys[strings.ToUpper(key)]
}

// e03DeployRailpack is deploy_railpack_buildpack(): prepare the helper, import
// the repository, write the build-time environment, build the image with the
// Railpack BuildKit frontend, then start the Compose stack.
func (e *Engine) e03DeployRailpack(ctx context.Context) error {
	e.log("Starting deployment of " + e.App.GitRepository + ":" + e.App.GitBranch + " to " + e.Server.Name + ".")

	if err := e.prepareBuilderImage(ctx); err != nil {
		return err
	}
	if err := e.e03CheckGitIfBuildNeeded(ctx); err != nil {
		return err
	}
	e.e03GenerateImageNames()
	if !e.Deployment.ForceRebuild {
		local, err := e.e03CheckImageLocallyOrRemotely(ctx)
		if err != nil {
			return err
		}
		if skip, err := e.e03ShouldSkipBuild(ctx, local); err != nil || skip {
			return err
		}
	}
	saveKnownHosts := func(lines []string) error {
		if e.Hooks.SaveGitSSHKnownHosts == nil {
			return nil
		}

		return e.Hooks.SaveGitSSHKnownHosts(ctx, lines)
	}
	if err := e.CloneRepository(ctx, e.e03GitImporter(), saveKnownHosts); err != nil {
		return err
	}
	if err := e.e03CleanupGit(ctx); err != nil {
		return err
	}
	if err := e.generateComposeFile(ctx); err != nil {
		return err
	}
	if err := e.e03SaveBuildtimeEnvironmentVariables(ctx); err != nil {
		return err
	}
	if err := e.e03BuildRailpackImage(ctx); err != nil {
		return err
	}
	if err := e.saveRuntimeEnvironmentVariables(ctx); err != nil {
		return err
	}
	if err := e.e03PushToDockerRegistry(); err != nil {
		return err
	}

	return e.rollingUpdate(ctx)
}

// e03GenerateImageNames is generate_image_names() for a Railpack deployment of
// the base branch without a registry image.
func (e *Engine) e03GenerateImageNames() {
	tag := e.Deployment.Commit
	if len(tag) > 128 {
		tag = tag[:128]
	}
	e.dockerImageTag = tag
	e.productionImageName = e.App.UUID + ":" + tag
}

// e03CheckImageLocallyOrRemotely is check_image_locally_or_remotely().
func (e *Engine) e03CheckImageLocallyOrRemotely(ctx context.Context) (string, error) {
	output, err := e.runOne(ctx, "docker images -q "+e.productionImageName+" 2>/dev/null")
	if err != nil {
		return "", fmt.Errorf("look for the image %s: %w", e.productionImageName, err)
	}
	if strings.TrimSpace(output) != "" || e.App.DockerRegistryImageName == "" {
		return output, nil
	}

	// A registry image that is not on the server is pulled; the registry
	// credentials of a private image are a follow-up.
	return "", e01NewDeploymentError("pulling %s from a Docker registry is not ported yet", e.productionImageName)
}

// e03ShouldSkipBuild is should_skip_build() when the image of the commit is
// already on the server.
func (e *Engine) e03ShouldSkipBuild(ctx context.Context, localImage string) (bool, error) {
	if strings.TrimSpace(localImage) == "" {
		e.log("Image not found (" + e.productionImageName + "). Building new image.")

		return false, nil
	}
	e.log("Image found (" + e.productionImageName + ") with the same Git Commit SHA. Build step skipped.")
	if err := e.generateComposeFile(ctx); err != nil {
		return false, err
	}
	if err := e.saveRuntimeEnvironmentVariables(ctx); err != nil {
		return false, err
	}
	if err := e.e03PushToDockerRegistry(); err != nil {
		return false, err
	}
	if err := e.rollingUpdate(ctx); err != nil {
		return false, err
	}

	return true, nil
}

// e03PushToDockerRegistry is push_to_docker_registry(); a registry port is a
// follow-up, so a deployment that needs it stops instead of pushing nothing.
func (e *Engine) e03PushToDockerRegistry() error {
	if e.App.DockerRegistryImageName == "" {
		return nil
	}

	return e01NewDeploymentError("pushing to a Docker registry is not ported yet")
}

// e03BuildRailpackImage is build_railpack_image(): plan the build with
// `railpack prepare`, then build the plan with the Railpack BuildKit frontend.
func (e *Engine) e03BuildRailpackImage(ctx context.Context) error {
	if !e.buildxAvailable {
		return e01NewDeploymentError("Railpack deployments require the Docker buildx CLI plugin on the build server")
	}
	helperBuildx, err := e.runOne(ctx, e01ExecuteInDocker(e.Deployment.UUID, "DOCKER_CONFIG=/root/.docker docker buildx version >/dev/null 2>&1 && echo available || echo not-available"))
	if err != nil {
		return fmt.Errorf("check buildx in the helper: %w", err)
	}
	if strings.TrimSpace(helperBuildx) != "available" {
		return e01NewDeploymentError("Railpack deployments require the Docker buildx CLI plugin inside the Coolify helper container")
	}

	variables := e.e03RailpackBuildVariables()
	configPath := e.e03GenerateRailpackConfigFile(ctx)
	prepare := e.e03RailpackPrepareCommand(variables, configPath)

	e.log("Generating Railpack build plan.")
	if _, err := e.runOne(ctx, e01ExecuteInDocker(e.Deployment.UUID, prepare)); err != nil {
		return fmt.Errorf("generate the Railpack build plan: %w", err)
	}
	plan, err := e.runOne(ctx, e01ExecuteInDocker(e.Deployment.UUID, "cat /artifacts/railpack-plan.json"))
	if err != nil {
		return fmt.Errorf("read the Railpack build plan: %w", err)
	}
	if plan = strings.TrimSpace(plan); plan != "" {
		e.logHidden("Final Railpack plan: " + plan)
	}

	e.logHidden("Building docker image with Railpack.")
	command := e.e03RailpackBuildCommand(e.productionImageName, variables)
	encoded := base64.StdEncoding.EncodeToString([]byte(command))
	if _, err := e.runOne(ctx, e01ExecuteInDocker(e.Deployment.UUID, "echo '"+encoded+"' | base64 -d | tee "+e03BuildScriptPath+" > /dev/null")); err != nil {
		return fmt.Errorf("write the Railpack build script: %w", err)
	}
	if _, err := e.runOne(ctx, e01ExecuteInDocker(e.Deployment.UUID, "cat "+e03BuildScriptPath)); err != nil {
		return fmt.Errorf("read the Railpack build script: %w", err)
	}
	if _, err := e.runOne(ctx, e01ExecuteInDocker(e.Deployment.UUID, "bash "+e03BuildScriptPath)); err != nil {
		return fmt.Errorf("run the Railpack build: %w", err)
	}

	return nil
}

// e03RailpackBuildVariables is railpack_build_variables(): the build-time
// variables of the user, the install command, the apt packages, then the
// Coolify variables.
func (e *Engine) e03RailpackBuildVariables() []keyValue {
	variables := []keyValue{}
	put := func(key, value string) {
		for i := range variables {
			if variables[i].key == key {
				variables[i].value = value

				return
			}
		}
		variables = append(variables, keyValue{key: key, value: value})
	}

	for _, variable := range e.App.EnvironmentVariables {
		if !variable.IsBuildtime || e03IsBuildpackControlVariable(variable.Key) {
			continue
		}
		if value := e03NormalizeBuildVariableValue(variable); value != "" {
			put(variable.Key, value)
		}
	}
	for _, variable := range e.App.EnvironmentVariables {
		if !strings.HasPrefix(variable.Key, "RAILPACK_") {
			continue
		}
		if value := e03NormalizeBuildVariableValue(variable); value != "" {
			put(variable.Key, value)
		}
	}

	variables = e03WithoutDottedBuildVariables(variables)
	if e.App.InstallCommand != "" {
		put("RAILPACK_INSTALL_CMD", e.App.InstallCommand)
	}
	variables = e03MergeRailpackDeployAptPackages(variables)
	for _, pair := range e.generateCoolifyEnvVariables(true) {
		if pair.value != "" {
			put(pair.key, pair.value)
		}
	}

	return variables
}

// e03NormalizeBuildVariableValue is normalize_resolved_build_variable_value(),
// without the remote secret managers of X-03.
func e03NormalizeBuildVariableValue(variable EnvironmentVariable) string {
	value := variable.Value
	if variable.IsLiteral {
		value = strings.Trim(value, "'")
	}

	return value
}

// e03WithoutDottedBuildVariables is withoutDottedBuildVariables(): a shell
// cannot pass a dotted name to a build, so it is skipped.
func e03WithoutDottedBuildVariables(variables []keyValue) []keyValue {
	result := make([]keyValue, 0, len(variables))
	for _, pair := range variables {
		if !strings.Contains(pair.key, ".") {
			result = append(result, pair)
		}
	}

	return result
}

// e03MergeRailpackDeployAptPackages is merge_railpack_deploy_apt_packages(): the
// `...` entry keeps the packages that Railpack generates, and curl and wget are
// always available.
func e03MergeRailpackDeployAptPackages(variables []keyValue) []keyValue {
	packages := []string{}
	for i := range variables {
		if variables[i].key != "RAILPACK_DEPLOY_APT_PACKAGES" {
			continue
		}
		packages = strings.Fields(variables[i].value)

		break
	}
	has := func(wanted string) bool {
		for _, value := range packages {
			if value == wanted {
				return true
			}
		}

		return false
	}
	if !has("...") {
		packages = append([]string{"..."}, packages...)
	}
	for _, name := range []string{"curl", "wget"} {
		if !has(name) {
			packages = append(packages, name)
		}
	}
	value := strings.Join(packages, " ")
	for i := range variables {
		if variables[i].key == "RAILPACK_DEPLOY_APT_PACKAGES" {
			variables[i].value = value

			return variables
		}
	}

	return append(variables, keyValue{key: "RAILPACK_DEPLOY_APT_PACKAGES", value: value})
}

// e03RailpackPrepareCommand is railpack_prepare_command().
func (e *Engine) e03RailpackPrepareCommand(variables []keyValue, configPath string) string {
	command := "railpack prepare"
	if e.App.BuildCommand != "" {
		command += " --build-cmd " + e01EscapeShellValue(e.App.BuildCommand)
	}
	if e.App.StartCommand != "" {
		command += " --start-cmd " + e01EscapeShellValue(e.App.StartCommand)
	}
	if len(variables) > 0 {
		args := make([]string, 0, len(variables))
		for _, pair := range variables {
			args = append(args, "--env "+e01EscapeShellValue(pair.key+"="+pair.value))
		}
		command += " " + strings.Join(args, " ")
	}
	if configPath != "" {
		command += " --config-file " + e01EscapeShellValue(configPath)
	}

	return command + " --plan-out /artifacts/railpack-plan.json " + e.workdir
}

// e03RailpackBuildCommand is railpack_build_command().
func (e *Engine) e03RailpackBuildCommand(imageName string, all []keyValue) string {
	variables := make([]keyValue, 0, len(all))
	for _, pair := range all {
		if !e03IsReservedDockerClientEnvKey(pair.key) {
			variables = append(variables, pair)
		}
	}

	cacheArgs := "--build-arg cache-key='" + e.App.UUID + "'"
	if e.Deployment.ForceRebuild {
		cacheArgs = "--no-cache"
	} else if len(variables) > 0 {
		cacheArgs += " --build-arg secrets-hash=" + e.e03SecretsHash(variables)
	}

	controlVariables := make([]keyValue, 0, len(variables))
	for _, pair := range variables {
		if e03IsBuildpackControlVariable(pair.key) {
			controlVariables = append(controlVariables, pair)
		}
	}
	environmentPrefix := ""
	if len(controlVariables) > 0 {
		assignments := make([]string, 0, len(controlVariables))
		for _, pair := range controlVariables {
			assignments = append(assignments, e01EscapeShellValue(pair.key+"="+pair.value))
		}
		environmentPrefix = "env " + strings.Join(assignments, " ") + " "
	}
	secretFlags := ""
	if len(variables) > 0 {
		flags := make([]string, 0, len(variables))
		for _, pair := range variables {
			flags = append(flags, "--secret "+e01EscapeShellValue("id="+pair.key+",env="+pair.key))
		}
		secretFlags = " " + strings.Join(flags, " ")
	}

	frontendImage := `ghcr.io/railwayapp/railpack-frontend:v${RAILPACK_VERSION:-$(railpack --version | cut -d " " -f 3)}`
	build := environmentPrefix + "DOCKER_CONFIG=" + e03HelperDockerConfig +
		" docker buildx build --builder " + e03RailpackBuilderName +
		" " + e.addHosts + " --network host" +
		` --build-arg BUILDKIT_SYNTAX="` + frontendImage + `"` +
		" " + cacheArgs + secretFlags +
		" -f /artifacts/railpack-plan.json" +
		" --progress plain" +
		" --load" +
		" -t " + imageName +
		" " + e.workdir

	return "DOCKER_CONFIG=" + e03HelperDockerConfig + " docker buildx create --name " + e03RailpackBuilderName + " --driver docker-container 2>/dev/null || true" +
		"\n" + docker.RailpackBuilderLockedScript(docker.RailpackBuilderBootstrapScript()+"; ("+e.e03WrapBuildCommandWithEnvExport(build)+")")
}

// e03WrapBuildCommandWithEnvExport is wrap_build_command_with_env_export(): the
// build-time file is sourced, so values such as APP_URL=$COOLIFY_URL work.
func (e *Engine) e03WrapBuildCommandWithEnvExport(buildCommand string) string {
	buildCommand = "export DOCKER_CONFIG=" + e03HelperDockerConfig + " && " + buildCommand
	if !e.e03UseBuildtimeEnvironmentLauncher {
		return "cd " + e.workdir + " && set -a && source " + e03BuildTimeEnvPath + " && set +a && " + buildCommand
	}

	return "cd " + e.workdir + " && bash " + e03BuildTimeEnvLauncherPath + " /bin/bash -c " + e03EscapeBashEnvValue(buildCommand)
}

// e03SecretsHash is generate_secrets_hash(): the hash of the sorted variables,
// keyed with APP_KEY so the Docker build cache survives across deployments.
func (e *Engine) e03SecretsHash(variables []keyValue) string {
	sorted := make([]keyValue, len(variables))
	copy(sorted, variables)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].key < sorted[j].key })

	parts := make([]string, 0, len(sorted))
	for _, pair := range sorted {
		parts = append(parts, pair.key+"="+pair.value)
	}
	mac := hmac.New(sha256.New, []byte(e.AppKey))
	mac.Write([]byte(strings.Join(parts, "|")))

	return hex.EncodeToString(mac.Sum(nil))
}

// e03GenerateRailpackConfigFile is generate_railpack_config_file(): a repository
// railpack.json is merged with the (empty) overrides and written to the checkout.
func (e *Engine) e03GenerateRailpackConfigFile(ctx context.Context) string {
	path := e.workdir + "/" + e03RailpackGeneratedConfigPath
	exists, err := e.runOne(ctx, e01ExecuteInDocker(e.Deployment.UUID, "test -f "+e.workdir+"/"+e03RailpackRepositoryConfigPath+" && echo 'exists' || echo 'missing'"))
	if err != nil || strings.TrimSpace(exists) != "exists" {
		return ""
	}

	contents, err := e.runOne(ctx, e01ExecuteInDocker(e.Deployment.UUID, "cat "+e.workdir+"/"+e03RailpackRepositoryConfigPath))
	if err != nil {
		return ""
	}
	repositoryConfig := map[string]any{}
	if strings.TrimSpace(contents) != "" {
		if json.Unmarshal([]byte(contents), &repositoryConfig) != nil {
			e.logWarning("Invalid repository railpack.json: expected a JSON object.")
			return ""
		}
	}
	if _, hasSchema := repositoryConfig["$schema"]; !hasSchema {
		repositoryConfig["$schema"] = "https://schema.railpack.com"
	}
	encoded, err := json.MarshalIndent(repositoryConfig, "", "    ")
	if err != nil {
		e.logWarning("Could not encode the generated Railpack config: " + err.Error())
		return ""
	}
	if _, err := e.runOne(ctx, e01ExecuteInDocker(e.Deployment.UUID, "mkdir -p "+e.workdir+"/.coolify")); err != nil {
		return ""
	}
	if err := e.e03WriteArtifact(ctx, path, string(encoded)); err != nil {
		return ""
	}

	return e03RailpackGeneratedConfigPath
}
