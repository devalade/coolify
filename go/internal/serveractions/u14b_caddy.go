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

// CaddySupportsLogAppend is Server::caddySupportsLogAppend(): the proxy runs
// caddy-docker-proxy 2.9 or later (Caddy 2.8+), and no saved change waits for a
// restart, which could still run the old image.
func CaddySupportsLogAppend(server *models.Server) bool {
	if hasPendingProxyConfiguration(server) {
		return false
	}
	matches := caddyDockerProxyImage.FindStringSubmatch(ConfiguredCaddyProxyImage(server))
	if matches == nil {
		return false
	}
	major, minor := atoi(matches[1]), atoi(matches[2])

	return major > 2 || (major == 2 && minor >= 9)
}

func atoi(value string) int {
	result := 0
	for _, char := range value {
		result = result*10 + int(char-'0')
	}

	return result
}
