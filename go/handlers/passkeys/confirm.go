package passkeys

import (
	"go.laravel.com/date"
	"go.laravel.com/web"

	"app/internal/webauthn"
	"app/models"
)

// u003PasswordConfirmedKey is the session key Laravel's RequirePassword
// middleware reads.
const u003PasswordConfirmedKey = "auth.password_confirmed_at"

// ConfirmOptions answers GET /passkeys/confirm/options with a challenge that
// names the signed-in user's own credentials.
func ConfirmOptions(r *web.Request) *web.Response {
	if err := u003Throttle(r); err != nil {
		return web.Fail(err)
	}

	rp, err := u003RelyingParty(r)
	if err != nil {
		return web.Fail(err)
	}

	user := models.CurrentUser(r.Context())
	if user == nil {
		return u003Unauthenticated()
	}

	allow, err := u003Descriptors(r, user.ID)
	if err != nil {
		return web.Fail(err)
	}
	options, err := webauthn.NewRequestOptions(*rp, allow)
	if err != nil {
		return web.Fail(err)
	}
	if err := u003RememberOptions(r, webauthn.VerificationOptionsKey, options); err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"options": options})
}

// Confirm answers POST /passkeys/confirm: a passkey proves the password, so the
// secure area opens for another three hours.
func Confirm(r *web.Request) *web.Response {
	if err := u003Throttle(r); err != nil {
		return web.Fail(err)
	}

	rp, err := u003RelyingParty(r)
	if err != nil {
		return web.Fail(err)
	}

	user := models.CurrentUser(r.Context())
	if user == nil {
		return u003Unauthenticated()
	}

	var request u003CredentialRequest
	if err := r.BindInto(&request); err != nil {
		return web.Fail(err)
	}
	if !u003HasCredential(request) {
		return web.Invalid("credential", "Invalid credential format.")
	}

	options, ok := u003PullOptions[webauthn.RequestOptions](r, webauthn.VerificationOptionsKey)
	if !ok {
		return web.Invalid("credential", "Passkey verification session expired. Please try again.")
	}

	credentialID, err := request.Credential.CredentialID()
	if err != nil {
		return u003Invalid(err)
	}
	passkey, err := u003PasskeyFor(r, credentialID)
	if err != nil {
		return web.Fail(err)
	}
	if passkey == nil || passkey.UserID != user.ID {
		return web.Invalid("credential", "Passkey not recognized. It may have been removed from your account.")
	}

	if err := u003Verify(r, rp, passkey, options, request); err != nil {
		return u003Invalid(err)
	}

	r.Session().Put(u003PasswordConfirmedKey, date.Now(r).Unix())

	u003Audit(r, "auth.user.passkey_verified", user)

	if r.WantsJSON() {
		return web.JSON(map[string]string{"redirect": u003Intended(r, r.Root()+u003Home)})
	}

	return web.Redirect(u003Intended(r, u003Home))
}
