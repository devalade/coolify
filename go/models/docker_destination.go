package models

import (
	"context"
	"errors"
	"regexp"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
)

// ErrInvalidDockerNetwork is returned when a destination names a network that
// Docker would reject.
var ErrInvalidDockerNetwork = errors.New("invalid Docker network name. Must start with alphanumeric and contain only alphanumeric characters, dots, hyphens, and underscores")

var dockerNetworkName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*$`)

// IsValidDockerNetwork reports whether name can be a Docker network name.
func IsValidDockerNetwork(name string) bool {
	return dockerNetworkName.MatchString(name)
}

// StandaloneDocker is a Docker network of a standalone server. Resources on
// the server run in one of its destinations.
type StandaloneDocker struct {
	ID        int64      `json:"id"`
	Name      string     `json:"name"`
	UUID      string     `json:"uuid"`
	Network   string     `json:"network"`
	ServerID  int64      `json:"server_id"`
	CreatedAt *time.Time `json:"created_at"`
	UpdatedAt *time.Time `json:"updated_at"`

	Server *Server `json:"server,omitzero" model:"belongs_to"`
}

// Creating gives the row its UUID and refuses a network name that Docker
// would reject.
func (d *StandaloneDocker) Creating(_ context.Context) error {
	d.UUID = ensurePublicID(d.UUID)

	return validateDestinationNetwork(d.Network)
}

// Updating refuses a network name that Docker would reject.
func (d *StandaloneDocker) Updating(_ context.Context, values db.Values) error {
	if network, ok := values["network"].(string); ok {
		return validateDestinationNetwork(network)
	}

	return nil
}

// SwarmDocker is a Docker network of a Swarm cluster. Swarm destinations have
// no settings row of their own.
type SwarmDocker struct {
	ID        int64      `json:"id"`
	Name      string     `json:"name"`
	UUID      string     `json:"uuid"`
	ServerID  int64      `json:"server_id"`
	CreatedAt *time.Time `json:"created_at"`
	UpdatedAt *time.Time `json:"updated_at"`
	Network   string     `json:"network"`

	Server *Server `json:"server,omitzero" model:"belongs_to"`
}

// Creating gives the row its UUID and refuses a network name that Docker
// would reject.
func (d *SwarmDocker) Creating(_ context.Context) error {
	d.UUID = ensurePublicID(d.UUID)

	return validateDestinationNetwork(d.Network)
}

// Updating refuses a network name that Docker would reject.
func (d *SwarmDocker) Updating(_ context.Context, values db.Values) error {
	if network, ok := values["network"].(string); ok {
		return validateDestinationNetwork(network)
	}

	return nil
}

// StandaloneDockerOwnedByTeam keeps the destinations of a team's servers.
func StandaloneDockerOwnedByTeam(teamID int64) func(*model.Builder[StandaloneDocker]) *model.Builder[StandaloneDocker] {
	return func(q *model.Builder[StandaloneDocker]) *model.Builder[StandaloneDocker] {
		return q.WhereHas("server", func(server *model.Builder[Server]) *model.Builder[Server] {
			return server.WhereEq("team_id", teamID)
		})
	}
}

// SwarmDockerOwnedByTeam keeps the Swarm destinations of a team's servers.
func SwarmDockerOwnedByTeam(teamID int64) func(*model.Builder[SwarmDocker]) *model.Builder[SwarmDocker] {
	return func(q *model.Builder[SwarmDocker]) *model.Builder[SwarmDocker] {
		return q.WhereHas("server", func(server *model.Builder[Server]) *model.Builder[Server] {
			return server.WhereEq("team_id", teamID)
		})
	}
}

func validateDestinationNetwork(network string) error {
	if !IsValidDockerNetwork(network) {
		return ErrInvalidDockerNetwork
	}

	return nil
}
