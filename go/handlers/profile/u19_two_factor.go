package profile

import (
	"fmt"

	"go.laravel.com/model"
	"go.laravel.com/web"

	authhandlers "app/handlers/auth"
	"app/models"
)

// u19ChangeTwoFactor runs one of the Fortify two-factor actions for the
// signed-in user after the password check of the password.confirm middleware
// of the Fortify routes: the instance setting that turns off two-step
// confirmation does not skip it. A checked password counts as a password
// confirmation for the session, as on the confirm page.
func u19ChangeTwoFactor(r *web.Request, action func(*web.Request) *web.Response) *web.Response {
	user, denied := u19User(r)
	if denied != nil {
		return denied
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

	return action(r)
}

// U19EnableTwoFactor answers POST /profile/two-factor: the account gets a
// secret that the page shows as a QR code until a code from the authenticator
// confirms it.
func U19EnableTwoFactor(r *web.Request) *web.Response {
	return u19ChangeTwoFactor(r, authhandlers.U002Enable)
}

// U19DisableTwoFactor answers DELETE /profile/two-factor.
func U19DisableTwoFactor(r *web.Request) *web.Response {
	return u19ChangeTwoFactor(r, authhandlers.U002Disable)
}

// U19RegenerateRecoveryCodes answers POST /profile/two-factor/recovery-codes
// and shows the new codes on the next page.
func U19RegenerateRecoveryCodes(r *web.Request) *web.Response {
	return u19ChangeTwoFactor(r, func(r *web.Request) *web.Response {
		r.Session().Put(u19RecoveryFlag, true)

		return authhandlers.U002RegenerateRecoveryCodes(r)
	})
}

// U19ConfirmTwoFactor answers POST /profile/two-factor/confirm: the code of the
// authenticator turns the secret on, and the recovery codes show once.
func U19ConfirmTwoFactor(r *web.Request) *web.Response {
	user, denied := u19User(r)
	if denied != nil {
		return denied
	}
	wasOn := user.TwoFactorConfirmedAt != nil

	response := authhandlers.U002Confirm(r)
	if wasOn {
		return response
	}
	stored, err := model.Find[models.User](r, user.ID)
	if err != nil {
		return web.Fail(fmt.Errorf("reload user %d: %w", user.ID, err))
	}
	if stored.TwoFactorConfirmedAt != nil {
		r.Session().Put(u19RecoveryFlag, true)
	}

	return response
}
