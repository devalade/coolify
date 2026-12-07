// Package mail holds the SMTP presets and the transports Coolify uses to send
// transactional email and notifications.
package mail

import "strings"

// Encryption modes of the SMTP settings.
const (
	EncryptionNone     = "none"
	EncryptionSTARTTLS = "starttls"
	EncryptionTLS      = "tls"
)

// Preset is the connection of a common email provider. A preset fills the host,
// port and encryption only; the user still enters the username and password.
type Preset struct {
	Key        string `json:"key"`
	Label      string `json:"label"`
	Host       string `json:"host"`
	Port       int    `json:"port"`
	Encryption string `json:"encryption"`
	Username   string `json:"username,omitempty"`
}

// PresetOption is one entry of the provider list the settings page shows.
type PresetOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// presets is the provider list in the order the selectors show it.
var presets = []Preset{
	{Key: "postshiba", Label: "PostShiba", Host: "smtp.postshiba.com", Port: 587, Encryption: EncryptionSTARTTLS},
	{Key: "amazon-ses", Label: "Amazon SES (us-east-1)", Host: "email-smtp.us-east-1.amazonaws.com", Port: 587, Encryption: EncryptionSTARTTLS},
	{Key: "brevo", Label: "Brevo", Host: "smtp-relay.brevo.com", Port: 587, Encryption: EncryptionSTARTTLS},
	{Key: "gmail", Label: "Gmail", Host: "smtp.gmail.com", Port: 587, Encryption: EncryptionSTARTTLS},
	{Key: "mailgun", Label: "Mailgun", Host: "smtp.mailgun.org", Port: 587, Encryption: EncryptionSTARTTLS},
	{Key: "mailjet", Label: "Mailjet", Host: "in-v3.mailjet.com", Port: 587, Encryption: EncryptionSTARTTLS},
	{Key: "microsoft-365", Label: "Microsoft 365", Host: "smtp.office365.com", Port: 587, Encryption: EncryptionSTARTTLS},
	{Key: "postmark", Label: "Postmark", Host: "smtp.postmarkapp.com", Port: 587, Encryption: EncryptionSTARTTLS},
	{Key: "proton-mail", Label: "Proton Mail", Host: "smtp.protonmail.ch", Port: 587, Encryption: EncryptionSTARTTLS},
	{Key: "resend", Label: "Resend", Host: "smtp.resend.com", Port: 465, Encryption: EncryptionTLS, Username: "resend"},
	{Key: "sendgrid", Label: "SendGrid", Host: "smtp.sendgrid.net", Port: 587, Encryption: EncryptionSTARTTLS, Username: "apikey"},
	{Key: "zoho", Label: "Zoho Mail", Host: "smtp.zoho.com", Port: 465, Encryption: EncryptionTLS},
}

// Presets returns every provider preset in display order.
func Presets() []Preset {
	return append([]Preset(nil), presets...)
}

// PresetByKey returns the preset with this key.
func PresetByKey(key string) (Preset, bool) {
	for _, preset := range presets {
		if preset.Key == key {
			return preset, true
		}
	}

	return Preset{}, false
}

// PresetOptions returns the preset list for the provider selector.
func PresetOptions() []PresetOption {
	options := make([]PresetOption, 0, len(presets))
	for _, preset := range presets {
		options = append(options, PresetOption{Value: preset.Key, Label: preset.Label})
	}

	return options
}

// RequiresLogin reports whether the host belongs to a preset provider. Every
// preset provider needs a username and password.
func RequiresLogin(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "" {
		return false
	}

	for _, preset := range presets {
		if preset.Host == host {
			return true
		}
	}

	return false
}
