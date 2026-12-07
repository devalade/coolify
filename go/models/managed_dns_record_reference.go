package models

import "time"

// ManagedDnsRecordReference links a managed DNS record to one resource
// (application, preview, or service application) that uses its hostname.
type ManagedDnsRecordReference struct {
	ID                 int64      `json:"id"`
	ManagedDNSRecordID int64      `json:"managed_dns_record_id" db:"managed_dns_record_id"`
	ResourceType       string     `json:"resource_type"`
	ResourceID         int64      `json:"resource_id"`
	CreatedAt          *time.Time `json:"created_at"`
	UpdatedAt          *time.Time `json:"updated_at"`

	Record *ManagedDnsRecord `json:"record,omitzero" model:"belongs_to,foreign_key=managed_dns_record_id"`

	// Resource is a morph_to relationship in PHP, filtered to resources
	// outside the actor's access grants. Laravel Go needs the morph map of
	// M-16 before it can load the resource behind resource_type.
}
