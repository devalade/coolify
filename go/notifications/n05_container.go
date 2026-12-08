package notifications

import (
	"go.laravel.com/mail"
	"go.laravel.com/notification"

	"app/models"
)

// ContainerRestarted tells a team that a container was restarted automatically.
// It is App\Notifications\Container\ContainerRestarted, throttled to one
// message per resource every hour when it names that resource.
type ContainerRestarted struct {
	Name   string
	Server *models.Server
	URL    *string

	restartedResource *Subject
}

// NewContainerRestarted builds the notification. restartedResource is the
// resource whose restart loop the throttle belongs to, or nil for a restart
// that is not throttled.
func NewContainerRestarted(name string, server *models.Server, url *string, restartedResource *Subject) ContainerRestarted {
	return ContainerRestarted{Name: name, Server: server, URL: url, restartedResource: restartedResource}
}

// Event is the team setting that decides the channels.
func (ContainerRestarted) Event() string { return "status_change" }

// Messages builds the message of every channel the team turned on.
func (n ContainerRestarted) Messages(recipient *Recipient) (notification.Messages, error) {
	return n05Messages(recipient, n.Event(),
		n05ChannelMessage{models.NotificationChannelEmail, n.ToMail()},
		n05ChannelMessage{models.NotificationChannelDiscord, n.ToDiscord()},
		n05ChannelMessage{models.NotificationChannelSlack, n.ToSlack()},
		n05ChannelMessage{models.NotificationChannelTelegram, n.ToTelegram()},
		n05ChannelMessage{models.NotificationChannelPushover, n.ToPushover()},
		n05ChannelMessage{models.NotificationChannelWebhook, n.ToWebhook()},
	), nil
}

// ThrottleSubject is the resource whose restart loop the message reports. A
// notification without one is not throttled.
func (n ContainerRestarted) ThrottleSubject() (Subject, bool) {
	if n.restartedResource == nil {
		return Subject{}, false
	}

	return *n.restartedResource, true
}

// ThrottleIntervalMinutes sends at most one message an hour for a restart loop.
func (ContainerRestarted) ThrottleIntervalMinutes() int { return 60 }

// ThrottleName is the PHP class in the throttle row.
func (ContainerRestarted) ThrottleName() string {
	return `App\Notifications\Container\ContainerRestarted`
}

// ToMail is the restart email.
func (n ContainerRestarted) ToMail() mail.Message {
	return mail.Message{
		Subject: "Coolify: A resource (" + n.Name + ") has been restarted automatically on " + n.Server.Name,
		View:    "mails.container-restarted",
		Data: ContainerRestartedMailData{
			ContainerName: n.Name,
			ServerName:    n.Server.Name,
			URL:           n.URL,
		},
	}
}

// ToDiscord is the restart embed, with the resource link when there is one.
func (n ContainerRestarted) ToDiscord() DiscordMessage {
	message := NewDiscordMessage(":warning: Resource restarted", n.Name+" has been restarted automatically on "+n.Server.Name+".", DiscordInfoColor())
	if n.hasURL() {
		message = message.AddField("Resource", "[Link]("+*n.URL+")", false)
	}

	return message
}

// ToTelegram is the restart text. PHP nests these buttons one level too deep,
// so its channel cannot read them; Go sends a flat list like the others.
func (n ContainerRestarted) ToTelegram() TelegramMessage {
	message := TelegramMessage{Text: "Coolify: A resource (" + n.Name + ") has been restarted automatically on " + n.Server.Name}
	if n.hasURL() {
		message.Buttons = []TelegramButton{{Text: "Check Proxy in Coolify", URL: *n.URL}}
	}

	return message
}

// ToPushover is the restart push.
func (n ContainerRestarted) ToPushover() PushoverMessage {
	buttons := []PushoverButton{}
	if n.hasURL() {
		buttons = append(buttons, PushoverButton{Text: "Check Proxy in Coolify", URL: *n.URL})
	}

	return PushoverMessage{
		Title:   "Resource restarted",
		Message: "A resource (" + n.Name + ") has been restarted automatically on " + n.Server.Name,
		Level:   "warning",
		Buttons: buttons,
	}
}

// ToSlack is the restart attachment.
func (n ContainerRestarted) ToSlack() SlackMessage {
	description := "A resource (" + n.Name + ") has been restarted automatically on " + n.Server.Name
	if n.hasURL() {
		description += "\n*Resource URL:* " + *n.URL
	}

	return SlackMessage{Title: "Resource restarted", Description: description, Color: SlackWarningColor()}
}

// ToWebhook is the JSON payload of the restart.
func (n ContainerRestarted) ToWebhook() WebhookPayload {
	data := WebhookPayload{
		"success":        true,
		"message":        "Resource restarted automatically",
		"event":          "container_restarted",
		"container_name": n.Name,
		"server_name":    n.Server.Name,
		"server_uuid":    n.Server.UUID,
	}
	if n.hasURL() {
		data["url"] = *n.URL
	}

	return data
}

// ContainerRestartedMailData is the view data of the restart email.
type ContainerRestartedMailData struct {
	ContainerName string  `json:"containerName"`
	ServerName    string  `json:"serverName"`
	URL           *string `json:"url"`
}

// hasURL reports whether the message carries the resource link.
func (n ContainerRestarted) hasURL() bool {
	return n.URL != nil && *n.URL != ""
}
