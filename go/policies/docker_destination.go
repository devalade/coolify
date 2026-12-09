package policies

import (
	"context"

	"go.laravel.com/auth"

	"app/models"
)

// ViewAnyDockerDestination reports whether the user may list Docker
// destinations.
func ViewAnyDockerDestination() auth.Ability[models.User] {
	return func(_ context.Context, _ *models.User) error {
		return auth.Allow(true)
	}
}

// CreateDockerDestination reports whether the user may add a destination in
// the current team, which needs a team admin or owner.
func CreateDockerDestination(teamID int64) auth.Ability[models.User] {
	return CreateApplicationPreview(teamID)
}

// ViewStandaloneDocker reports whether the user belongs to the team of the
// server of the destination.
func ViewStandaloneDocker(destination *models.StandaloneDocker) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		server, err := m17OptionalServer(ctx, destination.Server, destination.ServerID)
		if err != nil {
			return err
		}
		if server == nil {
			return auth.Allow(false)
		}

		return ViewServer(server)(ctx, user)
	}
}

// UpdateStandaloneDocker reports whether the user may change the destination.
func UpdateStandaloneDocker(destination *models.StandaloneDocker) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		server, err := m17OptionalServer(ctx, destination.Server, destination.ServerID)
		if err != nil {
			return err
		}
		if server == nil {
			return auth.Allow(false)
		}

		return UpdateServer(server)(ctx, user)
	}
}

// DeleteStandaloneDocker reports whether the user may delete the destination.
func DeleteStandaloneDocker(destination *models.StandaloneDocker) auth.Ability[models.User] {
	return UpdateStandaloneDocker(destination)
}

// RestoreStandaloneDocker reports whether the user may restore a deleted
// destination. Destinations are never restored.
func RestoreStandaloneDocker(_ *models.StandaloneDocker) auth.Ability[models.User] {
	return denyEverything()
}

// ForceDeleteStandaloneDocker reports whether the user may delete a
// destination permanently. Destinations are never force-deleted.
func ForceDeleteStandaloneDocker(_ *models.StandaloneDocker) auth.Ability[models.User] {
	return denyEverything()
}

// ViewSwarmDocker reports whether the user belongs to the team of the server
// of the Swarm destination.
func ViewSwarmDocker(destination *models.SwarmDocker) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		server, err := m17OptionalServer(ctx, destination.Server, destination.ServerID)
		if err != nil {
			return err
		}
		if server == nil {
			return auth.Allow(false)
		}

		return ViewServer(server)(ctx, user)
	}
}

// UpdateSwarmDocker reports whether the user may change the Swarm destination.
func UpdateSwarmDocker(destination *models.SwarmDocker) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		server, err := m17OptionalServer(ctx, destination.Server, destination.ServerID)
		if err != nil {
			return err
		}
		if server == nil {
			return auth.Allow(false)
		}

		return UpdateServer(server)(ctx, user)
	}
}

// DeleteSwarmDocker reports whether the user may delete the Swarm destination.
func DeleteSwarmDocker(destination *models.SwarmDocker) auth.Ability[models.User] {
	return UpdateSwarmDocker(destination)
}

// RestoreSwarmDocker reports whether the user may restore a deleted Swarm
// destination. Destinations are never restored.
func RestoreSwarmDocker(_ *models.SwarmDocker) auth.Ability[models.User] {
	return denyEverything()
}

// ForceDeleteSwarmDocker reports whether the user may delete a Swarm
// destination permanently. Destinations are never force-deleted.
func ForceDeleteSwarmDocker(_ *models.SwarmDocker) auth.Ability[models.User] {
	return denyEverything()
}

// m17OptionalServer returns the server of a destination, loading it by its id
// when the relation is not loaded.
func m17OptionalServer(ctx context.Context, server *models.Server, serverID int64) (*models.Server, error) {
	if server != nil {
		return server, nil
	}

	id := serverID
	loaded, err := m17Optional[models.Server](ctx, "servers", &id)
	if err != nil {
		return nil, err
	}

	return loaded, nil
}
