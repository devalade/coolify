package models_test

import (
	"context"
	"strings"
	"testing"

	"app/models"
)

func TestM04OwnershipComment(t *testing.T) {
	cases := []struct {
		instance string
		want     string
	}{
		{"instance-01", "managed-by: coolify instance-01/dnsrecordpublicid0061"},
		{"", "managed-by: coolify default/dnsrecordpublicid0061"},
		{"0", "managed-by: coolify default/dnsrecordpublicid0061"},
		{strings.Repeat("a", 40), "managed-by: coolify " + strings.Repeat("a", 40) + "/dnsrecordpublicid0061"},
		{strings.Repeat("b", 50), "managed-by: coolify " + strings.Repeat("b", 40) + "/dnsrecordpublicid0061"},
	}

	for _, test := range cases {
		got := models.OwnershipCommentFor("dnsrecordpublicid0061", test.instance)
		if got != test.want {
			t.Errorf("OwnershipCommentFor(%q) = %q, want %q", test.instance, got, test.want)
		}
	}

	record := models.ManagedDnsRecord{UUID: "dnsrecordpublicid0061"}
	if got := record.OwnershipComment("instance-01"); got != cases[0].want {
		t.Fatalf("the record's comment is %q", got)
	}
}

func TestM04CreatingHooksSetPublicIDs(t *testing.T) {
	token := models.CloudProviderToken{Provider: "hetzner"}
	script := models.CloudInitScript{Name: "Docker host", TeamID: 9}
	zone := models.DnsProviderZone{Name: "example.com"}
	record := models.ManagedDnsRecord{Name: "app.example.com"}

	creators := []struct {
		name     string
		creating interface{ Creating(context.Context) error }
	}{
		{"cloud provider token", &token},
		{"cloud-init script", &script},
		{"DNS zone", &zone},
		{"managed DNS record", &record},
	}
	for _, creator := range creators {
		if err := creator.creating.Creating(context.Background()); err != nil {
			t.Fatalf("Creating the %s: %v", creator.name, err)
		}
	}

	for name, id := range map[string]string{
		"cloud provider token": token.UUID,
		"cloud-init script":    script.UUID,
		"DNS zone":             zone.UUID,
		"managed DNS record":   record.UUID,
	} {
		if len(id) != 24 || id != strings.ToLower(id) {
			t.Fatalf("the %s id is %q, want a 24-character lower-case id", name, id)
		}
	}

	kept := models.CloudProviderToken{UUID: "cloudtokenpublicid0031"}
	if err := kept.Creating(context.Background()); err != nil {
		t.Fatalf("Creating with an id: %v", err)
	}
	if kept.UUID != "cloudtokenpublicid0031" {
		t.Fatalf("an existing id became %q", kept.UUID)
	}
}
