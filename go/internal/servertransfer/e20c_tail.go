package servertransfer

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

// importDNS writes the DNS zones and the managed records of the bundle.
func (im *e20cImporter) importDNS(ctx context.Context, server *models.Server, created map[string]int) error {
	if err := im.importDNSZones(ctx); err != nil {
		return err
	}
	count, err := im.importManagedDNSRecords(ctx, server)
	if err != nil {
		return err
	}
	created["managed_dns_records"] = count

	return nil
}

func (im *e20cImporter) importDNSZones(ctx context.Context) error {
	for _, payload := range e20cMaps(e20Get(im.bundle, "dns_zones")) {
		tokenID, ok := im.integrationTokenMap[e20cString(payload["integration_token_uuid"])]
		if !ok {
			continue
		}
		providerZoneID := e20cString(payload["provider_zone_id"])
		zone, err := e20cFirst[models.DnsProviderZone](ctx, e20cDNSZoneQuery(ctx, tokenID, providerZoneID))
		if err != nil {
			return err
		}
		var zoneUUID string
		var zoneID int64
		if zone != nil {
			zoneUUID = zone.UUID
			zoneID = zone.ID
		} else {
			uuid := e20cPreservedUUID(payload, im.opts.PreserveUUIDs)
			exists, err := e20cExists(ctx, "dns_provider_zones", db.Values{"uuid": uuid})
			if err != nil {
				return err
			}
			if exists {
				uuid = e20cNewID()
			}
			values, err := e20cRow(models.DnsProviderZone{}, map[string]any{
				"uuid":                 uuid,
				"integration_token_id": tokenID,
				"provider_zone_id":     providerZoneID,
				"name":                 strings.ToLower(e20cString(payload["name"])),
				"account_id":           payload["account_id"],
				"account_name":         payload["account_name"],
			})
			if err != nil {
				return err
			}
			zoneUUID = uuid
			zoneID, err = db.Table("dns_provider_zones").InsertGetID(ctx, values)
			if err != nil {
				return fmt.Errorf("insert dns zone %s: %w", uuid, err)
			}
		}
		originalUUID := e20cString(payload["uuid"])
		if originalUUID == "" {
			originalUUID = zoneUUID
		}
		im.dnsZoneMap[originalUUID] = zoneID
		im.dnsZoneMap[zoneUUID] = zoneID
	}

	return nil
}

// e20cDNSZoneQuery finds a zone by its token and provider id.
func e20cDNSZoneQuery(ctx context.Context, tokenID int64, providerZoneID string) *model.Builder[models.DnsProviderZone] {
	return model.Query[models.DnsProviderZone]().
		WhereEq("integration_token_id", tokenID).
		WhereEq("provider_zone_id", providerZoneID)
}

// importManagedDNSRecords writes the owned DNS records and their references.
func (im *e20cImporter) importManagedDNSRecords(ctx context.Context, server *models.Server) (int, error) {
	count := 0
	for _, payload := range e20cMaps(e20Get(im.bundle, "managed_dns_records")) {
		name := e20cString(payload["name"])
		zoneUUID := e20cString(payload["dns_provider_zone_uuid"])
		zoneID, zoneFound := im.dnsZoneMap[zoneUUID]
		if !zoneFound {
			im.warnings = append(im.warnings, "DNS record "+name+": its DNS zone or resources were not imported, so this instance does not manage it.")
			continue
		}
		tokenID, err := db.Table("dns_provider_zones").
			Where("id", "=", zoneID).
			Value[int64](ctx, "integration_token_id")
		if err != nil {
			return count, err
		}
		resources := []e20cResource{}
		for _, reference := range e20cMaps(payload["references"]) {
			uuid := e20cString(reference["uuid"])
			switch e20cString(reference["kind"]) {
			case "application":
				if resource, ok := im.applicationMap[uuid]; ok {
					resources = append(resources, resource)
				}
			case "preview":
				if resource, ok := im.previewMap[uuid]; ok {
					resources = append(resources, resource)
				}
			case "service_application":
				if resource, ok := im.serviceAppMap[uuid]; ok {
					resources = append(resources, resource)
				}
			case "server":
				resources = append(resources, e20cResource{ID: server.ID, UUID: server.UUID, Morph: (&models.Server{}).MorphName()})
			}
		}
		if len(resources) == 0 {
			im.warnings = append(im.warnings, "DNS record "+name+": its DNS zone or resources were not imported, so this instance does not manage it.")
			continue
		}

		providerRecordID := e20cString(payload["provider_record_id"])
		record, err := e20cFirst[models.ManagedDnsRecord](ctx, model.Query[models.ManagedDnsRecord]().
			WhereEq("dns_provider_zone_id", zoneID).
			WhereEq("provider_record_id", providerRecordID))
		if err != nil {
			return count, err
		}
		var recordID int64
		if record != nil {
			recordID = record.ID
		} else {
			uuid := e20cPreservedUUID(payload, im.opts.PreserveUUIDs)
			exists, err := e20cExists(ctx, "managed_dns_records", db.Values{"uuid": uuid})
			if err != nil {
				return count, err
			}
			if exists {
				uuid = e20cNewID()
			}
			owned := e20cBool(payload["owned"]) && e20cString(payload["ownership_comment"]) != ""
			values, err := e20cRow(models.ManagedDnsRecord{}, map[string]any{
				"uuid":                 uuid,
				"team_id":              im.opts.TeamID,
				"integration_token_id": tokenID,
				"dns_provider_zone_id": zoneID,
				"provider_record_id":   providerRecordID,
				"type":                 e20cString(payload["type"]),
				"name":                 name,
				"content":              e20cString(payload["content"]),
				"owned":                owned,
			})
			if err != nil {
				return count, fmt.Errorf("dns record %s: %w", name, err)
			}
			recordID, err = db.Table("managed_dns_records").InsertGetID(ctx, values)
			if err != nil {
				return count, fmt.Errorf("insert dns record %s: %w", name, err)
			}
			count++
		}
		for _, resource := range resources {
			exists, err := e20cExists(ctx, "managed_dns_record_references", db.Values{
				"managed_dns_record_id": recordID,
				"resource_type":         resource.Morph,
				"resource_id":           resource.ID,
			})
			if err != nil {
				return count, err
			}
			if exists {
				continue
			}
			if err := db.Table("managed_dns_record_references").Insert(ctx, db.Values{
				"managed_dns_record_id": recordID,
				"resource_type":         resource.Morph,
				"resource_id":           resource.ID,
			}); err != nil {
				return count, err
			}
		}
	}

	return count, nil
}

// importSSLCertificates writes the certificates of the server.
func (im *e20cImporter) importSSLCertificates(ctx context.Context, server *models.Server, created map[string]int) error {
	count := 0
	for _, payload := range e20cMaps(e20Get(im.bundle, "ssl_certificates")) {
		var resourceType any
		var resourceID any
		resourceUUID := e20cString(payload["resource_uuid"])
		switch e20cString(payload["resource_kind"]) {
		case "application":
			if resource, ok := im.applicationMap[resourceUUID]; ok {
				resourceType, resourceID = resource.Morph, resource.ID
			}
		case "service":
			if resource, ok := im.serviceMap[resourceUUID]; ok {
				resourceType, resourceID = resource.Morph, resource.ID
			}
		default:
			if resourceUUID != "" {
				if resource, ok := im.databaseMap[resourceUUID]; ok {
					resourceType, resourceID = resource.Morph, resource.ID
				}
			}
		}
		commonName := e20cString(payload["common_name"])
		if commonName == "" {
			commonName = "imported"
		}
		var validUntil any
		if text := e20cString(payload["valid_until"]); text != "" {
			parsed, err := e20cTime(text)
			if err != nil {
				return err
			}
			validUntil = parsed
		} else {
			validUntil = time.Now().UTC().AddDate(1, 0, 0)
		}
		values, err := e20cRow(models.SslCertificate{}, map[string]any{
			"ssl_certificate":           payload["ssl_certificate"],
			"ssl_private_key":           payload["ssl_private_key"],
			"configuration_dir":         payload["configuration_dir"],
			"mount_path":                payload["mount_path"],
			"common_name":               commonName,
			"subject_alternative_names": payload["subject_alternative_names"],
			"valid_until":               validUntil,
			"is_ca_certificate":         e20cBool(payload["is_ca_certificate"]),
			"server_id":                 server.ID,
			"resource_type":             resourceType,
			"resource_id":               resourceID,
		})
		if err != nil {
			return fmt.Errorf("ssl certificate %s: %w", commonName, err)
		}
		if _, err := db.Table("ssl_certificates").InsertGetID(ctx, values); err != nil {
			return fmt.Errorf("insert ssl certificate %s: %w", commonName, err)
		}
		count++
	}
	created["ssl_certificates"] = count

	return nil
}

// importImageScanPolicies writes the scan rules of the server and its
// applications.
func (im *e20cImporter) importImageScanPolicies(ctx context.Context, server *models.Server, created map[string]int) error {
	count := 0
	for _, payload := range e20cMaps(e20Get(im.bundle, "image_scan_policies")) {
		var scope e20cResource
		switch e20cString(payload["scope_kind"]) {
		case "server":
			scope = e20cResource{ID: server.ID, UUID: server.UUID, Morph: (&models.Server{}).MorphName()}
		case "application":
			resource, ok := im.applicationMap[e20cString(payload["scope_uuid"])]
			if ok {
				scope = resource
			}
		}
		if scope.ID == 0 {
			im.warnings = append(im.warnings, "Vulnerability scan rules were not imported, because their server or application is not in the bundle. Set the scan rules again.")
			continue
		}

		var gateMode any
		if value, present := payload["gate_mode"]; present {
			gateMode = value
		} else {
			switch gateEnabled := payload["gate_enabled"].(type) {
			case bool:
				if gateEnabled {
					gateMode = string(models.ImageScanGateStrict)
				} else {
					gateMode = string(models.ImageScanGateOff)
				}
			default:
				gateMode = gateEnabled
			}
		}
		if message := e20cValidateScanPolicy(gateMode, payload["on_scan_error"], payload["count_medium"]); message != "" {
			im.warnings = append(im.warnings, "The vulnerability scan rules of "+e20cScopeLabel(scope, payload)+" were not imported, because they are not valid: "+message+" Set the scan rules again.")
			continue
		}
		if _, err := db.Table("image_scan_policies").
			Where("scope_type", "=", scope.Morph).
			Where("scope_id", "=", scope.ID).
			Update(ctx, db.Values{
				"gate_mode":     gateMode,
				"on_scan_error": payload["on_scan_error"],
				"count_medium":  payload["count_medium"],
			}); err != nil {
			return err
		}
		exists, err := e20cExists(ctx, "image_scan_policies", db.Values{"scope_type": scope.Morph, "scope_id": scope.ID})
		if err != nil {
			return err
		}
		if !exists {
			if _, err := db.Table("image_scan_policies").InsertGetID(ctx, db.Values{
				"uuid":          e20cNewID(),
				"scope_type":    scope.Morph,
				"scope_id":      scope.ID,
				"gate_mode":     gateMode,
				"on_scan_error": payload["on_scan_error"],
				"count_medium":  payload["count_medium"],
			}); err != nil {
				return err
			}
		}
		count++
	}
	created["image_scan_policies"] = count

	return nil
}

func e20cScopeLabel(scope e20cResource, payload map[string]any) string {
	if scope.Morph == (&models.Server{}).MorphName() {
		return "the server"
	}

	return "application " + e20cString(payload["scope_uuid"])
}

// e20cValidateScanPolicy is the validation of an image scan policy row.
func e20cValidateScanPolicy(gateMode, onScanError, countMedium any) string {
	if gateMode != nil {
		value := e20cString(gateMode)
		switch models.ImageScanGateMode(value) {
		case models.ImageScanGateOff, models.ImageScanGateOn, models.ImageScanGateStrict:
		default:
			return "the gate mode is not valid."
		}
	}
	if onScanError != nil {
		value := e20cString(onScanError)
		switch models.ImageScanOnError(value) {
		case models.ImageScanOnErrorDeploy, models.ImageScanOnErrorBlock:
		default:
			return "the on scan error value is not valid."
		}
	}
	if countMedium != nil {
		if _, ok := countMedium.(bool); !ok {
			return "the count medium field must be true or false."
		}
	}

	return ""
}

// importImageScanIgnores writes the ignores of the transferred resources.
func (im *e20cImporter) importImageScanIgnores(ctx context.Context, created map[string]int) error {
	count := 0
	for _, payload := range e20cMaps(e20Get(im.bundle, "image_scan_ignores")) {
		resourceUUID := e20cString(payload["resource_uuid"])
		var resource e20cResource
		switch e20cString(payload["resource_kind"]) {
		case "application":
			resource, _ = im.applicationMap[resourceUUID]
		case "database":
			resource, _ = im.databaseMap[resourceUUID]
		case "service_application":
			resource, _ = im.serviceAppMap[resourceUUID]
		case "service_database":
			resource, _ = im.serviceDBMap[resourceUUID]
		}
		vulnerabilityID := e20cString(payload["vulnerability_id"])
		packageName := e20cString(payload["package"])
		reason := e20cString(payload["reason"])
		problem := ""
		switch {
		case resource.ID == 0:
			problem = "its resource is not in the bundle"
		case vulnerabilityID == "" && packageName == "":
			problem = "it is not valid: the vulnerability id or the package is required."
		case vulnerabilityID != "" && !e20cVulnerabilityPattern.MatchString(vulnerabilityID):
			problem = "it is not valid: the vulnerability id is not valid."
		case len(packageName) > 214:
			problem = "it is not valid: the package may not be greater than 214 characters."
		case reason == "" || len(reason) > 500:
			problem = "it is not valid: the reason is required and may not be greater than 500 characters."
		}
		if problem != "" {
			label := vulnerabilityID
			if label == "" && packageName != "" {
				label = "package " + packageName
			}
			if label == "" {
				label = "an unknown entry"
			}
			im.warnings = append(im.warnings, "The vulnerability ignore for "+label+" was not imported, because "+problem+".")
			continue
		}

		var vulnValue any
		if vulnerabilityID != "" {
			vulnValue = vulnerabilityID
		}
		var packageValue any
		if packageName != "" {
			packageValue = packageName
		}
		attributes := db.Values{
			"team_id":          im.opts.TeamID,
			"resource_type":    resource.Morph,
			"resource_id":      resource.ID,
			"vulnerability_id": vulnValue,
			"package":          packageValue,
		}
		exists, err := e20cExists(ctx, "image_scan_ignores", attributes)
		if err != nil {
			return err
		}
		if exists {
			continue
		}
		attributes["uuid"] = e20cNewID()
		attributes["reason"] = reason
		attributes["expires_at"] = payload["expires_at"]
		attributes["created_by"] = nil
		if _, err := db.Table("image_scan_ignores").InsertGetID(ctx, attributes); err != nil {
			return err
		}
		count++
	}
	created["image_scan_ignores"] = count

	return nil
}

var e20cVulnerabilityPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$`)

// importVolumeBackups writes the backup schedules of the imported volumes.
func (im *e20cImporter) importVolumeBackups(ctx context.Context, created map[string]int) error {
	count := 0
	for _, payload := range e20cMaps(e20Get(im.bundle, "volume_backups")) {
		volume, ok := im.volumeMap[e20cString(payload["backupable_uuid"])]
		if !ok {
			continue
		}
		uuid := e20cString(payload["uuid"])
		if uuid == "" {
			uuid = e20cNewID()
		} else {
			exists, err := e20cExists(ctx, "scheduled_volume_backups", db.Values{"uuid": uuid})
			if err != nil {
				return err
			}
			if exists {
				uuid = e20cNewID()
			}
		}
		s3IDs := im.backupS3IDs(payload)
		var primary any
		var primaryID *int64
		if len(s3IDs) > 0 {
			primary = s3IDs[0]
			primaryID = &s3IDs[0]
		}
		name := "volume " + volume.UUID
		if volume.Name != nil {
			name = "volume " + *volume.Name
		} else if volume.MountPath != nil {
			name = "volume " + *volume.MountPath
		}
		im.warnAboutMissingS3Storage(payload, primaryID, name)
		attributes := map[string]any{
			"uuid":                             uuid,
			"backupable_type":                  volume.Morph,
			"backupable_id":                    volume.ID,
			"team_id":                          im.opts.TeamID,
			"s3_storage_id":                    primary,
			"frequency":                        payload["frequency"],
			"enabled":                          e20cBoolDefault(payload, "enabled", true),
			"save_s3":                          e20cBool(payload["save_s3"]) && primary != nil,
			"disable_local_backup":             e20cBool(payload["disable_local_backup"]),
			"stop_during_backup":               e20cBool(payload["stop_during_backup"]),
			"retention_amount_locally":         payload["retention_amount_locally"],
			"retention_days_locally":           payload["retention_days_locally"],
			"retention_max_storage_locally":    payload["retention_max_storage_locally"],
			"retention_amount_s3":              payload["retention_amount_s3"],
			"retention_days_s3":                payload["retention_days_s3"],
			"retention_max_storage_s3":         payload["retention_max_storage_s3"],
			"timeout":                          payload["timeout"],
			"missing_backup_notification_days": e20cIntDefault(payload, "missing_backup_notification_days", 0),
		}
		values, err := e20cRow(models.ScheduledVolumeBackup{}, attributes)
		if err != nil {
			return fmt.Errorf("volume backup %s: %w", uuid, err)
		}
		id, err := db.Table("scheduled_volume_backups").InsertGetID(ctx, values)
		if err != nil {
			return fmt.Errorf("insert volume backup %s: %w", uuid, err)
		}
		for _, storageID := range s3IDs {
			if err := db.Table("scheduled_volume_backup_s3_storage").Insert(ctx, db.Values{
				"scheduled_volume_backup_id": id, "s3_storage_id": storageID,
			}); err != nil {
				return err
			}
		}
		count++
	}
	created["volume_backups"] = count

	return nil
}
