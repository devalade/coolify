// Package notifications builds the chat, push, and email messages Coolify
// sends to a team, and sends them on the channels the team turned on.
//
// The message shapes match the PHP DTOs in app/Notifications/Dto, so the same
// webhook payload goes out from either application. The channel framework
// matches app/Notifications/Channels and App\Traits\HasNotificationSettings:
// a team receives an event only on the channels it enabled for that event, and
// a throttled notification goes out at most once per interval per resource.
package notifications

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// PayloadOptions is what a chat message needs besides its text: the version in
// the footer, whether the instance is Coolify Cloud, the base URL that replaces
// localhost links, and the time shown in the message.
type PayloadOptions struct {
	Version string
	Cloud   bool
	AppURL  string
	Now     time.Time
}

// DiscordField is one field of a Discord embed.
type DiscordField struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Inline bool   `json:"inline"`
}

// DiscordFooter is the footer of a Discord embed.
type DiscordFooter struct {
	Text string `json:"text"`
}

// DiscordEmbed is the embed a Discord message posts.
type DiscordEmbed struct {
	Title       string         `json:"title"`
	Description string         `json:"description"`
	Color       int            `json:"color"`
	Fields      []DiscordField `json:"fields"`
	Footer      DiscordFooter  `json:"footer"`
}

// DiscordPayload is the webhook body of a Discord message.
type DiscordPayload struct {
	Embeds  []DiscordEmbed `json:"embeds"`
	Content string         `json:"content,omitempty"`
}

// DiscordMessage is a message for a Discord webhook.
type DiscordMessage struct {
	Title       string
	Description string
	Color       int
	Critical    bool
	Fields      []DiscordField
}

// NewDiscordMessage builds a Discord message with the given title, description,
// and embed color.
func NewDiscordMessage(title, description string, color int) DiscordMessage {
	return DiscordMessage{Title: title, Description: description, Color: color}
}

// DiscordSuccessColor is the green of a successful Discord embed.
func DiscordSuccessColor() int { return 0xa1ffa5 }

// DiscordWarningColor is the orange of a Discord embed that needs attention.
func DiscordWarningColor() int { return 0xffa743 }

// DiscordErrorColor is the red of a failed Discord embed.
func DiscordErrorColor() int { return 0xff705f }

// DiscordInfoColor is the gray of an informational Discord embed.
func DiscordInfoColor() int { return 0x4f545c }

// AddField returns the message with one more embed field.
func (m DiscordMessage) AddField(name, value string, inline bool) DiscordMessage {
	m.Fields = append(append([]DiscordField(nil), m.Fields...), DiscordField{Name: name, Value: value, Inline: inline})

	return m
}

// Payload builds the webhook body, with the time field and the footer that PHP
// appends on every message.
func (m DiscordMessage) Payload(options PayloadOptions) DiscordPayload {
	footer := "Coolify v" + options.Version
	if options.Cloud {
		footer = "Coolify Cloud"
	}

	fields := append(append([]DiscordField(nil), m.Fields...), DiscordField{
		Name:   "Time",
		Value:  fmt.Sprintf("<t:%d:R>", options.Now.Unix()),
		Inline: true,
	})

	payload := DiscordPayload{
		Embeds: []DiscordEmbed{{
			Title:       m.Title,
			Description: m.Description,
			Color:       m.Color,
			Fields:      fields,
			Footer:      DiscordFooter{Text: footer},
		}},
	}
	if m.Critical {
		payload.Content = "@here"
	}

	return payload
}

// SlackMessage is a message for a Slack webhook.
type SlackMessage struct {
	Title       string
	Description string
	Color       string
}

// NewSlackMessage builds a Slack message with the informational color.
func NewSlackMessage(title, description string) SlackMessage {
	return SlackMessage{Title: title, Description: description, Color: SlackInfoColor()}
}

// SlackInfoColor is the blue of an informational Slack attachment.
func SlackInfoColor() string { return "#0099ff" }

// SlackErrorColor is the red of a failed Slack attachment.
func SlackErrorColor() string { return "#ff0000" }

// SlackSuccessColor is the green of a successful Slack attachment.
func SlackSuccessColor() string { return "#00ff00" }

// SlackWarningColor is the orange of a Slack attachment that needs attention.
func SlackWarningColor() string { return "#ffa500" }

// PushoverButton is one link a Pushover message may show.
type PushoverButton struct {
	Text string
	URL  string
}

// PushoverPayload is the form body of a Pushover message.
type PushoverPayload struct {
	Token   string `json:"token"`
	User    string `json:"user"`
	Title   string `json:"title"`
	Message string `json:"message"`
	HTML    int    `json:"html"`
}

// PushoverMessage is a message for Pushover.
type PushoverMessage struct {
	Title   string
	Message string
	Level   string
	Buttons []PushoverButton
}

// NewPushoverMessage builds an informational Pushover message.
func NewPushoverMessage(title, message string) PushoverMessage {
	return PushoverMessage{Title: title, Message: message, Level: "info"}
}

// LevelIcon is the icon that prefixes the push title.
func (m PushoverMessage) LevelIcon() (string, error) {
	switch m.Level {
	case "info":
		return "ℹ️", nil
	case "error":
		return "❌", nil
	case "success":
		return "✅ ", nil
	case "warning":
		return "⚠️", nil
	default:
		return "", fmt.Errorf("pushover: unknown message level %q", m.Level)
	}
}

// Payload builds the form body. A button link to localhost is rewritten to the
// instance URL so a phone can open it.
func (m PushoverMessage) Payload(options PayloadOptions, token, user string) (PushoverPayload, error) {
	icon, err := m.LevelIcon()
	if err != nil {
		return PushoverPayload{}, err
	}

	payload := PushoverPayload{
		Token:   token,
		User:    user,
		Title:   icon + " " + m.Title,
		Message: m.Message,
		HTML:    1,
	}
	for _, button := range m.Buttons {
		text := button.Text
		if text == "" {
			text = "Click here"
		}
		url := strings.ReplaceAll(button.URL, "http://localhost", options.AppURL)
		payload.Message += "&nbsp;<a href='" + url + "'>" + text + "</a>"
	}

	return payload, nil
}

// ErrNoEmailSender reports settings without a sender address to send from.
var ErrNoEmailSender = errors.New("Transactional email sender address is not configured.")
