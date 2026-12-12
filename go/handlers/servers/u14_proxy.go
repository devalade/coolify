package servers

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/queue"
	"go.laravel.com/web"

	"app/internal/proxy"
	"app/jobs"
	"app/models"
)

// U14ProxyPageProps are the props of the proxy configuration page.
type U14ProxyPageProps struct {
	Server                    U13ServerSummary `json:"server"`
	CanManage                 bool             `json:"canManage"`
	IsFunctional              bool             `json:"isFunctional"`
	ProxyType                 string           `json:"proxyType"`
	Status                    string           `json:"status"`
	PendingRestart            string           `json:"pendingRestart"`
	ConfigurationPath         string           `json:"configurationPath"`
	HasStoredConfiguration    bool             `json:"hasStoredConfiguration"`
	GenerateExactLabels       bool             `json:"generateExactLabels"`
	RedirectEnabled           bool             `json:"redirectEnabled"`
	RedirectURL               string           `json:"redirectUrl"`
	CertificateResolver       string           `json:"certificateResolver"`
	CustomErrorPage           string           `json:"customErrorPage"`
	IsSwarm                   bool             `json:"isSwarm"`
	TraefikCurrentVersion     string           `json:"traefikCurrentVersion"`
	TraefikLatestVersion      string           `json:"traefikLatestVersion"`
	TraefikOutdated           bool             `json:"traefikOutdated"`
	TraefikNewerBranch        string           `json:"traefikNewerBranch"`
	TraefikLatestNewerVersion string           `json:"traefikLatestNewerVersion"`
	TraefikUnpinned           bool             `json:"traefikUnpinned"`
	OutdatedCaddyImage        string           `json:"outdatedCaddyImage"`
}

// U14Proxy answers GET /server/{server_uuid}/proxy, the screen of
// App\Livewire\Server\Proxy\Show.
func U14Proxy(r *web.Request) *web.Response {
	teamID, ok := u13TeamID(r)
	if !ok {
		return web.RedirectRoute("dashboard")
	}
	server, failure := u13RequireServer(r, teamID)
	if failure != nil {
		return failure
	}
	canManage, err := u13CanManage(r, server)
	if err != nil {
		return web.Fail(err)
	}
	props := U14ProxyPageProps{
		Server:                 u13Summary(server),
		CanManage:              canManage,
		IsFunctional:           server.IsFunctional(),
		ProxyType:              string(server.ProxyType()),
		Status:                 u14ProxyStatus(server),
		PendingRestart:         u14ProxyPendingRestart(server),
		ConfigurationPath:      strings.TrimSuffix(u14ProxyPath(r.Context(), server), "/") + "/docker-compose.yml",
		HasStoredConfiguration: strings.TrimSpace(u14ProxyStoredConfiguration(server)) != "",
		GenerateExactLabels:    server.Settings != nil && server.Settings.GenerateExactLabels,
		RedirectEnabled:        u14ProxyRedirectEnabled(server),
		RedirectURL:            u14ProxyRedirectURL(server),
		CustomErrorPage:        u14StringOf(server.ProxyErrorPage),
		IsSwarm:                server.IsSwarm(),
	}
	if server.Settings != nil {
		props.CertificateResolver = u14StringOf(server.Settings.TraefikCertificateResolver)
	}
	if server.ProxyType() == models.ProxyTraefik {
		props.TraefikCurrentVersion = u14TraefikVersion(server)
		props.TraefikLatestVersion = u14LatestTraefikVersion(r.Context(), props.TraefikCurrentVersion)
		props.TraefikOutdated = u14VersionLess(props.TraefikCurrentVersion, props.TraefikLatestVersion)
		props.TraefikUnpinned = strings.EqualFold(props.TraefikCurrentVersion, "latest")
		props.TraefikNewerBranch, props.TraefikLatestNewerVersion = u14NewerTraefikBranch(r.Context(), server, props.TraefikCurrentVersion)
	}
	if server.ProxyType() == models.ProxyCaddy {
		props.OutdatedCaddyImage = u14OutdatedCaddyImage(server)
	}

	return inertia.Render("Server/Proxy", inertia.Props{
		"server":                    props.Server,
		"canManage":                 props.CanManage,
		"isFunctional":              props.IsFunctional,
		"proxyType":                 props.ProxyType,
		"status":                    props.Status,
		"pendingRestart":            props.PendingRestart,
		"configurationPath":         props.ConfigurationPath,
		"hasStoredConfiguration":    props.HasStoredConfiguration,
		"generateExactLabels":       props.GenerateExactLabels,
		"redirectEnabled":           props.RedirectEnabled,
		"redirectUrl":               props.RedirectURL,
		"certificateResolver":       props.CertificateResolver,
		"customErrorPage":           props.CustomErrorPage,
		"isSwarm":                   props.IsSwarm,
		"traefikCurrentVersion":     props.TraefikCurrentVersion,
		"traefikLatestVersion":      props.TraefikLatestVersion,
		"traefikOutdated":           props.TraefikOutdated,
		"traefikNewerBranch":        props.TraefikNewerBranch,
		"traefikLatestNewerVersion": props.TraefikLatestNewerVersion,
		"traefikUnpinned":           props.TraefikUnpinned,
		"outdatedCaddyImage":        props.OutdatedCaddyImage,
	})
}

// U14ProxyConfiguration answers GET /server/{server_uuid}/proxy/configuration.
// The file can hold secrets, so only an editor reads it.
func U14ProxyConfiguration(r *web.Request) *web.Response {
	server, failure := u14ServerByPath(r)
	if failure != nil {
		return failure
	}
	canManage, err := u13CanManage(r, server)
	if err != nil {
		return web.Fail(err)
	}
	if !canManage {
		return web.JSON(map[string]any{"message": "You are not allowed to read the proxy configuration."}).WithStatus(403)
	}
	configuration, err := u14CurrentProxyConfiguration(r.Context(), server)
	if err != nil {
		return web.JSON(map[string]any{"message": err.Error()}).WithStatus(422)
	}

	return web.JSON(map[string]any{"configuration": configuration})
}

// U14ProxySaveRequest is the proxy form. A missing field keeps its value, so
// the instant-save controls can send one field.
type U14ProxySaveRequest struct {
	Configuration       *string `json:"configuration"`
	GenerateExactLabels *string `json:"generate_exact_labels"`
	RedirectEnabled     *string `json:"redirect_enabled"`
	RedirectURL         *string `json:"redirect_url"`
	CertificateResolver *string `json:"certificate_resolver"`
	CustomErrorPage     *string `json:"custom_error_page"`
}

// U14ProxySave answers POST /server/{server_uuid}/proxy.
func U14ProxySave(r *web.Request) *web.Response {
	server, failure := u14ServerByPath(r)
	if failure != nil {
		return failure
	}
	if response := u14RequireManageProxy(r, server); response != nil {
		return response
	}
	form, err := r.Validate[U14ProxySaveRequest]()
	if err != nil {
		return web.Fail(err)
	}

	if form.RedirectURL != nil {
		value := strings.TrimSpace(*form.RedirectURL)
		if value != "" && !a04ValidExternalURL(value) {
			return web.Invalid("redirect_url", "The redirect URL must be a valid external URL.")
		}
	}
	if form.CertificateResolver != nil {
		value := strings.TrimSpace(*form.CertificateResolver)
		if value != "" && !a04TraefikResolverPattern.MatchString(value) {
			return web.Invalid("certificate_resolver", "The certificate resolver may only contain letters, numbers, dashes, and underscores.")
		}
	}
	if form.CustomErrorPage != nil && len(*form.CustomErrorPage) > u14ProxyErrorPageMaxBytes {
		return web.Invalid("custom_error_page", "The custom error page must not be larger than 1024 KB.")
	}

	proxyJSON := u14ProxyJSON(server)
	if form.RedirectEnabled != nil {
		proxyJSON["redirect_enabled"] = u14FormBool(form.RedirectEnabled)
	}
	if form.RedirectURL != nil {
		value := strings.TrimSpace(*form.RedirectURL)
		if value == "" {
			proxyJSON["redirect_url"] = nil
		} else {
			proxyJSON["redirect_url"] = value
		}
	}
	serverValues := db.Values{}
	if form.CustomErrorPage != nil {
		value := *form.CustomErrorPage
		if strings.TrimSpace(value) == "" {
			serverValues["proxy_error_page"] = nil
		} else {
			serverValues["proxy_error_page"] = value
		}
	}
	if form.RedirectEnabled != nil || form.RedirectURL != nil {
		serverValues["proxy"] = &db.JSON[map[string]any]{V: proxyJSON}
	}
	if len(serverValues) > 0 {
		if err := models.F14Update(r.Context(), server, serverValues); err != nil {
			return web.Fail(fmt.Errorf("save the proxy settings of server %d: %w", server.ID, err))
		}
	}

	settingsValues := db.Values{}
	certificateResolverChanged := false
	if form.GenerateExactLabels != nil {
		settingsValues["generate_exact_labels"] = u14FormBool(form.GenerateExactLabels)
	}
	if form.CertificateResolver != nil {
		value := strings.TrimSpace(*form.CertificateResolver)
		if value == "" {
			settingsValues["traefik_certificate_resolver"] = nil
		} else {
			settingsValues["traefik_certificate_resolver"] = value
		}
		if server.Settings != nil {
			certificateResolverChanged = u14StringOf(server.Settings.TraefikCertificateResolver) != value
		}
	}
	if len(settingsValues) > 0 {
		if server.Settings == nil {
			return web.Invalid("certificate_resolver", "The server has no settings row.")
		}
		if err := a04ApplySettings(r.Context(), server.Settings, settingsValues); err != nil {
			return web.Fail(fmt.Errorf("save the proxy settings of server %d: %w", server.ID, err))
		}
	}

	if form.Configuration != nil && strings.TrimSpace(*form.Configuration) != "" {
		if err := u14SaveProxyConfiguration(r.Context(), server, *form.Configuration, time.Now()); err != nil {
			var validation *proxy.E14ValidationError
			if errors.As(err, &validation) {
				return web.Invalid("configuration", validation.Message)
			}

			return web.Fail(err)
		}
	}

	// Coolify's own dashboard and catch-all routes use the resolver too.
	if certificateResolverChanged {
		if err := u14SetupDynamicProxyConfiguration(r.Context(), server); err != nil {
			return web.Fail(err)
		}
	}
	if form.Configuration != nil || form.RedirectEnabled != nil || form.RedirectURL != nil ||
		form.CustomErrorPage != nil || certificateResolverChanged {
		if err := u14WriteDefaultRedirect(r.Context(), server); err != nil {
			return web.Fail(err)
		}
	}

	changed := []string{}
	for field, present := range map[string]bool{
		"generate_exact_labels":        form.GenerateExactLabels != nil,
		"redirect_enabled":             form.RedirectEnabled != nil,
		"redirect_url":                 form.RedirectURL != nil,
		"traefik_certificate_resolver": form.CertificateResolver != nil,
		"proxy_error_page":             form.CustomErrorPage != nil,
		"configuration":                form.Configuration != nil,
	} {
		if present {
			changed = append(changed, field)
		}
	}
	if form.Configuration != nil {
		u14Audit(r, "ui.server.proxy.configuration_saved", server, nil)
	} else {
		u14Audit(r, "ui.server.proxy.updated", server, map[string]any{"changed_fields": changed})
	}
	u14FlashToast(r, "success", "Proxy configuration saved.")

	return web.Back()
}

// U14ProxyReset answers POST /server/{server_uuid}/proxy/reset: regenerate the
// default configuration and write it.
func U14ProxyReset(r *web.Request) *web.Response {
	server, failure := u14ServerByPath(r)
	if failure != nil {
		return failure
	}
	if response := u14RequireManageProxy(r, server); response != nil {
		return response
	}
	configuration, err := u14GenerateProxyConfiguration(r.Context(), server, u14ProxyStoredConfiguration(server), true)
	if err != nil {
		return web.Fail(err)
	}
	if err := u14SaveProxyConfiguration(r.Context(), server, configuration, time.Now()); err != nil {
		return web.Fail(err)
	}
	u14Audit(r, "ui.server.proxy.configuration_reset", server, nil)
	u14FlashToast(r, "success", "Proxy configuration reset to default.")

	return web.Back()
}

// U14ProxyResetErrorPage answers POST
// /server/{server_uuid}/proxy/reset-error-page.
func U14ProxyResetErrorPage(r *web.Request) *web.Response {
	server, failure := u14ServerByPath(r)
	if failure != nil {
		return failure
	}
	if response := u14RequireManageProxy(r, server); response != nil {
		return response
	}
	if err := models.F14Update(r.Context(), server, db.Values{"proxy_error_page": nil}); err != nil {
		return web.Fail(fmt.Errorf("clear the proxy error page of server %d: %w", server.ID, err))
	}
	if err := u14WriteDefaultRedirect(r.Context(), server); err != nil {
		return web.Fail(err)
	}
	u14FlashToast(r, "success", "Default error page restored.")

	return web.Back()
}

// U14ProxySwitchRequest is the proxy chooser.
type U14ProxySwitchRequest struct {
	Type *string `json:"type"`
}

// U14ProxySwitch answers POST /server/{server_uuid}/proxy/switch: change the
// proxy type, as Server::changeProxy() does.
func U14ProxySwitch(r *web.Request) *web.Response {
	server, failure := u14ServerByPath(r)
	if failure != nil {
		return failure
	}
	if response := u14RequireManageProxy(r, server); response != nil {
		return response
	}
	form, err := r.Validate[U14ProxySwitchRequest]()
	if err != nil {
		return web.Fail(err)
	}
	requested := strings.ToUpper(strings.TrimSpace(u14StringOf(form.Type)))
	if requested == "" {
		// "Switch proxy" on a stopped proxy clears it, so the page shows the
		// chooser again, as the PHP changeProxy action does.
		if err := models.F14Update(r.Context(), server, db.Values{
			"proxy":                    nil,
			"detected_traefik_version": nil,
			"traefik_outdated_info":    nil,
		}); err != nil {
			return web.Fail(fmt.Errorf("clear the proxy of server %d: %w", server.ID, err))
		}
		u14Audit(r, "ui.server.proxy.switched", server, map[string]any{"proxy_type": ""})
		u14FlashToast(r, "success", "The proxy type can be selected now.")

		return web.Back()
	}
	switch models.ProxyType(requested) {
	case models.ProxyNone, models.ProxyTraefik, models.ProxyCaddy:
	default:
		return web.Invalid("type", "Invalid proxy type.")
	}
	if u14ProxyStatus(server) == "running" {
		u14FlashToast(r, "error", "The running proxy must be stopped before switching.")

		return web.Back()
	}

	previous := server.ProxyType()
	proxyJSON := u14ProxyJSON(server)
	proxyJSON["type"] = requested
	proxyJSON["status"] = "exited"
	proxyJSON["last_saved_proxy_configuration"] = nil
	proxyJSON["last_saved_settings"] = nil
	proxyJSON["last_applied_settings"] = nil
	proxyJSON["certificates_restart_required"] = false
	if err := models.F14Update(r.Context(), server, db.Values{
		"proxy":                    &db.JSON[map[string]any]{V: proxyJSON},
		"detected_traefik_version": nil,
		"traefik_outdated_info":    nil,
	}); err != nil {
		return web.Fail(fmt.Errorf("switch the proxy of server %d: %w", server.ID, err))
	}
	server.Proxy = &db.JSON[map[string]any]{V: proxyJSON}

	u14Audit(r, "ui.server.proxy.switched", server, map[string]any{"proxy_type": requested})
	if previous != server.ProxyType() && models.ProxyType(requested) != models.ProxyNone {
		if _, err := queue.Dispatch(r.Context(), jobs.U14ProxyStart{Server: *server}); err != nil {
			return web.Fail(fmt.Errorf("queue the proxy start of server %d: %w", server.ID, err))
		}
	}
	if previous != server.ProxyType() && server.Settings != nil && server.Settings.IsSentinelEnabled &&
		server.IsSentinelEnabled() && server.IsTrafficAnalyticsEnabled() {
		if _, err := queue.Dispatch(r.Context(), jobs.E20eRestartSentinel{Server: *server}); err != nil {
			return web.Fail(fmt.Errorf("queue the Sentinel restart of server %d: %w", server.ID, err))
		}
	}
	u14FlashToast(r, "success", "Proxy switched.")

	return web.Back()
}

// U14ProxyRestart answers POST /server/{server_uuid}/proxy/restart.
func U14ProxyRestart(r *web.Request) *web.Response {
	server, failure := u14ServerByPath(r)
	if failure != nil {
		return failure
	}
	if response := u14RequireManageProxy(r, server); response != nil {
		return response
	}
	if !server.IsFunctional() {
		u14FlashToast(r, "error", "Validate the server before restarting its proxy.")

		return web.Back()
	}
	proxyJSON := u14ProxyJSON(server)
	proxyJSON["status"] = "starting"
	if err := u14SaveProxyJSON(r.Context(), server, proxyJSON); err != nil {
		return web.Fail(err)
	}
	if _, err := queue.Dispatch(r.Context(), jobs.U14ProxyStart{Server: *server, Restart: true}); err != nil {
		return web.Fail(fmt.Errorf("queue the proxy restart of server %d: %w", server.ID, err))
	}
	u14Audit(r, "ui.server.proxy.restarted", server, nil)
	u14FlashToast(r, "info", "Restarting the proxy.")

	return web.Back()
}

// u14FormBool reads a checkbox or listbox value from a form.
func u14FormBool(value *string) bool {
	if value == nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(*value)) {
	case "1", "true", "on", "yes":
		return true
	}

	return false
}
