package serveractions

import (
	"context"
	"net/netip"
	"strings"

	"go.laravel.com/model"

	"app/internal/dns"
	"app/models"
)

// UsedOnSameHost reports whether another server record for the same host and
// SSH user uses the key, as AuthorizedKeys::isUsedOnSameHost() does. Removing a
// shared key would lock the other record out.
func UsedOnSameHost(ctx context.Context, server *models.Server, publicKeyBody string, privateKeyID *int64) bool {
	fingerprint := Fingerprint(publicKeyBody)

	others, err := model.Query[models.Server]().
		WhereEq("user", server.User).
		Where("id", "!=", server.ID).
		Get(ctx)
	if err != nil {
		return true
	}

	for index := range others {
		other := &others[index]
		if err := model.LoadMissing(ctx, other, "private_key", "settings"); err != nil {
			continue
		}
		otherFingerprint := ""
		if other.PrivateKey != nil {
			if other.PrivateKey.Fingerprint != nil {
				otherFingerprint = *other.PrivateKey.Fingerprint
			} else if other.PrivateKey.PrivateKey != nil {
				otherFingerprint, _ = models.GenerateFingerprint(other.PrivateKey.PrivateKey.Value)
			}
		}
		usesKey := (privateKeyID != nil && other.PrivateKeyID == *privateKeyID) ||
			(fingerprint != "" && otherFingerprint == fingerprint)
		if !usesKey {
			continue
		}
		if sameHost(ctx, server, other) {
			return true
		}
	}

	return false
}

// sameHost reports whether two server records reach the same machine.
func sameHost(ctx context.Context, server, other *models.Server) bool {
	host := strings.ToLower(strings.TrimRight(models.NormalizeServerIP(server.IP), "."))
	otherHost := strings.ToLower(strings.TrimRight(models.NormalizeServerIP(other.IP), "."))
	if host == otherHost {
		return true
	}

	// Two addresses of one machine (for example a public and a Tailscale IP)
	// show the same host key. Without a pinned host key on both records, it is
	// not known that these are different machines.
	hostKeys := hostKeysOf(server)
	otherHostKeys := hostKeysOf(other)
	if len(hostKeys) == 0 || len(otherHostKeys) == 0 || intersects(hostKeys, otherHostKeys) {
		return true
	}

	addresses := hostAddresses(ctx, host)
	otherAddresses := hostAddresses(ctx, otherHost)
	// An unresolved hostname cannot prove that these are different machines.
	return len(addresses) == 0 || len(otherAddresses) == 0 || intersects(addresses, otherAddresses)
}

func hostKeysOf(server *models.Server) []string {
	if server.Settings == nil || server.Settings.SSHHostKey == nil {
		return nil
	}
	keys := []string{}
	for _, line := range strings.Split(*server.Settings.SSHHostKey, "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) >= 2 {
			keys = append(keys, fields[0]+" "+fields[1])
		}
	}

	return keys
}

func hostAddresses(ctx context.Context, host string) []string {
	if _, err := netip.ParseAddr(host); err == nil {
		return []string{host}
	}

	settings, err := models.InstanceSettingsFor(ctx)
	if err != nil || settings == nil || settings.CustomDNSServers == nil {
		return nil
	}
	resolver := strings.TrimSpace(strings.Split(*settings.CustomDNSServers, ",")[0])
	if resolver == "" {
		return nil
	}

	addresses := []string{}
	for _, recordType := range []string{dns.TypeA, dns.TypeAAAA} {
		client := dns.Resolver{Server: resolver, Port: 53, Timeout: 2}
		records, err := client.Query(ctx, host, recordType)
		if err != nil {
			return nil
		}
		for _, record := range records {
			addresses = append(addresses, models.NormalizeServerIP(record.Data))
		}
	}

	return addresses
}

func intersects(first, second []string) bool {
	set := make(map[string]bool, len(first))
	for _, value := range first {
		set[value] = true
	}
	for _, value := range second {
		if set[value] {
			return true
		}
	}

	return false
}
