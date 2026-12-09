package gitsources

import (
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/middleware"
	"app/models"
)

// GiteaIndex answers GET /api/v1/gitea-apps. The PHP endpoint lists the
// sources and exposes no create, update, or delete route.
func GiteaIndex(r *web.Request) *web.Response {
	teamID, ok := a17TeamID(r)
	if !ok {
		return a17InvalidToken()
	}

	apps, err := model.Query[models.GiteaApp]().Scope(models.GiteaAppsOwnedByTeam(teamID)).Get(r)
	if err != nil {
		return web.Fail(err)
	}

	flags, _ := middleware.SensitiveFlagsFrom(r.Context())
	payloads := make([]map[string]any, 0, len(apps))
	for _, app := range apps {
		payload, err := a17ModelMap(app)
		if err != nil {
			return web.Fail(err)
		}
		if flags.CanReadSensitive && app.TeamID == teamID {
			payload["client_secret"] = a17EncryptedString(app.ClientSecret)
			payload["access_token"] = a17EncryptedString(app.AccessToken)
			payload["refresh_token"] = a17EncryptedString(app.RefreshToken)
			payload["webhook_secret"] = a17EncryptedString(app.WebhookSecret)
		}
		payload["is_connected"] = app.IsConnected()

		payloads = append(payloads, payload)
	}

	return web.JSON(payloads)
}
