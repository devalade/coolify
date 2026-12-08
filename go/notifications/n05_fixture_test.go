package notifications_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"

	"go.laravel.com/laraveltest"
	"go.laravel.com/mail"

	"app/bootstrap"
	"app/models"
	"app/notifications"
)

// n05Rendered is the PHP output of one notification: the message every channel
// builds, as the notification hands it to the channel.
type n05Rendered struct {
	Discord struct {
		Title       string                       `json:"title"`
		Description string                       `json:"description"`
		Color       int                          `json:"color"`
		IsCritical  bool                         `json:"is_critical"`
		Fields      []notifications.DiscordField `json:"fields"`
	} `json:"discord"`
	Slack struct {
		Title       string `json:"title"`
		Description string `json:"description"`
		Color       string `json:"color"`
	} `json:"slack"`
	Telegram map[string]any `json:"telegram"`
	Pushover struct {
		Title   string    `json:"title"`
		Message string    `json:"message"`
		Level   string    `json:"level"`
		Buttons []n05Link `json:"buttons"`
	} `json:"pushover"`
	Webhook map[string]any `json:"webhook"`
	Mail    struct {
		Subject string          `json:"subject"`
		View    string          `json:"view"`
		Data    json.RawMessage `json:"data"`
	} `json:"mail"`
}

// n05Link is a button of a Pushover message.
type n05Link struct {
	Text string `json:"text"`
	URL  string `json:"url"`
}

// TestApplicationAndContainerNotificationsMatchPHP is the N-05 gate. It builds
// every notification with the real PHP code once, then checks that the Go port
// renders the same message on every channel.
func TestApplicationAndContainerNotificationsMatchPHP(t *testing.T) {
	scenarios := n05LoadFixture(t)
	ctx := n05TestContext(t)

	application := n05Application()
	previewApplication := n05Application(n05StringPtr("shop.example.com,www.example.com"))
	preview := n05Preview(previewApplication)
	deployment := n05Deployment("deployment-uuid-1", "failed", "0123456789abcdef0123456789abcdef01234567", "Fix the checkout total\n\nKeep [markdown] *characters* in the commit body.")
	previewDeployment := n05Deployment("deployment-uuid-2", "failed", "abcdef0123456789abcdef0123456789abcdef01", "Deploy the preview")
	finishedDeployment := n05Deployment("deployment-uuid-1", "finished", "0123456789abcdef0123456789abcdef01234567", "Fix the checkout total\n\nKeep [markdown] *characters* in the commit body.")
	finishedPreviewDeployment := n05Deployment("deployment-uuid-2", "finished", "0123456789abcdef0123456789abcdef01234567", "Fix the checkout total\n\nKeep [markdown] *characters* in the commit body.")

	withCommit := n05Recipient(true)
	withoutCommit := n05Recipient(false)

	t.Run("deployment failed", func(t *testing.T) {
		n, err := notifications.NewDeploymentFailed(ctx, application, "deployment-uuid-1", nil, deployment)
		if err != nil {
			t.Fatal(err)
		}
		n05Compare(t, scenarios["deployment_failed"], n.ToDiscord(), n.ToSlack(), n.ToTelegram(), n.ToPushover(), n.ToWebhook(), n.ToMail(withCommit))
	})

	t.Run("deployment failed for a preview", func(t *testing.T) {
		n, err := notifications.NewDeploymentFailed(ctx, previewApplication, "deployment-uuid-2", preview, previewDeployment)
		if err != nil {
			t.Fatal(err)
		}
		n05Compare(t, scenarios["deployment_failed_preview"], n.ToDiscord(), n.ToSlack(), n.ToTelegram(), n.ToPushover(), n.ToWebhook(), n.ToMail(withCommit))
	})

	t.Run("deployment failed and blocked by the image scan", func(t *testing.T) {
		blocked := n05Deployment("deployment-uuid-1", "failed", "0123456789abcdef0123456789abcdef01234567", "Fix the checkout total\n\nKeep [markdown] *characters* in the commit body.")
		blocked.ScanGateResult = n05JSON(map[string]any{
			"blocked":        true,
			"headline":       "Deploy blocked: 2\tsecurity problems\nattackers are using (CVE-2025-1234)",
			"headline_plain": "Deploy blocked: this image has 2 security problems that attackers are using",
		})

		n, err := notifications.NewDeploymentFailed(ctx, application, "deployment-uuid-1", nil, blocked)
		if err != nil {
			t.Fatal(err)
		}
		n05Compare(t, scenarios["deployment_failed_blocked"], n.ToDiscord(), n.ToSlack(), n.ToTelegram(), n.ToPushover(), n.ToWebhook(), n.ToMail(withCommit))
	})

	t.Run("deployment failed and blocked with a headline that counts problems", func(t *testing.T) {
		blocked := n05Deployment("deployment-uuid-1", "failed", "0123456789abcdef0123456789abcdef01234567", "Fix the checkout total\n\nKeep [markdown] *characters* in the commit body.")
		blocked.ScanGateResult = n05JSON(map[string]any{
			"blocked":  true,
			"headline": "Deploy blocked: this image has 3 security problems that attackers are using",
		})

		n, err := notifications.NewDeploymentFailed(ctx, application, "deployment-uuid-1", nil, blocked)
		if err != nil {
			t.Fatal(err)
		}
		n05Compare(t, scenarios["deployment_failed_blocked_legacy"], n.ToDiscord(), n.ToSlack(), n.ToTelegram(), n.ToPushover(), n.ToWebhook(), n.ToMail(withCommit))
	})

	t.Run("deployment failed without commit details", func(t *testing.T) {
		n, err := notifications.NewDeploymentFailed(ctx, application, "deployment-uuid-1", nil, deployment)
		if err != nil {
			t.Fatal(err)
		}
		n05Compare(t, scenarios["deployment_failed_without_commit_details"], n.ToDiscord(), n.ToSlack(), n.ToTelegram(), n.ToPushover(), n.ToWebhook(), n.ToMail(withoutCommit))
	})

	t.Run("deployment succeeded", func(t *testing.T) {
		n, err := notifications.NewDeploymentSuccess(ctx, n05Application(n05StringPtr(" shop.example.com , www.example.com ")), "deployment-uuid-1", nil, finishedDeployment)
		if err != nil {
			t.Fatal(err)
		}
		n05Compare(t, scenarios["deployment_success"], n.ToDiscord(), n.ToSlack(), n.ToTelegram(), n.ToPushover(), n.ToWebhook(), n.ToMail(withCommit))
	})

	t.Run("deployment succeeded for a preview", func(t *testing.T) {
		n, err := notifications.NewDeploymentSuccess(ctx, previewApplication, "deployment-uuid-2", preview, finishedPreviewDeployment)
		if err != nil {
			t.Fatal(err)
		}
		n05Compare(t, scenarios["deployment_success_preview"], n.ToDiscord(), n.ToSlack(), n.ToTelegram(), n.ToPushover(), n.ToWebhook(), n.ToMail(withCommit))
	})

	t.Run("deployment succeeded with a GitHub App source", func(t *testing.T) {
		source := n05Application()
		source.FQDN = nil
		source.GitRepository = "acme/shop"
		source.SourceID = n05IntPtr(1)
		source.SourceType = n05StringPtr(models.GithubAppMorphName)

		n, err := notifications.NewDeploymentSuccess(ctx, source, "deployment-uuid-1", nil, finishedDeployment)
		if err != nil {
			t.Fatal(err)
		}
		n05Compare(t, scenarios["deployment_success_source_commit_link"], n.ToDiscord(), n.ToSlack(), n.ToTelegram(), n.ToPushover(), n.ToWebhook(), n.ToMail(withCommit))
	})

	t.Run("deployment succeeded with an SSH clone URL", func(t *testing.T) {
		source := n05Application()
		source.FQDN = nil
		source.GitRepository = "git@github.com:acme/ssh-shop.git"

		n, err := notifications.NewDeploymentSuccess(ctx, source, "deployment-uuid-1", nil, finishedDeployment)
		if err != nil {
			t.Fatal(err)
		}
		n05Compare(t, scenarios["deployment_success_ssh_commit_link"], n.ToDiscord(), n.ToSlack(), n.ToTelegram(), n.ToPushover(), n.ToWebhook(), n.ToMail(withCommit))
	})

	t.Run("restart limit reached", func(t *testing.T) {
		stopped := n05Application()
		stopped.RestartCount = 5
		stopped.MaxRestartCount = 5

		n := notifications.NewRestartLimitReachedForApplication(ctx, stopped)
		n05Compare(t, scenarios["restart_limit_reached"], n.ToDiscord(), n.ToSlack(), n.ToTelegram(), n.ToPushover(), n.ToWebhook(), n.ToMail())
	})

	t.Run("restart limit reached for a preview", func(t *testing.T) {
		previewRestartApplication := n05Application()
		previewRestartApplication.MaxRestartCount = 0
		restartPreview := n05Preview(previewRestartApplication)
		restartPreview.RestartCount = 3
		restartPreview.MaxRestartCount = 3

		n := notifications.NewRestartLimitReachedForPreview(ctx, restartPreview)
		n05Compare(t, scenarios["restart_limit_reached_preview"], n.ToDiscord(), n.ToSlack(), n.ToTelegram(), n.ToPushover(), n.ToWebhook(), n.ToMail())
	})

	t.Run("resource stopped", func(t *testing.T) {
		stopped := n05Application()
		stopped.FQDN = n05StringPtr("shop.example.com,www.example.com")

		n := notifications.NewStatusChangedForApplication(ctx, stopped)
		n05Compare(t, scenarios["status_changed"], n.ToDiscord(), n.ToSlack(), n.ToTelegram(), n.ToPushover(), n.ToWebhook(), n.ToMail())
	})

	t.Run("resource stopped for a preview", func(t *testing.T) {
		n := notifications.NewStatusChangedForPreview(ctx, n05Preview(n05Application()))
		n05Compare(t, scenarios["status_changed_preview"], n.ToDiscord(), n.ToSlack(), n.ToTelegram(), n.ToPushover(), n.ToWebhook(), n.ToMail())
	})

	t.Run("container restarted", func(t *testing.T) {
		resource := notifications.Subject{Type: `App\Models\Application`, ID: 1}
		n := notifications.NewContainerRestarted("shop-container", n05Server(), n05StringPtr("https://coolify.example.com/project/project-uuid/environment/environment-uuid/application/application-uuid"), &resource)
		// PHP nests this notification's Telegram buttons one level too deep, so its
		// channel cannot read them. Go sends a flat, working button list instead.
		want := scenarios["container_restarted"]
		if rows, ok := want.Telegram["buttons"].([]any); ok && len(rows) == 1 {
			if row, ok := rows[0].([]any); ok {
				want.Telegram["buttons"] = row
			}
		}
		n05Compare(t, want, n.ToDiscord(), n.ToSlack(), n.ToTelegram(), n.ToPushover(), n.ToWebhook(), n.ToMail())
	})

	t.Run("container restarted without a link", func(t *testing.T) {
		n := notifications.NewContainerRestarted("coolify-proxy", n05Server(), nil, nil)
		n05Compare(t, scenarios["container_restarted_without_url"], n.ToDiscord(), n.ToSlack(), n.ToTelegram(), n.ToPushover(), n.ToWebhook(), n.ToMail())
	})
}

// n05Compare checks every channel of one notification against the PHP output.
func n05Compare(t *testing.T, want n05Rendered, discord notifications.DiscordMessage, slack notifications.SlackMessage, telegram notifications.TelegramMessage, pushover notifications.PushoverMessage, webhook notifications.WebhookPayload, email mail.Message) {
	t.Helper()

	fields := discord.Fields
	if fields == nil {
		fields = []notifications.DiscordField{}
	}
	n05AssertJSON(t, "discord", want.Discord, struct {
		Title       string                       `json:"title"`
		Description string                       `json:"description"`
		Color       int                          `json:"color"`
		IsCritical  bool                         `json:"is_critical"`
		Fields      []notifications.DiscordField `json:"fields"`
	}{discord.Title, discord.Description, discord.Color, discord.Critical, fields})

	n05AssertJSON(t, "slack", want.Slack, struct {
		Title       string `json:"title"`
		Description string `json:"description"`
		Color       string `json:"color"`
	}{slack.Title, slack.Description, slack.Color})
	n05AssertJSON(t, "telegram", want.Telegram, telegram)

	buttons := make([]n05Link, len(pushover.Buttons))
	for i, button := range pushover.Buttons {
		buttons[i] = n05Link{Text: button.Text, URL: button.URL}
	}
	n05AssertJSON(t, "pushover", want.Pushover, struct {
		Title   string    `json:"title"`
		Message string    `json:"message"`
		Level   string    `json:"level"`
		Buttons []n05Link `json:"buttons"`
	}{pushover.Title, pushover.Message, pushover.Level, buttons})

	n05AssertJSON(t, "webhook", want.Webhook, webhook)
	n05AssertJSON(t, "mail subject", want.Mail.Subject, email.Subject)
	n05AssertJSON(t, "mail data", want.Mail.Data, email.Data)
	if got, expected := n05ViewName(email.View), n05ViewName(want.Mail.View); got != expected {
		t.Fatalf("mail view = %q, want %q", got, expected)
	}
}

// n05AssertJSON compares a Go value with the JSON the PHP code produced.
func n05AssertJSON(t *testing.T, name string, wantRaw any, got any) {
	t.Helper()

	gotJSON := n05Marshal(t, got)
	wantJSON := n05Marshal(t, wantRaw)
	if !reflect.DeepEqual(n05Decode(t, gotJSON), n05Decode(t, wantJSON)) {
		t.Fatalf("%s:\n Go:  %s\n PHP: %s", name, gotJSON, wantJSON)
	}
}

// n05Decode reads a JSON value with numbers kept as their text, so the PHP int
// 5 and the Go int 5 compare equal.
func n05Decode(t *testing.T, raw json.RawMessage) any {
	t.Helper()

	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var decoded any
	if err := decoder.Decode(&decoded); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}

	return decoded
}

// n05Marshal encodes a value, keeping a value that is already JSON.
func n05Marshal(t *testing.T, value any) json.RawMessage {
	t.Helper()

	if raw, ok := value.(json.RawMessage); ok {
		return raw
	}

	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("encode %v: %v", value, err)
	}

	return encoded
}

// n05ViewName drops the PHP and Go mail view prefixes, so
// "emails.application-deployment-failed" matches
// "mails.application-deployment-failed".
func n05ViewName(name string) string {
	return strings.TrimPrefix(strings.TrimPrefix(name, "emails."), "mails.")
}

// n05LoadFixture runs the PHP generator and decodes its scenarios.
func n05LoadFixture(t *testing.T) map[string]n05Rendered {
	t.Helper()

	if _, err := exec.LookPath("php"); err != nil {
		t.Skip("php is not on PATH")
	}
	autoload := os.Getenv("COOLIFY_PHP_AUTOLOAD")
	if autoload == "" {
		t.Skip("set COOLIFY_PHP_AUTOLOAD to the PHP app's vendor/autoload.php")
	}

	output, err := exec.Command("php", "testdata/n05/generate.php", autoload).Output()
	if err != nil {
		t.Fatalf("generate the PHP notifications: %v", err)
	}

	var scenarios map[string]n05Rendered
	decoder := json.NewDecoder(bytes.NewReader(output))
	decoder.UseNumber()
	if err := decoder.Decode(&scenarios); err != nil {
		t.Fatalf("decode the PHP notifications: %v\n%s", err, output)
	}

	return scenarios
}

// n05TestContext boots an application whose APP_URL the notifications use. The
// payloads read no row, and the source scenario reads the GitHub App seeded
// below.
func n05TestContext(t *testing.T) context.Context {
	t.Helper()

	dsn := n05PrepareDatabase(t)
	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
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

	return client.Context()
}
