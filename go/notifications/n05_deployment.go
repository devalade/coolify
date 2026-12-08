package notifications

import (
	"context"
	"strconv"

	"go.laravel.com/mail"
	"go.laravel.com/notification"

	"app/models"
)

// DeploymentFailed tells a team that a deployment failed. It is
// App\Notifications\Application\DeploymentFailed: the image scan gate may have
// blocked the deployment, and the chat channels then say so in their title.
type DeploymentFailed struct {
	Application      *models.Application
	Preview          *models.ApplicationPreview
	DeploymentUUID   string
	ApplicationName  string
	ProjectUUID      string
	EnvironmentUUID  string
	EnvironmentName  string
	DeploymentURL    string
	FQDN             *string
	BlockedTitle     *string
	BlockedChatTitle *string

	commit n05DeploymentCommit
}

// NewDeploymentFailed builds the notification from the deployment that failed.
func NewDeploymentFailed(ctx context.Context, application *models.Application, deploymentUUID string, preview *models.ApplicationPreview, deployment *models.ApplicationDeploymentQueue) (DeploymentFailed, error) {
	environment := application.Environment
	notification := DeploymentFailed{
		Application:     application,
		Preview:         preview,
		DeploymentUUID:  deploymentUUID,
		ApplicationName: application.Name,
		ProjectUUID:     n05StringValue(n05ProjectUUID(environment)),
		EnvironmentUUID: n05StringValue(n05EnvironmentUUID(environment)),
		EnvironmentName: n05StringValue(n05EnvironmentName(environment)),
		DeploymentURL:   n05DeploymentURL(ctx, environment, application.UUID, deploymentUUID),
		FQDN:            n05FirstFQDN(application.FQDN),
	}

	commit, err := n05ResolveDeploymentCommit(ctx, application, deployment, preview)
	if err != nil {
		return DeploymentFailed{}, err
	}
	notification.commit = commit

	gate, err := n05ScanGateResult(ctx, deployment, deploymentUUID)
	if err != nil {
		return DeploymentFailed{}, err
	}
	notification.BlockedTitle, notification.BlockedChatTitle = n05BlockedTitles(gate)

	return notification, nil
}

// Event is the team setting that decides the channels.
func (DeploymentFailed) Event() string { return "deployment_failure" }

// Messages builds the message of every channel the team turned on.
func (n DeploymentFailed) Messages(recipient *Recipient) (notification.Messages, error) {
	return n05Messages(recipient, n.Event(),
		n05ChannelMessage{models.NotificationChannelEmail, n.ToMail(recipient)},
		n05ChannelMessage{models.NotificationChannelDiscord, n.ToDiscord()},
		n05ChannelMessage{models.NotificationChannelSlack, n.ToSlack()},
		n05ChannelMessage{models.NotificationChannelTelegram, n.ToTelegram()},
		n05ChannelMessage{models.NotificationChannelPushover, n.ToPushover()},
		n05ChannelMessage{models.NotificationChannelWebhook, n.ToWebhook()},
	), nil
}

// ToMail is the failure email. Its subject names the build, the blocked scan,
// or the pull request.
func (n DeploymentFailed) ToMail(recipient *Recipient) mail.Message {
	pullRequestID := n05PullRequestID(n.Preview)
	fqdn := n.FQDN

	data := DeploymentFailedMailData{
		Commit:        n05DeploymentCommitDetails(recipient, n.commit),
		Name:          n.ApplicationName,
		FQDN:          fqdn,
		DeploymentURL: n.DeploymentURL,
		PullRequestID: pullRequestID,
	}

	subject := ""
	switch {
	case n.BlockedTitle != nil:
		subject = "Coolify: " + *n.BlockedTitle + " (" + n.ApplicationName + ")."
		data.Blocked = n05StringPointer(n05MailMarkdown(*n.BlockedTitle))
	case pullRequestID == 0:
		subject = "Coolify: Deployment failed of " + n.ApplicationName + "."
	default:
		fqdn = n.Preview.FQDN
		data.FQDN = fqdn
		subject = "Coolify: Deployment failed of pull request #" + strconv.Itoa(int(pullRequestID)) + " of " + n.ApplicationName + "."
	}

	return mail.Message{
		Subject: subject,
		View:    "mails.application-deployment-failed",
		Data:    data,
	}
}

// ToDiscord is the failure embed, with the deployment link and the domain.
func (n DeploymentFailed) ToDiscord() DiscordMessage {
	project := n05StringValue(n05ProjectName(n.Application.Environment))

	if n.Preview != nil {
		message := NewDiscordMessage(n05DiscordTitle(n.BlockedChatTitle, ":cross_mark: Deployment failed"), "Pull request: "+strconv.Itoa(int(n.Preview.PullRequestID)), DiscordErrorColor())
		message.Critical = true
		message = message.
			AddField("Project", project, true).
			AddField("Environment", n.EnvironmentName, true).
			AddField("Name", n.ApplicationName, true).
			AddField("Deployment Logs", "[Link]("+n.DeploymentURL+")", false)
		if n.FQDN != nil && *n.FQDN != "" {
			message = message.AddField("Domain", *n.FQDN, true)
		}

		return message
	}

	description := ""
	if n.FQDN != nil && *n.FQDN != "" {
		description = "[Open application](" + *n.FQDN + ")"
	}
	message := NewDiscordMessage(n05DiscordTitle(n.BlockedChatTitle, ":cross_mark: Deployment failed"), description, DiscordErrorColor())
	message.Critical = true

	return message.
		AddField("Project", project, true).
		AddField("Environment", n.EnvironmentName, true).
		AddField("Name", n.ApplicationName, true).
		AddField("Deployment Logs", "[Link]("+n.DeploymentURL+")", false)
}

// ToSlack is the failure attachment.
func (n DeploymentFailed) ToSlack() SlackMessage {
	title := "Deployment failed"
	description := "Deployment failed for " + n.ApplicationName
	if n.Preview != nil {
		title = "Pull request #" + strconv.Itoa(int(n.Preview.PullRequestID)) + " deployment failed"
		description = "Pull request deployment failed for " + n.ApplicationName
		if n.Preview.FQDN != nil && *n.Preview.FQDN != "" {
			description += "\nPreview URL: " + *n.Preview.FQDN
		}
	} else if n.FQDN != nil && *n.FQDN != "" {
		description += "\nApplication URL: " + *n.FQDN
	}

	if n.BlockedChatTitle != nil {
		title = *n.BlockedChatTitle
		description = "The image scan blocked the deployment of " + n05SlackText(n.ApplicationName) + "."
	}

	description += "\n\n*Project:* " + n05StringValue(n05ProjectName(n.Application.Environment))
	description += "\n*Environment:* " + n.EnvironmentName
	description += "\n*<" + n.DeploymentURL + "|Deployment Logs>*"

	return SlackMessage{Title: title, Description: description, Color: SlackErrorColor()}
}

// ToTelegram is the failure text and its deployment-logs button.
func (n DeploymentFailed) ToTelegram() TelegramMessage {
	message := ""
	switch {
	case n.BlockedChatTitle != nil:
		message = "Coolify: " + *n.BlockedChatTitle + " (" + n.ApplicationName + "): "
	case n.Preview != nil:
		message = "Coolify: Pull request #" + strconv.Itoa(int(n.Preview.PullRequestID)) + " of " + n.ApplicationName + " (" + n05StringValue(n.Preview.FQDN) + ") deployment failed: "
	default:
		message = "Coolify: Deployment failed of " + n.ApplicationName + " (" + n05StringValue(n.FQDN) + "): "
	}

	return TelegramMessage{
		Message: message,
		Buttons: []TelegramButton{{Text: "Deployment logs", URL: n.DeploymentURL}},
	}
}

// ToPushover is the failure push, at the error level.
func (n DeploymentFailed) ToPushover() PushoverMessage {
	title := "Deployment failed"
	message := "Deployment failed for " + n.ApplicationName
	switch {
	case n.BlockedChatTitle != nil:
		title = *n.BlockedChatTitle
		message = "The image scan blocked the deployment of " + n05HTMLText(n.ApplicationName) + "."
	case n.Preview != nil:
		title = "Pull request #" + strconv.Itoa(int(n.Preview.PullRequestID)) + " deployment failed"
		message = "Pull request deployment failed for " + n.ApplicationName
	}

	return PushoverMessage{
		Title:   title,
		Message: message,
		Level:   "error",
		Buttons: []PushoverButton{{Text: "Deployment logs", URL: n.DeploymentURL}},
	}
}

// ToWebhook is the JSON payload of the failure.
func (n DeploymentFailed) ToWebhook() WebhookPayload {
	message := "Deployment failed"
	if n.BlockedChatTitle != nil {
		message = *n.BlockedChatTitle
	}

	data := WebhookPayload{
		"success":          false,
		"message":          message,
		"event":            "deployment_failed",
		"application_name": n.ApplicationName,
		"application_uuid": n.Application.UUID,
		"deployment_uuid":  n.DeploymentUUID,
		"deployment_url":   n.DeploymentURL,
		"project":          n05ProjectName(n.Application.Environment),
		"environment":      n.EnvironmentName,
	}

	if n.Preview != nil {
		data["pull_request_id"] = n.Preview.PullRequestID
		data["preview_fqdn"] = n.Preview.FQDN
	}
	if n.FQDN != nil && *n.FQDN != "" {
		data["fqdn"] = *n.FQDN
	}
	if n.BlockedChatTitle != nil {
		data["blocked"] = true
	}

	return data
}

// DeploymentSuccess tells a team that a deployment finished. It is
// App\Notifications\Application\DeploymentSuccess.
type DeploymentSuccess struct {
	Application     *models.Application
	Preview         *models.ApplicationPreview
	DeploymentUUID  string
	ApplicationName string
	ProjectUUID     string
	EnvironmentUUID string
	EnvironmentName string
	DeploymentURL   string
	FQDN            *string

	commit n05DeploymentCommit
}

// NewDeploymentSuccess builds the notification from the deployment that
// finished.
func NewDeploymentSuccess(ctx context.Context, application *models.Application, deploymentUUID string, preview *models.ApplicationPreview, deployment *models.ApplicationDeploymentQueue) (DeploymentSuccess, error) {
	environment := application.Environment
	notification := DeploymentSuccess{
		Application:     application,
		Preview:         preview,
		DeploymentUUID:  deploymentUUID,
		ApplicationName: application.Name,
		ProjectUUID:     n05StringValue(n05ProjectUUID(environment)),
		EnvironmentUUID: n05StringValue(n05EnvironmentUUID(environment)),
		EnvironmentName: n05StringValue(n05EnvironmentName(environment)),
		DeploymentURL:   n05DeploymentURL(ctx, environment, application.UUID, deploymentUUID),
		FQDN:            n05FirstString(n05PublicURLs(application)),
	}

	commit, err := n05ResolveDeploymentCommit(ctx, application, deployment, preview)
	if err != nil {
		return DeploymentSuccess{}, err
	}
	notification.commit = commit

	return notification, nil
}

// Event is the team setting that decides the channels.
func (DeploymentSuccess) Event() string { return "deployment_success" }

// Messages builds the message of every channel the team turned on.
func (n DeploymentSuccess) Messages(recipient *Recipient) (notification.Messages, error) {
	return n05Messages(recipient, n.Event(),
		n05ChannelMessage{models.NotificationChannelEmail, n.ToMail(recipient)},
		n05ChannelMessage{models.NotificationChannelDiscord, n.ToDiscord()},
		n05ChannelMessage{models.NotificationChannelSlack, n.ToSlack()},
		n05ChannelMessage{models.NotificationChannelTelegram, n.ToTelegram()},
		n05ChannelMessage{models.NotificationChannelPushover, n.ToPushover()},
		n05ChannelMessage{models.NotificationChannelWebhook, n.ToWebhook()},
	), nil
}

// ToMail is the success email.
func (n DeploymentSuccess) ToMail(recipient *Recipient) mail.Message {
	pullRequestID := n05PullRequestID(n.Preview)
	fqdn := n.FQDN
	subject := "Coolify: New version is deployed of " + n.ApplicationName
	if pullRequestID != 0 {
		fqdn = n.Preview.FQDN
		subject = "Coolify: Pull request #" + strconv.Itoa(int(pullRequestID)) + " of " + n.ApplicationName + " deployed successfully"
	}

	return mail.Message{
		Subject: subject,
		View:    "mails.application-deployment-success",
		Data: DeploymentSuccessMailData{
			Commit:        n05DeploymentCommitDetails(recipient, n.commit),
			Name:          n.ApplicationName,
			FQDN:          fqdn,
			DeploymentURL: n.DeploymentURL,
			PullRequestID: pullRequestID,
		},
	}
}

// ToDiscord is the success embed.
func (n DeploymentSuccess) ToDiscord() DiscordMessage {
	project := n05StringValue(n05ProjectName(n.Application.Environment))

	if n.Preview != nil {
		message := NewDiscordMessage(":white_check_mark: Preview deployment successful", "Pull request: "+strconv.Itoa(int(n.Preview.PullRequestID)), DiscordSuccessColor())
		if n.Preview.FQDN != nil && *n.Preview.FQDN != "" {
			message = message.AddField("Application", "[Link]("+*n.Preview.FQDN+")", false)
		}

		return message.
			AddField("Project", project, true).
			AddField("Environment", n.EnvironmentName, true).
			AddField("Name", n.ApplicationName, true).
			AddField("Deployment logs", "[Link]("+n.DeploymentURL+")", false)
	}

	description := ""
	if n.FQDN != nil && *n.FQDN != "" {
		description = "[Open application](" + *n.FQDN + ")"
	}
	message := NewDiscordMessage(":white_check_mark: New version successfully deployed", description, DiscordSuccessColor())

	return message.
		AddField("Project", project, true).
		AddField("Environment", n.EnvironmentName, true).
		AddField("Name", n.ApplicationName, true).
		AddField("Deployment logs", "[Link]("+n.DeploymentURL+")", false)
}

// ToTelegram is the success text with its buttons.
func (n DeploymentSuccess) ToTelegram() TelegramMessage {
	message := ""
	buttons := []TelegramButton{}
	if n.Preview != nil {
		message = "Coolify: New PR" + strconv.Itoa(int(n.Preview.PullRequestID)) + " version successfully deployed of " + n.ApplicationName
		if n.Preview.FQDN != nil && *n.Preview.FQDN != "" {
			buttons = append(buttons, TelegramButton{Text: "Open Application", URL: *n.Preview.FQDN})
		}
	} else {
		message = "✅ New version successfully deployed of " + n.ApplicationName
		if n.FQDN != nil && *n.FQDN != "" {
			buttons = append(buttons, TelegramButton{Text: "Open Application", URL: *n.FQDN})
		}
	}
	buttons = append(buttons, TelegramButton{Text: "Deployment logs", URL: n.DeploymentURL})

	return TelegramMessage{Message: message, Buttons: buttons}
}

// ToPushover is the success push.
func (n DeploymentSuccess) ToPushover() PushoverMessage {
	title := "New version successfully deployed"
	message := "New version successfully deployed of " + n.ApplicationName
	buttons := []PushoverButton{}
	if n.Preview != nil {
		title = "Pull request #" + strconv.Itoa(int(n.Preview.PullRequestID)) + " successfully deployed"
		message = "New PR" + strconv.Itoa(int(n.Preview.PullRequestID)) + " version successfully deployed of " + n.ApplicationName
		if n.Preview.FQDN != nil && *n.Preview.FQDN != "" {
			buttons = append(buttons, PushoverButton{Text: "Open Application", URL: *n.Preview.FQDN})
		}
	} else if n.FQDN != nil && *n.FQDN != "" {
		buttons = append(buttons, PushoverButton{Text: "Open Application", URL: *n.FQDN})
	}
	buttons = append(buttons, PushoverButton{Text: "Deployment logs", URL: n.DeploymentURL})

	return PushoverMessage{Title: title, Message: message, Level: "success", Buttons: buttons}
}

// ToSlack is the success attachment.
func (n DeploymentSuccess) ToSlack() SlackMessage {
	title := "New version successfully deployed"
	description := "New version successfully deployed for " + n.ApplicationName
	if n.Preview != nil {
		title = "Pull request #" + strconv.Itoa(int(n.Preview.PullRequestID)) + " successfully deployed"
		description = "New version successfully deployed for " + n.ApplicationName
		if n.Preview.FQDN != nil && *n.Preview.FQDN != "" {
			description += "\nPreview URL: " + *n.Preview.FQDN
		}
	} else if n.FQDN != nil && *n.FQDN != "" {
		description += "\nApplication URL: " + *n.FQDN
	}

	description += "\n\n*Project:* " + n05StringValue(n05ProjectName(n.Application.Environment))
	description += "\n*Environment:* " + n.EnvironmentName
	description += "\n*<" + n.DeploymentURL + "|Deployment Logs>*"

	return SlackMessage{Title: title, Description: description, Color: SlackSuccessColor()}
}

// ToWebhook is the JSON payload of the success.
func (n DeploymentSuccess) ToWebhook() WebhookPayload {
	data := WebhookPayload{
		"success":          true,
		"message":          "New version successfully deployed",
		"event":            "deployment_success",
		"application_name": n.ApplicationName,
		"application_uuid": n.Application.UUID,
		"deployment_uuid":  n.DeploymentUUID,
		"deployment_url":   n.DeploymentURL,
		"project":          n05ProjectName(n.Application.Environment),
		"environment":      n.EnvironmentName,
	}

	if n.Preview != nil {
		data["pull_request_id"] = n.Preview.PullRequestID
		data["preview_fqdn"] = n.Preview.FQDN
	}
	if n.FQDN != nil && *n.FQDN != "" {
		data["fqdn"] = *n.FQDN
	}

	return data
}

// DeploymentFailedMailData is the view data of the failure email.
type DeploymentFailedMailData struct {
	Commit        *DeploymentCommitDetails `json:"commit"`
	Name          string                   `json:"name"`
	FQDN          *string                  `json:"fqdn"`
	DeploymentURL string                   `json:"deployment_url"`
	PullRequestID int32                    `json:"pull_request_id"`
	Blocked       *string                  `json:"blocked"`
}

// DeploymentSuccessMailData is the view data of the success email.
type DeploymentSuccessMailData struct {
	Commit        *DeploymentCommitDetails `json:"commit"`
	Name          string                   `json:"name"`
	FQDN          *string                  `json:"fqdn"`
	DeploymentURL string                   `json:"deployment_url"`
	PullRequestID int32                    `json:"pull_request_id"`
}

// DeploymentCommitDetails is the commit block that both deployment emails show
// when the team turned it on.
type DeploymentCommitDetails struct {
	SHA      *string `json:"sha"`
	ShortSHA *string `json:"short_sha"`
	URL      *string `json:"url"`
	Branch   *string `json:"branch"`
	Message  *string `json:"message"`
}

// n05PullRequestID is the pull request of the preview, or 0 without one.
func n05PullRequestID(preview *models.ApplicationPreview) int32 {
	if preview == nil {
		return 0
	}

	return preview.PullRequestID
}

// n05DiscordTitle uses the blocked title when there is one.
func n05DiscordTitle(blocked *string, fallback string) string {
	if blocked != nil {
		return *blocked
	}

	return fallback
}

// n05DeploymentURL is the deployment page link of an application.
func n05DeploymentURL(ctx context.Context, environment *models.Environment, applicationUUID, deploymentUUID string) string {
	return n05BaseURL(ctx) + "/project/" + n05StringValue(n05ProjectUUID(environment)) + "/environment/" + n05StringValue(n05EnvironmentUUID(environment)) + "/application/" + applicationUUID + "/deployment/" + deploymentUUID
}

// n05EnvironmentName is the name of the environment, or nil when it is not
// loaded.
func n05EnvironmentName(environment *models.Environment) *string {
	if environment == nil {
		return nil
	}

	return &environment.Name
}

// n05EnvironmentUUID is the uuid of the environment.
func n05EnvironmentUUID(environment *models.Environment) *string {
	if environment == nil {
		return nil
	}

	return &environment.UUID
}
