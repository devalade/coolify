package passkeys

import (
	"fmt"
	"net/http"
	"strconv"

	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/internal/webauthn"
	"app/models"
)

// u003RegistrationRequest is the body of POST /user/passkeys.
type u003RegistrationRequest struct {
	Name       string                     `json:"name"`
	Credential webauthn.CredentialPayload `json:"credential"`
}

func (f *u003RegistrationRequest) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Name, rule.Required, rule.Max(255)))
}

// RegistrationOptions answers GET /user/passkeys/options with a challenge for a
// new passkey of the signed-in user.
func RegistrationOptions(r *web.Request) *web.Response {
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

	exclude, err := u003Descriptors(r, user.ID)
	if err != nil {
		return web.Fail(err)
	}
	options, err := webauthn.NewCreationOptions(*rp, u003User(r, user), exclude)
	if err != nil {
		return web.Fail(err)
	}
	if err := u003RememberOptions(r, webauthn.RegistrationOptionsKey, options); err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"options": options})
}

// Store answers POST /user/passkeys: it validates the attestation and stores the
// credential.
func Store(r *web.Request) *web.Response {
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

	form, err := r.Validate[u003RegistrationRequest]()
	if err != nil {
		return web.Fail(err)
	}
	if !u003HasCredential(u003CredentialRequest{Credential: form.Credential}) {
		return web.Invalid("credential", "Invalid credential format.")
	}

	options, ok := u003PullOptions[webauthn.CreationOptions](r, webauthn.RegistrationOptionsKey)
	if !ok {
		return web.Invalid("credential", "Passkey registration session expired. Please try again.")
	}

	record, err := webauthn.ValidateRegistration(*rp, options, form.Credential)
	if err != nil {
		return u003Invalid(err)
	}

	exists, err := model.Query[models.Passkey]().WhereEq("credential_id", record.PublicKeyCredentialID).Exists(r)
	if err != nil {
		return web.Fail(fmt.Errorf("look for the passkey of the credential: %w", err))
	}
	if exists {
		return web.Invalid("credential", "Unable to register this passkey.")
	}

	passkey := models.Passkey{
		UserID:       user.ID,
		Name:         form.Name,
		CredentialID: record.PublicKeyCredentialID,
		Credential:   record.Column(),
	}
	if err := model.Create(r, &passkey); err != nil {
		return web.Fail(fmt.Errorf("store the passkey of user %d: %w", user.ID, err))
	}

	u003Audit(r, "auth.user.passkey_registered", user)

	if !r.WantsJSON() {
		return web.Back().With("status", "passkey-registered")
	}

	return web.JSON(map[string]any{
		"status": "passkey-registered",
		"id":     strconv.FormatInt(passkey.ID, 10),
		"name":   passkey.Name,
	})
}

// Destroy answers DELETE /user/passkeys/{passkey}, refusing a passkey of
// another account.
func Destroy(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return u003Unauthenticated()
	}

	id, err := r.PathInt("passkey")
	if err != nil {
		return web.Fail(err)
	}

	passkey, err := model.Find[models.Passkey](r, id)
	if err != nil {
		return web.Fail(&web.Error{Status: http.StatusNotFound})
	}
	if passkey.UserID != user.ID {
		return web.Abort(http.StatusForbidden)
	}

	if err := model.Delete(r, &passkey); err != nil {
		return web.Fail(fmt.Errorf("delete passkey %d: %w", passkey.ID, err))
	}

	u003Audit(r, "auth.user.passkey_deleted", user)

	if !r.WantsJSON() {
		return web.Back().With("status", "passkey-deleted")
	}

	return web.JSON(map[string]string{"status": "passkey-deleted"})
}
