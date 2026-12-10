package servers

import (
	"strings"

	"go.laravel.com/web"
)

// U15LegacySecurityRedirect keeps the old security sub pages working: the
// terminal access and host key sections moved into the security page, and the
// image scanning page became the vulnerabilities page. Sent notifications
// still link to them.
func U15LegacySecurityRedirect(r *web.Request) *web.Response {
	serverUUID := r.PathValue("server_uuid")
	base := "/server/" + serverUUID + "/security"
	switch {
	case strings.HasSuffix(r.URL.Path, "/terminal-access"):
		return web.Redirect(base + "#server-terminal-access-section")
	case strings.HasSuffix(r.URL.Path, "/host-key"):
		return web.Redirect(base + "#server-host-key-section")
	default:
		return web.Redirect(base + "/vulnerabilities")
	}
}
