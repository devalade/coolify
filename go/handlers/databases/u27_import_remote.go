package databases

import (
	"context"

	"app/internal/containerfiles"
	"app/models"
)

// U27UseRemote replaces the SSH transport that the backup screens open for a
// server, and returns the function that puts the old one back. A test fakes the
// copy and the restore commands with it.
func U27UseRemote(open func(context.Context, *models.Server) (containerfiles.Remote, error)) (restore func()) {
	previous := U07RemoteFor
	U07RemoteFor = open

	return func() { U07RemoteFor = previous }
}
