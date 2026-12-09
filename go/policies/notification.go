package policies

import (
	"context"

	"go.laravel.com/auth"

	"app/models"
)

// ViewNotificationSettings reports whether the user may read the notification
// settings of the team. The caller loads the row and passes the team of it.
func ViewNotificationSettings(teamID int64) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		member, err := memberOfTeam(ctx, user, teamID)
		if err != nil {
			return err
		}

		return auth.Allow(member)
	}
}

// UpdateNotificationSettings reports whether the user may change the
// notification settings of the team.
func UpdateNotificationSettings(teamID int64) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := user.IsAdminOfTeam(ctx, teamID)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}

// ManageNotificationSettings reports whether the user may create, change, and
// delete the notification settings of the team.
func ManageNotificationSettings(teamID int64) auth.Ability[models.User] {
	return UpdateNotificationSettings(teamID)
}

// SendTestNotification reports whether the user may send a test notification
// through the settings of the team.
func SendTestNotification(teamID int64) auth.Ability[models.User] {
	return UpdateNotificationSettings(teamID)
}
