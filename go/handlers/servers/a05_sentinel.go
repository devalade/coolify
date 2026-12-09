package servers

import (
	"context"
	"fmt"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/models"
)

// a05SentinelPayload is ServerSentinelController::transform().
func a05SentinelPayload(ctx context.Context, server *models.Server, settings *models.ServerSetting) map[string]any {
	mode := settings.TrafficIPMode
	if mode == "" {
		mode = models.TrafficIPModeFull
	}

	payload := map[string]any{
		"is_sentinel_enabled":                   server.IsSentinelEnabled(),
		"is_metrics_enabled":                    settings.IsMetricsEnabled,
		"is_sentinel_debug_enabled":             settings.IsSentinelDebugEnabled,
		"sentinel_metrics_refresh_rate_seconds": int64(settings.SentinelMetricsRefreshRateSeconds),
		"sentinel_metrics_history_days":         int64(settings.SentinelMetricsHistoryDays),
		"sentinel_push_interval_seconds":        int64(settings.SentinelPushIntervalSeconds),
		"sentinel_updated_at":                   server.SentinelUpdatedAt.Format("2006-01-02 15:04:05"),
		"traffic_topn":                          int64(settings.TrafficTopn),
		"traffic_sample_threshold":              int64(settings.TrafficSampleThreshold),
		"traffic_retention_1h_days":             int64(settings.TrafficRetention1hDays),
		"traffic_retention_1d_days":             int64(settings.TrafficRetention1dDays),
		"is_geoip_enabled":                      settings.IsGeoipEnabled,
		"geoip_refresh_days":                    int64(settings.GeoipRefreshDays),
		"traffic_ip_mode":                       string(mode),
	}

	if a04CanReadSensitive(ctx) {
		payload["sentinel_token"] = a04EncryptedValue(settings.SentinelToken)
		payload["sentinel_custom_url"] = settings.SentinelCustomURL
		payload["geoip_maxmind_license_key"] = a04EncryptedValue(settings.GeoipMaxmindLicenseKey)
	}

	return payload
}

// A05ShowSentinel answers GET /api/v1/servers/{uuid}/sentinel.
func A05ShowSentinel(r *web.Request) *web.Response {
	teamID, ok := a03TeamID(r)
	if !ok {
		return a03InvalidToken()
	}

	server, err := a03ServerByUUID(r.Context(), teamID, r.PathValue("uuid"))
	if err != nil {
		return web.Fail(err)
	}
	if server == nil {
		return a03ServerNotFound()
	}

	settings, err := a04Settings(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(a05SentinelPayload(r.Context(), server, settings))
}

// A05UpdateSentinel answers PATCH /api/v1/servers/{uuid}/sentinel.
func A05UpdateSentinel(r *web.Request) *web.Response {
	teamID, ok := a03TeamID(r)
	if !ok {
		return a03InvalidToken()
	}

	input, failure := a03JSONBody(r)
	if failure != nil {
		return failure
	}

	server, err := a03ServerByUUID(r.Context(), teamID, r.PathValue("uuid"))
	if err != nil {
		return web.Fail(err)
	}
	if server == nil {
		return a03ServerNotFound()
	}
	if response := a05RequireTeamAdmin(r, server.TeamID); response != nil {
		return response
	}

	errors := a05SentinelErrors(input)
	a03RejectUnknownFields(errors, input, a05SentinelFields)
	if errors.any() {
		return errors.response()
	}

	if token, present := input["sentinel_token"]; present && token != nil {
		text, _ := token.(string)
		if !models.IsValidSentinelToken(text) {
			return a03Errors{"sentinel_token": {"Invalid sentinel token characters."}}.response()
		}
	}

	settings, err := a04Settings(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	values := a05SentinelValues(input)
	if err := a04ApplySettings(r.Context(), settings, values); err != nil {
		return web.Fail(err)
	}

	fresh, err := a04Reload(r.Context(), teamID, server.UUID)
	if err != nil {
		return web.Fail(err)
	}
	freshSettings, err := a04Settings(r.Context(), fresh)
	if err != nil {
		return web.Fail(err)
	}

	changed := make([]string, 0, len(input))
	for _, field := range a05SentinelFields {
		if a05Has(input, field) {
			changed = append(changed, field)
		}
	}
	audit.LogRequest(r, "api.server.sentinel.updated", map[string]any{
		"team_id":        teamID,
		"server_uuid":    server.UUID,
		"server_name":    server.Name,
		"changed_fields": changed,
	}, "")

	return web.JSON(a05SentinelPayload(r.Context(), fresh, freshSettings))
}

// a05SentinelErrors applies the validator rules of the update endpoint.
func a05SentinelErrors(input map[string]any) a03Errors {
	errors := a03Errors{}

	for _, field := range []string{"is_metrics_enabled", "is_sentinel_debug_enabled", "is_geoip_enabled"} {
		a05AddBoolean(errors, input, field)
	}

	if value, isString := a05AddString(errors, input, "sentinel_token", 500); isString && a05Has(input, "sentinel_token") && input["sentinel_token"] != nil {
		if !a05SentinelTokenPattern.MatchString(value) {
			errors.add("sentinel_token", "The sentinel token field format is invalid.")
		}
	}

	min := func(value int64) *int64 { return &value }
	a05AddInteger(errors, input, "sentinel_metrics_refresh_rate_seconds", min(1), nil)
	a05AddInteger(errors, input, "sentinel_metrics_history_days", min(1), nil)
	a05AddInteger(errors, input, "sentinel_push_interval_seconds", min(10), nil)
	a05AddURL(errors, input, "sentinel_custom_url")
	a05AddInteger(errors, input, "traffic_topn", min(1), min(1000))
	a05AddInteger(errors, input, "traffic_sample_threshold", min(0), nil)
	a05AddInteger(errors, input, "traffic_retention_1h_days", min(1), min(365))
	a05AddInteger(errors, input, "traffic_retention_1d_days", min(1), min(3650))
	a05AddInteger(errors, input, "geoip_refresh_days", min(1), nil)
	a05AddString(errors, input, "geoip_maxmind_license_key", 255)
	a05AddIn(errors, input, "traffic_ip_mode", []string{"full", "anonymized", "off"})

	return errors
}

// a05SentinelValues is the column update of the submitted settings.
func a05SentinelValues(input map[string]any) db.Values {
	values := db.Values{}

	for _, field := range a05SentinelFields {
		if !a05Has(input, field) {
			continue
		}
		switch field {
		case "is_metrics_enabled", "is_sentinel_debug_enabled", "is_geoip_enabled":
			values[field] = a04TruthyInput(input, field)
		case "sentinel_metrics_refresh_rate_seconds", "sentinel_metrics_history_days", "sentinel_push_interval_seconds",
			"traffic_topn", "traffic_sample_threshold", "traffic_retention_1h_days", "traffic_retention_1d_days", "geoip_refresh_days":
			value, _, _ := a03Int(input, field)
			values[field] = int32(value)
		case "traffic_ip_mode":
			text, _ := input[field].(string)
			values[field] = models.TrafficIPMode(text)
		case "sentinel_token":
			text, _ := input[field].(string)
			values[field] = &crypt.Encrypted[string]{Value: text}
		case "geoip_maxmind_license_key":
			// ConvertEmptyStringsToNull turns "" into null, which nullable
			// accepts; the column stores the value encrypted.
			text, _ := input[field].(string)
			if text == "" {
				values[field] = nil
			} else {
				values[field] = &crypt.Encrypted[string]{Value: text}
			}
		case "sentinel_custom_url":
			text, _ := input[field].(string)
			if text == "" {
				values[field] = nil
			} else {
				values[field] = &text
			}
		}
	}

	return values
}

// a05ReloadServerSettings reloads a server and its settings after a write.
func a05ReloadServerSettings(ctx context.Context, teamID int64, uuid string) (*models.Server, *models.ServerSetting, error) {
	server, err := a04Reload(ctx, teamID, uuid)
	if err != nil {
		return nil, nil, err
	}
	settings, err := a04Settings(ctx, server)
	if err != nil {
		return nil, nil, fmt.Errorf("load the settings of server %s: %w", uuid, err)
	}

	return server, settings, nil
}

// a05SaveSettings writes the submitted settings row columns.
func a05SaveSettings(ctx context.Context, settings *models.ServerSetting, values db.Values) error {
	if err := model.Update(ctx, settings, values); err != nil {
		return fmt.Errorf("save the settings of server %d: %w", settings.ServerID, err)
	}

	return nil
}
