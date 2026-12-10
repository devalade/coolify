package notifications

import (
	"context"
	"fmt"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/notification"

	"app/models"
)

// Recipient is a team with its notification settings loaded, so the channels
// route a message without another query.
type Recipient struct {
	Team     *models.Team
	Settings models.TeamNotificationSettings
}

// TeamNotification is a notification a team receives on the channels it
// enabled for Event, such as "deployment_failure". Its Messages method builds
// one message per channel and leaves out the channels the team turned off.
type TeamNotification interface {
	notification.Notification[*Recipient]
	Event() string
}

// Subject is the resource a notification throttle belongs to. Type is the PHP
// morph class stored in notification_throttles, such as "App\Models\Server",
// so a throttle written by either application stops the other.
type Subject struct {
	Type string
	ID   int64
}

// Throttled is a notification that is sent at most once per interval for the
// same resource, as App\Contracts\ThrottledNotification is in PHP. ThrottleName
// is the PHP notification class stored in the throttle row.
type Throttled interface {
	ThrottleSubject() (Subject, bool)
	ThrottleIntervalMinutes() int
	ThrottleName() string
}

// Send delivers the notification now and waits for each channel.
func Send(ctx context.Context, team *models.Team, n TeamNotification) error {
	return n01Notify(ctx, team, n, func(recipient *Recipient) error {
		return notification.Send(ctx, u21Deliverable{n}, recipient)
	})
}

// Queue enqueues the notification, so the caller does not wait on a provider.
func Queue(ctx context.Context, team *models.Team, n TeamNotification) error {
	return n01Notify(ctx, team, n, func(recipient *Recipient) error {
		return notification.Queue(ctx, u21Deliverable{n}, recipient)
	})
}

// notify skips a notification the team has no channel for. A throttled
// notification claims its throttle first, and the claim is released when the
// send fails, so the next check tries again.
func n01Notify(ctx context.Context, team *models.Team, n TeamNotification, deliver func(*Recipient) error) error {
	settings, err := models.LoadTeamNotificationSettings(ctx, team.ID)
	if err != nil {
		return err
	}

	if len(settings.EnabledChannels(n.Event())) == 0 {
		return nil
	}

	recipient := &Recipient{Team: team, Settings: settings}

	throttled, ok := n.(Throttled)
	if !ok {
		return deliver(recipient)
	}

	subject, ok := throttled.ThrottleSubject()
	if !ok {
		return deliver(recipient)
	}

	sentBefore := date.Now(ctx).Add(-time.Duration(throttled.ThrottleIntervalMinutes()) * time.Minute)
	_, err = models.SendNotificationOnce(ctx, subject.Type, subject.ID, throttled.ThrottleName(), &sentBefore, func() error {
		return deliver(recipient)
	})
	if err != nil {
		return fmt.Errorf("send %s: %w", throttled.ThrottleName(), err)
	}

	return nil
}
