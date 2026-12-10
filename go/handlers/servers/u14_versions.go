package servers

import (
	"context"
	"os"
	"regexp"
	"strconv"
	"strings"

	"go.laravel.com/config"

	"app/internal/versions"
	"app/models"
)

// u14TraefikImagePattern reads the image line of a proxy compose file, as the
// PHP page does for its version warning.
var u14TraefikImagePattern = regexp.MustCompile(`(?mi)^\s*image:\s*['"]?traefik:(v?\d+\.\d+(?:\.\d+)?|latest)['"]?\s*$`)

// u14CaddyImagePattern reads the caddy-docker-proxy image of a proxy compose
// file.
var u14CaddyImagePattern = regexp.MustCompile(`caddy-docker-proxy:(\d+)\.(\d+)`)

// u14TraefikVersion is Server::...->traefikVersionForWarning: the detected
// version, or the image of the stored configuration while the proxy is not
// running.
func u14TraefikVersion(server *models.Server) string {
	if server.DetectedTraefikVersion != nil && *server.DetectedTraefikVersion != "" {
		return *server.DetectedTraefikVersion
	}
	if u14ProxyStatus(server) != "running" || u14ProxyPendingRestart(server) != "" {
		return ""
	}
	matches := u14TraefikImagePattern.FindStringSubmatch(u14ProxyStoredConfiguration(server))
	if matches == nil {
		return ""
	}

	return matches[1]
}

// u14TraefikVersions reads the Traefik line map of the local versions copy.
func u14TraefikVersions(ctx context.Context) map[string]string {
	settings, err := models.InstanceSettingsFor(ctx)
	if err != nil {
		return nil
	}
	cfg := config.From(ctx)
	upstream, err := versions.ReadUpstream(cfg.App.BasePath + "/upstream.json")
	if err != nil {
		return nil
	}
	previous := ""
	if settings.PreviousUpdateChannel != nil {
		previous = *settings.PreviousUpdateChannel
	}
	snapshot, err := (versions.Config{
		CurrentVersion:         os.Getenv("COOLIFY_VERSION"),
		VersionsURL:            u14Env("VERSIONS_URL", u14Env("CDN_URL", "https://cdn.coollabs.io")+"/coolify/versions.json"),
		StableUpgradeScriptURL: u14Env("UPGRADE_SCRIPT_URL", u14Env("CDN_URL", "https://cdn.coollabs.io")+"/coolify/upgrade.sh"),
	}).Load(cfg.App.StoragePath("app", "versions.json"), versions.Settings{
		UpdateChannel:         settings.UpdateChannel,
		PreviousUpdateChannel: previous,
		HelperVersion:         settings.HelperVersion,
	}, upstream)
	if err != nil {
		return nil
	}

	return versions.TraefikVersions(snapshot)
}

// u14Env reads an environment value with the PHP env() default.
func u14Env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}

	return fallback
}

// u14LatestTraefikVersion is the newest patch of the branch of the current
// version, or the newest version when no branch matches.
func u14LatestTraefikVersion(ctx context.Context, current string) string {
	available := u14TraefikVersions(ctx)
	if len(available) == 0 {
		return ""
	}
	if current != "" && current != "latest" {
		if branch := u14VersionBranch(current); branch != "" {
			if version, ok := available["v"+branch]; ok {
				return u14WithV(version)
			}
		}
	}
	newest := ""
	for _, version := range available {
		if u14VersionCompare(version, newest) > 0 {
			newest = version
		}
	}
	if newest == "" {
		return ""
	}

	return u14WithV(newest)
}

// u14NewerTraefikBranch is the newest minor branch above the current one, and
// its latest patch.
func u14NewerTraefikBranch(ctx context.Context, server *models.Server, current string) (string, string) {
	if current == "" || current == "latest" {
		return "", ""
	}
	available := u14TraefikVersions(ctx)
	if len(available) == 0 {
		return "", ""
	}
	currentBranch := u14VersionBranch(current)
	if currentBranch == "" {
		return "", ""
	}
	configured := ""
	if matches := u14TraefikImagePattern.FindStringSubmatch(u14ProxyStoredConfiguration(server)); matches != nil {
		configured = u14VersionBranch(matches[1])
	}
	newest := ""
	for line := range available {
		branch := strings.TrimPrefix(line, "v")
		if u14VersionCompare(branch, currentBranch) <= 0 {
			continue
		}
		if configured != "" && u14VersionCompare(configured, branch) >= 0 {
			continue
		}
		if newest == "" || u14VersionCompare(branch, newest) > 0 {
			newest = branch
		}
	}
	if newest == "" {
		return "", ""
	}

	return "v" + newest, u14WithV(available["v"+newest])
}

// u14OutdatedCaddyImage reports the saved caddy-docker-proxy image when it is
// older than 2.9.
func u14OutdatedCaddyImage(server *models.Server) string {
	matches := u14CaddyImagePattern.FindStringSubmatch(u14ProxyStoredConfiguration(server))
	if matches == nil {
		return ""
	}
	major, _ := strconv.Atoi(matches[1])
	minor, _ := strconv.Atoi(matches[2])
	if major > 2 || (major == 2 && minor >= 9) {
		return ""
	}
	image := matches[0]

	return image
}

// u14VersionLess reports first < second for dotted versions.
func u14VersionLess(first, second string) bool {
	if first == "" || second == "" || first == "latest" || second == "latest" {
		return false
	}

	return u14VersionCompare(first, second) < 0
}

// u14VersionBranch is "3.6" for "3.6.2".
func u14VersionBranch(version string) string {
	matches := regexp.MustCompile(`^(v?)(\d+\.\d+)`).FindStringSubmatch(version)
	if matches == nil {
		return ""
	}

	return matches[2]
}

// u14WithV prefixes a version with v.
func u14WithV(version string) string {
	if version == "" {
		return ""
	}

	return "v" + strings.TrimPrefix(version, "v")
}

// u14VersionCompare compares dotted versions numerically.
func u14VersionCompare(first, second string) int {
	firstParts := strings.Split(strings.TrimPrefix(first, "v"), ".")
	secondParts := strings.Split(strings.TrimPrefix(second, "v"), ".")
	length := max(len(firstParts), len(secondParts))
	for index := 0; index < length; index++ {
		left, right := 0, 0
		if index < len(firstParts) {
			left, _ = strconv.Atoi(firstParts[index])
		}
		if index < len(secondParts) {
			right, _ = strconv.Atoi(secondParts[index])
		}
		if left != right {
			if left < right {
				return -1
			}

			return 1
		}
	}

	return 0
}
