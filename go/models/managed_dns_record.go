package models

import (
	"context"
	"fmt"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
)

// ManagedDnsRecordOwnershipCommentPrefix starts the provider comment that
// proves Coolify created a DNS record. A record without it was made by hand and
// is never changed or deleted automatically.
const ManagedDnsRecordOwnershipCommentPrefix = "managed-by: coolify"

// ManagedDnsRecord is a DNS record that Coolify wrote into a provider zone. It
// tracks the provider's own id, so a later domain change updates or removes
// exactly this record.
type ManagedDnsRecord struct {
	ID                 int64      `json:"id"`
	UUID               string     `json:"uuid"`
	TeamID             int64      `json:"team_id"`
	IntegrationTokenID int64      `json:"integration_token_id"`
	DNSProviderZoneID  int64      `json:"dns_provider_zone_id" db:"dns_provider_zone_id"`
	ProviderRecordID   string     `json:"provider_record_id"`
	Type               string     `json:"type"`
	Name               string     `json:"name"`
	Content            string     `json:"content"`
	CreatedAt          *time.Time `json:"created_at"`
	UpdatedAt          *time.Time `json:"updated_at"`
	Owned              bool       `json:"owned" db:",default"`

	Zone             *DnsProviderZone            `json:"zone,omitzero" model:"belongs_to,foreign_key=dns_provider_zone_id"`
	IntegrationToken *IntegrationToken           `json:"integration_token,omitzero" model:"belongs_to"`
	References       []ManagedDnsRecordReference `json:"references,omitzero" model:"has_many"`
}

// Creating gives the record its public id, like the other BaseModel rows.
func (r *ManagedDnsRecord) Creating(_ context.Context) error {
	r.UUID = ensurePublicID(r.UUID)

	return nil
}

// OwnershipCommentFor returns the provider comment that marks a record as one
// that Coolify created for this instance. instanceID is Coolify's app.id, cut
// to 40 bytes; without one the comment says "default".
func OwnershipCommentFor(uuid, instanceID string) string {
	if instanceID == "" || instanceID == "0" {
		instanceID = "default"
	}
	if len(instanceID) > 40 {
		instanceID = instanceID[:40]
	}

	return ManagedDnsRecordOwnershipCommentPrefix + " " + instanceID + "/" + uuid
}

// OwnershipComment returns the provider comment that marks this record.
func (r *ManagedDnsRecord) OwnershipComment(instanceID string) string {
	return OwnershipCommentFor(r.UUID, instanceID)
}

// AddReference links the record to a resource that uses its hostname, or
// returns the existing link. PHP passes the resource model and reads its morph
// class and key; the morph map arrives with M-16, so the caller passes both.
func (r *ManagedDnsRecord) AddReference(ctx context.Context, resourceType string, resourceID int64) (*ManagedDnsRecordReference, error) {
	reference, _, err := model.FirstOrCreate[ManagedDnsRecordReference](ctx, db.Values{
		"managed_dns_record_id": r.ID,
		"resource_type":         resourceType,
		"resource_id":           resourceID,
	}, nil)
	if err != nil {
		return nil, fmt.Errorf("add a reference to managed DNS record %d: %w", r.ID, err)
	}

	return &reference, nil
}
