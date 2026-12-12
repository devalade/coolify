package servers

import (
	"context"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/web"

	"app/handlers/u01"
	"app/internal/serveractions"
	"app/jobs"
	"app/models"
)

// U14TrafficSettings are the traffic analytics settings of the server page.
type U14TrafficSettings struct {
	Enabled            bool   `json:"enabled"`
	UnsupportedReason  string `json:"unsupportedReason"`
	TrafficTopn        int32  `json:"trafficTopn"`
	SampleThreshold    int32  `json:"sampleThreshold"`
	Retention1hDays    int32  `json:"retention1hDays"`
	Retention1dDays    int32  `json:"retention1dDays"`
	GeoipEnabled       bool   `json:"geoipEnabled"`
	GeoipRefreshDays   int32  `json:"geoipRefreshDays"`
	GeoipLicenseKey    string `json:"geoipLicenseKey"`
	TrafficIPMode      string `json:"trafficIpMode"`
	CaddyRedeployNote  bool   `json:"caddyRedeployNote"`
	OutdatedCaddyImage string `json:"outdatedCaddyImage"`
}

// U14Analytics answers GET /server/{server_uuid}/analytics, the server page of
// App\Livewire\Server\Analytics\Show with its traffic analytics settings.
func U14Analytics(r *web.Request) *web.Response {
	teamID, ok := u13TeamID(r)
	if !ok {
		return web.RedirectRoute("dashboard")
	}
	server, failure := u13RequireServer(r, teamID)
	if failure != nil {
		return failure
	}

	analytics, failure := u01.U14AnalyticsForServer(r, teamID, server.UUID)
	if failure != nil {
		return failure
	}
	canManage, err := u13CanManage(r, server)
	if err != nil {
		return web.Fail(err)
	}
	settings := u14TrafficSettings(server)

	return inertia.Render("Server/Analytics", inertia.Props{
		"server":    u13Summary(server),
		"canManage": canManage,
		"settings":  settings,
		"analytics": analytics,
	})
}

// u14TrafficSettings reads the traffic analytics settings of the server.
func u14TrafficSettings(server *models.Server) U14TrafficSettings {
	settings := U14TrafficSettings{
		Enabled:            server.IsTrafficAnalyticsEnabled(),
		UnsupportedReason:  server.TrafficAnalyticsUnsupportedReason(),
		TrafficIPMode:      string(models.TrafficIPModeFull),
		CaddyRedeployNote:  server.ProxyType() == models.ProxyCaddy,
		OutdatedCaddyImage: u14OutdatedCaddyImage(server),
	}
	if server.Settings != nil {
		settings.TrafficTopn = server.Settings.TrafficTopn
		settings.SampleThreshold = server.Settings.TrafficSampleThreshold
		settings.Retention1hDays = server.Settings.TrafficRetention1hDays
		settings.Retention1dDays = server.Settings.TrafficRetention1dDays
		settings.GeoipEnabled = server.Settings.IsGeoipEnabled
		settings.GeoipRefreshDays = server.Settings.GeoipRefreshDays
		settings.TrafficIPMode = string(server.Settings.TrafficIPMode)
		if server.Settings.GeoipMaxmindLicenseKey != nil {
			settings.GeoipLicenseKey = server.Settings.GeoipMaxmindLicenseKey.Value
		}
	}

	return settings
}

// U14AnalyticsToggle answers POST
// /server/{server_uuid}/analytics/toggle: turn traffic analytics on or off,
// as ConfigureTrafficAnalytics does.
func U14AnalyticsToggle(r *web.Request) *web.Response {
	server, failure := u14ServerByPath(r)
	if failure != nil {
		return failure
	}
	if response := u14RequireManageProxy(r, server); response != nil {
		return response
	}
	if server.Settings == nil {
		u14FlashToast(r, "error", "The server has no settings row.")

		return web.Back()
	}
	enable := !server.Settings.IsTrafficAnalyticsEnabled
	if enable {
		if reason := server.TrafficAnalyticsUnsupportedReason(); reason != "" {
			u14FlashToast(r, "error", reason)

			return web.Back()
		}
	}

	exec, err := u14ExecutorFor(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	proxyJSON := u14ProxyJSON(server)
	stored := u14ProxyStoredConfiguration(server)
	restartProxy, err := serveractions.ConfigureTrafficAnalytics(r.Context(), server, serveractions.E17bTrafficAnalyticsOptions{
		Enable:             enable,
		BaseConfigPath:     u14BaseConfigPath(),
		ProxyConfiguration: stored,
		Proxy:              proxyJSON,
		Exec:               exec,
		DefaultConfiguration: func(ctx context.Context) (string, error) {
			return u14GenerateProxyConfiguration(ctx, server, stored, false)
		},
		SaveSettings: func(ctx context.Context, enabled bool) error {
			// ConfigureTrafficAnalytics sets the field on the loaded struct
			// before this callback, so model.Update would see no change.
			// Write the column directly, as the PHP save() writes its dirty flag.
			_, err := db.Table("server_settings").
				WhereEq("id", server.Settings.ID).
				Update(ctx, db.Values{
					"is_traffic_analytics_enabled": enabled,
					"updated_at":                   date.Now(ctx),
				})

			return err
		},
		SaveServer: func(ctx context.Context) error {
			return u14SaveProxyJSON(ctx, server, proxyJSON)
		},
		RegenerateLabels: func(ctx context.Context) error {
			// The labels read the settings and the proxy attribute that the
			// action just saved, so read the server again.
			fresh, err := model.Query[models.Server]().With("settings").Find(ctx, server.ID)
			if err != nil {
				return fmt.Errorf("reload server %d: %w", server.ID, err)
			}

			return jobs.U14bRegenerateReadonlyLabels(ctx, &fresh)
		},
		RestartProxy: func(ctx context.Context) error {
			_, err := queue.Dispatch(ctx, jobs.U14ProxyStart{Server: *server, Restart: true})

			return err
		},
		StartSentinel: func(ctx context.Context) error {
			_, err := queue.Dispatch(ctx, jobs.E20eRestartSentinel{Server: *server})

			return err
		},
		Now: time.Now,
	})
	if err != nil {
		return web.JSON(map[string]any{"message": err.Error()}).WithStatus(422)
	}

	state := "disabled"
	if enable {
		state = "enabled"
	}
	message := "Traffic analytics " + state + "."
	if restartProxy {
		message = "Traffic analytics " + state + ". Restarting proxy and Sentinel."
	} else if server.HasTrafficAnalyticsProxy() {
		message = "Traffic analytics " + state + ". The proxy is stopped, so the new configuration applies the next time you start it."
	}
	if enable && server.ProxyType() == models.ProxyCaddy {
		message += " Caddy logs a resource only after you redeploy it."
	}
	if enable {
		u14Audit(r, "ui.server.traffic_analytics.enabled", server, nil)
	} else {
		u14Audit(r, "ui.server.traffic_analytics.disabled", server, nil)
	}
	u14FlashToast(r, "success", message)

	return web.Back()
}

// U14AnalyticsSaveRequest is the traffic analytics settings form.
type U14AnalyticsSaveRequest struct {
	TrafficTopn      *int32  `json:"traffic_topn"`
	SampleThreshold  *int32  `json:"sample_threshold"`
	Retention1hDays  *int32  `json:"retention_1h_days"`
	Retention1dDays  *int32  `json:"retention_1d_days"`
	GeoipEnabled     *string `json:"geoip_enabled"`
	GeoipRefreshDays *int32  `json:"geoip_refresh_days"`
	GeoipLicenseKey  *string `json:"geoip_license_key"`
	TrafficIPMode    *string `json:"traffic_ip_mode"`
}

// U14AnalyticsSettings answers POST
// /server/{server_uuid}/analytics/settings.
func U14AnalyticsSettings(r *web.Request) *web.Response {
	server, failure := u14ServerByPath(r)
	if failure != nil {
		return failure
	}
	if response := u14RequireManageProxy(r, server); response != nil {
		return response
	}
	if server.Settings == nil {
		return web.Invalid("traffic_topn", "The server has no settings row.")
	}
	form, err := r.Validate[U14AnalyticsSaveRequest]()
	if err != nil {
		return web.Fail(err)
	}

	values := db.Values{}
	if form.TrafficTopn != nil {
		if *form.TrafficTopn < 1 || *form.TrafficTopn > 1000 {
			return web.Invalid("traffic_topn", "The top-N cap must be between 1 and 1000.")
		}
		values["traffic_topn"] = *form.TrafficTopn
	}
	if form.SampleThreshold != nil {
		if *form.SampleThreshold < 0 {
			return web.Invalid("sample_threshold", "The sample threshold must be at least 0.")
		}
		values["traffic_sample_threshold"] = *form.SampleThreshold
	}
	if form.Retention1hDays != nil {
		if *form.Retention1hDays < 1 || *form.Retention1hDays > 365 {
			return web.Invalid("retention_1h_days", "The hourly retention must be between 1 and 365 days.")
		}
		values["traffic_retention_1h_days"] = *form.Retention1hDays
	}
	if form.Retention1dDays != nil {
		if *form.Retention1dDays < 1 || *form.Retention1dDays > 3650 {
			return web.Invalid("retention_1d_days", "The daily retention must be between 1 and 3650 days.")
		}
		values["traffic_retention_1d_days"] = *form.Retention1dDays
	}
	if form.GeoipEnabled != nil {
		values["is_geoip_enabled"] = u14FormBool(form.GeoipEnabled)
	}
	if form.GeoipRefreshDays != nil {
		if *form.GeoipRefreshDays < 1 {
			return web.Invalid("geoip_refresh_days", "The GeoIP refresh interval must be at least 1 day.")
		}
		values["geoip_refresh_days"] = *form.GeoipRefreshDays
	}
	if form.GeoipLicenseKey != nil {
		value := strings.TrimSpace(*form.GeoipLicenseKey)
		if len(value) > 255 {
			return web.Invalid("geoip_license_key", "The MaxMind license key must not exceed 255 characters.")
		}
		if value == "" {
			values["geoip_maxmind_license_key"] = nil
		} else {
			values["geoip_maxmind_license_key"] = &crypt.Encrypted[string]{Value: value}
		}
	}
	if form.TrafficIPMode != nil {
		mode := models.TrafficIPMode(*form.TrafficIPMode)
		switch mode {
		case models.TrafficIPModeFull, models.TrafficIPModeAnonymized, models.TrafficIPModeOff:
			values["traffic_ip_mode"] = mode
		default:
			return web.Invalid("traffic_ip_mode", "The client IP mode is invalid.")
		}
	}
	if err := a04ApplySettings(r.Context(), server.Settings, values); err != nil {
		return web.Fail(fmt.Errorf("save the traffic analytics settings of server %d: %w", server.ID, err))
	}

	u14Audit(r, "ui.server.traffic_analytics.updated", server, map[string]any{
		"changed_fields": []string{
			"traffic_topn", "traffic_sample_threshold", "traffic_retention_1h_days", "traffic_retention_1d_days",
			"is_geoip_enabled", "geoip_refresh_days", "geoip_maxmind_license_key", "traffic_ip_mode",
		},
	})
	if server.Settings.IsSentinelEnabled {
		if response := u14QueueSentinelRestart(r, server, ""); response != nil {
			return response
		}
	}
	u14FlashToast(r, "success", "Traffic analytics settings updated. Restarting Sentinel.")

	return web.Back()
}
