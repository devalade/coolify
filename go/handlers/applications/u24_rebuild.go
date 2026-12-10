package applications

import (
	"context"
	"fmt"
	"strings"

	"app/models"
)

// U24DeploymentTarget is where a deployment runs when that is not the main
// server of the application: the server, destination and only_this_server
// arguments of queue_application_deployment().
type U24DeploymentTarget struct {
	Server         *models.Server
	Destination    *models.StandaloneDocker
	OnlyThisServer bool
}

// U24QueueDeployment admits one deployment for the image scan screens, like
// queue_application_deployment(): a rebuild of the running commit without
// cache, or the redeploy of an image update. The result is queued, skipped, or
// queue_full. A nil target is the main server and destination of the
// application.
func U24QueueDeployment(ctx context.Context, application *models.Application, commit string, forceRebuild bool, gitType, dockerTag *string, target *U24DeploymentTarget) (string, error) {
	deploymentUUID, err := u05NewID()
	if err != nil {
		return "", err
	}
	options := u05QueueOptions{
		DeploymentUUID:    deploymentUUID,
		Commit:            commit,
		ForceRebuild:      forceRebuild,
		GitType:           gitType,
		DockerRegistryTag: dockerTag,
	}
	if target != nil {
		options.Server = target.Server
		options.Destination = target.Destination
		options.OnlyThisServer = target.OnlyThisServer
	}
	result, err := u05QueueDeployment(ctx, application, options)
	if err != nil {
		return "", fmt.Errorf("queue the deployment of application %s: %w", application.UUID, err)
	}
	if strings.HasPrefix(result, "skipped") {
		return "skipped", nil
	}

	return result, nil
}
