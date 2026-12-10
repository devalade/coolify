package notifications

import "go.laravel.com/notification"

// U21DeliverableForTest is the notification Send and Queue hand to the
// framework. It exists only in the test binary.
func U21DeliverableForTest(n TeamNotification) notification.Notification[*Recipient] {
	return u21Deliverable{n}
}
