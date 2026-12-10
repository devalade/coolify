package servertransfer

import (
	"net/url"
	"strings"
)

// e20gInsideContainer is a variable so a test can prove the rewrite without
// running in a container.
var e20gInsideContainer = e20dInsideContainer

// e20gRewriteLoopbackHost replaces a loopback host with host.docker.internal
// when this process runs in a container, as ServerTransferMigrator::
// normalizeTargetUrl does. The port is read before the host is replaced,
// because the port of a URL comes from its host.
func e20gRewriteLoopbackHost(rawURL string, insideContainer bool) (string, bool) {
	if !insideContainer {
		return rawURL, false
	}
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return rawURL, false
	}
	switch strings.ToLower(parsed.Hostname()) {
	case "localhost", "127.0.0.1":
		port := parsed.Port()
		parsed.Host = "host.docker.internal"
		if port != "" {
			parsed.Host += ":" + port
		}

		return parsed.String(), true
	}

	return rawURL, false
}
