package jobs

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/internal/deploy"
	"app/internal/serveractions"
	"app/models"
)

// U14bRegenerateReadonlyLabels is
// ConfigureTrafficAnalytics::regenerateReadonlyApplicationLabels(): Caddy logs
// a site only when its labels contain the log directives. A deployment uses
// the stored labels, so the read-only (Coolify-managed) labels of the
// applications on the server must be regenerated, or a redeploy keeps the old
// logging state.
func U14bRegenerateReadonlyLabels(ctx context.Context, server *models.Server) error {
	if server.Settings == nil {
		return fmt.Errorf("server %d has no settings row", server.ID)
	}
	serverView := e01bServer(server)
	serverView.Settings.CaddySupportsLogAppend = serveractions.CaddySupportsLogAppend(server)

	for _, destination := range []struct {
		table, morph string
	}{
		{"standalone_dockers", models.StandaloneDockerMorphName},
		{"swarm_dockers", `App\Models\SwarmDocker`},
	} {
		rows, err := db.Table(destination.table).
			Select("id", "network").
			WhereEq("server_id", server.ID).
			Get[struct {
			ID      int64  `db:"id"`
			Network string `db:"network"`
		}](ctx)
		if err != nil {
			return fmt.Errorf("list the %s of server %d: %w", destination.table, server.ID, err)
		}
		for _, row := range rows {
			applications, err := model.Query[models.Application]().
				With("settings", "environment.project").
				WhereEq("destination_type", destination.morph).
				WhereEq("destination_id", row.ID).
				Get(ctx)
			if err != nil {
				return fmt.Errorf("list the applications of destination %d: %w", row.ID, err)
			}
			for index := range applications {
				application := &applications[index]
				if application.Settings == nil || !application.Settings.IsContainerLabelReadonlyEnabled {
					continue
				}
				view := e01bApplication(application, nil, nil, nil)
				labels := deploy.ProxyLabelsForApplication(view, serverView, deploy.Destination{Network: row.Network})
				custom := base64.StdEncoding.EncodeToString([]byte(strings.Join(labels, "\n")))
				if _, err := db.Table("applications").
					WhereEq("id", application.ID).
					Update(ctx, db.Values{"custom_labels": custom, "updated_at": time.Now().UTC()}); err != nil {
					return fmt.Errorf("store the labels of application %s: %w", application.UUID, err)
				}
			}
		}
	}

	return nil
}
