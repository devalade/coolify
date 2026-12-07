package mail

import (
	"context"
	"errors"
	"time"
)

// ErrNoProvider is returned when neither SMTP nor Resend is enabled.
var ErrNoProvider = errors.New("mail: no email provider is enabled")

// Transport delivers one message.
type Transport interface {
	Send(ctx context.Context, msg Message) error
}

// Settings are the transport fields that instance or team email settings store.
// SMTPTimeout is in seconds, like the stored column.
type Settings struct {
	SMTPEnabled        bool
	SMTPHost           string
	SMTPPort           int
	SMTPEncryption     string
	SMTPUsername       string
	SMTPPassword       string
	SMTPTimeout        float64
	SMTPEHLODomain     string
	SMTPConnectAddress string
	ResendEnabled      bool
	ResendAPIKey       string
}

// NewTransport returns the enabled provider. Resend wins when both are on, as
// the configuration repository does.
func NewTransport(settings Settings) (Transport, error) {
	if settings.ResendEnabled {
		return NewResendTransport(ResendConfigFromSettings(settings))
	}

	if settings.SMTPEnabled {
		return NewSMTPTransport(SMTPConfigFromSettings(settings))
	}

	return nil, ErrNoProvider
}

// SMTPConfigFromSettings builds the SMTP connection of the stored settings.
func SMTPConfigFromSettings(settings Settings) SMTPConfig {
	return SMTPConfig{
		Host:           settings.SMTPHost,
		Port:           settings.SMTPPort,
		Encryption:     settings.SMTPEncryption,
		Username:       settings.SMTPUsername,
		Password:       settings.SMTPPassword,
		Timeout:        time.Duration(settings.SMTPTimeout * float64(time.Second)),
		LocalDomain:    settings.SMTPEHLODomain,
		ConnectAddress: settings.SMTPConnectAddress,
	}
}

// ResendConfigFromSettings builds the Resend API client of the stored settings.
func ResendConfigFromSettings(settings Settings) ResendConfig {
	return ResendConfig{APIKey: settings.ResendAPIKey}
}
