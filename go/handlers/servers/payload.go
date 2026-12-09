package servers

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"app/middleware"
	"app/models"
)

// a03Sensitive reports whether the request may read the secrets of a server.
// Server secrets are team-level, so a token limited to some projects,
// environments, or resources may read resource secrets but not these.
func a03Sensitive(ctx context.Context) bool {
	flags, ok := middleware.SensitiveFlagsFrom(ctx)

	return ok && flags.CanReadServerSensitive
}

// a03Map marshals a model and decodes it into a map, so a payload can drop and
// add fields without a second struct for every shape the API returns.
func a03Map(value any) (map[string]any, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("encode the payload: %w", err)
	}
	var payload map[string]any
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, fmt.Errorf("decode the payload: %w", err)
	}

	return payload, nil
}

// a03ServerPayload is the body PHP sends for one server: every column except
// the id, the API key-like columns of the proxy unless the token can read
// them, and the settings with the values the controller adds.
func a03ServerPayload(ctx context.Context, server *models.Server, settings *models.ServerSetting) (map[string]any, error) {
	sensitive := a03Sensitive(ctx)

	loaded := *server
	loaded.Settings = nil

	payload, err := a03Map(&loaded)
	if err != nil {
		return nil, err
	}
	delete(payload, "id")
	if !sensitive {
		delete(payload, "validation_logs")
	}
	delete(payload, "proxy")
	if loaded.Proxy != nil {
		payload["proxy"] = a03ProxyPayload(loaded.Proxy.V, sensitive)
	} else {
		payload["proxy"] = a03ProxyPayload(nil, sensitive)
	}
	payload["is_coolify_host"] = server.ID == models.LocalhostServerID
	payload["settings"], err = a03SettingsPayload(settings, sensitive)
	if err != nil {
		return nil, err
	}

	return payload, nil
}

// a03ServerListPayload is the smaller body the list endpoint sends: only the
// columns it selects, the reachability flags of the settings row, and the
// default proxy the model adds when it reads a server without its proxy.
func a03ServerListPayload(ctx context.Context, server *models.Server, settings *models.ServerSetting) (map[string]any, error) {
	serializedSettings, err := a03SettingsPayload(settings, a03Sensitive(ctx))
	if err != nil {
		return nil, err
	}

	return map[string]any{
		"uuid":            server.UUID,
		"name":            server.Name,
		"description":     server.Description,
		"ip":              server.IP,
		"port":            server.Port,
		"user":            server.User,
		"is_coolify_host": server.ID == models.LocalhostServerID,
		"is_reachable":    settings.IsReachable,
		"is_usable":       settings.IsUsable,
		"proxy":           map[string]any{"redirect_enabled": true},
		"settings":        serializedSettings,
	}, nil
}

// a03ProxyPayload returns the proxy object with the default redirect flag, and
// without the saved configuration that may hold DNS provider tokens.
func a03ProxyPayload(proxy map[string]any, sensitive bool) map[string]any {
	payload := make(map[string]any, len(proxy)+1)
	for key, value := range proxy {
		payload[key] = value
	}
	if _, found := payload["redirect_enabled"]; !found {
		payload["redirect_enabled"] = true
	}
	if !sensitive {
		delete(payload, "last_saved_proxy_configuration")
	}

	return payload
}

// a03SettingsPayload is the settings body: the model with its hidden columns
// removed, plus the effective build role and the SSH host key fingerprints the
// controller adds.
func a03SettingsPayload(settings *models.ServerSetting, sensitive bool) (map[string]any, error) {
	payload, err := a03Map(settings)
	if err != nil {
		return nil, err
	}

	if !sensitive {
		for _, column := range []string{
			"sentinel_custom_url",
			"logdrain_newrelic_license_key",
			"logdrain_axiom_api_key",
			"logdrain_custom_config_parser",
		} {
			delete(payload, column)
		}
	} else {
		if settings.SentinelToken != nil {
			payload["sentinel_token"] = settings.SentinelToken.Value
		}
		if settings.LogdrainCustomConfig != nil {
			payload["logdrain_custom_config"] = settings.LogdrainCustomConfig.Value
		}
		if settings.GeoipMaxmindLicenseKey != nil {
			payload["geoip_maxmind_license_key"] = settings.GeoipMaxmindLicenseKey.Value
		}
	}

	// PHP casts image_scan_cpus to a float, while the Go decimal encodes as a
	// JSON string.
	if cpus, err := strconv.ParseFloat(settings.ImageScanCPUs.String(), 64); err == nil {
		payload["image_scan_cpus"] = cpus
	}
	payload["is_build_server"] = settings.EffectiveServerRole() == models.ServerRoleBuild
	payload["ssh_host_key_fingerprints"] = a03Strings(models.SSHHostKeyFingerprints(settings.SSHHostKey))
	payload["ssh_host_key_pending_fingerprints"] = a03Strings(models.SSHHostKeyFingerprints(settings.SSHHostKeyPending))

	return payload, nil
}

// a03Strings returns a list that encodes as [] when it is empty, as PHP's
// collections do.
func a03Strings(values []string) []string {
	if values == nil {
		return []string{}
	}

	return values
}

// a03ResourcePayload is one entry of the resource list endpoints.
type a03ResourcePayload struct {
	ID        int64      `json:"id"`
	UUID      string     `json:"uuid"`
	Name      string     `json:"name"`
	Type      string     `json:"type"`
	CreatedAt *time.Time `json:"created_at"`
	UpdatedAt *time.Time `json:"updated_at"`
	Status    string     `json:"status"`
}
