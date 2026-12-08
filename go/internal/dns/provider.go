package dns

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/internal/audit"
	"app/models"
)

// DefaultBaseURL is the Cloudflare API root.
const DefaultBaseURL = "https://api.cloudflare.com/client/v4"

// DeletionResult is the outcome of deleting a provider record.
type DeletionResult string

const (
	// Deleted means the provider record was deleted.
	Deleted DeletionResult = "deleted"
	// AlreadyGone means the provider no longer had the record.
	AlreadyGone DeletionResult = "already_gone"
	// NotOwned means Coolify did not create the record, so it is never deleted.
	NotOwned DeletionResult = "not_owned"
	// ChangedExternally means the record no longer carries Coolify's comment
	// or its value changed.
	ChangedExternally DeletionResult = "changed_externally"
	// Failed means the provider could not be reached or rejected the request.
	Failed DeletionResult = "failed"
	// Busy means another change for the hostname held the lock.
	Busy DeletionResult = "busy"
)

// RemovedFromProvider reports whether the provider no longer has the record.
func (r DeletionResult) RemovedFromProvider() bool {
	return r == Deleted || r == AlreadyGone
}

// ShouldRetry reports whether a later attempt may succeed.
func (r DeletionResult) ShouldRetry() bool {
	return r == Failed || r == Busy
}

// ConflictError reports a provider record that blocks a create because it
// holds another value.
type ConflictError struct {
	ProviderRecordID string
	CurrentValue     string
	ProposedValue    string
	CurrentComment   *string
}

func (e *ConflictError) Error() string {
	return "DNS record already points to " + e.CurrentValue + "."
}

// ResourceRef names a resource that uses a hostname. Type is the PHP morph
// class, such as App\Models\Application, because the morph map arrives with
// M-16. Server is the server of the resource, when it has one, so the provider
// refuses to change the DNS of a server that another instance manages.
type ResourceRef struct {
	Type   string
	ID     int64
	UUID   *string
	Name   *string
	TeamID int64
	Server *models.Server
}

// Key returns the "morph-class|id" key that references and usage checks use.
func (r ResourceRef) Key() string {
	return fmt.Sprintf("%s|%d", r.Type, r.ID)
}

// RemoteRecord is one record of a provider zone, normalized for the callers.
type RemoteRecord struct {
	ID      string  `json:"id"`
	Type    string  `json:"type"`
	Name    string  `json:"name"`
	Content string  `json:"content"`
	Proxied *bool   `json:"proxied"`
	TTL     *int64  `json:"ttl"`
	Comment *string `json:"comment"`
}

// Provider is the Cloudflare DNS provider of a team's integration tokens.
type Provider struct {
	HTTP       *http.Client
	BaseURL    string
	Now        func() time.Time
	Locks      *HostnameLock
	Audit      func(ctx context.Context, event string, attrs map[string]any, level string)
	InstanceID func(ctx context.Context) string
}

// NewProvider returns a provider with the PHP timeouts and lock settings.
func NewProvider() *Provider {
	return &Provider{
		HTTP:    &http.Client{Timeout: 30 * time.Second},
		BaseURL: DefaultBaseURL,
		Now:     time.Now,
		Locks:   NewHostnameLock(),
		Audit:   audit.Log,
		InstanceID: func(context.Context) string {
			// config.Load reads APP_ID; the app config service is wired later
			// (F-02), so the provider reads the same environment value here.
			return os.Getenv("APP_ID")
		},
	}
}

// SyncZones reads every zone of a token from Cloudflare and stores it,
// dropping stored zones that the provider no longer has and that no managed
// record refers to. It returns the number of zones.
func (p *Provider) SyncZones(ctx context.Context, token *models.IntegrationToken) (int, error) {
	if token == nil {
		return 0, errors.New("sync zones: the integration token is missing")
	}

	var zones []cloudflareZone
	for page := 1; ; page++ {
		query := url.Values{"page": {fmt.Sprint(page)}, "per_page": {"50"}}
		response, err := p.do(ctx, token, http.MethodGet, "/zones?"+query.Encode(), nil)
		if err != nil {
			return 0, err
		}
		if response.Status == http.StatusForbidden {
			return 0, errors.New(missingPermissionMessage("Zone → Zone → Read"))
		}
		if !response.successful() || !response.success() {
			return 0, errors.New("Cloudflare zones could not be synchronized.")
		}

		var listed struct {
			Result     []cloudflareZone `json:"result"`
			ResultInfo struct {
				TotalPages int `json:"total_pages"`
			} `json:"result_info"`
		}
		if err := response.decode(&listed); err != nil {
			return 0, fmt.Errorf("decode the Cloudflare zones page %d: %w", page, err)
		}
		zones = append(zones, listed.Result...)

		total := listed.ResultInfo.TotalPages
		if total < 1 {
			total = 1
		}
		if page >= total {
			break
		}
	}

	ids := make([]string, 0, len(zones))
	for _, zone := range zones {
		ids = append(ids, zone.ID)
		_, _, err := model.UpdateOrCreate[models.DnsProviderZone](ctx,
			db.Values{"integration_token_id": token.ID, "provider_zone_id": zone.ID},
			db.Values{
				"name":         strings.ToLower(zone.Name),
				"account_id":   zone.accountID(),
				"account_name": zone.accountName(),
			},
		)
		if err != nil {
			return 0, fmt.Errorf("store Cloudflare zone %s: %w", zone.ID, err)
		}
	}

	if _, err := model.Query[models.DnsProviderZone]().
		WhereEq("integration_token_id", token.ID).
		WhereNotIn("provider_zone_id", ids).
		DoesntHave("managed_records").
		Delete(ctx); err != nil {
		return 0, fmt.Errorf("delete the zones that Cloudflare no longer has: %w", err)
	}

	metadata := map[string]any{}
	if token.Metadata != nil && token.Metadata.V != nil {
		if existing, ok := token.Metadata.V.(map[string]any); ok {
			metadata = existing
		}
	}
	metadata["zones_synced_at"] = p.now().Format(time.RFC3339)
	encoded := db.NewJSON[any](metadata)
	token.Metadata = &encoded
	if err := model.Save(ctx, token); err != nil {
		return 0, fmt.Errorf("mark token %d as zone-synced: %w", token.ID, err)
	}

	return len(zones), nil
}

// FindZones returns the zones of the team that manage hostname, the longest
// match only. Several tokens may manage the same zone.
func (p *Provider) FindZones(ctx context.Context, teamID int64, hostname string) ([]models.DnsProviderZone, error) {
	hostname = normalizeHostname(hostname)

	zones, err := model.Query[models.DnsProviderZone]().
		WhereHas("integration_token", func(q *model.Builder[models.IntegrationToken]) *model.Builder[models.IntegrationToken] {
			return q.WhereEq("team_id", teamID).WhereEq("provider", models.IntegrationProviderCloudflare)
		}).
		With("integration_token").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the DNS zones of team %d: %w", teamID, err)
	}

	matches := make([]models.DnsProviderZone, 0, 2)
	longest := 0
	for _, zone := range zones {
		name := strings.ToLower(zone.Name)
		if hostname != name && !strings.HasSuffix(hostname, "."+name) {
			continue
		}
		if len(zone.Name) > longest {
			longest = len(zone.Name)
			matches = matches[:0]
		}
		if len(zone.Name) == longest {
			matches = append(matches, zone)
		}
	}

	return matches, nil
}

// FindRecords returns the records of the given type (all types when nil) for
// one hostname. Several records form a round-robin set.
func (p *Provider) FindRecords(ctx context.Context, zone *models.DnsProviderZone, hostname string, recordType *string, timeoutSeconds int) ([]RemoteRecord, error) {
	hostname = normalizeHostname(hostname)
	token, err := p.tokenOf(ctx, zone)
	if err != nil {
		return nil, err
	}

	query := "?name=" + url.QueryEscape(hostname) + "&per_page=100"
	if recordType != nil {
		query = "?type=" + url.QueryEscape(*recordType) + "&name=" + url.QueryEscape(hostname) + "&per_page=100"
	}

	response, err := p.doWithTimeout(ctx, token, http.MethodGet, "/zones/"+zone.ProviderZoneID+"/dns_records"+query, nil, timeoutSeconds)
	if err != nil {
		return nil, err
	}
	if response.Status == http.StatusForbidden {
		return nil, errors.New(missingPermissionMessage("Zone → DNS → Edit"))
	}
	if !response.successful() {
		return nil, errors.New("Cloudflare DNS records could not be checked.")
	}

	var listed struct {
		Result []map[string]any `json:"result"`
	}
	if err := response.decode(&listed); err != nil {
		return nil, fmt.Errorf("decode the records of %s: %w", hostname, err)
	}

	records := make([]RemoteRecord, 0, len(listed.Result))
	for _, remote := range listed.Result {
		if remote == nil {
			continue
		}
		records = append(records, normalizeRemoteRecord(remote, hostname, recordType))
	}

	return records, nil
}

// SendsHostnameToAnotherServer reports whether Cloudflare sends hostname to
// another server than the given one. False when Coolify cannot tell.
func (p *Provider) SendsHostnameToAnotherServer(ctx context.Context, server *models.Server, hostname string, expectedIP *string, timeoutSeconds int) bool {
	hostname = normalizeHostname(hostname)
	if server == nil || server.TeamID == 0 {
		return false
	}

	zones, err := p.FindZones(ctx, server.TeamID, hostname)
	if err != nil || len(zones) == 0 {
		return false
	}
	zone := zones[0]

	addresses, err := AddressesForServer(ctx, server)
	if err != nil {
		return false
	}
	expected := append([]string(nil), addresses.Addresses()...)
	if expectedIP != nil && *expectedIP != "" {
		expected = append([]string{*expectedIP}, expected...)
	}
	if len(expected) == 0 {
		return false
	}

	names := []string{hostname}
	parent := afterFirstLabel(hostname)
	for strings.HasSuffix(parent, "."+zone.Name) {
		names = append(names, "*."+parent)
		parent = afterFirstLabel(parent)
	}
	if strings.HasSuffix(hostname, "."+zone.Name) {
		names = append(names, "*."+zone.Name)
	}

	for _, name := range names {
		records, err := p.FindRecords(ctx, &zone, name, nil, timeoutSeconds)
		if err != nil {
			return false
		}

		var matched []RemoteRecord
		for _, record := range records {
			if record.Type == "A" || record.Type == "AAAA" || record.Type == "CNAME" {
				matched = append(matched, record)
			}
		}
		if len(matched) == 0 {
			continue
		}
		for _, record := range matched {
			if record.Type == "CNAME" {
				return false
			}
		}

		for _, record := range matched {
			for _, address := range expected {
				if SameAddress(&record.Content, &address) {
					return false
				}
			}
		}

		return true
	}

	return false
}

// CreateRecord creates the record with Coolify's ownership comment, or adopts
// an existing record that already has the wanted content.
func (p *Provider) CreateRecord(ctx context.Context, zone *models.DnsProviderZone, hostname, content string, resource *ResourceRef, additional []ResourceRef, proxied *bool, onlyUnusedHostname bool) (*models.ManagedDnsRecord, error) {
	if err := p.assertResourcesManagedHere(managedResources(resource, additional)); err != nil {
		return nil, err
	}
	hostname = normalizeHostname(hostname)
	token, err := p.tokenOf(ctx, zone)
	if err != nil {
		return nil, err
	}

	var record *models.ManagedDnsRecord
	err = p.Locks.Run(ctx, token.TeamID, hostname, func(ctx context.Context) error {
		if onlyUnusedHostname {
			used, err := p.cleanup().ResourcesUsingHostname(ctx, hostname, resourceKeys(managedResources(resource, additional)))
			if err != nil {
				return err
			}
			if len(used) > 0 {
				return errors.New(TeamWideAccessMessage)
			}
		}

		created, err := p.createRecordLocked(ctx, zone, hostname, content, resource, proxied)
		if err != nil {
			return err
		}
		for index := range additional {
			if _, err := created.AddReference(ctx, additional[index].Type, additional[index].ID); err != nil {
				return err
			}
		}
		record = created

		return nil
	})
	if err != nil {
		if isLockTimeout(err) {
			return nil, &BusyError{}
		}

		return nil, err
	}

	return record, nil
}

func (p *Provider) createRecordLocked(ctx context.Context, zone *models.DnsProviderZone, hostname, content string, resource *ResourceRef, proxied *bool) (*models.ManagedDnsRecord, error) {
	recordType := RecordType(content)
	remoteRecords, err := p.conflictingRecords(ctx, zone, hostname, recordType)
	if err != nil {
		return nil, err
	}

	for _, remote := range remoteRecords {
		if remote.Type == recordType && SameAddress(&remote.Content, &content) {
			if remote.ID == "" {
				return nil, errors.New("Cloudflare DNS records could not be checked.")
			}
			record, err := p.trackExistingRecord(ctx, zone, remote, recordType, hostname, content, resource)
			if err != nil {
				return nil, err
			}
			p.auditDnsRecord(ctx, "adopted", zone, hostname, resource)

			return record, nil
		}
	}

	if len(remoteRecords) > 1 {
		return nil, fmt.Errorf("Several DNS records already exist for %s. Update them in Cloudflare.", hostname)
	}
	if len(remoteRecords) == 1 {
		remote := remoteRecords[0]

		return nil, &ConflictError{
			ProviderRecordID: remote.ID,
			CurrentValue:     remote.Content,
			ProposedValue:    content,
			CurrentComment:   remote.Comment,
		}
	}

	token, err := p.tokenOf(ctx, zone)
	if err != nil {
		return nil, err
	}
	enabled := token.ProxiedDNSEnabled()
	if proxied != nil {
		enabled = *proxied
	}

	uuid := newRecordUUID()
	body := createRecordBody{
		Type:    recordType,
		Name:    hostname,
		Content: content,
		TTL:     1,
		Proxied: enabled,
		Comment: models.OwnershipCommentFor(uuid, p.instanceID(ctx)),
	}
	response, err := p.do(ctx, token, http.MethodPost, "/zones/"+zone.ProviderZoneID+"/dns_records", body)
	if err != nil {
		return nil, err
	}
	if response.Status == http.StatusForbidden {
		return nil, errors.New(missingPermissionMessage("Zone → DNS → Edit"))
	}

	var created struct {
		Result struct {
			ID string `json:"id"`
		} `json:"result"`
	}
	if !response.successful() || response.decode(&created) != nil || created.Result.ID == "" {
		return nil, errors.New("Cloudflare could not create the DNS record.")
	}

	record := &models.ManagedDnsRecord{
		UUID:               uuid,
		TeamID:             token.TeamID,
		IntegrationTokenID: zone.IntegrationTokenID,
		DNSProviderZoneID:  zone.ID,
		ProviderRecordID:   created.Result.ID,
		Type:               recordType,
		Name:               hostname,
		Content:            content,
		Owned:              true,
	}
	if err := model.Create(ctx, record); err != nil {
		return nil, fmt.Errorf("store managed DNS record %s: %w", created.Result.ID, err)
	}
	if resource != nil {
		if _, err := record.AddReference(ctx, resource.Type, resource.ID); err != nil {
			return nil, err
		}
	}
	p.auditDnsRecord(ctx, "created", zone, hostname, resource)

	return record, nil
}

// ReplaceRecord points a conflicting record at the new content after an
// explicit user confirmation. Only the content (and the type, when it differs)
// change; TTL, comment, and other settings stay as they are.
func (p *Provider) ReplaceRecord(ctx context.Context, zone *models.DnsProviderZone, recordID, hostname, content string, resource *ResourceRef, expectedCurrent *string, additional []ResourceRef, proxied bool, onlyUnusedCoolifyRecord bool) (*models.ManagedDnsRecord, error) {
	if err := p.assertResourcesManagedHere(managedResources(resource, additional)); err != nil {
		return nil, err
	}
	hostname = normalizeHostname(hostname)
	token, err := p.tokenOf(ctx, zone)
	if err != nil {
		return nil, err
	}

	var users []ResourceRef
	if onlyUnusedCoolifyRecord {
		users = managedResources(resource, additional)
	}

	var record *models.ManagedDnsRecord
	err = p.Locks.Run(ctx, token.TeamID, hostname, func(ctx context.Context) error {
		replaced, err := p.replaceRecordLocked(ctx, zone, recordID, hostname, content, resource, expectedCurrent, proxied, users)
		if err != nil {
			return err
		}
		for index := range additional {
			if _, err := replaced.AddReference(ctx, additional[index].Type, additional[index].ID); err != nil {
				return err
			}
		}
		record = replaced

		return nil
	})
	if err != nil {
		if isLockTimeout(err) {
			return nil, &BusyError{}
		}

		return nil, err
	}

	return record, nil
}

func (p *Provider) replaceRecordLocked(ctx context.Context, zone *models.DnsProviderZone, recordID, hostname, content string, resource *ResourceRef, expectedCurrent *string, proxied bool, onlyUnusedCoolifyRecordOf []ResourceRef) (*models.ManagedDnsRecord, error) {
	recordType := RecordType(content)
	remoteRecords, err := p.conflictingRecords(ctx, zone, hostname, recordType)
	if err != nil {
		return nil, err
	}
	if len(remoteRecords) > 1 {
		return nil, fmt.Errorf("Several DNS records already exist for %s. Update them in Cloudflare.", hostname)
	}

	var remote *RemoteRecord
	if len(remoteRecords) == 1 {
		remote = &remoteRecords[0]
	}
	stale := remote == nil || remote.ID == "" || remote.ID != recordID ||
		(expectedCurrent != nil && !SameAddress(&remote.Content, expectedCurrent)) ||
		remote.Name != hostname
	if stale {
		return nil, errors.New("The DNS conflict is no longer available. Check the record again.")
	}
	if onlyUnusedCoolifyRecordOf != nil {
		unused, err := p.cleanup().IsUnusedCoolifyRecord(ctx, zone, remote.ID, remote.Comment, hostname, onlyUnusedCoolifyRecordOf)
		if err != nil {
			return nil, err
		}
		if !unused {
			return nil, errors.New(TeamWideAccessMessage)
		}
	}

	changes := patchRecordBody{Content: content}
	if remote.Type != recordType {
		changes.Type = recordType
	}
	if proxied {
		changes.Proxied = true
	}

	token, err := p.tokenOf(ctx, zone)
	if err != nil {
		return nil, err
	}
	response, err := p.do(ctx, token, http.MethodPatch, "/zones/"+zone.ProviderZoneID+"/dns_records/"+remote.ID, changes)
	if err != nil {
		return nil, err
	}
	if response.Status == http.StatusForbidden {
		return nil, errors.New(missingPermissionMessage("Zone → DNS → Edit"))
	}
	if !response.successful() {
		return nil, errors.New("Cloudflare could not replace the conflicting DNS record.")
	}

	record, err := p.trackExistingRecord(ctx, zone, *remote, recordType, hostname, content, resource)
	if err != nil {
		return nil, err
	}
	p.auditDnsRecord(ctx, "replaced", zone, hostname, resource)

	return record, nil
}

// DeleteRecord deletes the provider record only when Coolify created it and it
// still carries Coolify's ownership comment and value. The local row is
// removed when the provider record is gone.
func (p *Provider) DeleteRecord(ctx context.Context, record *models.ManagedDnsRecord, resource *ResourceRef) (DeletionResult, error) {
	if !record.Owned {
		return NotOwned, nil
	}
	if err := p.loadRecordRelations(ctx, record); err != nil {
		return Failed, err
	}

	path := "/zones/" + record.Zone.ProviderZoneID + "/dns_records/" + record.ProviderRecordID
	token := record.IntegrationToken

	response, err := p.do(ctx, token, http.MethodGet, path, nil)
	if err != nil {
		return Failed, nil
	}
	if response.Status == http.StatusNotFound {
		return p.forgetDeletedRecord(ctx, record, AlreadyGone, resource)
	}

	var fetched struct {
		Result map[string]any `json:"result"`
	}
	if !response.successful() || response.decode(&fetched) != nil || fetched.Result == nil {
		return Failed, nil
	}
	remote := fetched.Result

	remoteType, _ := remote["type"].(string)
	remoteName, _ := remote["name"].(string)
	remoteContent, _ := remote["content"].(string)
	remoteComment, _ := remote["comment"].(string)
	comment := record.OwnershipComment(p.instanceID(ctx))
	if remoteType != record.Type ||
		strings.ToLower(remoteName) != record.Name ||
		!SameAddress(stringPointer(remoteContent), &record.Content) ||
		remoteComment != comment {
		return ChangedExternally, nil
	}

	deleteResponse, err := p.do(ctx, token, http.MethodDelete, path, nil)
	if err != nil {
		return Failed, nil
	}
	if deleteResponse.Status == http.StatusNotFound {
		return p.forgetDeletedRecord(ctx, record, AlreadyGone, resource)
	}
	if !deleteResponse.successful() {
		return Failed, nil
	}

	return p.forgetDeletedRecord(ctx, record, Deleted, resource)
}

// AdoptRecord takes over a record that another Coolify instance created, after
// a server transfer. It never reports an error; false means nothing changed.
func (p *Provider) AdoptRecord(ctx context.Context, record *models.ManagedDnsRecord, previousComment string) bool {
	if err := p.loadRecordRelations(ctx, record); err != nil || record.Zone == nil || record.IntegrationToken == nil || record.IntegrationToken.Provider != models.IntegrationProviderCloudflare {
		return false
	}

	adopted := false
	err := p.Locks.Run(ctx, record.IntegrationToken.TeamID, record.Name, func(ctx context.Context) error {
		result, err := p.adoptRecordLocked(ctx, record, previousComment)
		adopted = result

		return err
	})

	return err == nil && adopted
}

// ReclaimRecord takes a record back after a take back, when another Coolify
// instance may have adopted it meanwhile. The comment must be an ownership
// comment for this record uuid, from this or any other instance.
func (p *Provider) ReclaimRecord(ctx context.Context, record *models.ManagedDnsRecord) bool {
	if err := p.loadRecordRelations(ctx, record); err != nil || record.Zone == nil || record.IntegrationToken == nil || record.IntegrationToken.Provider != models.IntegrationProviderCloudflare {
		return false
	}

	reclaimed := false
	err := p.Locks.Run(ctx, record.IntegrationToken.TeamID, record.Name, func(ctx context.Context) error {
		path := "/zones/" + record.Zone.ProviderZoneID + "/dns_records/" + record.ProviderRecordID
		response, err := p.do(ctx, record.IntegrationToken, http.MethodGet, path, nil)
		if err != nil {
			return err
		}

		var fetched struct {
			Result struct {
				Comment *string `json:"comment"`
			} `json:"result"`
		}
		if response.decode(&fetched) != nil || fetched.Result.Comment == nil {
			return nil
		}
		comment := *fetched.Result.Comment
		if !ownershipCommentForUUID(comment, record.UUID) {
			return nil
		}
		if comment == record.OwnershipComment(p.instanceID(ctx)) {
			reclaimed = true

			return nil
		}
		reclaimed, err = p.adoptRecordLocked(ctx, record, comment)

		return err
	})

	return err == nil && reclaimed
}

func (p *Provider) adoptRecordLocked(ctx context.Context, record *models.ManagedDnsRecord, previousComment string) (bool, error) {
	path := "/zones/" + record.Zone.ProviderZoneID + "/dns_records/" + record.ProviderRecordID
	response, err := p.do(ctx, record.IntegrationToken, http.MethodGet, path, nil)
	if err != nil {
		return false, err
	}

	var fetched struct {
		Result map[string]any `json:"result"`
	}
	if !response.successful() || response.decode(&fetched) != nil || fetched.Result == nil {
		return false, nil
	}

	remote := fetched.Result
	remoteType, _ := remote["type"].(string)
	remoteName, _ := remote["name"].(string)
	remoteContent, _ := remote["content"].(string)
	remoteComment, _ := remote["comment"].(string)
	if remoteType != record.Type ||
		strings.ToLower(remoteName) != record.Name ||
		!SameAddress(stringPointer(remoteContent), &record.Content) ||
		remoteComment != previousComment {
		return false, nil
	}

	comment := record.OwnershipComment(p.instanceID(ctx))
	patch, err := p.do(ctx, record.IntegrationToken, http.MethodPatch, path, patchCommentBody{Comment: comment})
	if err != nil || !patch.successful() {
		return false, nil
	}
	p.auditDnsRecord(ctx, "ownership_adopted", record.Zone, record.Name, nil)

	return true, nil
}

func (p *Provider) forgetDeletedRecord(ctx context.Context, record *models.ManagedDnsRecord, result DeletionResult, resource *ResourceRef) (DeletionResult, error) {
	action := "already_deleted"
	if result == Deleted {
		action = "deleted"
	}
	if err := model.Delete(ctx, record); err != nil {
		return Failed, fmt.Errorf("delete managed DNS record %d: %w", record.ID, err)
	}
	p.auditDnsRecord(ctx, action, record.Zone, record.Name, resource)

	return result, nil
}

// trackExistingRecord stores a record that already exists in the provider. New
// rows are never owned; an owned row whose provider comment no longer matches
// loses its ownership.
func (p *Provider) trackExistingRecord(ctx context.Context, zone *models.DnsProviderZone, remote RemoteRecord, recordType, name, content string, resource *ResourceRef) (*models.ManagedDnsRecord, error) {
	token, err := p.tokenOf(ctx, zone)
	if err != nil {
		return nil, err
	}

	record, created, err := model.FirstOrCreate[models.ManagedDnsRecord](ctx,
		db.Values{"dns_provider_zone_id": zone.ID, "provider_record_id": remote.ID},
		db.Values{
			"team_id":              token.TeamID,
			"integration_token_id": zone.IntegrationTokenID,
			"type":                 recordType,
			"name":                 name,
			"content":              content,
		},
	)
	if err != nil {
		return nil, fmt.Errorf("track provider record %s: %w", remote.ID, err)
	}

	comment := record.OwnershipComment(p.instanceID(ctx))
	if !created || remote.Comment == nil || *remote.Comment != comment {
		record.Owned = false
	}
	record.TeamID = token.TeamID
	record.IntegrationTokenID = zone.IntegrationTokenID
	record.Type = recordType
	record.Name = name
	record.Content = content
	if err := model.Save(ctx, &record); err != nil {
		return nil, fmt.Errorf("store provider record %s: %w", remote.ID, err)
	}
	if resource != nil {
		if _, err := record.AddReference(ctx, resource.Type, resource.ID); err != nil {
			return nil, err
		}
	}

	return &record, nil
}

// conflictingRecords returns the records that block a new record of the type.
// A CNAME cannot share its name with A, AAAA, or other CNAME records.
func (p *Provider) conflictingRecords(ctx context.Context, zone *models.DnsProviderZone, hostname, recordType string) ([]RemoteRecord, error) {
	if recordType != "CNAME" {
		return p.FindRecords(ctx, zone, hostname, &recordType, 30)
	}

	records, err := p.FindRecords(ctx, zone, hostname, nil, 30)
	if err != nil {
		return nil, err
	}

	conflicts := make([]RemoteRecord, 0, len(records))
	for _, record := range records {
		if record.Type == "A" || record.Type == "AAAA" || record.Type == "CNAME" {
			conflicts = append(conflicts, record)
		}
	}

	return conflicts, nil
}

func (p *Provider) assertResourcesManagedHere(resources []ResourceRef) error {
	for index := range resources {
		if resources[index].Server == nil {
			continue
		}
		if err := resources[index].Server.AssertNotTransferredAway(); err != nil {
			return fmt.Errorf("change DNS of resource %s %d: %w", resources[index].Type, resources[index].ID, err)
		}
	}

	return nil
}

func (p *Provider) auditDnsRecord(ctx context.Context, action string, zone *models.DnsProviderZone, hostname string, resource *ResourceRef) {
	resourceType := "dns_record"
	attrs := map[string]any{
		"provider": "cloudflare",
		"hostname": hostname,
	}
	if zone != nil {
		attrs["zone"] = zone.Name
		if token, err := p.tokenOf(ctx, zone); err == nil {
			attrs["team_id"] = token.TeamID
		}
	}
	if resource != nil {
		resourceType = resourceTypeName(resource.Type)
		attrs["resource"] = resourceType
		if resource.UUID != nil {
			attrs[resourceType+"_uuid"] = *resource.UUID
		}
		if resource.Name != nil {
			attrs[resourceType+"_name"] = *resource.Name
		}
	}

	source := "system"
	if audit.TokenFromContext(ctx) != nil {
		source = "api"
	} else if auth.ID(ctx) != "" {
		source = "ui"
	}
	if p.Audit != nil {
		p.Audit(ctx, source+".dns_record."+action, attrs, models.AuditLevelInfo)
	}
}

func (p *Provider) tokenOf(ctx context.Context, zone *models.DnsProviderZone) (*models.IntegrationToken, error) {
	if zone == nil {
		return nil, errors.New("the DNS zone is missing")
	}
	if zone.IntegrationToken != nil {
		return zone.IntegrationToken, nil
	}

	token, err := model.Query[models.IntegrationToken]().Find(ctx, zone.IntegrationTokenID)
	if err != nil {
		return nil, fmt.Errorf("load the integration token of zone %d: %w", zone.ID, err)
	}
	zone.IntegrationToken = &token

	return &token, nil
}

func (p *Provider) loadRecordRelations(ctx context.Context, record *models.ManagedDnsRecord) error {
	if record == nil {
		return errors.New("the DNS record is missing")
	}
	if record.Zone == nil {
		zone, err := model.Query[models.DnsProviderZone]().Find(ctx, record.DNSProviderZoneID)
		if err != nil {
			return fmt.Errorf("load the zone of managed DNS record %d: %w", record.ID, err)
		}
		record.Zone = &zone
	}
	if record.IntegrationToken == nil {
		token, err := model.Query[models.IntegrationToken]().Find(ctx, record.IntegrationTokenID)
		if err != nil {
			return fmt.Errorf("load the token of managed DNS record %d: %w", record.ID, err)
		}
		record.IntegrationToken = &token
	}

	return nil
}

func (p *Provider) cleanup() *Cleanup {
	return &Cleanup{Provider: p, Locks: p.Locks, Now: p.Now}
}

func (p *Provider) instanceID(ctx context.Context) string {
	if p.InstanceID == nil {
		return ""
	}

	return p.InstanceID(ctx)
}

func (p *Provider) now() time.Time {
	if p.Now == nil {
		return time.Now()
	}

	return p.Now()
}

func (p *Provider) do(ctx context.Context, token *models.IntegrationToken, method, path string, body any) (*cloudflareResponse, error) {
	return p.doWithTimeout(ctx, token, method, path, body, 30)
}

func (p *Provider) doWithTimeout(ctx context.Context, token *models.IntegrationToken, method, path string, body any, timeoutSeconds int) (*cloudflareResponse, error) {
	if token == nil {
		return nil, errors.New("the Cloudflare token is missing")
	}

	base := p.BaseURL
	if base == "" {
		base = DefaultBaseURL
	}

	var payload []byte
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("encode the Cloudflare request %s %s: %w", method, path, err)
		}
		payload = encoded
	}

	request, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(base, "/")+path, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("build the Cloudflare request %s %s: %w", method, path, err)
	}
	request.Header.Set("Authorization", "Bearer "+token.Token.Value)
	request.Header.Set("Accept", "application/json")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}

	client := p.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	if timeoutSeconds > 0 {
		requestCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSeconds)*time.Second)
		defer cancel()
		request = request.WithContext(requestCtx)
	}

	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("send the Cloudflare request %s %s: %w", method, path, err)
	}
	defer response.Body.Close()

	read, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, fmt.Errorf("read the Cloudflare answer %s %s: %w", method, path, err)
	}

	return &cloudflareResponse{Status: response.StatusCode, Body: read}, nil
}

type cloudflareResponse struct {
	Status int
	Body   []byte
}

func (r *cloudflareResponse) successful() bool {
	return r.Status >= 200 && r.Status < 300
}

func (r *cloudflareResponse) success() bool {
	var body struct {
		Success bool `json:"success"`
	}

	return r.decode(&body) == nil && body.Success
}

func (r *cloudflareResponse) decode(target any) error {
	return json.Unmarshal(r.Body, target)
}

type cloudflareZone struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Account *struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"account"`
}

func (z cloudflareZone) accountID() *string {
	if z.Account == nil {
		return nil
	}

	return stringPointer(z.Account.ID)
}

func (z cloudflareZone) accountName() *string {
	if z.Account == nil {
		return nil
	}

	return stringPointer(z.Account.Name)
}

type createRecordBody struct {
	Type    string `json:"type"`
	Name    string `json:"name"`
	Content string `json:"content"`
	TTL     int    `json:"ttl"`
	Proxied bool   `json:"proxied"`
	Comment string `json:"comment"`
}

type patchRecordBody struct {
	Content string `json:"content"`
	Type    string `json:"type,omitempty"`
	Proxied bool   `json:"proxied,omitempty"`
}

type patchCommentBody struct {
	Comment string `json:"comment"`
}

func normalizeRemoteRecord(remote map[string]any, hostname string, recordType *string) RemoteRecord {
	normalized := RemoteRecord{
		ID:      stringValue(remote["id"]),
		Type:    stringValue(remote["type"]),
		Name:    strings.ToLower(stringValue(remote["name"])),
		Content: stringValue(remote["content"]),
	}
	if normalized.Type == "" && recordType != nil {
		normalized.Type = *recordType
	}
	if normalized.Name == "" {
		normalized.Name = hostname
	}
	if proxied, ok := remote["proxied"].(bool); ok {
		normalized.Proxied = &proxied
	}
	if ttl, ok := remote["ttl"].(float64); ok {
		value := int64(ttl)
		normalized.TTL = &value
	}
	if comment, ok := remote["comment"].(string); ok {
		normalized.Comment = &comment
	}

	return normalized
}

func missingPermissionMessage(permission string) string {
	return "The Cloudflare token needs the " + permission + " permission."
}

func normalizeHostname(hostname string) string {
	return strings.ToLower(strings.TrimRight(strings.TrimSpace(hostname), "."))
}

func afterFirstLabel(value string) string {
	if index := strings.Index(value, "."); index >= 0 {
		return value[index+1:]
	}

	return ""
}

func resourceKeys(resources []ResourceRef) []string {
	keys := make([]string, 0, len(resources))
	for _, resource := range resources {
		keys = append(keys, resource.Key())
	}

	return keys
}

func managedResources(resource *ResourceRef, additional []ResourceRef) []ResourceRef {
	resources := make([]ResourceRef, 0, len(additional)+1)
	if resource != nil {
		resources = append(resources, *resource)
	}

	return append(resources, additional...)
}

func resourceTypeName(morphClass string) string {
	if index := strings.LastIndex(morphClass, `\`); index >= 0 {
		morphClass = morphClass[index+1:]
	}

	var builder strings.Builder
	for index, char := range morphClass {
		if char >= 'A' && char <= 'Z' {
			if index > 0 {
				builder.WriteByte('_')
			}
			builder.WriteRune(char - 'A' + 'a')
			continue
		}
		builder.WriteRune(char)
	}

	return builder.String()
}

func ownershipCommentForUUID(comment, uuid string) bool {
	prefix := models.ManagedDnsRecordOwnershipCommentPrefix + " "
	if !strings.HasPrefix(comment, prefix) {
		return false
	}
	rest := strings.TrimPrefix(comment, prefix)
	separator := strings.LastIndex(rest, "/")
	if separator <= 0 {
		return false
	}
	instance := rest[:separator]

	return instance != "" && !strings.ContainsAny(instance, " \t") && rest[separator+1:] == uuid
}

func stringPointer(value string) *string {
	return &value
}

// newRecordUUID returns the 24-character lower-case public id that a new
// managed record uses, like new_public_id() in PHP.
func newRecordUUID() string {
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	buffer := make([]byte, 24)
	if _, err := rand.Read(buffer); err != nil {
		return fmt.Sprintf("%024x", time.Now().UnixNano())
	}
	for index := range buffer {
		buffer[index] = alphabet[int(buffer[index])%len(alphabet)]
	}

	return string(buffer)
}

func stringValue(value any) string {
	text, _ := value.(string)

	return text
}
