package policies

import (
	"context"

	"go.laravel.com/auth"

	"app/models"
)

// ViewAnyService reports whether the user may list services.
func ViewAnyService() auth.Ability[models.User] {
	return func(_ context.Context, _ *models.User) error {
		return auth.Allow(true)
	}
}

// ViewService reports whether the user may open the service.
func ViewService(service *models.Service) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := NewResolver(ctx).AllowsResource(ctx, user, LevelRead, service)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}

// CreateServiceInEnvironment reports whether the user may create a service in
// the environment.
func CreateServiceInEnvironment(environment *models.Environment) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := NewResolver(ctx).AllowsEnvironment(ctx, user, LevelWrite, environment)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}

// CreateService reports whether the user may create a service without an
// environment, which needs write access on the whole current team.
func CreateService(teamID int64) auth.Ability[models.User] {
	return CreateProject(teamID)
}

// UpdateService reports whether the user may change the service.
func UpdateService(service *models.Service) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := NewResolver(ctx).AllowsResource(ctx, user, LevelWrite, service)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}

// DeleteService reports whether the user may delete the service.
func DeleteService(service *models.Service) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := NewResolver(ctx).AllowsResource(ctx, user, LevelDelete, service)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}

// RestoreService reports whether the user may restore a deleted service.
// Services are never restored.
func RestoreService(_ *models.Service) auth.Ability[models.User] {
	return denyEverything()
}

// ForceDeleteService reports whether the user may delete a service
// permanently. Services are never force-deleted.
func ForceDeleteService(_ *models.Service) auth.Ability[models.User] {
	return denyEverything()
}

// StopService reports whether the user may stop the service.
func StopService(service *models.Service) auth.Ability[models.User] {
	return DeployService(service)
}

// ViewServiceSensitive reports whether the user may read secret values, such
// as environment variable values.
func ViewServiceSensitive(service *models.Service) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := NewResolver(ctx).AllowsResource(ctx, user, LevelReadSensitive, service)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}

// ManageServiceEnvironment reports whether the user may manage the environment
// variables of the service.
func ManageServiceEnvironment(service *models.Service) auth.Ability[models.User] {
	return UpdateService(service)
}

// UploadServiceBackup reports whether the user may upload a backup archive for
// a database within the service.
func UploadServiceBackup(service *models.Service) auth.Ability[models.User] {
	return UpdateService(service)
}

// DeployService reports whether the user may deploy the service, or run a
// lifecycle action on it.
func DeployService(service *models.Service) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := NewResolver(ctx).AllowsResource(ctx, user, LevelDeploy, service)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}
