package routes

import (
	laravelauth "go.laravel.com/auth"
	"go.laravel.com/routing"

	"app/handlers/instancesettings"
	"app/middleware"
)

// U20Settings registers the instance settings pages with the paths and names
// of the PHP application. The handlers admit only an admin of the root team.
func U20Settings(route *routing.Router) {
	route.Middleware(laravelauth.Authenticate{}).Group(func(route *routing.Router) {
		route.Middleware(middleware.U006TeamWideAccess{}).Group(func(route *routing.Router) {
			route.Get("/settings", instancesettings.U20General).Name("settings.index")
			route.Patch("/settings", instancesettings.U20UpdateGeneral)
			route.Post("/settings/detect-ips", instancesettings.U20DetectPublicIPs)

			route.Get("/settings/advanced", instancesettings.U20Advanced).Name("settings.advanced")
			route.Patch("/settings/advanced", instancesettings.U20UpdateAdvanced)
			route.Post("/settings/advanced/domain-connect/clear", instancesettings.U20ClearDomainConnectKey)

			route.Get("/settings/updates", instancesettings.U20Updates).Name("settings.updates")
			route.Patch("/settings/updates", instancesettings.U20UpdateUpdates)
			route.Post("/settings/updates/check", instancesettings.U20CheckUpdatesNow)

			route.Get("/settings/oauth", instancesettings.U20Oauth).Name("settings.oauth")
			route.Patch("/settings/oauth", instancesettings.U20UpdateOauthRegistration)
			route.Get("/settings/oauth/{provider}", instancesettings.U20Oauth).Name("settings.oauth.provider")
			route.Patch("/settings/oauth/{provider}", instancesettings.U20UpdateOauth)

			route.Get("/settings/email", instancesettings.U20Email).Name("settings.email")
			route.Patch("/settings/email", instancesettings.U20UpdateEmail)
			route.Post("/settings/email/servers/switch", instancesettings.U20SwitchSMTPServer)
			route.Post("/settings/email/servers/rename", instancesettings.U20RenameSMTPServer)
			route.Delete("/settings/email/servers", instancesettings.U20DeleteSMTPServer)
			route.Post("/settings/email/test", instancesettings.U20SendTestEmail)

			route.Get("/settings/backup", instancesettings.U20Backup).Name("settings.backup")
			route.Post("/settings/backup/configure", instancesettings.U20ConfigureBackup)
			route.Patch("/settings/backup/database", instancesettings.U20UpdateBackupDatabase)
			route.Patch("/settings/backup/before-update", instancesettings.U20UpdateBackupBeforeUpdate)
			route.Patch("/settings/backup/schedule", instancesettings.U20UpdateBackupSchedule)
			route.Post("/settings/backup/run", instancesettings.U20RunBackup)
		})
	})
}
