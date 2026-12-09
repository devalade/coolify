package policies

import (
	"context"

	"go.laravel.com/auth"

	"app/models"
)

// ViewAnyServiceApplication reports whether the user may list the applications
// of a service.
func ViewAnyServiceApplication() auth.Ability[models.User] {
	return func(_ context.Context, _ *models.User) error {
		return auth.Allow(true)
	}
}

// ViewServiceApplication reports whether the user may read the application,
// which needs view on its service.
func ViewServiceApplication(application *models.ServiceApplication) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		service, err := loadService(ctx, application.Service, application.ServiceID)
		if err != nil {
			return err
		}
		if service == nil {
			return auth.Allow(false)
		}

		return ViewService(service)(ctx, user)
	}
}

// CreateServiceApplication reports whether the user may create an application
// in a service of the current team, which needs a team admin or owner.
func CreateServiceApplication(teamID int64) auth.Ability[models.User] {
	return CreateApplicationPreview(teamID)
}

// UpdateServiceApplication reports whether the user may change the
// application, which needs update on its service.
func UpdateServiceApplication(application *models.ServiceApplication) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		service, err := loadService(ctx, application.Service, application.ServiceID)
		if err != nil {
			return err
		}
		if service == nil {
			return auth.Allow(false)
		}

		return UpdateService(service)(ctx, user)
	}
}

// DeployServiceApplication reports whether the user may deploy, start, stop,
// or restart the parent service stack.
func DeployServiceApplication(application *models.ServiceApplication) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		service, err := loadService(ctx, application.Service, application.ServiceID)
		if err != nil {
			return err
		}
		if service == nil {
			return auth.Allow(false)
		}

		return DeployService(service)(ctx, user)
	}
}

// DeleteServiceApplication reports whether the user may delete the
// application, which needs delete on its service.
func DeleteServiceApplication(application *models.ServiceApplication) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		service, err := loadService(ctx, application.Service, application.ServiceID)
		if err != nil {
			return err
		}
		if service == nil {
			return auth.Allow(false)
		}

		return DeleteService(service)(ctx, user)
	}
}

// RestoreServiceApplication reports whether the user may restore a deleted
// service application. They are never restored.
func RestoreServiceApplication(_ *models.ServiceApplication) auth.Ability[models.User] {
	return denyEverything()
}

// ForceDeleteServiceApplication reports whether the user may delete a service
// application permanently. They are never force-deleted.
func ForceDeleteServiceApplication(_ *models.ServiceApplication) auth.Ability[models.User] {
	return denyEverything()
}
