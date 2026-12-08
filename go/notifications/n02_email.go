package notifications

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/textproto"
	"slices"
	"strings"

	"go.laravel.com/mail"
	"go.laravel.com/model"
	"go.laravel.com/notification"

	transport "app/internal/mail"
	"app/models"
)

// EmailRoute is the team whose email settings deliver a notification email.
type EmailRoute struct {
	TeamID int64 `json:"team_id"`
}

// EmailNotifiable receives notification email through its team's settings.
type EmailNotifiable interface {
	NotificationEmailTeamID() int64
}

// NotificationEmailTeamID returns the team a recipient's email goes out for.
func (r *Recipient) NotificationEmailTeamID() int64 {
	return r.Team.ID
}

// EmailMessage is one rendered email. The subject and bodies come from a
// mailable rendered with RenderEmail, so a queued delivery carries the exact
// email the sender built.
type EmailMessage struct {
	Subject string       `json:"subject"`
	HTML    string       `json:"html"`
	Text    string       `json:"text"`
	Options EmailOptions `json:"options"`
}

// EmailOptions are the flags a Coolify notification sets for its email, as
// the PHP EmailChannel reads them from the notification object.
type EmailOptions struct {
	// Transactional sends through the instance email settings instead of the
	// team's own provider.
	Transactional bool `json:"transactional,omitempty"`
	// Test shows the provider error and skips the team membership check. The
	// PHP Test notification also sets Transactional, so it uses the instance
	// settings.
	Test bool `json:"test,omitempty"`
	// CustomEmail replaces the team's recipients with one address, as the API
	// token and email settings test emails do.
	CustomEmail string `json:"custom_email,omitempty"`
	// UsesNotificationSender picks the notification sender of the instance
	// settings. Nil means "not a transactional email".
	UsesNotificationSender *bool `json:"uses_notification_sender,omitempty"`
}

// EmailChannel sends notification email through each team's own email
// settings. It replaces App\Notifications\Channels\EmailChannel, which cannot
// use a single application mailer because every team has its own provider.
//
// Register it in bootstrap.Options under NotificationChannels.
var EmailChannel = notification.NewChannel("coolify-email", func(notifiable EmailNotifiable) *EmailRoute {
	return &EmailRoute{TeamID: notifiable.NotificationEmailTeamID()}
}, n02SendChannelEmail)

// RenderEmail renders a mailable to the subject and bodies an email channel
// sends.
func RenderEmail(ctx context.Context, mailable mail.Mailable) (EmailMessage, error) {
	email, err := mail.Render(ctx, mailable)
	if err != nil {
		return EmailMessage{}, err
	}

	return EmailMessage{Subject: email.Subject, HTML: email.HTML, Text: email.Text}, nil
}

// SendTeamEmail delivers an email to a team on the provider its settings name,
// or on the instance settings when the notification is transactional or the
// team uses the instance settings. Recipients that are not team members are
// refused, except for a test email.
func SendTeamEmail(ctx context.Context, team *models.Team, message EmailMessage, options EmailOptions) error {
	settings, err := team.NotificationSettingsFor(ctx, models.NotificationChannelEmail)
	if err != nil {
		return err
	}
	emailSettings, ok := settings.(*models.EmailNotificationSettings)
	if !ok || emailSettings == nil {
		return fmt.Errorf("team %d has no email notification settings", team.ID)
	}

	return n02SendAsTeam(ctx, team, emailSettings, message, options)
}

// SendTransactionalEmail delivers an email through the instance email
// settings, as App\Notifications\Channels\TransactionalEmailChannel does. It
// sends nothing when the instance has no email provider.
func SendTransactionalEmail(ctx context.Context, to string, message EmailMessage) error {
	to = strings.TrimSpace(to)
	if to == "" {
		return nil
	}

	settings, err := models.InstanceSettingsFor(ctx)
	if err != nil {
		return fmt.Errorf("load the instance email settings: %w", err)
	}
	if EnabledEmailProvider(settings.ResendEnabled, settings.SmtpEnabled) == EmailProviderNone {
		return nil
	}

	identity, err := MailIdentityFrom(InstanceMailSettings(settings), false)
	if err != nil {
		return err
	}

	_, err = n02Deliver(ctx, n02InstanceTransportSettings(settings), identity, []string{to}, message, nil, EmailOptions{})

	return err
}

func n02SendChannelEmail(ctx context.Context, route *EmailRoute, message EmailMessage) error {
	team, err := model.Find[models.Team](ctx, route.TeamID)
	if err != nil {
		return fmt.Errorf("load the team %d of the notification email: %w", route.TeamID, err)
	}

	return SendTeamEmail(ctx, &team, message, message.Options)
}

func n02SendAsTeam(ctx context.Context, team *models.Team, teamSettings *models.EmailNotificationSettings, message EmailMessage, options EmailOptions) error {
	var (
		instance          *models.InstanceSettings
		mailSettings      MailSettings
		transportSettings transport.Settings
	)

	useInstance := options.Transactional || teamSettings.UseInstanceEmailSettings
	if useInstance {
		loaded, err := models.InstanceSettingsFor(ctx)
		if err != nil {
			return fmt.Errorf("load the instance email settings: %w", err)
		}
		instance = loaded
		mailSettings = InstanceMailSettings(instance)
		transportSettings = n02InstanceTransportSettings(instance)
	} else {
		mailSettings = TeamMailSettings(teamSettings)
		transportSettings = n02TeamTransportSettings(teamSettings)
	}

	asNotification := instance != nil && n02BoolOr(options.UsesNotificationSender, !options.Transactional)

	recipients, err := n02Recipients(ctx, team, options)
	if err != nil {
		return err
	}
	if len(recipients) == 0 {
		return errors.New("no email recipients found")
	}

	if !options.Test {
		members, err := team.NotificationRecipients(ctx)
		if err != nil {
			return err
		}
		for _, recipient := range recipients {
			if !slices.Contains(members, recipient) {
				return fmt.Errorf("recipient %s is not part of team %d", recipient, team.ID)
			}
		}
	}

	identity, err := MailIdentityFrom(mailSettings, asNotification)
	if err != nil {
		return err
	}

	failureSettings := teamSettings
	if useInstance {
		failureSettings = nil
	}

	sent, err := n02Deliver(ctx, transportSettings, identity, recipients, message, failureSettings, options)
	if err != nil || !sent {
		return err
	}

	if failureSettings != nil && !options.Test {
		return failureSettings.RecordDeliverySuccess(ctx)
	}

	return nil
}

func n02Recipients(ctx context.Context, team *models.Team, options EmailOptions) ([]string, error) {
	if custom := strings.TrimSpace(options.CustomEmail); custom != "" {
		return []string{custom}, nil
	}

	return team.NotificationRecipients(ctx)
}

// n02Deliver sends one rendered email and reports whether the provider accepted
// it. A rejection the channel recorded itself comes back as not sent and no
// error, so the caller does not clear the failure streak.
func n02Deliver(ctx context.Context, settings transport.Settings, identity MailIdentity, recipients []string, message EmailMessage, failureSettings *models.EmailNotificationSettings, options EmailOptions) (bool, error) {
	provider := EnabledEmailProvider(settings.ResendEnabled, settings.SMTPEnabled)
	if provider == EmailProviderNone {
		return false, nil
	}

	if provider == EmailProviderSMTP && failureSettings != nil {
		address, err := n02SMTPConnectAddress(ctx, settings.SMTPHost)
		switch {
		case errors.Is(err, errSMTPHostNotAllowed):
			if options.Test {
				return false, err
			}

			return false, failureSettings.RecordDeliveryFailure(ctx, err.Error())
		case err != nil:
			return false, err
		}
		settings.SMTPConnectAddress = address
	}

	delivery, err := n02Transport(settings)
	if err != nil {
		return false, err
	}

	to := make([]transport.Address, 0, len(recipients))
	for _, recipient := range recipients {
		to = append(to, transport.Address{Email: recipient})
	}

	err = delivery.Send(ctx, transport.Message{
		From:    transport.Address{Name: identity.Name, Email: identity.Address},
		To:      to,
		Subject: message.Subject,
		HTML:    message.HTML,
		Text:    message.Text,
	})
	if err == nil {
		return true, nil
	}

	err = n02DeliveryError(ctx, provider, err, failureSettings, options)
	if err != nil {
		return false, err
	}

	return false, nil
}

// n02DeliveryError maps a provider error to the message PHP shows, and stops a
// team's own settings from retrying a rejection that will not change.
func n02DeliveryError(ctx context.Context, provider EmailProvider, err error, failureSettings *models.EmailNotificationSettings, options EmailOptions) error {
	var resendError *transport.ResendError
	if errors.As(err, &resendError) {
		message := n02ResendErrorMessage(resendError)

		if failureSettings != nil && !options.Test {
			switch {
			case resendError.StatusCode == 401 || resendError.StatusCode == 403:
				return failureSettings.RecordDeliveryFailure(ctx, message)
			case resendError.StatusCode == 400 || resendError.StatusCode == 422:
				slog.WarnContext(ctx, "Resend rejected the email", "team_id", failureSettings.TeamID, "reason", message)

				return nil
			}
		}

		slog.WarnContext(ctx, "Resend rejected the email", "provider", provider, "reason", message)

		return errors.New(message)
	}

	var smtpError *textproto.Error
	if errors.As(err, &smtpError) && failureSettings != nil && !options.Test {
		if smtpError.Code == 530 || smtpError.Code == 535 {
			return failureSettings.RecordDeliveryFailure(ctx, "SMTP authentication failed. Please verify the SMTP username and password.")
		}
	}

	return err
}

// n02ResendErrorMessage is the message the PHP channel derives from a Resend
// rejection: an invalid key, an unverified domain, a validation error, or the
// rate limit each get their own wording.
func n02ResendErrorMessage(e *transport.ResendError) string {
	switch {
	case e.Name == "restricted_api_key", e.StatusCode == 401 && e.Name == "":
		return "Your Resend API key has restricted permissions. Please use an API key with Full Access permissions."
	case e.StatusCode == 401, e.StatusCode == 403 && e.Name != "validation_error":
		return "Invalid Resend API key. Please verify your API key in the Resend dashboard and update it in settings."
	case e.StatusCode == 400 || e.StatusCode == 422, e.Name == "validation_error":
		return "Email validation failed: " + e.Message
	case e.StatusCode == 429 && (e.Name == "" || e.Name == "rate_limit_exceeded"):
		return "Resend rate limit exceeded. Please try again in a few minutes."
	default:
		return "Failed to send email via Resend: " + e.Message
	}
}

func n02InstanceTransportSettings(settings *models.InstanceSettings) transport.Settings {
	return transport.Settings{
		SMTPEnabled:    settings.SmtpEnabled,
		SMTPHost:       n02CryptString(settings.SmtpHost),
		SMTPPort:       n02Int32(settings.SmtpPort),
		SMTPEncryption: n02String(settings.SmtpEncryption),
		SMTPUsername:   n02CryptString(settings.SmtpUsername),
		SMTPPassword:   n02CryptString(settings.SmtpPassword),
		SMTPTimeout:    float64(n02Int32(settings.SmtpTimeout)),
		SMTPEHLODomain: n02String(settings.SmtpEhloDomain),
		ResendEnabled:  settings.ResendEnabled,
		ResendAPIKey:   n02CryptString(settings.ResendAPIKey),
	}
}

func n02TeamTransportSettings(settings *models.EmailNotificationSettings) transport.Settings {
	return transport.Settings{
		SMTPEnabled:    settings.SmtpEnabled,
		SMTPHost:       n02CryptString(settings.SmtpHost),
		SMTPPort:       n02Int32(settings.SmtpPort),
		SMTPEncryption: n02String(settings.SmtpEncryption),
		SMTPUsername:   n02CryptString(settings.SmtpUsername),
		SMTPPassword:   n02CryptString(settings.SmtpPassword),
		SMTPTimeout:    float64(n02Int32(settings.SmtpTimeout)),
		SMTPEHLODomain: n02String(settings.SmtpEhloDomain),
		ResendEnabled:  settings.ResendEnabled,
		ResendAPIKey:   n02CryptString(settings.ResendAPIKey),
	}
}

func n02BoolOr(value *bool, fallback bool) bool {
	if value == nil {
		return fallback
	}

	return *value
}
