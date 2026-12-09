package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"net/http"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/hash"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/rate"
	"go.laravel.com/urls"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	apphash "app/internal/auth/hash"
	"app/internal/mail"
	"app/mails"
	"app/models"
	"app/notifications"
)

const (
	// u001ResetLifetime is config('auth.passwords.users.expire'): ten minutes.
	u001ResetLifetime = 10 * time.Minute
	// u001ResetThrottle is the broker's one-minute wait between links.
	u001ResetThrottle = time.Minute
	// u001ResetTokenLength is the length of Str::random(60).
	u001ResetTokenLength = 60
	// u001ResetEmailMinutes is the number the email tells the user.
	u001ResetEmailMinutes = 10

	u001ForgotIPLimit     = 3
	u001ForgotIPWindow    = 10 * time.Minute
	u001ForgotEmailLimit  = 3
	u001ForgotEmailWindow = time.Hour
)

// U001SendTransactionalEmail sends one rendered email through the instance
// email settings. A test replaces it to keep the reset link without reaching a
// mail provider.
var U001SendTransactionalEmail = notifications.SendTransactionalEmail

// u001ForgotRequest is the address of the account to reset.
type u001ForgotRequest struct {
	Email string `json:"email" transform:"lowercase"`
}

func (f *u001ForgotRequest) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Email, rule.Required, rule.Email))
}

// u001ResetRequest is the new password form of a reset link.
type u001ResetRequest struct {
	Token    string `json:"token"`
	Email    string `json:"email" transform:"lowercase"`
	Password string `json:"password"`
}

func (f *u001ResetRequest) Rules(r *web.Request) (validation.Rules, error) {
	return validation.For(f,
		rule.Field(&f.Token, rule.Required),
		rule.Field(&f.Email, rule.Required, rule.Email),
		u001PasswordValidation(r, &f.Password),
	), nil
}

// ForgotPasswordShow answers GET /forgot-password.
func ForgotPasswordShow(r *web.Request) *web.Response {
	settings, err := u001Settings(r)
	if err != nil {
		return web.Fail(err)
	}

	return inertia.Render("auth/ForgotPassword", inertia.Props{
		"enabled": notifications.EnabledEmailProvider(settings.ResendEnabled, settings.SmtpEnabled) != notifications.EmailProviderNone,
	})
}

// ForgotPasswordStore answers POST /forgot-password: the same answer whether or
// not the address exists, unless the broker just sent a link.
func ForgotPasswordStore(r *web.Request) *web.Response {
	if err := u001LimitForgotPassword(r); err != nil {
		return web.Fail(err)
	}

	settings, err := u001Settings(r)
	if err != nil {
		return web.Fail(err)
	}
	if notifications.EnabledEmailProvider(settings.ResendEnabled, settings.SmtpEnabled) == notifications.EmailProviderNone {
		return web.JSON(map[string]string{"message": "Transactional emails are not active"}).WithStatus(http.StatusBadRequest)
	}

	form, err := r.Validate[u001ForgotRequest]()
	if err != nil {
		return web.Fail(err)
	}

	sent, throttled, err := u001SendResetLink(r, form.Email)
	if err != nil {
		return web.Fail(err)
	}
	if throttled {
		return web.Text("Already requested a password reset in the past minutes.").WithStatus(http.StatusBadRequest)
	}
	if !sent {
		// Do not disclose whether an account exists.
		return u001Status(r, "If that email has an account, we have sent it a reset link.")
	}

	return u001Status(r, "We have emailed your password reset link.")
}

// ResetPasswordShow answers GET /reset-password/{token}.
func ResetPasswordShow(r *web.Request) *web.Response {
	return inertia.Render("auth/ResetPassword", inertia.Props{
		"token": r.PathValue("token"),
		"email": r.URL.Query().Get("email"),
	})
}

// ResetPasswordStore answers POST /reset-password with the new password.
func ResetPasswordStore(r *web.Request) *web.Response {
	form, err := r.Validate[u001ResetRequest]()
	if err != nil {
		return web.Fail(err)
	}

	if err := u001ResetPassword(r, form.Email, form.Token, form.Password); err != nil {
		return web.Fail(err)
	}

	return web.RedirectRoute("login").With("status", "Your password has been reset.")
}

// u001SendResetLink stores a reset token for the address and emails its link.
// An unknown address and a link sent in the last minute both send nothing.
func u001SendResetLink(r *web.Request, email string) (sent, throttled bool, err error) {
	user, err := models.UserByEmail(r, email)
	if db.IsNotFound(err) {
		return false, false, nil
	}
	if err != nil {
		return false, false, fmt.Errorf("load the account of %q: %w", email, err)
	}

	token, err := u001ResetToken(r, email)
	if err != nil {
		return false, false, err
	}
	if token == "" {
		return false, true, nil
	}

	link, err := urls.Route(r, "password.reset", "token", token, "email", email)
	if err != nil {
		return false, false, fmt.Errorf("build the reset link of %q: %w", email, err)
	}

	message, err := notifications.RenderEmail(r, mails.ResetPassword{URL: link, Count: u001ResetEmailMinutes})
	if err != nil {
		u001ForgetResetToken(r, email)

		return false, false, fmt.Errorf("render the reset email of %q: %w", email, err)
	}

	if err := U001SendTransactionalEmail(r, user.Email, message); err != nil {
		u001ForgetResetToken(r, email)

		return false, false, err
	}

	return true, false, nil
}

// u001ResetToken stores a fresh token for email and returns it, or returns ""
// when a link went out less than a minute ago.
func u001ResetToken(ctx context.Context, email string) (string, error) {
	existing, err := db.Table("password_reset_tokens").WhereEq("email", email).First[u001ResetTokenRow](ctx)
	if err == nil && existing.CreatedAt != nil {
		if date.Now(ctx).Sub(*existing.CreatedAt) < u001ResetThrottle {
			return "", nil
		}
	} else if err != nil && !db.IsNotFound(err) {
		return "", fmt.Errorf("load the reset token of %q: %w", email, err)
	}

	token, err := u001RandomToken(u001ResetTokenLength)
	if err != nil {
		return "", err
	}
	hashed, err := hash.Make(ctx, token)
	if err != nil {
		return "", fmt.Errorf("hash the reset token of %q: %w", email, err)
	}

	if _, err := db.Table("password_reset_tokens").WhereEq("email", email).Delete(ctx); err != nil {
		return "", fmt.Errorf("clear the old reset token of %q: %w", email, err)
	}
	if err := db.Table("password_reset_tokens").Insert(ctx, db.Values{
		"email":      email,
		"token":      hashed,
		"created_at": date.Now(ctx),
	}); err != nil {
		return "", fmt.Errorf("store the reset token of %q: %w", email, err)
	}

	return token, nil
}

// u001ForgetResetToken removes a token whose email could not be sent.
func u001ForgetResetToken(ctx context.Context, email string) {
	_, _ = db.Table("password_reset_tokens").WhereEq("email", email).Delete(ctx)
}

// u001ResetPassword consumes the token and stores the new password. A reset
// signs the account out on every other device and clears the invitation flags,
// as ResetUserPassword does.
func u001ResetPassword(r *web.Request, email, token, password string) error {
	row, err := db.Table("password_reset_tokens").WhereEq("email", email).First[u001ResetTokenRow](r)
	if err != nil {
		if db.IsNotFound(err) {
			return u001InvalidReset()
		}

		return fmt.Errorf("load the reset token of %q: %w", email, err)
	}
	if row.CreatedAt == nil || date.Now(r).Sub(*row.CreatedAt) > u001ResetLifetime || !apphash.Verify(token, row.Token) {
		return u001InvalidReset()
	}

	user, err := models.UserByEmail(r, email)
	if err != nil {
		if db.IsNotFound(err) {
			return u001InvalidReset()
		}

		return fmt.Errorf("load the account of %q: %w", email, err)
	}

	hashed, err := u001HashPassword(r, password)
	if err != nil {
		return err
	}

	if _, err := db.Table("password_reset_tokens").WhereEq("email", email).Delete(r); err != nil {
		return fmt.Errorf("consume the reset token of %q: %w", email, err)
	}
	if err := model.Update(r, user, db.Values{
		"password":              hashed,
		"force_password_reset":  false,
		"created_by_invitation": false,
	}); err != nil {
		return fmt.Errorf("store the new password of user %d: %w", user.ID, err)
	}

	if r.HasSession() {
		r.Session().DestroyOtherSessions(u001UserID(user.ID))
	}

	return nil
}

// u001InvalidReset is the form error of an unknown, used, or expired token.
func u001InvalidReset() error {
	return &web.InputError{Fields: validation.Errors{{
		Field:    "email",
		Messages: []string{"This password reset token is invalid."},
	}}}
}

// u001LimitForgotPassword counts a reset request for the address and identity.
func u001LimitForgotPassword(r *web.Request) error {
	if _, err := rate.Attempt(r, u001ResetKey("forgot-password:ip:", r.IP()), rate.Per(u001ForgotIPLimit, u001ForgotIPWindow)); err != nil {
		return err
	}

	form, _ := r.Bind[u001EmailField]()
	identity, ok := mail.NormalizeEmailIdentity(form.Email)
	if !ok {
		return nil
	}
	if _, err := rate.Attempt(r, u001ResetKey("forgot-password:email-identity:", identity), rate.Per(u001ForgotEmailLimit, u001ForgotEmailWindow)); err != nil {
		return err
	}

	return nil
}

// u001ResetKey hashes a limiter key the way RouteServiceProvider does.
func u001ResetKey(prefix, value string) string {
	return prefix + u001SHA1(value)
}

// u001SHA1 is the hex SHA-1 of value, the hash of the PHP limiter keys.
func u001SHA1(value string) string {
	sum := sha1.Sum([]byte(value))

	return hex.EncodeToString(sum[:])
}

// u001ResetTokenRow is one row of the PHP password_reset_tokens table.
type u001ResetTokenRow struct {
	Email     string     `json:"email"`
	Token     string     `json:"token"`
	CreatedAt *time.Time `json:"created_at"`
}

// u001RandomToken returns n random alphanumeric characters, as Str::random
// does.
func u001RandomToken(n int) (string, error) {
	const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"

	raw := make([]byte, n)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate a token: %w", err)
	}
	for i := range raw {
		raw[i] = alphabet[int(raw[i])%len(alphabet)]
	}

	return string(raw), nil
}
