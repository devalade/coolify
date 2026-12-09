package deploy

import (
	"context"
	"fmt"
	"strings"
)

// E-05: the images of a Compose deployment. A service with a build section is
// built on the server, unless an image with the same commit and build inputs
// already exists. A service with a registry image is pulled before the current
// deployment stops.

// e05CanReuseImages is can_reuse_docker_compose_images(): every built service
// already has an image for this commit that was built from the same inputs.
func (e *Engine) e05CanReuseImages(ctx context.Context, composeFile map[string]any) bool {
	if e.Deployment.ForceRebuild ||
		e.Deployment.PullRequestID != 0 ||
		e.App.DockerComposeCustomBuildCommand != "" ||
		e.e05State().fingerprint == "" ||
		e.Deployment.Commit == "" ||
		e.Deployment.Commit == "HEAD" {
		return false
	}

	type imagePair struct {
		image    string
		expected string
	}
	pairs := []imagePair{}
	for _, serviceName := range e.e05State().services {
		service, _ := composeFile["services"].(map[string]any)
		definition, _ := service[serviceName].(map[string]any)
		if definition["build"] == nil {
			continue
		}
		image, _ := definition["image"].(string)
		pairs = append(pairs, imagePair{
			image:    image,
			expected: e.App.UUID + "_" + serviceName + ":" + e.Deployment.Commit,
		})
	}
	if len(pairs) == 0 {
		return false
	}
	names := make([]string, 0, len(pairs))
	for _, pair := range pairs {
		if pair.image != pair.expected {
			return false
		}
		names = append(names, e01EscapeShellValue(pair.expected))
	}

	format := e01EscapeShellValue(`{{ index .Config.Labels "` + e05BuildFingerprintLabel + `" }}`)
	output, err := e.runOne(ctx, "docker image inspect --format "+format+" "+strings.Join(names, " ")+" 2>/dev/null")
	if err != nil {
		return false
	}
	fingerprints := []string{}
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			fingerprints = append(fingerprints, line)
		}
	}
	if len(fingerprints) != len(pairs) {
		return false
	}
	for _, fingerprint := range fingerprints {
		if fingerprint != e.e05State().fingerprint {
			return false
		}
	}
	e.log("Images found with the same Git Commit SHA and build inputs. Build step skipped.")

	return true
}

// e05BuildComposeImages is build_docker_compose_images() for the default build
// command.
func (e *Engine) e05BuildComposeImages(ctx context.Context) error {
	if err := e.e05ValidateBuildContexts(e.e05State().parsed); err != nil {
		return err
	}

	e.log("Pulling & building required images.")
	if err := e.e05SaveBuildtimeEnvironmentVariables(ctx); err != nil {
		return err
	}

	command := ""
	if e.buildKitSupported {
		command = "DOCKER_BUILDKIT=1 "
	}
	command += e.coolifyVariables + " docker compose"
	command += " --env-file " + e03BuildTimeEnvPath
	command += " --project-name " + e.e05ProjectName() + " --project-directory " + e.workdir +
		" -f " + e.e05ComposePath() + " build --pull"
	if e.Deployment.ForceRebuild {
		command += " --no-cache"
	}
	if e.e05State().buildArgs != "" {
		command += " " + e.e05State().buildArgs
	}

	if _, err := e.runOne(ctx, e01ExecuteInDocker(e.Deployment.UUID, command)); err != nil {
		return fmt.Errorf("build the Compose images: %w", err)
	}

	return nil
}

// e05PullRegistryImages is pull_docker_compose_images(): the registry images of
// the Compose services, before the current deployment stops.
func (e *Engine) e05PullRegistryImages(ctx context.Context) error {
	if e.App.DockerComposeCustomBuildCommand != "" {
		e.log("Skipping the image pull before stopping the current deployment, because the custom build command can build images outside of Docker Compose.")

		return nil
	}
	services := e.e05RegistryImageServices()
	if len(services) == 0 {
		return nil
	}

	e.log("Pulling image-based services before stopping the current deployment.")
	quoted := make([]string, 0, len(services))
	for _, service := range services {
		quoted = append(quoted, e01EscapeShellValue(service))
	}
	command := e.coolifyVariables + " docker compose --env-file " + e.workdir + "/.env" +
		" --project-name " + e.e05ProjectName() + " --project-directory " + e.workdir +
		" -f " + e.e05ComposePath() + " pull --ignore-buildable " + strings.Join(quoted, " ")
	if _, err := e.runOne(ctx, e01ExecuteInDocker(e.Deployment.UUID, command)); err != nil {
		return fmt.Errorf("pull the Compose images: %w", err)
	}

	return nil
}
