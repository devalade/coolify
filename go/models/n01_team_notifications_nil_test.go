package models_test

import (
	"testing"

	"app/models"
)

func TestTeamWithoutChannelRowsHasNoEnabledChannels(t *testing.T) {
	var settings models.TeamNotificationSettings

	for _, channel := range []models.NotificationChannel{
		models.NotificationChannelEmail,
		models.NotificationChannelDiscord,
		models.NotificationChannelSlack,
		models.NotificationChannelTelegram,
		models.NotificationChannelPushover,
		models.NotificationChannelWebhook,
	} {
		if settings.For(channel) != nil {
			t.Fatalf("%s: want nil settings for a missing row", channel)
		}
		if settings.IsEnabled(channel) || settings.IsTypeEnabled(channel, "deployment_success") {
			t.Fatalf("%s: a missing row must not be enabled", channel)
		}
	}
}
