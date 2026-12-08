package notifications

import (
	"fmt"

	"go.laravel.com/mail"
	"go.laravel.com/notification"

	"app/models"
)

// TraefikVersionOutdated tells a team that the Traefik proxy of one or more
// servers can be upgraded.
type TraefikVersionOutdated struct {
	servers []models.Server
	appURL  string
}

// NewTraefikVersionOutdated builds the notification for the servers whose proxy
// is outdated. Each server's TraefikOutdatedInfo holds the versions.
func NewTraefikVersionOutdated(servers []models.Server, appURL string) TraefikVersionOutdated {
	return TraefikVersionOutdated{servers: servers, appURL: appURL}
}

func (n TraefikVersionOutdated) Event() string { return "traefik_outdated" }

func (n TraefikVersionOutdated) Messages(recipient *Recipient) (notification.Messages, error) {
	return n07Messages(recipient, n.Event(), n), nil
}

func (n TraefikVersionOutdated) Mail() mail.Message {
	servers := make([]map[string]any, 0, len(n.servers))
	for i := range n.servers {
		server := &n.servers[i]
		servers = append(servers, map[string]any{
			"name":         server.Name,
			"uuid":         server.UUID,
			"url":          n07AbsoluteURL(n.appURL, "/server/"+server.UUID+"/proxy"),
			"outdatedInfo": n07OutdatedInfoValue(server),
		})
	}

	return mail.Message{
		Subject: fmt.Sprintf("Coolify: Traefik proxy outdated on %d server(s)", len(n.servers)),
		View:    "emails.traefik-version-outdated",
		Data: map[string]any{
			"servers": servers,
			"count":   len(n.servers),
		},
	}
}

func (n TraefikVersionOutdated) Discord() DiscordMessage {
	description := fmt.Sprintf("**%d server(s)** running outdated Traefik proxy. Update recommended for security and features.\n\n", len(n.servers))
	description += "**Affected servers:**\n"
	description += n.n07ServerLines(false, false)
	description += "\n⚠️ It is recommended to test before switching the production version."

	if n.n07HasUpgrades() {
		description += "\n\n📖 **For minor version upgrades**: Read the Traefik changelog before upgrading to understand breaking changes and new features."
	}

	return NewDiscordMessage(
		":warning: Coolify: Traefik proxy outdated",
		description,
		DiscordWarningColor(),
	)
}

func (n TraefikVersionOutdated) Telegram() TelegramMessage {
	message := fmt.Sprintf("⚠️ Coolify: Traefik proxy outdated on %d server(s)!\n\n", len(n.servers))
	message += "Update recommended for security and features.\n"
	message += "📊 Affected servers:\n"
	message += n.n07ServerLines(false, false)
	message += "\n⚠️ It is recommended to test before switching the production version."

	if n.n07HasUpgrades() {
		message += "\n\n📖 For minor version upgrades: Read the Traefik changelog before upgrading to understand breaking changes and new features."
	}

	return TelegramMessage{Message: message, Buttons: []TelegramButton{}}
}

func (n TraefikVersionOutdated) Pushover() PushoverMessage {
	message := fmt.Sprintf("Traefik proxy outdated on %d server(s)!\n", len(n.servers))
	message += "Affected servers:\n"
	message += n.n07ServerLines(false, true)
	message += "\nIt is recommended to test before switching the production version."

	if n.n07HasUpgrades() {
		message += "\n\nFor minor version upgrades: Read the Traefik changelog before upgrading."
	}

	return PushoverMessage{Title: "Traefik proxy outdated", Level: "warning", Message: message}
}

func (n TraefikVersionOutdated) Slack() SlackMessage {
	description := fmt.Sprintf("Traefik proxy outdated on %d server(s)!\n", len(n.servers))
	description += "*Affected servers:*\n"
	description += n.n07ServerLines(true, false)
	description += "\n:warning: It is recommended to test before switching the production version."

	if n.n07HasUpgrades() {
		description += "\n\n:book: For minor version upgrades: Read the Traefik changelog before upgrading to understand breaking changes and new features."
	}

	return SlackMessage{
		Title:       "Coolify: Traefik proxy outdated",
		Description: description,
		Color:       SlackWarningColor(),
	}
}

func (n TraefikVersionOutdated) Webhook() WebhookPayload {
	servers := make([]map[string]any, 0, len(n.servers))
	for i := range n.servers {
		server := &n.servers[i]
		info := n07OutdatedInfo(server)

		entry := map[string]any{
			"name":            server.Name,
			"uuid":            server.UUID,
			"current_version": n07MapString(info, "current", "unknown"),
			"latest_version":  n07MapString(info, "latest", "unknown"),
			"update_type":     n07MapString(info, "type", "patch_update"),
		}
		if entry["update_type"] == "minor_upgrade" && n07MapHas(info, "upgrade_target") {
			entry["upgrade_target"] = info["upgrade_target"]
		}
		if n07MapHas(info, "newer_branch_target") {
			entry["newer_branch_target"] = info["newer_branch_target"]
			entry["newer_branch_latest"] = info["newer_branch_latest"]
		}

		servers = append(servers, entry)
	}

	return WebhookPayload{
		"success":                false,
		"message":                "Traefik proxy outdated",
		"event":                  "traefik_version_outdated",
		"affected_servers_count": len(n.servers),
		"servers":                servers,
	}
}

// n07HasUpgrades reports whether any server has a minor upgrade or a newer
// branch to move to.
func (n TraefikVersionOutdated) n07HasUpgrades() bool {
	for i := range n.servers {
		info := n07OutdatedInfo(&n.servers[i])
		if n07MapString(info, "type", "patch_update") == "minor_upgrade" || n07MapHas(info, "newer_branch_target") {
			return true
		}
	}

	return false
}

// n07ServerLines is one line per server, with its current version, the version
// to upgrade to, and the newer branch when one exists. quoted wraps the name in
// code ticks for Slack, compact shortens the newer branch line for Pushover.
func (n TraefikVersionOutdated) n07ServerLines(quoted, compact bool) string {
	var text string

	for i := range n.servers {
		server := &n.servers[i]
		info := n07OutdatedInfo(server)
		current := n07FormatVersion(n07MapString(info, "current", "unknown"))
		latest := n07FormatVersion(n07MapString(info, "latest", "unknown"))
		target := n07UpgradeTarget(info)
		isPatch := n07MapString(info, "type", "patch_update") == "patch_update"
		hasNewerBranch := n07MapHas(info, "newer_branch_target")

		name := server.Name
		if quoted {
			name = "`" + name + "`"
		}

		switch {
		case isPatch && hasNewerBranch:
			text += fmt.Sprintf("• %s: %s → %s (patch update available)\n", name, current, target)
			newerBranchTarget := info["newer_branch_target"]
			newerBranchLatest := n07FormatVersion(n07MapString(info, "newer_branch_latest", "unknown"))
			if compact {
				text += fmt.Sprintf("  Also: %v (latest: %s) - new minor version\n", newerBranchTarget, newerBranchLatest)
			} else {
				text += fmt.Sprintf("  ↳ Also available: %v (latest patch: %s) - new minor version\n", newerBranchTarget, newerBranchLatest)
			}
		case isPatch:
			text += fmt.Sprintf("• %s: %s → %s (patch update available)\n", name, current, target)
		default:
			text += fmt.Sprintf("• %s: %s (latest patch: %s) → %s (new minor version available)\n", name, current, latest, target)
		}
	}

	return text
}

// n07OutdatedInfo reads the Traefik version information of a server.
func n07OutdatedInfo(server *models.Server) map[string]any {
	if server.TraefikOutdatedInfo == nil {
		return map[string]any{}
	}

	return server.TraefikOutdatedInfo.V
}

// n07OutdatedInfoValue renders the version information for a mail view, where
// PHP's empty array stays [].
func n07OutdatedInfoValue(server *models.Server) any {
	info := n07OutdatedInfo(server)
	if len(info) == 0 {
		return []any{}
	}

	return info
}

// n07FormatVersion adds the v prefix the notification shows on every version.
func n07FormatVersion(version string) string {
	if len(version) > 0 && version[0] == 'v' {
		return version
	}

	return "v" + version
}

// n07UpgradeTarget is the version the server can move to: the next minor for a
// minor upgrade, otherwise the latest patch.
func n07UpgradeTarget(info map[string]any) string {
	if n07MapString(info, "type", "patch_update") == "minor_upgrade" && n07MapHas(info, "upgrade_target") {
		return n07FormatVersion(n07MapString(info, "upgrade_target", "unknown"))
	}

	return n07FormatVersion(n07MapString(info, "latest", "unknown"))
}
