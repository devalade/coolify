package dns

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"go.laravel.com/model"

	"app/models"
)

// ErrManagedRecordNotFound means no managed record of the hostname references
// the resource.
var ErrManagedRecordNotFound = errors.New("no managed DNS record of this hostname references the resource")

// ValidationError is a rejected DNS request, with the field it names so a
// handler can return a 422 like the PHP ValidationException.
type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string {
	return e.Message
}

// RecordData is one managed record as the DNS API returns it.
type RecordData struct {
	UUID                 string  `json:"uuid"`
	Hostname             string  `json:"hostname"`
	Type                 string  `json:"type"`
	Address              string  `json:"address"`
	Owned                bool    `json:"owned"`
	IntegrationTokenUUID *string `json:"integration_token_uuid"`
}

// ProviderOption is one connected provider that manages a hostname.
type ProviderOption struct {
	IntegrationTokenUUID string `json:"integration_token_uuid"`
	IntegrationTokenName string `json:"integration_token_name"`
	Zone                 string `json:"zone"`
	AutomaticDNS         bool   `json:"automatic_dns"`
	ProxiedDNS           bool   `json:"proxied_dns"`
}

// HostnameStatus is the provider and record view of one hostname.
type HostnameStatus struct {
	Hostname  string           `json:"hostname"`
	Providers []ProviderOption `json:"providers"`
	Records   []RecordData     `json:"records"`
}

// ResourceStatus is the DNS state of an application or service.
type ResourceStatus struct {
	DefaultAddress  *string          `json:"default_address"`
	PublicAddresses []string         `json:"public_addresses"`
	Hostnames       []HostnameStatus `json:"hostnames"`
}

// ResourceRecords serves managed DNS records for the saved domains of an
// application or a service (the DNS API). A service domain belongs to one of
// its service applications; that application references the record.
type ResourceRecords struct {
	Provider *Provider
	Cleanup  *Cleanup
	// TeamDNSCheck answers the useTeamCredentials gate of the resource. The
	// policy arrives with M-17; until then a caller passes the check, and the
	// zero value keeps the safe default of only unused hostnames.
	TeamDNSCheck func(ctx context.Context, resource ResourceRef) bool
	// Queue schedules ConfigureDnsRecordJob. The jobs wave wires it.
	Queue func(ctx context.Context, job ConfigureRecord) error
}

// ConfigureRecord is the queued input of ConfigureDnsRecordJob.
type ConfigureRecord struct {
	TeamID             int64
	ZoneID             int64
	ResourceType       *string
	ResourceID         *int64
	Hostname           string
	Content            string
	OnlyUnusedHostname bool
}

// HostnameUsers lists the hostnames of the resource with the models that use
// them, sorted by hostname.
func (s *ResourceRecords) HostnameUsers(ctx context.Context, resource ResourceRef) (map[string][]ResourceRef, error) {
	modelsUnderResource, _, err := s.domainModels(ctx, resource)
	if err != nil {
		return nil, err
	}

	users := map[string][]ResourceRef{}
	for _, domainModel := range modelsUnderResource {
		for _, hostname := range domainModel.hostnames() {
			users[hostname] = append(users[hostname], domainModel.Ref)
		}
	}

	return users, nil
}

// Status reads the providers and managed records of every hostname of the
// resource. It reads only the database.
func (s *ResourceRecords) Status(ctx context.Context, resource ResourceRef) (*ResourceStatus, error) {
	refs, teamID, err := s.domainModels(ctx, resource)
	if err != nil {
		return nil, err
	}

	hostnames := make([]string, 0, len(refs))
	seen := map[string]bool{}
	for _, ref := range refs {
		for _, hostname := range ref.hostnames() {
			if !seen[hostname] {
				seen[hostname] = true
				hostnames = append(hostnames, hostname)
			}
		}
	}
	sort.Strings(hostnames)

	records := []models.ManagedDnsRecord{}
	if len(hostnames) > 0 {
		records, err = model.Query[models.ManagedDnsRecord]().
			WhereEq("team_id", teamID).
			WhereIn("name", hostnames).
			With("integration_token").
			Get(ctx)
		if err != nil {
			return nil, fmt.Errorf("load the managed records of %s %d: %w", resource.Type, resource.ID, err)
		}
	}

	addresses, err := s.addresses(ctx, resource)
	if err != nil {
		return nil, err
	}

	status := &ResourceStatus{DefaultAddress: addresses.RecordContent(nil), PublicAddresses: addresses.PublicAddresses(), Hostnames: make([]HostnameStatus, 0, len(hostnames))}
	for _, hostname := range hostnames {
		zones, err := s.provider().FindZones(ctx, teamID, hostname)
		if err != nil {
			return nil, err
		}
		providers := make([]ProviderOption, 0, len(zones))
		for _, zone := range zones {
			if zone.IntegrationToken == nil {
				continue
			}
			providers = append(providers, ProviderOption{
				IntegrationTokenUUID: zone.IntegrationToken.UUID,
				IntegrationTokenName: zone.IntegrationToken.Name,
				Zone:                 zone.Name,
				AutomaticDNS:         zone.IntegrationToken.AutomaticDNSEnabled(),
				ProxiedDNS:           zone.IntegrationToken.ProxiedDNSEnabled(),
			})
		}

		hostnameRecords := make([]RecordData, 0, 2)
		for index := range records {
			if records[index].Name == hostname {
				hostnameRecords = append(hostnameRecords, buildRecordData(&records[index]))
			}
		}

		status.Hostnames = append(status.Hostnames, HostnameStatus{Hostname: hostname, Providers: providers, Records: hostnameRecords})
	}

	return status, nil
}

// Create adds a record for a hostname of the resource.
func (s *ResourceRecords) Create(ctx context.Context, resource ResourceRef, hostname string, integrationTokenUUID *string, content *string) (*models.ManagedDnsRecord, error) {
	prepared, err := s.prepare(ctx, resource, hostname, integrationTokenUUID, content)
	if err != nil {
		return nil, err
	}

	primary := prepared.users[0]
	additional := prepared.users[1:]
	onlyUnused := !s.canUseTeamDNS(ctx, resource)

	return s.provider().CreateRecord(ctx, prepared.zone, prepared.hostname, prepared.content, &primary, additional, nil, onlyUnused)
}

// Replace points the conflicting record from a create response at the server.
func (s *ResourceRecords) Replace(ctx context.Context, resource ResourceRef, hostname string, integrationTokenUUID *string, recordID, currentContent string, content *string) (*models.ManagedDnsRecord, error) {
	prepared, err := s.prepare(ctx, resource, hostname, integrationTokenUUID, content)
	if err != nil {
		return nil, err
	}

	primary := prepared.users[0]
	additional := prepared.users[1:]

	return s.provider().ReplaceRecord(ctx, prepared.zone, recordID, prepared.hostname, prepared.content, &primary, &currentContent, additional, false, !s.canUseTeamDNS(ctx, resource))
}

// Release drops the resource's references to the managed record of a hostname
// that the resource no longer uses. The provider record is deleted only when
// deleteRecord is set, Coolify created it, and nothing else uses the hostname.
func (s *ResourceRecords) Release(ctx context.Context, resource ResourceRef, hostname string, deleteRecord bool) (*DeletionResult, error) {
	hostname = normalizeHostname(hostname)

	users, err := s.HostnameUsers(ctx, resource)
	if err != nil {
		return nil, err
	}
	if _, used := users[hostname]; used {
		return nil, &ValidationError{Field: "hostname", Message: "The resource still uses " + hostname + ". Remove the domain first; its DNS record is then released."}
	}

	domainModels, teamID, err := s.domainModels(ctx, resource)
	if err != nil {
		return nil, err
	}

	var results []DeletionResult
	for _, domainModel := range domainModels {
		referenced, err := model.Query[models.ManagedDnsRecord]().
			WhereEq("team_id", teamID).
			WhereEq("name", hostname).
			WhereHas("references", func(q *model.Builder[models.ManagedDnsRecordReference]) *model.Builder[models.ManagedDnsRecordReference] {
				return q.WhereEq("resource_type", domainModel.Ref.Type).WhereEq("resource_id", domainModel.Ref.ID)
			}).
			Exists(ctx)
		if err != nil {
			return nil, err
		}
		if !referenced {
			continue
		}

		result, err := s.cleanup().ReleaseHostname(ctx, &domainModel.Ref, hostname, teamID, deleteRecord)
		if err != nil {
			return nil, err
		}
		if result != nil {
			results = append(results, *result)
		}
	}
	if len(results) == 0 {
		if users == nil {
			users = map[string][]ResourceRef{}
		}
		return nil, ErrManagedRecordNotFound
	}

	for _, result := range results {
		if result.ShouldRetry() {
			return &result, nil
		}
	}
	for _, result := range results {
		if result == ChangedExternally {
			return &result, nil
		}
	}

	return &results[0], nil
}

// QueueAutomaticRecords queues a record for each hostname added since
// previousHostnames, when exactly one zone of the team manages the hostname
// and its token has automatic DNS on. It returns the hostnames it queued.
func (s *ResourceRecords) QueueAutomaticRecords(ctx context.Context, resource ResourceRef, previousHostnames []string) ([]string, error) {
	users, err := s.HostnameUsers(ctx, resource)
	if err != nil {
		return nil, err
	}

	added := make([]string, 0, len(users))
	for hostname := range users {
		if containsString(previousHostnames, hostname) {
			continue
		}
		allowed, err := s.MayClaimHostname(ctx, resource, hostname)
		if err != nil {
			return nil, err
		}
		if allowed {
			added = append(added, hostname)
		}
	}
	sort.Strings(added)
	if len(added) == 0 {
		return nil, nil
	}

	_, teamID, err := s.domainModels(ctx, resource)
	if err != nil {
		return nil, err
	}

	type automaticZone struct {
		hostname string
		zone     models.DnsProviderZone
	}
	zones := make([]automaticZone, 0, len(added))
	for _, hostname := range added {
		matches, err := s.provider().FindZones(ctx, teamID, hostname)
		if err != nil {
			return nil, err
		}
		if len(matches) != 1 || matches[0].IntegrationToken == nil || !matches[0].IntegrationToken.AutomaticDNSEnabled() {
			continue
		}
		zones = append(zones, automaticZone{hostname: hostname, zone: matches[0]})
	}
	if len(zones) == 0 {
		return nil, nil
	}

	addresses, err := s.addresses(ctx, resource)
	if err != nil {
		return nil, err
	}
	content := addresses.RecordContent(nil)
	if content == nil {
		return nil, nil
	}

	queued := make([]string, 0, len(zones))
	onlyUnused := !s.canUseTeamDNS(ctx, resource)
	for _, automatic := range zones {
		user := users[automatic.hostname][0]
		resourceType := user.Type
		resourceID := user.ID
		if s.Queue != nil {
			if err := s.Queue(ctx, ConfigureRecord{
				TeamID:             teamID,
				ZoneID:             automatic.zone.ID,
				ResourceType:       &resourceType,
				ResourceID:         &resourceID,
				Hostname:           automatic.hostname,
				Content:            *content,
				OnlyUnusedHostname: onlyUnused,
			}); err != nil {
				return nil, err
			}
		}
		queued = append(queued, automatic.hostname)
	}

	return queued, nil
}

// MayClaimHostname reports whether the caller may point the hostname at the
// resource with the team's integration token: with write access on the whole
// team, or when no other resource uses the hostname.
func (s *ResourceRecords) MayClaimHostname(ctx context.Context, resource ResourceRef, hostname string) (bool, error) {
	if s.canUseTeamDNS(ctx, resource) {
		return true, nil
	}

	domainModels, _, err := s.domainModels(ctx, resource)
	if err != nil {
		return false, err
	}
	own := make([]ResourceRef, 0, len(domainModels))
	for _, domainModel := range domainModels {
		own = append(own, domainModel.Ref)
	}

	used, err := s.cleanup().ResourcesUsingHostname(ctx, hostname, resourceKeys(own))
	if err != nil {
		return false, err
	}

	return len(used) == 0, nil
}

// CanUseTeamDNS reports whether the caller may use the team's integration
// token for the resource.
func (s *ResourceRecords) CanUseTeamDNS(ctx context.Context, resource ResourceRef) bool {
	return s.canUseTeamDNS(ctx, resource)
}

// RecordDataOf is the API view of one managed record.
func RecordDataOf(record *models.ManagedDnsRecord) RecordData {
	return buildRecordData(record)
}

type preparedRecord struct {
	hostname string
	users    []ResourceRef
	zone     *models.DnsProviderZone
	content  string
}

func (s *ResourceRecords) prepare(ctx context.Context, resource ResourceRef, hostname string, integrationTokenUUID *string, content *string) (*preparedRecord, error) {
	hostname = normalizeHostname(hostname)

	users, err := s.HostnameUsers(ctx, resource)
	if err != nil {
		return nil, err
	}
	hostnameUsers, ok := users[hostname]
	if !ok {
		return nil, &ValidationError{Field: "hostname", Message: hostname + " is not a domain of this resource."}
	}
	allowed, err := s.MayClaimHostname(ctx, resource, hostname)
	if err != nil {
		return nil, err
	}
	if !allowed {
		return nil, errors.New(TeamWideAccessMessage)
	}

	addresses, err := s.addresses(ctx, resource)
	if err != nil {
		return nil, err
	}
	if len(addresses.PublicAddresses()) == 0 {
		return nil, &ValidationError{Field: "address", Message: NoPublicAddressMessage}
	}
	recordContent := addresses.RecordContent(content)
	if recordContent == nil {
		return nil, &ValidationError{Field: "address", Message: "The address must be a public address of the server: " + joinComma(addresses.PublicAddresses()) + "."}
	}

	_, teamID, err := s.domainModels(ctx, resource)
	if err != nil {
		return nil, err
	}
	zones, err := s.provider().FindZones(ctx, teamID, hostname)
	if err != nil {
		return nil, err
	}
	if integrationTokenUUID != nil {
		filtered := make([]models.DnsProviderZone, 0, len(zones))
		for _, zone := range zones {
			if zone.IntegrationToken != nil && zone.IntegrationToken.UUID == *integrationTokenUUID {
				filtered = append(filtered, zone)
			}
		}
		zones = filtered
	}
	if len(zones) == 0 {
		return nil, &ValidationError{Field: "integration_token_uuid", Message: "No connected DNS provider of the team manages " + hostname + "."}
	}
	if len(zones) > 1 {
		uuids := make([]string, 0, len(zones))
		for _, zone := range zones {
			if zone.IntegrationToken != nil {
				uuids = append(uuids, zone.IntegrationToken.UUID)
			}
		}

		return nil, &ValidationError{Field: "integration_token_uuid", Message: "Several DNS providers manage " + hostname + ". Set integration_token_uuid to one of: " + joinComma(uuids) + "."}
	}

	return &preparedRecord{hostname: hostname, users: hostnameUsers, zone: &zones[0], content: *recordContent}, nil
}

type resourceDomainModel struct {
	Ref     ResourceRef
	FQDN    *string
	Compose *string
	TeamID  int64
	Server  *models.Server
}

func (m resourceDomainModel) hostnames() []string {
	return HostnamesFrom(m.FQDN, m.Compose)
}

// domainModels returns the models that hold the domains: the application, or
// the applications of a service, with the team and server of the resource.
func (s *ResourceRecords) domainModels(ctx context.Context, resource ResourceRef) ([]resourceDomainModel, int64, error) {
	switch resource.Type {
	case ApplicationType:
		application, err := model.Query[models.Application]().
			With("environment.project").
			Find(ctx, resource.ID)
		if err != nil {
			return nil, 0, fmt.Errorf("load application %d: %w", resource.ID, err)
		}
		server, err := application.DestinationServer(ctx)
		if err != nil {
			return nil, 0, err
		}
		domain := resourceDomainModel{
			Ref:     ResourceRef{Type: ApplicationType, ID: application.ID, UUID: &application.UUID, Name: &application.Name, Server: server},
			FQDN:    application.FQDN,
			Compose: application.DockerComposeDomains,
			Server:  server,
		}
		if application.Environment != nil && application.Environment.Project != nil {
			domain.TeamID = application.Environment.Project.TeamID
		}
		domain.Ref.TeamID = domain.TeamID

		return []resourceDomainModel{domain}, domain.TeamID, nil
	case "App\\Models\\Service":
		service, err := model.Query[models.Service]().
			With("environment.project", "server", "applications").
			Find(ctx, resource.ID)
		if err != nil {
			return nil, 0, fmt.Errorf("load service %d: %w", resource.ID, err)
		}
		teamID := int64(0)
		if service.Environment != nil && service.Environment.Project != nil {
			teamID = service.Environment.Project.TeamID
		}
		domains := make([]resourceDomainModel, 0, len(service.Applications))
		for index := range service.Applications {
			application := &service.Applications[index]
			domain := resourceDomainModel{
				Ref:    ResourceRef{Type: ServiceApplicationType, ID: application.ID, UUID: &application.UUID, Name: &application.Name, Server: service.Server, TeamID: teamID},
				FQDN:   application.FQDN,
				TeamID: teamID,
				Server: service.Server,
			}
			domains = append(domains, domain)
		}

		return domains, teamID, nil
	}

	return nil, 0, fmt.Errorf("unsupported DNS resource type %q", resource.Type)
}

func (s *ResourceRecords) addresses(ctx context.Context, resource ResourceRef) (*ServerAddresses, error) {
	switch resource.Type {
	case ApplicationType:
		application, err := model.Query[models.Application]().Find(ctx, resource.ID)
		if err != nil {
			return nil, fmt.Errorf("load application %d: %w", resource.ID, err)
		}
		server, err := application.DestinationServer(ctx)
		if err != nil {
			return nil, err
		}

		return AddressesForServer(ctx, server)
	case "App\\Models\\Service":
		service, err := model.Query[models.Service]().With("server").Find(ctx, resource.ID)
		if err != nil {
			return nil, fmt.Errorf("load service %d: %w", resource.ID, err)
		}

		return AddressesForServer(ctx, service.Server)
	}

	return &ServerAddresses{}, nil
}

func (s *ResourceRecords) canUseTeamDNS(ctx context.Context, resource ResourceRef) bool {
	if s.TeamDNSCheck == nil {
		return false
	}

	return s.TeamDNSCheck(ctx, resource)
}

func (s *ResourceRecords) provider() *Provider {
	if s.Provider == nil {
		s.Provider = NewProvider()
	}

	return s.Provider
}

func (s *ResourceRecords) cleanup() *Cleanup {
	if s.Cleanup != nil {
		return s.Cleanup
	}
	if s.Provider != nil && s.Provider.Locks != nil {
		return &Cleanup{Provider: s.Provider, Locks: s.Provider.Locks, Now: s.Provider.Now}
	}

	return &Cleanup{Provider: s.provider()}
}

func buildRecordData(record *models.ManagedDnsRecord) RecordData {
	data := RecordData{
		UUID:     record.UUID,
		Hostname: record.Name,
		Type:     record.Type,
		Address:  record.Content,
		Owned:    record.Owned,
	}
	if record.IntegrationToken != nil {
		data.IntegrationTokenUUID = &record.IntegrationToken.UUID
	}

	return data
}

func joinComma(values []string) string {
	joined := ""
	for index, value := range values {
		if index > 0 {
			joined += ", "
		}
		joined += value
	}

	return joined
}
