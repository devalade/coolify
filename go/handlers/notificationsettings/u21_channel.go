package notificationsettings

import (
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/models"
	"app/notifications"
)

// u21ThreadMaxLength is the longest forum topic id the page accepts.
const u21ThreadMaxLength = 255

// u21ChannelRequest is the form of a channel page. A blank credential keeps
// the stored one, because the page never receives it; a name in Clear removes
// it.
type u21ChannelRequest struct {
	Enabled *bool              `json:"enabled"`
	Values  map[string]*string `json:"values"`
	Clear   []string           `json:"clear"`
	Ping    *bool              `json:"ping"`
	Threads map[string]*string `json:"threads"`
}

// u21EventRequest sets one event switch.
type u21EventRequest struct {
	Enabled bool `json:"enabled"`
}

// Discord answers GET /notifications/discord.
func Discord(r *web.Request) *web.Response { return u21ShowChannel(r, "discord") }

// Slack answers GET /notifications/slack.
func Slack(r *web.Request) *web.Response { return u21ShowChannel(r, "slack") }

// Telegram answers GET /notifications/telegram.
func Telegram(r *web.Request) *web.Response { return u21ShowChannel(r, "telegram") }

// Pushover answers GET /notifications/pushover.
func Pushover(r *web.Request) *web.Response { return u21ShowChannel(r, "pushover") }

// Webhook answers GET /notifications/webhook.
func Webhook(r *web.Request) *web.Response { return u21ShowChannel(r, "webhook") }

// UpdateDiscord answers PATCH /notifications/discord.
func UpdateDiscord(r *web.Request) *web.Response { return u21UpdateChannel(r, "discord") }

// UpdateSlack answers PATCH /notifications/slack.
func UpdateSlack(r *web.Request) *web.Response { return u21UpdateChannel(r, "slack") }

// UpdateTelegram answers PATCH /notifications/telegram.
func UpdateTelegram(r *web.Request) *web.Response { return u21UpdateChannel(r, "telegram") }

// UpdatePushover answers PATCH /notifications/pushover.
func UpdatePushover(r *web.Request) *web.Response { return u21UpdateChannel(r, "pushover") }

// UpdateWebhook answers PATCH /notifications/webhook.
func UpdateWebhook(r *web.Request) *web.Response { return u21UpdateChannel(r, "webhook") }

// TestDiscord answers POST /notifications/discord/test.
func TestDiscord(r *web.Request) *web.Response { return u21SendTest(r, "discord") }

// TestSlack answers POST /notifications/slack/test.
func TestSlack(r *web.Request) *web.Response { return u21SendTest(r, "slack") }

// TestTelegram answers POST /notifications/telegram/test.
func TestTelegram(r *web.Request) *web.Response { return u21SendTest(r, "telegram") }

// TestPushover answers POST /notifications/pushover/test.
func TestPushover(r *web.Request) *web.Response { return u21SendTest(r, "pushover") }

// TestWebhook answers POST /notifications/webhook/test.
func TestWebhook(r *web.Request) *web.Response { return u21SendTest(r, "webhook") }

// ToggleDiscordEvent answers POST /notifications/discord/events/{event}.
func ToggleDiscordEvent(r *web.Request) *web.Response { return u21ToggleEvent(r, "discord") }

// ToggleSlackEvent answers POST /notifications/slack/events/{event}.
func ToggleSlackEvent(r *web.Request) *web.Response { return u21ToggleEvent(r, "slack") }

// ToggleTelegramEvent answers POST /notifications/telegram/events/{event}.
func ToggleTelegramEvent(r *web.Request) *web.Response { return u21ToggleEvent(r, "telegram") }

// TogglePushoverEvent answers POST /notifications/pushover/events/{event}.
func TogglePushoverEvent(r *web.Request) *web.Response { return u21ToggleEvent(r, "pushover") }

// ToggleWebhookEvent answers POST /notifications/webhook/events/{event}.
func ToggleWebhookEvent(r *web.Request) *web.Response { return u21ToggleEvent(r, "webhook") }

// ToggleEmailEvent answers POST /notifications/email/events/{event}.
func ToggleEmailEvent(r *web.Request) *web.Response { return u21ToggleEvent(r, "email") }

// u21EventGroupsFor adds the state of each event switch to the event groups.
func u21EventGroupsFor(row models.NotificationTypeSettings) []map[string]any {
	groups := make([]map[string]any, 0, len(u21EventGroups))
	for _, group := range u21EventGroups {
		events := make([]map[string]any, 0, len(group.Events))
		for _, event := range group.Events {
			events = append(events, map[string]any{
				"key":     event.Key,
				"label":   event.Label,
				"helper":  event.Helper,
				"enabled": row.NotificationTypeEnabled(event.Key),
			})
		}
		groups = append(groups, map[string]any{"group": group.Group, "events": events})
	}

	return groups
}

func u21ShowChannel(r *web.Request, channel string) *web.Response {
	page, failure := u21Load(r)
	if failure != nil {
		return failure
	}
	spec := u21Specs[channel]
	row, err := u21Row(r, channel, page.team.ID)
	if err != nil {
		return web.Fail(err)
	}
	typed, ok := row.(models.NotificationTypeSettings)
	if !ok {
		return web.Fail(errUnknownRow(row))
	}

	fields := make([]map[string]any, 0, len(spec.fields))
	for _, field := range spec.fields {
		fields = append(fields, map[string]any{
			"key":      field.key,
			"label":    field.label,
			"helper":   field.helper,
			"required": field.required,
			"set":      page.canUpdate && u21Field(row, field.goField) != "",
		})
	}

	props := inertia.Props{
		"channel": map[string]any{
			"key":         spec.key,
			"label":       spec.label,
			"description": spec.description,
			"enabled":     u21BoolField(row, spec.enabledField),
			"canUpdate":   page.canUpdate,
			"hasPing":     spec.pingColumn != "",
			"ping":        spec.pingField != "" && u21BoolField(row, spec.pingField),
		},
		"fields": fields,
		"events": u21EventGroupsFor(typed),
	}

	if spec.threads {
		threads := map[string]string{}
		if page.canUpdate {
			for _, key := range u21EventKeys() {
				threads[key] = u21Field(row, u21ThreadField(key))
			}
		}
		props["threads"] = threads
	}

	return inertia.Render("Notifications/Channel", props)
}

func u21UpdateChannel(r *web.Request, channel string) *web.Response {
	page, failure := u21LoadForUpdate(r)
	if failure != nil {
		return failure
	}
	spec := u21Specs[channel]
	form, err := r.Bind[u21ChannelRequest]()
	if err != nil {
		return web.Fail(err)
	}
	row, err := u21Row(r, channel, page.team.ID)
	if err != nil {
		return web.Fail(err)
	}

	enabledNow := u21BoolField(row, spec.enabledField)
	enabled := enabledNow
	if form.Enabled != nil {
		enabled = *form.Enabled
	}

	var invalid validation.Errors
	known := map[string]u21FieldSpec{}
	for _, field := range spec.fields {
		known[field.key] = field
	}
	for key := range form.Values {
		if _, ok := known[key]; !ok {
			invalid.Add(key, "This field is not allowed.")
		}
	}
	for _, key := range form.Clear {
		if _, ok := known[key]; !ok {
			invalid.Add(key, "This field is not allowed.")
		}
	}
	if form.Ping != nil && spec.pingColumn == "" {
		invalid.Add("ping", "This field is not allowed.")
	}
	if len(form.Threads) > 0 && !spec.threads {
		invalid.Add("threads", "This field is not allowed.")
	}
	for event, value := range form.Threads {
		switch {
		case !slices.Contains(u21EventKeys(), event):
			invalid.Add("threads."+event, "This field is not allowed.")
		case utf8.RuneCountInString(strings.TrimSpace(u21Text(value))) > u21ThreadMaxLength:
			invalid.Add("threads."+event, "The topic ID may not be greater than 255 characters.")
		}
	}

	change := newU21Change()
	for _, field := range spec.fields {
		typed := strings.TrimSpace(u21Text(form.Values[field.key]))
		cleared := slices.Contains(form.Clear, field.key)
		stored := u21Field(row, field.goField)

		effective := stored
		switch {
		case typed != "":
			effective = typed
		case cleared:
			effective = ""
		}
		if enabled && field.required && effective == "" {
			invalid.Add(field.key, field.label+" is required.")
		}
		if typed != "" && field.kind == u21WebhookField && typed != stored {
			if message := notifications.U21CheckWebhookURL(r, strings.ToLower(field.label), typed); message != "" {
				invalid.Add(field.key, message)
			}
		}

		switch {
		case typed != "" && typed != stored:
			change.add(field.column, typed)
		case typed == "" && cleared && stored != "":
			change.add(field.column, nil)
		}
	}
	if len(invalid) > 0 {
		return web.InvalidErrors(invalid)
	}

	change.bool(spec.enabledColumn, enabledNow, enabled)
	if form.Ping != nil {
		change.bool(spec.pingColumn, u21BoolField(row, spec.pingField), *form.Ping)
	}
	for event, rawValue := range form.Threads {
		value := strings.TrimSpace(u21Text(rawValue))
		if stored := u21Field(row, u21ThreadField(event)); stored != value {
			if value == "" {
				change.add(u21ThreadColumn(event), nil)
			} else {
				change.add(u21ThreadColumn(event), value)
			}
		}
	}

	if err := u21Update(r, row, change.values); err != nil {
		return web.Fail(err)
	}
	change.audit(r, "ui.notifications."+channel+".updated", page.team.ID)
	u21Toast(r, "success", "Settings saved.")

	return web.Back()
}

func u21ToggleEvent(r *web.Request, channel string) *web.Response {
	page, failure := u21LoadForUpdate(r)
	if failure != nil {
		return failure
	}
	event := r.PathValue("event")
	if !u21EventAllowed(channel, event) {
		return web.Abort(http.StatusNotFound)
	}
	form, err := r.Bind[u21EventRequest]()
	if err != nil {
		return web.Fail(err)
	}
	row, err := u21Row(r, channel, page.team.ID)
	if err != nil {
		return web.Fail(err)
	}
	typed, ok := row.(models.NotificationTypeSettings)
	if !ok {
		return web.Fail(errUnknownRow(row))
	}

	if typed.NotificationTypeEnabled(event) != form.Enabled {
		column := event + "_" + channel + "_notifications"
		if err := u21Update(r, row, db.Values{column: form.Enabled}); err != nil {
			return web.Fail(err)
		}
		audit.LogRequest(r, "ui.notifications."+channel+".updated", map[string]any{
			"team_id": page.team.ID, "changed_fields": []string{column},
		}, "")
	}
	u21Toast(r, "success", "Settings saved.")

	return web.Back()
}

// u21SendTest sends the test message of a channel with the saved settings.
func u21SendTest(r *web.Request, channel string) *web.Response {
	page, failure := u21LoadForTest(r)
	if failure != nil {
		return failure
	}
	spec := u21Specs[channel]
	row, err := u21Row(r, channel, page.team.ID)
	if err != nil {
		return web.Fail(err)
	}

	if channel == "telegram" {
		return u21SendTelegramTest(r, row)
	}

	if !u21BoolField(row, spec.enabledField) {
		u21Toast(r, "error", "Enable "+spec.label+" notifications first.")

		return web.Back()
	}
	route := notifications.U21TestRoute{
		APIToken: u21Field(row, "PushoverAPIToken"),
		UserKey:  u21Field(row, "PushoverUserKey"),
	}
	for _, field := range spec.fields {
		if field.kind == u21WebhookField {
			route.URL = u21Field(row, field.goField)
		}
	}
	if err := notifications.U21SendTest(r, channel, route); err != nil {
		u21Toast(r, "error", err.Error())

		return web.Back()
	}
	u21Toast(r, "success", "Test notification sent.")

	return web.Back()
}

// u21SendTelegramTest sends synchronously so the user sees the error from
// Telegram: a queued test always looks successful.
func u21SendTelegramTest(r *web.Request, row any) *web.Response {
	token, chatID := u21Field(row, "TelegramToken"), u21Field(row, "TelegramChatID")
	if token == "" || chatID == "" {
		u21Toast(r, "error", "Save the Telegram Token and Chat ID first.")

		return web.Back()
	}

	result, err := notifications.U21SendTelegramTest(r, token, chatID, u21Dev(r))
	if err != nil {
		u21Toast(r, "error", err.Error())

		return web.Back()
	}
	if result.Rejected() {
		reason := result.Description
		switch {
		case result.Status == 401 || result.Status == 404:
			reason = "The Bot API token is not valid. Copy it again from @BotFather."
		case reason == "":
			reason = "HTTP " + itoa(result.Status)
		}
		u21Toast(r, "error", "Telegram rejected the test notification. "+reason)

		return web.Back()
	}
	u21Toast(r, "success", "Test notification sent.")

	return web.Back()
}
