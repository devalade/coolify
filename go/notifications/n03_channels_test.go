package notifications_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"time"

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

// n03Fixture is the PHP output the port is compared with: the exact request
// each channel posts for a message.
type n03Fixture struct {
	Timestamp int64                  `json:"timestamp"`
	Discord   map[string]*n03Request `json:"discord"`
	Slack     map[string]*n03Request `json:"slack"`
}

type n03Request struct {
	Method  string `json:"method"`
	URL     string `json:"url"`
	Headers struct {
		ContentType string `json:"content_type"`
	} `json:"headers"`
	Body json.RawMessage `json:"body"`
}

// TestDiscordAndSlackChannelsMatchPHP is the gate for N-03. It dispatches the
// same messages through the real PHP channel and job classes, then through the
// Go channels, and checks that the body, method, and content type are the same.
func TestDiscordAndSlackChannelsMatchPHP(t *testing.T) {
	fixture := n03LoadFixture(t)
	app := n03NewApp(t)
	app.client.TravelTo(time.Unix(fixture.Timestamp, 0).UTC())
	fake := httpclienttest.New(app.client)

	t.Setenv("COOLIFY_VERSION", "4.0.0")
	t.Setenv("SELF_HOSTED", "true")

	const discordWebhook = "https://discord.example.com/api/webhooks/1/token"

	discordCases := []struct {
		name       string
		webhook    string
		ping       bool
		selfHosted bool
		message    notifications.DiscordMessage
	}{
		{
			name: "basic", webhook: discordWebhook, ping: true, selfHosted: true,
			message: notifications.NewDiscordMessage("Deployment failed", "The deployment of acme failed.", notifications.DiscordErrorColor()).
				AddField("Application", "acme", true),
		},
		{
			name: "critical", webhook: discordWebhook, ping: true, selfHosted: true,
			message: notifications.DiscordMessage{
				Title:       ":cross_mark: Server unreachable",
				Description: "Your server 'production' is unreachable.",
				Color:       notifications.DiscordErrorColor(),
				Critical:    true,
			},
		},
		{
			name: "ping_disabled", webhook: discordWebhook, ping: false, selfHosted: true,
			message: notifications.DiscordMessage{
				Title:       ":cross_mark: Server unreachable",
				Description: "Your server 'production' is unreachable.",
				Color:       notifications.DiscordErrorColor(),
				Critical:    true,
			},
		},
		{
			name: "cloud", webhook: discordWebhook, ping: true, selfHosted: false,
			message: notifications.NewDiscordMessage("Backup succeeded", "The database backup succeeded.", notifications.DiscordSuccessColor()),
		},
		{
			name: "no_webhook", webhook: "", ping: true, selfHosted: true,
			message: notifications.NewDiscordMessage("a", "b", notifications.DiscordInfoColor()),
		},
		{
			name: "unsafe_url", webhook: "http://127.0.0.1/hook", ping: true, selfHosted: true,
			message: notifications.NewDiscordMessage("a", "b", notifications.DiscordInfoColor()),
		},
	}

	for i, test := range discordCases {
		t.Run("discord "+test.name, func(t *testing.T) {
			if test.selfHosted {
				t.Setenv("SELF_HOSTED", "true")
			} else {
				t.Setenv("SELF_HOSTED", "false")
			}

			teamID := int64(100 + i)
			n03InsertDiscordSettings(t, app.ctx, teamID, test.webhook, test.ping)

			before := len(fake.Sent())
			n03SendDiscord(t, app.ctx, teamID, test.message)
			n03AssertRequest(t, "discord "+test.name, fixture.Discord[test.name], fake.Sent()[before:])
		})
	}

	slackMessage := notifications.SlackMessage{
		Title:       "Deployment failed",
		Description: "The deployment of acme failed.",
		Color:       notifications.SlackErrorColor(),
	}
	slackCases := []struct {
		name    string
		webhook string
	}{
		{name: "slack_webhook", webhook: "https://hooks.slack.com/services/T000/B000/XXXX"},
		{name: "mattermost", webhook: "https://mattermost.example.com/hooks/abc"},
		{name: "no_webhook", webhook: ""},
	}

	for i, test := range slackCases {
		t.Run("slack "+test.name, func(t *testing.T) {
			teamID := int64(200 + i)
			n03InsertSlackSettings(t, app.ctx, teamID, test.webhook)

			before := len(fake.Sent())
			n03SendSlack(t, app.ctx, teamID, slackMessage)
			n03AssertRequest(t, "slack "+test.name, fixture.Slack[test.name], fake.Sent()[before:])
		})
	}
}

// TestDiscordAndSlackDeliveryTracking proves the response rules the PHP job
// applies: a success clears the failure streak, a rate limit or server error
// is retried, a configuration error counts and can disable the channel, and
// anything else is only logged.
func TestDiscordAndSlackDeliveryTracking(t *testing.T) {
	app := n03NewApp(t)

	discordStatus := 200
	slackStatus := 200
	fake := httpclienttest.New(app.client).
		Respond("discord.example.com/*", httpclienttest.AnswerFunc(func(*httpclienttest.Request) httpclienttest.Answer {
			return httpclienttest.Status(discordStatus)
		})).
		Respond("hooks.slack.com/*", httpclienttest.AnswerFunc(func(*httpclienttest.Request) httpclienttest.Answer {
			return httpclienttest.Status(slackStatus)
		}))

	message := notifications.NewDiscordMessage("Deployment failed", "The deployment of acme failed.", notifications.DiscordErrorColor())
	slackMessage := notifications.NewSlackMessage("Deployment failed", "The deployment of acme failed.")

	n03InsertDiscordSettings(t, app.ctx, 1, "https://discord.example.com/api/webhooks/1/token", true)
	n03InsertSlackSettings(t, app.ctx, 2, "https://hooks.slack.com/services/T000/B000/XXXX")

	t.Run("a successful delivery clears the failure streak", func(t *testing.T) {
		n03SeedFailureCount(t, app.ctx, "discord_notification_settings", 1, 2)

		if err := n03SendDiscordError(t, app.ctx, 1, message); err != nil {
			t.Fatalf("send: %v", err)
		}
		if got := n03FailureCount(t, app.ctx, "discord_notification_settings", 1); got != 0 {
			t.Fatalf("failure count = %d, want 0", got)
		}
	})

	t.Run("a rate limit keeps the delivery for a retry", func(t *testing.T) {
		discordStatus = 429
		defer func() { discordStatus = 200 }()

		if err := n03SendDiscordError(t, app.ctx, 1, message); err == nil {
			t.Fatal("a rate limited delivery returned no error")
		}
		if got := n03FailureCount(t, app.ctx, "discord_notification_settings", 1); got != 0 {
			t.Fatalf("failure count = %d after a retryable error, want 0", got)
		}
	})

	t.Run("a server error keeps the delivery for a retry", func(t *testing.T) {
		slackStatus = 503
		defer func() { slackStatus = 200 }()

		if err := n03SendSlackError(t, app.ctx, 2, slackMessage); err == nil {
			t.Fatal("a delivery answered 503 returned no error")
		}
	})

	t.Run("three configuration errors disable the channel", func(t *testing.T) {
		discordStatus = 404
		defer func() { discordStatus = 200 }()

		for i := 1; i <= models.DeliveryFailureThreshold; i++ {
			if err := n03SendDiscordError(t, app.ctx, 1, message); err != nil {
				t.Fatalf("send %d: %v", i, err)
			}
		}
		if got := n03FailureCount(t, app.ctx, "discord_notification_settings", 1); got != 0 {
			t.Fatalf("failure count = %d after the channel was disabled, want 0", got)
		}
		if n03Enabled(t, app.ctx, "discord_notification_settings", 1) {
			t.Fatal("discord is still enabled after three failed deliveries")
		}
		if got := len(fake.Sent()); got == 0 {
			t.Fatal("no delivery reached the provider")
		}

		n03InsertDiscordSettings(t, app.ctx, 1, "https://discord.example.com/api/webhooks/1/token", true)
	})

	t.Run("a Slack configuration error counts without disabling", func(t *testing.T) {
		slackStatus = 410
		defer func() { slackStatus = 200 }()

		if err := n03SendSlackError(t, app.ctx, 2, slackMessage); err != nil {
			t.Fatalf("send: %v", err)
		}
		if got := n03FailureCount(t, app.ctx, "slack_notification_settings", 2); got != 1 {
			t.Fatalf("failure count = %d, want 1", got)
		}
		if !n03Enabled(t, app.ctx, "slack_notification_settings", 2) {
			t.Fatal("slack is disabled after one failed delivery")
		}
	})

	t.Run("a payload error is logged and never counted", func(t *testing.T) {
		discordStatus = 400
		defer func() { discordStatus = 200 }()

		if err := n03SendDiscordError(t, app.ctx, 1, message); err != nil {
			t.Fatalf("send: %v", err)
		}
		if got := n03FailureCount(t, app.ctx, "discord_notification_settings", 1); got != 0 {
			t.Fatalf("failure count = %d after a 400, want 0", got)
		}
	})

	t.Run("a test notification never counts", func(t *testing.T) {
		discordStatus = 404
		defer func() { discordStatus = 200 }()

		team := &models.Team{ID: 1}
		n := n03DiscordNotification{message: message, test: true}
		if err := notifications.Send(app.ctx, team, n); err != nil {
			t.Fatalf("send: %v", err)
		}
		if got := n03FailureCount(t, app.ctx, "discord_notification_settings", 1); got != 0 {
			t.Fatalf("failure count = %d after a test notification, want 0", got)
		}
		if !n03Enabled(t, app.ctx, "discord_notification_settings", 1) {
			t.Fatal("a test notification disabled discord")
		}
	})
}

// n03DiscordNotification is a team notification that builds one Discord
// message, the way the application's own notifications do.
type n03DiscordNotification struct {
	message notifications.DiscordMessage
	test    bool
}

func (n03DiscordNotification) Event() string { return "status_change" }

func (n n03DiscordNotification) Messages(*notifications.Recipient) (notification.Messages, error) {
	return notification.Messages{Channels: []any{
		notifications.Discord{Message: n.message, Test: n.test},
	}}, nil
}

// n03SlackNotification is a team notification that builds one Slack message.
type n03SlackNotification struct {
	message notifications.SlackMessage
}

func (n03SlackNotification) Event() string { return "status_change" }

func (n n03SlackNotification) Messages(*notifications.Recipient) (notification.Messages, error) {
	return notification.Messages{Channels: []any{
		notifications.Slack{Message: n.message},
	}}, nil
}

func n03SendDiscord(t *testing.T, ctx context.Context, teamID int64, message notifications.DiscordMessage) {
	t.Helper()

	if err := n03SendDiscordError(t, ctx, teamID, message); err != nil {
		t.Fatalf("send the discord notification: %v", err)
	}
}

func n03SendDiscordError(t *testing.T, ctx context.Context, teamID int64, message notifications.DiscordMessage) error {
	t.Helper()

	return notifications.Send(ctx, &models.Team{ID: teamID}, n03DiscordNotification{message: message})
}

func n03SendSlack(t *testing.T, ctx context.Context, teamID int64, message notifications.SlackMessage) {
	t.Helper()

	if err := n03SendSlackError(t, ctx, teamID, message); err != nil {
		t.Fatalf("send the slack notification: %v", err)
	}
}

func n03SendSlackError(t *testing.T, ctx context.Context, teamID int64, message notifications.SlackMessage) error {
	t.Helper()

	return notifications.Send(ctx, &models.Team{ID: teamID}, n03SlackNotification{message: message})
}

// n03AssertRequest compares the requests Go posts with the one PHP posted.
func n03AssertRequest(t *testing.T, name string, want *n03Request, sent []*httpclienttest.Request) {
	t.Helper()

	if want == nil {
		if len(sent) != 0 {
			t.Fatalf("%s: posted %d requests, want none", name, len(sent))
		}

		return
	}

	if len(sent) != 1 {
		t.Fatalf("%s: posted %d requests, want 1", name, len(sent))
	}

	got := sent[0]
	if got.Method != want.Method {
		t.Fatalf("%s: method = %s, want %s", name, got.Method, want.Method)
	}
	if got.URL != want.URL {
		t.Fatalf("%s: url = %s, want %s", name, got.URL, want.URL)
	}
	if contentType := got.Header.Get("Content-Type"); contentType != want.Headers.ContentType {
		t.Fatalf("%s: content type = %q, want %q", name, contentType, want.Headers.ContentType)
	}

	var wantBody, gotBody any
	wantDecoder := json.NewDecoder(bytes.NewReader(want.Body))
	wantDecoder.UseNumber()
	if err := wantDecoder.Decode(&wantBody); err != nil {
		t.Fatalf("%s: decode the PHP body: %v", name, err)
	}
	decoder := json.NewDecoder(bytes.NewReader(got.Body))
	decoder.UseNumber()
	if err := decoder.Decode(&gotBody); err != nil {
		t.Fatalf("%s: decode the Go body: %v", name, err)
	}
	if !reflect.DeepEqual(gotBody, wantBody) {
		t.Fatalf("%s:\n Go:  %s\n PHP: %s", name, got.Body, want.Body)
	}
}

func n03LoadFixture(t *testing.T) n03Fixture {
	t.Helper()

	if _, err := exec.LookPath("php"); err != nil {
		t.Skip("php is not on PATH")
	}
	autoload := os.Getenv("COOLIFY_PHP_AUTOLOAD")
	if autoload == "" {
		t.Skip("set COOLIFY_PHP_AUTOLOAD to the PHP app's vendor/autoload.php")
	}

	output, err := exec.Command("php", "testdata/n03/payloads.php", autoload).Output()
	if err != nil {
		t.Fatalf("generate the PHP payloads: %v", err)
	}

	var fixture n03Fixture
	if err := json.Unmarshal(output, &fixture); err != nil {
		t.Fatalf("decode the PHP payloads: %v", err)
	}

	return fixture
}

// n03App is a test application with the tables this task reads.
type n03App struct {
	client *laraveltest.Client
	ctx    context.Context
}

func n03NewApp(t *testing.T) *n03App {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the notification channel tests")
	}

	dsn := n03CreateDatabase(t, baseURL)

	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatalf("generate the application key: %v", err)
	}

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_KEY":              "base64:" + base64.StdEncoding.EncodeToString(key),
		"APP_NAME":             "Coolify",
		"APP_URL":              "https://coolify.example.com",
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

	notifications.SetWebhookLookupForTest(func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
	})
	t.Cleanup(func() { notifications.SetWebhookLookupForTest(nil) })

	return &n03App{client: client, ctx: client.Context()}
}

func n03CreateDatabase(t *testing.T, baseURL string) string {
	t.Helper()

	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_n03")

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
		"email_notification_settings", "discord_notification_settings",
		"slack_notification_settings", "telegram_notification_settings",
		"pushover_notification_settings", "webhook_notification_settings",
	}
	for _, table := range tables {
		if _, err := db.Exec(ctx, "drop table if exists "+table+" cascade"); err != nil {
			t.Fatalf("drop %s: %v", table, err)
		}
		ddl, err := n03CreateTableSQL(string(dump), table)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, ddl); err != nil {
			t.Fatalf("create %s: %v", table, err)
		}
		if _, err := db.Exec(ctx, "alter table "+table+" add primary key (id)"); err != nil {
			t.Fatalf("add the primary key of %s: %v", table, err)
		}
		if _, err := db.Exec(ctx, "alter table "+table+" alter column id add generated by default as identity"); err != nil {
			t.Fatalf("make the %s id generated: %v", table, err)
		}
	}

	return targetURL.String()
}

func n03CreateTableSQL(dump, table string) (string, error) {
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

func n03InsertDiscordSettings(t *testing.T, ctx context.Context, teamID int64, webhook string, ping bool) {
	t.Helper()

	n03EnsureTeamSettings(t, ctx, teamID)

	values := db.Values{
		"id":                                  teamID,
		"team_id":                             teamID,
		"discord_enabled":                     true,
		"discord_ping_enabled":                ping,
		"status_change_discord_notifications": true,
		"deployment_failure_discord_notifications": true,
		"failure_count": 0,
	}
	if webhook != "" {
		values["discord_webhook_url"] = n03Encrypt(t, ctx, webhook)
	}

	if _, err := db.Table("discord_notification_settings").WhereEq("team_id", teamID).Delete(ctx); err != nil {
		t.Fatalf("delete the old discord settings of team %d: %v", teamID, err)
	}
	if err := db.Table("discord_notification_settings").Insert(ctx, values); err != nil {
		t.Fatalf("insert the discord settings of team %d: %v", teamID, err)
	}
}

func n03InsertSlackSettings(t *testing.T, ctx context.Context, teamID int64, webhook string) {
	t.Helper()

	n03EnsureTeamSettings(t, ctx, teamID)

	values := db.Values{
		"id":                                teamID,
		"team_id":                           teamID,
		"slack_enabled":                     true,
		"status_change_slack_notifications": true,
		"failure_count":                     0,
	}
	if webhook != "" {
		values["slack_webhook_url"] = n03Encrypt(t, ctx, webhook)
	}

	if _, err := db.Table("slack_notification_settings").WhereEq("team_id", teamID).Delete(ctx); err != nil {
		t.Fatalf("delete the old slack settings of team %d: %v", teamID, err)
	}
	if err := db.Table("slack_notification_settings").Insert(ctx, values); err != nil {
		t.Fatalf("insert the slack settings of team %d: %v", teamID, err)
	}
}

// n03EnsureTeamSettings gives the team a disabled row for every channel, as it
// has after the team is created. Loading the set reads every table, and a
// channel without a row reads as nil.
func n03EnsureTeamSettings(t *testing.T, ctx context.Context, teamID int64) {
	t.Helper()

	for _, table := range []string{
		"email_notification_settings", "discord_notification_settings",
		"slack_notification_settings", "telegram_notification_settings",
		"pushover_notification_settings", "webhook_notification_settings",
	} {
		exists, err := db.Table(table).WhereEq("team_id", teamID).Count(ctx)
		if err != nil {
			t.Fatalf("count %s of team %d: %v", table, teamID, err)
		}
		if exists > 0 {
			continue
		}
		if err := db.Table(table).Insert(ctx, db.Values{"team_id": teamID}); err != nil {
			t.Fatalf("insert a %s row of team %d: %v", table, teamID, err)
		}
	}
}

func n03Encrypt(t *testing.T, ctx context.Context, value string) string {
	t.Helper()

	ciphertext, err := crypt.EncryptString(ctx, value)
	if err != nil {
		t.Fatalf("encrypt %q: %v", value, err)
	}

	return ciphertext
}

func n03SeedFailureCount(t *testing.T, ctx context.Context, table string, id int64, count int) {
	t.Helper()

	if _, err := db.Table(table).WhereEq("id", id).Update(ctx, db.Values{"failure_count": count}); err != nil {
		t.Fatalf("seed the failure count of %s %d: %v", table, id, err)
	}
}

func n03FailureCount(t *testing.T, ctx context.Context, table string, id int64) int {
	t.Helper()

	count, err := db.Table(table).WhereEq("id", id).Value[int](ctx, "failure_count")
	if err != nil {
		t.Fatalf("read the failure count of %s %d: %v", table, id, err)
	}

	return count
}

func n03Enabled(t *testing.T, ctx context.Context, table string, id int64) bool {
	t.Helper()

	column := "discord_enabled"
	if table == "slack_notification_settings" {
		column = "slack_enabled"
	}

	enabled, err := db.Table(table).WhereEq("id", id).Value[bool](ctx, column)
	if err != nil {
		t.Fatalf("read %s of %s %d: %v", column, table, id, err)
	}

	return enabled
}
