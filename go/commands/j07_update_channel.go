package commands

// J-07: app:update-channel is App\Console\Commands\UpdateChannel. It switches
// the update channel exactly as the update settings page does.

import (
	"context"
	"fmt"

	laravel "go.laravel.com"
	"go.laravel.com/cache"
	"go.laravel.com/console"
	"go.laravel.com/db"

	"app/models"
)

// UpdateChannel switches the update channel of the instance.
type UpdateChannel struct {
	channel string
}

func (*UpdateChannel) Name() string { return "app:update-channel" }

func (*UpdateChannel) Description() string {
	return "Switch the update channel of the instance, as the update page does"
}

func (*UpdateChannel) Arguments() []laravel.Argument {
	return []laravel.Argument{
		{Name: "channel", Description: "stable, preview or nightly", Required: true},
	}
}

func (c *UpdateChannel) Run(ctx context.Context, con *console.Console) error {
	channel := ""
	if len(con.Args) > 0 {
		channel = con.Args[0]
	}

	if channel != "stable" && channel != "preview" && channel != "nightly" {
		con.Errorf("%s is not an update channel, expected stable, preview or nightly", channel)

		return console.Exit(1)
	}

	settings, err := models.InstanceSettingsFor(ctx)
	if err != nil {
		return fmt.Errorf("load the instance settings: %w", err)
	}

	settings.SwitchUpdateChannel(channel)
	if err := settings.Update(ctx, db.Values{
		"update_channel":          settings.UpdateChannel,
		"previous_update_channel": settings.PreviousUpdateChannel,
	}); err != nil {
		return fmt.Errorf("store the update channel: %w", err)
	}

	if err := cache.From(ctx).Forget(ctx, "coolify:versions"); err != nil {
		return fmt.Errorf("invalidate the versions cache: %w", err)
	}

	con.Infof("The instance follows the %s channel", channel)

	return nil
}
