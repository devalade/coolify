package passkeys

import (
	"database/sql"
	"errors"
	"fmt"

	"go.laravel.com/auth"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/webauthn"
	"app/models"
)

// u003CredentialRequest is the body a browser posts after a ceremony.
type u003CredentialRequest struct {
	Credential webauthn.CredentialPayload `json:"credential"`
	Remember   bool                       `json:"remember"`
}

// u003HasCredential reports whether a posted body names a public key
// credential, as the package's request rules require.
func u003HasCredential(request u003CredentialRequest) bool {
	return request.Credential.ID != "" &&
		request.Credential.RawID != "" &&
		request.Credential.Type == "public-key" &&
		len(request.Credential.Response) > 0
}

// u003PasskeyFor finds the stored passkey a ceremony names.
func u003PasskeyFor(r *web.Request, credentialID []byte) (*models.Passkey, error) {
	passkey, err := model.Query[models.Passkey]().WhereEq("credential_id", webauthn.Encode(credentialID)).First(r)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load the passkey of the credential: %w", err)
	}

	return &passkey, nil
}

// u003Verify checks an assertion and stores the updated credential, as
// VerifyPasskey does.
func u003Verify(r *web.Request, rp *webauthn.RelyingParty, passkey *models.Passkey, options webauthn.RequestOptions, request u003CredentialRequest) error {
	record, err := webauthn.ParseRecord(passkey.Credential.V)
	if err != nil {
		return err
	}

	record, err = webauthn.ValidateAssertion(*rp, record, options, request.Credential)
	if err != nil {
		return err
	}

	if err := model.Update(r, passkey, db.Values{
		"credential":   record.Column(),
		"last_used_at": date.Now(r),
	}); err != nil {
		return fmt.Errorf("store the verified passkey %d: %w", passkey.ID, err)
	}

	return nil
}

// LoginOptions answers GET /passkeys/login/options with a challenge for a
// discoverable passkey.
func LoginOptions(r *web.Request) *web.Response {
	if err := u003Throttle(r); err != nil {
		return web.Fail(err)
	}

	rp, err := u003RelyingParty(r)
	if err != nil {
		return web.Fail(err)
	}

	options, err := webauthn.NewRequestOptions(*rp, nil)
	if err != nil {
		return web.Fail(err)
	}
	if err := u003RememberOptions(r, webauthn.VerificationOptionsKey, options); err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"options": options})
}

// Login answers POST /passkeys/login: it verifies the assertion, signs the
// passkey's user in, and sets the session team.
func Login(r *web.Request) *web.Response {
	if err := u003Throttle(r); err != nil {
		return web.Fail(err)
	}

	rp, err := u003RelyingParty(r)
	if err != nil {
		return web.Fail(err)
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
	if passkey == nil {
		return web.Invalid("credential", "Passkey not recognized. It may have been removed from your account.")
	}

	if err := u003Verify(r, rp, passkey, options, request); err != nil {
		return u003Invalid(err)
	}

	user, err := model.Find[models.User](r, passkey.UserID)
	if err != nil {
		return web.Fail(fmt.Errorf("load the user of passkey %d: %w", passkey.ID, err))
	}

	if err := auth.Login(r, &user, request.Remember); err != nil {
		return web.Fail(fmt.Errorf("log in user %d with a passkey: %w", user.ID, err))
	}
	r.Session().Regenerate()

	team, err := u003ResolveTeam(r, user.ID)
	if err != nil {
		return web.Fail(err)
	}
	u003RememberTeam(r, team)

	u003Audit(r, "auth.user.passkey_verified", &user)

	return u003LoggedIn(r)
}
