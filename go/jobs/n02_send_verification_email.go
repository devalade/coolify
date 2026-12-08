package jobs

import (
	"context"
	"crypto/sha256"
	"fmt"
	"time"

	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/urls"

	"app/mails"
	"app/models"
	"app/notifications"
)

// n02VerificationLifetime is how long a verification link works, matching
// auth.verification.expire in the PHP application.
const n02VerificationLifetime = time.Hour

// SendVerificationEmail emails a user the link that verifies their address.
type SendVerificationEmail struct {
	UserID int64
}

func (SendVerificationEmail) JobOptions() queue.Options {
	return queue.Options{Queue: "go-high", Tries: 3, Backoff: []time.Duration{10 * time.Second}, Timeout: time.Minute}
}

func (j SendVerificationEmail) Handle(ctx context.Context) error {
	user, err := model.Find[models.User](ctx, j.UserID)
	if err != nil {
		return fmt.Errorf("load user %d: %w", j.UserID, err)
	}

	link, err := n02VerificationURL(ctx, user.ID, user.Email)
	if err != nil {
		return err
	}

	message, err := notifications.RenderEmail(ctx, mails.EmailVerification{URL: link})
	if err != nil {
		return fmt.Errorf("render the verification email of user %d: %w", j.UserID, err)
	}

	return notifications.SendTransactionalEmail(ctx, user.Email, message)
}

// n02VerificationURL is the signed link of the verification route, hashed
// against the user's address so changing the address invalidates old links.
func n02VerificationURL(ctx context.Context, userID int64, email string) (string, error) {
	hash := sha256.Sum256([]byte(email))

	link, err := urls.TemporarySignedURL(ctx, fmt.Sprintf("/email/verify/%d/%x", userID, hash), n02VerificationLifetime, nil)
	if err != nil {
		return "", fmt.Errorf("sign the verification link of user %d: %w", userID, err)
	}

	return link, nil
}
