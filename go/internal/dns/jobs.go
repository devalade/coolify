package dns

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

// DomainDNSStatus is the result of one domain's DNS check, as the domain rows
// store it.
type DomainDNSStatus struct {
	Status     string  `json:"status"`
	Message    string  `json:"message"`
	ExpectedIP *string `json:"expected_ip"`
	CheckedAt  string  `json:"checked_at"`
}

// ConflictDetails describes the provider record that blocked a create.
type ConflictDetails struct {
	ZoneID   int64  `json:"zone_id"`
	RecordID string `json:"record_id"`
	Current  string `json:"current"`
	Proposed string `json:"proposed"`
}

// RecordConfiguration is what ConfigureDnsRecordJob reports when it finishes.
type RecordConfiguration struct {
	TeamID       int64
	ResourceType *string
	ResourceID   *int64
	Hostname     string
	Successful   bool
	TokenName    string
	Message      string
	Conflict     *ConflictDetails
}

// BusyError reports that another DNS change for the hostname held the lock, so
// the job should be released and tried again.
type BusyError struct {
	Attempts int
}

func (e *BusyError) Error() string {
	return "another DNS change for this hostname is still in progress"
}

// RetryDelay returns the wait before the next attempt, as PHP waits.
func (e *BusyError) RetryDelay() time.Duration {
	attempts := e.Attempts
	if attempts < 1 {
		attempts = 1
	}

	return time.Duration(10*attempts) * time.Second
}

// ConfigureRecord runs ConfigureDnsRecordJob. A record with another value
// blocks the create; Coolify replaces it only when Coolify created it and no
// other resource uses it.
func (p *Provider) ConfigureRecord(ctx context.Context, job ConfigureRecord) (*RecordConfiguration, error) {
	zone, err := model.Query[models.DnsProviderZone]().
		WhereEq("id", job.ZoneID).
		WhereHas("integration_token", func(q *model.Builder[models.IntegrationToken]) *model.Builder[models.IntegrationToken] {
			return q.WhereEq("team_id", job.TeamID)
		}).
		With("integration_token").
		First(ctx)
	if err != nil {
		return nil, fmt.Errorf("load DNS zone %d of team %d: %w", job.ZoneID, job.TeamID, err)
	}

	result := &RecordConfiguration{
		TeamID:       job.TeamID,
		ResourceType: job.ResourceType,
		ResourceID:   job.ResourceID,
		Hostname:     job.Hostname,
	}
	if zone.IntegrationToken != nil {
		result.TokenName = zone.IntegrationToken.Name
	}

	if !IsPublicAddress(job.Content) {
		result.Message = NoPublicAddressMessage

		return result, nil
	}

	resource, err := p.resourceRef(ctx, job.ResourceType, job.ResourceID)
	if err != nil {
		return nil, err
	}

	_, err = p.CreateRecord(ctx, &zone, job.Hostname, job.Content, resource, nil, nil, job.OnlyUnusedHostname)
	if err == nil {
		result.Successful = true
		result.Message = "DNS record added for " + normalizeHostname(job.Hostname) + "."

		return result, nil
	}

	var conflict *ConflictError
	if !errors.As(err, &conflict) {
		var busy *BusyError
		if errors.As(err, &busy) {
			return nil, err
		}
		result.Message = err.Error()

		return result, nil
	}

	unused := false
	if resource != nil {
		unused, err = p.cleanup().IsUnusedCoolifyRecord(ctx, &zone, conflict.ProviderRecordID, conflict.CurrentComment, job.Hostname, []ResourceRef{*resource})
		if err != nil {
			return nil, err
		}
	}
	if !unused {
		result.Message = conflict.Error()
		result.Conflict = &ConflictDetails{
			ZoneID:   zone.ID,
			RecordID: conflict.ProviderRecordID,
			Current:  conflict.CurrentValue,
			Proposed: conflict.ProposedValue,
		}

		return result, nil
	}

	if _, err := p.ReplaceRecord(ctx, &zone, conflict.ProviderRecordID, job.Hostname, job.Content, resource, &conflict.CurrentValue, nil, false, true); err != nil {
		var busy *BusyError
		if errors.As(err, &busy) {
			return nil, err
		}
		result.Message = err.Error()

		return result, nil
	}

	result.Successful = true
	result.Message = "DNS record replaced for " + normalizeHostname(job.Hostname) + ". It pointed to " + conflict.CurrentValue + ", which no other resource uses."

	return result, nil
}

// CheckDomainDNS runs the DNS check of one or more domains of a server.
func CheckDomainDNS(ctx context.Context, entries map[string]string, server *models.Server, expectedIP *string, skipForMultipleServers bool, timeoutSeconds int) (map[string]DomainDNSStatus, error) {
	settings, err := models.InstanceSettingsFor(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the instance settings for the DNS check: %w", err)
	}

	if settings == nil || !settings.IsDNSValidationEnabled {
		return sameDNSResult(entries, "skipped", "DNS validation is disabled in instance settings.", expectedIP), nil
	}
	if server == nil {
		return sameDNSResult(entries, "skipped", "No server available for DNS validation.", nil), nil
	}
	if skipForMultipleServers {
		return sameDNSResult(entries, "skipped", "DNS check skipped for multi-server applications.", expectedIP), nil
	}

	if timeoutSeconds <= 0 {
		timeoutSeconds = 5
	}
	deadline := time.Now().Add(time.Duration(timeoutSeconds) * time.Second)
	dnsServers := splitCSV(settings.CustomDNSServers)

	results := make(map[string]DomainDNSStatus, len(entries))
	for key, entry := range entries {
		results[key] = checkDomainDNS(entry, server, expectedIP, dnsServers, deadline)
	}

	return results, nil
}

// PersistDomainDNSResult stores the check result on the resource, but only
// while the row still waits for this check id. The row read and write happen
// in one transaction, and a removed row changes nothing.
func PersistDomainDNSResult(ctx context.Context, resourceType string, resourceID, checkID int64, results map[string]DomainDNSStatus) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		var statuses map[string]map[string]any
		var err error

		switch resourceType {
		case ApplicationType:
			application, findErr := model.Query[models.Application]().Find(ctx, resourceID)
			if findErr != nil {
				if db.IsNotFound(findErr) {
					return nil
				}

				return findErr
			}
			statuses = applicationStatuses(application.DomainDNSStatuses)
			err = applyDNSResults(statuses, checkID, results)
			if err != nil {
				return err
			}
			application.DomainDNSStatuses = statusesJSON(statuses)
			if err := model.Save(ctx, &application); err != nil {
				return fmt.Errorf("store the DNS status of application %d: %w", resourceID, err)
			}

			return nil
		case ApplicationPreviewType:
			preview, findErr := model.Query[models.ApplicationPreview]().Find(ctx, resourceID)
			if findErr != nil {
				if db.IsNotFound(findErr) {
					return nil
				}

				return findErr
			}
			statuses = applicationStatuses(preview.DomainDNSStatuses)
			if err := applyDNSResults(statuses, checkID, results); err != nil {
				return err
			}
			preview.DomainDNSStatuses = statusesJSON(statuses)
			if err := model.Save(ctx, &preview); err != nil {
				return fmt.Errorf("store the DNS status of preview %d: %w", resourceID, err)
			}

			return nil
		case ServiceApplicationType:
			application, findErr := model.Query[models.ServiceApplication]().Find(ctx, resourceID)
			if findErr != nil {
				if db.IsNotFound(findErr) {
					return nil
				}

				return findErr
			}
			statuses = applicationStatuses(application.DomainDNSStatuses)
			if err := applyDNSResults(statuses, checkID, results); err != nil {
				return err
			}
			application.DomainDNSStatuses = statusesJSON(statuses)
			if err := model.Save(ctx, &application); err != nil {
				return fmt.Errorf("store the DNS status of service application %d: %w", resourceID, err)
			}

			return nil
		}

		err = fmt.Errorf("unsupported DNS resource type %q", resourceType)

		return err
	})
}

// ReleaseManagedRecords runs ReleaseManagedDnsRecordsJob and reports whether
// the job should be tried again.
func (c *Cleanup) ReleaseManagedRecords(ctx context.Context, resourceType string, resourceID int64) bool {
	return !c.ReleaseResource(ctx, resourceType, resourceID)
}

// ReleaseRemovedHostnamesFor releases the records of hostnames that a live
// resource no longer uses, and reports whether a provider call failed.
func (c *Cleanup) ReleaseRemovedHostnamesFor(ctx context.Context, resourceType string, resourceID int64, teamID int64, hostnames []string) (bool, error) {
	resource, err := resourceByType(ctx, resourceType, resourceID)
	if err != nil {
		return false, err
	}
	if resource == nil {
		return false, nil
	}

	retry := false
	for _, hostname := range hostnames {
		result, err := c.ReleaseHostname(ctx, resource, hostname, teamID, true)
		if err != nil {
			return false, err
		}
		if result != nil && result.ShouldRetry() {
			retry = true
		}
	}

	return retry, nil
}

func (p *Provider) resourceRef(ctx context.Context, resourceType *string, resourceID *int64) (*ResourceRef, error) {
	if resourceType == nil || resourceID == nil {
		return nil, nil
	}

	return resourceByType(ctx, *resourceType, *resourceID)
}

func resourceByType(ctx context.Context, resourceType string, resourceID int64) (*ResourceRef, error) {
	switch resourceType {
	case ApplicationType:
		application, err := model.Query[models.Application]().Find(ctx, resourceID)
		if err != nil {
			if db.IsNotFound(err) {
				return nil, nil
			}

			return nil, err
		}
		ref := &ResourceRef{Type: ApplicationType, ID: application.ID, UUID: &application.UUID, Name: &application.Name}

		return ref, nil
	case ApplicationPreviewType:
		preview, err := model.Query[models.ApplicationPreview]().Find(ctx, resourceID)
		if err != nil {
			if db.IsNotFound(err) {
				return nil, nil
			}

			return nil, err
		}
		ref := &ResourceRef{Type: ApplicationPreviewType, ID: preview.ID, UUID: &preview.UUID}
		if preview.Application != nil {
			ref.Name = &preview.Application.Name
		}

		return ref, nil
	case ServiceApplicationType:
		application, err := model.Query[models.ServiceApplication]().Find(ctx, resourceID)
		if err != nil {
			if db.IsNotFound(err) {
				return nil, nil
			}

			return nil, err
		}
		ref := &ResourceRef{Type: ServiceApplicationType, ID: application.ID, UUID: &application.UUID, Name: &application.Name}

		return ref, nil
	}

	return nil, nil
}

func checkDomainDNS(entry string, server *models.Server, expectedIP *string, dnsServers []string, deadline time.Time) DomainDNSStatus {
	parsed, err := url.Parse(entry)
	if err != nil || parsed.Hostname() == "" {
		return dnsResult("failed", "Could not validate DNS for this domain.", expectedIP)
	}
	host := parsed.Hostname()
	if strings.Contains(host, "sslip.io") {
		return dnsResult("ok", "DNS looks correct.", expectedIP)
	}

	recordType := TypeA
	if DNSRecordTypeForIP(expectedIP) == TypeAAAA {
		recordType = TypeAAAA
	}

	receivedAddressRecord := false
	for _, dnsServer := range dnsServers {
		remaining := time.Until(deadline)
		if remaining < time.Second {
			return dnsResult("failed", "Could not validate DNS for this domain.", expectedIP)
		}

		records, err := queryDNSServer(context.Background(), dnsServer, host, recordType, min(5, int(remaining.Seconds())))
		if err != nil || records == nil {
			continue
		}

		addresses := make([]string, 0, len(records))
		for _, record := range records {
			addresses = append(addresses, record.Data)
		}
		if len(addresses) == 0 {
			continue
		}

		receivedAddressRecord = true
		if result, ok := resultForAddresses(context.Background(), addresses, host, server, expectedIP, nil); ok {
			return result
		}
	}

	if !receivedAddressRecord && time.Now().Before(deadline) {
		addresses, err := net.LookupHost(host)
		if err == nil {
			if result, ok := resultForAddresses(context.Background(), addresses, host, server, expectedIP, nil); ok {
				return result
			}
		}
	}

	return dnsResult("failed", DNSMismatchGuidanceMessage(expectedIP, expectedIP), expectedIP)
}

func resultForAddresses(ctx context.Context, addresses []string, host string, server *models.Server, expectedIP *string, provider *Provider) (DomainDNSStatus, bool) {
	matches := false
	for _, address := range addresses {
		if SameAddress(&address, expectedIP) {
			matches = true
			break
		}
	}

	if !matches {
		cloudflare := false
		for _, address := range addresses {
			if IsCloudflareIP(address) {
				cloudflare = true
				break
			}
		}
		if cloudflare {
			if provider == nil {
				provider = NewProvider()
			}
			if provider.SendsHostnameToAnotherServer(ctx, server, host, expectedIP, 5) {
				return dnsResult("failed", "Cloudflare sends "+host+" to another server. "+DNSMismatchGuidanceMessage(expectedIP, expectedIP), expectedIP), true
			}
			matches = true
		}
	}

	if !matches {
		return DomainDNSStatus{}, false
	}

	return dnsResult("ok", dnsSuccessMessage(server, expectedIP), expectedIP), true
}

// DNSRecordTypeForIP returns the record type that points at a value, which may
// be a label such as "2001:db8::1 (host)".
func DNSRecordTypeForIP(value *string) string {
	if value == nil || strings.TrimSpace(*value) == "" {
		return TypeA
	}

	candidate := strings.Fields(strings.TrimSpace(*value))[0]
	candidate = strings.Trim(candidate, "[]")
	if ip := net.ParseIP(candidate); ip != nil && ip.To4() == nil {
		return TypeAAAA
	}

	return TypeA
}

// DNSMismatchGuidanceMessage is the user-facing guidance when a hostname does
// not resolve to the server.
func DNSMismatchGuidanceMessage(targetLabel, ipForRecordType *string) string {
	address := DNSGuidanceTargetAddress(ipForRecordType)
	if address == nil {
		address = DNSGuidanceTargetAddress(targetLabel)
	}
	if address == nil {
		return "DNS validation failed. Check your DNS records."
	}

	return "Required DNS record type " + DNSRecordTypeForIP(address) + " pointing to " + *address
}

// DNSGuidanceTargetAddress returns the bare address of a label: the first
// token, without brackets.
func DNSGuidanceTargetAddress(value *string) *string {
	if value == nil || strings.TrimSpace(*value) == "" {
		return nil
	}

	candidate := strings.Trim(strings.Fields(strings.TrimSpace(*value))[0], "[]")
	if candidate == "" {
		return nil
	}

	return &candidate
}

// IsCloudflareIP reports whether an address belongs to Cloudflare.
func IsCloudflareIP(address string) bool {
	ip := net.ParseIP(address)
	if ip == nil {
		return false
	}

	for _, cidr := range cloudflareRanges {
		_, network, err := net.ParseCIDR(cidr)
		if err == nil && network.Contains(ip) {
			return true
		}
	}

	return false
}

var cloudflareRanges = []string{
	"173.245.48.0/20", "103.21.244.0/22", "103.22.200.0/22", "103.31.4.0/22",
	"141.101.64.0/18", "108.162.192.0/18", "190.93.240.0/20", "188.114.96.0/20",
	"197.234.240.0/22", "198.41.128.0/17", "162.158.0.0/15", "104.16.0.0/13", "104.24.0.0/14",
	"172.64.0.0/13", "131.0.72.0/22", "2400:cb00::/32", "2606:4700::/32",
	"2803:f800::/32", "2405:b500::/32", "2405:8100::/32", "2a06:98c0::/29",
	"2c0f:f248::/32",
}

func dnsResult(status, message string, expectedIP *string) DomainDNSStatus {
	return DomainDNSStatus{Status: status, Message: message, ExpectedIP: expectedIP, CheckedAt: time.Now().Format(time.RFC3339)}
}

func sameDNSResult(entries map[string]string, status, message string, expectedIP *string) map[string]DomainDNSStatus {
	result := dnsResult(status, message, expectedIP)
	results := make(map[string]DomainDNSStatus, len(entries))
	for key := range entries {
		results[key] = result
	}

	return results
}

func dnsSuccessMessage(server *models.Server, expectedIP *string) string {
	if expectedIP != nil && *expectedIP != "" && server != nil && server.IP != "" && server.IP != *expectedIP && net.ParseIP(server.IP) == nil {
		return "DNS points to " + *expectedIP + " (" + server.IP + ") (or Cloudflare)."
	}
	if expectedIP != nil && *expectedIP != "" {
		return "DNS points to " + *expectedIP + " (or Cloudflare)."
	}

	return "DNS looks correct."
}

func queryDNSServer(ctx context.Context, dnsServer, host, recordType string, timeoutSeconds int) ([]Record, error) {
	resolver := &Resolver{Server: strings.Trim(dnsServer, "[]"), Port: 53, Timeout: timeoutSeconds, UDP: true}
	records, err := resolver.Query(ctx, host, recordType)
	if err != nil && strings.Contains(err.Error(), "too big for UDP") {
		tcp := &Resolver{Server: strings.Trim(dnsServer, "[]"), Port: 53, Timeout: timeoutSeconds}

		return tcp.Query(ctx, host, recordType)
	}

	return records, err
}

func splitCSV(value *string) []string {
	if value == nil {
		return nil
	}

	parts := strings.Split(*value, ",")
	values := make([]string, 0, len(parts))
	for _, part := range parts {
		trimmed := strings.TrimSpace(part)
		if trimmed != "" {
			values = append(values, trimmed)
		}
	}

	return values
}

func applyDNSResults(statuses map[string]map[string]any, checkID int64, results map[string]DomainDNSStatus) error {
	for key, result := range results {
		existing, ok := statuses[key]
		if !ok {
			continue
		}
		status, _ := existing["status"].(string)
		current, _ := existing["check_id"].(float64)
		if status != "checking" || int64(current) != checkID {
			continue
		}
		statuses[key] = map[string]any{
			"status":      result.Status,
			"message":     result.Message,
			"expected_ip": result.ExpectedIP,
			"checked_at":  result.CheckedAt,
		}
	}

	return nil
}

func applicationStatuses(stored *db.JSON[map[string]any]) map[string]map[string]any {
	statuses := map[string]map[string]any{}
	if stored == nil || stored.V == nil {
		return statuses
	}

	for key, value := range stored.V {
		if entry, ok := value.(map[string]any); ok {
			statuses[key] = entry
		}
	}

	return statuses
}

func statusesJSON(statuses map[string]map[string]any) *db.JSON[map[string]any] {
	if len(statuses) == 0 {
		return nil
	}
	encoded := db.NewJSON[map[string]any](nil)
	value := make(map[string]any, len(statuses))
	for key, status := range statuses {
		value[key] = status
	}
	encoded.V = value

	return &encoded
}
