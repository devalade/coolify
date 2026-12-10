package notificationsettings

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"go.laravel.com/inertia"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	transport "app/internal/mail"
	"app/mails"
	"app/models"
	"app/notifications"
)

// u21EmailRequest is the whole email form. Passwords and keys are never sent to
// the page, so a blank value keeps the stored one.
type u21EmailRequest struct {
	Provider          string   `json:"provider"`
	Select            bool     `json:"select"`
	NewServer         bool     `json:"newServer"`
	SmtpServerName    *string  `json:"smtpServerName"`
	SmtpFromAddress   *string  `json:"smtpFromAddress"`
	SmtpFromName      *string  `json:"smtpFromName"`
	SmtpHost          *string  `json:"smtpHost"`
	SmtpPort          *string  `json:"smtpPort"`
	SmtpEncryption    *string  `json:"smtpEncryption"`
	SmtpUsername      *string  `json:"smtpUsername"`
	SmtpPassword      *string  `json:"smtpPassword"`
	SmtpTimeout       *string  `json:"smtpTimeout"`
	SmtpEhloDomain    *string  `json:"smtpEhloDomain"`
	ResendAPIKey      *string  `json:"resendApiKey"`
	ResendFromAddress *string  `json:"resendFromAddress"`
	ResendFromName    *string  `json:"resendFromName"`
	Clear             []string `json:"clear"`
}

// u21TestEmailAt remembers when each team last sent a test email: one test per
// team every ten seconds, as the PHP rate limiter allows.
var (
	u21TestEmailMutex sync.Mutex
	u21TestEmailAt    = map[int64]time.Time{}
)

// u21SendTestEmail delivers the test email through the team's own email
// settings. The tests replace it.
var u21SendTestEmail = func(ctx context.Context, team *models.Team, to string) error {
	message, err := notifications.RenderEmail(ctx, mails.TestEmail{})
	if err != nil {
		return err
	}

	return notifications.SendTeamEmail(ctx, team, message, notifications.EmailOptions{Test: true, CustomEmail: to})
}

// U21Hooks are the calls of the email page that leave the process. The tests
// swap them; the application never does.
type U21Hooks struct {
	SendTestEmail func(ctx context.Context, team *models.Team, to string) error
}

// U21UseHooks replaces the calls named in hooks, clears the test email limit,
// and returns the function that puts the real ones back.
func U21UseHooks(hooks U21Hooks) (restore func()) {
	old := u21SendTestEmail
	if hooks.SendTestEmail != nil {
		u21SendTestEmail = hooks.SendTestEmail
	}
	u21TestEmailMutex.Lock()
	u21TestEmailAt = map[int64]time.Time{}
	u21TestEmailMutex.Unlock()

	return func() { u21SendTestEmail = old }
}

// Email answers GET /notifications/email.
func Email(r *web.Request) *web.Response {
	page, failure := u21Load(r)
	if failure != nil {
		return failure
	}
	row, err := u21EmailRow(r, page)
	if err != nil {
		return web.Fail(err)
	}

	servers := []map[string]string{{"id": "active", "name": row.SmtpServerNameOrDefault()}}
	saved := row.SavedSmtpServers()
	for _, server := range saved {
		servers = append(servers, map[string]string{"id": server.ID, "name": server.Name})
	}
	encryption := "starttls"
	if row.SmtpEncryption != nil && *row.SmtpEncryption != "" {
		encryption = *row.SmtpEncryption
	}
	port, timeout := "", ""
	if row.SmtpPort != nil {
		port = strconv.Itoa(int(*row.SmtpPort))
	}
	if row.SmtpTimeout != nil {
		timeout = strconv.Itoa(int(*row.SmtpTimeout))
	}
	active := string(notifications.EnabledEmailProvider(row.ResendEnabled, row.SmtpEnabled))
	if active == "" {
		active = "none"
	}

	canSendTest := page.canUpdate
	sendTestReason := ""
	switch {
	case !canSendTest:
		sendTestReason = "Only admins can send a test email."
	case !row.IsEnabled():
		sendTestReason = "Save an email provider first."
	}

	groups := u21EventGroupsFor(row)

	return inertia.Render("Notifications/Email", inertia.Props{
		"canUpdate":           page.canUpdate,
		"cloud":               u21Cloud(),
		"useInstanceSettings": row.UseInstanceEmailSettings,
		"activeProvider":      active,
		"smtp": map[string]any{
			"serverName":      row.SmtpServerNameOrDefault(),
			"fromAddress":     u21Secret(row.SmtpFromAddress),
			"fromName":        u21Secret(row.SmtpFromName),
			"host":            u21Secret(row.SmtpHost),
			"port":            port,
			"encryption":      encryption,
			"username":        u21Secret(row.SmtpUsername),
			"passwordSet":     page.canUpdate && u21Secret(row.SmtpPassword) != "",
			"timeout":         timeout,
			"ehloDomain":      u21Text(row.SmtpEhloDomain),
			"servers":         servers,
			"savedServers":    len(saved),
			"providerPresets": transport.Presets(),
		},
		"resend": map[string]any{
			"apiKeySet":   page.canUpdate && u21Secret(row.ResendAPIKey) != "",
			"fromAddress": u21Secret(row.ResendFromAddress),
			"fromName":    u21Secret(row.ResendFromName),
		},
		"events":         groups,
		"commitDetails":  row.DeploymentCommitDetailsEmailNotifications,
		"testEmail":      page.user.Email,
		"sendTestReason": sendTestReason,
	})
}

func u21EmailRow(r *web.Request, page *u21Page) (*models.EmailNotificationSettings, error) {
	row, err := u21Row(r, "email", page.team.ID)
	if err != nil {
		return nil, err
	}
	typed, ok := row.(*models.EmailNotificationSettings)
	if !ok {
		return nil, errUnknownRow(row)
	}

	return typed, nil
}

// UpdateEmailService answers PATCH /notifications/email/service: the choice
// between the instance email settings and the team's own. As in PHP,
// the change also turns both team providers off.
func UpdateEmailService(r *web.Request) *web.Response {
	page, failure := u21LoadForUpdate(r)
	if failure != nil {
		return failure
	}
	form, err := r.Bind[struct {
		UseInstance bool `json:"useInstance"`
	}]()
	if err != nil {
		return web.Fail(err)
	}
	row, err := u21EmailRow(r, page)
	if err != nil {
		return web.Fail(err)
	}

	change := newU21Change()
	change.bool("use_instance_email_settings", row.UseInstanceEmailSettings, form.UseInstance)
	change.bool("smtp_enabled", row.SmtpEnabled, false)
	change.bool("resend_enabled", row.ResendEnabled, false)
	if err := u21Update(r, row, change.values); err != nil {
		return web.Fail(err)
	}
	u21AuditEmail(r, page, change)
	u21Toast(r, "success", "Email notifications settings updated.")

	return web.Back()
}

// UpdateEmail answers PATCH /notifications/email: the Save button, and the
// choice of a provider, which saves only when the provider is complete.
func UpdateEmail(r *web.Request) *web.Response {
	page, failure := u21LoadForUpdate(r)
	if failure != nil {
		return failure
	}
	form, err := r.Bind[u21EmailRequest]()
	if err != nil {
		return web.Fail(err)
	}
	row, err := u21EmailRow(r, page)
	if err != nil {
		return web.Fail(err)
	}

	provider := form.Provider
	if !slices.Contains([]string{"none", "smtp", "resend"}, provider) {
		return web.InvalidErrors(validation.Errors{{Field: "provider", Messages: []string{"The selected email provider is invalid."}}})
	}
	if row.UseInstanceEmailSettings {
		u21Toast(r, "error", "Switch to the team email settings first.")

		return web.Back()
	}

	if invalid := u21ValidateEmail(r, row, &form, provider); len(invalid) > 0 {
		if form.Select {
			return web.Back()
		}

		return web.InvalidErrors(invalid)
	}

	change := newU21Change()
	change.bool("smtp_enabled", row.SmtpEnabled, provider == "smtp")
	change.bool("resend_enabled", row.ResendEnabled, provider == "resend")

	clearPassword, clearKey := slices.Contains(form.Clear, "smtpPassword"), slices.Contains(form.Clear, "resendApiKey")
	if form.NewServer {
		kept := *row
		kept.KeepActiveSmtpServer()
		if len(kept.SavedSmtpServers()) != len(row.SavedSmtpServers()) {
			change.add("smtp_servers", kept.SavedSmtpServers())
		}
	}
	change.text("smtp_server_name", row.SmtpServerName, strings.TrimSpace(u21Text(form.SmtpServerName)))
	change.encrypted("smtp_from_address", row.SmtpFromAddress, u21Text(form.SmtpFromAddress))
	change.encrypted("smtp_from_name", row.SmtpFromName, u21Text(form.SmtpFromName))
	change.encrypted("smtp_host", row.SmtpHost, u21Text(form.SmtpHost))
	change.encrypted("smtp_username", row.SmtpUsername, u21Text(form.SmtpUsername))
	change.text("smtp_encryption", row.SmtpEncryption, u21Text(form.SmtpEncryption))
	change.text("smtp_ehlo_domain", row.SmtpEhloDomain, strings.TrimSpace(u21Text(form.SmtpEhloDomain)))
	u21NumberChange(change, "smtp_port", row.SmtpPort, u21Text(form.SmtpPort))
	u21NumberChange(change, "smtp_timeout", row.SmtpTimeout, u21Text(form.SmtpTimeout))
	if form.NewServer && u21Text(form.SmtpPassword) == "" && row.SmtpPassword != nil {
		change.add("smtp_password", nil)
	} else {
		change.secret("smtp_password", row.SmtpPassword, u21Text(form.SmtpPassword), clearPassword)
	}

	change.secret("resend_api_key", row.ResendAPIKey, u21Text(form.ResendAPIKey), clearKey)
	change.encrypted("resend_from_address", row.ResendFromAddress, u21Text(form.ResendFromAddress))
	change.encrypted("resend_from_name", row.ResendFromName, u21Text(form.ResendFromName))

	if err := u21Update(r, row, change.values); err != nil {
		return web.Fail(err)
	}
	u21AuditEmail(r, page, change)
	u21Toast(r, "success", "Email notifications settings updated.")

	return web.Back()
}

// u21AuditEmail records the changed column names, never the secrets.
func u21AuditEmail(r *web.Request, page *u21Page, change *u21Change) {
	change.audit(r, "ui.notifications.email.updated", page.team.ID, "smtp_password", "resend_api_key")
}

// SwitchSMTPServer answers POST /notifications/email/servers/switch.
func SwitchSMTPServer(r *web.Request) *web.Response {
	page, failure := u21LoadForUpdate(r)
	if failure != nil {
		return failure
	}
	form, err := r.Bind[struct {
		ID string `json:"id"`
	}]()
	if err != nil {
		return web.Fail(err)
	}
	row, err := u21EmailRow(r, page)
	if err != nil {
		return web.Fail(err)
	}

	next := *row
	if form.ID == "active" {
		return web.Back()
	}
	if !next.SwitchToSmtpServer(form.ID) {
		u21Toast(r, "error", "This SMTP server does not exist anymore. Reload the page.")

		return web.Back()
	}
	change := u21ServerChange(&next)
	if err := u21Update(r, row, change.values); err != nil {
		return web.Fail(err)
	}
	u21AuditEmail(r, page, change)
	u21Toast(r, "success", "Switched to SMTP server "+next.SmtpServerNameOrDefault()+".")

	return web.Back()
}

// RenameSMTPServer answers POST /notifications/email/servers/rename.
func RenameSMTPServer(r *web.Request) *web.Response {
	page, failure := u21LoadForUpdate(r)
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
	row, err := u21EmailRow(r, page)
	if err != nil {
		return web.Fail(err)
	}

	change := newU21Change()
	change.add("smtp_server_name", name)
	if err := u21Update(r, row, change.values); err != nil {
		return web.Fail(err)
	}
	u21AuditEmail(r, page, change)
	u21Toast(r, "success", "SMTP server renamed.")

	return web.Back()
}

// DeleteSMTPServer answers DELETE /notifications/email/servers: delete the
// server in use and use the next saved one.
func DeleteSMTPServer(r *web.Request) *web.Response {
	page, failure := u21LoadForUpdate(r)
	if failure != nil {
		return failure
	}
	row, err := u21EmailRow(r, page)
	if err != nil {
		return web.Fail(err)
	}

	name := row.SmtpServerNameOrDefault()
	next := *row
	if !next.DeleteActiveSmtpServer() {
		u21Toast(r, "error", "This is the only SMTP server. To stop using SMTP, select another provider.")

		return web.Back()
	}
	change := u21ServerChange(&next)
	if err := u21Update(r, row, change.values); err != nil {
		return web.Fail(err)
	}
	u21AuditEmail(r, page, change)
	u21Toast(r, "success", "SMTP server "+name+" deleted. Now using "+next.SmtpServerNameOrDefault()+".")

	return web.Back()
}

// u21ServerChange is every SMTP column of a row after a switch or delete.
func u21ServerChange(next *models.EmailNotificationSettings) *u21Change {
	servers := next.SavedSmtpServers()
	if servers == nil {
		servers = []models.SmtpServer{}
	}
	number := func(value *int32) any {
		if value == nil {
			return nil
		}

		return *value
	}
	text := func(value *string) any {
		if value == nil {
			return nil
		}

		return *value
	}

	change := newU21Change()
	change.add("smtp_servers", servers)
	change.add("smtp_server_name", text(next.SmtpServerName))
	change.add("smtp_from_address", u21PlainOrNil(next.SmtpFromAddress))
	change.add("smtp_from_name", u21PlainOrNil(next.SmtpFromName))
	change.add("smtp_host", u21PlainOrNil(next.SmtpHost))
	change.add("smtp_port", number(next.SmtpPort))
	change.add("smtp_encryption", text(next.SmtpEncryption))
	change.add("smtp_username", u21PlainOrNil(next.SmtpUsername))
	change.add("smtp_password", u21PlainOrNil(next.SmtpPassword))
	change.add("smtp_timeout", number(next.SmtpTimeout))
	change.add("smtp_ehlo_domain", text(next.SmtpEhloDomain))

	return change
}

// TestEmail answers POST /notifications/email/test. It sends with the saved
// settings, so save the provider first.
func TestEmail(r *web.Request) *web.Response {
	page, failure := u21LoadForTest(r)
	if failure != nil {
		return failure
	}
	form, err := r.Bind[struct {
		Email string `json:"email"`
	}]()
	if err != nil {
		return web.Fail(err)
	}
	recipient := strings.TrimSpace(form.Email)
	switch {
	case recipient == "":
		return web.InvalidErrors(validation.Errors{{Field: "email", Messages: []string{"Test email address is required."}}})
	case !u21ValidEmail(recipient):
		return web.InvalidErrors(validation.Errors{{Field: "email", Messages: []string{"Please enter a valid email address."}}})
	}
	row, err := u21EmailRow(r, page)
	if err != nil {
		return web.Fail(err)
	}
	if !row.IsEnabled() {
		u21Toast(r, "error", "Save an email provider first.")

		return web.Back()
	}
	if !u21AllowTestEmail(page.team.ID) {
		u21Toast(r, "error", "Too many messages sent!")

		return web.Back()
	}
	if err := u21SendTestEmail(r, page.team, recipient); err != nil {
		u21Toast(r, "error", err.Error())

		return web.Back()
	}
	u21Toast(r, "success", "Test Email sent.")

	return web.Back()
}

func u21AllowTestEmail(teamID int64) bool {
	u21TestEmailMutex.Lock()
	defer u21TestEmailMutex.Unlock()

	if last, found := u21TestEmailAt[teamID]; found && time.Since(last) < 10*time.Second {
		return false
	}
	u21TestEmailAt[teamID] = time.Now()

	return true
}

func u21NumberChange(change *u21Change, column string, current *int32, next string) {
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
