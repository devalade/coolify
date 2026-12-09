package dns

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"go.laravel.com/cache"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/internal/audit"
	"app/models"
)

// OrphanGraceMinutes is how long a record without references is kept, so a
// record that was just created is never released.
const OrphanGraceMinutes = 60

// Morph classes that a managed DNS record can reference.
const (
	ApplicationType        = `App\Models\Application`
	ApplicationPreviewType = `App\Models\ApplicationPreview`
	ServiceApplicationType = `App\Models\ServiceApplication`
)

// Cleanup releases resource references to managed DNS records and deletes a
// provider record only when Coolify owns it, no resource references it, and no
// application, preview, or service application (in any team) still uses its
// hostname.
type Cleanup struct {
	Provider *Provider
	Locks    *HostnameLock
	Now      func() time.Time
	// Queue schedules ReleaseRemovedDnsHostnamesJob. The jobs wave wires it;
	// nil means the caller releases inline.
	Queue func(ctx context.Context, resourceType string, resourceID int64, teamID int64, hostnames []string) error
}

// HostnamesFrom returns the normalized hostnames of a resource's domain
// columns: its fqdn list and the domains of its compose services.
func HostnamesFrom(fqdn, composeDomains *string) []string {
	values := splitURLs(fqdn)

	if composeDomains != nil && *composeDomains != "" {
		for _, domain := range composeDomainsInOrder(*composeDomains) {
			values = append(values, splitURLs(&domain)...)
		}
	}

	hostnames := make([]string, 0, len(values))
	seen := map[string]bool{}
	for _, value := range values {
		raw := value
		if !strings.Contains(value, "://") {
			raw = "http://" + value
		}
		parsed, err := url.Parse(raw)
		if err != nil || parsed.Hostname() == "" {
			continue
		}
		hostname := normalizeHostname(parsed.Hostname())
		if seen[hostname] {
			continue
		}
		seen[hostname] = true
		hostnames = append(hostnames, hostname)
	}

	return hostnames
}

// RemovedHostnames returns the previous hostnames that the resource no longer
// uses.
func (c *Cleanup) RemovedHostnames(ctx context.Context, resource *ResourceRef, previous []string) ([]string, error) {
	current, err := c.hostnamesOfResource(ctx, resource)
	if err != nil {
		return nil, err
	}

	removed := make([]string, 0, len(previous))
	seen := map[string]bool{}
	for _, hostname := range previous {
		normalized := normalizeHostname(hostname)
		if seen[normalized] || containsString(current, normalized) {
			continue
		}
		seen[normalized] = true
		removed = append(removed, normalized)
	}

	return removed, nil
}

// ReleaseRemovedHostnames releases every hostname that the resource no longer
// uses after a domain edit.
func (c *Cleanup) ReleaseRemovedHostnames(ctx context.Context, resource *ResourceRef, previous []string, teamID int64, deleteRecord bool) (*DeletionResult, error) {
	hostnames, err := c.RemovedHostnames(ctx, resource, previous)
	if err != nil {
		return nil, err
	}

	var worst *DeletionResult
	for _, hostname := range hostnames {
		result, err := c.ReleaseHostname(ctx, resource, hostname, teamID, deleteRecord)
		if err != nil {
			return nil, err
		}
		worst = worseResult(worst, result)
	}

	return worst, nil
}

// QueueReleaseOfRemovedHostnames queues the release of hostnames the resource
// no longer uses. Nothing is queued when the resource references no managed
// record of a removed hostname.
func (c *Cleanup) QueueReleaseOfRemovedHostnames(ctx context.Context, resource *ResourceRef, previous []string, teamID int64) error {
	removed, err := c.RemovedHostnames(ctx, resource, previous)
	if err != nil || len(removed) == 0 {
		return err
	}

	referenced, err := model.Query[models.ManagedDnsRecord]().
		WhereEq("team_id", teamID).
		WhereIn("name", removed).
		WhereHas("references", func(q *model.Builder[models.ManagedDnsRecordReference]) *model.Builder[models.ManagedDnsRecordReference] {
			return whereResourceKeys(q, []ResourceRef{*resource})
		}).
		Exists(ctx)
	if err != nil {
		return fmt.Errorf("check the managed records of removed hostnames: %w", err)
	}
	if !referenced {
		return nil
	}
	if c.Queue == nil {
		return nil
	}

	return c.Queue(ctx, resource.Type, resource.ID, teamID, removed)
}

// ReleaseHostname releases the resource's reference after one of its URLs was
// removed. Nothing is released while the resource still uses the hostname.
func (c *Cleanup) ReleaseHostname(ctx context.Context, resource *ResourceRef, hostname string, teamID int64, deleteRecord bool) (*DeletionResult, error) {
	hostname = normalizeHostname(hostname)
	current, err := c.hostnamesOfResource(ctx, resource)
	if err != nil {
		return nil, err
	}
	if containsString(current, hostname) {
		return nil, nil
	}

	records, err := model.Query[models.ManagedDnsRecord]().
		WhereEq("team_id", teamID).
		WhereEq("name", hostname).
		WhereHas("references", func(q *model.Builder[models.ManagedDnsRecordReference]) *model.Builder[models.ManagedDnsRecordReference] {
			return whereResourceKeys(q, []ResourceRef{*resource})
		}).
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the managed records of %s: %w", hostname, err)
	}

	var worst *DeletionResult
	for index := range records {
		result, err := c.Release(ctx, &records[index], []ResourceRef{*resource}, deleteRecord, resource)
		if err != nil {
			return nil, err
		}
		worst = worseResult(worst, result)
	}

	return worst, nil
}

// ReleaseResource releases every reference of a deleted resource (and, for
// applications, of its previews). It returns false when a provider call failed
// and the release should be retried.
func (c *Cleanup) ReleaseResource(ctx context.Context, resourceType string, resourceID int64) bool {
	keys, err := resourceKeysWithPreviews(ctx, resourceType, resourceID)
	if err != nil {
		return false
	}

	records, err := model.Query[models.ManagedDnsRecord]().
		WhereHas("references", func(q *model.Builder[models.ManagedDnsRecordReference]) *model.Builder[models.ManagedDnsRecordReference] {
			return whereResourceKeys(q, keys)
		}).
		Get(ctx)
	if err != nil {
		return false
	}

	successful := true
	for index := range records {
		result, err := c.Release(ctx, &records[index], keys, true, nil)
		if err != nil {
			successful = false
			slog.WarnContext(ctx, "Managed DNS record cleanup failed after resource deletion.",
				"managed_dns_record_id", records[index].ID, "hostname", records[index].Name, "error", err)
			continue
		}
		if result != nil && result.ShouldRetry() {
			successful = false
		}
	}

	return successful
}

// ForgetResources stops tracking the records of these resources without
// touching the provider.
func (c *Cleanup) ForgetResources(ctx context.Context, resources []ResourceRef) error {
	if len(resources) == 0 {
		return nil
	}

	records, err := c.recordsOf(ctx, resources)
	if err != nil {
		return err
	}
	for index := range records {
		record := &records[index]
		if err := deleteReferences(ctx, record, resources); err != nil {
			return err
		}
		references, err := model.Query[models.ManagedDnsRecordReference]().WhereEq("managed_dns_record_id", record.ID).Count(ctx)
		if err != nil {
			return err
		}
		if references == 0 {
			c.forget(ctx, record, "The resource was transferred to another Coolify instance, which uses the record now.", models.AuditLevelInfo)
		}
	}

	return nil
}

// ParkResources keeps the records of resources that another Coolify instance
// manages now for a later take back, but marks them not owned.
func (c *Cleanup) ParkResources(ctx context.Context, resources []ResourceRef) ([]int64, error) {
	if len(resources) == 0 {
		return nil, nil
	}

	records, err := c.recordsOf(ctx, resources)
	if err != nil {
		return nil, err
	}

	parked := make([]int64, 0, len(records))
	for index := range records {
		record := &records[index]
		references, err := model.Query[models.ManagedDnsRecordReference]().WhereEq("managed_dns_record_id", record.ID).Get(ctx)
		if err != nil {
			return nil, err
		}
		releasing := keySet(resources)
		shared := false
		for referenceIndex := range references {
			reference := &references[referenceIndex]
			if !releasing[reference.ResourceType+"|"+fmt.Sprint(reference.ResourceID)] {
				shared = true
				break
			}
		}
		if shared {
			if err := deleteReferences(ctx, record, resources); err != nil {
				return nil, err
			}
			continue
		}
		if record.Owned {
			record.Owned = false
			if err := model.Save(ctx, record); err != nil {
				return nil, fmt.Errorf("park managed DNS record %d: %w", record.ID, err)
			}
			parked = append(parked, record.ID)
		}
	}

	return parked, nil
}

// ReleaseOrphanedRecords releases records whose references all point to
// deleted resources, and records without references older than the grace
// period. It returns the number of records per outcome.
func (c *Cleanup) ReleaseOrphanedRecords(ctx context.Context) (map[string]int, error) {
	counts := map[string]int{}
	cutoff := c.now().Add(-OrphanGraceMinutes * time.Minute)

	query := model.Query[models.ManagedDnsRecord]().WhereGroup(func(q *model.Builder[models.ManagedDnsRecord]) *model.Builder[models.ManagedDnsRecord] {
		return q.Has("references").OrWhereLe("created_at", cutoff)
	})

	for records, err := range query.ChunkByID(ctx, 100) {
		if err != nil {
			return counts, err
		}
		for index := range records {
			record := &records[index]
			live, err := c.hasLiveReference(ctx, record)
			if err != nil {
				return counts, err
			}
			if live {
				continue
			}

			outcome := "kept"
			result, err := c.Release(ctx, record, nil, true, nil)
			if err != nil {
				slog.WarnContext(ctx, "Managed DNS orphaned record cleanup failed.",
					"managed_dns_record_id", record.ID, "hostname", record.Name, "error", err)
				outcome = string(Failed)
			} else if result != nil {
				outcome = string(*result)
			} else {
				exists, err := model.Query[models.ManagedDnsRecord]().WhereEq("id", record.ID).Exists(ctx)
				if err != nil {
					return counts, err
				}
				if !exists {
					outcome = "forgotten"
				}
			}
			counts[outcome]++
		}
	}

	return counts, nil
}

// Release runs under the hostname lock, so a concurrent create or reference
// for the same hostname either finishes before the usage re-check or starts
// after the record is gone. A lock that is not free in time returns Busy.
func (c *Cleanup) Release(ctx context.Context, record *models.ManagedDnsRecord, releasing []ResourceRef, deleteRecord bool, contextResource *ResourceRef) (*DeletionResult, error) {
	var result *DeletionResult
	err := c.locks().Run(ctx, record.TeamID, record.Name, func(ctx context.Context) error {
		released, err := c.releaseLocked(ctx, record, releasing, deleteRecord, contextResource)
		result = released

		return err
	})
	if err != nil {
		if isLockTimeout(err) {
			c.auditSkipped(ctx, record, "hostname_busy", models.AuditLevelWarning)
			busy := Busy

			return &busy, nil
		}

		return nil, err
	}

	return result, nil
}

func (c *Cleanup) releaseLocked(ctx context.Context, record *models.ManagedDnsRecord, releasing []ResourceRef, deleteRecord bool, contextResource *ResourceRef) (*DeletionResult, error) {
	fresh, err := model.Query[models.ManagedDnsRecord]().Find(ctx, record.ID)
	if err != nil {
		if db.IsNotFound(err) {
			return nil, nil
		}

		return nil, err
	}
	record = &fresh

	if contextResource != nil {
		current, err := c.hostnamesOfResource(ctx, contextResource)
		if err != nil {
			return nil, err
		}
		if containsString(current, record.Name) {
			return nil, nil
		}
	}

	references, err := model.Query[models.ManagedDnsRecordReference]().WhereEq("managed_dns_record_id", record.ID).Get(ctx)
	if err != nil {
		return nil, err
	}

	releasingKeys := keySet(releasing)
	liveReferences := make([]models.ManagedDnsRecordReference, 0, len(references))
	for index := range references {
		reference := &references[index]
		if releasingKeys[reference.ResourceType+"|"+fmt.Sprint(reference.ResourceID)] {
			continue
		}
		live, err := referenceResourceExists(ctx, *reference)
		if err != nil {
			return nil, err
		}
		if live {
			liveReferences = append(liveReferences, *reference)
			continue
		}
		if err := model.Delete(ctx, reference); err != nil {
			return nil, fmt.Errorf("delete the stale reference %d of DNS record %d: %w", reference.ID, record.ID, err)
		}
	}
	if len(liveReferences) > 0 {
		return nil, deleteReferences(ctx, record, releasing)
	}

	users, err := c.ResourcesUsingHostname(ctx, record.Name, releasingKeysAsSlice(releasingKeys))
	if err != nil {
		return nil, err
	}
	if len(users) > 0 {
		sameTeam := make([]ResourceRef, 0, len(users))
		for _, user := range users {
			if user.TeamID == record.TeamID {
				sameTeam = append(sameTeam, user)
			}
		}
		if len(sameTeam) == 0 {
			c.forget(ctx, record, "hostname_used_by_another_team", models.AuditLevelWarning)

			return nil, nil
		}
		for _, user := range sameTeam {
			if _, err := record.AddReference(ctx, user.Type, user.ID); err != nil {
				return nil, err
			}
		}

		return nil, deleteReferences(ctx, record, releasing)
	}

	if !record.Owned || !deleteRecord {
		reason := "not_owned"
		if record.Owned {
			reason = "kept_by_user"
		}
		c.forget(ctx, record, reason, models.AuditLevelInfo)
		if !record.Owned {
			notOwned := NotOwned

			return &notOwned, nil
		}

		return nil, nil
	}

	result, err := c.Provider.DeleteRecord(ctx, record, contextResource)
	if err != nil {
		return nil, err
	}
	switch result {
	case ChangedExternally:
		c.forget(ctx, record, "remote_record_changed", models.AuditLevelWarning)
	case Failed:
		c.auditSkipped(ctx, record, "provider_unavailable", models.AuditLevelWarning)
	}

	return &result, nil
}

// IsUnusedCoolifyRecord reports whether Coolify created the provider record
// (and the comment still proves it) and no resource other than the given ones
// references the record or uses the hostname, in any team.
func (c *Cleanup) IsUnusedCoolifyRecord(ctx context.Context, zone *models.DnsProviderZone, providerRecordID string, currentComment *string, hostname string, resources []ResourceRef) (bool, error) {
	if len(resources) == 0 {
		return false, nil
	}

	record, err := model.Query[models.ManagedDnsRecord]().
		WhereEq("dns_provider_zone_id", zone.ID).
		WhereEq("provider_record_id", providerRecordID).
		First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return false, nil
		}

		return false, fmt.Errorf("load the managed DNS record of provider record %s: %w", providerRecordID, err)
	}
	if !record.Owned || currentComment == nil || *currentComment != record.OwnershipComment(c.provider().instanceID(ctx)) {
		return false, nil
	}

	keys := keySet(resources)
	references, err := model.Query[models.ManagedDnsRecordReference]().WhereEq("managed_dns_record_id", record.ID).Get(ctx)
	if err != nil {
		return false, err
	}
	for index := range references {
		reference := &references[index]
		if keys[reference.ResourceType+"|"+fmt.Sprint(reference.ResourceID)] {
			continue
		}
		live, err := referenceResourceExists(ctx, *reference)
		if err != nil {
			return false, err
		}
		if live {
			return false, nil
		}
	}

	users, err := c.ResourcesUsingHostname(ctx, hostname, resourceKeys(resources))
	if err != nil {
		return false, err
	}

	return len(users) == 0, nil
}

// ResourcesUsingHostname returns the live applications, previews, and service
// applications (any team) that use the hostname, except the given keys.
func (c *Cleanup) ResourcesUsingHostname(ctx context.Context, hostname string, exceptKeys []string) ([]ResourceRef, error) {
	hostname = normalizeHostname(hostname)
	pattern := "%" + hostname + "%"
	except := keySetFromStrings(exceptKeys)

	applications, err := model.Query[models.Application]().
		WhereGroup(func(q *model.Builder[models.Application]) *model.Builder[models.Application] {
			return q.
				WhereGroup(func(q *model.Builder[models.Application]) *model.Builder[models.Application] {
					return q.WhereRaw("LOWER(fqdn) LIKE ?", pattern).OrWhereRaw("LOWER(docker_compose_domains) LIKE ?", pattern)
				}).
				OrWhereGroup(func(q *model.Builder[models.Application]) *model.Builder[models.Application] {
					return q.WhereNotNull("custom_labels").WhereHas("settings", func(settings *model.Builder[models.ApplicationSetting]) *model.Builder[models.ApplicationSetting] {
						return settings.WhereEq("is_container_label_readonly_enabled", false)
					})
				})
		}).
		With("settings", "environment.project").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the applications using %s: %w", hostname, err)
	}

	found := make([]ResourceRef, 0, len(applications))
	for index := range applications {
		application := &applications[index]
		hostnames := HostnamesFrom(application.FQDN, application.DockerComposeDomains)
		labels := labelHostnames(application.CustomLabels, string(application.BuildPack), application.Settings)
		if !containsString(hostnames, hostname) && !containsString(labels, hostname) {
			continue
		}
		ref := ResourceRef{Type: ApplicationType, ID: application.ID, UUID: &application.UUID, Name: &application.Name}
		if application.Environment != nil && application.Environment.Project != nil {
			ref.TeamID = application.Environment.Project.TeamID
		}
		if except[ref.Key()] {
			continue
		}
		found = append(found, ref)
	}

	previews, err := model.Query[models.ApplicationPreview]().
		WhereRaw("LOWER(fqdn) LIKE ?", pattern).
		With("application.environment.project").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the previews using %s: %w", hostname, err)
	}
	for index := range previews {
		preview := &previews[index]
		if !containsString(HostnamesFrom(preview.FQDN, preview.DockerComposeDomains), hostname) {
			continue
		}
		ref := ResourceRef{Type: ApplicationPreviewType, ID: preview.ID, UUID: &preview.UUID}
		if preview.Application != nil {
			ref.Name = &preview.Application.Name
			if preview.Application.Environment != nil && preview.Application.Environment.Project != nil {
				ref.TeamID = preview.Application.Environment.Project.TeamID
			}
		}
		if except[ref.Key()] {
			continue
		}
		found = append(found, ref)
	}

	serviceApplications, err := model.Query[models.ServiceApplication]().
		WhereRaw("LOWER(fqdn) LIKE ?", pattern).
		With("service.environment.project").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the service applications using %s: %w", hostname, err)
	}
	for index := range serviceApplications {
		application := &serviceApplications[index]
		if !containsString(HostnamesFrom(application.FQDN, nil), hostname) {
			continue
		}
		ref := ResourceRef{Type: ServiceApplicationType, ID: application.ID, UUID: &application.UUID, Name: &application.Name}
		if application.Service != nil {
			ref.Name = &application.Service.Name
			if application.Service.Environment != nil && application.Service.Environment.Project != nil {
				ref.TeamID = application.Service.Environment.Project.TeamID
			}
		}
		if except[ref.Key()] {
			continue
		}
		found = append(found, ref)
	}

	return found, nil
}

func (c *Cleanup) hostnamesOfResource(ctx context.Context, resource *ResourceRef) ([]string, error) {
	if resource == nil {
		return nil, nil
	}

	switch resource.Type {
	case ApplicationType:
		application, err := model.Query[models.Application]().Find(ctx, resource.ID)
		if err != nil {
			if db.IsNotFound(err) {
				return nil, nil
			}

			return nil, err
		}

		return HostnamesFrom(application.FQDN, application.DockerComposeDomains), nil
	case ApplicationPreviewType:
		preview, err := model.Query[models.ApplicationPreview]().Find(ctx, resource.ID)
		if err != nil {
			if db.IsNotFound(err) {
				return nil, nil
			}

			return nil, err
		}

		return HostnamesFrom(preview.FQDN, preview.DockerComposeDomains), nil
	case ServiceApplicationType:
		application, err := model.Query[models.ServiceApplication]().Find(ctx, resource.ID)
		if err != nil {
			if db.IsNotFound(err) {
				return nil, nil
			}

			return nil, err
		}

		return HostnamesFrom(application.FQDN, nil), nil
	}

	return nil, nil
}

func (c *Cleanup) recordsOf(ctx context.Context, resources []ResourceRef) ([]models.ManagedDnsRecord, error) {
	return model.Query[models.ManagedDnsRecord]().
		WhereHas("references", func(q *model.Builder[models.ManagedDnsRecordReference]) *model.Builder[models.ManagedDnsRecordReference] {
			return whereResourceKeys(q, resources)
		}).
		Get(ctx)
}

func (c *Cleanup) hasLiveReference(ctx context.Context, record *models.ManagedDnsRecord) (bool, error) {
	references, err := model.Query[models.ManagedDnsRecordReference]().WhereEq("managed_dns_record_id", record.ID).Get(ctx)
	if err != nil {
		return false, err
	}
	for index := range references {
		reference := &references[index]
		live, err := referenceResourceExists(ctx, *reference)
		if err != nil {
			return false, err
		}
		if live {
			return true, nil
		}
	}

	return false, nil
}

func (c *Cleanup) forget(ctx context.Context, record *models.ManagedDnsRecord, reason, level string) {
	if err := model.Delete(ctx, record); err != nil {
		slog.WarnContext(ctx, "Forgetting a managed DNS record failed.", "managed_dns_record_id", record.ID, "error", err)

		return
	}
	c.auditSkipped(ctx, record, reason, level)
}

func (c *Cleanup) auditSkipped(ctx context.Context, record *models.ManagedDnsRecord, reason, level string) {
	source := "system"
	if auditTokenPresent(ctx) {
		source = "api"
	}
	if c.Provider != nil && c.Provider.Audit != nil {
		c.Provider.Audit(ctx, source+".dns_record.delete_skipped", map[string]any{
			"team_id":  record.TeamID,
			"hostname": record.Name,
			"provider": "cloudflare",
			"reason":   reason,
		}, level)
	}
}

func (c *Cleanup) provider() *Provider {
	if c.Provider == nil {
		c.Provider = NewProvider()
	}

	return c.Provider
}

func (c *Cleanup) locks() *HostnameLock {
	if c.Locks != nil {
		return c.Locks
	}
	if c.Provider != nil && c.Provider.Locks != nil {
		return c.Provider.Locks
	}

	return NewHostnameLock()
}

func (c *Cleanup) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	if c.Provider != nil {
		return c.Provider.now()
	}

	return time.Now()
}

func whereResourceKeys[T any](q *model.Builder[T], keys []ResourceRef) *model.Builder[T] {
	return q.WhereGroup(func(group *model.Builder[T]) *model.Builder[T] {
		for index, key := range keys {
			if index == 0 {
				group = group.WhereEq("resource_type", key.Type).WhereEq("resource_id", key.ID)
				continue
			}
			group = group.OrWhereGroup(func(second *model.Builder[T]) *model.Builder[T] {
				return second.WhereEq("resource_type", key.Type).WhereEq("resource_id", key.ID)
			})
		}

		return group
	})
}

func deleteReferences(ctx context.Context, record *models.ManagedDnsRecord, keys []ResourceRef) error {
	if len(keys) == 0 {
		return nil
	}

	_, err := whereResourceKeys(model.Query[models.ManagedDnsRecordReference]().WhereEq("managed_dns_record_id", record.ID), keys).Delete(ctx)
	if err != nil {
		return fmt.Errorf("release the references of managed DNS record %d: %w", record.ID, err)
	}

	return nil
}

func referenceResourceExists(ctx context.Context, reference models.ManagedDnsRecordReference) (bool, error) {
	var exists bool
	var err error

	switch reference.ResourceType {
	case ApplicationType:
		exists, err = model.Query[models.Application]().WhereEq("id", reference.ResourceID).Exists(ctx)
	case ApplicationPreviewType:
		exists, err = model.Query[models.ApplicationPreview]().WhereEq("id", reference.ResourceID).Exists(ctx)
	case ServiceApplicationType:
		exists, err = model.Query[models.ServiceApplication]().WhereEq("id", reference.ResourceID).Exists(ctx)
	default:
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("check referenced resource %s %d: %w", reference.ResourceType, reference.ResourceID, err)
	}

	return exists, nil
}

func resourceKeysWithPreviews(ctx context.Context, resourceType string, resourceID int64) ([]ResourceRef, error) {
	keys := []ResourceRef{{Type: resourceType, ID: resourceID}}
	if resourceType != ApplicationType {
		return keys, nil
	}

	previewIDs, err := model.Query[models.ApplicationPreview]().WhereEq("application_id", resourceID).Pluck[int64](ctx, "id")
	if err != nil {
		return nil, fmt.Errorf("load the previews of application %d: %w", resourceID, err)
	}
	for _, previewID := range previewIDs {
		keys = append(keys, ResourceRef{Type: ApplicationPreviewType, ID: previewID})
	}

	return keys, nil
}

func labelHostnames(customLabels *string, buildPack string, settings *models.ApplicationSetting) []string {
	if buildPack == string(models.BuildPackDockerCompose) || settings == nil || settings.IsContainerLabelReadonlyEnabled || customLabels == nil || strings.TrimSpace(*customLabels) == "" {
		return nil
	}

	labels := decodeLabels(*customLabels)
	values := map[string]string{}
	for _, line := range strings.Split(strings.ReplaceAll(labels, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || !strings.Contains(line, "=") {
			continue
		}
		key, value, _ := strings.Cut(line, "=")
		values[strings.TrimSpace(key)] = value
	}

	if strings.ToLower(values["traefik.enable"]) == "false" {
		return nil
	}

	hostnames := make([]string, 0, 2)
	seen := map[string]bool{}
	add := func(host string) {
		host = normalizeHostname(host)
		if host == "" || seen[host] || !isLabelHostname(host) {
			return
		}
		seen[host] = true
		hostnames = append(hostnames, host)
	}

	for key, value := range values {
		if !strings.HasPrefix(key, "traefik.http.routers.") || !strings.HasSuffix(key, ".rule") {
			continue
		}
		for _, host := range traefikHostArguments(value) {
			add(host)
		}
	}

	for key, value := range values {
		base, _, _ := strings.Cut(key, ".")
		if !caddyKey(base) {
			continue
		}
		for _, address := range strings.FieldsFunc(value, func(r rune) bool { return r == ' ' || r == ',' }) {
			if !strings.Contains(address, "://") {
				address = "https://" + address
			}
			parsed, err := url.Parse(address)
			if err == nil && parsed.Hostname() != "" {
				add(parsed.Hostname())
			}
		}
	}

	return hostnames
}

func traefikHostArguments(rule string) []string {
	const marker = "Host("
	lower := strings.ToLower(rule)
	hosts := make([]string, 0, 2)
	for offset := 0; ; {
		index := strings.Index(lower[offset:], strings.ToLower(marker))
		if index < 0 {
			break
		}
		start := offset + index + len(marker)
		end := strings.Index(rule[start:], ")")
		if end < 0 {
			break
		}
		for _, quoted := range []string{"`", `"`, "'"} {
			for _, part := range strings.Split(rule[start:start+end], quoted) {
				trimmed := strings.TrimSpace(part)
				if trimmed != "" && !strings.Contains(trimmed, quoted) {
					hosts = append(hosts, trimmed)
				}
			}
		}
		offset = start + end + 1
	}

	return hosts
}

func caddyKey(base string) bool {
	if base == "caddy" {
		return true
	}
	if !strings.HasPrefix(base, "caddy_") {
		return false
	}
	suffix := strings.TrimPrefix(base, "caddy_")

	return suffix != "" && strings.Trim(suffix, "0123456789") == ""
}

func isLabelHostname(host string) bool {
	if host == "" {
		return false
	}
	for index, char := range host {
		switch {
		case char >= 'a' && char <= 'z', char >= '0' && char <= '9':
		case char == '*' || char == '.' || char == '-':
			if index == 0 && char == '.' {
				return false
			}
		default:
			return false
		}
	}

	return true
}

// decodeLabels returns the label text. Manually managed labels may be stored
// base64-encoded (possibly more than once), so the outermost value that
// decodes to label text wins.
func decodeLabels(value string) string {
	current := value
	for range 5 {
		decoded, ok := decodeLabelBase64(current)
		if !ok {
			break
		}
		current = decoded
	}

	return current
}

func decodeLabelBase64(value string) (string, bool) {
	trimmed := strings.TrimSpace(value)
	if len(trimmed) < 8 || strings.ContainsAny(trimmed, "\n=#") {
		return "", false
	}

	decoded, err := base64.StdEncoding.DecodeString(trimmed)
	if err != nil {
		decoded, err = base64.RawStdEncoding.DecodeString(trimmed)
		if err != nil {
			return "", false
		}
	}
	if !utf8.Valid(decoded) || !strings.Contains(string(decoded), "=") {
		return "", false
	}

	return string(decoded), true
}

func splitURLs(value *string) []string {
	if value == nil || strings.TrimSpace(*value) == "" {
		return nil
	}

	parts := strings.Split(*value, ",")
	urls := make([]string, 0, len(parts))
	for _, part := range parts {
		trimmed := strings.TrimSpace(part)
		if trimmed != "" {
			urls = append(urls, trimmed)
		}
	}

	return urls
}

func worseResult(current, next *DeletionResult) *DeletionResult {
	rank := func(result *DeletionResult) int {
		if result == nil {
			return 0
		}
		switch *result {
		case Failed:
			return 4
		case Busy:
			return 3
		case ChangedExternally:
			return 2
		}

		return 1
	}
	if rank(next) > rank(current) {
		return next
	}

	return current
}

func keySet(resources []ResourceRef) map[string]bool {
	keys := make(map[string]bool, len(resources))
	for _, resource := range resources {
		keys[resource.Key()] = true
	}

	return keys
}

func keySetFromStrings(keys []string) map[string]bool {
	set := make(map[string]bool, len(keys))
	for _, key := range keys {
		set[key] = true
	}

	return set
}

func releasingKeysAsSlice(keys map[string]bool) []string {
	slice := make([]string, 0, len(keys))
	for key := range keys {
		slice = append(slice, key)
	}

	return slice
}

func containsString(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}

	return false
}

func isLockTimeout(err error) bool {
	_, ok := errors.AsType[*cache.LockTimeoutError](err)

	return ok
}

func auditTokenPresent(ctx context.Context) bool {
	return audit.TokenFromContext(ctx) != nil
}

// composeDomainsInOrder reads the "domain" of each service in the order the
// JSON object lists them, as PHP's json_decode does.
func composeDomainsInOrder(raw string) []string {
	decoder := json.NewDecoder(strings.NewReader(raw))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return nil
	}
	var domains []string
	for decoder.More() {
		if _, err := decoder.Token(); err != nil {
			return domains
		}
		var entry map[string]any
		if err := decoder.Decode(&entry); err != nil {
			continue
		}
		if domain, ok := entry["domain"].(string); ok {
			domains = append(domains, domain)
		}
	}
	return domains
}
