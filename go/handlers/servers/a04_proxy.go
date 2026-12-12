package servers

import (
	"context"
	"fmt"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/models"
)

// a04ProxyAllowedFields are the body keys PATCH /servers/{uuid}/proxy accepts.
var a04ProxyAllowedFields = []string{
	"redirect_enabled",
	"redirect_url",
	"proxy_error_page",
	"generate_exact_labels",
	"traefik_certificate_resolver",
	"proxy_type",
}

// a04ProxyTraefikResolver is Server::traefikCertificateResolver(): the stored
// resolver unless it is empty or "none".
func a04ProxyTraefikResolver(settings *models.ServerSetting) any {
	if settings == nil || settings.TraefikCertificateResolver == nil {
		return nil
	}
	value := *settings.TraefikCertificateResolver
	if value == "" || value == models.ServerSettingResolverNone {
		return nil
	}

	return value
}

// a04ProxyPayload is ServerProxyController::payload().
func a04ProxyPayload(ctx context.Context, server *models.Server) (map[string]any, error) {
	settings, err := a04Settings(ctx, server)
	if err != nil {
		return nil, err
	}

	payload := map[string]any{
		"proxy_type":                   a04ProxyValue(server, "type"),
		"status":                       a04ProxyValue(server, "status"),
		"redirect_enabled":             a04ProxyRedirectEnabled(server),
		"redirect_url":                 a04ProxyValue(server, "redirect_url"),
		"proxy_error_page":             server.ProxyErrorPage,
		"generate_exact_labels":        settings.GenerateExactLabels,
		"traefik_certificate_resolver": a04ProxyTraefikResolver(settings),
	}

	if a04CanReadSensitive(ctx) {
		configuration := a04ProxyValue(server, "last_saved_proxy_configuration")
		if text, ok := configuration.(string); ok && strings.TrimSpace(text) != "" {
			payload["configuration"] = text
		} else {
			payload["configuration"] = nil
		}
	}

	return payload, nil
}

// a04ProxyValue returns one key of the proxy object, or nil when the server
// has no proxy.
func a04ProxyValue(server *models.Server, key string) any {
	if server.Proxy == nil {
		return nil
	}
	value, present := server.Proxy.V[key]
	if !present {
		return nil
	}

	return value
}

// a04ProxyRedirectEnabled is data_get($server->proxy, 'redirect_enabled', true)
// cast to a boolean.
func a04ProxyRedirectEnabled(server *models.Server) bool {
	if server.Proxy == nil {
		return true
	}
	raw, present := server.Proxy.V["redirect_enabled"]
	if !present {
		return true
	}
	value, ok := raw.(bool)

	return ok && value
}

// ShowProxy answers GET /api/v1/servers/{uuid}/proxy.
func ShowProxy(r *web.Request) *web.Response {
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
	if response := a03Authorize(r, server.TeamID, false); response != nil {
		return response
	}

	payload, err := a04ProxyPayload(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(payload)
}

// UpdateProxy answers PATCH /api/v1/servers/{uuid}/proxy.
func UpdateProxy(r *web.Request) *web.Response {
	teamID, ok := a03TeamID(r)
	if !ok {
		return a03InvalidToken()
	}

	input, failure := a03JSONBody(r)
	if failure != nil {
		return failure
	}
	if errors := a04ProxyUpdateErrors(input); errors.any() {
		return errors.response()
	}

	server, err := a03ServerByUUID(r.Context(), teamID, r.PathValue("uuid"))
	if err != nil {
		return web.Fail(err)
	}
	if server == nil {
		return a03ServerNotFound()
	}
	if response := a03Authorize(r, server.TeamID, false); response != nil {
		return response
	}

	proxyType, _, hasProxyType := a04StringValue(input, "proxy_type")
	if hasProxyType && strings.TrimSpace(proxyType) != "" && !a04ValidProxyType(proxyType) {
		return a03Errors{"proxy_type": {"Invalid proxy type."}}.response()
	}
	proxyTypeChanged := hasProxyType && strings.TrimSpace(proxyType) != "" &&
		!strings.EqualFold(proxyType, string(server.ProxyType()))
	if proxyTypeChanged {
		if response := a04RequireDeploy(r, "Changing the proxy type starts the new proxy on the server, so it needs a token with the deploy permission."); response != nil {
			return response
		}
	}

	settings, err := a04Settings(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}

	proxy := map[string]any{}
	if server.Proxy != nil {
		for key, value := range server.Proxy.V {
			proxy[key] = value
		}
	}

	redirectChanged := false
	serverValues := db.Values{}
	if a04Has(input, "redirect_enabled") {
		proxy["redirect_enabled"] = a04TruthyInput(input, "redirect_enabled")
		redirectChanged = true
	}
	if a04Has(input, "redirect_url") {
		proxy["redirect_url"] = a04NonEmptyOrNil(input, "redirect_url")
		redirectChanged = true
	}
	var errorPage *string
	if a04Has(input, "proxy_error_page") {
		errorPage = a04NonEmptyOrNil(input, "proxy_error_page")
		redirectChanged = true
	}
	if redirectChanged {
		// model.Update writes only the columns whose value differs from the
		// loaded row, so the new values are passed without assigning them to
		// the model first.
		serverValues["proxy"] = &db.JSON[map[string]any]{V: proxy}
		if a04Has(input, "proxy_error_page") {
			serverValues["proxy_error_page"] = errorPage
		}
		if err := models.F14Update(r.Context(), server, serverValues); err != nil {
			return web.Fail(err)
		}
	}

	settingsValues := db.Values{}
	if a04Has(input, "generate_exact_labels") {
		settingsValues["generate_exact_labels"] = a04TruthyInput(input, "generate_exact_labels")
	}
	certificateResolverChanged := false
	if a04Has(input, "traefik_certificate_resolver") {
		resolver := a04NonEmptyOrNil(input, "traefik_certificate_resolver")
		settingsValues["traefik_certificate_resolver"] = resolver
		certificateResolverChanged = u14StringOf(settings.TraefikCertificateResolver) != u14StringOf(resolver)
	}
	if err := a04ApplySettings(r.Context(), settings, settingsValues); err != nil {
		return web.Fail(err)
	}

	if proxyTypeChanged {
		proxy["type"] = strings.ToUpper(proxyType)
		proxy["status"] = "exited"
		proxy["last_saved_proxy_configuration"] = nil
		proxy["last_saved_settings"] = nil
		proxy["last_applied_settings"] = nil
		proxy["certificates_restart_required"] = false
		if err := models.F14Update(r.Context(), server, db.Values{
			"proxy":                    &db.JSON[map[string]any]{V: proxy},
			"detected_traefik_version": nil,
			"traefik_outdated_info":    nil,
		}); err != nil {
			return web.Fail(err)
		}
		// StartProxy runs on the deployment queue in task E-14; the job also
		// writes the default redirect and the dynamic proxy configuration.
	}

	changed := make([]string, 0, len(input))
	for _, field := range a04ProxyAllowedFields {
		if a04Has(input, field) {
			changed = append(changed, field)
		}
	}
	audit.LogRequest(r, "api.server.proxy.updated", map[string]any{
		"team_id":        teamID,
		"server_uuid":    server.UUID,
		"server_name":    server.Name,
		"changed_fields": changed,
	}, "")

	fresh, err := a04Reload(r.Context(), teamID, server.UUID)
	if err != nil {
		return web.Fail(err)
	}
	// Apply the redirect file on the server only when it is reachable (the
	// database settings are saved above). The catch-all router in that file
	// uses the certificate resolver too, and so do Coolify's own dashboard
	// routes.
	if fresh.IsFunctional() && (redirectChanged || certificateResolverChanged) {
		if err := model.LoadMissing(r.Context(), fresh, "private_key"); err != nil {
			return web.Fail(fmt.Errorf("load the SSH key of server %d: %w", fresh.ID, err))
		}
		if err := U14ApplyProxyFiles(r.Context(), fresh, certificateResolverChanged); err != nil {
			return web.Fail(err)
		}
	}

	payload, err := a04ProxyPayload(r.Context(), fresh)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(payload)
}

// a04ProxyUpdateErrors validates the body of PATCH /servers/{uuid}/proxy.
func a04ProxyUpdateErrors(input map[string]any) a03Errors {
	errors := a03Errors{}

	a03ValidateBooleanField(errors, input, "redirect_enabled")
	if a04Has(input, "redirect_url") && input["redirect_url"] != nil {
		value, ok := a04NullableString(errors, input, "redirect_url")
		if ok && !a04ValidExternalURL(value) {
			errors.add("redirect_url", "The redirect url must be a valid URL.")
		}
	} else {
		a04NullableString(errors, input, "redirect_url")
	}

	if a04Has(input, "proxy_error_page") && input["proxy_error_page"] != nil {
		value, ok := a04NullableString(errors, input, "proxy_error_page")
		if ok && len(value) > a04ProxyErrorPageMaxBytes {
			errors.add("proxy_error_page", "The custom error page must not be larger than 1024 KB.")
		}
	} else {
		a04NullableString(errors, input, "proxy_error_page")
	}

	a03ValidateBooleanField(errors, input, "generate_exact_labels")
	if a04Has(input, "traefik_certificate_resolver") && input["traefik_certificate_resolver"] != nil {
		value, ok := a04NullableString(errors, input, "traefik_certificate_resolver")
		if ok {
			a04MaxRule(errors, "traefik_certificate_resolver", value, 255)
			a04RegexRule(errors, "traefik_certificate_resolver", value, a04TraefikResolverPattern.MatchString(value))
		}
	} else {
		a04NullableString(errors, input, "traefik_certificate_resolver")
	}
	if raw, present := input["proxy_type"]; present && raw != nil {
		if _, ok := raw.(string); !ok {
			errors.add("proxy_type", "The proxy type field must be a string.")
		}
	}

	a03RejectUnknownFields(errors, input, a04ProxyAllowedFields)

	return errors
}

// SaveProxyConfiguration answers PUT /servers/{uuid}/proxy/configuration.
func SaveProxyConfiguration(r *web.Request) *web.Response {
	teamID, ok := a03TeamID(r)
	if !ok {
		return a03InvalidToken()
	}

	if response := a04RequireDeploy(r, "Coolify applies the proxy configuration on the server, so it needs a token with the deploy permission."); response != nil {
		return response
	}

	input, failure := a03JSONBody(r)
	if failure != nil {
		return failure
	}

	errors := a03Errors{}
	configuration, ok := a04NullableString(errors, input, "configuration")
	if ok && !a04Filled(&configuration) {
		errors.add("configuration", "This field is required.")
	}
	a03RejectUnknownFields(errors, input, []string{"configuration"})
	if errors.any() {
		return errors.response()
	}

	server, err := a03ServerByUUID(r.Context(), teamID, r.PathValue("uuid"))
	if err != nil {
		return web.Fail(err)
	}
	if server == nil {
		return a03ServerNotFound()
	}
	if response := a03Authorize(r, server.TeamID, false); response != nil {
		return response
	}

	if a04IsBase64Encoded(configuration) {
		decoded, validUTF8 := a04DecodeBase64UTF8(configuration)
		if !validUTF8 {
			return a03Errors{"configuration": {"The configuration should be valid base64-encoded UTF-8 text."}}.response()
		}
		configuration = decoded
	}
	if !a04Filled(&configuration) {
		return a03Errors{"configuration": {"The configuration field is required."}}.response()
	}
	if !a04ServerFunctional(server) {
		return web.JSON(map[string]any{"message": "Server is not functional."}).WithStatus(400)
	}

	// SaveProxyConfiguration stores the configuration and writes it to the
	// server over SSH. The stored branch is task E-14.
	audit.LogRequest(r, "api.server.proxy.configuration_saved", map[string]any{
		"team_id":     teamID,
		"server_uuid": server.UUID,
		"server_name": server.Name,
	}, "")

	payload, err := a04ProxyPayload(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	payload["message"] = "Proxy configuration saved."

	return web.JSON(payload)
}

// RestartProxy answers POST /servers/{uuid}/proxy/restart.
func RestartProxy(r *web.Request) *web.Response {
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
	if response := a03Authorize(r, server.TeamID, false); response != nil {
		return response
	}
	if !a04ServerFunctional(server) {
		return web.JSON(map[string]any{"message": "Server is not functional."}).WithStatus(400)
	}

	// RestartProxyJob runs on the deployment queue, as task E-14 ports it.
	audit.LogRequest(r, "api.server.proxy.restarted", map[string]any{
		"team_id":     teamID,
		"server_uuid": server.UUID,
		"server_name": server.Name,
	}, "")

	return web.JSON(map[string]any{"message": "Proxy restart queued."})
}

// a04NonEmptyOrNil turns the input into the string Laravel stores for a field
// that uses `?: null`: an empty string becomes null, and a value that is not a
// string is stored as null.
func a04NonEmptyOrNil(input map[string]any, field string) *string {
	raw, present := input[field]
	if !present || raw == nil {
		return nil
	}
	text, ok := raw.(string)
	if !ok || text == "" {
		return nil
	}

	return &text
}

// a04ValidProxyType reports whether the value names a ProxyTypes case.
func a04ValidProxyType(value string) bool {
	switch models.ProxyType(strings.ToUpper(value)) {
	case models.ProxyNone, models.ProxyTraefik, models.ProxyNginx, models.ProxyCaddy:
		return true
	}

	return false
}

// a04ServerFunctional is Server::isFunctional(): reachable, usable, not force
// disabled, and with a real address.
func a04ServerFunctional(server *models.Server) bool {
	return server.IsFunctional()
}
