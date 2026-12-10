package deploy

import (
	"context"
	"strings"
)

// E-01d: the small surface that the production hook adapter of the queue job
// needs. It keeps the engine's private state private while the adapter maps it
// onto the E-21c deployment scan, which reads a deployment job by property name.

// E01DImageScanProperties returns the properties of the deployment that the
// E-21c scan reads.
func (e *Engine) E01DImageScanProperties() map[string]any {
	startedAt := int64(0)
	if started := e.Queue.DeployStartedAt(); started != nil {
		startedAt = started.Unix()
	}
	location := e.App.DockerComposeLocation
	if e.e05 != nil && e.e05.location != "" {
		location = e.e05.location
	}

	return map[string]any{
		"pull_request_id":                     e.Deployment.PullRequestID,
		"rollback":                            e.Deployment.Rollback,
		"started_at":                          startedAt,
		"generated_docker_compose":            e.generatedDockerCompose,
		"container_name":                      e.containerName,
		"deployment_uuid":                     e.Deployment.UUID,
		"workdir":                             e.workdir,
		"docker_compose_location":             location,
		"production_image_name":               e.productionImageName,
		"docker_compose":                      e.dockerCompose,
		"docker_compose_custom_start_command": e.App.DockerComposeCustomStartCommand,
		"docker_compose_custom_build_command": e.App.DockerComposeCustomBuildCommand,
		"commit":                              e.Deployment.Commit,
		"skip_build":                          false,
		"is_this_additional_server":           e.Deployment.ParentDeploymentUUID != "",
		"use_build_server":                    false,
	}
}

// E01DRunImageScanCommand runs one command of the scan and returns its output.
func (e *Engine) E01DRunImageScanCommand(ctx context.Context, command string) (string, error) {
	return e.runOne(ctx, command)
}

// E01DWriteImageScanFile writes stdin content of a scan command into the helper
// container.
func (e *Engine) E01DWriteImageScanFile(ctx context.Context, path string, content string) error {
	return e.writeHelperFile(ctx, path, content)
}

// E01DImageScanPath is the file path that a scan command with stdin writes,
// read from its `tee <path>` part.
func E01DImageScanPath(command string) (string, bool) {
	const marker = " tee "
	index := strings.Index(command, marker)
	if index < 0 {
		return "", false
	}
	rest := command[index+len(marker):]
	if end := strings.IndexAny(rest, " >"); end >= 0 {
		rest = rest[:end]
	}
	rest = strings.TrimSpace(rest)
	if rest == "" {
		return "", false
	}

	return rest, true
}

// E01DScanLog writes a line of the scan to the deployment log.
func (e *Engine) E01DScanLog(message string, stderr bool) {
	if stderr {
		e.logStderr(message)

		return
	}
	e.log(message)
}

// E01DCheckForCancellation is the cancellation check of the scan.
func (e *Engine) E01DCheckForCancellation() error {
	return e.checkForCancellation()
}

// E01DSetGeneratedCompose records the Compose file that the scan gate rewrote,
// so the scan after the start sees the same services.
func (e *Engine) E01DSetGeneratedCompose(value string) {
	e.generatedDockerCompose = value
}
