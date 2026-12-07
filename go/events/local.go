package events

import "app/models"

// The events in this file are dispatched in the application only: no listener
// receives them over a WebSocket.

// CloudflareTunnelChanged reports a Cloudflare tunnel that was created or
// removed. PHP passes an array of its details; listeners tell its shape.
type CloudflareTunnelChanged struct {
	Data any
}

// DatabaseImportFinished reports a finished database import. PHP passes the
// import's details as an array.
type DatabaseImportFinished struct {
	Data map[string]any
}

// ProxyStatusChanged asks the listeners to check a server's proxy status.
type ProxyStatusChanged struct {
	Data map[string]any
}

// ProxyStatusChangedFor builds the data that ProxyStatusChanged listeners read.
func ProxyStatusChangedFor(serverID, teamID int64) map[string]any {
	return map[string]any{"server_id": serverID, "team_id": teamID}
}

// RestoreJobFinished reports a finished restore. PHP's constructor also removes
// the restore's temporary files over SSH; the Go restore job does that cleanup
// itself, because an event constructor cannot return an error.
type RestoreJobFinished struct{}

// S3RestoreJobFinished reports a finished restore from S3. PHP's constructor
// also removes the restore's temporary files and helper container; the Go
// restore job does that cleanup itself.
type S3RestoreJobFinished struct{}

// ServerPackagesUpdateFinished reports that a server package update finished,
// also when it failed.
type ServerPackagesUpdateFinished struct {
	Data map[string]any
}

// ServerReachabilityChanged reports that a server's reachability flag changed.
// PHP's constructor sends the reachability notification; the Go server check
// sends it, because an event constructor cannot return an error.
type ServerReachabilityChanged struct {
	Server *models.Server
}

// ServiceStartFinished reports that the remote process that starts a service,
// or one of its parts, finished. The listener stores the new status and
// broadcasts ServiceStatusChanged.
type ServiceStartFinished struct {
	Data map[string]any
}

// ServiceStartFinishedFor builds the data that ServiceStartFinished listeners
// read.
func ServiceStartFinishedFor(serviceID, teamID int64) map[string]any {
	return map[string]any{"service_id": serviceID, "team_id": teamID}
}
