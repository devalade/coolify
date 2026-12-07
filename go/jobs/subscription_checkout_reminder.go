package jobs

import (
	"context"
	"fmt"
	"time"

	"go.laravel.com/mail"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/mails"
	"app/models"
)

// SubscriptionCheckoutReminder emails a user who started a subscription
// checkout and did not finish it.
type SubscriptionCheckoutReminder struct {
	UserID      int64
	CheckoutURL string
}

func (SubscriptionCheckoutReminder) JobOptions() queue.Options {
	return queue.Options{Queue: "go-high", Tries: 3, Timeout: time.Minute}
}

func (j SubscriptionCheckoutReminder) Handle(ctx context.Context) error {
	user, err := model.Find[models.User](ctx, j.UserID)
	if err != nil {
		return fmt.Errorf("load user %d: %w", j.UserID, err)
	}

	return mail.To(mail.Addr(user.Email)).Send(ctx, mails.SubscriptionCheckoutReminder{CheckoutURL: j.CheckoutURL})
}
