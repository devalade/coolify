package notificationsettings

import "slices"

// u21Event is one event a channel can notify about.
type u21Event struct {
	Key    string `json:"key"`
	Label  string `json:"label"`
	Helper string `json:"helper,omitempty"`
}

// u21EventGroup is a titled group of events, as the event grid shows them.
type u21EventGroup struct {
	Group  string     `json:"group"`
	Events []u21Event `json:"events"`
}

// u21EventGroups are the events of every channel, grouped as
// components/notification/event-grid.blade.php lists them.
var u21EventGroups = []u21EventGroup{
	{Group: "Deployments", Events: []u21Event{
		{Key: "deployment_success", Label: "Deployment success"},
		{Key: "deployment_failure", Label: "Deployment failure"},
	}},
	{Group: "Resources", Events: []u21Event{
		{Key: "status_change", Label: "Resource status changes", Helper: "Notify when a resource stops unexpectedly (for example a crash) or Coolify automatically restarts it. Stops from Coolify send no notification."},
		{Key: "restart_limit_reached", Label: "Restart limit reached", Helper: "Notify when a resource is stopped after reaching its restart limit."},
		{Key: "image_vulnerabilities", Label: "Image vulnerabilities", Helper: "A daily summary of new vulnerabilities with a fix, and an alert for known exploited ones."},
	}},
	{Group: "Backups", Events: []u21Event{
		{Key: "backup_success", Label: "Backup success"},
		{Key: "backup_failure", Label: "Backup failure"},
	}},
	{Group: "Scheduled tasks", Events: []u21Event{
		{Key: "scheduled_task_success", Label: "Scheduled task success"},
		{Key: "scheduled_task_failure", Label: "Scheduled task failure"},
	}},
	{Group: "Servers", Events: []u21Event{
		{Key: "docker_cleanup_success", Label: "Docker cleanup success"},
		{Key: "docker_cleanup_failure", Label: "Docker cleanup failure"},
		{Key: "server_disk_usage", Label: "Disk usage warning"},
		{Key: "server_reachable", Label: "Server reachable"},
		{Key: "server_unreachable", Label: "Server unreachable"},
		{Key: "server_patch", Label: "Server patching"},
		{Key: "traefik_outdated", Label: "Traefik proxy outdated"},
	}},
}

// u21CommitDetails is the one extra switch of the email channel: the commit
// details in deployment emails.
const u21CommitDetails = "deployment_commit_details"

// u21EventKeys lists every event key of u21EventGroups.
func u21EventKeys() []string {
	keys := make([]string, 0, 16)
	for _, group := range u21EventGroups {
		for _, event := range group.Events {
			keys = append(keys, event.Key)
		}
	}

	return keys
}

// u21EventAllowed reports whether a channel has the event switch. The PHP
// toggleEvent() answers 404 for anything else.
func u21EventAllowed(channel, event string) bool {
	if channel == "email" && event == u21CommitDetails {
		return true
	}

	return slices.Contains(u21EventKeys(), event)
}

// u21Kind says how a form field is stored and shown.
type u21Kind int

const (
	// u21Secret is an encrypted value the page never shows: a bot token, a
	// webhook address, a key.
	u21SecretField u21Kind = iota
	// u21WebhookField is a secret that is also a webhook address, so a new
	// value passes the SafeWebhookUrl rule.
	u21WebhookField
)

// u21Field describes one credential of a channel.
type u21FieldSpec struct {
	key     string
	column  string
	goField string
	label   string
	helper  string
	kind    u21Kind
	// required is the PHP required_if rule: the channel cannot be on without it.
	required bool
}

// u21Spec describes one channel of the generic settings page.
type u21Spec struct {
	key         string
	label       string
	description string
	// enabledColumn and enabledField name the on switch.
	enabledColumn string
	enabledField  string
	fields        []u21FieldSpec
	// pingColumn is the Discord critical event mention switch.
	pingColumn string
	pingField  string
	// threads is Telegram's forum topic per event.
	threads bool
}

var u21Specs = map[string]u21Spec{
	"discord": {
		key: "discord", label: "Discord",
		description:   "Send team notifications to a Discord channel through an incoming webhook.",
		enabledColumn: "discord_enabled", enabledField: "DiscordEnabled",
		pingColumn: "discord_ping_enabled", pingField: "DiscordPingEnabled",
		fields: []u21FieldSpec{{
			key: "webhookUrl", column: "discord_webhook_url", goField: "DiscordWebhookURL",
			label: "Discord Webhook URL", helper: "Create an incoming webhook in your Discord server settings.",
			kind: u21WebhookField, required: true,
		}},
	},
	"slack": {
		key: "slack", label: "Slack",
		description:   "Send team notifications to Slack through an incoming webhook.",
		enabledColumn: "slack_enabled", enabledField: "SlackEnabled",
		fields: []u21FieldSpec{{
			key: "webhookUrl", column: "slack_webhook_url", goField: "SlackWebhookURL",
			label: "Slack Webhook URL", helper: "Create an incoming webhook in your Slack app settings.",
			kind: u21WebhookField, required: true,
		}},
	},
	"telegram": {
		key: "telegram", label: "Telegram",
		description:   "Deliver team notifications through a Telegram bot and chat.",
		enabledColumn: "telegram_enabled", enabledField: "TelegramEnabled",
		threads: true,
		fields: []u21FieldSpec{
			{
				key: "token", column: "telegram_token", goField: "TelegramToken",
				label: "Telegram Token", helper: "Create a bot with BotFather to obtain this token.",
				kind: u21SecretField, required: true,
			},
			{
				key: "chatId", column: "telegram_chat_id", goField: "TelegramChatID",
				label: "Telegram Chat ID", helper: "Add the bot to your chat, then enter that chat ID.",
				kind: u21SecretField, required: true,
			},
		},
	},
	"pushover": {
		key: "pushover", label: "Pushover",
		description:   "Deliver team alerts through your Pushover application.",
		enabledColumn: "pushover_enabled", enabledField: "PushoverEnabled",
		fields: []u21FieldSpec{
			{
				key: "userKey", column: "pushover_user_key", goField: "PushoverUserKey",
				label: "Pushover User Key", helper: "Find this in the Pushover dashboard.",
				kind: u21SecretField, required: true,
			},
			{
				key: "apiToken", column: "pushover_api_token", goField: "PushoverAPIToken",
				label: "Pushover API Token", helper: "Create an application in Pushover to generate this token.",
				kind: u21SecretField, required: true,
			},
		},
	},
	"webhook": {
		key: "webhook", label: "Webhook",
		description:   "Send JSON event payloads to your own HTTP endpoint.",
		enabledColumn: "webhook_enabled", enabledField: "WebhookEnabled",
		fields: []u21FieldSpec{{
			key: "url", column: "webhook_url", goField: "WebhookURL",
			label: "Webhook URL", helper: "Coolify sends POST requests to this HTTP or HTTPS endpoint.",
			kind: u21WebhookField, required: true,
		}},
	},
}

// u21Threads is the column of an event's Telegram forum topic.
func u21ThreadColumn(event string) string {
	return "telegram_notifications_" + event + "_thread_id"
}

// u21ThreadField is the Go field of an event's Telegram forum topic.
func u21ThreadField(event string) string {
	return "TelegramNotifications" + u21Pascal(event) + "ThreadID"
}
