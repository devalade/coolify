package jobs

import (
	"context"
	"fmt"
	"time"

	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/internal/serveractions"
	"app/models"
)

// A05StopSentinel is the StopSentinel action of an unpaid Coolify Cloud server:
// the Sentinel push answers 402 and the container is removed once a day.
//
// The server validation starts Sentinel again after the team pays, as the PHP
// action does.
type A05StopSentinel struct {
	// Server is the server whose Sentinel must stop.
	Server models.Server `queue:"model"`
}

// JobOptions is the PHP action's horizon: one try.
func (A05StopSentinel) JobOptions() queue.Options {
	return queue.Options{Queue: "go-default", Tries: 1, Timeout: 60 * time.Second}
}

// Handle removes the Sentinel container of the server.
func (j A05StopSentinel) Handle(ctx context.Context) error {
	server := &j.Server
	if err := model.LoadMissing(ctx, server, "settings", "private_key"); err != nil {
		return fmt.Errorf("load server %d: %w", server.ID, err)
	}
	executor, err := e17ExecutorFor(server)
	if err != nil {
		return fmt.Errorf("connect to server %d: %w", server.ID, err)
	}

	return serveractions.StopSentinel(ctx, executor, server)
}
