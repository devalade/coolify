package models

import (
	"context"
	"time"
)

// DnsProviderZone is a DNS zone of an integration token's provider, such as a
// Cloudflare zone. Coolify writes managed DNS records into it for the domains
// of its resources.
type DnsProviderZone struct {
	ID                 int64      `json:"id"`
	UUID               string     `json:"uuid"`
	IntegrationTokenID int64      `json:"integration_token_id"`
	ProviderZoneID     string     `json:"provider_zone_id"`
	Name               string     `json:"name"`
	AccountID          *string    `json:"account_id"`
	AccountName        *string    `json:"account_name"`
	CreatedAt          *time.Time `json:"created_at"`
	UpdatedAt          *time.Time `json:"updated_at"`

	IntegrationToken *IntegrationToken  `json:"integration_token,omitzero" model:"belongs_to"`
	ManagedRecords   []ManagedDnsRecord `json:"managed_records,omitzero" model:"has_many"`
}

// Creating gives the zone its public id, like the other BaseModel rows.
func (z *DnsProviderZone) Creating(_ context.Context) error {
	z.UUID = ensurePublicID(z.UUID)

	return nil
}
