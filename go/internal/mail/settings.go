package mail

import (
	"net"
	"strings"
)

// MailerOptions mirrors the Laravel mailer array that the configuration layer
// builds from the SMTP settings. A nil pointer means the key is absent.
type MailerOptions struct {
	Scheme     *string `json:"scheme"`
	Encryption *string `json:"encryption"`
	AutoTLS    string  `json:"auto_tls"`
}

// SMTPMailerOptions maps the settings to the scheme, encryption and auto_tls
// fields of the Laravel smtp mailer. "none" turns opportunistic TLS off, "tls"
// switches to smtps, and an unset value leaves the framework defaults.
func SMTPMailerOptions(cfg SMTPConfig) MailerOptions {
	switch encryptionMode(cfg) {
	case EncryptionNone:
		return MailerOptions{Scheme: stringPtr("smtp"), AutoTLS: "0"}
	case EncryptionSTARTTLS:
		return MailerOptions{Scheme: stringPtr("smtp")}
	case EncryptionTLS:
		return MailerOptions{Scheme: stringPtr("smtps"), Encryption: stringPtr("tls")}
	default:
		return MailerOptions{}
	}
}

// NormalizeHost returns the host to connect to and to verify the TLS
// certificate for: an IP address without brackets, or a lower-case host name
// without the trailing dot of a fully qualified name.
func NormalizeHost(host string) string {
	host = NormalizeIPAddress(host)
	if net.ParseIP(host) != nil {
		return host
	}

	host = strings.ToLower(host)

	return strings.TrimSuffix(host, ".")
}

// NormalizeIPAddress trims the value and the brackets around an IPv6 address,
// and writes the address in its canonical form. Other values come back trimmed.
func NormalizeIPAddress(value string) string {
	value = strings.TrimSpace(value)
	withoutBrackets := strings.Trim(value, "[]")

	if ip := net.ParseIP(withoutBrackets); ip != nil && ip.To4() == nil {
		return ip.String()
	}

	return value
}

// FormatHostForURL puts brackets around an IPv6 address so its colons are not
// read as a port. Other hosts stay as they are.
func FormatHostForURL(host string) string {
	normalized := NormalizeIPAddress(host)

	if ip := net.ParseIP(normalized); ip != nil && ip.To4() == nil {
		return "[" + normalized + "]"
	}

	return normalized
}

func encryptionMode(cfg SMTPConfig) string {
	return strings.ToLower(strings.TrimSpace(cfg.Encryption))
}

func implicitTLS(cfg SMTPConfig) bool {
	if encryptionMode(cfg) == EncryptionTLS {
		return true
	}

	return encryptionMode(cfg) == "" && cfg.Port == 465
}

func stringPtr(value string) *string {
	return &value
}
