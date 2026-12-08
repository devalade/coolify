package notifications

import (
	"fmt"
	"time"

	"go.laravel.com/mail"
	"go.laravel.com/notification"

	"app/models"
)

const (
	// n06ScheduledTaskSubject is the model class PHP stores in
	// notification_throttles for a scheduled task.
	n06ScheduledTaskSubject = `App\Models\ScheduledTask`

	n06ScheduledTaskFailedName = `App\Notifications\ScheduledTask\TaskFailed`

	n06ScheduledTaskFailedEvent  = "scheduled_task_failure"
	n06ScheduledTaskSuccessEvent = "scheduled_task_success"

	n06ScheduledTaskFailedMailView  = "emails.scheduled-task-failed"
	n06ScheduledTaskSuccessMailView = "emails.scheduled-task-success"

	// n06AutoDisableAfterFailures and n06AutoDisableAfterHours mirror
	// ScheduledTask::AUTO_DISABLE_AFTER_FAILURES and AUTO_DISABLE_AFTER_HOURS
	// until the model moves to Go with M-11.
	n06AutoDisableAfterFailures = 10
	n06AutoDisableAfterHours    = 24
)

// ScheduledTaskInfo is what a scheduled task notification shows about the
// task, its resource, and its failure streak.
type ScheduledTaskInfo struct {
	ID   int64
	Name string
	UUID string
	// URL is the task's page in the UI, empty when the task has no resource.
	URL string
	// ConsecutiveFailures is the number of failed runs since the last success.
	ConsecutiveFailures int
	// FailingSince is the first failed run of the streak, when there is one.
	FailingSince *time.Time
	// DisabledReason says why Coolify disabled the task automatically.
	DisabledReason string
	// ApplicationUUID and ServiceUUID name the resource the task runs against.
	ApplicationUUID string
	ServiceUUID     string
}

// ScheduledTaskFailed tells a team that a scheduled task run failed. It goes
// out on the failure channels, and at most once a day while the task keeps
// failing, except the message that Coolify disabled the task, which is always
// sent.
type ScheduledTaskFailed struct {
	Task   ScheduledTaskInfo
	Output string
	// Disabled reports that Coolify disabled the task because it kept
	// failing.
	Disabled bool
}

func (n ScheduledTaskFailed) Event() string { return n06ScheduledTaskFailedEvent }

// ThrottleSubject keeps the disabled message out of the throttle, so a team
// always learns that the task was turned off.
func (n ScheduledTaskFailed) ThrottleSubject() (Subject, bool) {
	if n.Disabled {
		return Subject{}, false
	}

	return Subject{Type: n06ScheduledTaskSubject, ID: n.Task.ID}, true
}

func (n ScheduledTaskFailed) ThrottleIntervalMinutes() int {
	return models.FailureReminderIntervalMinutes
}

func (n ScheduledTaskFailed) ThrottleName() string { return n06ScheduledTaskFailedName }

// n06Title is the sentence that names the failure.
func (n ScheduledTaskFailed) n06Title() string {
	if n.Disabled {
		return fmt.Sprintf("Scheduled task (%s) was disabled because it keeps failing.", n.Task.Name)
	}

	return fmt.Sprintf("Scheduled task (%s) failed.", n.Task.Name)
}

// n06StreakSummary tells how long the task has failed and what happens next.
func (n ScheduledTaskFailed) n06StreakSummary() string {
	if n.Disabled {
		reason := n.Task.DisabledReason
		if reason == "" {
			reason = "Disabled automatically."
		}

		return reason + " Fix the task, then enable it again."
	}

	var summary string
	if n.Task.ConsecutiveFailures > 1 && n.Task.FailingSince != nil {
		summary = fmt.Sprintf(
			"It failed %d times in a row since %s UTC. ",
			n.Task.ConsecutiveFailures,
			n.Task.FailingSince.UTC().Format("2006-01-02 15:04:05"),
		)
	}

	return fmt.Sprintf(
		"%sWhile it keeps failing, you get at most one notification each day. After %d failures in a row over more than %d hours, Coolify disables the task.",
		summary,
		n06AutoDisableAfterFailures,
		n06AutoDisableAfterHours,
	)
}

func (n ScheduledTaskFailed) Mail() mail.Message {
	return mail.Message{
		Subject: "Coolify: [ACTION REQUIRED] " + n.n06Title(),
		View:    n06ScheduledTaskFailedMailView,
		Data: map[string]any{
			"task":    n06MailTask(n.Task),
			"url":     n06Optional(n.Task.URL),
			"output":  n.Output,
			"title":   n.n06Title(),
			"summary": n.n06StreakSummary(),
		},
	}
}

func (n ScheduledTaskFailed) Discord() DiscordMessage {
	title := ":cross_mark: Scheduled task failed"
	if n.Disabled {
		title = ":cross_mark: Scheduled task disabled"
	}

	message := NewDiscordMessage(title, n.n06Title()+"\n\n"+n.n06StreakSummary(), DiscordErrorColor())
	if n.Task.URL != "" {
		message = message.AddField("Scheduled task", "[Link]("+n.Task.URL+")", false)
	}

	return message
}

func (n ScheduledTaskFailed) Slack() SlackMessage {
	title := "Scheduled task failed"
	if n.Disabled {
		title = "Scheduled task disabled"
	}

	description := n.n06Title() + "\n\n" + n.n06StreakSummary()
	if n.Output != "" {
		description += "\n\n*Error Output:* " + n.Output
	}
	if n.Task.URL != "" {
		description += "\n\n*Task URL:* " + n.Task.URL
	}

	return SlackMessage{Title: title, Description: description, Color: SlackErrorColor()}
}

// Telegram builds the message without buttons, as the PHP notification builds
// them and then returns only the message.
func (n ScheduledTaskFailed) Telegram() TelegramPayload {
	return TelegramPayload{Message: fmt.Sprintf(
		"Coolify: %s\n\n%s\n\nOutput: %s",
		n.n06Title(),
		n.n06StreakSummary(),
		n.Output,
	)}
}

func (n ScheduledTaskFailed) Pushover() PushoverMessage {
	title := "Scheduled task failed"
	if n.Disabled {
		title = "Scheduled task disabled"
	}

	message := n.n06Title() + "<br/>" + n.n06StreakSummary() + "<br/>"
	if n.Output != "" {
		message += "<br/><b>Error Output:</b>" + n.Output
	}

	var buttons []PushoverButton
	if n.Task.URL != "" {
		buttons = []PushoverButton{{Text: "Open task in Coolify", URL: n.Task.URL}}
	}

	return PushoverMessage{Title: title, Level: "error", Message: message, Buttons: buttons}
}

func (n ScheduledTaskFailed) Webhook() WebhookPayload {
	message := "Scheduled task failed"
	event := "task_failed"
	if n.Disabled {
		message = "Scheduled task disabled"
		event = "task_disabled"
	}

	payload := WebhookPayload{
		"success":              false,
		"message":              message,
		"event":                event,
		"task_name":            n.Task.Name,
		"task_uuid":            n.Task.UUID,
		"output":               n.Output,
		"consecutive_failures": n.Task.ConsecutiveFailures,
	}
	n.n06AddResource(&payload)
	if n.Task.URL != "" {
		payload["url"] = n.Task.URL
	}

	return payload
}

func (n ScheduledTaskFailed) Messages(*Recipient) (notification.Messages, error) {
	return notification.Messages{
		Mail: n.Mail(),
		Channels: []any{
			n.Discord(),
			n.Telegram(),
			n.Slack(),
			n.Pushover(),
			n.Webhook(),
		},
	}, nil
}

// n06AddResource adds the resource the task runs against to a webhook payload.
func (n ScheduledTaskFailed) n06AddResource(payload *WebhookPayload) {
	switch {
	case n.Task.ApplicationUUID != "":
		(*payload)["application_uuid"] = n.Task.ApplicationUUID
	case n.Task.ServiceUUID != "":
		(*payload)["service_uuid"] = n.Task.ServiceUUID
	}
}

// ScheduledTaskSucceeded tells a team that a scheduled task run succeeded.
type ScheduledTaskSucceeded struct {
	Task   ScheduledTaskInfo
	Output string
}

func (n ScheduledTaskSucceeded) Event() string { return n06ScheduledTaskSuccessEvent }

func (n ScheduledTaskSucceeded) Mail() mail.Message {
	return mail.Message{
		Subject: fmt.Sprintf("Coolify: Scheduled task (%s) succeeded.", n.Task.Name),
		View:    n06ScheduledTaskSuccessMailView,
		Data: map[string]any{
			"task":   n06MailTask(n.Task),
			"url":    n06Optional(n.Task.URL),
			"output": n.Output,
		},
	}
}

func (n ScheduledTaskSucceeded) Discord() DiscordMessage {
	message := NewDiscordMessage(
		":white_check_mark: Scheduled task succeeded",
		fmt.Sprintf("Scheduled task (%s) succeeded.", n.Task.Name),
		DiscordSuccessColor(),
	)
	if n.Task.URL != "" {
		message = message.AddField("Scheduled task", "[Link]("+n.Task.URL+")", false)
	}

	return message
}

func (n ScheduledTaskSucceeded) Slack() SlackMessage {
	description := fmt.Sprintf("Scheduled task (%s) succeeded.", n.Task.Name)
	if n.Task.URL != "" {
		description += "\n\n*Task URL:* " + n.Task.URL
	}

	return SlackMessage{Title: "Scheduled task succeeded", Description: description, Color: SlackSuccessColor()}
}

// Telegram builds the message without buttons, as the PHP notification builds
// them and then returns only the message.
func (n ScheduledTaskSucceeded) Telegram() TelegramPayload {
	return TelegramPayload{Message: fmt.Sprintf("Coolify: Scheduled task (%s) succeeded.", n.Task.Name)}
}

func (n ScheduledTaskSucceeded) Pushover() PushoverMessage {
	var buttons []PushoverButton
	if n.Task.URL != "" {
		buttons = []PushoverButton{{Text: "Open task in Coolify", URL: n.Task.URL}}
	}

	return PushoverMessage{
		Title:   "Scheduled task succeeded",
		Level:   "success",
		Message: fmt.Sprintf("Coolify: Scheduled task (%s) succeeded.", n.Task.Name),
		Buttons: buttons,
	}
}

func (n ScheduledTaskSucceeded) Webhook() WebhookPayload {
	payload := WebhookPayload{
		"success":   true,
		"message":   "Scheduled task succeeded",
		"event":     "task_success",
		"task_name": n.Task.Name,
		"task_uuid": n.Task.UUID,
		"output":    n.Output,
	}
	switch {
	case n.Task.ApplicationUUID != "":
		payload["application_uuid"] = n.Task.ApplicationUUID
	case n.Task.ServiceUUID != "":
		payload["service_uuid"] = n.Task.ServiceUUID
	}
	if n.Task.URL != "" {
		payload["url"] = n.Task.URL
	}

	return payload
}

func (n ScheduledTaskSucceeded) Messages(*Recipient) (notification.Messages, error) {
	return notification.Messages{
		Mail: n.Mail(),
		Channels: []any{
			n.Discord(),
			n.Telegram(),
			n.Slack(),
			n.Pushover(),
			n.Webhook(),
		},
	}, nil
}

// n06MailTask is the task an email template reads. PHP passes the model; Go
// passes the attributes the templates use.
func n06MailTask(task ScheduledTaskInfo) map[string]string {
	return map[string]string{"name": task.Name, "uuid": task.UUID}
}
