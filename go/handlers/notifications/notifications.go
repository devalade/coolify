// Package notifications serves the notification settings of the REST API, one
// channel at a time.
package notifications

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"app/internal/apiresponse"
	"app/internal/audit"
	"app/middleware"
	"app/models"
)

// a16Events are the events that every channel can notify about, as the PHP
// controllers list them.
var a16Events = []string{
	"deployment_success",
	"deployment_failure",
	"status_change",
	"restart_limit_reached",
	"backup_success",
	"backup_failure",
	"scheduled_task_success",
	"scheduled_task_failure",
	"docker_cleanup_success",
	"docker_cleanup_failure",
	"server_disk_usage",
	"server_reachable",
	"server_unreachable",
	"server_patch",
	"traefik_outdated",
	"image_vulnerabilities",
}

// a16Channel is what one notification channel accepts.
type a16Channel struct {
	fillable []string
	rules    map[string]a16Rule
}

// a16Rule is one validation rule of a settings field.
type a16Rule struct {
	kind      string
	maxLength int
	minValue  int
	maxValue  int
	choices   []string
	nullable  bool
}

const (
	a16Bool     = "boolean"
	a16Text     = "string"
	a16Email    = "email"
	a16Number   = "integer"
	a16URL      = "url"
	a16Choice   = "in"
	a16Hostname = "hostname"
)

var a16Channels = map[string]a16Channel{
	"email":    a16EmailChannel(),
	"discord":  a16DiscordChannel(),
	"slack":    a16SlackChannel(),
	"telegram": a16TelegramChannel(),
	"pushover": a16PushoverChannel(),
	"webhook":  a16WebhookChannel(),
}

// Email answers GET /notifications/email.
func Email(r *web.Request) *web.Response { return a16Show(r, "email") }

// UpdateEmail answers PATCH /notifications/email.
func UpdateEmail(r *web.Request) *web.Response { return a16Update(r, "email") }

// Discord answers GET /notifications/discord.
func Discord(r *web.Request) *web.Response { return a16Show(r, "discord") }

// UpdateDiscord answers PATCH /notifications/discord.
func UpdateDiscord(r *web.Request) *web.Response { return a16Update(r, "discord") }

// Slack answers GET /notifications/slack.
func Slack(r *web.Request) *web.Response { return a16Show(r, "slack") }

// UpdateSlack answers PATCH /notifications/slack.
func UpdateSlack(r *web.Request) *web.Response { return a16Update(r, "slack") }

// Telegram answers GET /notifications/telegram.
func Telegram(r *web.Request) *web.Response { return a16Show(r, "telegram") }

// UpdateTelegram answers PATCH /notifications/telegram.
func UpdateTelegram(r *web.Request) *web.Response { return a16Update(r, "telegram") }

// Pushover answers GET /notifications/pushover.
func Pushover(r *web.Request) *web.Response { return a16Show(r, "pushover") }

// UpdatePushover answers PATCH /notifications/pushover.
func UpdatePushover(r *web.Request) *web.Response { return a16Update(r, "pushover") }

// Webhook answers GET /notifications/webhook.
func Webhook(r *web.Request) *web.Response { return a16Show(r, "webhook") }

// UpdateWebhook answers PATCH /notifications/webhook.
func UpdateWebhook(r *web.Request) *web.Response { return a16Update(r, "webhook") }

func a16Show(r *web.Request, name string) *web.Response {
	teamID, ok := middleware.A16TeamID(r)
	if !ok {
		return a16Unauthenticated()
	}
	if failure := a16RequireMember(r, teamID); failure != nil {
		return failure
	}

	settings, err := a16Resolve(r, name, teamID)
	if err != nil {
		return web.Fail(err)
	}
	flags, _ := middleware.SensitiveFlagsFrom(r.Context())

	return web.JSON(apiresponse.A16Columns(settings, flags.CanReadSensitive))
}

func a16Update(r *web.Request, name string) *web.Response {
	channel := a16Channels[name]
	teamID, ok := middleware.A16TeamID(r)
	if !ok {
		return a16Unauthenticated()
	}
	if failure := a16RequireAdmin(r, teamID); failure != nil {
		return failure
	}

	body, invalid := apiresponse.A16DecodeBody(r)
	if invalid != nil {
		return invalid
	}

	allowed := channel.fillable
	errs := a16ValidateBody(body, allowed, channel.rules)
	extra := a16ExtraFields(body, allowed)
	for _, key := range extra {
		errs.Add(key, "This field is not allowed.")
	}
	if len(errs) > 0 {
		return web.JSON(map[string]any{"message": "Validation failed.", "errors": errs}).WithStatus(http.StatusUnprocessableEntity)
	}

	settings, err := a16Resolve(r, name, teamID)
	if err != nil {
		return web.Fail(err)
	}

	values := db.Values{}
	changed := make([]string, 0, len(body))
	for _, key := range allowed {
		value, present := body[key]
		if !present {
			continue
		}
		values[key] = a16Value(value)
		changed = append(changed, key)
	}
	if err := a16Save(r, settings, values); err != nil {
		return web.Fail(err)
	}

	audit.LogRequest(r, "api.notifications."+name+".updated", map[string]any{
		"team_id":        teamID,
		"changed_fields": changed,
	}, "")

	flags, _ := middleware.SensitiveFlagsFrom(r.Context())

	return web.JSON(apiresponse.A16Columns(settings, flags.CanReadSensitive))
}

func a16Unauthenticated() *web.Response {
	return web.Fail(&web.Error{Status: http.StatusUnauthorized, Message: "Unauthenticated."})
}

func a16Unauthorized() *web.Response {
	return web.JSON(map[string]any{
		"message": "You are not authorized to perform this action.",
		"error":   "Unauthorized",
	}).WithStatus(http.StatusForbidden)
}

func a16RequireMember(r *web.Request, teamID int64) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return a16Unauthenticated()
	}
	role, err := user.RoleInTeam(r.Context(), teamID)
	if err != nil {
		return web.Fail(err)
	}
	if role == "" {
		return a16Unauthorized()
	}

	return nil
}

func a16RequireAdmin(r *web.Request, teamID int64) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return a16Unauthenticated()
	}
	admin, err := user.IsAdminOfTeam(r.Context(), teamID)
	if err != nil {
		return web.Fail(err)
	}
	if !admin {
		return a16Unauthorized()
	}

	return nil
}

// a16Resolve returns the settings row of the team, creating it with the column
// defaults when the team never saved this channel, as firstOrCreate does.
func a16Resolve(r *web.Request, name string, teamID int64) (any, error) {
	switch name {
	case "email":
		settings, _, err := model.FirstOrCreate[models.EmailNotificationSettings](r, db.Values{"team_id": teamID}, nil)
		return &settings, err
	case "discord":
		settings, _, err := model.FirstOrCreate[models.DiscordNotificationSettings](r, db.Values{"team_id": teamID}, nil)
		return &settings, err
	case "slack":
		settings, _, err := model.FirstOrCreate[models.SlackNotificationSettings](r, db.Values{"team_id": teamID}, nil)
		return &settings, err
	case "telegram":
		settings, _, err := model.FirstOrCreate[models.TelegramNotificationSettings](r, db.Values{"team_id": teamID}, nil)
		return &settings, err
	case "pushover":
		settings, _, err := model.FirstOrCreate[models.PushoverNotificationSettings](r, db.Values{"team_id": teamID}, nil)
		return &settings, err
	default:
		settings, _, err := model.FirstOrCreate[models.WebhookNotificationSettings](r, db.Values{"team_id": teamID}, nil)
		return &settings, err
	}
}

func a16Save(r *web.Request, settings any, values db.Values) error {
	switch typed := settings.(type) {
	case *models.EmailNotificationSettings:
		return model.Update(r, typed, values)
	case *models.DiscordNotificationSettings:
		return model.Update(r, typed, values)
	case *models.SlackNotificationSettings:
		return model.Update(r, typed, values)
	case *models.TelegramNotificationSettings:
		return model.Update(r, typed, values)
	case *models.PushoverNotificationSettings:
		return model.Update(r, typed, values)
	case *models.WebhookNotificationSettings:
		return model.Update(r, typed, values)
	}

	return fmt.Errorf("notifications: unknown settings %T", settings)
}

// a16Value turns a decoded JSON value into a column value.
func a16Value(value any) any {
	if number, ok := value.(json.Number); ok {
		if parsed, err := number.Int64(); err == nil {
			return parsed
		}

		return number.String()
	}

	return value
}

func a16ExtraFields(body map[string]any, allowed []string) []string {
	permitted := make(map[string]bool, len(allowed))
	for _, key := range allowed {
		permitted[key] = true
	}
	extra := make([]string, 0)
	for key := range body {
		if !permitted[key] {
			extra = append(extra, key)
		}
	}
	sort.Strings(extra)

	return extra
}

var a16EmailPattern = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)
var a16HostnamePattern = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9.-]*[a-zA-Z0-9])?$`)

// a16ValidateBody checks a channel body against the field rules, with the
// messages of the PHP validator.
func a16ValidateBody(body map[string]any, allowed []string, rules map[string]a16Rule) validation.Errors {
	errs := validation.Errors{}
	for _, key := range allowed {
		value, present := body[key]
		if !present {
			continue
		}
		rule, known := rules[key]
		if !known {
			continue
		}
		if value == nil {
			if !rule.nullable {
				errs.Add(key, a16Message(key, rule))
			}
			continue
		}
		if message := a16CheckValue(key, value, rule); message != "" {
			errs.Add(key, message)
		}
	}

	return errs
}

func a16CheckValue(key string, value any, rule a16Rule) string {
	label := strings.ReplaceAll(key, "_", " ")
	switch rule.kind {
	case a16Bool:
		if _, ok := value.(bool); !ok {
			return "The " + label + " field must be true or false."
		}
	case a16Text:
		text, ok := value.(string)
		if !ok {
			return "The " + label + " field must be a string."
		}
		if rule.maxLength > 0 && len([]rune(text)) > rule.maxLength {
			return fmt.Sprintf("The %s field may not be greater than %d characters.", label, rule.maxLength)
		}
	case a16Email:
		text, ok := value.(string)
		if !ok || !a16EmailPattern.MatchString(text) {
			return "The " + label + " field must be a valid email address."
		}
	case a16Number:
		number, ok := value.(json.Number)
		if !ok {
			return "The " + label + " field must be an integer."
		}
		parsed, err := number.Int64()
		if err != nil {
			return "The " + label + " field must be an integer."
		}
		if parsed < int64(rule.minValue) {
			return fmt.Sprintf("The %s field must be at least %d.", label, rule.minValue)
		}
		if rule.maxValue > 0 && parsed > int64(rule.maxValue) {
			return fmt.Sprintf("The %s field must not be greater than %d.", label, rule.maxValue)
		}
	case a16URL:
		text, ok := value.(string)
		parsed, err := url.Parse(text)
		if !ok || err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			return "The " + label + " field must be a valid URL."
		}
	case a16Choice:
		text, ok := value.(string)
		if !ok || !a16Contains(rule.choices, text) {
			return "The selected " + label + " is invalid."
		}
	case a16Hostname:
		text, ok := value.(string)
		if !ok || !a16HostnamePattern.MatchString(text) || len(text) > 253 {
			return "The " + label + " contains invalid characters. Only letters (a-z, A-Z), numbers (0-9), hyphens (-), and dots (.) are allowed."
		}
	}

	return ""
}

func a16Message(key string, rule a16Rule) string {
	label := strings.ReplaceAll(key, "_", " ")
	switch rule.kind {
	case a16Bool:
		return "The " + label + " field must be true or false."
	case a16Number:
		return "The " + label + " field must be an integer."
	case a16Email:
		return "The " + label + " field must be a valid email address."
	case a16URL:
		return "The " + label + " field must be a valid URL."
	case a16Choice:
		return "The selected " + label + " is invalid."
	case a16Hostname:
		return "The " + label + " contains invalid characters. Only letters (a-z, A-Z), numbers (0-9), hyphens (-), and dots (.) are allowed."
	}

	return "The " + label + " field must be a string."
}

func a16Contains(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}

	return false
}

func a16EmailChannel() a16Channel {
	channel := a16NewChannel("email", []string{
		"smtp_enabled", "smtp_from_address", "smtp_from_name", "smtp_recipients", "smtp_host",
		"smtp_port", "smtp_encryption", "smtp_username", "smtp_password", "smtp_timeout",
		"smtp_ehlo_domain", "resend_enabled", "resend_api_key", "resend_from_address",
		"resend_from_name", "use_instance_email_settings",
	})
	channel.rules["smtp_enabled"] = a16Rule{kind: a16Bool}
	channel.rules["smtp_from_address"] = a16Rule{kind: a16Email, nullable: true}
	channel.rules["smtp_from_name"] = a16Rule{kind: a16Text, maxLength: 255, nullable: true}
	channel.rules["smtp_recipients"] = a16Rule{kind: a16Text, maxLength: 1000, nullable: true}
	channel.rules["smtp_host"] = a16Rule{kind: a16Text, maxLength: 255, nullable: true}
	channel.rules["smtp_port"] = a16Rule{kind: a16Number, minValue: 1, maxValue: 65535, nullable: true}
	channel.rules["smtp_encryption"] = a16Rule{kind: a16Choice, choices: []string{"starttls", "tls", "none"}, nullable: true}
	channel.rules["smtp_username"] = a16Rule{kind: a16Text, maxLength: 255, nullable: true}
	channel.rules["smtp_password"] = a16Rule{kind: a16Text, maxLength: 255, nullable: true}
	channel.rules["smtp_timeout"] = a16Rule{kind: a16Number, minValue: 0, nullable: true}
	channel.rules["smtp_ehlo_domain"] = a16Rule{kind: a16Hostname, maxLength: 255, nullable: true}
	channel.rules["resend_enabled"] = a16Rule{kind: a16Bool}
	channel.rules["resend_api_key"] = a16Rule{kind: a16Text, maxLength: 255, nullable: true}
	channel.rules["resend_from_address"] = a16Rule{kind: a16Email, nullable: true}
	channel.rules["resend_from_name"] = a16Rule{kind: a16Text, maxLength: 255, nullable: true}
	channel.rules["use_instance_email_settings"] = a16Rule{kind: a16Bool}
	channel = a16AddEvent(channel, "deployment_commit_details_email_notifications")

	return channel
}

func a16DiscordChannel() a16Channel {
	channel := a16NewChannel("discord", []string{"discord_enabled", "discord_webhook_url"})
	channel.rules["discord_enabled"] = a16Rule{kind: a16Bool}
	channel.rules["discord_webhook_url"] = a16Rule{kind: a16URL, nullable: true}
	channel = a16AddEvent(channel, "discord_ping_enabled")

	return channel
}

func a16SlackChannel() a16Channel {
	channel := a16NewChannel("slack", []string{"slack_enabled", "slack_webhook_url"})
	channel.rules["slack_enabled"] = a16Rule{kind: a16Bool}
	channel.rules["slack_webhook_url"] = a16Rule{kind: a16URL, nullable: true}

	return channel
}

func a16TelegramChannel() a16Channel {
	channel := a16NewChannel("telegram", []string{"telegram_enabled", "telegram_token", "telegram_chat_id"})
	channel.rules["telegram_enabled"] = a16Rule{kind: a16Bool}
	channel.rules["telegram_token"] = a16Rule{kind: a16Text, maxLength: 255, nullable: true}
	channel.rules["telegram_chat_id"] = a16Rule{kind: a16Text, maxLength: 255, nullable: true}
	for _, event := range a16Events {
		name := "telegram_notifications_" + event + "_thread_id"
		channel.fillable = append(channel.fillable, name)
		channel.rules[name] = a16Rule{kind: a16Text, maxLength: 255, nullable: true}
	}

	return channel
}

func a16PushoverChannel() a16Channel {
	channel := a16NewChannel("pushover", []string{"pushover_enabled", "pushover_user_key", "pushover_api_token"})
	channel.rules["pushover_enabled"] = a16Rule{kind: a16Bool}
	channel.rules["pushover_user_key"] = a16Rule{kind: a16Text, maxLength: 255, nullable: true}
	channel.rules["pushover_api_token"] = a16Rule{kind: a16Text, maxLength: 255, nullable: true}

	return channel
}

func a16WebhookChannel() a16Channel {
	channel := a16NewChannel("webhook", []string{"webhook_enabled", "webhook_url"})
	channel.rules["webhook_enabled"] = a16Rule{kind: a16Bool}
	channel.rules["webhook_url"] = a16Rule{kind: a16URL, nullable: true}

	return channel
}

// a16NewChannel starts a channel with a boolean field for every event.
func a16NewChannel(name string, base []string) a16Channel {
	channel := a16Channel{fillable: base, rules: map[string]a16Rule{}}
	for _, event := range a16Events {
		channel = a16AddEvent(channel, event+"_"+name+"_notifications")
	}

	return channel
}

func a16AddEvent(channel a16Channel, field string) a16Channel {
	channel.fillable = append(channel.fillable, field)
	channel.rules[field] = a16Rule{kind: a16Bool}

	return channel
}
