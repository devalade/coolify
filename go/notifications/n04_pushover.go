package notifications

import (
	"context"

	"go.laravel.com/config"
	"go.laravel.com/httpclient"
	"go.laravel.com/notification"
)

// n04PushoverEndpoint is the Pushover messages API.
const n04PushoverEndpoint = "https://api.pushover.net/1/messages.json"

// PushoverDelivery is where a team's Pushover message goes, and the settings
// row that counts a permanent delivery failure. SettingsID is 0 for a test
// notification, whose failures never turn the channel off.
type PushoverDelivery struct {
	APIToken   string
	UserKey    string
	SettingsID int64
}

// PushoverDelivery returns the team's API token and user key, or the zero
// target when Pushover is off or either is missing, as the PHP channel skips
// the message then.
func (r *Recipient) PushoverDelivery() PushoverDelivery {
	settings := r.Settings.Pushover
	if settings == nil || !settings.IsEnabled() || settings.PushoverAPIToken == nil || settings.PushoverUserKey == nil {
		return PushoverDelivery{}
	}

	return PushoverDelivery{
		APIToken:   settings.PushoverAPIToken.Value,
		UserKey:    settings.PushoverUserKey.Value,
		SettingsID: settings.ID,
	}
}

// PushoverChannel delivers team notifications to Pushover. A client error that
// names the token or the user is a configuration error and counts toward
// turning the channel off; any other 4xx comes from our message.
func PushoverChannel() notification.Channel {
	return notification.NewChannel("pushover", func(r *Recipient) PushoverDelivery {
		return r.PushoverDelivery()
	}, n04SendPushover)
}

// n04SendPushover posts one message.
func n04SendPushover(ctx context.Context, target PushoverDelivery, message PushoverMessage) error {
	settings, err := n04PushoverSettings(ctx, target.SettingsID)
	if err != nil {
		return err
	}

	// Pushover reads the message as HTML, which is why the button links are
	// anchors in the text.
	payload, err := message.Payload(PayloadOptions{AppURL: config.From(ctx).App.URL}, target.APIToken, target.UserKey)
	if err != nil {
		return err
	}

	response, err := n04SendRequest("Pushover", n04PushoverEndpoint, func() (*httpclient.Response, error) {
		return httpclient.JSON(payload).Post(ctx, n04PushoverEndpoint)
	})
	if err != nil {
		return err
	}

	return n04HandleResponse(ctx, response, "Pushover", n04PushoverConfigurationError(response), settings)
}

// n04PushoverConfigurationError reports whether Pushover marked the token or
// the user as invalid, for example {"token": "invalid"}.
func n04PushoverConfigurationError(response *httpclient.Response) bool {
	if !response.ClientError() {
		return false
	}

	return n04JSONField(response.Body, "token") == "invalid" || n04JSONField(response.Body, "user") == "invalid"
}
