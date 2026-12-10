package feature_test

import (
	"context"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/webtest"

	"app/bootstrap"
	"app/handlers/instancesettings"
	"app/models"
	"app/tests/dbname"
)

// U-20: the instance settings pages. The tests drive the real handlers over
// the PHP schema, with the root team at id 0 and the instance row at id 0.

var u20Tables = append([]string{
	"oauth_settings",
	"scheduled_database_backups",
	"scheduled_database_backup_executions",
	"database_backup_s3_replicas",
	"scheduled_database_backup_s3_storage",
	"standalone_dockers",
	"service_applications",
	"service_databases",
	"application_previews",
	"email_notification_settings",
}, u18Tables...)

type u20Fixture struct {
	client *laraveltest.Client
	owner  *models.User
	admin  *models.User
	member *models.User
}

func TestU20PagesRenderForAnInstanceAdmin(t *testing.T) {
	app := u20App(t)
	owner := app.client.ActingAs(app.owner)

	owner.Get("/settings").AssertOK().AssertInertia("Settings/General").
		AssertProp("settings.instanceTimezone", "UTC")
	owner.Get("/settings/advanced").AssertOK().AssertInertia("Settings/Advanced")
	owner.Get("/settings/updates").AssertOK().AssertInertia("Settings/Updates")
	owner.Get("/settings/email").AssertOK().AssertInertia("Settings/Email").AssertProp("activeProvider", "none")
	owner.Get("/settings/backup").AssertOK().AssertInertia("Settings/Backup").AssertProp("database", nil)
	owner.Get("/settings/oauth").AssertOK().AssertInertia("Settings/Oauth").AssertProp("selectedProvider", "")
	owner.Get("/settings/oauth/github").AssertOK().AssertInertia("Settings/Oauth").AssertProp("selectedProvider", "github")
	owner.Get("/settings/oauth/nothing").AssertNotFound()

	// An admin of the root team is an instance admin too.
	app.client.ActingAs(app.admin).Get("/settings").AssertOK()
}

func TestU20OnlyInstanceAdminsMayUseTheSettings(t *testing.T) {
	app := u20App(t)
	member := app.client.ActingAs(app.member)

	for _, path := range []string{"/settings", "/settings/advanced", "/settings/updates", "/settings/email", "/settings/backup", "/settings/oauth"} {
		member.Get(path).AssertRedirectToRoute("dashboard")
	}
	for _, change := range []struct{ path string }{
		{"/settings"}, {"/settings/advanced"}, {"/settings/updates"}, {"/settings/email"}, {"/settings/oauth"}, {"/settings/oauth/github"},
		{"/settings/backup/before-update"}, {"/settings/backup/schedule"}, {"/settings/backup/database"},
	} {
		member.PatchJSON(change.path, map[string]any{"instanceName": "Hijacked"}).AssertForbidden()
	}
	member.PostJSON("/settings/email/test", map[string]any{"email": "jane@example.com"}).AssertForbidden()
	member.PostJSON("/settings/backup/configure", map[string]any{}).AssertForbidden()

	settings, err := models.InstanceSettingsFor(app.client.Context())
	if err != nil || u20Text(settings.InstanceName) == "Hijacked" {
		t.Fatalf("instance settings = %+v, %v; want them untouched", settings, err)
	}

	app.client.WithoutRedirects().Get("/settings").AssertRedirectToRoute("login")
}

func TestU20GeneralSettingsSaveOnTheInstanceRow(t *testing.T) {
	app := u20App(t)
	ctx := app.client.Context()
	owner := app.client.ActingAs(app.owner)
	restore := instancesettings.U20UseHooks(instancesettings.U20Hooks{
		CheckDNS: func(context.Context, string, *models.Server) (bool, error) { return true, nil },
	})
	defer restore()

	owner.From("/settings").PatchJSON("/settings", map[string]any{
		"fqdn":                         "https://coolify.example.com/dashboard?x=1",
		"isDashboardForceHttpsEnabled": false,
		"instanceName":                 "Platform",
		"publicIpv4":                   "203.0.113.9",
		"publicIpv6":                   "2001:db8::9",
		"instanceTimezone":             "Europe/Paris",
	}).AssertRedirectBack()

	settings, err := models.InstanceSettingsFor(ctx)
	if err != nil {
		t.Fatalf("reload the instance settings: %v", err)
	}
	if settings.FQDN == nil || *settings.FQDN != "https://coolify.example.com" {
		t.Fatalf("fqdn = %v, want the normalized URL", settings.FQDN)
	}
	if settings.InstanceName == nil || *settings.InstanceName != "Platform" || settings.InstanceTimezone != "Europe/Paris" || settings.IsDashboardForceHTTPSEnabled {
		t.Fatalf("settings = %+v, want the saved values", settings)
	}
	u18AssertAudit(t, ctx, "ui.instance.settings.updated")

	owner.From("/settings").PatchJSON("/settings", map[string]any{"instanceTimezone": "Mars/Olympus"}).AssertUnprocessable()
	owner.From("/settings").PatchJSON("/settings", map[string]any{"instanceTimezone": "UTC", "publicIpv4": "999.1.1.1"}).AssertUnprocessable()
	owner.From("/settings").PatchJSON("/settings", map[string]any{"instanceTimezone": "UTC", "fqdn": "not a url"}).AssertUnprocessable()
}

func TestU20AdvancedSettingsNormalizeTheirInput(t *testing.T) {
	app := u20App(t)
	ctx := app.client.Context()
	owner := app.client.ActingAs(app.owner)

	owner.From("/settings/advanced").PatchJSON("/settings/advanced", map[string]any{
		"isRegistrationEnabled":       false,
		"isApiEnabled":                true,
		"allowedIps":                  "10.0.0.1, 10.0.0.1, 192.168.0.0/16",
		"customDnsServers":            "1.1.1.1, 8.8.8.8",
		"webhookAllowedInternalHosts": "hooks.example.local\n10.50.0.0/16",
		"webhookAllowLocalhost":       true,
		"avatarStorage":               "local",
		"fileDownloadStorage":         "stream",
		"isDnsValidationEnabled":      true,
	}).AssertRedirectBack()

	settings, err := models.InstanceSettingsFor(ctx)
	if err != nil {
		t.Fatalf("reload the instance settings: %v", err)
	}
	if settings.IsRegistrationEnabled || !settings.IsAPIEnabled {
		t.Fatalf("settings = %+v, want registration off and the API on", settings)
	}
	if settings.AllowedIps == nil || *settings.AllowedIps != "10.0.0.1,192.168.0.0/16" {
		t.Fatalf("allowed_ips = %v, want the deduplicated list", settings.AllowedIps)
	}

	owner.From("/settings/advanced").PatchJSON("/settings/advanced", map[string]any{"allowedIps": "not-an-ip"}).AssertUnprocessable()
	owner.From("/settings/advanced").PatchJSON("/settings/advanced", map[string]any{"customDnsServers": "bad dns"}).AssertUnprocessable()
	owner.From("/settings/advanced").PatchJSON("/settings/advanced", map[string]any{"avatarStorage": "s3:99"}).AssertUnprocessable()
}

func TestU20UpdateSettingsSwitchChannelAndCheck(t *testing.T) {
	app := u20App(t)
	ctx := app.client.Context()
	owner := app.client.ActingAs(app.owner)

	checks, registries := 0, []string{}
	restore := instancesettings.U20UseHooks(instancesettings.U20Hooks{
		CheckForUpdates: func(context.Context) error { checks++; return nil },
		SyncRegistry: func(_ context.Context, _ *models.Server, registry string) error {
			registries = append(registries, registry)

			return nil
		},
	})
	defer restore()

	owner.From("/settings/updates").PatchJSON("/settings/updates", map[string]any{
		"autoUpdateFrequency":  "0 3 * * *",
		"updateCheckFrequency": "@hourly",
		"isAutoUpdateEnabled":  true,
		"dockerRegistryUrl":    "ghcr.io",
		"updateChannel":        "nightly",
	}).AssertRedirectBack()

	settings, err := models.InstanceSettingsFor(ctx)
	if err != nil {
		t.Fatalf("reload the instance settings: %v", err)
	}
	if settings.UpdateChannel != "nightly" || settings.AutoUpdateFrequency != "0 3 * * *" || !settings.IsAutoUpdateEnabled {
		t.Fatalf("settings = %+v, want the saved update settings", settings)
	}
	if checks != 1 || len(registries) != 1 || registries[0] != "ghcr.io" {
		t.Fatalf("checks = %d, registries = %v; want one check and one registry sync", checks, registries)
	}

	owner.From("/settings/updates").PatchJSON("/settings/updates", map[string]any{
		"autoUpdateFrequency": "nonsense", "isAutoUpdateEnabled": true, "updateCheckFrequency": "@hourly", "dockerRegistryUrl": "ghcr.io", "updateChannel": "stable",
	}).AssertUnprocessable()
	owner.From("/settings/updates").PatchJSON("/settings/updates", map[string]any{
		"autoUpdateFrequency": "@daily", "updateCheckFrequency": "@hourly", "dockerRegistryUrl": "ghcr.io", "updateChannel": "custom", "updateCustomTag": "bad tag!",
	}).AssertUnprocessable()

	owner.From("/settings/updates").PostJSON("/settings/updates/check", map[string]any{}).AssertRedirectBack()
	if checks != 2 {
		t.Fatalf("checks = %d, want the manual check to run", checks)
	}
}

func TestU20EmailSettingsKeepSecretsEncrypted(t *testing.T) {
	app := u20App(t)
	ctx := app.client.Context()
	owner := app.client.ActingAs(app.owner)

	form := map[string]any{
		"emailProvider":   "smtp",
		"smtpServerName":  "Primary",
		"smtpFromAddress": "noreply@example.com",
		"smtpFromName":    "Coolify",
		"smtpHost":        "smtp.example.com",
		"smtpPort":        "587",
		"smtpEncryption":  "starttls",
		"smtpUsername":    "mailer",
		"smtpPassword":    "s3cret-password",
	}
	owner.From("/settings/email").PatchJSON("/settings/email", form).AssertRedirectBack()

	rows, err := db.Select[struct {
		Password *string `db:"smtp_password"`
		Enabled  bool    `db:"smtp_enabled"`
	}](ctx, "select smtp_password, smtp_enabled from instance_settings where id = 0")
	if err != nil || len(rows) != 1 {
		t.Fatalf("read the stored password: %v", err)
	}
	raw := rows[0]
	if !raw.Enabled || raw.Password == nil || strings.Contains(*raw.Password, "s3cret") {
		t.Fatalf("stored password = %v, enabled = %v; want an encrypted value and SMTP on", raw.Password, raw.Enabled)
	}
	if plain, err := crypt.DecryptString(ctx, *raw.Password); err != nil || plain != "s3cret-password" {
		t.Fatalf("decrypted password = %q, %v", plain, err)
	}

	page := owner.Get("/settings/email").AssertOK().AssertInertia("Settings/Email")
	page.AssertProp("smtp.passwordSet", true).AssertProp("activeProvider", "smtp")
	if strings.Contains(page.Body, "s3cret") {
		t.Fatal("the email page sent the SMTP password to the browser")
	}

	// A blank password keeps the stored one.
	form["smtpPassword"] = ""
	form["smtpFromName"] = "Coolify Mail"
	owner.From("/settings/email").PatchJSON("/settings/email", form).AssertRedirectBack()
	settings, _ := models.InstanceSettingsFor(ctx)
	if plain := u20Text(settings.SmtpPassword); plain != "s3cret-password" {
		t.Fatalf("password after a blank save = %q, want it kept", plain)
	}

	// Missing fields refuse the save, and picking a provider silently does not save.
	owner.From("/settings/email").PatchJSON("/settings/email", map[string]any{"emailProvider": "resend"}).AssertUnprocessable()
	owner.From("/settings/email").PatchJSON("/settings/email", map[string]any{"emailProvider": "resend", "select": true}).AssertRedirectBack()
	owner.From("/settings/email").PatchJSON("/settings/email", map[string]any{"emailProvider": "bogus"}).AssertUnprocessable()
	settings, _ = models.InstanceSettingsFor(ctx)
	if !settings.SmtpEnabled || settings.ResendEnabled {
		t.Fatalf("smtp = %v, resend = %v; want the refused change left alone", settings.SmtpEnabled, settings.ResendEnabled)
	}

	u18AssertAudit(t, ctx, "ui.settings.email.updated")
}

func TestU20SMTPServersSwitchRenameAndDelete(t *testing.T) {
	app := u20App(t)
	ctx := app.client.Context()
	owner := app.client.ActingAs(app.owner)

	save := func(name, host string, newServer bool) {
		owner.From("/settings/email").PatchJSON("/settings/email", map[string]any{
			"emailProvider": "smtp", "newServer": newServer, "smtpServerName": name, "smtpFromAddress": "noreply@example.com",
			"smtpFromName": "Coolify", "smtpHost": host, "smtpPort": "25", "smtpEncryption": "none",
		}).AssertRedirectBack()
	}
	save("First", "smtp1.example.com", false)
	save("Second", "smtp2.example.com", true)

	page := owner.Get("/settings/email").AssertOK()
	page.AssertProp("smtp.serverName", "Second").AssertProp("smtp.savedServers", 1)

	settings, _ := models.InstanceSettingsFor(ctx)
	saved, err := crypt.Decrypt[[]models.SmtpServer](ctx, *settings.SmtpServers)
	if err != nil || len(saved) != 1 || saved[0].Name != "First" || *saved[0].SmtpHost != "smtp1.example.com" {
		t.Fatalf("saved servers = %+v, %v; want the first server kept", saved, err)
	}

	owner.From("/settings/email").PostJSON("/settings/email/servers/rename", map[string]any{"name": "  "}).AssertUnprocessable()
	owner.From("/settings/email").PostJSON("/settings/email/servers/rename", map[string]any{"name": "Renamed"}).AssertRedirectBack()

	owner.From("/settings/email").PostJSON("/settings/email/servers/switch", map[string]any{"id": saved[0].ID}).AssertRedirectBack()
	settings, _ = models.InstanceSettingsFor(ctx)
	if u20Text(settings.SmtpHost) != "smtp1.example.com" || u20Text(settings.SmtpServerName) != "First" {
		t.Fatalf("active server = %s / %s, want the first one back", u20Text(settings.SmtpServerName), u20Text(settings.SmtpHost))
	}
	saved, _ = crypt.Decrypt[[]models.SmtpServer](ctx, *settings.SmtpServers)
	if len(saved) != 1 || saved[0].Name != "Renamed" {
		t.Fatalf("saved servers = %+v, want the renamed one kept", saved)
	}

	owner.From("/settings/email").Delete("/settings/email/servers").AssertRedirectBack()
	settings, _ = models.InstanceSettingsFor(ctx)
	if u20Text(settings.SmtpHost) != "smtp2.example.com" {
		t.Fatalf("active host = %s, want the second server after the delete", u20Text(settings.SmtpHost))
	}
	saved, _ = crypt.Decrypt[[]models.SmtpServer](ctx, *settings.SmtpServers)
	if len(saved) != 0 {
		t.Fatalf("saved servers = %+v, want none", saved)
	}
}

func TestU20TestEmailUsesTheSavedSettings(t *testing.T) {
	app := u20App(t)
	owner := app.client.ActingAs(app.owner).From("/settings/email")

	sent := []string{}
	restore := instancesettings.U20UseHooks(instancesettings.U20Hooks{
		SendTestEmail: func(_ context.Context, _ *models.Team, to string, _ bool) error {
			sent = append(sent, to)

			return nil
		},
	})
	defer restore()

	owner.PostJSON("/settings/email/test", map[string]any{"email": "jane@example.com"}).AssertRedirectBack()
	if len(sent) != 0 {
		t.Fatalf("sent = %v, want nothing without a provider", sent)
	}

	if _, err := db.Table("instance_settings").WhereEq("id", 0).Update(app.client.Context(), db.Values{"smtp_enabled": true}); err != nil {
		t.Fatalf("enable SMTP: %v", err)
	}
	owner.PostJSON("/settings/email/test", map[string]any{"email": "not-an-email"}).AssertUnprocessable()
	owner.PostJSON("/settings/email/test", map[string]any{"email": "jane@example.com", "usesNotificationSender": true}).AssertUnprocessable()
	owner.PostJSON("/settings/email/test", map[string]any{"email": "jane@example.com"}).AssertRedirectBack()
	if len(sent) != 1 || sent[0] != "jane@example.com" {
		t.Fatalf("sent = %v, want one test email", sent)
	}
	// One test per team every ten seconds.
	owner.PostJSON("/settings/email/test", map[string]any{"email": "jane@example.com"}).AssertRedirectBack()
	if len(sent) != 1 {
		t.Fatalf("sent = %v, want the second test rate limited", sent)
	}

}

func TestU20OauthSecretsAreEncryptedAndNeverReturned(t *testing.T) {
	app := u20App(t)
	ctx := app.client.Context()
	owner := app.client.ActingAs(app.owner)

	owner.From("/settings/oauth").PatchJSON("/settings/oauth/github", map[string]any{
		"enabled": true, "clientId": "client-1", "clientSecret": "oauth-secret", "allowRegistration": true, "usePkce": true,
	}).AssertRedirectBack()

	rows, err := db.Select[struct {
		Secret  *string `db:"client_secret"`
		Enabled bool    `db:"enabled"`
	}](ctx, "select client_secret, enabled from oauth_settings where provider = 'github'")
	if err != nil || len(rows) != 1 {
		t.Fatalf("read the OAuth row: %v", err)
	}
	if !rows[0].Enabled || rows[0].Secret == nil || strings.Contains(*rows[0].Secret, "oauth-secret") {
		t.Fatalf("row = %+v, want it enabled with an encrypted secret", rows[0])
	}
	if plain, err := crypt.DecryptString(ctx, *rows[0].Secret); err != nil || plain != "oauth-secret" {
		t.Fatalf("decrypted secret = %q, %v", plain, err)
	}

	page := owner.Get("/settings/oauth").AssertOK()
	if strings.Contains(page.Body, "oauth-secret") {
		t.Fatal("the OAuth page sent the client secret to the browser")
	}

	// A blank secret keeps the stored one.
	owner.From("/settings/oauth").PatchJSON("/settings/oauth/github", map[string]any{"enabled": true, "clientId": "client-2", "clientSecret": ""}).AssertRedirectBack()
	provider, _ := model.Query[models.OauthSetting]().WhereEq("provider", "github").First(ctx)
	if provider.ClientSecret == nil || provider.ClientSecret.Value != "oauth-secret" || u20Text(provider.ClientID) != "client-2" {
		t.Fatalf("provider = %+v, want the secret kept and the id changed", provider)
	}

	// Enabling a provider without credentials saves it disabled.
	owner.From("/settings/oauth").PatchJSON("/settings/oauth/gitlab", map[string]any{"enabled": true}).AssertRedirectBack()
	gitlab, _ := model.Query[models.OauthSetting]().WhereEq("provider", "gitlab").First(ctx)
	if gitlab.Enabled {
		t.Fatal("gitlab was enabled without credentials")
	}

	owner.From("/settings/oauth").PatchJSON("/settings/oauth/github", map[string]any{
		"enabled": true, "clientId": "client-2", "redirectUri": "https://coolify.example.com/wrong/path",
	}).AssertUnprocessable()
	owner.From("/settings/oauth").PatchJSON("/settings/oauth/github", map[string]any{
		"enabled": true, "clientId": "client-2", "redirectUri": "https://coolify.example.com/auth/github/callback",
	}).AssertRedirectBack()
	owner.From("/settings/oauth").PatchJSON("/settings/oauth/nothing", map[string]any{}).AssertNotFound()

	owner.From("/settings/oauth").PatchJSON("/settings/oauth", map[string]any{"disableRegistrationWhenOauthEnabled": true}).AssertRedirectBack()
	settings, _ := models.InstanceSettingsFor(ctx)
	if !settings.DisableRegistrationWhenOauthEnabled {
		t.Fatal("the registration policy was not saved")
	}
	u18AssertAudit(t, ctx, "ui.oauth_setting.updated")
}

func TestU20BackupConfigureAndSchedule(t *testing.T) {
	app := u20App(t)
	ctx := app.client.Context()
	owner := app.client.ActingAs(app.owner)

	inspect := `[{"Config":{"Env":["POSTGRES_USER=coolify","POSTGRES_PASSWORD=db-secret","POSTGRES_DB=coolify"]}}]`
	restore := instancesettings.U20UseHooks(instancesettings.U20Hooks{
		InspectCoolifyDB: func(context.Context, *models.Server) (string, error) { return inspect, nil },
	})
	defer restore()

	owner.From("/settings/backup").PostJSON("/settings/backup/configure", map[string]any{}).AssertRedirectBack()

	database, err := model.Find[models.StandalonePostgresql](ctx, 0)
	if err != nil || database.PostgresUser != "coolify" {
		t.Fatalf("instance database = %+v, %v; want the coolify-db credentials", database, err)
	}
	schedule, err := model.Query[models.ScheduledDatabaseBackup]().WhereEq("database_id", 0).First(ctx)
	if err != nil || !schedule.Enabled || schedule.SaveS3 || schedule.Frequency != "0 0 * * *" {
		t.Fatalf("schedule = %+v, %v; want the daily local schedule", schedule, err)
	}

	// Configuring again changes nothing.
	owner.From("/settings/backup").PostJSON("/settings/backup/configure", map[string]any{}).AssertRedirectBack()
	count, err := db.Table("scheduled_database_backups").Count(ctx)
	if err != nil || count != 1 {
		t.Fatalf("schedules = %d, %v; want one", count, err)
	}

	owner.Get("/settings/backup").AssertOK().AssertInertia("Settings/Backup").
		AssertProp("database.postgresUser", "coolify").
		AssertProp("schedule.frequency", "0 0 * * *")

	owner.From("/settings/backup").PatchJSON("/settings/backup/schedule", map[string]any{
		"frequency": "@weekly", "enabled": true, "timeout": "7200", "amountLocal": "5", "daysLocal": "14", "maxLocal": "1.5",
	}).AssertRedirectBack()
	schedule, _ = model.Query[models.ScheduledDatabaseBackup]().WhereEq("database_id", 0).First(ctx)
	if schedule.Frequency != "@weekly" || schedule.Timeout != 7200 || schedule.DatabaseBackupRetentionAmountLocally != 5 {
		t.Fatalf("schedule = %+v, want the saved values", schedule)
	}

	owner.From("/settings/backup").PatchJSON("/settings/backup/schedule", map[string]any{"frequency": "not cron", "enabled": true}).AssertUnprocessable()
	owner.From("/settings/backup").PatchJSON("/settings/backup/schedule", map[string]any{"frequency": "@daily", "timeout": "5"}).AssertUnprocessable()
	owner.From("/settings/backup").PatchJSON("/settings/backup/schedule", map[string]any{"frequency": "@daily", "saveS3": true}).AssertUnprocessable()

	owner.From("/settings/backup").PatchJSON("/settings/backup/database", map[string]any{"description": "Primary Coolify database"}).AssertRedirectBack()
	database, _ = model.Find[models.StandalonePostgresql](ctx, 0)
	if u20Text(database.Description) != "Primary Coolify database" {
		t.Fatalf("description = %v, want the saved text", database.Description)
	}

	owner.From("/settings/backup").PatchJSON("/settings/backup/before-update", map[string]any{"enabled": true}).AssertRedirectBack()
	settings, _ := models.InstanceSettingsFor(ctx)
	if !settings.IsBackupBeforeUpdateEnabled {
		t.Fatal("the backup before update flag was not saved")
	}
}

func TestU20DockerInspectFailureDoesNotAddTheDatabase(t *testing.T) {
	app := u20App(t)
	ctx := app.client.Context()
	owner := app.client.ActingAs(app.owner)

	restore := instancesettings.U20UseHooks(instancesettings.U20Hooks{
		InspectCoolifyDB: func(context.Context, *models.Server) (string, error) { return "[]", nil },
	})
	defer restore()

	owner.From("/settings/backup").PostJSON("/settings/backup/configure", map[string]any{}).AssertRedirectBack()
	exists, err := db.Table("standalone_postgresqls").Exists(ctx)
	if err != nil || exists {
		t.Fatalf("instance database exists = %v, %v; want none without a container", exists, err)
	}
}

func u20Text[T ~string | *string | *crypt.Encrypted[string]](value T) string {
	switch typed := any(value).(type) {
	case string:
		return typed
	case *string:
		if typed != nil {
			return *typed
		}
	case *crypt.Encrypted[string]:
		if typed != nil {
			return typed.Value
		}
	}

	return ""
}

func u20App(t *testing.T) u20Fixture {
	t.Helper()

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_ENV":           "testing",
		"APP_DEBUG":         "true",
		"APP_KEY":           "base64:Zm9vYmFyYmF6cXV4Zm9vYmFyYmF6cXV4Zm9vYmFyYmE=",
		"BCRYPT_ROUNDS":     "4",
		"CACHE_STORE":       "memory",
		"DATABASE_URL":      u20Database(t),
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
	u20Seed(t, client.Context())

	load := func(email string) *models.User {
		user, err := model.Query[models.User]().WhereEq("email", email).First(client.Context())
		if err != nil {
			t.Fatalf("load %s: %v", email, err)
		}

		return &user
	}

	return u20Fixture{client: client, owner: load("jane@example.com"), admin: load("sam@example.net"), member: load("alex@example.com")}
}

func u20Seed(t *testing.T, ctx context.Context) {
	t.Helper()

	now := time.Now().UTC()
	if err := db.Table("servers").Insert(ctx, db.Values{
		"id": 0, "uuid": "u20-server-0001", "name": "localhost", "ip": "127.0.0.1", "team_id": 0, "private_key_id": 0,
		"sentinel_updated_at": now,
	}); err != nil {
		t.Fatalf("seed the localhost server: %v", err)
	}
	if err := db.Table("server_settings").Insert(ctx, db.Values{
		"id": 1, "server_id": 0, "is_reachable": true, "is_usable": true,
	}); err != nil {
		t.Fatalf("seed the server settings: %v", err)
	}
	for _, provider := range []string{"azure", "github", "gitlab", "google", "oidc"} {
		if err := db.Table("oauth_settings").Insert(ctx, db.Values{"provider": provider, "created_at": now, "updated_at": now}); err != nil {
			t.Fatalf("seed the %s OAuth provider: %v", provider, err)
		}
	}
}

func u20Database(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the instance settings tests")
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_u20")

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
	for _, table := range u20Tables {
		if err := u006CreateTable(t, ctx, string(dump), table, table != "sessions"); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, "truncate table public."+table+" restart identity cascade"); err != nil {
			t.Fatalf("clear %s: %v", table, err)
		}
	}

	return targetURL.String()
}

// u20InstanceRow is the whole instance_settings row as text, to prove a
// refused request changed nothing (smtp_servers included).
func u20InstanceRow(t *testing.T, ctx context.Context) string {
	t.Helper()
	rows, err := db.Select[string](ctx, "select row_to_json(i)::text from instance_settings i where id = 0")
	if err != nil || len(rows) != 1 {
		t.Fatalf("read the instance row: %v, %v", rows, err)
	}

	return rows[0]
}

// Every settings write refuses a plain member of the root team and the owner
// of another team: only owners and admins of the root team are instance admins.
func TestU20EveryWriteRefusesNonInstanceAdmins(t *testing.T) {
	app := u20App(t)
	ctx := app.client.Context()
	now := time.Now().UTC()

	if err := db.Table("teams").Insert(ctx, db.Values{"id": 40, "name": "Other Team", "personal_team": false, "created_at": now, "updated_at": now}); err != nil {
		t.Fatalf("seed the other team: %v", err)
	}
	if err := db.Table("users").Insert(ctx, db.Values{"id": 40, "name": "Olive Owner", "email": "olive@example.com", "current_team_id": 40, "created_at": now, "updated_at": now}); err != nil {
		t.Fatalf("seed the other owner: %v", err)
	}
	if err := db.Table("team_user").Insert(ctx, db.Values{"team_id": 40, "user_id": 40, "role": "owner", "created_at": now, "updated_at": now}); err != nil {
		t.Fatalf("seed the other membership: %v", err)
	}
	otherOwner, err := model.Find[models.User](ctx, 40)
	if err != nil {
		t.Fatalf("load the other owner: %v", err)
	}

	before := u20InstanceRow(t, ctx)
	body := map[string]any{"instanceName": "Hijacked", "disableRegistrationWhenOauthEnabled": true, "name": "Hijacked", "email": "jane@example.com"}
	writes := []struct{ method, path string }{
		{"PATCH", "/settings"}, {"POST", "/settings/detect-ips"},
		{"PATCH", "/settings/advanced"}, {"POST", "/settings/advanced/domain-connect/clear"},
		{"PATCH", "/settings/updates"}, {"POST", "/settings/updates/check"},
		{"PATCH", "/settings/oauth"}, {"PATCH", "/settings/oauth/github"},
		{"PATCH", "/settings/email"}, {"POST", "/settings/email/servers/switch"},
		{"POST", "/settings/email/servers/rename"}, {"DELETE", "/settings/email/servers"},
		{"POST", "/settings/email/test"},
		{"POST", "/settings/backup/configure"}, {"PATCH", "/settings/backup/database"},
		{"PATCH", "/settings/backup/before-update"}, {"PATCH", "/settings/backup/schedule"},
		{"POST", "/settings/backup/run"},
	}
	for _, user := range []*models.User{app.member, &otherOwner} {
		client := app.client.ActingAs(user)
		for _, write := range writes {
			var response *webtest.Response
			switch write.method {
			case "PATCH":
				response = client.PatchJSON(write.path, body)
			case "POST":
				response = client.PostJSON(write.path, body)
			case "DELETE":
				response = client.DeleteJSON(write.path, body)
			}
			if response.Status != 403 {
				t.Errorf("%s %s as user %d = %d, want 403", write.method, write.path, user.ID, response.Status)
			}
		}
	}
	if after := u20InstanceRow(t, ctx); after != before {
		t.Fatalf("a refused request changed the instance row:\nbefore %s\nafter  %s", before, after)
	}
}

// A failed form posted by the Inertia page (an HTML request, not JSON) goes
// back with its errors, and none of its fields, secrets included, is kept in
// the session as old input.
func TestU20AFailedFormKeepsNoSecretInTheSession(t *testing.T) {
	app := u20App(t)
	const secret = "smtp-secret-do-not-store"

	response := app.client.ActingAs(app.owner).
		From("/settings/email").
		WithHeader("X-Inertia", "true").
		WithHeader("Accept", "text/html, application/xhtml+xml").
		PatchBody("/settings/email", "application/json", []byte(`{"emailProvider":"smtp","smtpEnabled":true,"smtpHost":"","smtpPassword":"`+secret+`"}`))

	response.AssertSessionPresent("errors")
	response.AssertSessionMissingInput("smtpPassword")
	response.AssertSessionMissing("_old_input.smtpPassword")
}
