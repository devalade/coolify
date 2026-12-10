package profile

import (
	"crypto/md5"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"math/big"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/rate"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/mails"
	"app/models"
	"app/notifications"
)

// U19SendTransactionalEmail sends one rendered email through the instance
// email settings. Tests replace it.
var U19SendTransactionalEmail = notifications.SendTransactionalEmail

const ssoEmailMessage = "Email addresses managed by SSO cannot be changed in Coolify."

// U19EmailRequest is the form that asks for a new address.
type U19EmailRequest struct {
	NewEmail string `json:"newEmail"`
}

func (f *U19EmailRequest) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.NewEmail, rule.Required, rule.Email, rule.Max(255)))
}

// U19EmailCodeRequest is the form that confirms the address with its code.
type U19EmailCodeRequest struct {
	Code string `json:"code"`
}

func (f *U19EmailCodeRequest) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Code, rule.Required, rule.Size(6)))
}

// u19EmailLimit counts an attempt on a limiter. It returns a response, a toast
// with message, when the limit is spent. The development environment has no
// limits.
func u19EmailLimit(r *web.Request, key string, limit rate.Limit, message func(wait time.Duration) string) (*web.Response, error) {
	if u19Dev(r) {
		return nil, nil
	}
	if _, err := rate.Attempt(r, key, limit); err != nil {
		if tooMany, ok := errors.AsType[*rate.TooManyAttemptsError](err); ok {
			u19Toast(r, u19ToastError, message(tooMany.RetryAfter))

			return web.Back(), nil
		}

		return nil, fmt.Errorf("count the attempt %s: %w", key, err)
	}

	return nil, nil
}

func u19Seconds(wait time.Duration) int {
	return max(int(math.Ceil(wait.Seconds())), 1)
}

// u19RejectSso answers an email change of an account that signs in with SSO.
func u19RejectSso(r *web.Request, user *models.User) (*web.Response, error) {
	sso, err := u19HasSso(r, user.ID)
	if err != nil {
		return nil, err
	}
	if !sso {
		return nil, nil
	}
	u19Toast(r, u19ToastError, ssoEmailMessage)

	return web.Back(), nil
}

// U19RequestEmailChange answers POST /profile/email: a six-digit code goes to
// the new address.
func U19RequestEmailChange(r *web.Request) *web.Response {
	user, denied := u19User(r)
	if denied != nil {
		return denied
	}
	if rejected, err := u19RejectSso(r, user); err != nil {
		return web.Fail(err)
	} else if rejected != nil {
		return rejected
	}

	if !u19Cloud() {
		enabled, err := notifications.IsTransactionalEmailsEnabled(r)
		if err != nil {
			return web.Fail(err)
		}
		if !enabled {
			u19Toast(r, u19ToastError, "Email functionality is not configured. Please contact your administrator.")

			return web.Back()
		}
	}

	form, err := r.Validate[U19EmailRequest]()
	if err != nil {
		return web.Fail(err)
	}
	newEmail := strings.ToLower(strings.TrimSpace(form.NewEmail))
	taken, err := db.Table("users").WhereEq("email", newEmail).Exists(r)
	if err != nil {
		return web.Fail(fmt.Errorf("look for the address %s: %w", newEmail, err))
	}
	if taken {
		return web.Invalid("newEmail", "The new email has already been taken.")
	}

	limits := []struct {
		key     string
		limit   rate.Limit
		message func(time.Duration) string
	}{
		{
			key:   fmt.Sprintf("email-change:user:%d", user.ID),
			limit: rate.Per(1, 2*time.Minute),
			message: func(wait time.Duration) string {
				return fmt.Sprintf("Too many requests. Please wait %d seconds before trying again.", u19Seconds(wait))
			},
		},
		{
			key:   "email-change:email:" + u19MD5(newEmail),
			limit: rate.PerHour(3),
			message: func(time.Duration) string {
				return "This email address has received too many verification requests. Please try again later."
			},
		},
		{
			key:     "email-change:ip:" + r.IP(),
			limit:   rate.PerHour(5),
			message: func(time.Duration) string { return "Too many requests from your IP address. Please try again later." },
		},
	}
	for _, limit := range limits {
		refused, err := u19EmailLimit(r, limit.key, limit.limit, limit.message)
		if err != nil {
			return web.Fail(err)
		}
		if refused != nil {
			return refused
		}
	}

	if failure := u19StartEmailChange(r, user, newEmail); failure != nil {
		return failure
	}
	u19Audit(r, "ui.user.email_change_requested", user, nil)
	u19Toast(r, u19ToastSuccess, "Verification code sent to "+newEmail)

	return web.Back()
}

// u19StartEmailChange is User::requestEmailChange: it stores a fresh code and
// sends it to the new address.
func u19StartEmailChange(r *web.Request, user *models.User, newEmail string) *web.Response {
	number, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return web.Fail(fmt.Errorf("draw the email change code: %w", err))
	}
	code := fmt.Sprintf("%06d", number.Int64())
	expiresAt := date.Now(r).Add(u19EmailCodeMinutes * time.Minute)

	if err := models.F14Update(r, user, db.Values{
		"pending_email":                newEmail,
		"email_change_code":            code,
		"email_change_code_expires_at": expiresAt,
	}); err != nil {
		return web.Fail(fmt.Errorf("store the email change of user %d: %w", user.ID, err))
	}

	message, err := notifications.RenderEmail(r, mails.EmailChangeVerification{
		NewEmail:         newEmail,
		VerificationCode: code,
		ExpiryMinutes:    u19EmailCodeMinutes,
	})
	if err != nil {
		return web.Fail(fmt.Errorf("render the email change message: %w", err))
	}
	if err := U19SendTransactionalEmail(r, newEmail, message); err != nil {
		// PHP queues this mail and always reports success; keep the SMTP
		// details in the server log only.
		slog.WarnContext(r, "send the email change code failed", "user_id", user.ID, "error", err)
	}

	return nil
}

// U19VerifyEmailChange answers POST /profile/email/verify: the right code makes
// the pending address the account's address.
func U19VerifyEmailChange(r *web.Request) *web.Response {
	user, denied := u19User(r)
	if denied != nil {
		return denied
	}
	if rejected, err := u19RejectSso(r, user); err != nil {
		return web.Fail(err)
	} else if rejected != nil {
		return rejected
	}

	form, err := r.Validate[U19EmailCodeRequest]()
	if err != nil {
		return web.Fail(err)
	}

	refused, err := u19EmailLimit(r, fmt.Sprintf("email-verify:user:%d", user.ID), rate.Per(5, 10*time.Minute), func(wait time.Duration) string {
		return fmt.Sprintf("Too many verification attempts. Please wait %d minutes before trying again.", max(int(math.Ceil(wait.Minutes())), 1))
	})
	if err != nil {
		return web.Fail(err)
	}
	if refused != nil {
		return refused
	}

	if !u19HasEmailChangeRequest(r, user) || user.EmailChangeCode == nil ||
		subtle.ConstantTimeCompare([]byte(*user.EmailChangeCode), []byte(form.Code)) != 1 {
		u19Toast(r, u19ToastError, "Invalid or expired verification code.")

		return web.Back()
	}

	if err := models.F14Update(r, user, db.Values{
		"email":                        *user.PendingEmail,
		"pending_email":                nil,
		"email_change_code":            nil,
		"email_change_code_expires_at": nil,
	}); err != nil {
		return web.Fail(fmt.Errorf("change the email of user %d: %w", user.ID, err))
	}
	if !u19Dev(r) {
		if err := rate.Clear(r, fmt.Sprintf("email-verify:user:%d", user.ID)); err != nil {
			return web.Fail(fmt.Errorf("clear the verification limit of user %d: %w", user.ID, err))
		}
	}

	u19Audit(r, "ui.user.email_changed", user, nil)
	u19Toast(r, u19ToastSuccess, "Email address updated successfully.")

	return web.Back()
}

// U19ResendEmailCode answers POST /profile/email/resend: a new code goes out
// once half of the code's lifetime has passed.
func U19ResendEmailCode(r *web.Request) *web.Response {
	user, denied := u19User(r)
	if denied != nil {
		return denied
	}
	if rejected, err := u19RejectSso(r, user); err != nil {
		return web.Fail(err)
	} else if rejected != nil {
		return rejected
	}

	if !u19HasEmailChangeRequest(r, user) {
		u19Toast(r, u19ToastError, "No pending email change request.")

		return web.Back()
	}

	half := float64(u19EmailCodeMinutes) / 2
	created := user.EmailChangeCodeExpiresAt.Add(-u19EmailCodeMinutes * time.Minute)
	sinceCreated := date.Now(r).Sub(created).Minutes()
	if sinceCreated < half {
		u19Toast(r, u19ToastError, fmt.Sprintf("Please wait %d more minutes before requesting a new code.", int(math.Ceil(half-sinceCreated))))

		return web.Back()
	}

	pending := strings.ToLower(*user.PendingEmail)
	refused, err := u19EmailLimit(r, "email-change:email:"+u19MD5(pending), rate.PerHour(3), func(time.Duration) string {
		return "This email address has received too many verification requests. Please try again later."
	})
	if err != nil {
		return web.Fail(err)
	}
	if refused != nil {
		return refused
	}

	if failure := u19StartEmailChange(r, user, pending); failure != nil {
		return failure
	}
	u19Toast(r, u19ToastSuccess, "New verification code sent to "+pending)

	return web.Back()
}

// U19CancelEmailChange answers DELETE /profile/email.
func U19CancelEmailChange(r *web.Request) *web.Response {
	user, denied := u19User(r)
	if denied != nil {
		return denied
	}

	if err := models.F14Update(r, user, db.Values{
		"pending_email":                nil,
		"email_change_code":            nil,
		"email_change_code_expires_at": nil,
	}); err != nil {
		return web.Fail(fmt.Errorf("cancel the email change of user %d: %w", user.ID, err))
	}
	u19Toast(r, u19ToastSuccess, "Email change request cancelled.")

	return web.Back()
}

// u19MD5 is md5() of the limiter keys of the PHP application.
func u19MD5(value string) string {
	sum := md5.Sum([]byte(value))

	return hex.EncodeToString(sum[:])
}
