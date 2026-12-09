package models

import (
	"context"
	"fmt"

	"go.laravel.com/model"
)

// U001PasswordRegistrationAllowed reports whether a visitor may create an
// account with a password, as InstanceSettings::isPasswordRegistrationAllowed
// does: registration must be on, and when the instance hides registration in
// favour of OAuth, no OAuth provider may be enabled.
func (s *InstanceSettings) U001PasswordRegistrationAllowed(ctx context.Context) (bool, error) {
	if !s.IsRegistrationEnabled {
		return false, nil
	}
	if !s.DisableRegistrationWhenOauthEnabled {
		return true, nil
	}

	enabled, err := model.Query[OauthSetting]().Where("enabled", "=", true).Exists(ctx)
	if err != nil {
		return false, fmt.Errorf("load the enabled OAuth providers: %w", err)
	}

	return !enabled, nil
}
