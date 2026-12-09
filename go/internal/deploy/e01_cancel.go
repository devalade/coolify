package deploy

import (
	"context"
	"fmt"
	"strings"
)

// CancelledDeployment is the part of a queued deployment that the cancel
// cleanup reads.
type CancelledDeployment struct {
	UUID        string
	BuildPack   string
	BuildServer *Server
}

// CancelSuperseded is CancelSupersededDeploymentJob::handle(): it stops the
// helper container of a deployment that a newer one replaced, then starts the
// next queued deployment. The servers are the deployment server followed by
// the build server.
func CancelSuperseded(ctx context.Context, transport Transport, queue Queue, servers []Server, deployment CancelledDeployment, next func(context.Context) error) error {
	var firstErr error
	stopped := false

	for _, server := range servers {
		output, err := transport.Run(ctx, []string{"docker ps -a --filter name=" + deployment.UUID + " --format '{{.Names}}'"})
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("list the helper container of %s on %s: %w", deployment.UUID, server.Name, err)
			}

			continue
		}
		if strings.TrimSpace(output) == "" {
			continue
		}
		if _, err := transport.Run(ctx, []string{"docker rm -f " + deployment.UUID}); err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("remove the helper container of %s on %s: %w", deployment.UUID, server.Name, err)
			}

			continue
		}
		stopped = true
		// The Railpack builder outlives its helper and keeps the memory of its
		// builds; E-03 stops it here.
	}

	if queue != nil {
		switch {
		case stopped:
			_ = queue.AppendLog(LogEntry{Output: "Deployment container stopped.", Type: "stdout"})
		case firstErr == nil:
			_ = queue.AppendLog(LogEntry{Output: "Deployment container not yet started. Will be cancelled when job checks status.", Type: "stdout"})
		}
	}

	if firstErr != nil {
		return firstErr
	}
	if next != nil {
		return next(ctx)
	}

	return nil
}
