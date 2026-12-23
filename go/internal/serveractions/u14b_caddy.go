package serveractions

import (
	"regexp"

	"app/internal/proxy"
	"app/models"
)

var caddyDockerProxyImage = regexp.MustCompile(`(?:^|/)caddy-docker-proxy:(\d+)\.(\d+)`)

// ConfiguredCaddyProxyImage is Server::configuredCaddyProxyImage(): the image in
// the saved proxy configuration of a Caddy proxy, or "".
func ConfiguredCaddyProxyImage(server *models.Server) string {
	if server.ProxyType() != models.ProxyCaddy || server.Proxy == nil {
		return ""
	}
	configuration, _ := server.Proxy.V["last_saved_proxy_configuration"].(string)
	parsed, err := proxy.ParseComposeYAML(configuration)
	if err != nil {
		return ""
	}
	services, _ := parsed["services"].(map[string]any)
	caddy, _ := services["caddy"].(map[string]any)
	image, _ := caddy["image"].(string)

	return image
}

// hasPendingProxyConfiguration is Server::hasPendingProxyConfiguration().
func hasPendingProxyConfiguration(server *models.Server) bool {
	if server.Proxy == nil {
		return false
	}
	if status, _ := server.Proxy.V["status"].(string); status != "running" {
		return false
	}
	if restart, _ := server.Proxy.V["certificates_restart_required"].(bool); restart {
		return true
	}
	saved, _ := server.Proxy.V["last_saved_settings"].(string)
	applied, _ := server.Proxy.V["last_applied_settings"].(string)

	return saved != "" && applied != "" && saved != applied
}

// caddyImageVersion is Server::caddyDockerProxyImageVersion(): the major and
// minor version of a caddy-docker-proxy image, or false for any other image.
func caddyImageVersion(image string) (int, int, bool) {
	matches := caddyDockerProxyImage.FindStringSubmatch(image)
	if matches == nil {
		return 0, 0, false
	}

	return atoi(matches[1]), atoi(matches[2]), true
}

// caddyVersionAtLeast reports whether the proxy runs caddy-docker-proxy at
// least major.minor, and no saved change waits for a restart, which could still
// run the old image.
func caddyVersionAtLeast(server *models.Server, major, minor int) bool {
	if hasPendingProxyConfiguration(server) {
		return false
	}
	imageMajor, imageMinor, ok := caddyImageVersion(ConfiguredCaddyProxyImage(server))

	return ok && (imageMajor > major || (imageMajor == major && imageMinor >= minor))
}

// CaddySupportsLogAppend is Server::caddySupportsLogAppend(): the proxy runs
// caddy-docker-proxy 2.9 or later (Caddy 2.8+). The 2.8 image runs Caddy 2.7.6,
// which rejects the whole Caddyfile when it holds newer directives.
func CaddySupportsLogAppend(server *models.Server) bool {
	return caddyVersionAtLeast(server, 2, 9)
}

// CaddySupportsBasicAuthDirective is Server::caddySupportsBasicAuthDirective():
// Caddy 2.8 renamed basicauth to basic_auth.
func CaddySupportsBasicAuthDirective(server *models.Server) bool {
	return caddyVersionAtLeast(server, 2, 9)
}

// CaddySupportsArgon2idBasicAuth is Server::caddySupportsArgon2idBasicAuth().
func CaddySupportsArgon2idBasicAuth(server *models.Server) bool {
	return caddyVersionAtLeast(server, 2, 11)
}

func atoi(value string) int {
	result := 0
	for _, char := range value {
		result = result*10 + int(char-'0')
	}

	return result
}
