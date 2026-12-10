package jobs

import (
	"context"
	"log/slog"

	"app/internal/servertransfer"
	"app/models"
	"app/notifications"
	"go.laravel.com/config"
	"go.laravel.com/model"
	"go.laravel.com/queue"
)

// E-20e registers its jobs and wires the collaborators of the transfer claimer
// and finish checklist here instead of editing the shared jobs.All list, so
// parallel port tasks do not conflict on that file.
func init() {
	All = append(All, CheckTransferFinishSteps{}, FinalizeResourceMigration{}, E20eRestartSentinel{})

	servertransfer.DefaultTransferMarker = servertransfer.NewClaimer(servertransfer.ClaimerOptions{
		Notify: e20eNotifyTeam,
		DeleteResource: func(ctx context.Context, kind string, id int64) error {
			return DeleteResource{Kind: kind, ID: id, Options: &DeleteResourceOptions{
				DeleteVolumes:           true,
				DeleteConnectedNetworks: true,
				DeleteConfigurations:    true,
				DeleteFromCoolifyOnly:   true,
			}}.Handle(ctx)
		},
	})

	servertransfer.E20eChecklistFactory = func(ctx context.Context) *servertransfer.Checklist {
		return servertransfer.NewChecklist(servertransfer.ChecklistOptions{
			RestartSentinel: func(ctx context.Context, server *models.Server) error {
				fresh, err := model.Find[models.Server](ctx, server.ID)
				if err != nil {
					return err
				}
				_, err = queue.Dispatch(ctx, E20eRestartSentinel{Server: fresh})

				return err
			},
			QueueCheck: func(ctx context.Context, serverID int64) error {
				fresh, err := model.Find[models.Server](ctx, serverID)
				if err != nil {
					return err
				}
				_, err = queue.Dispatch(ctx, CheckTransferFinishSteps{Server: fresh})

				return err
			},
		})
	}
}

// e20eNotifyTeam tells a team that another Coolify instance manages its server
// now.
func e20eNotifyTeam(ctx context.Context, server *models.Server, message string) error {
	team, err := model.Find[models.Team](ctx, server.TeamID)
	if err != nil {
		return err
	}

	appURL := config.From(ctx).App.URL

	err = notifications.Send(ctx, &team, notifications.GeneralNotification{Message: message, Success: false, AppURL: appURL})
	if err != nil {
		slog.WarnContext(ctx, "could not tell the team that another instance manages the server", "server_id", server.ID, "error", err)
	}

	return nil
}
