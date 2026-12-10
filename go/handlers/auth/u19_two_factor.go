package auth

import (
	"fmt"

	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/web"

	"app/internal/twofactor"
	"app/models"
)

// U19TwoFactorSetup is what the profile page shows while an account has a
// secret that no code has confirmed yet.
type U19TwoFactorSetup struct {
	SVG string
	URL string
	Key string
}

// U19Setup builds the QR code, setup URL, and manual key of the account's
// secret. It returns nil when the account has no secret.
func U19Setup(r *web.Request, user *models.User) (*U19TwoFactorSetup, error) {
	if user.TwoFactorSecret == nil {
		return nil, nil
	}

	encrypter, err := u002Encrypter(r)
	if err != nil {
		return nil, err
	}
	secret, err := u002Secret(encrypter, user)
	if err != nil {
		return nil, err
	}

	url := twofactor.QRCodeURL(config.From(r).App.Name, user.Email, secret)
	svg, err := twofactor.SVG(url, 192)
	if err != nil {
		return nil, fmt.Errorf("draw the two-factor QR code: %w", err)
	}

	return &U19TwoFactorSetup{SVG: svg, URL: url, Key: secret}, nil
}

// U19RecoveryCodes returns the account's recovery codes.
func U19RecoveryCodes(r *web.Request, user *models.User) ([]string, error) {
	encrypter, err := u002Encrypter(r)
	if err != nil {
		return nil, err
	}

	return u002RecoveryCodes(encrypter, user)
}

// U19ConfirmPassword remembers a password check for the session, as the
// password.confirm page does, so the Fortify routes behind that middleware accept
// the next requests of the profile page.
func U19ConfirmPassword(r *web.Request) {
	r.Session().Put(u001PasswordConfirmedKey, date.Now(r).Unix())
}
