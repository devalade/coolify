package auth

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/rate"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/phpcrypt"
	"app/internal/phpserialize"
	"app/internal/twofactor"
	"app/models"
)

// u002SessionLoginKey is the session key of the account that passed the
// password check and still owes the second factor.
const u002SessionLoginKey = "login.id"

// u002SessionRememberKey is the session key of the "remember me" choice of that
// sign-in.
const u002SessionRememberKey = "login.remember"

// u002ChallengeLimit is RateLimiter::for('two-factor'): five attempts a minute
// for the challenged account.
const u002ChallengeLimit = 5

// u002StatusConfirmed is Fortify::TWO_FACTOR_AUTHENTICATION_CONFIRMED, the
// status the required page reads to stay open once.
const u002StatusConfirmed = "two-factor-authentication-confirmed"

// u002ChallengeFields is the two-factor challenge form. Either field may be
// sent, as Fortify's TwoFactorLoginRequest allows.
type u002ChallengeFields struct {
	Code         string `json:"code"`
	RecoveryCode string `json:"recovery_code"`
}

// u002BeginChallenge answers a sign-in whose account has a confirmed second
// factor: the session remembers who passed the password check, and the browser
// goes to the challenge page instead of the home page. It returns nil when the
// account has no confirmed second factor, so the caller signs in as usual.
func u002BeginChallenge(r *web.Request, user *models.User, remember bool) *web.Response {
	if user.TwoFactorSecret == nil || user.TwoFactorConfirmedAt == nil {
		return nil
	}

	r.Session().Put(u002SessionLoginKey, user.ID)
	r.Session().Put(u002SessionRememberKey, remember)

	if r.ExpectsJSON() {
		return web.JSON(map[string]bool{"two_factor": true})
	}

	return web.RedirectRoute("two-factor.login")
}

// U002ChallengeShow answers GET /two-factor-challenge.
func U002ChallengeShow(r *web.Request) *web.Response {
	if _, found, err := u002ChallengedUser(r); err != nil {
		return web.Fail(err)
	} else if !found {
		return web.RedirectRoute("login")
	}

	return inertia.Render("auth/TwoFactorChallenge", nil)
}

// U002ChallengeStore answers POST /two-factor-challenge: a valid recovery code
// or one-time password opens the session, and a used recovery code is replaced.
func U002ChallengeStore(r *web.Request) *web.Response {
	user, found, err := u002ChallengedUser(r)
	if err != nil {
		return web.Fail(err)
	}
	if !found {
		return web.RedirectRoute("login")
	}
	// The account may have disabled its second factor between the password
	// check and this submission, so there is nothing left to challenge.
	if user.TwoFactorSecret == nil {
		r.Session().Forget(u002SessionLoginKey)

		return web.RedirectRoute("login")
	}

	if err := u002LimitChallenge(r, user.ID); err != nil {
		return web.Fail(err)
	}

	form, err := r.Bind[u002ChallengeFields]()
	if err != nil {
		return web.Fail(err)
	}

	encrypter, err := u002Encrypter(r)
	if err != nil {
		return web.Fail(err)
	}

	if form.RecoveryCode != "" {
		accepted, err := u002UseRecoveryCode(r, encrypter, user, form.RecoveryCode)
		if err != nil {
			return web.Fail(err)
		}
		if !accepted {
			return u002FailedChallenge(r, "recovery_code", "The provided two factor recovery code was invalid.")
		}
	} else if ok, err := u002ValidCode(r, encrypter, user, form.Code); err != nil {
		return web.Fail(err)
	} else if !ok {
		return u002FailedChallenge(r, "code", "The provided two factor authentication code was invalid.")
	}

	remember, _ := r.Session().Pull[bool](u002SessionRememberKey)
	r.Session().Forget(u002SessionLoginKey)

	if err := auth.Login(r, user, remember); err != nil {
		return web.Fail(fmt.Errorf("log in user %d after the second factor: %w", user.ID, err))
	}

	return auth.RedirectIntended(homePath)
}

// u002ChallengedUser reads the account the session is challenging. found is
// false when no password check is pending or the account no longer exists.
func u002ChallengedUser(r *web.Request) (*models.User, bool, error) {
	id, pending := r.Session().Value[int64](u002SessionLoginKey)
	if !pending {
		return nil, false, nil
	}

	user, err := model.Query[models.User]().Where("id", "=", id).First(r)
	if err != nil {
		if db.IsNotFound(err) {
			return nil, false, nil
		}

		return nil, false, fmt.Errorf("load challenged user %d: %w", id, err)
	}

	return &user, true, nil
}

// u002LimitChallenge counts a challenge attempt for the challenged account, as
// the PHP 'two-factor' limiter does.
func u002LimitChallenge(r *web.Request, userID int64) error {
	key := "two-factor:" + u001UserID(userID)
	if _, err := rate.Attempt(r, key, rate.PerMinute(u002ChallengeLimit)); err != nil {
		return err
	}

	return nil
}

// u002FailedChallenge sends the browser back to the challenge page with the
// error Fortify reports for that field.
func u002FailedChallenge(r *web.Request, field, message string) *web.Response {
	if r.ExpectsJSON() {
		return web.Invalid(field, message)
	}

	return web.RedirectRoute("two-factor.login").WithError(field, message)
}

// u002ValidCode reports whether code is the account's current one-time
// password. A code cannot be accepted twice: Fortify remembers the step each
// code matched in the cache for a minute.
func u002ValidCode(r *web.Request, encrypter *phpcrypt.Encrypter, user *models.User, code string) (bool, error) {
	secret, err := u002Secret(encrypter, user)
	if err != nil {
		return false, err
	}

	usedStep := twofactor.NoStep
	if previous, found, err := cache.Get[int64](r, u002UsedCodeKey(code)); err != nil {
		return false, fmt.Errorf("read the used two-factor code: %w", err)
	} else if found {
		usedStep = previous
	}

	step, valid, err := twofactor.Verify(secret, code, date.Now(r), usedStep)
	if err != nil {
		// A malformed code is an invalid code, not a server error.
		return false, nil
	}
	if !valid {
		return false, nil
	}

	if err := cache.Put(r, u002UsedCodeKey(code), step, time.Duration(twofactor.Window)*time.Minute); err != nil {
		return false, fmt.Errorf("remember the used two-factor code: %w", err)
	}

	return true, nil
}

// u002UsedCodeKey is Fortify's cache key for a code it already accepted.
func u002UsedCodeKey(code string) string {
	sum := md5.Sum([]byte(code))

	return "fortify.2fa_codes." + hex.EncodeToString(sum[:])
}

// u002UseRecoveryCode consumes a recovery code: the used code is replaced with
// a fresh one, as Fortify's replaceRecoveryCode does. It reports whether code
// was one of the account's codes.
func u002UseRecoveryCode(r *web.Request, encrypter *phpcrypt.Encrypter, user *models.User, code string) (bool, error) {
	codes, err := u002RecoveryCodes(encrypter, user)
	if err != nil {
		return false, err
	}

	index := twofactor.MatchesRecoveryCode(codes, code)
	if index < 0 {
		return false, nil
	}

	replacement, err := twofactor.RecoveryCode()
	if err != nil {
		return false, err
	}
	codes[index] = replacement

	if err := u002SaveRecoveryCodes(r, encrypter, user, codes); err != nil {
		return false, err
	}

	return true, nil
}

// u002EnableFields reads the optional force switch of the enable endpoint.
type u002EnableFields struct {
	Force bool `json:"force"`
}

// U002Enable answers POST /user/two-factor-authentication: the account gets a
// secret and eight recovery codes, unless it already has a secret.
func U002Enable(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.Fail(auth.ErrUnauthenticated)
	}

	form, err := r.Bind[u002EnableFields]()
	if err != nil {
		return web.Fail(err)
	}
	if user.TwoFactorSecret != nil && !form.Force {
		return u002TwoFactorResponse(r, "two-factor-authentication-enabled")
	}

	encrypter, err := u002Encrypter(r)
	if err != nil {
		return web.Fail(err)
	}

	secret, err := twofactor.GenerateSecret(twofactor.SecretLength)
	if err != nil {
		return web.Fail(err)
	}
	codes, err := twofactor.RecoveryCodes(twofactor.RecoveryCodeCount)
	if err != nil {
		return web.Fail(err)
	}

	encryptedSecret, err := u002EncryptString(encrypter, secret)
	if err != nil {
		return web.Fail(err)
	}
	encryptedCodes, err := u002EncryptRecoveryCodes(encrypter, codes)
	if err != nil {
		return web.Fail(err)
	}

	if err := models.F14Update(r, user, db.Values{
		"two_factor_secret":         encryptedSecret,
		"two_factor_recovery_codes": encryptedCodes,
	}); err != nil {
		return web.Fail(fmt.Errorf("enable two-factor authentication for user %d: %w", user.ID, err))
	}

	audit.LogRequest(r, "auth.user.two_factor_enabled", u002AuthContext(r, user), models.AuditLevelInfo)

	return u002TwoFactorResponse(r, "two-factor-authentication-enabled")
}

// U002Disable answers DELETE /user/two-factor-authentication: the secret,
// the recovery codes, and the confirmation are cleared.
func U002Disable(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.Fail(auth.ErrUnauthenticated)
	}

	if user.TwoFactorSecret == nil && user.TwoFactorRecoveryCodes == nil && user.TwoFactorConfirmedAt == nil {
		return u002TwoFactorResponse(r, "two-factor-authentication-disabled")
	}

	if err := models.F14Update(r, user, db.Values{
		"two_factor_secret":         nil,
		"two_factor_recovery_codes": nil,
		"two_factor_confirmed_at":   nil,
	}); err != nil {
		return web.Fail(fmt.Errorf("disable two-factor authentication for user %d: %w", user.ID, err))
	}

	audit.LogRequest(r, "auth.user.two_factor_disabled", u002AuthContext(r, user), models.AuditLevelInfo)

	return u002TwoFactorResponse(r, "two-factor-authentication-disabled")
}

// u002ConfirmFields is the form that confirms a scanned secret.
type u002ConfirmFields struct {
	Code string `json:"code"`
}

// U002Confirm answers POST /user/confirmed-two-factor-authentication.
func U002Confirm(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.Fail(auth.ErrUnauthenticated)
	}

	form, err := r.Bind[u002ConfirmFields]()
	if err != nil {
		return web.Fail(err)
	}

	encrypter, err := u002Encrypter(r)
	if err != nil {
		return web.Fail(err)
	}
	if user.TwoFactorSecret == nil || form.Code == "" {
		return u002InvalidConfirmCode(r)
	}

	secret, err := u002Secret(encrypter, user)
	if err != nil {
		return web.Fail(err)
	}
	if _, valid, err := twofactor.Verify(secret, form.Code, date.Now(r), twofactor.NoStep); err != nil || !valid {
		return u002InvalidConfirmCode(r)
	}

	if err := models.F14Update(r, user, db.Values{"two_factor_confirmed_at": date.Now(r)}); err != nil {
		return web.Fail(fmt.Errorf("confirm two-factor authentication for user %d: %w", user.ID, err))
	}

	audit.LogRequest(r, "auth.user.two_factor_confirmed", u002AuthContext(r, user), models.AuditLevelInfo)

	return u002TwoFactorResponse(r, u002StatusConfirmed)
}

// u002InvalidConfirmCode answers a confirm attempt with a code that does not
// match, as Fortify's confirmTwoFactorAuthentication error bag does.
func u002InvalidConfirmCode(r *web.Request) *web.Response {
	message := "The provided two factor authentication code was invalid."
	if r.ExpectsJSON() {
		return web.Invalid("code", message)
	}

	return web.Back().WithError("code", message)
}

// U002QRCode answers GET /user/two-factor-qr-code with the SVG of the account's
// setup QR code, or an empty list before it has a secret.
func U002QRCode(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.Fail(auth.ErrUnauthenticated)
	}
	if user.TwoFactorSecret == nil {
		return web.JSON([]any{})
	}

	encrypter, err := u002Encrypter(r)
	if err != nil {
		return web.Fail(err)
	}
	secret, err := u002Secret(encrypter, user)
	if err != nil {
		return web.Fail(err)
	}

	url := twofactor.QRCodeURL(config.From(r).App.Name, user.Email, secret)
	svg, err := twofactor.SVG(url, 192)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]string{"svg": svg, "url": url})
}

// U002SecretKey answers GET /user/two-factor-secret-key.
func U002SecretKey(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.Fail(auth.ErrUnauthenticated)
	}
	if user.TwoFactorSecret == nil {
		return web.Fail(&web.Error{Status: 404, Message: "Two factor authentication has not been enabled."})
	}

	encrypter, err := u002Encrypter(r)
	if err != nil {
		return web.Fail(err)
	}
	secret, err := u002Secret(encrypter, user)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]string{"secretKey": secret})
}

// U002RecoveryCodes answers GET /user/two-factor-recovery-codes.
func U002RecoveryCodes(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.Fail(auth.ErrUnauthenticated)
	}
	if user.TwoFactorSecret == nil || user.TwoFactorRecoveryCodes == nil {
		return web.JSON([]any{})
	}

	encrypter, err := u002Encrypter(r)
	if err != nil {
		return web.Fail(err)
	}
	codes, err := u002RecoveryCodes(encrypter, user)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(codes)
}

// U002RegenerateRecoveryCodes answers POST /user/two-factor-recovery-codes.
func U002RegenerateRecoveryCodes(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.Fail(auth.ErrUnauthenticated)
	}

	encrypter, err := u002Encrypter(r)
	if err != nil {
		return web.Fail(err)
	}
	codes, err := twofactor.RecoveryCodes(twofactor.RecoveryCodeCount)
	if err != nil {
		return web.Fail(err)
	}
	if err := u002SaveRecoveryCodes(r, encrypter, user, codes); err != nil {
		return web.Fail(err)
	}

	audit.LogRequest(r, "auth.user.recovery_codes_regenerated", u002AuthContext(r, user), models.AuditLevelInfo)

	return u002TwoFactorResponse(r, "recovery-codes-generated")
}

// u002TwoFactorResponse renders the body Fortify's two-factor responses
// return: an empty JSON body for an API client, or a redirect back with a
// status for the browser.
func u002TwoFactorResponse(r *web.Request, status string) *web.Response {
	if r.WantsJSON() {
		return web.JSON("")
	}

	return web.Back().With("status", status)
}

// u002AuthContext is the audit context of an account event, as
// EventServiceProvider::authContext builds it.
func u002AuthContext(r *web.Request, user *models.User) map[string]any {
	context := map[string]any{
		"resource":    "user",
		"user_name":   user.Name,
		"actor_id":    user.ID,
		"actor_name":  user.Name,
		"actor_email": user.Email,
	}
	if teamID, found := r.Session().Value[int64](u001SessionTeamKey + ".id"); found {
		context["team_id"] = teamID
	}

	return context
}

// u002Encrypter returns the encrypter of the application key, the one Fortify's
// currentEncrypter() uses for the two-factor columns.
func u002Encrypter(r *web.Request) (*phpcrypt.Encrypter, error) {
	app := config.From(r).App

	encrypter, err := phpcrypt.New(app.Key, app.PreviousKeys, app.Cipher.String())
	if err != nil {
		return nil, fmt.Errorf("build the application encrypter: %w", err)
	}

	return encrypter, nil
}

// u002EncryptString encrypts value the way Fortify's encrypt() does: a
// serialize()d string inside a Laravel envelope.
func u002EncryptString(encrypter *phpcrypt.Encrypter, value string) (string, error) {
	encrypted, err := encrypter.EncryptString(phpserialize.String(value))
	if err != nil {
		return "", fmt.Errorf("encrypt a two-factor value: %w", err)
	}

	return encrypted, nil
}

// u002DecryptString decrypts a two-factor column.
func u002DecryptString(encrypter *phpcrypt.Encrypter, column string) (string, error) {
	plaintext, err := encrypter.DecryptString(column)
	if err != nil {
		return "", fmt.Errorf("decrypt a two-factor column: %w", err)
	}

	value, err := phpserialize.ParseString(plaintext)
	if err != nil {
		return "", err
	}

	return value, nil
}

// u002Secret returns the account's TOTP secret.
func u002Secret(encrypter *phpcrypt.Encrypter, user *models.User) (string, error) {
	if user.TwoFactorSecret == nil {
		return "", fmt.Errorf("user %d has no two-factor secret", user.ID)
	}

	return u002DecryptString(encrypter, *user.TwoFactorSecret)
}

// u002RecoveryCodes returns the account's decrypted recovery codes.
func u002RecoveryCodes(encrypter *phpcrypt.Encrypter, user *models.User) ([]string, error) {
	if user.TwoFactorRecoveryCodes == nil {
		return nil, nil
	}

	encoded, err := u002DecryptString(encrypter, *user.TwoFactorRecoveryCodes)
	if err != nil {
		return nil, err
	}

	var codes []string
	if err := json.Unmarshal([]byte(encoded), &codes); err != nil {
		return nil, fmt.Errorf("decode the recovery codes of user %d: %w", user.ID, err)
	}

	return codes, nil
}

// u002EncryptRecoveryCodes encrypts the JSON list Fortify stores.
func u002EncryptRecoveryCodes(encrypter *phpcrypt.Encrypter, codes []string) (string, error) {
	encoded, err := json.Marshal(codes)
	if err != nil {
		return "", fmt.Errorf("encode the recovery codes: %w", err)
	}

	return u002EncryptString(encrypter, string(encoded))
}

// u002SaveRecoveryCodes stores a replacement list of recovery codes.
func u002SaveRecoveryCodes(r *web.Request, encrypter *phpcrypt.Encrypter, user *models.User, codes []string) error {
	encrypted, err := u002EncryptRecoveryCodes(encrypter, codes)
	if err != nil {
		return err
	}

	if err := models.F14Update(r, user, db.Values{"two_factor_recovery_codes": encrypted}); err != nil {
		return fmt.Errorf("save the recovery codes of user %d: %w", user.ID, err)
	}

	return nil
}
