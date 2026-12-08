package models

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/mail"
	"reflect"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"
)

// NotificationChannel names a channel a team receives notifications on.
type NotificationChannel string

const (
	NotificationChannelEmail    NotificationChannel = "email"
	NotificationChannelDiscord  NotificationChannel = "discord"
	NotificationChannelSlack    NotificationChannel = "slack"
	NotificationChannelTelegram NotificationChannel = "telegram"
	NotificationChannelPushover NotificationChannel = "pushover"
	NotificationChannelWebhook  NotificationChannel = "webhook"
)

// NotificationChannels lists the channels in the order the settings page and
// the per-event checks use them.
func NotificationChannels() []NotificationChannel {
	return []NotificationChannel{
		NotificationChannelEmail,
		NotificationChannelDiscord,
		NotificationChannelSlack,
		NotificationChannelTelegram,
		NotificationChannelPushover,
		NotificationChannelWebhook,
	}
}

// n01NotificationAlwaysSentEvents are the events a channel sends as soon as the
// channel itself is enabled, without a per-event switch.
var n01NotificationAlwaysSentEvents = map[string]bool{
	"server_force_enabled":     true,
	"server_force_disabled":    true,
	"general":                  true,
	"test":                     true,
	"ssl_certificate_renewal":  true,
	"hetzner_deletion_failure": true,
	"api_token_expiring":       true,
	"api_token_failing":        true,
}

// NotificationEventAlwaysSent reports whether event is sent on every enabled
// channel without its own switch.
func NotificationEventAlwaysSent(event string) bool {
	return n01NotificationAlwaysSentEvents[event]
}

// NotificationTypeSettings is one channel's settings row with its per-event
// switches.
type NotificationTypeSettings interface {
	NotificationChannelSettings
	NotificationTypeEnabled(event string) bool
}

// TeamNotificationSettings is a team's settings for every notification channel.
// A team without a row for a channel has nil for it, as PHP's hasOne relation
// reads null.
type TeamNotificationSettings struct {
	Email    *EmailNotificationSettings
	Discord  *DiscordNotificationSettings
	Slack    *SlackNotificationSettings
	Telegram *TelegramNotificationSettings
	Pushover *PushoverNotificationSettings
	Webhook  *WebhookNotificationSettings
}

// LoadTeamNotificationSettings reads the team's settings rows.
func LoadTeamNotificationSettings(ctx context.Context, teamID int64) (TeamNotificationSettings, error) {
	settings := TeamNotificationSettings{}

	email, err := n01NotificationSettingsRow[EmailNotificationSettings](ctx, teamID)
	if err != nil {
		return TeamNotificationSettings{}, fmt.Errorf("load the email notification settings of team %d: %w", teamID, err)
	}
	discord, err := n01NotificationSettingsRow[DiscordNotificationSettings](ctx, teamID)
	if err != nil {
		return TeamNotificationSettings{}, fmt.Errorf("load the discord notification settings of team %d: %w", teamID, err)
	}
	slack, err := n01NotificationSettingsRow[SlackNotificationSettings](ctx, teamID)
	if err != nil {
		return TeamNotificationSettings{}, fmt.Errorf("load the slack notification settings of team %d: %w", teamID, err)
	}
	telegram, err := n01NotificationSettingsRow[TelegramNotificationSettings](ctx, teamID)
	if err != nil {
		return TeamNotificationSettings{}, fmt.Errorf("load the telegram notification settings of team %d: %w", teamID, err)
	}
	pushover, err := n01NotificationSettingsRow[PushoverNotificationSettings](ctx, teamID)
	if err != nil {
		return TeamNotificationSettings{}, fmt.Errorf("load the pushover notification settings of team %d: %w", teamID, err)
	}
	webhook, err := n01NotificationSettingsRow[WebhookNotificationSettings](ctx, teamID)
	if err != nil {
		return TeamNotificationSettings{}, fmt.Errorf("load the webhook notification settings of team %d: %w", teamID, err)
	}

	settings.Email = email
	settings.Discord = discord
	settings.Slack = slack
	settings.Telegram = telegram
	settings.Pushover = pushover
	settings.Webhook = webhook

	return settings, nil
}

// For returns the settings of one channel.
func (s TeamNotificationSettings) For(channel NotificationChannel) NotificationTypeSettings {
	// A team without a row for a channel has a nil pointer here. Returning it
	// as the interface would make a non-nil interface around nil.
	switch channel {
	case NotificationChannelEmail:
		if s.Email != nil {
			return s.Email
		}
	case NotificationChannelDiscord:
		if s.Discord != nil {
			return s.Discord
		}
	case NotificationChannelSlack:
		if s.Slack != nil {
			return s.Slack
		}
	case NotificationChannelTelegram:
		if s.Telegram != nil {
			return s.Telegram
		}
	case NotificationChannelPushover:
		if s.Pushover != nil {
			return s.Pushover
		}
	case NotificationChannelWebhook:
		if s.Webhook != nil {
			return s.Webhook
		}
	}

	return nil
}

// IsEnabled reports whether the channel itself is turned on for the team.
func (s TeamNotificationSettings) IsEnabled(channel NotificationChannel) bool {
	settings := s.For(channel)

	return settings != nil && settings.IsEnabled()
}

// IsTypeEnabled reports whether the team receives event on channel. An
// always-sent event needs only the channel to be enabled.
func (s TeamNotificationSettings) IsTypeEnabled(channel NotificationChannel, event string) bool {
	settings := s.For(channel)
	if settings == nil || !settings.IsEnabled() {
		return false
	}

	if NotificationEventAlwaysSent(event) {
		return true
	}

	return settings.NotificationTypeEnabled(event)
}

// EnabledChannels returns the channels the team receives event on. The general
// event never goes out by email, as PHP's getEnabledChannels does.
func (s TeamNotificationSettings) EnabledChannels(event string) []NotificationChannel {
	channels := make([]NotificationChannel, 0, len(NotificationChannels()))
	for _, channel := range NotificationChannels() {
		if event == "general" && channel == NotificationChannelEmail {
			continue
		}
		if s.IsTypeEnabled(channel, event) {
			channels = append(channels, channel)
		}
	}

	return channels
}

// NotificationSettingsFor loads the team's row for one channel.
func (t *Team) NotificationSettingsFor(ctx context.Context, channel NotificationChannel) (NotificationTypeSettings, error) {
	var (
		settings NotificationTypeSettings
		err      error
	)

	switch channel {
	case NotificationChannelEmail:
		settings, err = n01NotificationSettingsRow[EmailNotificationSettings](ctx, t.ID)
	case NotificationChannelDiscord:
		settings, err = n01NotificationSettingsRow[DiscordNotificationSettings](ctx, t.ID)
	case NotificationChannelSlack:
		settings, err = n01NotificationSettingsRow[SlackNotificationSettings](ctx, t.ID)
	case NotificationChannelTelegram:
		settings, err = n01NotificationSettingsRow[TelegramNotificationSettings](ctx, t.ID)
	case NotificationChannelPushover:
		settings, err = n01NotificationSettingsRow[PushoverNotificationSettings](ctx, t.ID)
	case NotificationChannelWebhook:
		settings, err = n01NotificationSettingsRow[WebhookNotificationSettings](ctx, t.ID)
	default:
		return nil, fmt.Errorf("team %d: unknown notification channel %q", t.ID, channel)
	}
	if err != nil {
		return nil, fmt.Errorf("load the %s notification settings of team %d: %w", channel, t.ID, err)
	}

	return settings, nil
}

// NotificationRecipients returns the team members' email addresses that
// notifications may go to. Invalid addresses are left out, as PHP's
// Team::getRecipients() does.
func (t *Team) NotificationRecipients(ctx context.Context) ([]string, error) {
	emails, err := db.Table("users").
		Join("team_user", "team_user.user_id", "=", "users.id").
		WhereEq("team_user.team_id", t.ID).
		OrderBy("users.id").
		Pluck[string](ctx, "users.email")
	if err != nil {
		return nil, fmt.Errorf("list the notification recipients of team %d: %w", t.ID, err)
	}

	recipients := make([]string, 0, len(emails))
	for _, email := range emails {
		if n01NotificationEmailAddressValid(email) {
			recipients = append(recipients, email)
		}
	}

	return recipients, nil
}

// NotificationTypeEnabled reports whether the Discord settings switch on event.
func (s *DiscordNotificationSettings) NotificationTypeEnabled(event string) bool {
	return n01NotificationTypeEnabled(s, NotificationChannelDiscord, event)
}

// NotificationTypeEnabled reports whether the Slack settings switch on event.
func (s *SlackNotificationSettings) NotificationTypeEnabled(event string) bool {
	return n01NotificationTypeEnabled(s, NotificationChannelSlack, event)
}

// NotificationTypeEnabled reports whether the Telegram settings switch on event.
func (s *TelegramNotificationSettings) NotificationTypeEnabled(event string) bool {
	return n01NotificationTypeEnabled(s, NotificationChannelTelegram, event)
}

// NotificationTypeEnabled reports whether the Pushover settings switch on event.
func (s *PushoverNotificationSettings) NotificationTypeEnabled(event string) bool {
	return n01NotificationTypeEnabled(s, NotificationChannelPushover, event)
}

// NotificationTypeEnabled reports whether the webhook settings switch on event.
func (s *WebhookNotificationSettings) NotificationTypeEnabled(event string) bool {
	return n01NotificationTypeEnabled(s, NotificationChannelWebhook, event)
}

// NotificationTypeEnabled reports whether the email settings switch on event.
func (s *EmailNotificationSettings) NotificationTypeEnabled(event string) bool {
	return n01NotificationTypeEnabled(s, NotificationChannelEmail, event)
}

// n01NotificationSettingsRow reads the settings row of a team, or nil when the
// team has none for the channel.
func n01NotificationSettingsRow[T any](ctx context.Context, teamID int64) (*T, error) {
	row, err := model.Query[T]().WhereEq("team_id", teamID).First(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	return &row, nil
}

// n01NotificationTypeEnabled reads the "<event>_<channel>_notifications" switch
// from the settings row. The column is found through the field's JSON tag, as
// PHP reads the dynamic property; a missing switch is off.
func n01NotificationTypeEnabled(settings any, channel NotificationChannel, event string) bool {
	column := event + "_" + string(channel) + "_notifications"

	value := reflect.ValueOf(settings)
	if value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return false
		}
		value = value.Elem()
	}

	typ := value.Type()
	for i := 0; i < typ.NumField(); i++ {
		if typ.Field(i).Tag.Get("json") != column {
			continue
		}
		field := value.Field(i)
		if field.Kind() != reflect.Bool {
			return false
		}

		return field.Bool()
	}

	return false
}

// n01NotificationEmailAddressValid reports whether email is a plain address, as
// FILTER_VALIDATE_EMAIL accepts one and rejects a display name.
func n01NotificationEmailAddressValid(email string) bool {
	address, err := mail.ParseAddress(email)

	return err == nil && address.Name == "" && strings.Contains(address.Address, "@")
}
