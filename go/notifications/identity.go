package notifications

import (
	"context"
	"fmt"
	"net/mail"
	"strings"

	"go.laravel.com/crypt"

	"app/models"
)

// EmailProvider is the provider a Coolify instance sends email through. Only
// one provider is on at a time.
type EmailProvider string

const (
	EmailProviderNone   EmailProvider = ""
	EmailProviderSMTP   EmailProvider = "smtp"
	EmailProviderResend EmailProvider = "resend"
)

// EnabledEmailProvider returns the provider that is turned on.
func EnabledEmailProvider(resendEnabled, smtpEnabled bool) EmailProvider {
	switch {
	case resendEnabled:
		return EmailProviderResend
	case smtpEnabled:
		return EmailProviderSMTP
	default:
		return EmailProviderNone
	}
}

// ProviderLabel is one entry of the provider selector.
type ProviderLabel struct {
	Provider EmailProvider
	Label    string
}

// EmailProviderLabels returns the provider labels in the order the selector
// shows them.
func EmailProviderLabels() []ProviderLabel {
	return []ProviderLabel{
		{Provider: EmailProviderNone, Label: "None"},
		{Provider: EmailProviderSMTP, Label: "SMTP"},
		{Provider: EmailProviderResend, Label: "Resend"},
	}
}

// IsTransactionalEmailsEnabled reports whether the instance has an email
// provider, so transactional email can go out.
func IsTransactionalEmailsEnabled(ctx context.Context) (bool, error) {
	settings, err := models.InstanceSettingsFor(ctx)
	if err != nil {
		return false, fmt.Errorf("load the instance settings: %w", err)
	}

	return EnabledEmailProvider(settings.ResendEnabled, settings.SmtpEnabled) != EmailProviderNone, nil
}

// MailSettings are the sender fields an email is sent from. They come from the
// instance settings or from a team's own email settings.
type MailSettings struct {
	ResendEnabled           bool
	ResendFromAddress       string
	ResendFromName          string
	SmtpFromAddress         string
	SmtpFromName            string
	NotificationFromAddress string
	NotificationFromName    string
}

// InstanceMailSettings reads the sender fields of the instance settings.
func InstanceMailSettings(settings *models.InstanceSettings) MailSettings {
	return MailSettings{
		ResendEnabled:           settings.ResendEnabled,
		ResendFromAddress:       n01CryptString(settings.ResendFromAddress),
		ResendFromName:          n01CryptString(settings.ResendFromName),
		SmtpFromAddress:         n01CryptString(settings.SmtpFromAddress),
		SmtpFromName:            n01CryptString(settings.SmtpFromName),
		NotificationFromAddress: n01CryptString(settings.NotificationFromAddress),
		NotificationFromName:    n01CryptString(settings.NotificationFromName),
	}
}

// TeamMailSettings reads the sender fields of a team's email settings.
func TeamMailSettings(settings *models.EmailNotificationSettings) MailSettings {
	return MailSettings{
		ResendEnabled:     settings.ResendEnabled,
		ResendFromAddress: n01CryptString(settings.ResendFromAddress),
		ResendFromName:    n01CryptString(settings.ResendFromName),
		SmtpFromAddress:   n01CryptString(settings.SmtpFromAddress),
		SmtpFromName:      n01CryptString(settings.SmtpFromName),
	}
}

// MailIdentity is the sender name and address of an email.
type MailIdentity struct {
	Address string
	Name    string
}

// String formats the identity as a mail header, quoting the name when it holds
// characters a header does not allow bare.
func (i MailIdentity) String() string {
	return (&mail.Address{Name: i.Name, Address: i.Address}).String()
}

// MailIdentityFrom resolves the sender of an email. As a notification, the
// optional notification sender of the instance settings replaces the default
// sender, so alerts do not share its reputation. Each provider falls back to
// the SMTP sender when it has none of its own, as PHP does before the Resend
// sender fields existed.
func MailIdentityFrom(settings MailSettings, asNotification bool) (MailIdentity, error) {
	identity := MailIdentity{}

	if asNotification {
		if address := settings.NotificationFromAddress; strings.TrimSpace(address) != "" {
			identity.Address = address
			identity.Name = strings.TrimSpace(settings.NotificationFromName)
		}
	}

	if identity.Address == "" {
		identity.Address = settings.n01ProviderAddress()
		if identity.Address == "" {
			return MailIdentity{}, ErrNoEmailSender
		}
	}

	if identity.Name == "" {
		identity.Name = settings.n01ProviderName()
	}
	if identity.Name == "" {
		identity.Name = "Coolify"
	}

	return identity, nil
}

// n01ProviderAddress is the sender address of the provider that is on.
func (s MailSettings) n01ProviderAddress() string {
	if s.ResendEnabled {
		if value := strings.TrimSpace(s.ResendFromAddress); value != "" {
			return value
		}
	}

	return strings.TrimSpace(s.SmtpFromAddress)
}

// n01ProviderName is the sender name of the provider that is on.
func (s MailSettings) n01ProviderName() string {
	if s.ResendEnabled {
		if value := strings.TrimSpace(s.ResendFromName); value != "" {
			return value
		}
	}

	return strings.TrimSpace(s.SmtpFromName)
}

// n01CryptString reads the plain value of an optional encrypted column.
func n01CryptString(value *crypt.Encrypted[string]) string {
	if value == nil {
		return ""
	}

	return value.Value
}
