package policies

import (
	"context"

	"go.laravel.com/auth"

	"app/models"
)

// ViewAnyServer reports whether the user may list servers. Every signed-in user
// sees the servers of their teams.
func ViewAnyServer() auth.Ability[models.User] {
	return func(_ context.Context, _ *models.User) error {
		return auth.Allow(true)
	}
}

// ViewServer reports whether the user belongs to the team of the server.
func ViewServer(server *models.Server) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		member, err := memberOfTeam(ctx, user, server.TeamID)
		if err != nil {
			return err
		}

		return auth.Allow(member)
	}
}

// ViewServerSharedVariables reports whether the user may read the shared
// variables of the server, which needs team-wide read.
func ViewServerSharedVariables(server *models.Server) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := NewResolver(ctx).AllowsTeamWide(ctx, user, LevelRead, server.TeamID)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}

// CreateServer reports whether the user may add a server to the current team,
// which needs a team admin or owner.
func CreateServer(teamID int64) auth.Ability[models.User] {
	return CreateApplicationPreview(teamID)
}

// PlaceResource reports whether the user may put a resource on the server:
// create, clone, or migrate one there, or add the server to an application.
//
// The Coolify host needs a team admin, which is an instance admin for the
// localhost server. Other servers need team-wide write, or write on a resource
// that already runs there.
func PlaceResource(server *models.Server) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		resolver := NewResolver(ctx)
		teamWideWrite, err := resolver.AllowsTeamWide(ctx, user, LevelWrite, server.TeamID)
		if err != nil {
			return err
		}

		if server.IsLocalhost() {
			admin, err := user.IsAdminOfTeam(ctx, server.TeamID)
			if err != nil {
				return err
			}
			if !teamWideWrite || !admin {
				return auth.Deny("Only an admin can place resources on the server that runs Coolify.")
			}

			return nil
		}

		if teamWideWrite {
			return nil
		}

		onServer, err := resolver.AllowsOnServer(ctx, user, LevelWrite, server)
		if err != nil {
			return err
		}
		if !onServer {
			return auth.Deny("You need write access on the whole team, or on a resource that already runs on this server, to place resources on it.")
		}

		return nil
	}
}

// UpdateServer reports whether the user may change the server.
func UpdateServer(server *models.Server) auth.Ability[models.User] {
	return serverAdministration(server)
}

// TransferServer reports whether the user may transfer the server to another
// Coolify instance. A transfer sends every secret of the server, also locked
// environment variables, so only owners may start it.
func TransferServer(server *models.Server) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		owner, err := teamOwner(ctx, user, server.TeamID)
		if err != nil {
			return err
		}

		return auth.Allow(owner)
	}
}

// DeleteServer reports whether the user may delete the server.
func DeleteServer(server *models.Server) auth.Ability[models.User] {
	return serverAdministration(server)
}

// RestoreServer reports whether the user may restore a deleted server. Servers
// are never restored.
func RestoreServer(_ *models.Server) auth.Ability[models.User] {
	return denyEverything()
}

// ForceDeleteServer reports whether the user may delete a server permanently.
// Servers are never force-deleted.
func ForceDeleteServer(_ *models.Server) auth.Ability[models.User] {
	return denyEverything()
}

// ManageServerProxy reports whether the user may start, stop, and restart the
// proxy of the server.
func ManageServerProxy(server *models.Server) auth.Ability[models.User] {
	return serverAdministration(server)
}

// ManageServerSentinel reports whether the user may start and stop Sentinel on
// the server.
func ManageServerSentinel(server *models.Server) auth.Ability[models.User] {
	return serverAdministration(server)
}

// ViewServerSentinel reports whether the user may read the Sentinel
// configuration and logs of the server.
func ViewServerSentinel(server *models.Server) auth.Ability[models.User] {
	return serverAdministration(server)
}

// ManageServerCaCertificate reports whether the user may manage the CA
// certificate of the server.
func ManageServerCaCertificate(server *models.Server) auth.Ability[models.User] {
	return serverAdministration(server)
}

// ViewServerSecurity reports whether the user may open the security views of
// the server.
func ViewServerSecurity(server *models.Server) auth.Ability[models.User] {
	return serverAdministration(server)
}

func serverAdministration(server *models.Server) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := user.IsAdminOfTeam(ctx, server.TeamID)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}
