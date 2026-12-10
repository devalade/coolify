package feature_test

import (
	"context"
	"encoding/json"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/httpclienttest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/bootstrap"
	"app/handlers/notificationsettings"
	"app/models"
	"app/notifications"
	"app/tests/dbname"
)

// U-21: the notification settings pages. The tests drive the real handlers
// over the PHP schema, with the root team at id 0, and fake every send.

var u21Channels = []string{"email", "discord", "telegram", "slack", "pushover", "webhook"}

var u21Tables = append([]string{
	"email_notification_settings",
	"discord_notification_settings",
	"telegram_notification_settings",
	"slack_notification_settings",
	"pushover_notification_settings",
	"webhook_notification_settings",
}, u18Tables...)

type u21Fixture struct {
	client *laraveltest.Client
	owner  *models.User
	admin  *models.User
	member *models.User
	other  *models.User
	// otherAdmin administers the second team, and nothing of the root team.
	otherAdmin *models.User
}

func TestU21PagesRenderForEveryMember(t *testing.T) {
	app := u21App(t)

	for _, channel := range u21Channels {
		component := "Notifications/Channel"
		if channel == "email" {
			component = "Notifications/Email"
		}

		owner := app.client.ActingAs(app.owner).Get("/notifications/" + channel).AssertOK().AssertInertia(component)
		if channel == "email" {
			owner.AssertProp("canUpdate", true)
		}

		// A member may read the page but not change it.
		app.client.ActingAs(app.member).Get("/notifications/" + channel).AssertOK().AssertInertia(component)
	}
	app.client.ActingAs(app.owner).Get("/notifications/discord").
		AssertProp("channel.label", "Discord").AssertProp("channel.canUpdate", true).AssertProp("channel.hasPing", true)
	app.client.ActingAs(app.member).Get("/notifications/discord").AssertProp("channel.canUpdate", false)
	app.client.ActingAs(app.owner).Get("/notifications/telegram").AssertProp("channel.hasPing", false)
	app.client.ActingAs(app.owner).Get("/notifications/email").AssertProp("activeProvider", "none")

	app.client.WithoutRedirects().Get("/notifications/email").AssertRedirectToRoute("login")
}

func TestU21OnlyAdminsChangeSettings(t *testing.T) {
	app := u21App(t)
	ctx := app.client.Context()
	u21UseLookup(t)

	before := u21Snapshot(t, ctx)
	body := map[string]any{"enabled": true, "values": map[string]string{"webhookUrl": "https://hooks.example.com/x"}}

	for _, client := range map[string]*laraveltest.Client{
		"member": app.client.ActingAs(app.member),
		// A member of another team, with the root team in the session.
		"other team": app.client.ActingAs(app.other).WithSession(map[string]any{"currentTeam": map[string]any{"id": 0, "name": "Root Team"}}),
	} {
		for _, channel := range u21Channels {
			base := "/notifications/" + channel
			client.PatchJSON(base, body).AssertForbidden()
			client.PostJSON(base+"/test", map[string]any{"email": "jane@example.com"}).AssertForbidden()
			client.PostJSON(base+"/events/deployment_success", map[string]any{"enabled": true}).AssertForbidden()
		}
		client.PatchJSON("/notifications/email/service", map[string]any{"useInstance": true}).AssertForbidden()
		client.PostJSON("/notifications/email/servers/switch", map[string]any{"id": "x"}).AssertForbidden()
		client.PostJSON("/notifications/email/servers/rename", map[string]any{"name": "x"}).AssertForbidden()
		client.DeleteJSON("/notifications/email/servers", nil).AssertForbidden()
	}

	// Naming the root team in the session lands her on her own team's page.
	app.client.ActingAs(app.other).WithSession(map[string]any{"currentTeam": map[string]any{"id": 0, "name": "Root Team"}}).
		Get("/notifications/discord").AssertOK().AssertProp("shell.team.id", 50).AssertProp("channel.canUpdate", false)

	if after := u21Snapshot(t, ctx); after != before {
		t.Fatalf("a refused request changed the settings:\nbefore %s\nafter  %s", before, after)
	}

	// An admin of the team may change them.
	app.client.ActingAs(app.admin).From("/notifications/discord").PatchJSON("/notifications/discord", body).AssertRedirectBack()
}

// A session that names the root team does not make an admin of another team
// an admin of it: the request lands on her own team, and the root team's rows
// stay as they were.
func TestU21AdminOfAnotherTeamNeverTouchesTheRootTeam(t *testing.T) {
	app := u21App(t)
	ctx := app.client.Context()
	u21UseLookup(t)

	before := u21TeamSnapshot(t, ctx, 0)
	erin := app.client.ActingAs(app.otherAdmin).WithSession(map[string]any{"currentTeam": map[string]any{"id": 0, "name": "Root Team"}})
	erin.From("/notifications/discord").PatchJSON("/notifications/discord", map[string]any{"enabled": true, "values": map[string]string{"webhookUrl": "https://hooks.example.com/erin"}})
	erin.From("/notifications/slack").PostJSON("/notifications/slack/events/deployment_success", map[string]any{"enabled": true})
	erin.From("/notifications/email").PatchJSON("/notifications/email/service", map[string]any{"useInstance": true})
	app.client.ActingAs(app.otherAdmin).From("/notifications/discord").PatchJSON("/notifications/discord", map[string]any{"enabled": true, "values": map[string]string{"webhookUrl": "https://hooks.example.com/erin"}}).AssertRedirectBack()

	if after := u21TeamSnapshot(t, ctx, 0); after != before {
		t.Fatalf("the root team's settings changed:\nbefore %s\nafter  %s", before, after)
	}
	own, err := model.Query[models.DiscordNotificationSettings]().WhereEq("team_id", 50).First(ctx)
	if err != nil || !own.DiscordEnabled {
		t.Fatalf("own = %+v, %v; want her own team's row saved", own, err)
	}
}

func TestU21ChannelSecretsAreEncryptedAndNeverSentBack(t *testing.T) {
	app := u21App(t)
	ctx := app.client.Context()
	u21UseLookup(t)
	owner := app.client.ActingAs(app.owner)

	const secret = "https://hooks.example.com/services/SECRETPATH123"
	owner.From("/notifications/discord").PatchJSON("/notifications/discord", map[string]any{
		"enabled": true, "ping": false, "values": map[string]string{"webhookUrl": secret},
	}).AssertRedirectBack()

	row := u21Raw(t, ctx, "discord_notification_settings", 0)
	if raw, _ := row["discord_webhook_url"].(string); raw == "" || strings.Contains(raw, "SECRETPATH123") {
		t.Fatalf("stored webhook = %q, want an encrypted payload", raw)
	}
	settings, err := model.Query[models.DiscordNotificationSettings]().WhereEq("team_id", 0).First(ctx)
	if err != nil || settings.DiscordWebhookURL == nil || settings.DiscordWebhookURL.Value != secret || !settings.DiscordEnabled || settings.DiscordPingEnabled {
		t.Fatalf("settings = %+v, %v; want the decrypted webhook, enabled, no ping", settings, err)
	}

	owner.Get("/notifications/discord").AssertOK().AssertDontSee("SECRETPATH123").
		AssertProp("fields.0.set", true).AssertProp("channel.enabled", true).AssertProp("channel.ping", false)
	app.client.ActingAs(app.member).Get("/notifications/discord").AssertDontSee("SECRETPATH123").AssertProp("fields.0.set", false)
	u18AssertAudit(t, ctx, "ui.notifications.discord.updated")

	// A blank value keeps the stored secret; the form may still switch Discord off.
	owner.From("/notifications/discord").PatchJSON("/notifications/discord", map[string]any{"enabled": false, "values": map[string]string{"webhookUrl": ""}}).AssertRedirectBack()
	settings, _ = model.Query[models.DiscordNotificationSettings]().WhereEq("team_id", 0).First(ctx)
	if settings.DiscordEnabled || settings.DiscordWebhookURL == nil || settings.DiscordWebhookURL.Value != secret {
		t.Fatalf("settings = %+v, want Discord off and the webhook kept", settings)
	}

	// Without a secret the channel cannot be on, and a webhook that points at the
	// private network is refused.
	owner.From("/notifications/discord").PatchJSON("/notifications/discord", map[string]any{"enabled": true, "clear": []string{"webhookUrl"}}).AssertUnprocessable().AssertInvalid("webhookUrl")
	owner.From("/notifications/discord").PatchJSON("/notifications/discord", map[string]any{"enabled": false, "clear": []string{"webhookUrl"}}).AssertRedirectBack()
	settings, _ = model.Query[models.DiscordNotificationSettings]().WhereEq("team_id", 0).First(ctx)
	if settings.DiscordWebhookURL != nil {
		t.Fatalf("webhook = %v, want it cleared", settings.DiscordWebhookURL)
	}
	owner.From("/notifications/discord").PatchJSON("/notifications/discord", map[string]any{"values": map[string]string{"webhookUrl": "http://127.0.0.1/hook"}}).AssertUnprocessable().AssertInvalid("webhookUrl")
	owner.From("/notifications/discord").PatchJSON("/notifications/discord", map[string]any{"values": map[string]string{"webhookUrl": "ftp://hooks.example.com/x"}}).AssertUnprocessable().AssertInvalid("webhookUrl")
	owner.From("/notifications/discord").PatchJSON("/notifications/discord", map[string]any{"values": map[string]string{"nonsense": "x"}}).AssertUnprocessable()
}

func TestU21EveryChannelSavesItsOwnColumns(t *testing.T) {
	app := u21App(t)
	ctx := app.client.Context()
	u21UseLookup(t)
	owner := app.client.ActingAs(app.owner)

	owner.From("/notifications/slack").PatchJSON("/notifications/slack", map[string]any{"enabled": true, "values": map[string]string{"webhookUrl": "https://hooks.example.com/slack"}}).AssertRedirectBack()
	owner.From("/notifications/webhook").PatchJSON("/notifications/webhook", map[string]any{"enabled": true, "values": map[string]string{"url": "https://hooks.example.com/custom"}}).AssertRedirectBack()
	owner.From("/notifications/pushover").PatchJSON("/notifications/pushover", map[string]any{"enabled": true, "values": map[string]string{"userKey": "user-key-1", "apiToken": "api-token-1"}}).AssertRedirectBack()
	owner.From("/notifications/pushover").PatchJSON("/notifications/pushover", map[string]any{"enabled": true, "values": map[string]string{"userKey": "user-key-2"}}).AssertRedirectBack()
	owner.From("/notifications/telegram").PatchJSON("/notifications/telegram", map[string]any{
		"enabled": true, "values": map[string]string{"token": "123:ABC", "chatId": "-100500"},
		"threads": map[string]string{"deployment_failure": "77", "backup_success": "88"},
	}).AssertRedirectBack()

	slack, _ := model.Query[models.SlackNotificationSettings]().WhereEq("team_id", 0).First(ctx)
	webhook, _ := model.Query[models.WebhookNotificationSettings]().WhereEq("team_id", 0).First(ctx)
	pushover, _ := model.Query[models.PushoverNotificationSettings]().WhereEq("team_id", 0).First(ctx)
	telegram, _ := model.Query[models.TelegramNotificationSettings]().WhereEq("team_id", 0).First(ctx)
	if !slack.SlackEnabled || slack.SlackWebhookURL == nil || slack.SlackWebhookURL.Value != "https://hooks.example.com/slack" {
		t.Fatalf("slack = %+v", slack)
	}
	if !webhook.WebhookEnabled || webhook.WebhookURL == nil || webhook.WebhookURL.Value != "https://hooks.example.com/custom" {
		t.Fatalf("webhook = %+v", webhook)
	}
	if !pushover.PushoverEnabled || pushover.PushoverUserKey.Value != "user-key-2" || pushover.PushoverAPIToken.Value != "api-token-1" {
		t.Fatalf("pushover = %+v, want the new user key and the kept token", pushover)
	}
	if !telegram.TelegramEnabled || telegram.TelegramToken.Value != "123:ABC" || telegram.TelegramChatID.Value != "-100500" ||
		telegram.TelegramNotificationsDeploymentFailureThreadID == nil || telegram.TelegramNotificationsDeploymentFailureThreadID.Value != "77" ||
		telegram.TelegramNotificationsBackupSuccessThreadID == nil || telegram.TelegramNotificationsBackupSuccessThreadID.Value != "88" {
		t.Fatalf("telegram = %+v", telegram)
	}

	// The token and chat id are never sent back, the topics are.
	owner.Get("/notifications/telegram").AssertDontSee("123:ABC").AssertProp("fields.0.set", true).AssertProp("threads.deployment_failure", "77")
	app.client.ActingAs(app.member).Get("/notifications/telegram").AssertProp("threads", map[string]any{})

	// Telegram needs both the token and the chat.
	owner.From("/notifications/telegram").PatchJSON("/notifications/telegram", map[string]any{"enabled": true, "clear": []string{"chatId"}}).AssertUnprocessable().AssertInvalid("chatId")
	owner.From("/notifications/telegram").PatchJSON("/notifications/telegram", map[string]any{"threads": map[string]string{"nonsense": "1"}}).AssertUnprocessable()
	owner.From("/notifications/telegram").PatchJSON("/notifications/telegram", map[string]any{"threads": map[string]string{"backup_success": ""}}).AssertRedirectBack()
	telegram, _ = model.Query[models.TelegramNotificationSettings]().WhereEq("team_id", 0).First(ctx)
	if telegram.TelegramNotificationsBackupSuccessThreadID != nil {
		t.Fatalf("topic = %v, want it cleared", telegram.TelegramNotificationsBackupSuccessThreadID)
	}
}

func TestU21EventSwitches(t *testing.T) {
	app := u21App(t)
	ctx := app.client.Context()
	owner := app.client.ActingAs(app.owner)

	owner.From("/notifications/slack").PostJSON("/notifications/slack/events/deployment_success", map[string]any{"enabled": true}).AssertRedirectBack()
	owner.From("/notifications/slack").PostJSON("/notifications/slack/events/traefik_outdated", map[string]any{"enabled": false}).AssertRedirectBack()
	slack, _ := model.Query[models.SlackNotificationSettings]().WhereEq("team_id", 0).First(ctx)
	if !slack.DeploymentSuccessSlackNotifications || slack.TraefikOutdatedSlackNotifications {
		t.Fatalf("slack = %+v, want deployment success on and Traefik off", slack)
	}
	owner.Get("/notifications/slack").AssertProp("events.0.events.0.enabled", true)

	owner.From("/notifications/email").PostJSON("/notifications/email/events/deployment_commit_details", map[string]any{"enabled": true}).AssertRedirectBack()
	email, _ := model.Query[models.EmailNotificationSettings]().WhereEq("team_id", 0).First(ctx)
	if !email.DeploymentCommitDetailsEmailNotifications {
		t.Fatalf("email = %+v, want commit details on", email)
	}

	// Anything but a known event is a 404, as abort_unless does in PHP.
	owner.PostJSON("/notifications/slack/events/not_an_event", map[string]any{"enabled": true}).AssertNotFound()
	owner.PostJSON("/notifications/slack/events/deployment_commit_details", map[string]any{"enabled": true}).AssertNotFound()
	owner.PostJSON("/notifications/slack/events/slack_enabled", map[string]any{"enabled": true}).AssertNotFound()
	u18AssertAudit(t, ctx, "ui.notifications.slack.updated")
}

func TestU21TestNotificationsGoThroughTheSenders(t *testing.T) {
	app := u21App(t)
	ctx := app.client.Context()
	u21UseLookup(t)
	owner := app.client.ActingAs(app.owner)

	fake := httpclienttest.New(app.client).PreventStrayRequests().
		Respond("hooks.example.com/*", httpclienttest.Status(204)).
		Respond("api.pushover.net/*", httpclienttest.JSON(map[string]any{"status": 1})).
		Respond("api.telegram.org/botGOOD/*", httpclienttest.JSON(map[string]any{"ok": true})).
		Respond("api.telegram.org/botBAD/*", httpclienttest.JSON(map[string]any{"ok": false, "description": "Unauthorized"}).WithStatus(401))

	// Nothing is sent while a channel is off.
	owner.From("/notifications/discord").PostJSON("/notifications/discord/test", nil).AssertRedirectBack()
	fake.AssertNothingSent()

	for channel, values := range map[string]map[string]string{
		"discord":  {"webhookUrl": "https://hooks.example.com/discord"},
		"slack":    {"webhookUrl": "https://hooks.example.com/slack"},
		"webhook":  {"url": "https://hooks.example.com/custom"},
		"pushover": {"userKey": "user-key", "apiToken": "api-token"},
	} {
		owner.From("/notifications/"+channel).PatchJSON("/notifications/"+channel, map[string]any{"enabled": true, "values": values}).AssertRedirectBack()
		before := len(fake.Sent())
		owner.From("/notifications/"+channel).PostJSON("/notifications/"+channel+"/test", nil).AssertRedirectBack()
		if sent := fake.Sent(); len(sent) != before+1 {
			t.Fatalf("%s: %d requests after the test, want %d", channel, len(sent), before+1)
		}
	}
	fake.AssertSent(func(req *httpclienttest.Request) bool { return strings.Contains(req.URL, "hooks.example.com/discord") })
	fake.AssertSent(func(req *httpclienttest.Request) bool { return strings.Contains(req.URL, "hooks.example.com/slack") })
	fake.AssertSent(func(req *httpclienttest.Request) bool { return strings.Contains(req.URL, "hooks.example.com/custom") })
	fake.AssertSent(func(req *httpclienttest.Request) bool { return strings.Contains(req.URL, "api.pushover.net") })

	// Telegram posts to the bot of the saved token and shows a refusal.
	owner.From("/notifications/telegram").PostJSON("/notifications/telegram/test", nil).AssertRedirectBack()
	owner.From("/notifications/telegram").PatchJSON("/notifications/telegram", map[string]any{"enabled": true, "values": map[string]string{"token": "GOOD", "chatId": "42"}}).AssertRedirectBack()
	owner.From("/notifications/telegram").PostJSON("/notifications/telegram/test", nil).AssertRedirectBack()
	fake.AssertSent(func(req *httpclienttest.Request) bool {
		return strings.Contains(req.URL, "api.telegram.org/botGOOD/sendMessage")
	})
	owner.From("/notifications/telegram").PatchJSON("/notifications/telegram", map[string]any{"values": map[string]string{"token": "BAD"}}).AssertRedirectBack()
	owner.From("/notifications/telegram").PostJSON("/notifications/telegram/test", nil).AssertRedirectBack().AssertFlash("toast.type", "error")
	fake.AssertSent(func(req *httpclienttest.Request) bool {
		return strings.Contains(req.URL, "api.telegram.org/botBAD/sendMessage")
	})

	// A rejected test never counts against the channel.
	telegram, _ := model.Query[models.TelegramNotificationSettings]().WhereEq("team_id", 0).First(ctx)
	if telegram.FailureCount != 0 || !telegram.TelegramEnabled {
		t.Fatalf("telegram = %+v, want no failure counted", telegram)
	}
}

func TestU21EmailProviderAndServers(t *testing.T) {
	app := u21App(t)
	ctx := app.client.Context()
	u21UseLookup(t)
	owner := app.client.ActingAs(app.owner)

	sent := []string{}
	restore := notificationsettings.U21UseHooks(notificationsettings.U21Hooks{
		SendTestEmail: func(_ context.Context, team *models.Team, to string) error {
			sent = append(sent, to)

			return nil
		},
	})
	defer restore()

	smtp := func(overrides map[string]any) map[string]any {
		form := map[string]any{
			"provider": "smtp", "smtpServerName": "Office", "smtpFromAddress": "noreply@example.com", "smtpFromName": "Coolify",
			"smtpHost": "smtp.example.com", "smtpPort": "587", "smtpEncryption": "starttls", "smtpUsername": "jane", "smtpPassword": "SMTPSECRET1",
		}
		for key, value := range overrides {
			form[key] = value
		}

		return form
	}

	// An incomplete provider is not saved when it is only selected.
	owner.From("/notifications/email").PatchJSON("/notifications/email", map[string]any{"provider": "smtp", "select": true}).AssertRedirectBack()
	email, _ := model.Query[models.EmailNotificationSettings]().WhereEq("team_id", 0).First(ctx)
	if email.SmtpEnabled {
		t.Fatal("a selected but incomplete SMTP provider was turned on")
	}
	owner.From("/notifications/email").PatchJSON("/notifications/email", map[string]any{"provider": "smtp"}).AssertUnprocessable().AssertInvalid("smtpHost", "smtpFromAddress", "smtpPort")
	owner.From("/notifications/email").PatchJSON("/notifications/email", smtp(map[string]any{"smtpHost": "localhost"})).AssertUnprocessable().AssertInvalid("smtpHost")
	owner.From("/notifications/email").PatchJSON("/notifications/email", smtp(map[string]any{"smtpPort": "70000"})).AssertUnprocessable().AssertInvalid("smtpPort")
	owner.From("/notifications/email").PatchJSON("/notifications/email", smtp(map[string]any{"smtpEhloDomain": "bad domain"})).AssertUnprocessable().AssertInvalid("smtpEhloDomain")
	owner.From("/notifications/email").PatchJSON("/notifications/email", smtp(map[string]any{"smtpHost": "smtp.gmail.com", "smtpUsername": ""})).AssertUnprocessable().AssertInvalid("smtpUsername")

	owner.From("/notifications/email").PatchJSON("/notifications/email", smtp(nil)).AssertRedirectBack()
	email, _ = model.Query[models.EmailNotificationSettings]().WhereEq("team_id", 0).First(ctx)
	if !email.SmtpEnabled || email.ResendEnabled || email.SmtpPassword == nil || email.SmtpPassword.Value != "SMTPSECRET1" || email.SmtpHost.Value != "smtp.example.com" {
		t.Fatalf("email = %+v, want SMTP on", email)
	}
	if raw, _ := u21Raw(t, ctx, "email_notification_settings", 0)["smtp_password"].(string); raw == "" || strings.Contains(raw, "SMTPSECRET1") {
		t.Fatalf("stored password = %q, want an encrypted payload", raw)
	}
	owner.Get("/notifications/email").AssertOK().AssertDontSee("SMTPSECRET1").AssertProp("activeProvider", "smtp").
		AssertProp("smtp.passwordSet", true).AssertProp("smtp.host", "smtp.example.com")
	app.client.ActingAs(app.member).Get("/notifications/email").AssertDontSee("SMTPSECRET1").AssertProp("smtp.passwordSet", false)
	u18AssertAudit(t, ctx, "ui.notifications.email.updated")

	// A blank password keeps the stored one.
	owner.From("/notifications/email").PatchJSON("/notifications/email", smtp(map[string]any{"smtpPassword": "", "smtpFromName": "Platform"})).AssertRedirectBack()
	email, _ = model.Query[models.EmailNotificationSettings]().WhereEq("team_id", 0).First(ctx)
	if email.SmtpPassword == nil || email.SmtpPassword.Value != "SMTPSECRET1" || email.SmtpFromName.Value != "Platform" {
		t.Fatalf("email = %+v, want the password kept and the sender changed", email)
	}

	// A new server keeps the one in use in the list, and the password of the new one starts empty.
	owner.From("/notifications/email").PatchJSON("/notifications/email", smtp(map[string]any{
		"newServer": true, "smtpServerName": "Backup", "smtpHost": "smtp.backup.example.com", "smtpUsername": "", "smtpPassword": "",
	})).AssertRedirectBack()
	email, _ = model.Query[models.EmailNotificationSettings]().WhereEq("team_id", 0).First(ctx)
	saved := email.SavedSmtpServers()
	if len(saved) != 1 || saved[0].Name != "Office" || *saved[0].SmtpPassword != "SMTPSECRET1" || email.SmtpServerNameOrDefault() != "Backup" || email.SmtpPassword != nil {
		t.Fatalf("email = %+v, saved = %+v; want Office saved and Backup in use", email, saved)
	}

	owner.From("/notifications/email").PostJSON("/notifications/email/servers/switch", map[string]any{"id": "missing"}).AssertRedirectBack()
	owner.From("/notifications/email").PostJSON("/notifications/email/servers/switch", map[string]any{"id": saved[0].ID}).AssertRedirectBack()
	email, _ = model.Query[models.EmailNotificationSettings]().WhereEq("team_id", 0).First(ctx)
	if email.SmtpServerNameOrDefault() != "Office" || email.SmtpPassword == nil || email.SmtpPassword.Value != "SMTPSECRET1" || len(email.SavedSmtpServers()) != 1 {
		t.Fatalf("email = %+v, want Office back in use with Backup saved", email)
	}

	owner.From("/notifications/email").PostJSON("/notifications/email/servers/rename", map[string]any{"name": "Main office"}).AssertRedirectBack()
	owner.PostJSON("/notifications/email/servers/rename", map[string]any{"name": "  "}).AssertUnprocessable()
	owner.From("/notifications/email").DeleteJSON("/notifications/email/servers", nil).AssertRedirectBack()
	email, _ = model.Query[models.EmailNotificationSettings]().WhereEq("team_id", 0).First(ctx)
	if email.SmtpServerNameOrDefault() != "Backup" || len(email.SavedSmtpServers()) != 0 {
		t.Fatalf("email = %+v, want the deleted server replaced by Backup", email)
	}
	// The only server cannot be deleted.
	owner.From("/notifications/email").DeleteJSON("/notifications/email/servers", nil).AssertRedirectBack()

	// Resend: the key is required, kept when blank, and removable.
	owner.From("/notifications/email").PatchJSON("/notifications/email", map[string]any{"provider": "resend", "resendFromName": "Coolify", "resendFromAddress": "noreply@example.com"}).AssertUnprocessable().AssertInvalid("resendApiKey")
	owner.From("/notifications/email").PatchJSON("/notifications/email", map[string]any{
		"provider": "resend", "resendApiKey": "re_SECRETKEY", "resendFromName": "Coolify", "resendFromAddress": "noreply@example.com",
		"smtpServerName": "Backup", "smtpHost": "smtp.backup.example.com", "smtpPort": "587", "smtpEncryption": "starttls",
	}).AssertRedirectBack()
	email, _ = model.Query[models.EmailNotificationSettings]().WhereEq("team_id", 0).First(ctx)
	if email.SmtpEnabled || !email.ResendEnabled || email.ResendAPIKey == nil || email.ResendAPIKey.Value != "re_SECRETKEY" {
		t.Fatalf("email = %+v, want Resend the only provider", email)
	}
	owner.Get("/notifications/email").AssertDontSee("re_SECRETKEY").AssertProp("resend.apiKeySet", true).AssertProp("activeProvider", "resend")

	// The test email goes through the saved provider, once every ten seconds.
	owner.From("/notifications/email").PostJSON("/notifications/email/test", map[string]any{"email": "not-an-email"}).AssertUnprocessable()
	owner.From("/notifications/email").PostJSON("/notifications/email/test", map[string]any{"email": "jane@example.com"}).AssertRedirectBack()
	owner.From("/notifications/email").PostJSON("/notifications/email/test", map[string]any{"email": "jane@example.com"}).AssertRedirectBack()
	if len(sent) != 1 || sent[0] != "jane@example.com" {
		t.Fatalf("sent = %v, want exactly one test email", sent)
	}

	// The service choice turns both team providers off, as instantSave does.
	owner.From("/notifications/email").PatchJSON("/notifications/email/service", map[string]any{"useInstance": true}).AssertRedirectBack()
	email, _ = model.Query[models.EmailNotificationSettings]().WhereEq("team_id", 0).First(ctx)
	if !email.UseInstanceEmailSettings || email.SmtpEnabled || email.ResendEnabled {
		t.Fatalf("email = %+v, want the instance settings in use and both providers off", email)
	}
	owner.Get("/notifications/email").AssertProp("useInstanceSettings", true).AssertProp("activeProvider", "none")
	owner.From("/notifications/email").PatchJSON("/notifications/email/service", map[string]any{"useInstance": false}).AssertRedirectBack()
}

func TestU21EmailTestNeedsAProvider(t *testing.T) {
	app := u21App(t)
	owner := app.client.ActingAs(app.owner)

	sent := []string{}
	restore := notificationsettings.U21UseHooks(notificationsettings.U21Hooks{
		SendTestEmail: func(_ context.Context, _ *models.Team, to string) error {
			sent = append(sent, to)

			return nil
		},
	})
	defer restore()

	owner.From("/notifications/email").PostJSON("/notifications/email/test", map[string]any{"email": "jane@example.com"}).AssertRedirectBack()
	if len(sent) != 0 {
		t.Fatalf("sent = %v, want nothing without a provider", sent)
	}
}

func TestU21RootTeamWithoutRowsGetsThem(t *testing.T) {
	app := u21App(t)
	ctx := app.client.Context()
	u21UseLookup(t)
	owner := app.client.ActingAs(app.owner)

	for _, channel := range u21Channels {
		if _, err := db.Exec(ctx, "delete from "+channel+"_notification_settings where team_id = 0"); err != nil {
			t.Fatalf("delete the %s row: %v", channel, err)
		}
	}
	// The pages create the missing rows, so the root team at id 0 can be saved.
	for _, channel := range u21Channels {
		owner.Get("/notifications/" + channel).AssertOK()
	}
	owner.From("/notifications/slack").PatchJSON("/notifications/slack", map[string]any{"enabled": true, "values": map[string]string{"webhookUrl": "https://hooks.example.com/slack"}}).AssertRedirectBack()

	slack, err := model.Query[models.SlackNotificationSettings]().WhereEq("team_id", 0).First(ctx)
	if err != nil || !slack.SlackEnabled {
		t.Fatalf("slack = %+v, %v; want the root team's row saved", slack, err)
	}
	if count, _ := db.Table("slack_notification_settings").Count(ctx); count != 2 {
		t.Fatalf("slack rows = %d, want the root team and the other team", count)
	}
}

func TestU21HostChecksMatchTheRules(t *testing.T) {
	app := u21App(t)
	ctx := app.client.Context()
	u21UseLookup(t)

	for host, want := range map[string]bool{
		"https://hooks.example.com/x": true,
		"http://127.0.0.1/x":          false,
		"http://169.254.169.254/x":    false,
		"file:///etc/passwd":          false,
		"not a url":                   false,
	} {
		if got := notifications.U21CheckWebhookURL(ctx, "webhook url", host) == ""; got != want {
			t.Errorf("webhook %q allowed = %v, want %v", host, got, want)
		}
	}
	if message := notifications.U21CheckSMTPHost(ctx, "localhost"); message == "" {
		t.Error("localhost passed the SMTP host rule")
	}
	if message := notifications.U21CheckSMTPHost(ctx, "smtp.example.com"); message != "" {
		t.Errorf("a public SMTP host was refused: %s", message)
	}
}

func u21UseLookup(t *testing.T) {
	t.Helper()

	restore := notifications.U21UseHostLookup(func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
	})
	t.Cleanup(restore)
}

// u21Snapshot is every notification settings row as text, to prove a refused
// request changed nothing.
func u21Snapshot(t *testing.T, ctx context.Context) string {
	t.Helper()

	return u21TeamSnapshot(t, ctx, -1)
}

// u21TeamSnapshot is the rows of one team, or of all teams for -1.
func u21TeamSnapshot(t *testing.T, ctx context.Context, teamID int) string {
	t.Helper()

	var out strings.Builder
	for _, channel := range u21Channels {
		rows, err := db.Select[string](ctx, "select row_to_json(t)::text from "+channel+"_notification_settings t where (? < 0 or team_id = ?) order by id", teamID, teamID)
		if err != nil {
			t.Fatalf("read the %s settings: %v", channel, err)
		}
		for _, row := range rows {
			out.WriteString(channel + "|" + row + "\n")
		}
	}

	return u21SortLines(out.String())
}

func u21App(t *testing.T) u21Fixture {
	t.Helper()

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_ENV":           "testing",
		"APP_DEBUG":         "true",
		"APP_KEY":           "base64:Zm9vYmFyYmF6cXV4Zm9vYmFyYmF6cXV4Zm9vYmFyYmE=",
		"BCRYPT_ROUNDS":     "4",
		"CACHE_STORE":       "memory",
		"DATABASE_URL":      u21Database(t),
		"FEATURE_STORE":     "memory",
		"INERTIA_SSR":       "false",
		"MAIL_MAILER":       "log",
		"OTEL_SDK_DISABLED": "true",
		"QUEUE_CONNECTION":  "sync",
		"SEARCH_ENGINE":     "database",
		"SELF_HOSTED":       "true",
		"SESSION_DRIVER":    "memory",
		"SMS_SENDER":        "log",
		"WORKFLOW_STORE":    "memory",
	}))
	u18Seed(t, client.Context())
	u21Seed(t, client.Context())

	load := func(email string) *models.User {
		user, err := model.Query[models.User]().WhereEq("email", email).First(client.Context())
		if err != nil {
			t.Fatalf("load %s: %v", email, err)
		}

		return &user
	}

	return u21Fixture{
		client: client,
		owner:  load("jane@example.com"),
		admin:  load("sam@example.net"),
		member: load("alex@example.com"),
		other:  load("dana@example.org"),

		otherAdmin: load("erin@example.org"),
	}
}

// u21Seed adds a second team with its own owner, and the settings rows of both
// teams, as the Team model creates them.
func u21Seed(t *testing.T, ctx context.Context) {
	t.Helper()

	now := time.Now().UTC()
	if err := db.Table("teams").Insert(ctx, db.Values{"id": 50, "name": "Beta Team", "personal_team": false, "created_at": now, "updated_at": now}); err != nil {
		t.Fatalf("seed the second team: %v", err)
	}
	// Dana is a member of the other team, Erin its admin.
	for _, member := range []db.Values{
		{"id": 4, "name": "Dana Beta", "email": "dana@example.org", "role": "member"},
		{"id": 5, "name": "Erin Admin", "email": "erin@example.org", "role": "admin"},
	} {
		role := member["role"]
		delete(member, "role")
		member["password"], member["current_team_id"] = "x", 50
		member["email_verified_at"], member["created_at"], member["updated_at"] = now, now, now
		if err := db.Table("users").Insert(ctx, member); err != nil {
			t.Fatalf("seed the other team's user %v: %v", member["id"], err)
		}
		if err := db.Table("team_user").Insert(ctx, db.Values{"team_id": 50, "user_id": member["id"], "role": role, "created_at": now, "updated_at": now}); err != nil {
			t.Fatalf("seed the other team's membership: %v", err)
		}
	}
	for _, teamID := range []int{0, 50} {
		for _, channel := range u21Channels {
			if err := db.Table(channel+"_notification_settings").Insert(ctx, db.Values{"team_id": teamID}); err != nil {
				t.Fatalf("seed the %s settings of team %d: %v", channel, teamID, err)
			}
		}
	}
}

func u21Raw(t *testing.T, ctx context.Context, table string, teamID int) map[string]any {
	t.Helper()

	rows, err := db.Select[string](ctx, "select row_to_json(t)::text from "+table+" t where team_id = ?", teamID)
	if err != nil || len(rows) != 1 {
		t.Fatalf("read %s of team %d: %v (%d rows)", table, teamID, err, len(rows))
	}
	var row map[string]any
	if err := json.Unmarshal([]byte(rows[0]), &row); err != nil {
		t.Fatalf("decode the %s row: %v", table, err)
	}

	return row
}

func u21Database(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the notification settings tests")
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_u21")

	adminURL := *base
	adminURL.Path = "/postgres"
	admin, err := db.Open(db.Config{URL: adminURL.String()}, postgres.Driver)
	if err != nil {
		t.Fatalf("open the Postgres server: %v", err)
	}
	defer admin.Close()

	adminCtx := admin.Context(context.Background())
	existing, err := db.Select[int](adminCtx, "select 1 from pg_database where datname = ?", name)
	if err != nil {
		t.Fatalf("list databases: %v", err)
	}
	if len(existing) == 0 {
		if _, err := db.Exec(adminCtx, "create database "+name); err != nil {
			t.Fatalf("create the %s database: %v", name, err)
		}
	}

	targetURL := *base
	targetURL.Path = "/" + name
	target, err := db.Open(db.Config{URL: targetURL.String()}, postgres.Driver)
	if err != nil {
		t.Fatalf("open the %s database: %v", name, err)
	}
	defer target.Close()

	dump, err := os.ReadFile("../../../tests/Fixtures/schema/pgsql-schema.sql")
	if err != nil {
		t.Fatalf("read the PHP schema: %v", err)
	}

	ctx := target.Context(context.Background())
	for _, table := range u21Tables {
		if err := u006CreateTable(t, ctx, string(dump), table, table != "sessions"); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, "truncate table public."+table+" restart identity cascade"); err != nil {
			t.Fatalf("clear %s: %v", table, err)
		}
	}

	return targetURL.String()
}

func u21SortLines(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	slices.Sort(lines)

	return strings.Join(lines, "\n")
}

// A team that turns on every channel gets real notifications on them, through
// the channels bootstrap registers. A message whose type no registered channel
// sends panics in the notification framework at send time.
func TestU21RealSendsReachEveryEnabledChannel(t *testing.T) {
	app := u21App(t)
	ctx := app.client.Context()
	u21UseLookup(t)
	owner := app.client.ActingAs(app.owner)

	fake := httpclienttest.New(app.client).PreventStrayRequests().
		Respond("hooks.example.com/*", httpclienttest.Status(204)).
		Respond("api.pushover.net/*", httpclienttest.JSON(map[string]any{"status": 1})).
		Respond("api.telegram.org/*", httpclienttest.JSON(map[string]any{"ok": true}))

	for channel, values := range map[string]map[string]string{
		"discord":  {"webhookUrl": "https://hooks.example.com/discord"},
		"slack":    {"webhookUrl": "https://hooks.example.com/slack"},
		"webhook":  {"url": "https://hooks.example.com/custom"},
		"pushover": {"userKey": "user-key", "apiToken": "api-token"},
		"telegram": {"token": "GOOD", "chatId": "42"},
	} {
		owner.From("/notifications/"+channel).PatchJSON("/notifications/"+channel, map[string]any{"enabled": true, "values": values}).AssertRedirectBack()
	}

	team, err := model.Query[models.Team]().WhereEq("id", 0).First(ctx)
	if err != nil {
		t.Fatalf("load the root team: %v", err)
	}
	if err := notifications.Send(ctx, &team, notifications.GeneralNotification{Message: "Hello", Success: true, AppURL: "https://coolify.example.com"}); err != nil {
		t.Fatalf("send: %v", err)
	}

	// The webhook channel resolves its host with real DNS at send time and
	// blocks it here; TestU21EveryMessageHasARegisteredChannel covers its type.
	for _, target := range []string{"hooks.example.com/discord", "hooks.example.com/slack", "api.pushover.net", "api.telegram.org/botGOOD/sendMessage"} {
		fake.AssertSent(func(req *httpclienttest.Request) bool { return strings.Contains(req.URL, target) })
	}
}
