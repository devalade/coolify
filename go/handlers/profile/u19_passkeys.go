package profile

import (
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	authhandlers "app/handlers/auth"
	"app/handlers/passkeys"
	"app/models"
)

// u19PasskeysOn answers 404 when the instance has passkeys turned off.
func u19PasskeysOn(r *web.Request) *web.Response {
	settings, err := models.InstanceSettingsFor(r)
	if err != nil {
		return web.Fail(fmt.Errorf("load the instance settings: %w", err))
	}
	if !settings.IsPasskeyEnabled {
		return web.Abort(http.StatusNotFound)
	}

	return nil
}

// U19StartPasskey answers POST /profile/passkeys/start: the password check that
// the password.confirm page does in PHP, then the form that adds a passkey.
func U19StartPasskey(r *web.Request) *web.Response {
	user, denied := u19User(r)
	if denied != nil {
		return denied
	}
	if off := u19PasskeysOn(r); off != nil {
		return off
	}
	form, err := r.Bind[u19PasswordRequest]()
	if err != nil {
		return web.Fail(err)
	}

	asks, err := u19AsksPassword(r, user, false)
	if err != nil {
		return web.Fail(err)
	}
	if wrong := u19CheckPassword(r, user, form.Password, false); wrong != nil {
		return wrong
	}
	if asks {
		authhandlers.U19ConfirmPassword(r)
	}
	r.Session().Put(u19PasskeyFormFlag, true)

	return web.Back()
}

// U19PasskeyConfirm answers GET /profile/passkeys/confirm behind the password
// confirmation: the profile opens with the form that adds a passkey.
func U19PasskeyConfirm(r *web.Request) *web.Response {
	if off := u19PasskeysOn(r); off != nil {
		return off
	}
	r.Session().Put(u19PasskeyFormFlag, true)

	return web.Redirect("/profile")
}

// U19PasskeyRegistered answers POST /profile/passkeys/registered: the browser
// stored a passkey through POST /user/passkeys, and the page says so.
func U19PasskeyRegistered(r *web.Request) *web.Response {
	if _, denied := u19User(r); denied != nil {
		return denied
	}
	u19Toast(r, u19ToastSuccess, "Passkey added.")

	return web.Back()
}

// U19RenameRequest is the form that renames a passkey.
type U19RenameRequest struct {
	Name string `json:"name"`
}

// u19Passkey finds a passkey of the signed-in user, or answers 404.
func u19Passkey(r *web.Request, user *models.User) (*models.Passkey, *web.Response) {
	id, err := r.PathInt("passkey")
	if err != nil {
		return nil, web.Abort(http.StatusNotFound)
	}
	passkey, err := model.Query[models.Passkey]().WhereEq("id", id).WhereEq("user_id", user.ID).First(r)
	if db.IsNotFound(err) {
		return nil, web.Abort(http.StatusNotFound)
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("load passkey %d: %w", id, err))
	}

	return &passkey, nil
}

// U19RenamePasskey answers PATCH /profile/passkeys/{passkey}.
func U19RenamePasskey(r *web.Request) *web.Response {
	user, denied := u19User(r)
	if denied != nil {
		return denied
	}
	if off := u19PasskeysOn(r); off != nil {
		return off
	}
	passkey, missing := u19Passkey(r, user)
	if missing != nil {
		return missing
	}

	form, err := r.Bind[U19RenameRequest]()
	if err != nil {
		return web.Fail(err)
	}
	form.Name = strings.TrimSpace(form.Name)
	switch {
	case form.Name == "":
		return web.Invalid("name", "The name field is required.")
	case utf8.RuneCountInString(form.Name) > 255:
		return web.Invalid("name", "The name field must not be greater than 255 characters.")
	}

	if err := model.Update(r, passkey, db.Values{"name": form.Name}); err != nil {
		return web.Fail(fmt.Errorf("rename passkey %d: %w", passkey.ID, err))
	}
	u19Toast(r, u19ToastSuccess, "Passkey renamed.")

	return web.Back()
}

// U19DestroyPasskey answers DELETE /profile/passkeys/{passkey} after the
// password check.
func U19DestroyPasskey(r *web.Request) *web.Response {
	user, denied := u19User(r)
	if denied != nil {
		return denied
	}
	if off := u19PasskeysOn(r); off != nil {
		return off
	}
	if _, missing := u19Passkey(r, user); missing != nil {
		return missing
	}
	form, err := r.Bind[u19PasswordRequest]()
	if err != nil {
		return web.Fail(err)
	}
	if wrong := u19CheckPassword(r, user, form.Password, true); wrong != nil {
		return wrong
	}

	response := passkeys.Destroy(r)
	u19Toast(r, u19ToastSuccess, "Passkey deleted.")

	return response
}
