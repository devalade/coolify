package jobs

import (
	"context"
	"time"

	"go.laravel.com/queue"

	"app/internal/servertransfer"
)

// FinalizeResourceMigration is the last step of a server migration: it points a
// resource at its new destination after its volume data is transferred.
type FinalizeResourceMigration struct {
	// Kind is the PHP type(): application, service, or a standalone database
	// type.
	Kind string
	ID   int64
	// DestinationType is the morph class of the destination row.
	DestinationType string
	DestinationID   int64
	// DestinationServerID is the server of the destination, which a service
	// stores.
	DestinationServerID int64
	// Options nil leaves the labels and the file storages as they are, because
	// this port does not generate container labels yet.
	Options *servertransfer.E20eFinalizeOptions `json:"-"`
}

// JobOptions matches the PHP job: the high queue.
func (FinalizeResourceMigration) JobOptions() queue.Options {
	return queue.Options{Queue: "go-high", Tries: 1, Timeout: 30 * time.Minute}
}

// Handle applies the destination to the resource.
func (j FinalizeResourceMigration) Handle(ctx context.Context) error {
	options := servertransfer.E20eFinalizeOptions{}
	if j.Options != nil {
		options = *j.Options
	}

	return servertransfer.E20eApplyDestination(ctx, j.Kind, j.ID, servertransfer.E20eDestination{
		Type:     j.DestinationType,
		ID:       j.DestinationID,
		ServerID: j.DestinationServerID,
	}, options)
}
