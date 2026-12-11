package notifications

import "time"

// HighQueue is the queue PHP sends these notifications on: the CustomEmailNotification
// base class and the internal notifications all call onQueue("high").
const HighQueue = "high"

// GoHighQueue is the Go queue of those notifications (J-10): the Go workers
// read go-high, and nothing reads PHP's "high" queue.
const GoHighQueue = "go-high"

// CustomEmailTries is the attempt budget of App\Notifications\CustomEmailNotification.
const CustomEmailTries = 5

// CustomEmailMaxExceptions is the separate error budget of
// App\Notifications\CustomEmailNotification.
const CustomEmailMaxExceptions = 5

// CustomEmailBackoff returns the delays PHP applies between the attempts.
func CustomEmailBackoff() []time.Duration {
	return []time.Duration{
		10 * time.Second,
		20 * time.Second,
		30 * time.Second,
		40 * time.Second,
		50 * time.Second,
	}
}

// CustomEmailNotification carries the queue policy of the PHP base class that
// the image scan and API token notifications extend. Go has no inheritance, so
// embed it to expose the same policy.
type CustomEmailNotification struct{}

// QueueName is the queue the notification is sent on.
func (CustomEmailNotification) QueueName() string { return GoHighQueue }

// Tries is the number of attempts the queue may make.
func (CustomEmailNotification) Tries() int { return CustomEmailTries }

// Backoff is the delay before each retry.
func (CustomEmailNotification) Backoff() []time.Duration { return CustomEmailBackoff() }
