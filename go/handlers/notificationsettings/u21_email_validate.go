package notificationsettings

import (
	"net/mail"
	"strconv"
	"strings"

	"go.laravel.com/validation"
	"go.laravel.com/web"

	transport "app/internal/mail"
	"app/models"
	"app/notifications"
)

// u21ValidateEmail applies the rules of the page: the format rules always, and
// the required fields of the provider that is selected.
func u21ValidateEmail(r *web.Request, row *models.EmailNotificationSettings, form *u21EmailRequest, provider string) validation.Errors {
	var invalid validation.Errors

	for field, value := range map[string]*string{
		"smtpFromAddress":   form.SmtpFromAddress,
		"resendFromAddress": form.ResendFromAddress,
	} {
		if text := strings.TrimSpace(u21Text(value)); text != "" && !u21ValidEmail(text) {
			invalid.Add(field, "Please enter a valid email address.")
		}
	}
	if len([]rune(u21Text(form.SmtpServerName))) > 255 {
		invalid.Add("smtpServerName", "The smtp server name may not be greater than 255 characters.")
	}
	if port := strings.TrimSpace(u21Text(form.SmtpPort)); port != "" {
		if number, err := strconv.Atoi(port); err != nil {
			invalid.Add("smtpPort", "SMTP Port must be a number.")
		} else if number < 1 || number > 65535 {
			invalid.Add("smtpPort", "The smtp port must be between 1 and 65535.")
		}
	}
	if timeout := strings.TrimSpace(u21Text(form.SmtpTimeout)); timeout != "" {
		if _, err := strconv.Atoi(timeout); err != nil {
			invalid.Add("smtpTimeout", "The smtp timeout must be a number.")
		}
	}
	switch u21Text(form.SmtpEncryption) {
	case "", "starttls", "tls", "none":
	default:
		invalid.Add("smtpEncryption", "The selected smtp encryption is invalid.")
	}
	if domain := strings.TrimSpace(u21Text(form.SmtpEhloDomain)); domain != "" {
		if message := u21HostnameError(domain); message != "" {
			invalid.Add("smtpEhloDomain", message)
		}
	}

	// A stored host is checked again at send time, so an unchanged host must
	// not block saving other fields.
	host := strings.TrimSpace(u21Text(form.SmtpHost))
	if host != "" && host != u21Secret(row.SmtpHost) {
		if message := notifications.U21CheckSMTPHost(r, host); message != "" {
			invalid.Add("smtpHost", message)
		}
	}

	switch provider {
	case "smtp":
		u21RequireSMTP(&invalid, row, form, host)
	case "resend":
		if u21Text(form.ResendAPIKey) == "" && u21Secret(row.ResendAPIKey) == "" {
			invalid.Add("resendApiKey", "Resend API Key is required.")
		}
		if strings.TrimSpace(u21Text(form.ResendFromAddress)) == "" {
			invalid.Add("resendFromAddress", "From Address is required.")
		}
		if strings.TrimSpace(u21Text(form.ResendFromName)) == "" {
			invalid.Add("resendFromName", "From Name is required.")
		}
	}

	return invalid
}

func u21RequireSMTP(invalid *validation.Errors, row *models.EmailNotificationSettings, form *u21EmailRequest, host string) {
	if strings.TrimSpace(u21Text(form.SmtpFromAddress)) == "" {
		invalid.Add("smtpFromAddress", "From Address is required.")
	}
	if strings.TrimSpace(u21Text(form.SmtpFromName)) == "" {
		invalid.Add("smtpFromName", "From Name is required.")
	}
	if host == "" {
		invalid.Add("smtpHost", "SMTP Host is required.")
	}
	if strings.TrimSpace(u21Text(form.SmtpPort)) == "" {
		invalid.Add("smtpPort", "SMTP Port is required.")
	}
	if u21Text(form.SmtpEncryption) == "" {
		invalid.Add("smtpEncryption", "Encryption type is required.")
	}

	requiresLogin := transport.RequiresLogin(host)
	username := strings.TrimSpace(u21Text(form.SmtpUsername))
	if requiresLogin && username == "" {
		invalid.Add("smtpUsername", "This provider needs a username.")
	}
	stored := u21Secret(row.SmtpPassword)
	if form.NewServer {
		stored = ""
	}
	if u21Text(form.SmtpPassword) == "" && stored == "" {
		switch {
		case requiresLogin:
			invalid.Add("smtpPassword", "This provider needs a password.")
		case username != "":
			invalid.Add("smtpPassword", "Enter the password for this username.")
		}
	}
}

func u21ValidEmail(value string) bool {
	address, err := mail.ParseAddress(value)

	return err == nil && address.Address == value && !strings.ContainsAny(value, " ,;<>")
}

// u21HostnameError is the ValidHostname rule: RFC 1123 labels, no shell
// metacharacters. It returns the message of the first failure.
func u21HostnameError(value string) string {
	const characters = "The smtp ehlo domain contains invalid characters. Only letters (a-z, A-Z), numbers (0-9), hyphens (-), and dots (.) are allowed."
	if len(value) > 253 {
		return "The smtp ehlo domain must not exceed 253 characters."
	}
	if strings.HasPrefix(value, ".") || strings.HasSuffix(value, ".") {
		return "The smtp ehlo domain cannot start or end with a dot."
	}
	if strings.Contains(value, "..") {
		return "The smtp ehlo domain cannot contain consecutive dots."
	}
	for label := range strings.SplitSeq(strings.ToLower(value), ".") {
		switch {
		case len(label) < 1 || len(label) > 63:
			return "The smtp ehlo domain contains an invalid label. Each segment must be 1-63 characters."
		case strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-"):
			return "The smtp ehlo domain contains an invalid label. Labels cannot start or end with a hyphen."
		}
		for _, char := range label {
			if (char < 'a' || char > 'z') && (char < '0' || char > '9') && char != '-' {
				return characters
			}
		}
	}

	return ""
}
