// Package events holds the application events, as data the listeners and the
// broadcast server read.
//
// The PHP application broadcasts every event under its class name, such as
// App\Events\SentinelRestarted, and the frontend's Echo client listens through
// the App.Events namespace. BroadcastAs keeps that name, so an event published
// by the Go application reaches the listeners of the current frontend.
package events

import (
	"context"
	"fmt"

	"go.laravel.com/broadcast"
	"go.laravel.com/crypt"
)

// f12PHPNamespace is the namespace Laravel PHP broadcasts event names under.
const f12PHPNamespace = `App\Events\`

// f12TeamChannels returns the private channel of teamID, or no channel when the
// event has no team to tell. The team must come from the resource the event is
// about, never from the session: the session team can differ from the resource
// team, and queued jobs have no session at all.
func f12TeamChannels(teamID *int64) []broadcast.Channel {
	if teamID == nil {
		return nil
	}

	return []broadcast.Channel{broadcast.Private(fmt.Sprintf("team.%d", *teamID))}
}

// f12UserChannels returns the private channel of userID, or no channel when the
// event has no user to tell.
func f12UserChannels(userID *int64) []broadcast.Channel {
	if userID == nil {
		return nil
	}

	return []broadcast.Channel{broadcast.Private(fmt.Sprintf("user.%d", *userID))}
}

// ApplicationConfigurationChanged tells a team's pages that an application's
// configuration changed.
type ApplicationConfigurationChanged struct {
	TeamID *int64 `json:"teamId"`
}

func (ApplicationConfigurationChanged) BroadcastAs() string {
	return f12PHPNamespace + "ApplicationConfigurationChanged"
}

func (e ApplicationConfigurationChanged) BroadcastOn() []broadcast.Channel {
	return f12TeamChannels(e.TeamID)
}

// ApplicationStatusChanged tells a team's pages that an application's status
// changed.
type ApplicationStatusChanged struct {
	TeamID *int64 `json:"teamId"`
}

func (ApplicationStatusChanged) BroadcastAs() string {
	return f12PHPNamespace + "ApplicationStatusChanged"
}

func (e ApplicationStatusChanged) BroadcastOn() []broadcast.Channel {
	return f12TeamChannels(e.TeamID)
}

// ApplicationStopFailed tells the application page that a queued stop did not
// stop the application.
//
// The team channel also reaches members without access to the application, so
// the payload is encrypted and PHP ignores the plain fields.
type ApplicationStopFailed struct {
	TeamID          int64  `json:"-"`
	ApplicationUUID string `json:"-"`
	Message         string `json:"-"`
	// Payload is the encrypted stop failure, as the frontend's team channel
	// payload reader decrypts it.
	Payload string `json:"-"`
}

// NewApplicationStopFailed encrypts a stop failure for the team channel.
func NewApplicationStopFailed(ctx context.Context, teamID int64, applicationUUID, message string) (ApplicationStopFailed, error) {
	payload, err := f12EncryptForTeamChannel(ctx, map[string]any{
		"teamId":          teamID,
		"applicationUuid": applicationUUID,
		"message":         message,
	})
	if err != nil {
		return ApplicationStopFailed{}, fmt.Errorf("encrypt the stop failure of application %s: %w", applicationUUID, err)
	}

	return ApplicationStopFailed{
		TeamID:          teamID,
		ApplicationUUID: applicationUUID,
		Message:         message,
		Payload:         payload,
	}, nil
}

func (ApplicationStopFailed) BroadcastAs() string {
	return f12PHPNamespace + "ApplicationStopFailed"
}

func (e ApplicationStopFailed) BroadcastOn() []broadcast.Channel {
	return []broadcast.Channel{broadcast.Private(fmt.Sprintf("team.%d", e.TeamID))}
}

func (e ApplicationStopFailed) BroadcastWith() any {
	return map[string]any{"payload": e.Payload}
}

// BroadcastNow publishes although the broadcaster is queued: a page that waits
// for the stop should show the failure without another job.
func (ApplicationStopFailed) BroadcastNow() bool {
	return true
}

// f12EncryptForTeamChannel encrypts values that every member of a team channel may
// not read, such as a resource they have no access to.
//
// The PHP events encrypted these with encrypt(), which writes a PHP-serialized
// value; this writes JSON, which the Go reader decrypts with crypt.Decrypt.
func f12EncryptForTeamChannel(ctx context.Context, values map[string]any) (string, error) {
	return crypt.Encrypt(ctx, values)
}

// BackupCreated tells a team's pages that a database backup finished.
type BackupCreated struct {
	TeamID *int64 `json:"teamId"`
}

func (BackupCreated) BroadcastAs() string {
	return f12PHPNamespace + "BackupCreated"
}

func (e BackupCreated) BroadcastOn() []broadcast.Channel {
	return f12TeamChannels(e.TeamID)
}

// CloudflareTunnelConfigured tells a team's pages that a Cloudflare tunnel was
// configured.
type CloudflareTunnelConfigured struct {
	TeamID *int64 `json:"teamId"`
}

func (CloudflareTunnelConfigured) BroadcastAs() string {
	return f12PHPNamespace + "CloudflareTunnelConfigured"
}

func (e CloudflareTunnelConfigured) BroadcastOn() []broadcast.Channel {
	return f12TeamChannels(e.TeamID)
}

// DatabaseProxyStopped tells a team's pages that a database proxy stopped.
type DatabaseProxyStopped struct {
	TeamID *int64 `json:"teamId"`
}

func (DatabaseProxyStopped) BroadcastAs() string {
	return f12PHPNamespace + "DatabaseProxyStopped"
}

func (e DatabaseProxyStopped) BroadcastOn() []broadcast.Channel {
	return f12TeamChannels(e.TeamID)
}

// DatabaseStatusChanged tells a user's pages that a database import or backup
// changed its status. PHP defaults the user to the signed-in user; a job has no
// session, so it passes the user it works for.
type DatabaseStatusChanged struct {
	UserID *int64 `json:"userId"`
}

func (DatabaseStatusChanged) BroadcastAs() string {
	return f12PHPNamespace + "DatabaseStatusChanged"
}

func (e DatabaseStatusChanged) BroadcastOn() []broadcast.Channel {
	return f12UserChannels(e.UserID)
}

// DnsRecordConfigurationFinished tells a team's pages how a DNS record
// configuration ended.
//
// The team channel also reaches members without access to the resource, so the
// payload is encrypted and PHP ignores the plain fields.
type DnsRecordConfigurationFinished struct {
	TeamID       int64          `json:"-"`
	ResourceType *string        `json:"-"`
	ResourceID   any            `json:"-"`
	Hostname     string         `json:"-"`
	Successful   bool           `json:"-"`
	Credential   string         `json:"-"`
	Message      string         `json:"-"`
	Conflict     map[string]any `json:"-"`
	// Payload is the encrypted result, as the frontend's team channel payload
	// reader decrypts it.
	Payload string `json:"-"`
}

// NewDnsRecordConfigurationFinished encrypts a DNS result for the team channel.
func NewDnsRecordConfigurationFinished(ctx context.Context, event DnsRecordConfigurationFinished) (DnsRecordConfigurationFinished, error) {
	payload, err := f12EncryptForTeamChannel(ctx, map[string]any{
		"teamId":       event.TeamID,
		"resourceType": event.ResourceType,
		"resourceId":   event.ResourceID,
		"hostname":     event.Hostname,
		"successful":   event.Successful,
		"credential":   event.Credential,
		"message":      event.Message,
		"conflict":     event.Conflict,
	})
	if err != nil {
		return DnsRecordConfigurationFinished{}, fmt.Errorf("encrypt the DNS result of %s: %w", event.Hostname, err)
	}
	event.Payload = payload

	return event, nil
}

func (DnsRecordConfigurationFinished) BroadcastAs() string {
	return f12PHPNamespace + "DnsRecordConfigurationFinished"
}

func (e DnsRecordConfigurationFinished) BroadcastOn() []broadcast.Channel {
	return []broadcast.Channel{broadcast.Private(fmt.Sprintf("team.%d", e.TeamID))}
}

func (e DnsRecordConfigurationFinished) BroadcastWith() any {
	return map[string]any{"payload": e.Payload}
}

// BroadcastNow publishes although the broadcaster is queued: the page that
// asked for the record shows the result without another job.
func (DnsRecordConfigurationFinished) BroadcastNow() bool {
	return true
}

// DockerCleanupDone tells a team's pages that a Docker cleanup finished. A
// deleted server has no team to tell, so TeamID nil broadcasts nothing.
type DockerCleanupDone struct {
	TeamID      *int64 `json:"-"`
	ExecutionID int64  `json:"-"`
	ServerID    int64  `json:"-"`
	Status      string `json:"-"`
}

func (DockerCleanupDone) BroadcastAs() string {
	return f12PHPNamespace + "DockerCleanupDone"
}

func (e DockerCleanupDone) BroadcastOn() []broadcast.Channel {
	return f12TeamChannels(e.TeamID)
}

// BroadcastWith keeps the payload under Reverb's message size limit: the
// cleanup log can be large.
func (e DockerCleanupDone) BroadcastWith() any {
	return map[string]any{
		"executionId": e.ExecutionID,
		"serverId":    e.ServerID,
		"status":      e.Status,
	}
}

// FileStorageChanged tells a team's pages that a file storage changed.
type FileStorageChanged struct {
	TeamID *int64 `json:"teamId"`
}

func (FileStorageChanged) BroadcastAs() string {
	return f12PHPNamespace + "FileStorageChanged"
}

func (e FileStorageChanged) BroadcastOn() []broadcast.Channel {
	return f12TeamChannels(e.TeamID)
}

// ImageScanUpdated tells a team's pages that an image scan progressed or
// finished. A false Final is a progress update that pages showing only results
// ignore.
type ImageScanUpdated struct {
	TeamID       *int64 `json:"-"`
	ResourceUUID string `json:"-"`
	ScanUUID     string `json:"-"`
	Final        bool   `json:"-"`
}

func (ImageScanUpdated) BroadcastAs() string {
	return f12PHPNamespace + "ImageScanUpdated"
}

func (e ImageScanUpdated) BroadcastOn() []broadcast.Channel {
	return f12TeamChannels(e.TeamID)
}

func (e ImageScanUpdated) BroadcastWith() any {
	return map[string]any{
		"resourceUuid": e.ResourceUUID,
		"scanUuid":     e.ScanUUID,
		"final":        e.Final,
	}
}

// ProxyStatusChangedUI tells a team's pages that a proxy status changed.
type ProxyStatusChangedUI struct {
	TeamID     *int64 `json:"teamId"`
	ActivityID *int64 `json:"activityId"`
}

func (ProxyStatusChangedUI) BroadcastAs() string {
	return f12PHPNamespace + "ProxyStatusChangedUI"
}

func (e ProxyStatusChangedUI) BroadcastOn() []broadcast.Channel {
	return f12TeamChannels(e.TeamID)
}

// ScheduledTaskDone tells a team's pages that a scheduled task finished.
type ScheduledTaskDone struct {
	TeamID *int64 `json:"teamId"`
}

func (ScheduledTaskDone) BroadcastAs() string {
	return f12PHPNamespace + "ScheduledTaskDone"
}

func (e ScheduledTaskDone) BroadcastOn() []broadcast.Channel {
	return f12TeamChannels(e.TeamID)
}

// SentinelRestarted tells a team's pages that a server's Sentinel restarted,
// optionally with the version it runs now.
type SentinelRestarted struct {
	TeamID     *int64  `json:"teamId"`
	ServerUUID string  `json:"serverUuid"`
	Version    *string `json:"version"`
}

func (SentinelRestarted) BroadcastAs() string {
	return f12PHPNamespace + "SentinelRestarted"
}

func (e SentinelRestarted) BroadcastOn() []broadcast.Channel {
	return f12TeamChannels(e.TeamID)
}

// SentinelSynchronized tells a team's pages that a server's Sentinel
// synchronized its configuration.
type SentinelSynchronized struct {
	TeamID     *int64 `json:"teamId"`
	ServerUUID string `json:"serverUuid"`
}

func (SentinelSynchronized) BroadcastAs() string {
	return f12PHPNamespace + "SentinelSynchronized"
}

func (e SentinelSynchronized) BroadcastOn() []broadcast.Channel {
	return f12TeamChannels(e.TeamID)
}

// ServerPatchCheckFinished tells a team's pages that a server's patch check
// finished, for one server or for every server when ServerUUID is nil.
type ServerPatchCheckFinished struct {
	TeamID     *int64  `json:"-"`
	ServerUUID *string `json:"-"`
}

func (ServerPatchCheckFinished) BroadcastAs() string {
	return f12PHPNamespace + "ServerPatchCheckFinished"
}

func (e ServerPatchCheckFinished) BroadcastOn() []broadcast.Channel {
	return f12TeamChannels(e.TeamID)
}

func (e ServerPatchCheckFinished) BroadcastWith() any {
	return map[string]any{"serverUuid": e.ServerUUID}
}

// ServerValidated tells a team's pages that a server was validated.
type ServerValidated struct {
	TeamID     *int64  `json:"-"`
	ServerUUID *string `json:"-"`
}

func (ServerValidated) BroadcastAs() string {
	return f12PHPNamespace + "ServerValidated"
}

func (e ServerValidated) BroadcastOn() []broadcast.Channel {
	return f12TeamChannels(e.TeamID)
}

func (e ServerValidated) BroadcastWith() any {
	return map[string]any{
		"teamId":     e.TeamID,
		"serverUuid": e.ServerUUID,
	}
}

// ServiceChecked tells a team's pages that a service check finished.
type ServiceChecked struct {
	TeamID *int64 `json:"teamId"`
}

func (ServiceChecked) BroadcastAs() string {
	return f12PHPNamespace + "ServiceChecked"
}

func (e ServiceChecked) BroadcastOn() []broadcast.Channel {
	return f12TeamChannels(e.TeamID)
}

// ServiceStatusChanged tells a team's pages that a service's status changed.
type ServiceStatusChanged struct {
	TeamID *int64 `json:"teamId"`
}

func (ServiceStatusChanged) BroadcastAs() string {
	return f12PHPNamespace + "ServiceStatusChanged"
}

func (e ServiceStatusChanged) BroadcastOn() []broadcast.Channel {
	return f12TeamChannels(e.TeamID)
}

// TestEvent proves broadcasting end to end on a team's channel.
type TestEvent struct {
	TeamID *int64 `json:"teamId"`
}

func (TestEvent) BroadcastAs() string {
	return f12PHPNamespace + "TestEvent"
}

func (e TestEvent) BroadcastOn() []broadcast.Channel {
	return f12TeamChannels(e.TeamID)
}

// TransferFinishChanged tells a team's pages that a step of the "Finish the
// transfer" list of a server changed.
type TransferFinishChanged struct {
	TeamID     *int64 `json:"teamId"`
	ServerUUID string `json:"serverUuid"`
}

func (TransferFinishChanged) BroadcastAs() string {
	return f12PHPNamespace + "TransferFinishChanged"
}

func (e TransferFinishChanged) BroadcastOn() []broadcast.Channel {
	return f12TeamChannels(e.TeamID)
}
