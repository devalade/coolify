package servertransfer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/internal/containerfiles"
	"app/internal/dns"
	"app/internal/ssh"
	"app/models"
)

// E20eOwnerMarkerDir and E20eOwnerMarkerPath are the file on the host that records the
// claim that manages it. Both instances can reach the host, so it is the one
// place where an instance learns that another one took the server over.
const (
	E20eOwnerMarkerDir  = "/data/coolify/transfer"
	E20eOwnerMarkerPath = E20eOwnerMarkerDir + "/owner.json"
)

// ClaimerOptions are the collaborators of one claimer. A nil option takes the
// production default.
type ClaimerOptions struct {
	// Remote returns the SSH transport used to write the owner marker. Nil
	// opens SSH for the server.
	Remote func(ctx context.Context, server *models.Server) (containerfiles.Remote, error)
	// Notify tells a team that another instance manages the server now.
	Notify func(ctx context.Context, server *models.Server, message string) error
	// DeleteResource removes a resource from Coolify only. Nil removes its
	// rows, which is what the archive of a transferred server needs.
	DeleteResource func(ctx context.Context, kind string, id int64) error
	// ClearLocalSSH drops the local SSH mux of a transferred server. Nil uses
	// SSH. It is best effort, as in PHP.
	ClearLocalSSH func(ctx context.Context, server *models.Server)
	// Provider is the Cloudflare DNS provider. Nil builds one.
	Provider *dns.Provider
	// Cleanup parks and forgets managed DNS records. Nil builds one from
	// Provider.
	Cleanup *dns.Cleanup
	// Now fixes the clock. Nil reads the application clock from ctx.
	Now func() time.Time
}

// Claimer is the Go port of ServerTransferClaimer: it takes management of an
// imported server, marks a server as transferred away, and releases a server
// whose owner marker names a newer claim.
type Claimer struct {
	opts ClaimerOptions
}

// NewClaimer returns a claimer with the given options.
func NewClaimer(options ClaimerOptions) *Claimer {
	return &Claimer{opts: options}
}

func (c *Claimer) now(ctx context.Context) time.Time {
	if c.opts.Now != nil {
		return c.opts.Now()
	}

	return e20eNow(ctx)
}

func (c *Claimer) provider() *dns.Provider {
	if c.opts.Provider != nil {
		return c.opts.Provider
	}

	return dns.NewProvider()
}

func (c *Claimer) cleanup() *dns.Cleanup {
	if c.opts.Cleanup != nil {
		return c.opts.Cleanup
	}
	provider := c.provider()

	return &dns.Cleanup{Provider: provider, Locks: provider.Locks, Now: c.opts.Now}
}

func (c *Claimer) remote(ctx context.Context, server *models.Server) (containerfiles.Remote, error) {
	if c.opts.Remote != nil {
		return c.opts.Remote(ctx, server)
	}

	return containerfiles.RemoteForServer(ctx, server)
}

// Claim takes management of a server on this instance and binds Sentinel to
// it. The database writes commit in one transaction; the owner marker is
// written last in that transaction, so a host that cannot be reached fails the
// claim and changes nothing here.
func (c *Claimer) Claim(ctx context.Context, server *models.Server) (map[string]any, error) {
	if server.ID == 0 {
		return nil, errors.New("Cannot claim the Coolify host itself.")
	}

	instanceURL := c.instanceURL(ctx)
	if instanceURL == "" {
		return nil, errors.New("Instance URL (FQDN or APP_URL) must be set before claiming a server.")
	}

	claim := map[string]any{
		"claim_id":       e20eNewID(),
		"instance_url":   instanceURL,
		"server_uuid":    server.UUID,
		"team_id":        server.TeamID,
		"claimed_at":     e20eISO(c.now(ctx)),
		"export_id":      e20eNilableString(e20Get(e20eMetadata(server), "transfer.export_id")),
		"schema_version": BundleSchemaVersion,
	}

	result := map[string]any{}
	err := db.Transaction(ctx, func(tx context.Context) error {
		locked, err := model.Query[models.Server]().With("settings").WhereEq("id", server.ID).LockForUpdate().First(tx)
		if err != nil {
			return fmt.Errorf("lock server %d: %w", server.ID, err)
		}

		overLimit, err := c.overLimit(tx, &locked)
		if err != nil {
			return err
		}
		if overLimit {
			return errors.New("Your team is over its server limit. Upgrade your subscription or remove a server first.")
		}

		if locked.Settings != nil {
			locked.Settings.SentinelCustomURL = &instanceURL
			// A new token: the instance that managed the server before keeps
			// a copy of the old one.
			if err := locked.Settings.GenerateSentinelToken(tx); err != nil {
				return err
			}
			locked.Settings.IsSentinelEnabled = true
			locked.Settings.ForceDisabled = false
			if err := model.Save(tx, locked.Settings); err != nil {
				return fmt.Errorf("save the settings of server %d: %w", server.ID, err)
			}
		}

		metadata := e20eMetadata(&locked)
		transfer := e20eTransfer(metadata)
		transfer["status"] = "claimed"
		transfer["claimed_at"] = claim["claimed_at"]
		claimCopy := e20eCopyMap(claim)
		transfer["claim"] = claimCopy
		delete(transfer, "owner_marker_conflict")
		delete(transfer, "claimed_by_marker")
		metadata["transfer"] = transfer
		if err := e20eStoreMetadata(tx, &locked, metadata); err != nil {
			return err
		}

		if err := c.writeOwnerMarker(tx, &locked, claimCopy); err != nil {
			return err
		}

		result["server_uuid"] = locked.UUID
		result["claim"] = claimCopy
		result["message"] = "This Coolify instance now manages the server."
		*server = locked

		return nil
	})
	if err != nil {
		return nil, err
	}

	return result, nil
}

// MarkTransferred implements TransferMarker: it marks a server as transferred
// away from this instance and disables its automations.
func (c *Claimer) MarkTransferred(ctx context.Context, server *models.Server, exportID *string, targetInstanceURL *string) (map[string]any, error) {
	return c.markTransferred(ctx, server, exportID, targetInstanceURL, false)
}

func (c *Claimer) markTransferred(ctx context.Context, server *models.Server, exportID *string, targetInstanceURL *string, fromOwnerMarker bool) (map[string]any, error) {
	if server.ID == 0 {
		return nil, errors.New("Cannot transfer the Coolify host itself.")
	}

	result := map[string]any{}
	err := db.Transaction(ctx, func(tx context.Context) error {
		locked, err := model.Query[models.Server]().With("settings").WhereEq("id", server.ID).LockForUpdate().First(tx)
		if err != nil {
			return fmt.Errorf("lock server %d: %w", server.ID, err)
		}

		if locked.Settings != nil {
			locked.Settings.ForceDisabled = true
			locked.Settings.IsSentinelEnabled = false
			if err := model.Save(tx, locked.Settings); err != nil {
				return fmt.Errorf("save the settings of server %d: %w", server.ID, err)
			}
		}

		metadata := e20eMetadata(&locked)
		transfer := e20eTransfer(metadata)
		transfer["status"] = "transferred"
		exportValue := any(nil)
		if exportID != nil {
			exportValue = *exportID
		} else if existing, ok := transfer["export_id"]; ok {
			exportValue = existing
		}
		transfer["export_id"] = exportValue
		transfer["target_instance_url"] = e20eNilableString(targetInstanceURL)
		// Anyone who can write files on the host can write the owner marker,
		// so its URL is not trusted.
		transfer["claimed_by_marker"] = fromOwnerMarker
		transfer["transferred_at"] = e20eISO(c.now(tx))
		delete(transfer, "finish")
		delete(transfer, "taken_back_at")
		delete(transfer, "owner_marker_conflict")
		metadata["transfer"] = transfer
		if err := e20eStoreMetadata(tx, &locked, metadata); err != nil {
			return err
		}

		if err := c.releaseGithubRunners(tx, &locked); err != nil {
			return err
		}

		// Kept for a take back. Not owned, so this instance never changes or
		// deletes them at the provider.
		refs, err := e20eDNSResources(tx, &locked)
		if err != nil {
			return err
		}
		parked, err := c.cleanup().ParkResources(tx, refs)
		if err != nil {
			return err
		}
		metadata = e20eMetadata(&locked)
		transfer = e20eTransfer(metadata)
		transfer["parked_dns_record_ids"] = e20eInt64List(parked)
		metadata["transfer"] = transfer
		if err := e20eStoreMetadata(tx, &locked, metadata); err != nil {
			return err
		}

		result["server_uuid"] = locked.UUID
		result["message"] = "Server marked as transferred. Automations disabled on this instance."
		*server = locked

		return nil
	})
	if err != nil {
		return nil, err
	}

	c.clearLocalSSHArtifacts(ctx, server)

	return result, nil
}

// ForgetDnsRecords stops tracking the records of a transferred server, so the
// orphaned-record cleanup never deletes live records at the provider.
func (c *Claimer) ForgetDnsRecords(ctx context.Context, server *models.Server) error {
	refs, err := e20eDNSResources(ctx, server)
	if err != nil {
		return err
	}

	return c.cleanup().ForgetResources(ctx, refs)
}

// DeleteArchive deletes the archive of a transferred server, records only:
// another instance manages the host, so nothing runs and nothing changes at a
// provider.
func (c *Claimer) DeleteArchive(ctx context.Context, server *models.Server) error {
	if !server.IsTransferredAway() {
		return errors.New("Only the archive of a transferred server can be deleted this way.")
	}

	if err := c.ForgetDnsRecords(ctx, server); err != nil {
		return err
	}

	primary, err := e20ePrimaryApplications(ctx, server.ID)
	if err != nil {
		return err
	}
	primaryIDs := make([]int64, 0, len(primary))
	for index := range primary {
		primaryIDs = append(primaryIDs, primary[index].ID)
	}
	// Another instance manages the server, so the containers of its additional
	// applications stay as they are: only the links go.
	if _, err := db.Table("additional_destinations").
		Where("server_id", "=", server.ID).
		WhereNotIn("application_id", primaryIDs).
		Delete(ctx); err != nil {
		return fmt.Errorf("detach the additional applications of server %d: %w", server.ID, err)
	}

	for index := range primary {
		if err := c.deleteResource(ctx, "application", primary[index].ID); err != nil {
			return err
		}
	}
	databases, err := e20eServerDatabases(ctx, server.ID)
	if err != nil {
		return err
	}
	for _, database := range databases {
		if err := c.deleteResource(ctx, database.kind, database.id); err != nil {
			return err
		}
	}
	services, err := model.Query[models.Service]().WhereEq("server_id", server.ID).Get(ctx)
	if err != nil {
		return fmt.Errorf("load the services of server %d: %w", server.ID, err)
	}
	for index := range services {
		if err := c.deleteResource(ctx, "service", services[index].ID); err != nil {
			return err
		}
	}

	if err := model.Delete(ctx, server); err != nil {
		return fmt.Errorf("delete the archive of server %d: %w", server.ID, err)
	}

	return nil
}

// RestoreAfterTakeBack owns the parked DNS records again where Cloudflare
// confirms them, then starts the steps that finish the take back.
func (c *Claimer) RestoreAfterTakeBack(ctx context.Context, server *models.Server) ([]map[string]any, error) {
	provider := c.provider()
	parked := e20eInt64List(e20Get(e20eMetadata(server), "transfer.parked_dns_record_ids"))
	for _, id := range parked {
		record, err := model.Find[models.ManagedDnsRecord](ctx, id)
		if err != nil {
			if db.IsNotFound(err) {
				continue
			}

			return nil, fmt.Errorf("load managed DNS record %d: %w", id, err)
		}
		if provider.ReclaimRecord(ctx, &record) {
			if err := model.Update(ctx, &record, db.Values{"owned": true}); err != nil {
				return nil, fmt.Errorf("own managed DNS record %d again: %w", id, err)
			}
		}
	}

	err := db.Transaction(ctx, func(tx context.Context) error {
		locked, err := model.Query[models.Server]().WhereEq("id", server.ID).LockForUpdate().First(tx)
		if err != nil {
			return fmt.Errorf("lock server %d: %w", server.ID, err)
		}
		metadata := e20eMetadata(&locked)
		transfer := e20eTransfer(metadata)
		delete(transfer, "parked_dns_record_ids")
		transfer["taken_back_at"] = e20eISO(c.now(tx))
		metadata["transfer"] = transfer
		if err := e20eStoreMetadata(tx, &locked, metadata); err != nil {
			return err
		}
		*server = locked

		return nil
	})
	if err != nil {
		return nil, err
	}

	return NewChecklist(e20eDefaultChecklistOptions(ctx)).Start(ctx, server)
}

// E20eChecklistFactory builds the checklist of a worker. The jobs package
// replaces it with one that wires the steps needing its collaborators.
var E20eChecklistFactory = func(ctx context.Context) *Checklist {
	return NewChecklist(e20eDefaultChecklistOptions(ctx))
}

// ReleaseIfClaimedElsewhere stops managing a claimed server when its owner
// marker names a newer claim of another instance. A server that was added here
// without a claim ignores the marker.
//
// Anyone who can write files on the host can write the marker, so it is not
// proof of a claim. A marker that is not newer than the claim of this instance,
// or that names a URL this instance would not send credentials to, does not
// release the server: this instance keeps managing it and saves the conflict.
func (c *Claimer) ReleaseIfClaimedElsewhere(ctx context.Context, server *models.Server, markerJSON string) (bool, error) {
	if server.ID == 0 || e20eString(e20Get(e20eMetadata(server), "transfer.status")) != "claimed" {
		return false, nil
	}

	var marker map[string]any
	if err := json.Unmarshal([]byte(markerJSON), &marker); err != nil {
		return false, nil
	}
	markerClaimID := e20eString(marker["claim_id"])
	if markerClaimID == "" {
		return false, nil
	}

	if markerClaimID == e20eString(e20Get(e20eMetadata(server), "transfer.claim.claim_id")) {
		if e20Get(e20eMetadata(server), "transfer.owner_marker_conflict") != nil {
			if err := c.recordOwnerMarkerConflict(ctx, server, nil, ""); err != nil {
				return false, err
			}
		}

		return false, nil
	}

	// Any http(s) URL: a default self-hosted target uses http://IP:8000. The
	// URL is not trusted (claimed_by_marker), so it is never prefilled for a
	// transfer back.
	owner := e20eString(marker["instance_url"])
	if !e20eIsHTTPURL(owner) {
		owner = ""
	} else {
		owner = strings.TrimRight(strings.TrimSpace(owner), "/")
	}
	if owner == "" || !e20eIsNewerThanOwnClaim(server, e20eString(marker["claimed_at"])) {
		if err := c.recordOwnerMarkerConflict(ctx, server, &markerClaimID, e20eString(marker["instance_url"])); err != nil {
			return false, err
		}

		return false, nil
	}

	if _, err := c.markTransferred(ctx, server, nil, &owner, true); err != nil {
		return false, err
	}

	slog.WarnContext(ctx, "Server is claimed by another Coolify instance; management stopped here",
		"server_uuid", server.UUID, "owner_instance_url", owner)
	message := "Server '" + server.Name + "' is now managed by " + owner + ". This instance stopped managing it."
	if c.opts.Notify != nil {
		if err := c.opts.Notify(ctx, server, message); err != nil {
			slog.WarnContext(ctx, "could not tell the team that another instance manages the server", "server_id", server.ID, "error", err)
		}
	}

	return true, nil
}

func (c *Claimer) instanceURL(ctx context.Context) string {
	settings, err := models.InstanceSettingsFor(ctx)
	if err == nil && settings != nil && settings.FQDN != nil {
		if fqdn := strings.TrimRight(strings.TrimSpace(*settings.FQDN), "/"); fqdn != "" {
			return fqdn
		}
	}

	return strings.TrimRight(strings.TrimSpace(os.Getenv("APP_URL")), "/")
}

// overLimit reports whether the team has no free server slot. An archive does
// not use a server slot, so taking it back needs a free slot.
func (c *Claimer) overLimit(ctx context.Context, server *models.Server) (bool, error) {
	if server.TeamID == 0 || e20cSelfHosted() {
		return false, nil
	}
	limit, err := db.Table("teams").Where("id", "=", server.TeamID).Value[*int64](ctx, "custom_server_limit")
	if err != nil {
		return false, err
	}
	slots := int64(2)
	if limit != nil {
		slots = *limit
	}
	managed, err := model.Query[models.Server]().
		Scope(models.ServersNotDeleted).
		Scope(models.ServersNotTransferredAway).
		WhereEq("team_id", server.TeamID).
		Count(ctx)
	if err != nil {
		return false, err
	}

	if server.IsTransferredAway() {
		return int64(managed) >= slots, nil
	}

	return int64(managed) > slots, nil
}

// releaseGithubRunners gives the runners of the server to the target. Queued
// runners are cancelled. Started runners are marked finished without removing
// them at GitHub: their jobs keep running, and deleting the archive here later
// must not deregister them.
func (c *Claimer) releaseGithubRunners(ctx context.Context, server *models.Server) error {
	config, err := model.Query[models.GithubRunnerConfig]().WhereEq("server_id", server.ID).First(ctx)
	if err != nil && !db.IsNotFound(err) {
		return fmt.Errorf("load the runner config of server %d: %w", server.ID, err)
	}
	if err == nil {
		if _, err := model.Query[models.GithubRunnerConfig]().WhereEq("id", config.ID).
			Update(ctx, db.Values{"is_enabled": false}); err != nil {
			return fmt.Errorf("disable the runners of server %d: %w", server.ID, err)
		}
	}

	executions, err := model.Query[models.GithubRunnerExecution]().
		WhereEq("server_id", server.ID).
		WhereIn("status", models.ActiveRunnerStatuses()).
		Get(ctx)
	if err != nil {
		return fmt.Errorf("load the runners of server %d: %w", server.ID, err)
	}
	message := "The server was transferred to another Coolify instance. This instance stopped managing its runners."
	for index := range executions {
		if err := executions[index].Finish(ctx, models.RunnerCancelled, &message); err != nil {
			return fmt.Errorf("finish runner %d: %w", executions[index].ID, err)
		}
	}

	return nil
}

func (c *Claimer) deleteResource(ctx context.Context, kind string, id int64) error {
	if c.opts.DeleteResource != nil {
		return c.opts.DeleteResource(ctx, kind, id)
	}

	return e20eDeleteResourceLocal(ctx, kind, id)
}

// clearLocalSSHArtifacts drops the local SSH mux of a transferred server. It is
// best effort: the transfer already committed.
func (c *Claimer) clearLocalSSHArtifacts(ctx context.Context, server *models.Server) {
	if c.opts.ClearLocalSSH != nil {
		c.opts.ClearLocalSSH(ctx, server)

		return
	}
	target, err := containerfiles.TargetForServer(ctx, server)
	if err != nil {
		slog.WarnContext(ctx, "Failed to clear local SSH artifacts after transfer", "server_uuid", server.UUID, "error", err)

		return
	}
	if err := ssh.NewRunner(ssh.DefaultOptions()).RemoveMux(ctx, target); err != nil {
		slog.WarnContext(ctx, "Failed to clear local SSH artifacts after transfer", "server_uuid", server.UUID, "error", err)
	}
}

func (c *Claimer) isNewerThanOwnClaim(server *models.Server, markerClaimedAt string) bool {
	return e20eIsNewerThanOwnClaim(server, markerClaimedAt)
}

// recordOwnerMarkerConflict saves the untrusted marker of another claim, or
// removes the saved one when markerClaimID is empty.
func (c *Claimer) recordOwnerMarkerConflict(ctx context.Context, server *models.Server, markerClaimID *string, instanceURL string) error {
	id := ""
	if markerClaimID != nil {
		id = *markerClaimID
	}
	if id != "" && e20eString(e20Get(e20eMetadata(server), "transfer.owner_marker_conflict.claim_id")) == id {
		return nil
	}
	if id != "" {
		slog.WarnContext(ctx, "The owner marker on the server names another claim, but it is not trusted; this instance keeps managing the server",
			"server_uuid", server.UUID, "marker_claim_id", id)
	}

	return db.Transaction(ctx, func(tx context.Context) error {
		locked, err := model.Query[models.Server]().WhereEq("id", server.ID).LockForUpdate().First(tx)
		if err != nil {
			return fmt.Errorf("lock server %d: %w", server.ID, err)
		}
		metadata := e20eMetadata(&locked)
		transfer := e20eTransfer(metadata)
		if id == "" {
			transfer["owner_marker_conflict"] = nil
		} else {
			transfer["owner_marker_conflict"] = map[string]any{
				"claim_id":     id,
				"instance_url": e20eTruncate(instanceURL, 255),
				"seen_at":      e20eISO(c.now(tx)),
			}
		}
		metadata["transfer"] = transfer
		if err := e20eStoreMetadata(tx, &locked, metadata); err != nil {
			return err
		}
		*server = locked

		return nil
	})
}

// writeOwnerMarker writes the marker last in the claim transaction: if the host
// cannot be reached, the claim fails and nothing changes here.
func (c *Claimer) writeOwnerMarker(ctx context.Context, server *models.Server, claim map[string]any) error {
	marker, err := json.Marshal(map[string]any{
		"claim_id":     claim["claim_id"],
		"instance_url": claim["instance_url"],
		"server_uuid":  claim["server_uuid"],
		"claimed_at":   claim["claimed_at"],
	})
	if err != nil {
		return fmt.Errorf("encode the owner marker: %w", err)
	}

	remote, err := c.remote(ctx, server)
	if err != nil {
		return err
	}
	if _, err := remote.RunLines(ctx, []string{"mkdir -p " + E20eOwnerMarkerDir}, containerfiles.RemoteOptions{}); err != nil {
		return fmt.Errorf("create %s on server %s: %w", E20eOwnerMarkerDir, server.UUID, err)
	}
	if _, err := remote.RunCommand(ctx, "tee '"+E20eOwnerMarkerPath+"' > /dev/null", string(marker), containerfiles.RemoteOptions{}); err != nil {
		return fmt.Errorf("write %s on server %s: %w", E20eOwnerMarkerPath, server.UUID, err)
	}

	return nil
}

/* ------------------------------------------------------------------ helpers */

func e20eNow(ctx context.Context) time.Time {
	return date.Now(ctx)
}

func e20eISO(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05-07:00")
}

func e20eNewID() string {
	return e20cNewID()
}

func e20eMetadata(server *models.Server) map[string]any {
	if server.ServerMetadata == nil || server.ServerMetadata.V == nil {
		return map[string]any{}
	}

	return e20eCopyMap(server.ServerMetadata.V)
}

func e20eTransfer(metadata map[string]any) map[string]any {
	transfer, _ := metadata["transfer"].(map[string]any)

	return e20eCopyMap(transfer)
}

func e20eStoreMetadata(ctx context.Context, server *models.Server, metadata map[string]any) error {
	stored := db.NewJSON(metadata)
	server.ServerMetadata = &stored
	if _, err := db.Table("servers").Where("id", "=", server.ID).Update(ctx, db.Values{"server_metadata": stored}); err != nil {
		return fmt.Errorf("save the transfer state of server %d: %w", server.ID, err)
	}

	return nil
}

func e20eCopyMap(source map[string]any) map[string]any {
	copied := make(map[string]any, len(source))
	for key, value := range source {
		copied[key] = value
	}

	return copied
}

func e20eString(value any) string {
	text, _ := value.(string)

	return text
}

func e20eNilableString(value any) any {
	switch typed := value.(type) {
	case string:
		if typed == "" {
			return nil
		}

		return typed
	case *string:
		if typed == nil || *typed == "" {
			return nil
		}

		return *typed
	}

	return nil
}

func e20eInt64List(value any) []any {
	list := make([]any, 0)
	switch typed := value.(type) {
	case []any:
		for _, item := range typed {
			switch number := item.(type) {
			case float64:
				list = append(list, int64(number))
			case int64:
				list = append(list, number)
			case int:
				list = append(list, int64(number))
			}
		}
	case []int64:
		for _, number := range typed {
			list = append(list, number)
		}
	}

	return list
}

func e20eTruncate(value string, limit int) string {
	if len(value) <= limit {
		return value
	}

	return value[:limit]
}

func e20eIsHTTPURL(raw string) bool {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" {
		return false
	}
	scheme := strings.ToLower(parsed.Scheme)

	return scheme == "http" || scheme == "https"
}

func e20eIsNewerThanOwnClaim(server *models.Server, markerClaimedAt string) bool {
	own := e20eString(e20Get(e20eMetadata(server), "transfer.claim.claimed_at"))
	if markerClaimedAt == "" || own == "" {
		return false
	}
	marker, err := time.Parse(time.RFC3339, markerClaimedAt)
	if err != nil {
		return false
	}
	ownTime, err := time.Parse(time.RFC3339, own)
	if err != nil {
		return false
	}

	return marker.After(ownTime)
}

// e20eDNSResources are the resources whose managed DNS records belong to the
// server: the server itself (its Cloudflare tunnel), its primary applications,
// and the applications of its services.
func e20eDNSResources(ctx context.Context, server *models.Server) ([]dns.ResourceRef, error) {
	serverUUID := server.UUID
	serverName := server.Name
	refs := []dns.ResourceRef{{
		Type: models.ServerMorphName, ID: server.ID, UUID: &serverUUID, Name: &serverName, TeamID: server.TeamID, Server: server,
	}}

	applications, err := e20ePrimaryApplications(ctx, server.ID)
	if err != nil {
		return nil, err
	}
	for index := range applications {
		application := &applications[index]
		refs = append(refs, dns.ResourceRef{
			Type: application.MorphName(), ID: application.ID, UUID: &application.UUID, Name: &application.Name, TeamID: server.TeamID, Server: server,
		})
	}

	services, err := model.Query[models.Service]().WhereEq("server_id", server.ID).Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the services of server %d: %w", server.ID, err)
	}
	for index := range services {
		serviceApplications, err := model.Query[models.ServiceApplication]().WhereEq("service_id", services[index].ID).Get(ctx)
		if err != nil {
			return nil, fmt.Errorf("load the applications of service %d: %w", services[index].ID, err)
		}
		for applicationIndex := range serviceApplications {
			application := &serviceApplications[applicationIndex]
			refs = append(refs, dns.ResourceRef{
				Type: application.MorphName(), ID: application.ID, UUID: &application.UUID, Name: &application.Name, TeamID: server.TeamID, Server: server,
			})
		}
	}

	return refs, nil
}

// e20eServerApplications lists the applications of a server: its primary ones
// and the ones that use it as an additional destination.
func e20eServerApplications(ctx context.Context, server *models.Server) ([]models.Application, error) {
	primary, err := e20ePrimaryApplications(ctx, server.ID)
	if err != nil {
		return nil, err
	}
	additional, err := e20eAdditionalApplicationIDs(ctx, server.ID)
	if err != nil {
		return nil, err
	}
	if len(additional) == 0 {
		return primary, nil
	}
	extra, err := model.Query[models.Application]().With("environment.project").WhereIn("id", additional).Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the additional applications of server %d: %w", server.ID, err)
	}

	seen := make(map[int64]bool, len(primary))
	for index := range primary {
		seen[primary[index].ID] = true
	}
	for index := range extra {
		if !seen[extra[index].ID] {
			primary = append(primary, extra[index])
		}
	}

	return primary, nil
}

// e20ePrimaryApplications lists the applications whose primary destination is
// on the server.
func e20ePrimaryApplications(ctx context.Context, serverID int64) ([]models.Application, error) {
	standaloneIDs, err := model.Query[models.StandaloneDocker]().WhereEq("server_id", serverID).Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the destinations of server %d: %w", serverID, err)
	}
	swarmIDs, err := model.Query[models.SwarmDocker]().WhereEq("server_id", serverID).Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the swarm destinations of server %d: %w", serverID, err)
	}
	standalone := make([]int64, 0, len(standaloneIDs))
	for index := range standaloneIDs {
		standalone = append(standalone, standaloneIDs[index].ID)
	}
	swarm := make([]int64, 0, len(swarmIDs))
	for index := range swarmIDs {
		swarm = append(swarm, swarmIDs[index].ID)
	}
	if len(standalone) == 0 && len(swarm) == 0 {
		return []models.Application{}, nil
	}

	applications, err := model.Query[models.Application]().With("environment.project").WhereGroup(func(q *model.Builder[models.Application]) *model.Builder[models.Application] {
		return q.WhereGroup(func(q *model.Builder[models.Application]) *model.Builder[models.Application] {
			return q.WhereEq("destination_type", models.StandaloneDockerMorphName).WhereIn("destination_id", standalone)
		}).OrWhereGroup(func(q *model.Builder[models.Application]) *model.Builder[models.Application] {
			return q.WhereEq("destination_type", models.SwarmDockerMorphName).WhereIn("destination_id", swarm)
		})
	}).Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the applications of server %d: %w", serverID, err)
	}

	return applications, nil
}

func e20eAdditionalApplicationIDs(ctx context.Context, serverID int64) ([]int64, error) {
	ids, err := db.Table("additional_destinations").
		Where("server_id", "=", serverID).
		Pluck[int64](ctx, "application_id")
	if err != nil {
		return nil, fmt.Errorf("load the additional destinations of server %d: %w", serverID, err)
	}

	return ids, nil
}

type e20eServerDatabase struct {
	kind string
	id   int64
}

// e20eServerDatabases lists the standalone databases whose primary destination
// is on the server. The kind is the type() string that DeleteResourceJob takes.
func e20eServerDatabases(ctx context.Context, serverID int64) ([]e20eServerDatabase, error) {
	standalone, err := model.Query[models.StandaloneDocker]().WhereEq("server_id", serverID).Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the destinations of server %d: %w", serverID, err)
	}
	swarm, err := model.Query[models.SwarmDocker]().WhereEq("server_id", serverID).Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the swarm destinations of server %d: %w", serverID, err)
	}
	destinations := map[string][]int64{
		models.StandaloneDockerMorphName: make([]int64, 0, len(standalone)),
		models.SwarmDockerMorphName:      make([]int64, 0, len(swarm)),
	}
	for index := range standalone {
		destinations[models.StandaloneDockerMorphName] = append(destinations[models.StandaloneDockerMorphName], standalone[index].ID)
	}
	for index := range swarm {
		destinations[models.SwarmDockerMorphName] = append(destinations[models.SwarmDockerMorphName], swarm[index].ID)
	}

	tables := []struct {
		kind  string
		table string
	}{
		{"standalone-postgresql", "standalone_postgresqls"},
		{"standalone-mysql", "standalone_mysqls"},
		{"standalone-mariadb", "standalone_mariadbs"},
		{"standalone-mongodb", "standalone_mongodbs"},
		{"standalone-redis", "standalone_redis"},
		{"standalone-keydb", "standalone_keydbs"},
		{"standalone-dragonfly", "standalone_dragonflies"},
		{"standalone-clickhouse", "standalone_clickhouses"},
		{"standalone-sqlite", "standalone_sqlites"},
	}
	databases := make([]e20eServerDatabase, 0)
	seen := map[string]bool{}
	for _, entry := range tables {
		for destinationType, ids := range destinations {
			if len(ids) == 0 {
				continue
			}
			rows, err := db.Table(entry.table).
				Where("destination_type", "=", destinationType).
				WhereIn("destination_id", ids).
				Pluck[int64](ctx, "id")
			if err != nil {
				return nil, fmt.Errorf("load the %s rows of server %d: %w", entry.kind, serverID, err)
			}
			for _, id := range rows {
				key := fmt.Sprintf("%s:%d", entry.kind, id)
				if seen[key] {
					continue
				}
				seen[key] = true
				databases = append(databases, e20eServerDatabase{kind: entry.kind, id: id})
			}
		}
	}

	return databases, nil
}

// e20eDeleteResourceLocal removes one resource from Coolify only. A job layer
// replaces it with DeleteResourceJob, which owns the row cleanup.
func e20eDeleteResourceLocal(ctx context.Context, kind string, id int64) error {
	return e20eDeleteRow(ctx, e20eResourceTable(kind), id)
}

func e20eResourceTable(kind string) string {
	switch kind {
	case "application":
		return "applications"
	case "service":
		return "services"
	case "standalone-postgresql":
		return "standalone_postgresqls"
	case "standalone-mysql":
		return "standalone_mysqls"
	case "standalone-mariadb":
		return "standalone_mariadbs"
	case "standalone-mongodb":
		return "standalone_mongodbs"
	case "standalone-redis":
		return "standalone_redis"
	case "standalone-keydb":
		return "standalone_keydbs"
	case "standalone-dragonfly":
		return "standalone_dragonflies"
	case "standalone-clickhouse":
		return "standalone_clickhouses"
	case "standalone-sqlite":
		return "standalone_sqlites"
	}

	return ""
}

func e20eDeleteRow(ctx context.Context, table string, id int64) error {
	if table == "" {
		return fmt.Errorf("unknown resource for row %d", id)
	}
	if _, err := db.Table(table).Where("id", "=", id).Delete(ctx); err != nil {
		return fmt.Errorf("delete %s %d: %w", table, id, err)
	}

	return nil
}
