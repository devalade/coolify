package deploy

import (
	"context"
	"strings"
)

// E-05: the Docker Compose build pack. Coolify reads the Compose file from the
// repository on the server, parses it into the file it deploys, builds the
// services that carry a build section, pulls the registry images, and starts
// the project with `docker compose up`.

// e05State is the Compose-specific state of one deployment. The core Engine
// already holds the paths, the image names and the generated Compose file.
type e05State struct {
	// raw is the Compose file read from the repository, which the parser and
	// the build fingerprint read.
	raw string
	// location is the Compose file path inside the repository.
	location string
	// parsed is the Compose file that this deployment deploys: the parser
	// output with the env files and the build fingerprint.
	parsed map[string]any
	// services is the service order of the Compose file, which the SERVICE_NAME
	// variables and the volume checks follow.
	services []string
	// buildEnvironment is the build-time variables, in the order they are
	// written to build-time.env.
	buildEnvironment []keyValue
	// buildArgs is the Docker build arguments of the user's build-time
	// variables, empty when there are none.
	buildArgs string
	// fingerprint identifies every input that changes a Compose build.
	fingerprint string
	// storageNames are the persistent volumes that the resource still has.
	storageNames []string
}

// e05DeployDockerComposeBuildPack is deploy_docker_compose_buildpack().
func (e *Engine) e05DeployDockerComposeBuildPack(ctx context.Context) error {
	e.e05 = &e05State{location: "/docker-compose.yaml"}
	if e.App.DockerComposeLocation != "" {
		location, err := e02ValidatePathField(e.App.DockerComposeLocation, "docker_compose_location")
		if err != nil {
			return err
		}
		e.e05.location = location
	}

	e.log("Starting deployment of " + e.App.Name + " to " + e.Server.Name + ".")

	if err := e.prepareBuilderImage(ctx); err != nil {
		return err
	}
	if err := e.e02CheckGitIfBuildNeeded(ctx); err != nil {
		return err
	}
	if err := e.CloneRepository(ctx, e.e05DockerImporter(), e02NoKnownHosts()); err != nil {
		return err
	}
	e.e05GenerateImageNames()
	if err := e.e02CleanupGit(ctx); err != nil {
		return err
	}
	if err := e.validateDeploymentEnvironmentVariableKeys(); err != nil {
		return err
	}
	e.e05GenerateBuildArguments()
	if err := e.e05LoadComposeFile(ctx); err != nil {
		return err
	}

	compose, err := e.e05ParseComposeFile()
	if err != nil {
		return err
	}
	compose, err = e.e05WithRepositoryEnvFiles(ctx, compose)
	if err != nil {
		return err
	}
	e.e05State().buildEnvironment = e.e05BuildtimeEnvironmentVariables()
	e.e05State().fingerprint = e.e05BuildFingerprint(e.e05State().buildEnvironment)
	compose = e.e05AddBuildFingerprint(compose)

	yaml, err := e.e05DumpCompose(compose)
	if err != nil {
		return err
	}
	e.e05State().parsed = compose
	e.dockerCompose = yaml
	e.generatedDockerCompose = yaml

	if err := e.e05WriteComposeFileToWorkdir(ctx); err != nil {
		return err
	}

	if e.e05CanReuseImages(ctx, compose) {
		e.Deployment.ForceRebuild = false
	} else {
		e.Deployment.ForceRebuild = e.Deployment.ForceRebuild || e.App.Settings.DisableBuildCache
		if err := e.e05BuildComposeImages(ctx); err != nil {
			return err
		}
	}

	if err := e.e05SaveRuntimeEnvironmentVariables(ctx); err != nil {
		return err
	}
	if err := e.e05PullRegistryImages(ctx); err != nil {
		return err
	}

	if err := e.startDeployPhase(ctx); err != nil {
		return err
	}
	if err := e.stopRunningContainer(ctx, true); err != nil {
		return err
	}

	e.log("Starting new application.")
	if err := e.e05CreateProjectNetwork(ctx); err != nil {
		return err
	}
	if err := e.e05StartComposeServices(ctx); err != nil {
		return err
	}
	e.log("New container started.")

	return nil
}

func (e *Engine) e05State() *e05State {
	if e.e05 == nil {
		e.e05 = &e05State{location: "/docker-compose.yaml"}
	}

	return e.e05
}

// e05ProjectName is composeProjectName(): the Compose project of this
// deployment, which a preview shares with nobody.
func (e *Engine) e05ProjectName() string {
	return e01ApplyPreviewSuffix(e.App.UUID, e.Deployment.PullRequestID)
}

// e05ComposePath is the Compose file inside the helper container.
func (e *Engine) e05ComposePath() string {
	return e.workdir + e.e05State().location
}

// e05GenerateImageNames is generate_image_names() for a Compose deployment
// without a registry image name: the commit is the tag.
func (e *Engine) e05GenerateImageNames() {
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

// e05GenerateBuildArguments is generate_build_env_variables() for the build
// arguments of `docker compose build`.
func (e *Engine) e05GenerateBuildArguments() {
	variables := []keyValue{}
	for _, variable := range e.App.EnvironmentVariables {
		if !variable.IsBuildtime || e03IsBuildpackControlVariable(variable.Key) {
			continue
		}
		if variable.Value == "" {
			continue
		}
		if e.e05IsGeneratedServiceVariable(variable.Key) {
			continue
		}
		value := variable.Value
		if !variable.IsLiteral {
			value = e03EscapeBashDoubleQuoted(value)
		}
		variables = append(variables, keyValue{key: variable.Key, value: value})
	}

	arguments := make([]string, 0, len(variables))
	for _, variable := range variables {
		arguments = append(arguments, "--build-arg "+e01EscapeShellValue(variable.key+"="+variable.value))
	}
	e.e05State().buildArgs = strings.Join(arguments, " ")
}

// e05IsGeneratedServiceVariable is isGeneratedDockerComposeEnvironmentVariable():
// the SERVICE_* variables that the parser and the deployment generate.
func (e *Engine) e05IsGeneratedServiceVariable(key string) bool {
	return strings.HasPrefix(key, "SERVICE_NAME_") || strings.HasPrefix(key, "SERVICE_FQDN_") || strings.HasPrefix(key, "SERVICE_URL_")
}

// e05ServiceVariableSuffix is Str::upper(str_replace(['-', '.'], '_', $name)).
func e05ServiceVariableSuffix(name string) string {
	replaced := strings.NewReplacer("-", "_", ".", "_").Replace(name)

	return strings.ToUpper(replaced)
}

// e05ValidateBuildContexts is ensure_compose_build_contexts_inside_repository():
// a relative build context may not leave the repository, because Docker Compose
// runs in the base directory, not next to the Compose file.
func (e *Engine) e05ValidateBuildContexts(compose map[string]any) error {
	if strings.Contains(e.App.DockerComposeCustomBuildCommand, "--project-directory") {
		return nil
	}
	baseDirectory := "/" + strings.Trim(e.App.BaseDirectory, "/")
	for _, serviceName := range e.e05State().services {
		service, _ := compose["services"].(map[string]any)
		definition, _ := service[serviceName].(map[string]any)
		context, ok := e05BuildContextOutsideRepository(definition["build"], baseDirectory)
		if !ok {
			continue
		}
		message := "The build context \"" + context + "\" of service \"" + serviceName + "\" is outside the repository. Coolify runs Docker Compose in the base directory (" + baseDirectory + "), not in the directory of the Compose file, so relative paths resolve from the base directory."
		composeDirectory := strings.Trim(e.e05State().location, "/")
		if index := strings.LastIndex(composeDirectory, "/"); index >= 0 {
			composeDirectory = composeDirectory[:index]
		} else {
			composeDirectory = ""
		}
		if composeDirectory != "" {
			message += " If the paths in the file are relative to the Compose file, set Base Directory to " + strings.TrimRight(baseDirectory, "/") + "/" + composeDirectory + " and Docker Compose Location to /" + e05Basename(e.e05State().location) + "."
		} else {
			message += " Change the build context so that it stays inside the repository."
		}

		return e01NewDeploymentError("%s", message)
	}

	return nil
}

// e05BuildContextOutsideRepository is composeBuildContextOutsideRepository():
// the context when it leaves the repository, and false otherwise.
func e05BuildContextOutsideRepository(build any, baseDirectory string) (string, bool) {
	var context string
	switch value := build.(type) {
	case string:
		context = value
	case map[string]any:
		text, _ := value["context"].(string)
		context = text
	}
	if context == "" || strings.HasPrefix(context, "/") || strings.Contains(context, "$") || e05IsRemoteBuildContext(context) {
		return "", false
	}
	depth := 0
	for _, segment := range strings.Split(strings.Trim(baseDirectory, "/")+"/"+context, "/") {
		switch segment {
		case "..":
			depth--
			if depth < 0 {
				return context, true
			}
		case "", ".":
		default:
			depth++
		}
	}

	return "", false
}

func e05IsRemoteBuildContext(context string) bool {
	if strings.HasPrefix(context, "git@") {
		return true
	}
	for index, char := range context {
		switch {
		case char >= 'a' && char <= 'z':
		case char >= 'A' && char <= 'Z':
		case char >= '0' && char <= '9':
			if index == 0 {
				return false
			}
		case char == '+' || char == '-' || char == '.':
		default:
			return false
		}
		if char == ':' && index > 0 {
			return true
		}
	}

	return false
}

func e05Basename(path string) string {
	path = strings.TrimRight(path, "/")
	if index := strings.LastIndex(path, "/"); index >= 0 {
		return path[index+1:]
	}

	return path
}

// e05NotFound is the message of a Compose file that the parser cannot read.
func e05NotFound(location string) error {
	return e01NewDeploymentError("The Docker Compose file has no services, or Coolify could not parse it. Check that %s is valid YAML and has a services section.", location)
}
