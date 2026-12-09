package policies

import (
	"context"

	"go.laravel.com/auth"

	"app/models"
)

// ViewInstanceSettings reports whether the user may read the instance
// settings. Only an instance admin, an admin or owner of the root team, may.
func ViewInstanceSettings(_ *models.InstanceSettings) auth.Ability[models.User] {
	return instanceAdministration()
}

// UpdateInstanceSettings reports whether the user may change the instance
// settings.
func UpdateInstanceSettings(_ *models.InstanceSettings) auth.Ability[models.User] {
	return instanceAdministration()
}

func instanceAdministration() auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := user.IsInstanceAdmin(ctx)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}
