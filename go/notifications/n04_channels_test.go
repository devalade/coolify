package notifications_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"testing"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/httpclienttest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/notification"

	"app/bootstrap"
	"app/models"
	"app/notifications"
	"app/tests/dbname"
)

// n04Fixture is the PHP output that the Go port is compared with: the HTTP
// requests each channel makes, the answer each one throws on, and which
// settings make a channel dispatch at all.
type n04Fixture struct {
	Telegram struct {
		Payloads struct {
			Buttons   []n04Request `json:"buttons"`
			Thread    []n04Request `json:"thread"`
			NoButtons []n04Request `json:"no_buttons"`
			Untrimmed []n04Request `json:"untrimmed"`
		} `json:"payloads"`
		Fallback []n04Request      `json:"fallback"`
		Outcomes map[string]string `json:"outcomes"`
	} `json:"telegram"`
	Pushover struct {
		Payloads struct {
			Buttons []n04Request `json:"buttons"`
		} `json:"payloads"`
		Outcomes map[string]string `json:"outcomes"`
	} `json:"pushover"`
	Webhook struct {
		Payloads struct {
			StatusChanged []n04Request `json:"status_changed"`
		} `json:"payloads"`
		Outcomes        map[string]string `json:"outcomes"`
		BlockedRequests map[string]int    `json:"blocked_requests"`
	} `json:"webhook"`
	Gating map[string]map[string]int `json:"gating"`
}

// n04Request is one HTTP request the PHP channel made.
type n04Request struct {
	URL  string          `json:"url"`
	Body json.RawMessage `json:"body"`
}

// TestNotificationChannelsMatchPHP is the N-04 gate. It builds every Telegram,
// Pushover, and Webhook request with the real PHP code once, then checks that
// the Go port sends the same request, retries and records the same answers, and
// skips the same settings.
func TestNotificationChannelsMatchPHP(t *testing.T) {
	fixture := n04LoadFixture(t)

	t.Run("telegram payloads", func(t *testing.T) {
		client, fake := n04App(t)
		ctx := client.Context()

		cases := []struct {
			name    string
			fixture []n04Request
			message notifications.TelegramMessage
			token   string
			chatID  string
		}{
			{
				name:    "buttons",
				fixture: fixture.Telegram.Payloads.Buttons,
				message: notifications.TelegramMessage{
					Text: "Coolify: acme has stopped.",
					Buttons: []notifications.TelegramButton{
						{Text: "Open application", URL: "http://localhost:8000/project/1"},
						{Text: "Dashboard", URL: "https://coolify.example.com"},
					},
				},
				token:  "123456:telegram-secret",
				chatID: "-1001234567890",
			},
			{
				name:    "thread",
				fixture: fixture.Telegram.Payloads.Thread,
				message: notifications.TelegramMessage{Text: "Coolify: deployment succeeded.", ThreadID: "42"},
				token:   "123456:telegram-secret",
				chatID:  "-1001234567890",
			},
			{
				name:    "no buttons",
				fixture: fixture.Telegram.Payloads.NoButtons,
				message: notifications.TelegramMessage{Text: "Coolify: backup succeeded."},
				token:   "123456:telegram-secret",
				chatID:  "-1001234567890",
			},
			{
				name:    "untrimmed token and chat",
				fixture: fixture.Telegram.Payloads.Untrimmed,
				message: notifications.TelegramMessage{Text: "Coolify: test"},
				token:   " 123456:telegram-secret ",
				chatID:  " -1001234567890 ",
			},
		}

		fake.Respond("api.telegram.org/*", httpclienttest.Status(200))
		for _, test := range cases {
			recipient := n04TelegramRecipient(0, test.token, test.chatID)
			if err := notification.Send(ctx, n04TelegramNotification{message: test.message}, recipient); err != nil {
				t.Fatalf("%s: send: %v", test.name, err)
			}
		}

		sent := fake.Sent()
		want := 0
		for _, test := range cases {
			want += len(test.fixture)
		}
		if len(sent) != want {
			t.Fatalf("sent %d requests, PHP sent %d", len(sent), want)
		}

		at := 0
		for _, test := range cases {
			for _, request := range test.fixture {
				if sent[at].URL != request.URL {
					t.Fatalf("%s: URL = %q, want %q", test.name, sent[at].URL, request.URL)
				}
				n01AssertJSON(t, test.name+" body", request.Body, json.RawMessage(sent[at].Body))
				at++
			}
		}
	})

	t.Run("telegram sends the links inline when it refuses a button", func(t *testing.T) {
		client, fake := n04App(t)
		ctx := client.Context()

		fake.Respond("api.telegram.org/*", httpclienttest.NewSequence(
			httpclienttest.JSON(map[string]any{"ok": false, "description": "Bad Request: BUTTON_URL_INVALID"}).WithStatus(400),
			httpclienttest.JSON(map[string]any{"ok": true}),
		))

		message := notifications.TelegramMessage{
			Text: "Coolify: acme has stopped.",
			Buttons: []notifications.TelegramButton{
				{Text: "Open application", URL: "http://localhost:8000/project/1"},
				{Text: "Dashboard", URL: "https://coolify.example.com"},
			},
			ThreadID: "42",
		}

		recipient := n04TelegramRecipient(0, "123456:telegram-secret", "-1001234567890")
		if err := notification.Send(ctx, n04TelegramNotification{message: message}, recipient); err != nil {
			t.Fatalf("send: %v", err)
		}

		sent := fake.Sent()
		if len(sent) != len(fixture.Telegram.Fallback) {
			t.Fatalf("sent %d requests, PHP sent %d", len(sent), len(fixture.Telegram.Fallback))
		}
		for i, request := range fixture.Telegram.Fallback {
			n01AssertJSON(t, "fallback body", request.Body, json.RawMessage(sent[i].Body))
		}
	})

	t.Run("telegram answers", func(t *testing.T) {
		for name, want := range fixture.Telegram.Outcomes {
			client, fake := n04App(t)
			ctx := client.Context()

			fake.Respond("api.telegram.org/*", n04TelegramAnswer(name))

			recipient := n04TelegramRecipient(0, "123456:telegram-secret", "-1001234567890")
			err := notification.Send(ctx, n04TelegramNotification{message: notifications.TelegramMessage{Text: "Coolify: test"}}, recipient)
			n04AssertOutcome(t, "telegram "+name, want, err)
		}
	})

	t.Run("pushover payload and answers", func(t *testing.T) {
		message := notifications.NewPushoverMessage("Deployment succeeded", "The deployment of acme succeeded.")
		message.Level = "success"
		message.Buttons = []notifications.PushoverButton{
			{Text: "Open application", URL: "http://localhost:8000/project/1"},
		}

		client, fake := n04App(t)
		ctx := client.Context()

		fake.Respond("api.pushover.net/*", httpclienttest.JSON(map[string]any{"status": 1}))
		recipient := n04PushoverRecipient(0, "pushover-api-token", "pushover-user-key")
		if err := notification.Send(ctx, n04PushoverNotification{message: message}, recipient); err != nil {
			t.Fatalf("send: %v", err)
		}

		sent := fake.Sent()
		if len(sent) != len(fixture.Pushover.Payloads.Buttons) {
			t.Fatalf("sent %d requests, PHP sent %d", len(sent), len(fixture.Pushover.Payloads.Buttons))
		}
		if sent[0].URL != fixture.Pushover.Payloads.Buttons[0].URL {
			t.Fatalf("URL = %q, want %q", sent[0].URL, fixture.Pushover.Payloads.Buttons[0].URL)
		}
		n01AssertJSON(t, "pushover body", fixture.Pushover.Payloads.Buttons[0].Body, json.RawMessage(sent[0].Body))

		for name, want := range fixture.Pushover.Outcomes {
			client, fake := n04App(t)
			ctx := client.Context()

			fake.Respond("api.pushover.net/*", n04PushoverAnswer(name))

			recipient := n04PushoverRecipient(0, "pushover-api-token", "pushover-user-key")
			err := notification.Send(ctx, n04PushoverNotification{message: message}, recipient)
			n04AssertOutcome(t, "pushover "+name, want, err)
		}
	})

	t.Run("webhook payload and answers", func(t *testing.T) {
		payload := notifications.WebhookPayload{
			"success":       false,
			"message":       "Resource stopped",
			"event":         "status_changed",
			"status":        "exited",
			"resource_name": "acme",
		}

		client, fake := n04App(t)
		ctx := client.Context()

		fake.Respond("coolify.example.com/*", httpclienttest.JSON(map[string]any{"ok": true}))
		recipient := n04WebhookRecipient(0, "https://coolify.example.com/hook")
		if err := notification.Send(ctx, n04WebhookNotification{payload: payload}, recipient); err != nil {
			t.Fatalf("send: %v", err)
		}

		sent := fake.Sent()
		if len(sent) != 1 {
			t.Fatalf("sent %d requests, want 1", len(sent))
		}
		if sent[0].URL != "https://coolify.example.com/hook" {
			t.Fatalf("URL = %q", sent[0].URL)
		}
		n01AssertJSON(t, "webhook body", fixture.Webhook.Payloads.StatusChanged[0].Body, json.RawMessage(sent[0].Body))

		target := fixture.Webhook.Payloads.StatusChanged[0].URL
		for name, want := range fixture.Webhook.Outcomes {
			client, fake := n04App(t)
			ctx := client.Context()

			fake.Respond("93.184.216.34/*", n04WebhookAnswer(name))

			recipient := n04WebhookRecipient(0, target)
			err := notification.Send(ctx, n04WebhookNotification{payload: payload}, recipient)
			n04AssertOutcome(t, "webhook "+name, want, err)
		}
	})

	t.Run("webhook refuses a target inside the network", func(t *testing.T) {
		client, fake := n04App(t)
		ctx := client.Context()

		fake.Respond("*", httpclienttest.JSON(map[string]any{"ok": true}))

		payload := notifications.WebhookPayload{"message": "Resource stopped"}
		for target, want := range fixture.Webhook.BlockedRequests {
			before := len(fake.Sent())

			recipient := n04WebhookRecipient(0, target)
			if err := notification.Send(ctx, n04WebhookNotification{payload: payload}, recipient); err != nil {
				t.Fatalf("%s: send: %v", target, err)
			}

			if got := len(fake.Sent()) - before; got != want {
				t.Fatalf("%s: sent %d requests, PHP sent %d", target, got, want)
			}
		}
	})

	t.Run("telegram threads follow the notification class", func(t *testing.T) {
		// Transcribed from the match on get_class() in TelegramChannel, which
		// cannot run here without a fully built notification instance.
		classes := map[string]notifications.TelegramThread{
			"App\\Notifications\\Application\\DeploymentSuccess":       notifications.TelegramThreadDeploymentSuccess,
			"App\\Notifications\\Application\\DeploymentFailed":        notifications.TelegramThreadDeploymentFailure,
			"App\\Notifications\\Application\\StatusChanged":           notifications.TelegramThreadStatusChange,
			"App\\Notifications\\Container\\ContainerRestarted":        notifications.TelegramThreadStatusChange,
			"App\\Notifications\\Application\\RestartLimitReached":     notifications.TelegramThreadRestartLimitReached,
			"App\\Notifications\\Database\\BackupSuccess":              notifications.TelegramThreadBackupSuccess,
			"App\\Notifications\\VolumeBackup\\BackupSuccess":          notifications.TelegramThreadBackupSuccess,
			"App\\Notifications\\Database\\BackupFailed":               notifications.TelegramThreadBackupFailure,
			"App\\Notifications\\Database\\BackupMissing":              notifications.TelegramThreadBackupFailure,
			"App\\Notifications\\Database\\BackupSuccessWithS3Warning": notifications.TelegramThreadBackupFailure,
			"App\\Notifications\\VolumeBackup\\BackupFailed":           notifications.TelegramThreadBackupFailure,
			"App\\Notifications\\VolumeBackup\\BackupMissing":          notifications.TelegramThreadBackupFailure,
			"App\\Notifications\\VolumeBackup\\RecoveryFailed":         notifications.TelegramThreadBackupFailure,
			"App\\Notifications\\ScheduledTask\\TaskSuccess":           notifications.TelegramThreadScheduledTaskSuccess,
			"App\\Notifications\\ScheduledTask\\TaskFailed":            notifications.TelegramThreadScheduledTaskFailure,
			"App\\Notifications\\Server\\DockerCleanupSuccess":         notifications.TelegramThreadDockerCleanupSuccess,
			"App\\Notifications\\Server\\DockerCleanupFailed":          notifications.TelegramThreadDockerCleanupFailure,
			"App\\Notifications\\Server\\HighDiskUsage":                notifications.TelegramThreadServerDiskUsage,
			"App\\Notifications\\Server\\Unreachable":                  notifications.TelegramThreadServerUnreachable,
			"App\\Notifications\\Server\\Reachable":                    notifications.TelegramThreadServerReachable,
			"App\\Notifications\\Server\\ServerPatchCheck":             notifications.TelegramThreadServerPatch,
			"App\\Notifications\\Server\\TraefikVersionOutdated":       notifications.TelegramThreadTraefikOutdated,
			"App\\Notifications\\ImageScan\\VulnerabilityDigest":       notifications.TelegramThreadImageVulnerabilities,
			"App\\Notifications\\ImageScan\\ExploitedProblemFound":     notifications.TelegramThreadImageVulnerabilities,
			"App\\Notifications\\Internal\\GeneralNotification":        notifications.TelegramThreadNone,
		}

		// Every column holds its own name, so a read of the wrong column shows.
		thread := func(value string) *crypt.Encrypted[string] {
			return &crypt.Encrypted[string]{Value: value}
		}
		settings := &models.TelegramNotificationSettings{
			TelegramNotificationsDeploymentSuccessThreadID:    thread("deployment_success"),
			TelegramNotificationsDeploymentFailureThreadID:    thread("deployment_failure"),
			TelegramNotificationsStatusChangeThreadID:         thread("status_change"),
			TelegramNotificationsRestartLimitReachedThreadID:  thread("restart_limit_reached"),
			TelegramNotificationsBackupSuccessThreadID:        thread("backup_success"),
			TelegramNotificationsBackupFailureThreadID:        thread("backup_failure"),
			TelegramNotificationsScheduledTaskSuccessThreadID: thread("scheduled_task_success"),
			TelegramNotificationsScheduledTaskFailureThreadID: thread("scheduled_task_failure"),
			TelegramNotificationsDockerCleanupSuccessThreadID: thread("docker_cleanup_success"),
			TelegramNotificationsDockerCleanupFailureThreadID: thread("docker_cleanup_failure"),
			TelegramNotificationsServerDiskUsageThreadID:      thread("server_disk_usage"),
			TelegramNotificationsServerReachableThreadID:      thread("server_reachable"),
			TelegramNotificationsServerUnreachableThreadID:    thread("server_unreachable"),
			TelegramNotificationsServerPatchThreadID:          thread("server_patch"),
			TelegramNotificationsTraefikOutdatedThreadID:      thread("traefik_outdated"),
			TelegramNotificationsImageVulnerabilitiesThreadID: thread("image_vulnerabilities"),
		}
		recipient := &notifications.Recipient{Settings: models.TeamNotificationSettings{Telegram: settings}}

		for class, column := range classes {
			if got := recipient.TelegramThread(notifications.TelegramThreadColumn(class, false)); got != string(column) {
				t.Fatalf("%s: thread = %q, want %q", class, got, column)
			}
		}

		if got := notifications.TelegramThreadColumn("App\\Notifications\\VolumeBackup\\BackupSuccess", true); got != notifications.TelegramThreadBackupFailure {
			t.Fatalf("a volume backup success with a warning goes to %q, want the failure thread", got)
		}
	})

	t.Run("channel gating", func(t *testing.T) {
		for name, want := range fixture.Gating["telegram"] {
			recipient := &notifications.Recipient{Settings: models.TeamNotificationSettings{Telegram: n04TelegramSettingsFor(name)}}
			if got := recipient.TelegramDelivery() != (notifications.TelegramDelivery{}); got != (want == 1) {
				t.Fatalf("telegram %s: dispatched = %v, PHP dispatched %v", name, got, want == 1)
			}
		}

		client, fake := n04App(t)
		ctx := client.Context()
		fake.Respond("api.telegram.org/*", httpclienttest.Status(200))

		for name, want := range fixture.Gating["telegram_message"] {
			before := len(fake.Sent())

			text := ""
			if name == "sent" {
				text = "hi"
			}

			recipient := n04TelegramRecipient(0, "token", "chat")
			err := notification.Send(ctx, n04TelegramNotification{message: notifications.TelegramMessage{Text: text}}, recipient)
			if err != nil {
				t.Fatalf("telegram message %s: send: %v", name, err)
			}
			if got := len(fake.Sent()) - before; got != want {
				t.Fatalf("telegram message %s: sent %d messages, PHP sent %d", name, got, want)
			}
		}

		for name, want := range fixture.Gating["pushover"] {
			recipient := &notifications.Recipient{Settings: models.TeamNotificationSettings{Pushover: n04PushoverSettingsFor(name)}}
			if got := recipient.PushoverDelivery() != (notifications.PushoverDelivery{}); got != (want == 1) {
				t.Fatalf("pushover %s: dispatched = %v, PHP dispatched %v", name, got, want == 1)
			}
		}

		for name, want := range fixture.Gating["webhook"] {
			recipient := &notifications.Recipient{Settings: models.TeamNotificationSettings{Webhook: n04WebhookSettingsFor(name)}}
			if got := recipient.WebhookDelivery() != (notifications.WebhookDelivery{}); got != (want == 1) {
				t.Fatalf("webhook %s: dispatched = %v, PHP dispatched %v", name, got, want == 1)
			}
		}
	})
}

// TestNotificationChannelRecordsDeliveryFailures checks that a configuration
// error counts on the settings row and a payload error does not, so three bad
// tokens turn the channel off but a rejected message never does.
func TestNotificationChannelRecordsDeliveryFailures(t *testing.T) {
	ctx, fake := n04PrepareDatabase(t)

	settings, err := models.LoadTeamNotificationSettings(ctx, 1)
	if err != nil {
		t.Fatalf("load the team settings: %v", err)
	}

	recipient := &notifications.Recipient{Team: &models.Team{ID: 1}, Settings: settings}
	message := notifications.TelegramMessage{Text: "Coolify: test"}

	fake.Respond("api.telegram.org/*", httpclienttest.NewSequence(
		httpclienttest.JSON(map[string]any{"ok": false}).WithStatus(401),
		httpclienttest.JSON(map[string]any{"ok": false, "description": "Bad Request: message text is empty"}).WithStatus(400),
	))

	if err := notification.Send(ctx, n04TelegramNotification{message: message}, recipient); err != nil {
		t.Fatalf("send: %v", err)
	}

	if got := n04FailureCount(ctx, t); got != 1 {
		t.Fatalf("an invalid bot token left failure_count = %d, want 1", got)
	}

	if err := notification.Send(ctx, n04TelegramNotification{message: message}, recipient); err != nil {
		t.Fatalf("send: %v", err)
	}

	if got := n04FailureCount(ctx, t); got != 1 {
		t.Fatalf("a rejected payload changed failure_count to %d, want 1", got)
	}
}

func n04LoadFixture(t *testing.T) n04Fixture {
	t.Helper()

	if _, err := exec.LookPath("php"); err != nil {
		t.Skip("php is not on PATH")
	}
	autoload := os.Getenv("COOLIFY_PHP_AUTOLOAD")
	if autoload == "" {
		t.Skip("set COOLIFY_PHP_AUTOLOAD to the PHP app's vendor/autoload.php")
	}

	output, err := exec.Command("php", "testdata/n04/payloads.php", autoload).Output()
	if err != nil {
		t.Fatalf("generate the PHP payloads: %v", err)
	}

	var fixture n04Fixture
	decoder := json.NewDecoder(bytes.NewReader(output))
	decoder.UseNumber()
	if err := decoder.Decode(&fixture); err != nil {
		t.Fatalf("decode the PHP payloads: %v", err)
	}

	return fixture
}

// n04App boots the test application with every channel registered, and a
// webhook resolver that never sends DNS queries in place of the real one.
func n04App(t *testing.T, with ...laraveltest.Option) (*laraveltest.Client, *httpclienttest.Fake) {
	t.Helper()

	options := bootstrap.Options()
	options.NotificationChannels = append(notifications.DiscordSlackChannels(),
		notifications.EmailChannel,
		notifications.TelegramChannel(),
		notifications.PushoverChannel(),
		notifications.WebhookChannelWithResolver(func(context.Context, string) ([]string, error) {
			return []string{"93.184.216.34"}, nil
		}),
	)

	key := make([]byte, 32)
	env := laraveltest.Env(map[string]string{
		"APP_KEY":              "base64:" + base64.StdEncoding.EncodeToString(key),
		"APP_URL":              "https://coolify.example.com",
		"APP_ENV":              "testing",
		"BROADCAST_CONNECTION": "discard",
		"CACHE_STORE":          "memory",
		"FEATURE_STORE":        "memory",
		"MAIL_MAILER":          "log",
		"OTEL_SDK_DISABLED":    "true",
		"QUEUE_CONNECTION":     "sync",
	})

	client := laraveltest.New(t, options, append([]laraveltest.Option{env}, with...)...)

	return client, httpclienttest.New(client)
}

// n04PrepareDatabase builds this task's own database with the PHP schema and
// the team fixture, and returns the test context with its HTTP fake.
func n04PrepareDatabase(t *testing.T) (context.Context, *httpclienttest.Fake) {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the delivery failure test")
	}

	dsn := n04CreateDatabase(t, baseURL)

	client, fake := n04App(t, laraveltest.Env(map[string]string{"DATABASE_URL": dsn}))
	ctx := client.Context()

	n01InsertFixture(ctx, t)

	return ctx, fake
}

// n04CreateDatabase builds a database of this task's own with the tables the
// delivery counters write, so a parallel N-01 run never touches it.
func n04CreateDatabase(t *testing.T, baseURL string) string {
	t.Helper()

	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_n04")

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

// n04FailureCount reads the Telegram settings row's failure count.
func n04FailureCount(ctx context.Context, t *testing.T) int {
	t.Helper()

	counts, err := db.Select[int](ctx, "select failure_count from telegram_notification_settings where id = 1")
	if err != nil {
		t.Fatalf("read the failure count: %v", err)
	}
	if len(counts) != 1 {
		t.Fatalf("read %d failure counts, want 1", len(counts))
	}

	return counts[0]
}

// n04TelegramAnswer is the fake answer that the PHP telegram case recorded.
func n04TelegramAnswer(name string) httpclienttest.Answer {
	switch name {
	case "invalid_token":
		return httpclienttest.JSON(map[string]any{"ok": false, "description": "Unauthorized"}).WithStatus(401)
	case "blocked":
		return httpclienttest.JSON(map[string]any{"ok": false, "description": "Forbidden: bot was blocked by the user"}).WithStatus(403)
	case "malformed_token":
		return httpclienttest.JSON(map[string]any{"ok": false, "description": "Not Found"}).WithStatus(404)
	case "chat_not_found":
		return httpclienttest.JSON(map[string]any{"ok": false, "description": "Bad Request: chat not found"}).WithStatus(400)
	case "bad_payload":
		return httpclienttest.JSON(map[string]any{"ok": false, "description": "Bad Request: message text is empty"}).WithStatus(400)
	case "rate_limited":
		return httpclienttest.JSON(map[string]any{"ok": false, "description": "Too Many Requests"}).WithStatus(429)
	case "server_error":
		return httpclienttest.JSON(map[string]any{"ok": false}).WithStatus(500)
	}

	return httpclienttest.JSON(map[string]any{"ok": true})
}

// n04PushoverAnswer is the fake answer that the PHP pushover case recorded.
func n04PushoverAnswer(name string) httpclienttest.Answer {
	switch name {
	case "invalid_token":
		return httpclienttest.JSON(map[string]any{"token": "invalid"}).WithStatus(400)
	case "invalid_user":
		return httpclienttest.JSON(map[string]any{"user": "invalid"}).WithStatus(400)
	case "bad_payload":
		return httpclienttest.JSON(map[string]any{"message": "cannot be blank"}).WithStatus(400)
	case "rate_limited":
		return httpclienttest.JSON(map[string]any{"status": 0}).WithStatus(429)
	case "server_error":
		return httpclienttest.JSON(map[string]any{"status": 0}).WithStatus(500)
	}

	return httpclienttest.JSON(map[string]any{"status": 1})
}

// n04WebhookAnswer is the fake answer that the PHP webhook case recorded.
func n04WebhookAnswer(name string) httpclienttest.Answer {
	switch name {
	case "rejected":
		return httpclienttest.JSON(map[string]any{"ok": false}).WithStatus(401)
	case "forbidden":
		return httpclienttest.JSON(map[string]any{"ok": false}).WithStatus(403)
	case "missing":
		return httpclienttest.JSON(map[string]any{"ok": false}).WithStatus(404)
	case "gone":
		return httpclienttest.JSON(map[string]any{"ok": false}).WithStatus(410)
	case "bad_payload":
		return httpclienttest.JSON(map[string]any{"ok": false}).WithStatus(400)
	case "rate_limited":
		return httpclienttest.JSON(map[string]any{"ok": false}).WithStatus(429)
	case "server_error":
		return httpclienttest.JSON(map[string]any{"ok": false}).WithStatus(500)
	}

	return httpclienttest.JSON(map[string]any{"ok": true})
}

// n04AssertOutcome compares a Go send with the PHP outcome: "ok" returned,
// anything else threw, which makes the queue retry.
func n04AssertOutcome(t *testing.T, name, want string, err error) {
	t.Helper()

	if strings.HasPrefix(want, "threw") && err == nil {
		t.Fatalf("%s: PHP threw, Go returned no error", name)
	}
	if !strings.HasPrefix(want, "threw") && err != nil {
		t.Fatalf("%s: PHP returned ok, Go failed: %v", name, err)
	}
}

func n04TelegramRecipient(settingsID int64, token, chatID string) *notifications.Recipient {
	return &notifications.Recipient{Settings: models.TeamNotificationSettings{Telegram: &models.TelegramNotificationSettings{
		ID:              settingsID,
		TelegramEnabled: true,
		TelegramToken:   &crypt.Encrypted[string]{Value: token},
		TelegramChatID:  &crypt.Encrypted[string]{Value: chatID},
	}}}
}

func n04PushoverRecipient(settingsID int64, token, user string) *notifications.Recipient {
	return &notifications.Recipient{Settings: models.TeamNotificationSettings{Pushover: &models.PushoverNotificationSettings{
		ID:               settingsID,
		PushoverEnabled:  true,
		PushoverAPIToken: &crypt.Encrypted[string]{Value: token},
		PushoverUserKey:  &crypt.Encrypted[string]{Value: user},
	}}}
}

func n04WebhookRecipient(settingsID int64, target string) *notifications.Recipient {
	return &notifications.Recipient{Settings: models.TeamNotificationSettings{Webhook: &models.WebhookNotificationSettings{
		ID:             settingsID,
		WebhookEnabled: true,
		WebhookURL:     &crypt.Encrypted[string]{Value: target},
	}}}
}

func n04TelegramSettingsFor(name string) *models.TelegramNotificationSettings {
	settings := &models.TelegramNotificationSettings{TelegramEnabled: true}
	switch name {
	case "missing_token":
		settings.TelegramChatID = &crypt.Encrypted[string]{Value: "chat"}
	case "missing_chat":
		settings.TelegramToken = &crypt.Encrypted[string]{Value: "token"}
	default:
		settings.TelegramToken = &crypt.Encrypted[string]{Value: "token"}
		settings.TelegramChatID = &crypt.Encrypted[string]{Value: "chat"}
	}

	return settings
}

func n04PushoverSettingsFor(name string) *models.PushoverNotificationSettings {
	settings := &models.PushoverNotificationSettings{PushoverEnabled: name != "disabled"}
	switch name {
	case "missing_token":
		settings.PushoverUserKey = &crypt.Encrypted[string]{Value: "user"}
	case "missing_user":
		settings.PushoverAPIToken = &crypt.Encrypted[string]{Value: "token"}
	default:
		settings.PushoverAPIToken = &crypt.Encrypted[string]{Value: "token"}
		settings.PushoverUserKey = &crypt.Encrypted[string]{Value: "user"}
	}

	return settings
}

func n04WebhookSettingsFor(name string) *models.WebhookNotificationSettings {
	settings := &models.WebhookNotificationSettings{WebhookEnabled: name != "disabled"}
	if name != "missing_url" {
		settings.WebhookURL = &crypt.Encrypted[string]{Value: "https://coolify.example.com/hook"}
	}

	return settings
}

// The test notifications below build one channel message, as a notification
// class does.

type n04TelegramNotification struct {
	message notifications.TelegramMessage
}

func (n n04TelegramNotification) Messages(*notifications.Recipient) (notification.Messages, error) {
	return notification.Messages{Channels: []any{n.message}}, nil
}

type n04PushoverNotification struct {
	message notifications.PushoverMessage
}

func (n n04PushoverNotification) Messages(*notifications.Recipient) (notification.Messages, error) {
	return notification.Messages{Channels: []any{n.message}}, nil
}

type n04WebhookNotification struct {
	payload notifications.WebhookPayload
}

func (n n04WebhookNotification) Messages(*notifications.Recipient) (notification.Messages, error) {
	return notification.Messages{Channels: []any{n.payload}}, nil
}
