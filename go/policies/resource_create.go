package policies

import (
	"context"

	"go.laravel.com/auth"

	"app/models"
)

// CreateResource reports whether the user may create a resource without an
// environment, which needs write access on the whole team.
func CreateResource(teamID int64) auth.Ability[models.User] {
	return CreateProject(teamID)
}

// CreateResourceIn reports whether the user may create a resource in the
// environment.
func CreateResourceIn(environment *models.Environment) auth.Ability[models.User] {
	return CreateApplicationInEnvironment(environment)
}

// UseTeamCredentials reports whether the user may use a team credential or
// team-wide location that the resource does not use yet: private keys, git
// sources, integration tokens, and backup files of other resources. It needs
// write access on the whole team of the resource (or of the environment for a
// new resource).
func UseTeamCredentials(teamID int64) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := NewResolver(ctx).AllowsTeamWide(ctx, user, LevelWrite, teamID)
		if err != nil {
			return err
		}
		if !allowed {
			return auth.Deny("You need write access on the whole team to use team credentials, such as private keys, git sources, and S3 storages.")
		}

		return nil
	}
}

// UseBuildServers reports whether the user may turn on build servers for a
// resource. A build server is a team server that runs no resource of a grant,
// and it pushes images with its own registry login. It needs write access on
// the whole team of the resource (or of the environment for a new resource).
func UseBuildServers(teamID int64) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := NewResolver(ctx).AllowsTeamWide(ctx, user, LevelWrite, teamID)
		if err != nil {
			return err
		}
		if !allowed {
			return auth.Deny("You need write access on the whole team to build on the build servers of the team.")
		}

		return nil
	}
}
