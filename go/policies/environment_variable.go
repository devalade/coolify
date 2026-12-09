package policies

import (
	"context"

	"go.laravel.com/auth"

	"app/models"
)

// ViewAnyEnvironmentVariable reports whether the user may list environment
// variables.
func ViewAnyEnvironmentVariable() auth.Ability[models.User] {
	return func(_ context.Context, _ *models.User) error {
		return auth.Allow(true)
	}
}

// ViewEnvironmentVariable reports whether the user may list the variable,
// which needs view on the resource that owns it.
func ViewEnvironmentVariable(variable *models.EnvironmentVariable) auth.Ability[models.User] {
	return allowsOnResourceOfVariable(variable, "view")
}

// ViewEnvironmentVariableSensitive reports whether the user may read the value
// of the variable, which needs viewSensitive on its resource.
func ViewEnvironmentVariableSensitive(variable *models.EnvironmentVariable) auth.Ability[models.User] {
	return allowsOnResourceOfVariable(variable, "viewSensitive")
}

// CreateEnvironmentVariable reports whether the user may add a variable in the
// current team, which needs a team admin or owner.
func CreateEnvironmentVariable(teamID int64) auth.Ability[models.User] {
	return CreateApplicationPreview(teamID)
}

// UpdateEnvironmentVariable reports whether the user may change the variable,
// which needs manageEnvironment on its resource.
func UpdateEnvironmentVariable(variable *models.EnvironmentVariable) auth.Ability[models.User] {
	return allowsOnResourceOfVariable(variable, "manageEnvironment")
}

// DeleteEnvironmentVariable reports whether the user may delete the variable,
// which needs manageEnvironment on its resource.
func DeleteEnvironmentVariable(variable *models.EnvironmentVariable) auth.Ability[models.User] {
	return allowsOnResourceOfVariable(variable, "manageEnvironment")
}

// RestoreEnvironmentVariable reports whether the user may restore a deleted
// variable. Variables are never restored.
func RestoreEnvironmentVariable(_ *models.EnvironmentVariable) auth.Ability[models.User] {
	return denyEverything()
}

// ForceDeleteEnvironmentVariable reports whether the user may delete a
// variable permanently. Variables are never force-deleted.
func ForceDeleteEnvironmentVariable(_ *models.EnvironmentVariable) auth.Ability[models.User] {
	return denyEverything()
}

// ManageEnvironmentVariable reports whether the user may manage the variables
// of the resource that owns the variable.
func ManageEnvironmentVariable(variable *models.EnvironmentVariable) auth.Ability[models.User] {
	return allowsOnResourceOfVariable(variable, "manageEnvironment")
}

func allowsOnResourceOfVariable(variable *models.EnvironmentVariable, ability string) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		resource, err := resourceable(ctx, variable)
		if err != nil {
			return err
		}
		if resource == nil {
			return auth.Allow(false)
		}

		allowed, err := allowsResourceAbility(ctx, user, ability, resource)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}

// allowsResourceAbility checks an application or service ability on a
// resource, as Gate::forUser(...)->allows resolves it to the policy of the
// resource's model. A standalone database has one policy for every ability of
// this list.
func allowsResourceAbility(ctx context.Context, user *models.User, ability string, resource models.Resource) (bool, error) {
	var check auth.Ability[models.User]

	switch typed := resource.(type) {
	case *models.Application:
		switch ability {
		case "view":
			check = ViewApplication(typed)
		case "viewSensitive":
			check = ViewApplicationSensitive(typed)
		case "update":
			check = UpdateApplication(typed)
		case "delete":
			check = DeleteApplication(typed)
		case "manageEnvironment":
			check = ManageApplicationEnvironment(typed)
		}
	case *models.Service:
		switch ability {
		case "view":
			check = ViewService(typed)
		case "viewSensitive":
			check = ViewServiceSensitive(typed)
		case "update":
			check = UpdateService(typed)
		case "delete":
			check = DeleteService(typed)
		case "manageEnvironment":
			check = ManageServiceEnvironment(typed)
		}
	default:
		switch ability {
		case "view":
			check = ViewDatabase(resource)
		case "viewSensitive":
			check = ViewDatabaseSensitive(resource)
		case "update":
			check = UpdateDatabase(resource)
		case "delete":
			check = DeleteDatabase(resource)
		case "manageEnvironment":
			check = ManageDatabaseEnvironment(resource)
		}
	}

	if check == nil {
		return false, nil
	}

	return auth.Allows(ctx, user, check)
}
