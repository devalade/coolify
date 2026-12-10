package routes

import (
	laravelauth "go.laravel.com/auth"
	"go.laravel.com/routing"

	"app/handlers/notificationsettings"
	"app/middleware"
)

// U21Notifications registers the notification settings pages of a team with the
// paths and names of the PHP application. The team-wide gate keeps a member
// whose grants cover only some projects out, as EnsureTeamWideAccess does.
func U21Notifications(route *routing.Router) {
	route.Middleware(laravelauth.Authenticate{}).Group(func(route *routing.Router) {
		route.Middleware(middleware.U006TeamWideAccess{}).Group(func(route *routing.Router) {
			route.Get("/notifications/email", notificationsettings.Email).Name("notifications.email")
			route.Patch("/notifications/email", notificationsettings.UpdateEmail)
			route.Patch("/notifications/email/service", notificationsettings.UpdateEmailService)
			route.Post("/notifications/email/servers/switch", notificationsettings.SwitchSMTPServer)
			route.Post("/notifications/email/servers/rename", notificationsettings.RenameSMTPServer)
			route.Delete("/notifications/email/servers", notificationsettings.DeleteSMTPServer)
			route.Post("/notifications/email/test", notificationsettings.TestEmail)
			route.Post("/notifications/email/events/{event}", notificationsettings.ToggleEmailEvent)

			route.Get("/notifications/telegram", notificationsettings.Telegram).Name("notifications.telegram")
			route.Patch("/notifications/telegram", notificationsettings.UpdateTelegram)
			route.Post("/notifications/telegram/test", notificationsettings.TestTelegram)
			route.Post("/notifications/telegram/events/{event}", notificationsettings.ToggleTelegramEvent)

			route.Get("/notifications/discord", notificationsettings.Discord).Name("notifications.discord")
			route.Patch("/notifications/discord", notificationsettings.UpdateDiscord)
			route.Post("/notifications/discord/test", notificationsettings.TestDiscord)
			route.Post("/notifications/discord/events/{event}", notificationsettings.ToggleDiscordEvent)

			route.Get("/notifications/slack", notificationsettings.Slack).Name("notifications.slack")
			route.Patch("/notifications/slack", notificationsettings.UpdateSlack)
			route.Post("/notifications/slack/test", notificationsettings.TestSlack)
			route.Post("/notifications/slack/events/{event}", notificationsettings.ToggleSlackEvent)

			route.Get("/notifications/pushover", notificationsettings.Pushover).Name("notifications.pushover")
			route.Patch("/notifications/pushover", notificationsettings.UpdatePushover)
			route.Post("/notifications/pushover/test", notificationsettings.TestPushover)
			route.Post("/notifications/pushover/events/{event}", notificationsettings.TogglePushoverEvent)

			route.Get("/notifications/webhook", notificationsettings.Webhook).Name("notifications.webhook")
			route.Patch("/notifications/webhook", notificationsettings.UpdateWebhook)
			route.Post("/notifications/webhook/test", notificationsettings.TestWebhook)
			route.Post("/notifications/webhook/events/{event}", notificationsettings.ToggleWebhookEvent)
		})
	})
}
