package notifications_test

import (
	"testing"

	"go.laravel.com/mail"

	"app/models"
	"app/notifications"
)

// TestApplicationAndContainerNotificationsChooseChannels proves that each
// notification keeps only the channels the team turned on for its event, in the
// order PHP's getEnabledChannels lists them.
func TestApplicationAndContainerNotificationsChooseChannels(t *testing.T) {
	ctx := n05TestContext(t)
	recipient := &notifications.Recipient{Settings: models.TeamNotificationSettings{
		Email: &models.EmailNotificationSettings{
			UseInstanceEmailSettings:            true,
			DeploymentFailureEmailNotifications: true,
			StatusChangeEmailNotifications:      true,
		},
		Discord: &models.DiscordNotificationSettings{
			DiscordEnabled:                        true,
			DeploymentFailureDiscordNotifications: false,
			StatusChangeDiscordNotifications:      true,
		},
		Slack: &models.SlackNotificationSettings{
			SlackEnabled:                        true,
			DeploymentFailureSlackNotifications: true,
		},
		Telegram: &models.TelegramNotificationSettings{
			TelegramEnabled:                        true,
			DeploymentFailureTelegramNotifications: true,
		},
		Pushover: &models.PushoverNotificationSettings{
			PushoverEnabled:                        true,
			DeploymentFailurePushoverNotifications: true,
		},
		Webhook: &models.WebhookNotificationSettings{
			WebhookEnabled:                        true,
			DeploymentFailureWebhookNotifications: true,
		},
	}}

	application := n05Application()
	failed := notifications.DeploymentFailed{
		Application:     application,
		DeploymentUUID:  "deployment-uuid-1",
		ApplicationName: "shop",
		EnvironmentName: "production",
		DeploymentURL:   "https://coolify.example.com/deployments/1",
		FQDN:            n05StringPtr("shop.example.com"),
	}

	messages, err := failed.Messages(recipient)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := messages.Mail.(mail.Message); !ok {
		t.Fatalf("the failure email = %T, want a mail.Message", messages.Mail)
	}
	if len(messages.Channels) != 4 {
		t.Fatalf("channels = %T, want slack, telegram, pushover, and webhook only", messages.Channels)
	}
	if _, ok := messages.Channels[0].(notifications.SlackMessage); !ok {
		t.Fatalf("first channel = %T, want a SlackMessage", messages.Channels[0])
	}

	stopped := notifications.NewStatusChangedForApplication(ctx, application)
	messages, err = stopped.Messages(recipient)
	if err != nil {
		t.Fatal(err)
	}
	if len(messages.Channels) != 1 {
		t.Fatalf("status channels = %T, want discord only", messages.Channels)
	}
	if _, ok := messages.Channels[0].(notifications.DiscordMessage); !ok {
		t.Fatalf("status channel = %T, want a DiscordMessage", messages.Channels[0])
	}
}

// TestApplicationAndContainerNotificationThrottles proves the intervals and the
// subject each throttle row is keyed by.
func TestApplicationAndContainerNotificationThrottles(t *testing.T) {
	ctx := n05TestContext(t)
	application := n05Application()

	stopped := notifications.NewStatusChangedForApplication(ctx, application)
	subject, throttled := stopped.ThrottleSubject()
	if !throttled || subject.Type != `App\Models\Application` || subject.ID != 1 {
		t.Fatalf("status throttle subject = %+v, %v", subject, throttled)
	}
	if got := stopped.ThrottleIntervalMinutes(); got != 15 {
		t.Fatalf("status throttle interval = %d, want 15", got)
	}
	if got := stopped.ThrottleName(); got != `App\Notifications\Application\StatusChanged` {
		t.Fatalf("status throttle name = %q", got)
	}

	preview := n05Preview(application)
	stoppedPreview := notifications.NewStatusChangedForPreview(ctx, preview)
	subject, throttled = stoppedPreview.ThrottleSubject()
	if !throttled || subject.Type != `App\Models\ApplicationPreview` || subject.ID != 7 {
		t.Fatalf("preview throttle subject = %+v, %v", subject, throttled)
	}

	restarted := notifications.NewContainerRestarted("shop-container", n05Server(), nil, &notifications.Subject{Type: `App\Models\Application`, ID: 1})
	if got := restarted.ThrottleIntervalMinutes(); got != 60 {
		t.Fatalf("container throttle interval = %d, want 60", got)
	}
	if subject, throttled := restarted.ThrottleSubject(); !throttled || subject.ID != 1 {
		t.Fatalf("container throttle subject = %+v, %v", subject, throttled)
	}

	unthrottled := notifications.NewContainerRestarted("coolify-proxy", n05Server(), nil, nil)
	if _, throttled := unthrottled.ThrottleSubject(); throttled {
		t.Fatal("a restart without a resource claims a throttle")
	}
}
