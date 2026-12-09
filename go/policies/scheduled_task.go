package policies

import (
	"context"

	"go.laravel.com/auth"

	"app/models"
)

// ViewAnyScheduledTask reports whether the user may list scheduled tasks.
func ViewAnyScheduledTask() auth.Ability[models.User] {
	return func(_ context.Context, _ *models.User) error {
		return auth.Allow(true)
	}
}

// ViewScheduledTask reports whether the user may read the task, which needs
// view on its application or service. A task without a visible parent needs
// team-wide read.
func ViewScheduledTask(task *models.ScheduledTask) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		resource, err := taskResource(ctx, task)
		if err != nil {
			return err
		}
		if resource == nil {
			allowed, err := NewResolver(ctx).AllowsTeamWide(ctx, user, LevelRead, task.TeamID)
			if err != nil {
				return err
			}

			return auth.Allow(allowed)
		}

		allowed, err := allowsResourceAbility(ctx, user, "view", resource)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}

// CreateScheduledTask reports whether the user may add a task in the current
// team, which needs a team admin or owner.
func CreateScheduledTask(teamID int64) auth.Ability[models.User] {
	return CreateApplicationPreview(teamID)
}

// UpdateScheduledTask reports whether the user may change the task, which
// needs update on its application or service. A task without a visible parent
// needs a team admin or owner.
func UpdateScheduledTask(task *models.ScheduledTask) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := canChangeTask(ctx, user, task)
		if err != nil {
			return err
		}
		if !allowed {
			return auth.Deny("You need at least admin or owner permissions to update this scheduled task.")
		}

		return nil
	}
}

// DeleteScheduledTask reports whether the user may delete the task.
func DeleteScheduledTask(task *models.ScheduledTask) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := canChangeTask(ctx, user, task)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}

// RestoreScheduledTask reports whether the user may restore a deleted task.
// Tasks are never restored.
func RestoreScheduledTask(_ *models.ScheduledTask) auth.Ability[models.User] {
	return denyEverything()
}

// ForceDeleteScheduledTask reports whether the user may delete a task
// permanently. Tasks are never force-deleted.
func ForceDeleteScheduledTask(_ *models.ScheduledTask) auth.Ability[models.User] {
	return denyEverything()
}

func canChangeTask(ctx context.Context, user *models.User, task *models.ScheduledTask) (bool, error) {
	resource, err := taskResource(ctx, task)
	if err != nil {
		return false, err
	}
	if resource == nil {
		return user.IsAdminOfTeam(ctx, task.TeamID)
	}

	return allowsResourceAbility(ctx, user, "update", resource)
}

// taskResource returns the application or service of a task, or nil when it
// has neither.
func taskResource(ctx context.Context, task *models.ScheduledTask) (models.Resource, error) {
	application, err := m17Optional[models.Application](ctx, "applications", task.ApplicationID)
	if err != nil {
		return nil, err
	}
	if application != nil {
		return application, nil
	}

	service, err := m17Optional[models.Service](ctx, "services", task.ServiceID)
	if err != nil {
		return nil, err
	}
	if service != nil {
		return service, nil
	}

	return nil, nil
}
