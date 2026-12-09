package policies

import (
	"context"

	"go.laravel.com/auth"

	"app/models"
)

// ViewAnySharedEnvironmentVariable reports whether the user may list shared
// variables.
func ViewAnySharedEnvironmentVariable() auth.Ability[models.User] {
	return func(_ context.Context, _ *models.User) error {
		return auth.Allow(true)
	}
}

// ViewSharedEnvironmentVariable reports whether the user may read the shared
// variable.
func ViewSharedEnvironmentVariable(variable *models.SharedEnvironmentVariable) auth.Ability[models.User] {
	return sharedVariableAllows(variable, LevelRead)
}

// ViewSharedEnvironmentVariableSensitive reports whether the user may read the
// value of the shared variable.
func ViewSharedEnvironmentVariableSensitive(variable *models.SharedEnvironmentVariable) auth.Ability[models.User] {
	return sharedVariableAllows(variable, LevelReadSensitive)
}

// CreateSharedEnvironmentVariable reports whether the user may add a shared
// variable in the current team, which needs a team admin or owner.
func CreateSharedEnvironmentVariable(teamID int64) auth.Ability[models.User] {
	return CreateApplicationPreview(teamID)
}

// UpdateSharedEnvironmentVariable reports whether the user may change the
// shared variable.
func UpdateSharedEnvironmentVariable(variable *models.SharedEnvironmentVariable) auth.Ability[models.User] {
	return sharedVariableAllows(variable, LevelWrite)
}

// DeleteSharedEnvironmentVariable reports whether the user may delete the
// shared variable.
func DeleteSharedEnvironmentVariable(variable *models.SharedEnvironmentVariable) auth.Ability[models.User] {
	return sharedVariableAllows(variable, LevelWrite)
}

// RestoreSharedEnvironmentVariable reports whether the user may restore a
// deleted shared variable. Shared variables are never restored.
func RestoreSharedEnvironmentVariable(_ *models.SharedEnvironmentVariable) auth.Ability[models.User] {
	return denyEverything()
}

// ForceDeleteSharedEnvironmentVariable reports whether the user may delete a
// shared variable permanently. Shared variables are never force-deleted.
func ForceDeleteSharedEnvironmentVariable(_ *models.SharedEnvironmentVariable) auth.Ability[models.User] {
	return denyEverything()
}

// ManageSharedEnvironmentVariable reports whether the user may manage the
// shared variable.
func ManageSharedEnvironmentVariable(variable *models.SharedEnvironmentVariable) auth.Ability[models.User] {
	return sharedVariableAllows(variable, LevelWrite)
}

// sharedVariableAllows checks a level on a shared variable. Team and server
// variables need team-wide access: owners and admins to read their values or
// change them, and the API token of the request must cover the whole team.
// Project and environment variables follow the level on their project or
// environment.
func sharedVariableAllows(variable *models.SharedEnvironmentVariable, level AccessLevel) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		resolver := NewResolver(ctx)

		switch variable.Type {
		case "project":
			project, err := loadProject(ctx, variable.Project, variable.ProjectID)
			if err != nil {
				return err
			}
			if project == nil {
				return auth.Allow(false)
			}

			allowed, err := resolver.AllowsProject(ctx, user, level, project)
			if err != nil {
				return err
			}

			return auth.Allow(allowed)
		case "environment":
			environment, err := loadEnvironment(ctx, variable.Environment, variable.EnvironmentID)
			if err != nil {
				return err
			}
			if environment == nil {
				return auth.Allow(false)
			}

			allowed, err := resolver.AllowsEnvironment(ctx, user, level, environment)
			if err != nil {
				return err
			}

			return auth.Allow(allowed)
		}

		if level != LevelRead {
			admin, err := user.IsAdminOfTeam(ctx, variable.TeamID)
			if err != nil {
				return err
			}
			if !admin {
				return auth.Allow(false)
			}
		}

		allowed, err := resolver.AllowsTeamWide(ctx, user, level, variable.TeamID)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}

func loadProject(ctx context.Context, project *models.Project, projectID *int64) (*models.Project, error) {
	if project != nil {
		return project, nil
	}
	if projectID == nil {
		return nil, nil
	}

	loaded, found, err := m17Find[models.Project](ctx, "projects", *projectID)
	if err != nil || !found {
		return nil, err
	}

	return &loaded, nil
}

func loadEnvironment(ctx context.Context, environment *models.Environment, environmentID *int64) (*models.Environment, error) {
	if environment != nil {
		return environment, nil
	}
	if environmentID == nil {
		return nil, nil
	}

	loaded, found, err := m17Find[models.Environment](ctx, "environments", *environmentID)
	if err != nil || !found {
		return nil, err
	}

	return &loaded, nil
}
