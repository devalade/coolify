package models_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/bootstrap"
	"app/models"
	"app/tests/dbname"
)

const (
	m13TeamMorph    = "App\\Models\\Team"
	m13Unreachable  = "App\\Notifications\\Server\\Unreachable"
	m13ClaimTest    = "App\\Notifications\\Team\\ClaimTest"
	m13FailedTest   = "App\\Notifications\\Team\\FailedTest"
	m13RecordedTest = "App\\Notifications\\Team\\RecordedTest"
	m13MarkedTest   = "App\\Notifications\\Team\\MarkedTest"
)

var m13SettingsTables = []string{
	"email_notification_settings",
	"discord_notification_settings",
	"slack_notification_settings",
	"telegram_notification_settings",
	"pushover_notification_settings",
	"webhook_notification_settings",
}

// TestNotificationModelsRoundTripWithPHP is the gate for M-13. It inserts the
// rows the PHP notification models write, reads them through the Go models,
// compares every cast value, exercises the SMTP server and failure tracking
// helpers, updates the rows, and asks the PHP models to read them back.
func TestNotificationModelsRoundTripWithPHP(t *testing.T) {
	ctx, php, autoload, dsn, fixture := notificationRoundTrip(t)

	insertNotificationRows(t, ctx, fixture)
	assertNotificationValues(t, ctx, fixture)
	assertNotificationTeam(t, ctx)
	exerciseSmtpServers(t, ctx)
	expected := updateNotificationRows(t, ctx, fixture)

	verifyNotificationRows(t, php, autoload, dsn, fixture.AppKey, expected, nil)
}

// TestNotificationThrottleRoundTripWithPHP covers the throttle claim, release
// and cleanup behavior, and has PHP read the rows Go wrote.
func TestNotificationThrottleRoundTripWithPHP(t *testing.T) {
	ctx, php, autoload, dsn, fixture := notificationRoundTrip(t)

	insertNotificationRows(t, ctx, fixture)
	assertNotificationPlain(t, "notification_throttles", fixture.Rows["notification_throttles"].Plain,
		findNotificationRow[models.NotificationThrottle](t, ctx, fixture.Rows["notification_throttles"].ID))

	sent, err := models.NotificationWasSent(ctx, m13TeamMorph, 9, m13Unreachable)
	if err != nil || !sent {
		t.Fatalf("the fixture throttle reads as sent=%v, %v", sent, err)
	}

	claimed, err := models.ClaimNotification(ctx, m13TeamMorph, 9, m13ClaimTest, nil)
	if err != nil || !claimed {
		t.Fatalf("the first claim reads as claimed=%v, %v", claimed, err)
	}
	if again, err := models.ClaimNotification(ctx, m13TeamMorph, 9, m13ClaimTest, nil); err != nil || again {
		t.Fatalf("the second claim reads as claimed=%v, %v", again, err)
	}

	future := time.Now().Add(time.Hour)
	if renewed, err := models.ClaimNotification(ctx, m13TeamMorph, 9, m13ClaimTest, &future); err != nil || !renewed {
		t.Fatalf("the renewed claim reads as claimed=%v, %v", renewed, err)
	}

	if sent, err := models.SendNotificationOnce(ctx, m13TeamMorph, 9, m13FailedTest, nil, func() error {
		return errors.New("the provider refused")
	}); err == nil || sent {
		t.Fatalf("a failing send reads as sent=%v, %v", sent, err)
	}
	if was, err := models.NotificationWasSent(ctx, m13TeamMorph, 9, m13FailedTest); err != nil || was {
		t.Fatalf("the failed send left a throttle: sent=%v, %v", was, err)
	}

	if sent, err := models.SendNotificationOnce(ctx, m13TeamMorph, 9, m13RecordedTest, nil, func() error { return nil }); err != nil || !sent {
		t.Fatalf("a sent notification reads as sent=%v, %v", sent, err)
	}
	if err := models.RecordNotificationSent(ctx, m13TeamMorph, 9, m13MarkedTest); err != nil {
		t.Fatalf("mark a notification as sent: %v", err)
	}

	if _, err := models.ClaimNotification(ctx, m13TeamMorph, 999, m13ClaimTest, nil); err != nil {
		t.Fatalf("claim for a missing team: %v", err)
	}
	if _, err := models.ClaimNotification(ctx, "Acme\\Legacy", 1, m13ClaimTest, nil); err != nil {
		t.Fatalf("claim for an unknown type: %v", err)
	}

	deleted, err := models.DeleteOrphanedNotificationThrottles(ctx, map[string]string{m13TeamMorph: "teams"})
	if err != nil {
		t.Fatalf("delete the orphaned throttles: %v", err)
	}
	if deleted != 2 {
		t.Fatalf("the sweep deleted %d throttles, want 2", deleted)
	}

	verifyNotificationRows(t, php, autoload, dsn, fixture.AppKey,
		map[string]row{"notification_throttles": fixture.Rows["notification_throttles"]},
		map[string]any{
			"notifiable_id": 9,
			"sent":          []string{m13Unreachable, m13ClaimTest, m13RecordedTest, m13MarkedTest},
			"released":      []string{m13FailedTest},
		})
}

func findNotificationRow[T any](t *testing.T, ctx context.Context, id int64) *T {
	t.Helper()

	row, err := model.Find[T](ctx, id)
	if err != nil {
		t.Fatalf("read row %d: %v", id, err)
	}

	return &row
}

func notificationRoundTrip(t *testing.T) (context.Context, string, string, string, fixture) {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the notification round trip")
	}
	php, err := exec.LookPath("php")
	if err != nil {
		t.Skip("php is not on PATH")
	}
	autoload := phpAutoload()
	if autoload == "" {
		t.Skip("set COOLIFY_PHP_AUTOLOAD to the PHP app's vendor/autoload.php")
	}

	fixture := generateNotificationRows(t, php, autoload)
	dsn := prepareNotificationDatabase(t, baseURL)

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_KEY":              fixture.AppKey,
		"DATABASE_URL":         dsn,
		"APP_ENV":              "testing",
		"APP_DEBUG":            "true",
		"BCRYPT_ROUNDS":        "4",
		"BROADCAST_CONNECTION": "discard",
		"CACHE_STORE":          "memory",
		"FEATURE_STORE":        "memory",
		"INERTIA_SSR":          "false",
		"MAIL_MAILER":          "log",
		"OTEL_SDK_DISABLED":    "true",
		"QUEUE_CONNECTION":     "sync",
		"SMS_SENDER":           "log",
		"WORKFLOW_STORE":       "memory",
	}))

	return client.Context(), php, autoload, dsn, fixture
}

func generateNotificationRows(t *testing.T, php, autoload string) fixture {
	t.Helper()

	output, err := exec.Command(php, "testdata/m13/generate_rows.php", autoload).Output()
	if err != nil {
		t.Fatalf("generate rows with PHP: %v", err)
	}

	var generated fixture
	decoder := json.NewDecoder(bytes.NewReader(output))
	decoder.UseNumber()
	if err := decoder.Decode(&generated); err != nil {
		t.Fatalf("decode PHP rows: %v", err)
	}

	return generated
}

func prepareNotificationDatabase(t *testing.T, baseURL string) string {
	t.Helper()

	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_m13")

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

	dump, err := os.ReadFile("../../tests/Fixtures/schema/pgsql-schema.sql")
	if err != nil {
		t.Fatalf("read the PHP schema: %v", err)
	}

	ctx := target.Context(context.Background())
	for _, table := range append([]string{"teams", "notification_throttles"}, m13SettingsTables...) {
		if _, err := db.Exec(ctx, "drop table if exists "+table+" cascade"); err != nil {
			t.Fatalf("drop %s: %v", table, err)
		}

		ddl, err := createTableSQL(string(dump), table)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, ddl); err != nil {
			t.Fatalf("create %s: %v", table, err)
		}
		if _, err := db.Exec(ctx, "alter table "+table+" add primary key (id)"); err != nil {
			t.Fatalf("add the primary key of %s: %v", table, err)
		}
	}

	for _, statement := range []string{
		"alter table notification_throttles alter column id add generated by default as identity",
		"alter table notification_throttles alter column id restart with 100",
		"alter table notification_throttles add constraint notification_throttles_unique unique (notifiable_type, notifiable_id, notification)",
	} {
		if _, err := db.Exec(ctx, statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}

	return targetURL.String()
}

func insertNotificationRows(t *testing.T, ctx context.Context, f fixture) {
	t.Helper()

	if err := db.Table("teams").Insert(ctx, db.Values{"id": 9, "name": "Notification Team"}); err != nil {
		t.Fatalf("insert the team: %v", err)
	}

	for _, table := range append(append([]string{}, m13SettingsTables...), "notification_throttles") {
		values := db.Values{}
		for column, value := range f.Rows[table].Raw {
			values[column] = sqlValue(value)
		}
		if err := db.Table(table).Insert(ctx, values); err != nil {
			t.Fatalf("insert %s: %v", table, err)
		}
	}
}

func assertNotificationValues(t *testing.T, ctx context.Context, f fixture) {
	t.Helper()

	assertNotificationPlain(t, "email_notification_settings", f.Rows["email_notification_settings"].Plain,
		findNotificationRow[models.EmailNotificationSettings](t, ctx, f.Rows["email_notification_settings"].ID))
	assertNotificationPlain(t, "discord_notification_settings", f.Rows["discord_notification_settings"].Plain,
		findNotificationRow[models.DiscordNotificationSettings](t, ctx, f.Rows["discord_notification_settings"].ID))
	assertNotificationPlain(t, "slack_notification_settings", f.Rows["slack_notification_settings"].Plain,
		findNotificationRow[models.SlackNotificationSettings](t, ctx, f.Rows["slack_notification_settings"].ID))
	assertNotificationPlain(t, "telegram_notification_settings", f.Rows["telegram_notification_settings"].Plain,
		findNotificationRow[models.TelegramNotificationSettings](t, ctx, f.Rows["telegram_notification_settings"].ID))
	assertNotificationPlain(t, "pushover_notification_settings", f.Rows["pushover_notification_settings"].Plain,
		findNotificationRow[models.PushoverNotificationSettings](t, ctx, f.Rows["pushover_notification_settings"].ID))
	assertNotificationPlain(t, "webhook_notification_settings", f.Rows["webhook_notification_settings"].Plain,
		findNotificationRow[models.WebhookNotificationSettings](t, ctx, f.Rows["webhook_notification_settings"].ID))
	assertNotificationPlain(t, "notification_throttles", f.Rows["notification_throttles"].Plain,
		findNotificationRow[models.NotificationThrottle](t, ctx, f.Rows["notification_throttles"].ID))
}

var m13EncryptedType = reflect.TypeFor[interface {
	Decrypt(*crypt.Encrypter, string) error
}]()

func assertNotificationPlain(t *testing.T, table string, plain map[string]any, stored any) {
	t.Helper()

	value := reflect.ValueOf(stored).Elem()
	for column, want := range plain {
		field, ok := fieldForColumn(value.Type(), column)
		if !ok {
			t.Fatalf("%s has no field for column %s", value.Type(), column)
		}
		assertNotificationField(t, table+"."+column, value.FieldByIndex(field.Index), want)
	}
}

func assertNotificationField(t *testing.T, label string, got reflect.Value, want any) {
	t.Helper()

	for got.Kind() == reflect.Pointer {
		if got.IsNil() {
			if want != nil {
				t.Fatalf("%s is NULL, want %v", label, want)
			}

			return
		}
		got = got.Elem()
	}

	if want == nil {
		t.Fatalf("%s is %v, want NULL", label, got.Interface())
	}

	if got.Kind() == reflect.Struct && reflect.PointerTo(got.Type()).Implements(m13EncryptedType) {
		got = got.FieldByName("Value")
	}

	gotJSON, err := json.Marshal(got.Interface())
	if err != nil {
		t.Fatalf("%s: %v", label, err)
	}
	wantJSON, err := json.Marshal(want)
	if err != nil {
		t.Fatalf("%s: %v", label, err)
	}

	var gotValue, wantValue any
	if err := json.Unmarshal(gotJSON, &gotValue); err != nil {
		t.Fatalf("%s: %v", label, err)
	}
	if err := json.Unmarshal(wantJSON, &wantValue); err != nil {
		t.Fatalf("%s: %v", label, err)
	}
	if !reflect.DeepEqual(gotValue, wantValue) {
		t.Fatalf("%s is %s, want %s", label, gotJSON, wantJSON)
	}
}

func assertNotificationTeam(t *testing.T, ctx context.Context) {
	t.Helper()

	email, err := model.Query[models.EmailNotificationSettings]().With("team").Find(ctx, 1)
	if err != nil {
		t.Fatalf("load the email settings with their team: %v", err)
	}
	if email.Team == nil || email.Team.Name != "Notification Team" {
		t.Fatalf("the email settings' team is %+v", email.Team)
	}
}

func exerciseSmtpServers(t *testing.T, ctx context.Context) {
	t.Helper()

	email := *findNotificationRow[models.EmailNotificationSettings](t, ctx, 1)

	if got := email.SmtpServerNameOrDefault(); got != "Active" {
		t.Fatalf("the SMTP server name is %q, want Active", got)
	}
	servers := email.SavedSmtpServers()
	if len(servers) != 2 || servers[0].Name != "Backup" || servers[1].Name != "Bulk" {
		t.Fatalf("the saved SMTP servers are %+v", servers)
	}
	if email.SmtpHost == nil || email.SmtpHost.Value != "smtp.example.com" {
		t.Fatalf("the SMTP host is %v, want smtp.example.com", email.SmtpHost)
	}

	if !email.SwitchToSmtpServer("saved-server-2") {
		t.Fatal("switching to a saved SMTP server failed")
	}
	if email.SmtpServerNameOrDefault() != "Bulk" || email.SmtpHost.Value != "smtp.bulk.example.com" {
		t.Fatalf("the settings switched to %q at %v", email.SmtpServerNameOrDefault(), email.SmtpHost)
	}
	if email.SwitchToSmtpServer("missing") {
		t.Fatal("switched to an SMTP server that is not saved")
	}

	if !email.DeleteActiveSmtpServer() {
		t.Fatal("deleting the active SMTP server failed")
	}
	if email.SmtpServerNameOrDefault() != "Backup" || email.SmtpHost.Value != "smtp.backup.example.com" {
		t.Fatalf("the settings fell back to %q at %v", email.SmtpServerNameOrDefault(), email.SmtpHost)
	}

	email.KeepActiveSmtpServer()
	servers = email.SavedSmtpServers()
	if len(servers) != 2 || servers[0].Name != "Active" || servers[1].Name != "Backup" {
		t.Fatalf("the kept SMTP servers are %+v", servers)
	}
}

func updateNotificationRows(t *testing.T, ctx context.Context, f fixture) map[string]row {
	t.Helper()

	expected := map[string]row{}
	for table, spec := range f.Rows {
		expected[table] = row{ID: spec.ID, Plain: copyMap(spec.Plain)}
	}

	email := findNotificationRow[models.EmailNotificationSettings](t, ctx, 1)
	goHost, goPort := "smtp.go.example.com", int32(2525)
	if err := model.Update(ctx, email, db.Values{
		"smtp_from_address":                      "go-smtp@example.com",
		"smtp_password":                          "go-smtp-secret",
		"smtp_server_name":                       "Go",
		"resend_enabled":                         true,
		"deployment_success_email_notifications": false,
		"failure_count":                          4,
		"smtp_servers": []models.SmtpServer{{
			ID:       "go-server",
			Name:     "Go",
			SmtpHost: &goHost,
			SmtpPort: &goPort,
		}},
	}); err != nil {
		t.Fatalf("update the email settings: %v", err)
	}
	setPlain(t, expected, "email_notification_settings", map[string]any{
		"smtp_from_address":                      "go-smtp@example.com",
		"smtp_password":                          "go-smtp-secret",
		"smtp_server_name":                       "Go",
		"resend_enabled":                         true,
		"deployment_success_email_notifications": false,
		"failure_count":                          0,
		"smtp_servers": []any{map[string]any{
			"id":                "go-server",
			"name":              "Go",
			"smtp_from_address": nil,
			"smtp_from_name":    nil,
			"smtp_host":         "smtp.go.example.com",
			"smtp_port":         int32(2525),
			"smtp_encryption":   nil,
			"smtp_username":     nil,
			"smtp_password":     nil,
			"smtp_timeout":      nil,
			"smtp_ehlo_domain":  nil,
		}},
	})

	discord := findNotificationRow[models.DiscordNotificationSettings](t, ctx, 2)
	for attempt := 0; attempt < 2; attempt++ {
		if err := discord.RecordDeliveryFailure(ctx, "the webhook answered 404"); err != nil {
			t.Fatalf("record Discord delivery failure %d: %v", attempt+1, err)
		}
		if attempt == 0 && (!discord.IsEnabled() || discord.FailureCount != 2) {
			t.Fatalf("the Discord channel is enabled=%v with %d failures after one failure", discord.IsEnabled(), discord.FailureCount)
		}
	}
	if discord.IsEnabled() || discord.FailureCount != 0 {
		t.Fatalf("the Discord channel is enabled=%v with %d failures", discord.IsEnabled(), discord.FailureCount)
	}
	setPlain(t, expected, "discord_notification_settings", map[string]any{
		"discord_enabled": false,
		"failure_count":   0,
	})

	slack := findNotificationRow[models.SlackNotificationSettings](t, ctx, 3)
	if err := model.Update(ctx, slack, db.Values{
		"slack_webhook_url": "https://hooks.slack.example.com/go",
		"failure_count":     2,
	}); err != nil {
		t.Fatalf("update the Slack settings: %v", err)
	}
	setPlain(t, expected, "slack_notification_settings", map[string]any{
		"slack_webhook_url": "https://hooks.slack.example.com/go",
		"failure_count":     0,
	})

	telegram := findNotificationRow[models.TelegramNotificationSettings](t, ctx, 4)
	if err := telegram.RecordDeliverySuccess(ctx); err != nil {
		t.Fatalf("record a Telegram delivery success: %v", err)
	}
	setPlain(t, expected, "telegram_notification_settings", map[string]any{"failure_count": 0})

	pushover := findNotificationRow[models.PushoverNotificationSettings](t, ctx, 5)
	if err := model.Update(ctx, pushover, db.Values{"pushover_api_token": "go-pushover-token"}); err != nil {
		t.Fatalf("update the Pushover settings: %v", err)
	}
	if err := pushover.RecordDeliveryFailure(ctx, "the API token is invalid"); err != nil {
		t.Fatalf("record a Pushover delivery failure: %v", err)
	}
	if !pushover.IsEnabled() || pushover.FailureCount != 1 {
		t.Fatalf("the Pushover channel is enabled=%v with %d failures", pushover.IsEnabled(), pushover.FailureCount)
	}
	setPlain(t, expected, "pushover_notification_settings", map[string]any{
		"pushover_api_token": "go-pushover-token",
		"failure_count":      1,
	})

	webhook := findNotificationRow[models.WebhookNotificationSettings](t, ctx, 6)
	if err := model.Update(ctx, webhook, db.Values{
		"webhook_url":                        "https://webhook.example.com/go",
		"server_patch_webhook_notifications": false,
	}); err != nil {
		t.Fatalf("update the webhook settings: %v", err)
	}
	setPlain(t, expected, "webhook_notification_settings", map[string]any{
		"webhook_url":                        "https://webhook.example.com/go",
		"server_patch_webhook_notifications": false,
	})

	return expected
}

func verifyNotificationRows(t *testing.T, php, autoload, dsn, appKey string, rows map[string]row, throttles map[string]any) {
	t.Helper()

	parsed, err := url.Parse(dsn)
	if err != nil {
		t.Fatalf("parse the test database URL: %v", err)
	}
	password, _ := parsed.User.Password()
	port, _ := strconv.Atoi(parsed.Port())

	input, err := json.Marshal(map[string]any{
		"app_key": appKey,
		"database": map[string]any{
			"host":     parsed.Hostname(),
			"port":     port,
			"database": strings.TrimPrefix(parsed.Path, "/"),
			"username": parsed.User.Username(),
			"password": password,
		},
		"rows":      rows,
		"throttles": throttles,
	})
	if err != nil {
		t.Fatalf("encode the PHP verification input: %v", err)
	}

	command := exec.Command(php, "testdata/m13/verify_rows.php", autoload)
	command.Stdin = bytes.NewReader(input)

	var stderr bytes.Buffer
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		t.Fatalf("PHP read the rows Go wrote: %v: %s", err, stderr.String())
	}
}

func TestNotificationTablesAndConstants(t *testing.T) {
	for typ, want := range map[string]string{
		"EmailNotificationSettings":    "email_notification_settings",
		"DiscordNotificationSettings":  "discord_notification_settings",
		"SlackNotificationSettings":    "slack_notification_settings",
		"TelegramNotificationSettings": "telegram_notification_settings",
		"PushoverNotificationSettings": "pushover_notification_settings",
		"WebhookNotificationSettings":  "webhook_notification_settings",
		"NotificationThrottle":         "notification_throttles",
	} {
		if got := db.TableName(typ); got != want {
			t.Errorf("TableName(%s) = %s, want %s", typ, got, want)
		}
	}

	if models.DeliveryFailureThreshold != 3 {
		t.Errorf("DeliveryFailureThreshold = %d, want 3", models.DeliveryFailureThreshold)
	}
	if models.FailureReminderIntervalMinutes != 24*60 {
		t.Errorf("FailureReminderIntervalMinutes = %d, want 1440", models.FailureReminderIntervalMinutes)
	}
}

func TestNotificationChannelNames(t *testing.T) {
	for channel, want := range map[models.NotificationChannelSettings]string{
		&models.EmailNotificationSettings{}:    "Email",
		&models.DiscordNotificationSettings{}:  "Discord",
		&models.SlackNotificationSettings{}:    "Slack",
		&models.TelegramNotificationSettings{}: "Telegram",
		&models.PushoverNotificationSettings{}: "Pushover",
		&models.WebhookNotificationSettings{}:  "Webhook",
	} {
		if got := channel.NotificationChannelName(); got != want {
			t.Errorf("NotificationChannelName() = %q, want %q", got, want)
		}
	}
}

func TestEmailSettingsEnabledProviders(t *testing.T) {
	settings := models.EmailNotificationSettings{}
	if settings.IsEnabled() {
		t.Fatal("email is enabled without a provider")
	}
	settings.SmtpEnabled = true
	if !settings.IsEnabled() {
		t.Fatal("email is not enabled with SMTP")
	}
	settings.DisableChannel()
	settings.ResendEnabled = true
	if !settings.IsEnabled() {
		t.Fatal("email is not enabled with Resend")
	}
	settings.DisableChannel()
	settings.UseInstanceEmailSettings = true
	if !settings.IsEnabled() {
		t.Fatal("email is not enabled with the instance settings")
	}
}
