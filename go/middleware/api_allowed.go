package middleware

import (
	"context"
	"fmt"
	"net/netip"
	"strings"

	"go.laravel.com/web"

	"app/models"
)

const (
	// APIEnabledMessage answers every v1 call while an instance admin turned
	// the REST API off.
	APIEnabledMessage = "API is disabled."
	// IPDeniedMessage answers a client outside the instance IP allowlist.
	IPDeniedMessage = "You are not allowed to access the API."
)

type mcpRestBridgeKey struct{}

// WithMCPRestBridge marks a request that the MCP server sends through the REST
// routes, which may work while the REST API itself is off.
func WithMCPRestBridge(ctx context.Context) context.Context {
	return context.WithValue(ctx, mcpRestBridgeKey{}, true)
}

// IsMCPRestBridge reports whether the request comes from the MCP server.
func IsMCPRestBridge(ctx context.Context) bool {
	bridge, _ := ctx.Value(mcpRestBridgeKey{}).(bool)

	return bridge
}

// APIAllowed applies the instance API switch and the IP allowlist, which an
// instance admin sets in the settings. Coolify Cloud skips both.
type APIAllowed struct{}

// Handle answers 403 when the instance API is disabled or the client IP is not
// allowed, with the success/message body the PHP middleware sends.
func (APIAllowed) Handle(r *web.Request, next web.Next) *web.Response {
	return guardedAPIRequest(r, next, true)
}

// APIIPAllowed applies only the IP allowlist, for the v1 routes that turn the
// API and MCP back on, which must work while the API is disabled.
type APIIPAllowed struct{}

// Handle answers 403 when the client IP is not allowed.
func (APIIPAllowed) Handle(r *web.Request, next web.Next) *web.Response {
	return guardedAPIRequest(r, next, false)
}

func guardedAPIRequest(r *web.Request, next web.Next, checkEnabled bool) *web.Response {
	if settings.Cloud {
		return next(r)
	}

	instance, err := models.InstanceSettingsFor(r.Context())
	if err != nil {
		return web.Fail(fmt.Errorf("load instance settings: %w", err))
	}

	if checkEnabled && !IsMCPRestBridge(r.Context()) && !instance.IsAPIEnabled && !switchesAPIOn(r.URL.Path) {
		return apiErrorResponse(APIEnabledMessage)
	}

	allowed := ""
	if instance.AllowedIps != nil {
		allowed = strings.TrimSpace(*instance.AllowedIps)
	}
	if allowed == "" || allowed == "0.0.0.0" {
		return next(r)
	}

	entries := allowedEntries(allowed)
	if len(entries) > 0 && !ipInAllowlist(r.IP(), entries) {
		return apiErrorResponse(IPDeniedMessage)
	}

	return next(r)
}

func apiErrorResponse(message string) *web.Response {
	return web.JSON(map[string]any{"success": false, "message": message}).WithStatus(403)
}

// switchesAPIOn reports whether path is one of the routes that turn the API or
// MCP back on, which the API switch does not block.
func switchesAPIOn(path string) bool {
	rest, ok := strings.CutPrefix(path, "/api/v1/")
	if !ok {
		return false
	}

	segment, _, _ := strings.Cut(rest, "/")

	return segment == "disable" || segment == "mcp"
}

func allowedEntries(value string) []string {
	entries := make([]string, 0)
	for _, entry := range strings.Split(value, ",") {
		if entry = strings.TrimSpace(entry); entry != "" {
			entries = append(entries, entry)
		}
	}

	return entries
}

// ipInAllowlist reports whether ip is an entry, falls inside a CIDR entry, or
// the list allows every address. 0.0.0.0, on its own or with any mask, means
// allow all, as checkIPAgainstAllowlist() does in PHP.
func ipInAllowlist(ip string, entries []string) bool {
	addr, err := netip.ParseAddr(strings.TrimSpace(ip))
	if err != nil {
		return false
	}
	addr = addr.Unmap()

	for _, entry := range entries {
		if entry == "0.0.0.0" {
			return true
		}

		if strings.Contains(entry, "/") {
			prefix, err := netip.ParsePrefix(entry)
			if err != nil {
				continue
			}
			if prefix.Addr().Is4() && prefix.Addr().Unmap().IsUnspecified() {
				return true
			}
			if prefix.Contains(addr) {
				return true
			}

			continue
		}

		if allowed, err := netip.ParseAddr(entry); err == nil && allowed.Unmap() == addr {
			return true
		}
	}

	return false
}
