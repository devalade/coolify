package instancesettings

import (
	"context"

	"app/models"
)

// U20Hooks are the calls of the settings pages that leave the process: DNS,
// SSH, the update check, and mail. The tests swap them; the application never
// does. A nil field keeps the real call.
type U20Hooks struct {
	CheckDNS             func(ctx context.Context, fqdn string, server *models.Server) (bool, error)
	DetectPublicIPs      func(ctx context.Context) map[string]string
	EnsureDownloadBucket func(ctx context.Context, storage *models.S3Storage) error
	InspectCoolifyDB     func(ctx context.Context, server *models.Server) (string, error)
	SendTestEmail        func(ctx context.Context, team *models.Team, to string, usesNotificationSender bool) error
	CheckForUpdates      func(ctx context.Context) error
	SyncRegistry         func(ctx context.Context, server *models.Server, registryURL string) error
}

// U20UseHooks replaces the calls named in hooks and returns the function that
// puts the real ones back.
func U20UseHooks(hooks U20Hooks) (restore func()) {
	oldDNS, oldIPs, oldBucket := u20CheckDNS, u20DetectPublicIPs, u20EnsureDownloadBucket
	oldInspect, oldMail, oldCheck, oldRegistry := u20InspectCoolifyDB, u20SendTestEmail, u20CheckForUpdates, u20SyncRegistry

	if hooks.CheckDNS != nil {
		u20CheckDNS = hooks.CheckDNS
	}
	if hooks.DetectPublicIPs != nil {
		u20DetectPublicIPs = hooks.DetectPublicIPs
	}
	if hooks.EnsureDownloadBucket != nil {
		u20EnsureDownloadBucket = hooks.EnsureDownloadBucket
	}
	if hooks.InspectCoolifyDB != nil {
		u20InspectCoolifyDB = hooks.InspectCoolifyDB
	}
	if hooks.SendTestEmail != nil {
		u20SendTestEmail = hooks.SendTestEmail
	}
	if hooks.CheckForUpdates != nil {
		u20CheckForUpdates = hooks.CheckForUpdates
	}
	if hooks.SyncRegistry != nil {
		u20SyncRegistry = hooks.SyncRegistry
	}

	return func() {
		u20CheckDNS, u20DetectPublicIPs, u20EnsureDownloadBucket = oldDNS, oldIPs, oldBucket
		u20InspectCoolifyDB, u20SendTestEmail, u20CheckForUpdates, u20SyncRegistry = oldInspect, oldMail, oldCheck, oldRegistry
	}
}
