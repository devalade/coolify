package notifications_test

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"os"
	"reflect"
	"strings"
	"testing"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/notification"

	"app/bootstrap"
	"app/models"
	"app/notifications"
	"app/tests/dbname"
)

// TestNotificationSendHonorsTeamSettingsAndThrottle is the N-01 gate for the
// send path: the framework loads the team's channel settings, skips an event
// the team turned off, sends a throttled notification once per interval, and
// releases the throttle when the send fails.
func TestNotificationSendHonorsTeamSettingsAndThrottle(t *testing.T) {
	ctx := n01PrepareDatabase(t)

	team := models.Team{ID: 1, Name: "Acme"}

	t.Run("team settings load with their routes", func(t *testing.T) {
		settings, err := models.LoadTeamNotificationSettings(ctx, team.ID)
		if err != nil {
			t.Fatalf("load the team settings: %v", err)
		}
		if settings.Discord == nil || !settings.Discord.IsEnabled() {
			t.Fatalf("discord settings = %+v, want enabled", settings.Discord)
		}
		if got := n01ChannelNames(settings.EnabledChannels("status_change")); !reflect.DeepEqual(got, []string{"discord"}) {
			t.Fatalf("status_change channels = %v, want [discord]", got)
		}
		if got := n01ChannelNames(settings.EnabledChannels("docker_cleanup_success")); len(got) != 0 {
			t.Fatalf("docker_cleanup_success channels = %v, want none", got)
		}

		recipient := &notifications.Recipient{Team: &team, Settings: settings}
		if got := recipient.DiscordWebhookURL(); got != "https://discord.example.com/api/webhooks/1/token" {
			t.Fatalf("discord route = %q", got)
		}
		if got := recipient.SlackWebhookURL(); got != "" {
			t.Fatalf("slack route with slack off = %q, want empty", got)
		}
		if got := recipient.WebhookURL(); got != "" {
			t.Fatalf("webhook route with the webhook off = %q, want empty", got)
		}
	})

	t.Run("team recipients keep only valid addresses", func(t *testing.T) {
		recipients, err := team.NotificationRecipients(ctx)
		if err != nil {
			t.Fatalf("list the recipients: %v", err)
		}
		want := []string{"alice@example.com", "carol@example.com"}
		if !reflect.DeepEqual(recipients, want) {
			t.Fatalf("recipients = %v, want %v", recipients, want)
		}
	})

	t.Run("a throttled notification goes out once per interval", func(t *testing.T) {
		n := &n01ThrottledNotification{event: "status_change", name: "App\\Notifications\\N01StatusChanged", subject: true}

		if err := notifications.Send(ctx, &team, n); err != nil {
			t.Fatalf("first send: %v", err)
		}
		if err := notifications.Send(ctx, &team, n); err != nil {
			t.Fatalf("second send: %v", err)
		}
		if n.calls != 1 {
			t.Fatalf("messages built %d times, want 1", n.calls)
		}

		sent, err := models.NotificationWasSent(ctx, "App\\Models\\Server", 42, n.name)
		if err != nil || !sent {
			t.Fatalf("the throttle row reads as sent=%v, %v", sent, err)
		}
	})

	t.Run("an event the team turned off sends nothing", func(t *testing.T) {
		n := &n01ThrottledNotification{event: "docker_cleanup_success", name: "App\\Notifications\\N01DockerCleanupSucceeded", subject: true}

		if err := notifications.Send(ctx, &team, n); err != nil {
			t.Fatalf("send: %v", err)
		}
		if n.calls != 0 {
			t.Fatalf("messages built %d times for a channel the team turned off", n.calls)
		}
		if sent, err := models.NotificationWasSent(ctx, "App\\Models\\Server", 42, n.name); err != nil || sent {
			t.Fatalf("a skipped notification claimed its throttle: sent=%v, %v", sent, err)
		}
	})

	t.Run("a failed send releases the throttle", func(t *testing.T) {
		failing := &n01ThrottledNotification{
			event:   "status_change",
			name:    "App\\Notifications\\N01Failing",
			subject: true,
			err:     errors.New("the provider refused"),
		}

		if err := notifications.Send(ctx, &team, failing); err == nil {
			t.Fatal("a failing send returned no error")
		}
		if failing.calls != 1 {
			t.Fatalf("messages built %d times, want 1", failing.calls)
		}
		if sent, err := models.NotificationWasSent(ctx, "App\\Models\\Server", 42, failing.name); err != nil || sent {
			t.Fatalf("the failed send kept its throttle: sent=%v, %v", sent, err)
		}

		failing.err = nil
		if err := notifications.Send(ctx, &team, failing); err != nil {
			t.Fatalf("retry: %v", err)
		}
		if failing.calls != 2 {
			t.Fatalf("messages built %d times after the retry, want 2", failing.calls)
		}
	})

	t.Run("a notification without a throttle sends every time", func(t *testing.T) {
		n := &n01PlainNotification{event: "status_change"}

		if err := notifications.Send(ctx, &team, n); err != nil {
			t.Fatalf("first send: %v", err)
		}
		if err := notifications.Send(ctx, &team, n); err != nil {
			t.Fatalf("second send: %v", err)
		}
		if n.calls != 2 {
			t.Fatalf("messages built %d times, want 2", n.calls)
		}
	})
}

type n01ThrottledNotification struct {
	event   string
	name    string
	subject bool
	err     error
	calls   int
}

func (n *n01ThrottledNotification) Event() string { return n.event }

func (n *n01ThrottledNotification) Messages(*notifications.Recipient) (notification.Messages, error) {
	n.calls++

	return notification.Messages{}, n.err
}

func (n *n01ThrottledNotification) ThrottleName() string { return n.name }

func (n *n01ThrottledNotification) ThrottleSubject() (notifications.Subject, bool) {
	if !n.subject {
		return notifications.Subject{}, false
	}

	return notifications.Subject{Type: "App\\Models\\Server", ID: 42}, true
}

func (n *n01ThrottledNotification) ThrottleIntervalMinutes() int { return 15 }

type n01PlainNotification struct {
	event string
	calls int
}

func (n *n01PlainNotification) Event() string { return n.event }

func (n *n01PlainNotification) Messages(*notifications.Recipient) (notification.Messages, error) {
	n.calls++

	return notification.Messages{}, nil
}

// n01PrepareDatabase builds the team, user, settings, and throttle tables in a
// database of this task's own, inserts the team the tests send for, and returns
// the test context.
func n01PrepareDatabase(t *testing.T) context.Context {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the notification send test")
	}

	dsn := n01CreateDatabase(t, baseURL)

	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatalf("generate the application key: %v", err)
	}
	appKey := "base64:" + base64.StdEncoding.EncodeToString(key)

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_KEY":              appKey,
		"DATABASE_URL":         dsn,
		"APP_ENV":              "testing",
		"APP_DEBUG":            "true",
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
	ctx := client.Context()

	n01InsertFixture(ctx, t)

	return ctx
}

func n01CreateDatabase(t *testing.T, baseURL string) string {
	t.Helper()

	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_n01")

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
	tables := []string{
		"users", "teams", "team_user", "notification_throttles",
		"email_notification_settings", "discord_notification_settings",
		"slack_notification_settings", "telegram_notification_settings",
		"pushover_notification_settings", "webhook_notification_settings",
	}
	for _, table := range tables {
		if _, err := db.Exec(ctx, "drop table if exists "+table+" cascade"); err != nil {
			t.Fatalf("drop %s: %v", table, err)
		}
		ddl, err := n01CreateTableSQL(string(dump), table)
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

	if _, err := db.Exec(ctx, "alter table notification_throttles alter column id add generated by default as identity"); err != nil {
		t.Fatalf("make the throttle id generated: %v", err)
	}
	if _, err := db.Exec(ctx, "alter table notification_throttles add constraint notification_throttles_unique unique (notifiable_type, notifiable_id, notification)"); err != nil {
		t.Fatalf("add the throttle unique key: %v", err)
	}

	return targetURL.String()
}

func n01InsertFixture(ctx context.Context, t *testing.T) {
	t.Helper()

	if err := db.Table("teams").Insert(ctx, db.Values{"id": 1, "name": "Acme"}); err != nil {
		t.Fatalf("insert the team: %v", err)
	}

	users := []db.Values{
		{"id": 1, "name": "Alice", "email": "alice@example.com"},
		{"id": 2, "name": "Broken", "email": "bob-at-example.com"},
		{"id": 3, "name": "Carol", "email": "carol@example.com"},
		{"id": 4, "name": "Zed", "email": "Zed <zed@example.com>"},
	}
	for _, user := range users {
		if err := db.Table("users").Insert(ctx, user); err != nil {
			t.Fatalf("insert user %v: %v", user["email"], err)
		}
	}
	for i, userID := range []int64{1, 2, 3, 4} {
		if err := db.Table("team_user").Insert(ctx, db.Values{"id": i + 1, "team_id": 1, "user_id": userID, "role": "member"}); err != nil {
			t.Fatalf("add member %d: %v", userID, err)
		}
	}

	discordURL := n01Encrypt(ctx, t, "https://discord.example.com/api/webhooks/1/token")
	telegramToken := n01Encrypt(ctx, t, "123456:telegram-secret")
	telegramChat := n01Encrypt(ctx, t, "-1001234567890")
	pushoverToken := n01Encrypt(ctx, t, "pushover-api-token")
	pushoverUser := n01Encrypt(ctx, t, "pushover-user-key")

	settings := []struct {
		table  string
		values db.Values
	}{
		{"email_notification_settings", db.Values{"id": 1, "team_id": 1, "use_instance_email_settings": false}},
		{"discord_notification_settings", db.Values{
			"id": 1, "team_id": 1, "discord_enabled": true, "discord_webhook_url": discordURL,
			"status_change_discord_notifications": true, "deployment_success_discord_notifications": true,
			"deployment_failure_discord_notifications": false,
		}},
		{"slack_notification_settings", db.Values{"id": 1, "team_id": 1, "slack_enabled": true}},
		{"telegram_notification_settings", db.Values{
			"id": 1, "team_id": 1, "telegram_token": telegramToken, "telegram_chat_id": telegramChat,
		}},
		{"pushover_notification_settings", db.Values{
			"id": 1, "team_id": 1, "pushover_enabled": true,
			"pushover_api_token": pushoverToken, "pushover_user_key": pushoverUser,
		}},
		{"webhook_notification_settings", db.Values{"id": 1, "team_id": 1, "webhook_enabled": false}},
	}
	for _, row := range settings {
		if err := db.Table(row.table).Insert(ctx, row.values); err != nil {
			t.Fatalf("insert %s: %v", row.table, err)
		}
	}
}

func n01Encrypt(ctx context.Context, t *testing.T, value string) string {
	t.Helper()

	ciphertext, err := crypt.EncryptString(ctx, value)
	if err != nil {
		t.Fatalf("encrypt %q: %v", value, err)
	}

	return ciphertext
}

func n01CreateTableSQL(dump, table string) (string, error) {
	marker := "CREATE TABLE public." + table + " ("
	start := strings.Index(dump, marker)
	if start < 0 {
		return "", fmt.Errorf("the PHP schema has no CREATE TABLE for %s", table)
	}

	rest := dump[start:]
	end := strings.Index(rest, "\n);")
	if end < 0 {
		return "", fmt.Errorf("the CREATE TABLE for %s has no end", table)
	}

	return rest[:end+len("\n);")], nil
}
