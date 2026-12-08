package notifications

import (
	"context"
	"strconv"

	"go.laravel.com/mail"
	"go.laravel.com/notification"

	"app/models"
)

// ResourceSubject is the resource that a StatusChanged or RestartLimitReached
// notification is about, resolved from its model. The PHP notifications accept
// any resource model, so the caller builds this from the one it holds; the
// morph map arrives with M-16.
type ResourceSubject struct {
	// Name is the name the messages show. A preview's name is
	// "application PR #12".
	Name string
	// UUID is the resource's own uuid, which the webhook reports.
	UUID string
	// URLType and URLUUID build the resource page link. A preview links to its
	// application.
	URLType string
	URLUUID string
	// FQDN is the first stored domain, without trimming it.
	FQDN *string
	// RestartCount and MaxRestartCount are the restart numbers of the message.
	RestartCount    int
	MaxRestartCount int
	// ProjectName is the project of the environment, with the preview and
	// service fallback. EnvironmentName and their uuids follow.
	ProjectName     *string
	ProjectUUID     *string
	EnvironmentName *string
	EnvironmentUUID *string
	// ResourceProjectName is project.name read from the resource itself, which
	// RestartLimitReached puts in its webhook and which is null for a preview.
	ResourceProjectName *string
	// Throttle is the row that the throttle belongs to.
	Throttle Subject
}

// NewStatusChangedForApplication builds the stopped notification of an
// application.
func NewStatusChangedForApplication(ctx context.Context, application *models.Application) StatusChanged {
	return NewStatusChanged(ctx, n05ApplicationSubject(application))
}

// NewStatusChangedForPreview builds the stopped notification of a pull request
// preview.
func NewStatusChangedForPreview(ctx context.Context, preview *models.ApplicationPreview) StatusChanged {
	return NewStatusChanged(ctx, n05PreviewSubject(preview))
}

// NewStatusChanged builds the stopped notification of a resource the caller
// resolved.
func NewStatusChanged(ctx context.Context, subject ResourceSubject) StatusChanged {
	return StatusChanged{
		ResourceName:    subject.Name,
		ProjectName:     subject.ProjectName,
		ProjectUUID:     subject.ProjectUUID,
		EnvironmentUUID: subject.EnvironmentUUID,
		EnvironmentName: subject.EnvironmentName,
		ResourceURL:     n05ResourceURL(ctx, subject),
		FQDN:            subject.FQDN,
		subject:         subject,
	}
}

// StatusChanged tells a team that a resource stopped without a stop from
// Coolify. It is App\Notifications\Application\StatusChanged, throttled to one
// message per resource every 15 minutes.
type StatusChanged struct {
	ResourceName    string
	ProjectName     *string
	ProjectUUID     *string
	EnvironmentUUID *string
	EnvironmentName *string
	ResourceURL     string
	FQDN            *string

	subject ResourceSubject
}

// Event is the team setting that decides the channels.
func (StatusChanged) Event() string { return "status_change" }

// Messages builds the message of every channel the team turned on.
func (n StatusChanged) Messages(recipient *Recipient) (notification.Messages, error) {
	return n05Messages(recipient, n.Event(),
		n05ChannelMessage{models.NotificationChannelEmail, n.ToMail()},
		n05ChannelMessage{models.NotificationChannelDiscord, n.ToDiscord()},
		n05ChannelMessage{models.NotificationChannelSlack, n.ToSlack()},
		n05ChannelMessage{models.NotificationChannelTelegram, n.ToTelegram()},
		n05ChannelMessage{models.NotificationChannelPushover, n.ToPushover()},
		n05ChannelMessage{models.NotificationChannelWebhook, n.ToWebhook()},
	), nil
}

// ThrottleSubject is the resource that stopped.
func (n StatusChanged) ThrottleSubject() (Subject, bool) { return n.subject.Throttle, true }

// ThrottleIntervalMinutes keeps a resource that stops again soon after it came
// back from sending a second message.
func (StatusChanged) ThrottleIntervalMinutes() int { return 15 }

// ThrottleName is the PHP class in the throttle row.
func (StatusChanged) ThrottleName() string {
	return `App\Notifications\Application\StatusChanged`
}

// ToMail is the stopped email.
func (n StatusChanged) ToMail() mail.Message {
	return mail.Message{
		Subject: "Coolify: " + n.ResourceName + " has stopped",
		View:    "mails.application-status-changes",
		Data: StatusChangedMailData{
			Name:        n.ResourceName,
			FQDN:        n.FQDN,
			ResourceURL: n.ResourceURL,
		},
	}
}

// ToDiscord is the stopped embed.
func (n StatusChanged) ToDiscord() DiscordMessage {
	message := NewDiscordMessage(":cross_mark: Resource stopped", n.ResourceName+" has stopped.\n\n[Open Resource in Coolify]("+n.ResourceURL+")", DiscordErrorColor())
	message.Critical = true

	return message
}

// ToTelegram is the stopped text and its resource button.
func (n StatusChanged) ToTelegram() TelegramMessage {
	return TelegramMessage{
		Text:    "Coolify: " + n.ResourceName + " has stopped.",
		Buttons: []TelegramButton{{Text: "Open Resource in Coolify", URL: n.ResourceURL}},
	}
}

// ToPushover is the stopped push.
func (n StatusChanged) ToPushover() PushoverMessage {
	return PushoverMessage{
		Title:   "Resource stopped",
		Message: n.ResourceName + " has stopped.",
		Level:   "error",
		Buttons: []PushoverButton{{Text: "Open Resource in Coolify", URL: n.ResourceURL}},
	}
}

// ToSlack is the stopped attachment.
func (n StatusChanged) ToSlack() SlackMessage {
	description := n.ResourceName + " has stopped"
	description += "\n\n*Project:* " + n05StringValue(n.ProjectName)
	description += "\n*Environment:* " + n05StringValue(n.EnvironmentName)
	description += "\n*Resource URL:* " + n.ResourceURL

	return SlackMessage{Title: "Resource stopped", Description: description, Color: SlackErrorColor()}
}

// ToWebhook is the JSON payload of the stop.
func (n StatusChanged) ToWebhook() WebhookPayload {
	return map[string]any{
		"success":          false,
		"message":          "Resource stopped",
		"event":            "status_changed",
		"status":           "exited",
		"application_name": n.ResourceName,
		"application_uuid": n.subject.UUID,
		"resource_name":    n.ResourceName,
		"resource_uuid":    n.subject.UUID,
		"url":              n.ResourceURL,
		"project":          n.ProjectName,
		"environment":      n.EnvironmentName,
		"fqdn":             n.FQDN,
	}
}

// NewRestartLimitReachedForApplication builds the restart limit notification of
// an application.
func NewRestartLimitReachedForApplication(ctx context.Context, application *models.Application) RestartLimitReached {
	return NewRestartLimitReached(ctx, n05ApplicationSubject(application))
}

// NewRestartLimitReachedForPreview builds the restart limit notification of a
// pull request preview.
func NewRestartLimitReachedForPreview(ctx context.Context, preview *models.ApplicationPreview) RestartLimitReached {
	return NewRestartLimitReached(ctx, n05PreviewSubject(preview))
}

// NewRestartLimitReached builds the restart limit notification of a resource
// the caller resolved.
func NewRestartLimitReached(ctx context.Context, subject ResourceSubject) RestartLimitReached {
	return RestartLimitReached{
		ResourceName:    subject.Name,
		ProjectName:     subject.ProjectName,
		ProjectUUID:     subject.ProjectUUID,
		EnvironmentUUID: subject.EnvironmentUUID,
		EnvironmentName: subject.EnvironmentName,
		ResourceURL:     n05ResourceURL(ctx, subject),
		FQDN:            subject.FQDN,
		RestartCount:    subject.RestartCount,
		MaxRestartCount: subject.MaxRestartCount,
		subject:         subject,
	}
}

// RestartLimitReached tells a team that Coolify stopped a resource after its
// last allowed restart. It is
// App\Notifications\Application\RestartLimitReached.
type RestartLimitReached struct {
	ResourceName    string
	ProjectName     *string
	ProjectUUID     *string
	EnvironmentUUID *string
	EnvironmentName *string
	ResourceURL     string
	FQDN            *string
	RestartCount    int
	MaxRestartCount int

	subject ResourceSubject
}

// Event is the team setting that decides the channels.
func (RestartLimitReached) Event() string { return "restart_limit_reached" }

// Messages builds the message of every channel the team turned on.
func (n RestartLimitReached) Messages(recipient *Recipient) (notification.Messages, error) {
	return n05Messages(recipient, n.Event(),
		n05ChannelMessage{models.NotificationChannelEmail, n.ToMail()},
		n05ChannelMessage{models.NotificationChannelDiscord, n.ToDiscord()},
		n05ChannelMessage{models.NotificationChannelSlack, n.ToSlack()},
		n05ChannelMessage{models.NotificationChannelTelegram, n.ToTelegram()},
		n05ChannelMessage{models.NotificationChannelPushover, n.ToPushover()},
		n05ChannelMessage{models.NotificationChannelWebhook, n.ToWebhook()},
	), nil
}

// ToMail is the restart limit email.
func (n RestartLimitReached) ToMail() mail.Message {
	return mail.Message{
		Subject: "Coolify: " + n.ResourceName + " stopped - restart limit reached (" + strconv.Itoa(n.RestartCount) + "/" + strconv.Itoa(n.MaxRestartCount) + ")",
		View:    "mails.application-restart-limit-reached",
		Data: RestartLimitReachedMailData{
			Name:            n.ResourceName,
			FQDN:            n.FQDN,
			ResourceURL:     n.ResourceURL,
			RestartCount:    n.RestartCount,
			MaxRestartCount: n.MaxRestartCount,
		},
	}
}

// ToDiscord is the restart limit embed.
func (n RestartLimitReached) ToDiscord() DiscordMessage {
	message := NewDiscordMessage(
		":warning: Restart limit reached",
		n.ResourceName+" has been stopped after "+strconv.Itoa(n.RestartCount)+" restarts (limit: "+strconv.Itoa(n.MaxRestartCount)+").\n\n[Open Resource in Coolify]("+n.ResourceURL+")",
		DiscordErrorColor(),
	)
	message.Critical = true

	return message
}

// ToTelegram is the restart limit text and its resource button.
func (n RestartLimitReached) ToTelegram() TelegramMessage {
	return TelegramMessage{
		Text:    "Coolify: " + n.ResourceName + " has been stopped after " + strconv.Itoa(n.RestartCount) + " restarts (limit: " + strconv.Itoa(n.MaxRestartCount) + ").",
		Buttons: []TelegramButton{{Text: "Open Resource in Coolify", URL: n.ResourceURL}},
	}
}

// ToPushover is the restart limit push.
func (n RestartLimitReached) ToPushover() PushoverMessage {
	message := n.ResourceName + " has been stopped after " + strconv.Itoa(n.RestartCount) + " restarts (limit: " + strconv.Itoa(n.MaxRestartCount) + ")."

	return PushoverMessage{
		Title:   "Restart limit reached",
		Message: message,
		Level:   "error",
		Buttons: []PushoverButton{{Text: "Open Resource in Coolify", URL: n.ResourceURL}},
	}
}

// ToSlack is the restart limit attachment.
func (n RestartLimitReached) ToSlack() SlackMessage {
	description := n.ResourceName + " has been stopped after " + strconv.Itoa(n.RestartCount) + " restarts (limit: " + strconv.Itoa(n.MaxRestartCount) + ")"
	description += "\n\n*Project:* " + n05StringValue(n.ProjectName)
	description += "\n*Environment:* " + n05StringValue(n.EnvironmentName)
	description += "\n*Resource URL:* " + n.ResourceURL

	return SlackMessage{Title: "Restart limit reached", Description: description, Color: SlackErrorColor()}
}

// ToWebhook is the JSON payload of the restart limit.
func (n RestartLimitReached) ToWebhook() WebhookPayload {
	return map[string]any{
		"success":           false,
		"message":           "Restart limit reached",
		"event":             "restart_limit_reached",
		"application_name":  n.ResourceName,
		"application_uuid":  n.subject.UUID,
		"resource_name":     n.ResourceName,
		"resource_uuid":     n.subject.UUID,
		"restart_count":     n.RestartCount,
		"max_restart_count": n.MaxRestartCount,
		"url":               n.ResourceURL,
		"project":           n.subject.ResourceProjectName,
		"environment":       n.EnvironmentName,
		"fqdn":              n.FQDN,
	}
}

// StatusChangedMailData is the view data of the stopped email.
type StatusChangedMailData struct {
	Name        string  `json:"name"`
	FQDN        *string `json:"fqdn"`
	ResourceURL string  `json:"resource_url"`
}

// RestartLimitReachedMailData is the view data of the restart limit email.
type RestartLimitReachedMailData struct {
	Name            string  `json:"name"`
	FQDN            *string `json:"fqdn"`
	ResourceURL     string  `json:"resource_url"`
	RestartCount    int     `json:"restart_count"`
	MaxRestartCount int     `json:"max_restart_count"`
}

// n05ResourceURL is the resource page link that both notifications carry.
func n05ResourceURL(ctx context.Context, subject ResourceSubject) string {
	return n05BaseURL(ctx) + "/project/" + n05StringValue(subject.ProjectUUID) + "/environment/" + n05StringValue(subject.EnvironmentUUID) + "/" + subject.URLType + "/" + subject.URLUUID
}

// n05ApplicationSubject reads the application fields that the two resource
// notifications use.
func n05ApplicationSubject(application *models.Application) ResourceSubject {
	environment := application.Environment

	return ResourceSubject{
		Name:                application.Name,
		UUID:                application.UUID,
		URLType:             "application",
		URLUUID:             application.UUID,
		FQDN:                n05FirstFQDN(application.FQDN),
		RestartCount:        int(application.RestartCount),
		MaxRestartCount:     int(application.MaxRestartCount),
		ProjectName:         n05ProjectName(environment),
		ProjectUUID:         n05ProjectUUID(environment),
		EnvironmentName:     n05EnvironmentName(environment),
		EnvironmentUUID:     n05EnvironmentUUID(environment),
		ResourceProjectName: n05ProjectName(environment),
		Throttle:            Subject{Type: `App\Models\Application`, ID: application.ID},
	}
}

// n05PreviewSubject reads the preview fields. The environment, project, and
// restart maximum come from the application because a preview has none of its
// own, while the webhook reports the preview's own uuid.
func n05PreviewSubject(preview *models.ApplicationPreview) ResourceSubject {
	application := preview.Application
	environment := (*models.Environment)(nil)
	name := ""
	urlUUID := ""
	if application != nil {
		environment = application.Environment
		name = application.Name
		urlUUID = application.UUID
	}

	maxRestartCount := int(preview.MaxRestartCount)
	if application != nil {
		maxRestartCount = int(application.MaxRestartCount)
	}

	return ResourceSubject{
		Name:            name + " PR #" + strconv.Itoa(int(preview.PullRequestID)),
		UUID:            preview.UUID,
		URLType:         "application",
		URLUUID:         urlUUID,
		FQDN:            n05FirstFQDN(preview.FQDN),
		RestartCount:    int(preview.RestartCount),
		MaxRestartCount: maxRestartCount,
		ProjectName:     n05ProjectName(environment),
		ProjectUUID:     n05ProjectUUID(environment),
		EnvironmentName: n05EnvironmentName(environment),
		EnvironmentUUID: n05EnvironmentUUID(environment),
		Throttle:        Subject{Type: `App\Models\ApplicationPreview`, ID: preview.ID},
	}
}
