package instancesettings

import (
	"context"
	"fmt"
	"net/mail"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"go.laravel.com/crypt"
	"go.laravel.com/inertia"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"app/internal/audit"
	transport "app/internal/mail"
	"app/internal/teamscope"
	"app/mails"
	"app/models"
	"app/notifications"
)

// u20EmailRequest is the whole email form. Passwords and keys are never sent
// to the page, so an empty value keeps the stored one.
type u20EmailRequest struct {
	EmailProvider           string  `json:"emailProvider"`
	Select                  bool    `json:"select"`
	NewServer               bool    `json:"newServer"`
	SmtpServerName          *string `json:"smtpServerName"`
	SmtpFromAddress         *string `json:"smtpFromAddress"`
	SmtpFromName            *string `json:"smtpFromName"`
	SmtpHost                *string `json:"smtpHost"`
	SmtpPort                *string `json:"smtpPort"`
	SmtpEncryption          *string `json:"smtpEncryption"`
	SmtpUsername            *string `json:"smtpUsername"`
	SmtpPassword            *string `json:"smtpPassword"`
	SmtpTimeout             *string `json:"smtpTimeout"`
	SmtpEhloDomain          *string `json:"smtpEhloDomain"`
	ResendAPIKey            *string `json:"resendApiKey"`
	ResendFromAddress       *string `json:"resendFromAddress"`
	ResendFromName          *string `json:"resendFromName"`
	NotificationFromAddress *string `json:"notificationFromAddress"`
	NotificationFromName    *string `json:"notificationFromName"`
}

// u20TestEmailAt remembers when each team last sent a test email: one test per
// team every ten seconds, as the PHP rate limiter allows.
var (
	u20TestEmailMutex sync.Mutex
	u20TestEmailAt    = map[int64]time.Time{}
)

// u20SendTestEmail delivers the test email. The tests replace it.
var u20SendTestEmail = func(ctx context.Context, team *models.Team, to string, usesNotificationSender bool) error {
	message, err := notifications.RenderEmail(ctx, mails.TestEmail{})
	if err != nil {
		return err
	}

	return notifications.SendTeamEmail(ctx, team, message, notifications.EmailOptions{
		Transactional:          true,
		Test:                   true,
		CustomEmail:            to,
		UsesNotificationSender: &usesNotificationSender,
	})
}

// U20Email answers GET /settings/email.
func U20Email(r *web.Request) *web.Response {
	page, failure := u20Load(r)
	if failure != nil {
		return failure
	}

	return u20RenderEmail(r, page)
}

func u20RenderEmail(r *web.Request, page *u20Page) *web.Response {
	settings := page.settings
	saved, err := u20SavedServers(r, settings)
	if err != nil {
		return web.Fail(err)
	}
	servers := []map[string]string{{"id": "active", "name": u20ServerName(settings)}}
	for _, server := range saved {
		servers = append(servers, map[string]string{"id": server.ID, "name": server.Name})
	}

	encryption := "starttls"
	if settings.SmtpEncryption != nil && *settings.SmtpEncryption != "" {
		encryption = *settings.SmtpEncryption
	}
	port := ""
	if settings.SmtpPort != nil {
		port = strconv.Itoa(int(*settings.SmtpPort))
	}
	timeout := ""
	if settings.SmtpTimeout != nil {
		timeout = strconv.Itoa(int(*settings.SmtpTimeout))
	}

	active := string(notifications.EnabledEmailProvider(settings.ResendEnabled, settings.SmtpEnabled))
	if active == "" {
		active = "none"
	}

	return inertia.Render("Settings/Email", inertia.Props{
		"activeProvider": active,
		"smtp": map[string]any{
			"serverName":      u20ServerName(settings),
			"fromAddress":     u20Secret(settings.SmtpFromAddress),
			"fromName":        u20Secret(settings.SmtpFromName),
			"host":            u20Secret(settings.SmtpHost),
			"port":            port,
			"encryption":      encryption,
			"username":        u20Secret(settings.SmtpUsername),
			"passwordSet":     u20Secret(settings.SmtpPassword) != "",
			"timeout":         timeout,
			"ehloDomain":      u20Text(settings.SmtpEhloDomain),
			"servers":         servers,
			"savedServers":    len(saved),
			"providerPresets": transport.Presets(),
		},
		"resend": map[string]any{
			"apiKeySet":   u20Secret(settings.ResendAPIKey) != "",
			"fromAddress": u20Secret(settings.ResendFromAddress),
			"fromName":    u20Secret(settings.ResendFromName),
		},
		"notification": map[string]any{
			"fromAddress": u20Secret(settings.NotificationFromAddress),
			"fromName":    u20Secret(settings.NotificationFromName),
		},
		"testEmailAddress": page.user.Email,
	})
}

// U20UpdateEmail answers PATCH /settings/email: the Save button, and the
// choice of a provider, which saves only when the provider is complete.
func U20UpdateEmail(r *web.Request) *web.Response {
	page, failure := u20Load(r)
	if failure != nil {
		return failure
	}
	form, err := r.Bind[u20EmailRequest]()
	if err != nil {
		return web.Fail(err)
	}
	settings := page.settings

	provider := form.EmailProvider
	if !slices.Contains([]string{"none", "smtp", "resend"}, provider) {
		return web.InvalidErrors(validation.Errors{{Field: "emailProvider", Messages: []string{"The selected email provider is invalid."}}})
	}

	if invalid := u20ValidateEmail(settings, &form, provider); len(invalid) > 0 {
		if form.Select {
			return web.Back()
		}

		return web.InvalidErrors(invalid)
	}

	change := newU20Change()
	change.bool("smtp_enabled", settings.SmtpEnabled, provider == "smtp")
	change.bool("resend_enabled", settings.ResendEnabled, provider == "resend")

	if form.NewServer {
		saved, err := u20SavedServers(r, settings)
		if err != nil {
			return web.Fail(err)
		}
		if kept, ok := u20ActiveServer(settings); ok && strings.TrimSpace(u20Text(kept.SmtpHost)) != "" {
			if err := u20StoreServers(r, change, append(saved, kept)); err != nil {
				return web.Fail(err)
			}
		}
	}
	change.text("smtp_server_name", settings.SmtpServerName, strings.TrimSpace(u20Text(form.SmtpServerName)))
	change.encryptedText("smtp_from_address", settings.SmtpFromAddress, u20Text(form.SmtpFromAddress))
	change.encryptedText("smtp_from_name", settings.SmtpFromName, u20Text(form.SmtpFromName))
	change.encryptedText("smtp_host", settings.SmtpHost, u20Text(form.SmtpHost))
	change.encryptedText("smtp_username", settings.SmtpUsername, u20Text(form.SmtpUsername))
	change.text("smtp_encryption", settings.SmtpEncryption, u20Text(form.SmtpEncryption))
	change.text("smtp_ehlo_domain", settings.SmtpEhloDomain, strings.TrimSpace(u20Text(form.SmtpEhloDomain)))
	u20PortChange(change, "smtp_port", settings.SmtpPort, u20Text(form.SmtpPort))
	u20PortChange(change, "smtp_timeout", settings.SmtpTimeout, u20Text(form.SmtpTimeout))
	if form.NewServer && u20Text(form.SmtpPassword) == "" && settings.SmtpPassword != nil {
		change.add("smtp_password", nil)
	} else {
		change.secret("smtp_password", settings.SmtpPassword, form.SmtpPassword)
	}

	change.secret("resend_api_key", settings.ResendAPIKey, form.ResendAPIKey)
	change.encryptedText("resend_from_address", settings.ResendFromAddress, u20Text(form.ResendFromAddress))
	change.encryptedText("resend_from_name", settings.ResendFromName, u20Text(form.ResendFromName))
	change.encryptedText("notification_from_address", settings.NotificationFromAddress, u20Text(form.NotificationFromAddress))
	change.encryptedText("notification_from_name", settings.NotificationFromName, u20Text(form.NotificationFromName))

	if err := u20SaveEmail(r, settings, change); err != nil {
		return web.Fail(err)
	}
	u20Toast(r, "success", "Transactional email settings updated.")

	return web.Back()
}

// U20SwitchSMTPServer answers POST /settings/email/servers/switch.
func U20SwitchSMTPServer(r *web.Request) *web.Response {
	page, failure := u20Load(r)
	if failure != nil {
		return failure
	}
	form, err := r.Bind[struct {
		ID string `json:"id"`
	}]()
	if err != nil {
		return web.Fail(err)
	}
	settings := page.settings

	saved, err := u20SavedServers(r, settings)
	if err != nil {
		return web.Fail(err)
	}
	index := slices.IndexFunc(saved, func(server models.SmtpServer) bool { return server.ID == form.ID })
	if index < 0 {
		u20Toast(r, "error", "This SMTP server does not exist anymore. Reload the page.")

		return web.Back()
	}
	target := saved[index]
	saved = slices.Delete(saved, index, index+1)
	if kept, ok := u20ActiveServer(settings); ok && strings.TrimSpace(u20Text(kept.SmtpHost)) != "" {
		saved = append(saved, kept)
	}

	change := newU20Change()
	if err := u20StoreServers(r, change, saved); err != nil {
		return web.Fail(err)
	}
	u20UseServer(change, target)
	if err := u20SaveEmail(r, settings, change); err != nil {
		return web.Fail(err)
	}
	u20Toast(r, "success", "Switched to SMTP server "+target.Name+".")

	return web.Back()
}

// U20RenameSMTPServer answers POST /settings/email/servers/rename.
func U20RenameSMTPServer(r *web.Request) *web.Response {
	page, failure := u20Load(r)
	if failure != nil {
		return failure
	}
	form, err := r.Bind[struct {
		Name string `json:"name"`
	}]()
	if err != nil {
		return web.Fail(err)
	}
	name := strings.TrimSpace(form.Name)
	switch {
	case name == "":
		return web.InvalidErrors(validation.Errors{{Field: "name", Messages: []string{"Server name is required."}}})
	case utf8.RuneCountInString(name) > 255:
		return web.InvalidErrors(validation.Errors{{Field: "name", Messages: []string{"The name may not be greater than 255 characters."}}})
	}

	change := newU20Change()
	change.add("smtp_server_name", name)
	if err := u20SaveEmail(r, page.settings, change); err != nil {
		return web.Fail(err)
	}
	u20Toast(r, "success", "SMTP server renamed.")

	return web.Back()
}

// U20DeleteSMTPServer answers DELETE /settings/email/servers: delete the
// server in use and use the next saved one.
func U20DeleteSMTPServer(r *web.Request) *web.Response {
	page, failure := u20Load(r)
	if failure != nil {
		return failure
	}
	settings := page.settings

	saved, err := u20SavedServers(r, settings)
	if err != nil {
		return web.Fail(err)
	}
	if len(saved) == 0 {
		u20Toast(r, "error", "This is the only SMTP server. To stop using SMTP, select another provider.")

		return web.Back()
	}
	name := u20ServerName(settings)
	change := newU20Change()
	if err := u20StoreServers(r, change, saved[1:]); err != nil {
		return web.Fail(err)
	}
	u20UseServer(change, saved[0])
	if err := u20SaveEmail(r, settings, change); err != nil {
		return web.Fail(err)
	}
	u20Toast(r, "success", "SMTP server "+name+" deleted. Now using "+saved[0].Name+".")

	return web.Back()
}

// U20SendTestEmail answers POST /settings/email/test. It sends with the saved
// settings, so save the sender first.
func U20SendTestEmail(r *web.Request) *web.Response {
	page, failure := u20Load(r)
	if failure != nil {
		return failure
	}
	form, err := r.Bind[struct {
		Email                  *string `json:"email"`
		UsesNotificationSender bool    `json:"usesNotificationSender"`
	}]()
	if err != nil {
		return web.Fail(err)
	}
	settings := page.settings

	var invalid validation.Errors
	recipient := strings.TrimSpace(u20Text(form.Email))
	if recipient == "" {
		invalid.Add("email", "Test email address is required.")
	} else if !u20ValidEmail(recipient) {
		invalid.Add("email", "Please enter a valid email address.")
	}
	if form.UsesNotificationSender && u20Secret(settings.NotificationFromAddress) == "" {
		invalid.Add("usesNotificationSender", "Notification from address is required to test the notification sender.")
	}
	if len(invalid) > 0 {
		return web.InvalidErrors(invalid)
	}
	if notifications.EnabledEmailProvider(settings.ResendEnabled, settings.SmtpEnabled) == notifications.EmailProviderNone {
		u20Toast(r, "error", "Save an email provider first.")

		return web.Back()
	}

	teamID, ok := teamscope.U006SessionTeamID(r)
	if !ok {
		return web.RedirectRoute("team.select")
	}
	team, err := teamscope.U006Team(r, teamID)
	if err != nil {
		return web.Fail(err)
	}
	if !u20AllowTestEmail(teamID) {
		u20Toast(r, "error", "Too many messages sent!")

		return web.Back()
	}
	if err := u20SendTestEmail(r, team, recipient, form.UsesNotificationSender); err != nil {
		u20Toast(r, "error", err.Error())

		return web.Back()
	}
	u20Toast(r, "success", "Test Email sent.")

	return web.Back()
}

func u20AllowTestEmail(teamID int64) bool {
	u20TestEmailMutex.Lock()
	defer u20TestEmailMutex.Unlock()

	if last, found := u20TestEmailAt[teamID]; found && time.Since(last) < 10*time.Second {
		return false
	}
	u20TestEmailAt[teamID] = time.Now()

	return true
}

// u20SaveEmail writes the collected columns and records the audit event of the
// email page.
func u20SaveEmail(r *web.Request, settings *models.InstanceSettings, change *u20Change) error {
	if len(change.values) == 0 {
		return nil
	}
	if err := settings.Update(r, change.values); err != nil {
		return fmt.Errorf("save the instance email settings: %w", err)
	}
	slices.Sort(change.fields)
	audit.LogRequest(r, "ui.settings.email.updated", map[string]any{
		"team_id":        nil,
		"resource":       "instance",
		"section":        "email",
		"changed_fields": change.fields,
	}, "")

	return nil
}

func u20PortChange(change *u20Change, column string, current *int32, next string) {
	next = strings.TrimSpace(next)
	if next == "" {
		if current != nil {
			change.add(column, nil)
		}

		return
	}
	number, err := strconv.Atoi(next)
	if err != nil {
		return
	}
	if current == nil || int(*current) != number {
		change.add(column, int32(number))
	}
}

// u20ValidateEmail applies the rules of the page: the format rules always, and
// the required fields of the provider that is selected.
func u20ValidateEmail(settings *models.InstanceSettings, form *u20EmailRequest, provider string) validation.Errors {
	var invalid validation.Errors

	for field, value := range map[string]*string{
		"smtpFromAddress":         form.SmtpFromAddress,
		"resendFromAddress":       form.ResendFromAddress,
		"notificationFromAddress": form.NotificationFromAddress,
	} {
		if text := u20Text(value); text != "" && !u20ValidEmail(text) {
			invalid.Add(field, "Please enter a valid email address.")
		}
	}
	if utf8.RuneCountInString(u20Text(form.NotificationFromName)) > 255 {
		invalid.Add("notificationFromName", "The notification from name may not be greater than 255 characters.")
	}
	if utf8.RuneCountInString(u20Text(form.SmtpServerName)) > 255 {
		invalid.Add("smtpServerName", "The smtp server name may not be greater than 255 characters.")
	}
	if port := strings.TrimSpace(u20Text(form.SmtpPort)); port != "" {
		if number, err := strconv.Atoi(port); err != nil {
			invalid.Add("smtpPort", "SMTP Port must be a number.")
		} else if number < 1 || number > 65535 {
			invalid.Add("smtpPort", "The smtp port must be between 1 and 65535.")
		}
	}
	if timeout := strings.TrimSpace(u20Text(form.SmtpTimeout)); timeout != "" {
		if _, err := strconv.Atoi(timeout); err != nil {
			invalid.Add("smtpTimeout", "The smtp timeout must be a number.")
		}
	}
	if encryption := u20Text(form.SmtpEncryption); encryption != "" && !slices.Contains([]string{"starttls", "tls", "none"}, encryption) {
		invalid.Add("smtpEncryption", "The selected smtp encryption is invalid.")
	}
	if domain := strings.TrimSpace(u20Text(form.SmtpEhloDomain)); domain != "" {
		if message := u20HostnameError(domain); message != "" {
			invalid.Add("smtpEhloDomain", message)
		}
	}

	switch provider {
	case "smtp":
		u20RequireSMTP(&invalid, settings, form)
	case "resend":
		if u20Text(form.ResendAPIKey) == "" && u20Secret(settings.ResendAPIKey) == "" {
			invalid.Add("resendApiKey", "Resend API Key is required.")
		}
		if u20Text(form.ResendFromAddress) == "" {
			invalid.Add("resendFromAddress", "From Address is required.")
		}
		if u20Text(form.ResendFromName) == "" {
			invalid.Add("resendFromName", "From Name is required.")
		}
	}

	return invalid
}

func u20RequireSMTP(invalid *validation.Errors, settings *models.InstanceSettings, form *u20EmailRequest) {
	if u20Text(form.SmtpFromAddress) == "" {
		invalid.Add("smtpFromAddress", "From Address is required.")
	}
	if u20Text(form.SmtpFromName) == "" {
		invalid.Add("smtpFromName", "From Name is required.")
	}
	host := u20Text(form.SmtpHost)
	if host == "" {
		invalid.Add("smtpHost", "SMTP Host is required.")
	}
	if strings.TrimSpace(u20Text(form.SmtpPort)) == "" {
		invalid.Add("smtpPort", "SMTP Port is required.")
	}
	if u20Text(form.SmtpEncryption) == "" {
		invalid.Add("smtpEncryption", "Encryption type is required.")
	}

	requiresLogin := transport.RequiresLogin(host)
	username := u20Text(form.SmtpUsername)
	if requiresLogin && username == "" {
		invalid.Add("smtpUsername", "This provider needs a username.")
	}
	storedPassword := u20Secret(settings.SmtpPassword)
	if form.NewServer {
		storedPassword = ""
	}
	if u20Text(form.SmtpPassword) == "" && storedPassword == "" {
		switch {
		case requiresLogin:
			invalid.Add("smtpPassword", "This provider needs a password.")
		case username != "":
			invalid.Add("smtpPassword", "Enter the password for this username.")
		}
	}
}

func u20ValidEmail(value string) bool {
	address, err := mail.ParseAddress(value)

	return err == nil && address.Address == value && !strings.ContainsAny(value, " ,;<>")
}

// u20HostnameError is the ValidHostname rule: RFC 1123 labels, no shell
// metacharacters. It returns the message of the first failure.
func u20HostnameError(value string) string {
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

func u20ServerName(settings *models.InstanceSettings) string {
	if u20Filled(settings.SmtpServerName) {
		return *settings.SmtpServerName
	}

	return models.DefaultSMTPServerName
}

// u20SavedServers decrypts the SMTP servers saved besides the one in use.
func u20SavedServers(ctx context.Context, settings *models.InstanceSettings) ([]models.SmtpServer, error) {
	if settings.SmtpServers == nil || *settings.SmtpServers == "" {
		return nil, nil
	}
	servers, err := crypt.Decrypt[[]models.SmtpServer](ctx, *settings.SmtpServers)
	if err != nil {
		return nil, fmt.Errorf("decrypt the saved SMTP servers: %w", err)
	}

	return servers, nil
}

func u20StoreServers(ctx context.Context, change *u20Change, servers []models.SmtpServer) error {
	if servers == nil {
		servers = []models.SmtpServer{}
	}
	payload, err := crypt.Encrypt(ctx, servers)
	if err != nil {
		return fmt.Errorf("encrypt the saved SMTP servers: %w", err)
	}
	change.add("smtp_servers", payload)

	return nil
}

// u20ActiveServer is the SMTP server in use, as the list of saved servers
// keeps it.
func u20ActiveServer(settings *models.InstanceSettings) (models.SmtpServer, bool) {
	text := func(value *crypt.Encrypted[string]) *string {
		if value == nil {
			return nil
		}
		plain := value.Value

		return &plain
	}

	return models.SmtpServer{
		ID:              u20NewID(),
		Name:            u20ServerName(settings),
		SmtpFromAddress: text(settings.SmtpFromAddress),
		SmtpFromName:    text(settings.SmtpFromName),
		SmtpHost:        text(settings.SmtpHost),
		SmtpPort:        settings.SmtpPort,
		SmtpEncryption:  settings.SmtpEncryption,
		SmtpUsername:    text(settings.SmtpUsername),
		SmtpPassword:    text(settings.SmtpPassword),
		SmtpTimeout:     settings.SmtpTimeout,
		SmtpEhloDomain:  settings.SmtpEhloDomain,
	}, true
}

// u20UseServer copies a saved server onto the smtp_* columns.
func u20UseServer(change *u20Change, server models.SmtpServer) {
	text := func(value *string) any {
		if value == nil {
			return nil
		}

		return *value
	}
	number := func(value *int32) any {
		if value == nil {
			return nil
		}

		return *value
	}
	change.add("smtp_server_name", server.Name)
	change.add("smtp_from_address", text(server.SmtpFromAddress))
	change.add("smtp_from_name", text(server.SmtpFromName))
	change.add("smtp_host", text(server.SmtpHost))
	change.add("smtp_port", number(server.SmtpPort))
	change.add("smtp_encryption", text(server.SmtpEncryption))
	change.add("smtp_username", text(server.SmtpUsername))
	change.add("smtp_password", text(server.SmtpPassword))
	change.add("smtp_timeout", number(server.SmtpTimeout))
	change.add("smtp_ehlo_domain", text(server.SmtpEhloDomain))
}
