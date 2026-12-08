package jobs

import (
	"context"
	"time"

	"go.laravel.com/queue"

	"app/notifications"
)

// SendTransactionalEmail delivers a rendered transactional email through the
// instance email settings. It carries the retries of
// App\Notifications\CustomEmailNotification.
type SendTransactionalEmail struct {
	To      string
	Message notifications.EmailMessage
}

func (SendTransactionalEmail) JobOptions() queue.Options {
	return queue.Options{
		Queue:   "go-high",
		Tries:   5,
		Backoff: []time.Duration{10 * time.Second, 20 * time.Second, 30 * time.Second, 40 * time.Second, 50 * time.Second},
		Timeout: time.Minute,
	}
}

func (j SendTransactionalEmail) Handle(ctx context.Context) error {
	return notifications.SendTransactionalEmail(ctx, j.To, j.Message)
}
