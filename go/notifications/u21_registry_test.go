package notifications_test

import (
	"context"
	"fmt"
	"testing"

	"go.laravel.com/notification"

	"app/notifications"
)

// TestU21EveryMessageHasARegisteredChannel sends every notification of the
// N-08 fixture with all channels on, as notifications.Send hands it over, to a
// notifier holding exactly the channels bootstrap registers. The notifier
// panics when no channel sends a message's type, as a real send would.
func TestU21EveryMessageHasARegisteredChannel(t *testing.T) {
	fixture := n08LoadFixture(t)
	recipient := n08AllChannelsRecipient()

	notifier, err := notification.New(notification.Options{Channels: notifications.AllChannels()})
	if err != nil {
		t.Fatalf("build the notifier: %v", err)
	}
	notifier.Fake(u21Recorder{})

	for _, test := range fixture.Cases {
		t.Run(test.Name, func(t *testing.T) {
			n := n08BuildNotification(t, test.Name, test.Input, fixture.AppURL)
			if err := u21SendRecovering(notifier, u21WithoutMail{n}, recipient); err != nil {
				t.Fatal(err)
			}
		})
	}
}

type u21Recorder struct{}

func (u21Recorder) Record(notification.Sent) {}

// u21WithoutMail drops the email, which this notifier has no mailer for; the
// mail channel is built in and never needs registering.
type u21WithoutMail struct {
	n notifications.TeamNotification
}

func (w u21WithoutMail) Messages(recipient *notifications.Recipient) (notification.Messages, error) {
	messages, err := notifications.U21DeliverableForTest(w.n).Messages(recipient)
	messages.Mail = nil

	return messages, err
}

func u21SendRecovering(notifier *notification.Notifier, n u21WithoutMail, recipient *notifications.Recipient) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("%v", recovered)
		}
	}()

	return notifier.Send(context.Background(), n, recipient)
}
