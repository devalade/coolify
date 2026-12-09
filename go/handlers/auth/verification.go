package auth

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/rate"
	"go.laravel.com/urls"
	"go.laravel.com/web"

	"app/jobs"
	"app/models"
)

// VerifyEmailNotice answers GET /verify: the page that asks the user to open
// the link that was mailed to them.
func VerifyEmailNotice(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.Fail(auth.ErrUnauthenticated)
	}
	if user.EmailVerifiedAt != nil {
		return web.Redirect(homePath)
	}

	return inertia.Render("auth/VerifyEmail", inertia.Props{"email": user.Email})
}

// ResendVerification answers POST /email/verification-notification with a new
// link, at most once every five minutes, as the PHP Livewire component allows.
func ResendVerification(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.Fail(auth.ErrUnauthenticated)
	}
	if user.EmailVerifiedAt != nil {
		return web.Redirect(homePath)
	}

	if _, err := rate.Attempt(r, "verify-email:"+u001UserID(user.ID), rate.Per(1, 5*time.Minute)); err != nil {
		return web.Fail(err)
	}

	if _, err := queue.Dispatch(r, jobs.SendVerificationEmail{UserID: user.ID}); err != nil {
		return web.Fail(fmt.Errorf("queue the verification email of user %d: %w", user.ID, err))
	}

	return u001Status(r, "Email verification link sent!")
}

// VerifyEmail answers GET /email/verify/{id}/{hash}: the signed link of the
// verification email marks the address verified, as Controller::email_verify
// does.
func VerifyEmail(r *web.Request) *web.Response {
	if err := urls.Verify(r, r.URL); err != nil {
		if errors.Is(err, urls.ErrExpired) || errors.Is(err, urls.ErrInvalidSignature) {
			return web.Abort(http.StatusForbidden)
		}

		return web.Fail(fmt.Errorf("verify the email link: %w", err))
	}

	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.Abort(http.StatusForbidden)
	}
	if subtle.ConstantTimeCompare([]byte(r.PathValue("id")), []byte(u001UserID(user.ID))) != 1 {
		return web.Abort(http.StatusForbidden)
	}
	if subtle.ConstantTimeCompare([]byte(r.PathValue("hash")), []byte(u001EmailHash(user.Email))) != 1 {
		return web.Abort(http.StatusForbidden)
	}

	if user.EmailVerifiedAt == nil {
		if err := model.Update(r, user, db.Values{"email_verified_at": date.Now(r)}); err != nil {
			return web.Fail(fmt.Errorf("mark the email of user %d verified: %w", user.ID, err))
		}
	}

	return web.Redirect(homePath).With("status", "Your email is verified.")
}

// u001EmailHash is hash('sha256', email), the hash a verification link carries.
func u001EmailHash(email string) string {
	sum := sha256.Sum256([]byte(email))

	return hex.EncodeToString(sum[:])
}
