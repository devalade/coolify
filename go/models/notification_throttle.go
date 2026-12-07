package models

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
)

const (
	// FailureReminderIntervalMinutes is how often a scheduled job that keeps
	// failing sends its failure notification again.
	FailureReminderIntervalMinutes = 24 * 60

	// FailureReminderText tells the reader how often a failing job reminds them.
	FailureReminderText = "While it keeps failing, you get at most one notification each day."
)

// NotificationThrottle records when a notification was last sent for a
// resource, so repeated checks across queue workers do not send it again.
type NotificationThrottle struct {
	ID             int64     `json:"id"`
	NotifiableType string    `json:"notifiable_type"`
	NotifiableID   int64     `json:"notifiable_id"`
	Notification   string    `json:"notification"`
	SentAt         time.Time `json:"sent_at"`
}

// ClaimNotification reserves the right to send a notification. It reports true
// when the notification was never sent, or when it was last sent before
// sentBefore. Without sentBefore it is sent only once until it is released.
func ClaimNotification(ctx context.Context, notifiableType string, notifiableID int64, notification string, sentBefore *time.Time) (bool, error) {
	throttles := db.Table("notification_throttles").
		WhereEq("notifiable_type", notifiableType).
		WhereEq("notifiable_id", notifiableID).
		WhereEq("notification", notification)

	if sentBefore != nil {
		renewed, err := throttles.WhereLt("sent_at", *sentBefore).Update(ctx, db.Values{"sent_at": date.Now(ctx)})
		if err != nil {
			return false, fmt.Errorf("renew the throttle of %s: %w", notification, err)
		}
		if renewed == 1 {
			return true, nil
		}
	}

	inserted, err := throttles.InsertOrIgnore(ctx, db.Values{
		"notifiable_type": notifiableType,
		"notifiable_id":   notifiableID,
		"notification":    notification,
		"sent_at":         date.Now(ctx),
	})
	if err != nil {
		return false, fmt.Errorf("claim the throttle of %s: %w", notification, err)
	}

	return inserted == 1, nil
}

// SendNotificationOnce claims the throttle, then runs send. When send fails,
// the claim is released so the next attempt is not throttled. It reports false
// when the claim failed and send did not run.
func SendNotificationOnce(ctx context.Context, notifiableType string, notifiableID int64, notification string, sentBefore *time.Time, send func() error) (bool, error) {
	claimed, err := ClaimNotification(ctx, notifiableType, notifiableID, notification, sentBefore)
	if err != nil || !claimed {
		return false, err
	}

	if err := send(); err != nil {
		_, releaseErr := ReleaseNotification(ctx, notifiableType, notifiableID, notification)
		if releaseErr != nil {
			return false, errors.Join(err, releaseErr)
		}

		return false, err
	}

	return true, nil
}

// RecordNotificationSent marks a notification as sent without sending it.
func RecordNotificationSent(ctx context.Context, notifiableType string, notifiableID int64, notification string) error {
	err := db.Table("notification_throttles").UpdateOrInsert(ctx, db.Values{
		"notifiable_type": notifiableType,
		"notifiable_id":   notifiableID,
		"notification":    notification,
	}, db.Values{"sent_at": date.Now(ctx)})
	if err != nil {
		return fmt.Errorf("record the throttle of %s: %w", notification, err)
	}

	return nil
}

// ReleaseNotification forgets a sent notification. It reports true when a
// record was removed.
func ReleaseNotification(ctx context.Context, notifiableType string, notifiableID int64, notification string) (bool, error) {
	deleted, err := db.Table("notification_throttles").
		WhereEq("notifiable_type", notifiableType).
		WhereEq("notifiable_id", notifiableID).
		WhereEq("notification", notification).
		Delete(ctx)
	if err != nil {
		return false, fmt.Errorf("release the throttle of %s: %w", notification, err)
	}

	return deleted > 0, nil
}

// NotificationWasSent reports whether a notification was sent for a resource
// and not released since.
func NotificationWasSent(ctx context.Context, notifiableType string, notifiableID int64, notification string) (bool, error) {
	sent, err := db.Table("notification_throttles").
		WhereEq("notifiable_type", notifiableType).
		WhereEq("notifiable_id", notifiableID).
		WhereEq("notification", notification).
		Exists(ctx)
	if err != nil {
		return false, fmt.Errorf("read the throttle of %s: %w", notification, err)
	}

	return sent, nil
}

// DeleteOrphanedNotificationThrottles removes throttles whose subject no
// longer exists. Subjects are often removed with bulk or cascading deletes that
// skip model events, so this sweep is the reliable cleanup. subjectTables maps
// a morph class name, as stored in notifiable_type, to the table that holds
// that model; the throttles of a type without a table are deleted, as PHP
// deletes the rows of a type that is not a model. It returns the number of
// deleted rows.
func DeleteOrphanedNotificationThrottles(ctx context.Context, subjectTables map[string]string) (int64, error) {
	types, err := db.Table("notification_throttles").Distinct().Pluck[string](ctx, "notifiable_type")
	if err != nil {
		return 0, fmt.Errorf("list the throttled types: %w", err)
	}

	var deleted int64
	for _, typ := range types {
		throttles := db.Table("notification_throttles").WhereEq("notifiable_type", typ)

		table, known := subjectTables[typ]
		if !known {
			count, err := throttles.Delete(ctx)
			if err != nil {
				return deleted, fmt.Errorf("delete the throttles of %s: %w", typ, err)
			}
			deleted += count

			continue
		}

		subjects := db.Table(table).SelectRaw("1").WhereColumn(table+".id", "=", "notification_throttles.notifiable_id")
		count, err := throttles.WhereNotExists(subjects).Delete(ctx)
		if err != nil {
			return deleted, fmt.Errorf("delete the orphaned throttles of %s: %w", typ, err)
		}
		deleted += count
	}

	return deleted, nil
}
