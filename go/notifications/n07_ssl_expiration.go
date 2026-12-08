package notifications

import (
	"strings"

	"go.laravel.com/mail"
	"go.laravel.com/notification"
)

// SslResource is a database whose SSL certificate was renewed, with the project
// and environment it belongs to so the message can link to it.
type SslResource struct {
	Name            string `json:"name"`
	UUID            string `json:"uuid"`
	EnvironmentUUID string `json:"environment_uuid"`
	ProjectUUID     string `json:"project_uuid"`
}

// SslExpiration tells a team that Coolify renewed certificates that need a
// manual redeployment to take effect.
type SslExpiration struct {
	resources []SslResource
	appURL    string
}

// NewSslExpiration builds the notification for the resources whose certificate
// was renewed.
func NewSslExpiration(resources []SslResource, appURL string) SslExpiration {
	return SslExpiration{resources: resources, appURL: appURL}
}

func (n SslExpiration) Event() string { return "ssl_certificate_renewal" }

func (n SslExpiration) Messages(recipient *Recipient) (notification.Messages, error) {
	return n07Messages(recipient, n.Event(), n), nil
}

func (n SslExpiration) Mail() mail.Message {
	return mail.Message{
		Subject: "Coolify: [Action Required] SSL Certificates Renewed - Manual Redeployment Needed",
		View:    "emails.ssl-certificate-renewed",
		Data: map[string]any{
			"resources": n.resources,
			"urls":      n.n07URLMap(),
		},
	}
}

func (n SslExpiration) Discord() DiscordMessage {
	message := NewDiscordMessage(
		"🔒 SSL Certificates Renewed",
		"SSL certificates have been renewed for: "+n.n07Names()+".\n\n**Action Required:** These resources need to be redeployed manually.",
		DiscordWarningColor(),
	)
	for _, link := range n.n07Links() {
		message = message.AddField(link.Name, "[View Resource]("+link.URL+")", false)
	}

	return message
}

func (n SslExpiration) Telegram() TelegramMessage {
	message := "Coolify: SSL certificates have been renewed for: " + n.n07Names() + ".\n\n"
	message += "Action Required: These resources need to be redeployed manually for the new SSL certificates to take effect."

	buttons := make([]TelegramButton, 0, len(n.n07Links()))
	for _, link := range n.n07Links() {
		buttons = append(buttons, TelegramButton{Text: "View " + link.Name, URL: link.URL})
	}

	return TelegramMessage{Message: message, Buttons: buttons}
}

func (n SslExpiration) Pushover() PushoverMessage {
	message := "SSL certificates have been renewed for: " + n.n07Names() + "<br/><br/>"
	message += "<b>Action Required:</b> These resources need to be redeployed manually for the new SSL certificates to take effect."

	buttons := make([]PushoverButton, 0, len(n.n07Links()))
	for _, link := range n.n07Links() {
		buttons = append(buttons, PushoverButton{Text: "View " + link.Name, URL: link.URL})
	}

	return PushoverMessage{
		Title:   "SSL Certificates Renewed",
		Level:   "warning",
		Message: message,
		Buttons: buttons,
	}
}

func (n SslExpiration) Slack() SlackMessage {
	description := "SSL certificates have been renewed for: " + n.n07Names() + "\n\n"
	description += "**Action Required:** These resources need to be redeployed manually for the new SSL certificates to take effect."

	links := n.n07Links()
	if len(links) > 0 {
		description += "\n\n**Resource URLs:**\n"
		for _, link := range links {
			description += "• " + link.Name + ": " + link.URL + "\n"
		}
	}

	return SlackMessage{
		Title:       "🔒 SSL Certificates Renewed",
		Description: description,
		Color:       SlackWarningColor(),
	}
}

func (n SslExpiration) Webhook() WebhookPayload {
	return WebhookPayload{
		"success":   false,
		"message":   "SSL certificates have been renewed for: " + n.n07Names() + ". These resources need to be redeployed manually for the new SSL certificates to take effect.",
		"event":     "ssl_certificate_renewal",
		"resources": n.n07NamesList(),
		"urls":      n.n07URLMap(),
		"url":       strings.TrimSuffix(n.appURL, "/"),
	}
}

// SslLink is one renewed resource and the URL of its page.
type SslLink struct {
	Name string
	URL  string
}

// n07Links builds one link per resource name, in the order the resources are
// given. A repeated name keeps its first position and takes the last URL, as
// PHP's mapWithKeys does.
func (n SslExpiration) n07Links() []SslLink {
	links := make([]SslLink, 0, len(n.resources))
	positions := make(map[string]int, len(n.resources))

	for _, resource := range n.resources {
		url := n07AbsoluteURL(n.appURL, "/project/"+resource.ProjectUUID+"/environment/"+resource.EnvironmentUUID+"/database/"+resource.UUID)
		if position, ok := positions[resource.Name]; ok {
			links[position].URL = url

			continue
		}
		positions[resource.Name] = len(links)
		links = append(links, SslLink{Name: resource.Name, URL: url})
	}

	return links
}

// n07URLMap is the name to URL map of the links.
func (n SslExpiration) n07URLMap() map[string]string {
	urls := make(map[string]string, len(n.resources))
	for _, link := range n.n07Links() {
		urls[link.Name] = link.URL
	}

	return urls
}

// n07Names joins the resource names the way the messages show them.
func (n SslExpiration) n07Names() string {
	return strings.Join(n.n07NamesList(), ", ")
}

// n07NamesList is every resource name in the given order.
func (n SslExpiration) n07NamesList() []string {
	names := make([]string, 0, len(n.resources))
	for _, resource := range n.resources {
		names = append(names, resource.Name)
	}

	return names
}
