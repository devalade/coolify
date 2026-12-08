package proxy

import (
	"errors"
	"fmt"
	"regexp"
)

// ProxyErrorPageMaxBytes is the largest HTML page Coolify sends to the proxy in
// one shell command.
const ProxyErrorPageMaxBytes = 1048576

var (
	traefikVersionOutput = regexp.MustCompile(`Version:\s+(\d+\.\d+\.\d+)`)
	traefikImageVersion  = regexp.MustCompile(`(?i)traefik:(v?\d+\.\d+(?:\.\d+)?|latest)`)
)

// TraefikVersionFromVersionOutput reads the exact version from
// `docker exec coolify-proxy traefik version`.
func TraefikVersionFromVersionOutput(output string) *string {
	matches := traefikVersionOutput.FindStringSubmatch(output)
	if matches == nil {
		return nil
	}

	return &matches[1]
}

// TraefikVersionFromImage reads the version tag of a Traefik image name, such as
// traefik:v3.6, traefik:3.6.0, or traefik:latest.
func TraefikVersionFromImage(image string) *string {
	matches := traefikImageVersion.FindStringSubmatch(image)
	if matches == nil {
		return nil
	}

	return &matches[1]
}

// ValidateProxyPageSize rejects an HTML page that is larger than Coolify sends
// to the proxy in one shell command.
func ValidateProxyPageSize(name string, page string) error {
	if len(page) > ProxyErrorPageMaxBytes {
		return fmt.Errorf("The %s must not be larger than %d KB.", name, ProxyErrorPageMaxBytes/1024)
	}

	return nil
}

// ErrUnsupportedProxyType is returned when a proxy configuration is generated
// for a server without Traefik or Caddy.
var ErrUnsupportedProxyType = errors.New("generate the proxy configuration of an unsupported proxy type")
