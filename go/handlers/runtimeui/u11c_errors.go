package runtimeui

import (
	"context"
	"errors"
	"log/slog"
	"strings"

	"app/models"
)

// u11cPublicError is the message a runtime page shows when it cannot reach a
// server. The raw error goes to the server log only: SSH text can name the
// private key path, the command line and stderr.
func u11cPublicError(ctx context.Context, server *models.Server, err error) string {
	name := "the server"
	if server != nil && strings.TrimSpace(server.Name) != "" {
		name = strings.TrimSpace(server.Name)
	}
	u11cLogError(ctx, "runtime screen could not reach a server", server, err)
	if u11cTimedOut(err) {
		return "Could not connect to " + name + ". The server took too long to answer; check that it is reachable and try again."
	}

	return "Could not connect to " + name + ". Check that the server is reachable and its SSH key is valid."
}

// u11cLogError writes the raw error of a runtime screen to the server log.
func u11cLogError(ctx context.Context, message string, server *models.Server, err error) {
	if server == nil {
		slog.WarnContext(ctx, message, "error", err)

		return
	}
	slog.WarnContext(ctx, message, "server_id", server.ID, "server_uuid", server.UUID, "error", err)
}

func u11cTimedOut(err error) bool {
	return errors.Is(err, context.DeadlineExceeded) ||
		(err != nil && strings.Contains(strings.ToLower(err.Error()), "timed out"))
}
