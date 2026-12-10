package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"time"

	laravelconfig "go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/internal/serverchecks"
	"app/models"
	"app/notifications"
)

// ServerLimitCheck enforces the server limit of a team. It is the Go port of
// ServerLimitCheckJob: the newest servers over the limit are disabled, and a
// team below its limit enables a disabled server again.
type ServerLimitCheck struct {
	Team models.Team `queue:"model"`
}

func (ServerLimitCheck) JobOptions() queue.Options {
	return queue.Options{Queue: "go-high", Tries: 4, Timeout: 120 * time.Second}
}

func (j ServerLimitCheck) Handle(ctx context.Context) error {
	servers, err := model.Query[models.Server]().WhereEq("team_id", j.Team.ID).Get(ctx)
	if err != nil {
		return fmt.Errorf("list the servers of team %d: %w", j.Team.ID, err)
	}

	managed := make([]serverchecks.LimitServer, 0, len(servers))
	byID := make(map[int64]*models.Server, len(servers))
	for index := range servers {
		server := &servers[index]
		if err := model.LoadMissing(ctx, server, "Settings"); err != nil {
			return fmt.Errorf("load the settings of server %d: %w", server.ID, err)
		}
		if server.IsTransferredAway() {
			continue
		}
		byID[server.ID] = server
		createdAt := time.Time{}
		if server.CreatedAt != nil {
			createdAt = *server.CreatedAt
		}
		managed = append(managed, serverchecks.LimitServer{
			ID:            server.ID,
			CreatedAt:     createdAt,
			ForceDisabled: server.IsForceDisabled(),
		})
	}

	limit := serverchecks.TeamServerLimit(e16SelfHosted(), j.Team.ID, j.Team.CustomServerLimit)
	plan := serverchecks.DecideServerLimit(managed, limit)

	for _, id := range plan.Disable {
		server := byID[id]
		if server == nil || server.Settings == nil {
			continue
		}
		if err := models.F14Update(ctx, server.Settings, db.Values{"force_disabled": true}); err != nil {
			return fmt.Errorf("disable server %d: %w", id, err)
		}
		server.Settings.ForceDisabled = true
		e16NotifyForceState(ctx, server, false)
	}
	for _, id := range plan.Enable {
		server := byID[id]
		if server == nil || server.Settings == nil || server.IsTransferredAway() {
			continue
		}
		if err := models.F14Update(ctx, server.Settings, db.Values{"force_disabled": false}); err != nil {
			return fmt.Errorf("enable server %d: %w", id, err)
		}
		server.Settings.ForceDisabled = false
		e16NotifyForceState(ctx, server, true)
	}

	return nil
}

// e16SelfHosted is config('constants.coolify.self_hosted'). The app config
// object is not attached to a job context yet (F-02 follow-up), so the value
// is read from the environment, with the PHP default.
func e16SelfHosted() bool {
	value, ok := os.LookupEnv("SELF_HOSTED")
	if !ok || value == "" {
		return true
	}

	return value != "false" && value != "0"
}

// e16NotifyForceState tells the team that the plan limit did or did not
// disable a server.
func e16NotifyForceState(ctx context.Context, server *models.Server, enabled bool) {
	team, err := model.Find[models.Team](ctx, server.TeamID)
	if err != nil {
		slog.WarnContext(ctx, "load the team of the server failed", "server_id", server.ID, "error", err)

		return
	}
	appURL := laravelconfig.From(ctx).App.URL
	var notification notifications.TeamNotification = notifications.NewForceDisabled(server, appURL)
	if enabled {
		notification = notifications.NewForceEnabled(server, appURL)
	}
	if err := notifications.Queue(ctx, &team, notification); err != nil {
		slog.WarnContext(ctx, "send the force state notification failed", "server_id", server.ID, "error", err)
	}
}
