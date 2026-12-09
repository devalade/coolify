// Package instanceemail serves the instance-wide email settings of the REST
// API.
package instanceemail

import (
	"context"
	"net/http"
	"regexp"

	"go.laravel.com/db"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/internal/apiresponse"
	"app/internal/audit"
	"app/middleware"
	"app/models"
)

// a16Fields are the columns that the endpoint shows and accepts, as
// InstanceEmailSettingsController::FIELDS lists them.
var a16Fields = []string{
	"smtp_enabled", "smtp_from_address", "smtp_from_name",
	"notification_from_address", "notification_from_name", "smtp_host",
	"smtp_port", "smtp_encryption", "smtp_username", "smtp_password",
	"smtp_timeout", "smtp_ehlo_domain", "resend_enabled", "resend_api_key",
	"resend_from_address", "resend_from_name",
}

var a16HostnamePattern = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9.-]*[a-zA-Z0-9])?$`)

// Show answers GET /settings/email.
func Show(r *web.Request) *web.Response {
	settings, failure := a16Settings(r)
	if failure != nil {
		return failure
	}
	flags, _ := middleware.SensitiveFlagsFrom(r.Context())

	return web.JSON(a16Body(settings, flags.CanReadSensitive))
}

// Update answers PATCH /settings/email.
func Update(r *web.Request) *web.Response {
	settings, failure := a16Settings(r)
	if failure != nil {
		return failure
	}

	form, invalid := apiresponse.A16Validate[updateSettings](r, nil)
	if invalid != nil {
		return invalid
	}

	values := form.a16Values()
	if len(values) > 0 {
		if err := settings.Update(r, values); err != nil {
			return web.Fail(err)
		}
	}

	audit.LogRequest(r, "api.settings.email.updated", map[string]any{
		"changed_fields": a16Keys(values),
	}, "")

	flags, _ := middleware.SensitiveFlagsFrom(r.Context())

	return web.JSON(a16Body(settings, flags.CanReadSensitive))
}

// a16Settings loads the instance settings for a request whose token belongs to
// the root team and whose user administers it.
func a16Settings(r *web.Request) (*models.InstanceSettings, *web.Response) {
	teamID, ok := middleware.A16TeamID(r)
	if !ok {
		return nil, web.Fail(&web.Error{Status: http.StatusUnauthorized, Message: "Unauthenticated."})
	}
	if teamID != 0 {
		return nil, web.JSON(map[string]any{
			"message": "Instance email settings require a root-team API token.",
		}).WithStatus(http.StatusForbidden)
	}

	user := models.CurrentUser(r.Context())
	if user == nil {
		return nil, web.Fail(&web.Error{Status: http.StatusUnauthorized, Message: "Unauthenticated."})
	}
	admin, err := user.IsAdminOfTeam(r.Context(), models.RootTeamID)
	if err != nil {
		return nil, web.Fail(err)
	}
	if !admin {
		return nil, web.JSON(map[string]any{
			"message": "You are not authorized to perform this action.",
			"error":   "Unauthorized",
		}).WithStatus(http.StatusForbidden)
	}
	settings, err := models.InstanceSettingsFor(r)
	if err != nil {
		return nil, web.Fail(err)
	}

	return settings, nil
}

// a16Body keeps only the fields the endpoint shows, with the encrypted ones
// only for a token that may read sensitive data.
func a16Body(settings *models.InstanceSettings, revealSecrets bool) map[string]any {
	columns := apiresponse.A16Columns(*settings, revealSecrets)
	body := make(map[string]any, len(a16Fields))
	for _, field := range a16Fields {
		if value, present := columns[field]; present {
			body[field] = value
		}
	}

	return body
}

// updateSettings is a partial update: an absent field keeps its value.
type updateSettings struct {
	SmtpEnabled             validation.Sometimes[bool]    `json:"smtp_enabled"`
	SmtpFromAddress         validation.Sometimes[*string] `json:"smtp_from_address"`
	SmtpFromName            validation.Sometimes[*string] `json:"smtp_from_name"`
	NotificationFromAddress validation.Sometimes[*string] `json:"notification_from_address"`
	NotificationFromName    validation.Sometimes[*string] `json:"notification_from_name"`
	SmtpHost                validation.Sometimes[*string] `json:"smtp_host"`
	SmtpPort                validation.Sometimes[int32]   `json:"smtp_port"`
	SmtpEncryption          validation.Sometimes[*string] `json:"smtp_encryption"`
	SmtpUsername            validation.Sometimes[*string] `json:"smtp_username"`
	SmtpPassword            validation.Sometimes[*string] `json:"smtp_password"`
	SmtpTimeout             validation.Sometimes[int32]   `json:"smtp_timeout"`
	SmtpEhloDomain          validation.Sometimes[*string] `json:"smtp_ehlo_domain"`
	ResendEnabled           validation.Sometimes[bool]    `json:"resend_enabled"`
	ResendAPIKey            validation.Sometimes[*string] `json:"resend_api_key"`
	ResendFromAddress       validation.Sometimes[*string] `json:"resend_from_address"`
	ResendFromName          validation.Sometimes[*string] `json:"resend_from_name"`
}

func (f *updateSettings) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.SmtpFromAddress, rule.Email),
		rule.Field(&f.SmtpFromName, rule.Max(255)),
		rule.Field(&f.NotificationFromAddress, rule.Email),
		rule.Field(&f.NotificationFromName, rule.Max(255)),
		rule.Field(&f.SmtpHost, rule.Max(255)),
		rule.Field(&f.SmtpPort, rule.Min(1), rule.Max(65535)),
		rule.Field(&f.SmtpEncryption, rule.In("starttls", "tls", "none")),
		rule.Field(&f.SmtpUsername, rule.Max(255)),
		rule.Field(&f.SmtpPassword, rule.Max(255)),
		rule.Field(&f.SmtpTimeout, rule.Min(0)),
		rule.Field(&f.SmtpEhloDomain, a16Hostname),
		rule.Field(&f.ResendAPIKey, rule.Max(255)),
		rule.Field(&f.ResendFromAddress, rule.Email),
		rule.Field(&f.ResendFromName, rule.Max(255)),
	)
}

func (f *updateSettings) a16Values() db.Values {
	values := db.Values{}
	if value, present := f.SmtpEnabled.Get(); present {
		values["smtp_enabled"] = value
	}
	if value, present := f.SmtpFromAddress.Get(); present {
		values["smtp_from_address"] = a16Text(value)
	}
	if value, present := f.SmtpFromName.Get(); present {
		values["smtp_from_name"] = a16Text(value)
	}
	if value, present := f.NotificationFromAddress.Get(); present {
		values["notification_from_address"] = a16Text(value)
	}
	if value, present := f.NotificationFromName.Get(); present {
		values["notification_from_name"] = a16Text(value)
	}
	if value, present := f.SmtpHost.Get(); present {
		values["smtp_host"] = a16Text(value)
	}
	if value, present := f.SmtpPort.Get(); present {
		values["smtp_port"] = value
	}
	if value, present := f.SmtpEncryption.Get(); present {
		values["smtp_encryption"] = a16Text(value)
	}
	if value, present := f.SmtpUsername.Get(); present {
		values["smtp_username"] = a16Text(value)
	}
	if value, present := f.SmtpPassword.Get(); present {
		values["smtp_password"] = a16Text(value)
	}
	if value, present := f.SmtpTimeout.Get(); present {
		values["smtp_timeout"] = value
	}
	if value, present := f.SmtpEhloDomain.Get(); present {
		values["smtp_ehlo_domain"] = a16Text(value)
	}
	if value, present := f.ResendEnabled.Get(); present {
		values["resend_enabled"] = value
	}
	if value, present := f.ResendAPIKey.Get(); present {
		values["resend_api_key"] = a16Text(value)
	}
	if value, present := f.ResendFromAddress.Get(); present {
		values["resend_from_address"] = a16Text(value)
	}
	if value, present := f.ResendFromName.Get(); present {
		values["resend_from_name"] = a16Text(value)
	}

	return values
}

// a16Text keeps a nullable text column as a plain string or NULL.
func a16Text(value *string) any {
	if value == nil {
		return nil
	}

	return *value
}

func a16Keys(values db.Values) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}

	return keys
}

var a16Hostname = rule.Func(func(_ context.Context, field validation.Field) error {
	value := field.String()
	if len(value) > 253 || !a16HostnamePattern.MatchString(value) {
		return field.Fail("The smtp ehlo domain contains invalid characters. Only letters (a-z, A-Z), numbers (0-9), hyphens (-), and dots (.) are allowed.")
	}

	return nil
})
