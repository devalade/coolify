package notifications

import (
	"fmt"

	"go.laravel.com/mail"
	"go.laravel.com/notification"

	"app/models"
)

// PatchData is what the server patch check found: the package updates, how many
// of them are security updates, and whether the server needs a reboot. An empty
// Error means the check succeeded; an empty OSID or PackageManager reads as
// "unknown", as the PHP notification falls back to.
type PatchData struct {
	Error           string
	TotalUpdates    int
	SecurityUpdates *int
	Updates         []map[string]any
	RebootRequired  *bool
	OSID            string
	PackageManager  string
}

// ServerPatchCheck tells a team that a server has package updates waiting, or
// that the check itself failed.
type ServerPatchCheck struct {
	n07ServerMessage
	data PatchData
}

// NewServerPatchCheck builds the notification for a patch check result.
func NewServerPatchCheck(server *models.Server, data PatchData, appURL string) ServerPatchCheck {
	return ServerPatchCheck{n07ServerMessage{server: server, appURL: appURL}, data}
}

func (n ServerPatchCheck) Event() string { return "server_patch" }

func (n ServerPatchCheck) Messages(recipient *Recipient) (notification.Messages, error) {
	return n07Messages(recipient, n.Event(), n), nil
}

func (n ServerPatchCheck) Mail() mail.Message {
	if n.data.Error != "" {
		return mail.Message{
			Subject: fmt.Sprintf("Coolify: [ERROR] Failed to check patches on %s", n.server.Name),
			View:    "emails.server-patches-error",
			Data: map[string]any{
				"name":            n.server.Name,
				"error":           n.data.Error,
				"osId":            n.data.n07OSID(),
				"package_manager": n.data.n07PackageManager(),
				"server_url":      n.n07PatchURL(),
			},
		}
	}

	securitySuffix := ""
	if n.data.SecurityUpdates != nil {
		securitySuffix = fmt.Sprintf(" (%d security)", *n.data.SecurityUpdates)
	}

	return mail.Message{
		Subject: fmt.Sprintf("Coolify: [ACTION REQUIRED] %d server patches available on %s%s", n.data.TotalUpdates, n.server.Name, securitySuffix),
		View:    "emails.server-patches",
		Data: map[string]any{
			"name":                            n.server.Name,
			"total_updates":                   n.data.TotalUpdates,
			"updates":                         n.data.n07Updates(),
			"security_updates":                n07OptionalInt(n.data.SecurityUpdates),
			"automatic_security_updates_time": n07OptionalString(n.n07AutomaticSecurityUpdatesTime()),
			"reboot_required":                 n07OptionalBool(n.data.RebootRequired),
			"osId":                            n.data.n07OSID(),
			"package_manager":                 n.data.n07PackageManager(),
			"server_url":                      n.n07PatchURL(),
		},
	}
}

func (n ServerPatchCheck) Discord() DiscordMessage {
	if n.data.Error != "" {
		description := fmt.Sprintf("**Failed to check for updates** on server %s\n\n", n.server.Name)
		description += "**Error Details:**\n"
		description += "• OS: " + n07Ucfirst(n.data.n07OSID()) + "\n"
		description += fmt.Sprintf("• Package Manager: %s\n", n.data.n07PackageManager())
		description += fmt.Sprintf("• Error: %s\n\n", n.data.Error)
		description += "[Manage Server](" + n.n07PatchURL() + ")"

		return NewDiscordMessage(
			":x: Coolify: [ERROR] Failed to check patches on "+n.server.Name,
			description,
			DiscordErrorColor(),
		)
	}

	description := fmt.Sprintf("**%d package updates** available for server %s\n\n", n.data.TotalUpdates, n.server.Name)
	description += "**Summary:**\n"
	description += "• OS: " + n07Ucfirst(n.data.n07OSID()) + "\n"
	description += fmt.Sprintf("• Package Manager: %s\n", n.data.n07PackageManager())
	description += fmt.Sprintf("• Total Updates: %d\n", n.data.TotalUpdates) + n.n07UpdateBreakdown() + "\n"

	if updates := n.data.n07Updates(); len(updates) > 0 {
		description += "**Sample Updates:**\n"
		description += n07SampleUpdates(updates, 5, false)

		if critical := n.data.n07CriticalPackages(); len(critical) > 0 {
			description += fmt.Sprintf("\n **Critical packages detected** (%d packages may require restarts)", len(critical))
		}
		description += "\n [Manage Server Patches](" + n.n07PatchURL() + ")"
	}

	return NewDiscordMessage(
		":warning: Coolify: [ACTION REQUIRED] Server patches available on "+n.server.Name,
		description,
		DiscordErrorColor(),
	)
}

func (n ServerPatchCheck) Telegram() TelegramMessage {
	if n.data.Error != "" {
		message := fmt.Sprintf("❌ Coolify: [ERROR] Failed to check patches on %s!\n\n", n.server.Name)
		message += "📊 Error Details:\n"
		message += "• OS: " + n07Ucfirst(n.data.n07OSID()) + "\n"
		message += fmt.Sprintf("• Package Manager: %s\n", n.data.n07PackageManager())
		message += fmt.Sprintf("• Error: %s\n\n", n.data.Error)

		return TelegramMessage{
			Message: message,
			Buttons: []TelegramButton{{Text: "Manage Server", URL: n.n07PatchURL()}},
		}
	}

	message := fmt.Sprintf("🔧 Coolify: [ACTION REQUIRED] %d server patches available on %s!\n\n", n.data.TotalUpdates, n.server.Name)
	message += "📊 Summary:\n"
	message += "• OS: " + n07Ucfirst(n.data.n07OSID()) + "\n"
	message += fmt.Sprintf("• Package Manager: %s\n", n.data.n07PackageManager())
	message += fmt.Sprintf("• Total Updates: %d\n", n.data.TotalUpdates) + n.n07UpdateBreakdown() + "\n"

	if updates := n.data.n07Updates(); len(updates) > 0 {
		message += "📦 Sample Updates:\n"
		message += n07SampleUpdates(updates, 5, false)

		if critical := n.data.n07CriticalPackages(); len(critical) > 0 {
			message += fmt.Sprintf("\n⚠️ Critical packages detected: %d packages may require restarts\n", len(critical))
			message += n07CriticalUpdates(critical, 3, false)
		}
	}

	return TelegramMessage{
		Message: message,
		Buttons: []TelegramButton{{Text: "Manage Server Patches", URL: n.n07PatchURL()}},
	}
}

func (n ServerPatchCheck) Pushover() PushoverMessage {
	if n.data.Error != "" {
		message := fmt.Sprintf("[ERROR] Failed to check patches on %s!\n\n", n.server.Name)
		message += "Error Details:\n"
		message += "• OS: " + n07Ucfirst(n.data.n07OSID()) + "\n"
		message += fmt.Sprintf("• Package Manager: %s\n", n.data.n07PackageManager())
		message += fmt.Sprintf("• Error: %s\n\n", n.data.Error)

		return PushoverMessage{
			Title:   "Server patch check failed",
			Level:   "error",
			Message: message,
			Buttons: []PushoverButton{{Text: "Manage Server", URL: n.n07PatchURL()}},
		}
	}

	message := fmt.Sprintf("[ACTION REQUIRED] %d server patches available on %s!\n\n", n.data.TotalUpdates, n.server.Name)
	message += "Summary:\n"
	message += "• OS: " + n07Ucfirst(n.data.n07OSID()) + "\n"
	message += fmt.Sprintf("• Package Manager: %s\n", n.data.n07PackageManager())
	message += fmt.Sprintf("• Total Updates: %d\n", n.data.TotalUpdates) + n.n07UpdateBreakdown() + "\n"

	if updates := n.data.n07Updates(); len(updates) > 0 {
		message += "Sample Updates:\n"
		message += n07SampleUpdates(updates, 3, false)

		if critical := n.data.n07CriticalPackages(); len(critical) > 0 {
			message += fmt.Sprintf("\nCritical packages detected: %d may require restarts", len(critical))
		}
	}

	return PushoverMessage{
		Title:   "Server patches available",
		Level:   "error",
		Message: message,
		Buttons: []PushoverButton{{Text: "Manage Server Patches", URL: n.n07PatchURL()}},
	}
}

func (n ServerPatchCheck) Slack() SlackMessage {
	if n.data.Error != "" {
		description := fmt.Sprintf("Failed to check patches on '%s'!\n\n", n.server.Name)
		description += "*Error Details:*\n"
		description += "• OS: " + n07Ucfirst(n.data.n07OSID()) + "\n"
		description += fmt.Sprintf("• Package Manager: %s\n", n.data.n07PackageManager())
		description += fmt.Sprintf("• Error: `%s`\n\n", n.data.Error)
		description += "\n:link: <" + n.n07PatchURL() + "|Manage Server>"

		return SlackMessage{
			Title:       "Coolify: [ERROR] Server patch check failed",
			Description: description,
			Color:       SlackErrorColor(),
		}
	}

	description := fmt.Sprintf("%d server patches available on '%s'!\n\n", n.data.TotalUpdates, n.server.Name)
	description += "*Summary:*\n"
	description += "• OS: " + n07Ucfirst(n.data.n07OSID()) + "\n"
	description += fmt.Sprintf("• Package Manager: %s\n", n.data.n07PackageManager())
	description += fmt.Sprintf("• Total Updates: %d\n", n.data.TotalUpdates) + n.n07UpdateBreakdown() + "\n"

	if updates := n.data.n07Updates(); len(updates) > 0 {
		description += "*Sample Updates:*\n"
		description += n07SampleUpdates(updates, 5, true)

		if critical := n.data.n07CriticalPackages(); len(critical) > 0 {
			description += fmt.Sprintf("\n:warning: *Critical packages detected:* %d packages may require restarts\n", len(critical))
			description += n07CriticalUpdates(critical, 3, true)
		}
	}

	description += "\n:link: <" + n.n07PatchURL() + "|Manage Server Patches>"

	return SlackMessage{
		Title:       "Coolify: [ACTION REQUIRED] Server patches available",
		Description: description,
		Color:       SlackErrorColor(),
	}
}

func (n ServerPatchCheck) Webhook() WebhookPayload {
	if n.data.Error != "" {
		return WebhookPayload{
			"success":         false,
			"message":         "Failed to check patches",
			"event":           "server_patch_check_error",
			"server_name":     n.server.Name,
			"server_uuid":     n.server.UUID,
			"os_id":           n.data.n07OSID(),
			"package_manager": n.data.n07PackageManager(),
			"error":           n.data.Error,
			"url":             n.n07PatchURL(),
		}
	}

	return WebhookPayload{
		"success":                    false,
		"message":                    "Server patches available",
		"event":                      "server_patch_check",
		"server_name":                n.server.Name,
		"server_uuid":                n.server.UUID,
		"total_updates":              n.data.TotalUpdates,
		"os_id":                      n.data.n07OSID(),
		"package_manager":            n.data.n07PackageManager(),
		"updates":                    n.data.n07Updates(),
		"critical_packages_count":    len(n.data.n07CriticalPackages()),
		"security_updates":           n07OptionalInt(n.data.SecurityUpdates),
		"automatic_security_updates": n.n07AutomaticSecurityUpdatesTime() != nil,
		"reboot_required":            n07OptionalBool(n.data.RebootRequired),
		"url":                        n.n07PatchURL(),
	}
}

func (n ServerPatchCheck) n07PatchURL() string {
	return n.n07ServerURL("/security/patches")
}

// n07AutomaticSecurityUpdatesTime is the daily time of the automatic security
// updates, or nil when they are off or not supported on the server.
func (n ServerPatchCheck) n07AutomaticSecurityUpdatesTime() *string {
	settings := n.server.Settings
	if settings == nil || !settings.IsAutoSecurityUpdatesEnabled || !n07AutomaticSecurityUpdatesSupported(n.data.n07PackageManager()) {
		return nil
	}

	value := settings.AutoSecurityUpdatesTime

	return &value
}

// n07UpdateBreakdown is the security and other update lines, with what the
// automatic security updates install, or the empty string without a count.
func (n ServerPatchCheck) n07UpdateBreakdown() string {
	if n.data.SecurityUpdates == nil {
		return ""
	}

	otherUpdates := max(0, n.data.TotalUpdates-*n.data.SecurityUpdates)
	lines := fmt.Sprintf("• Security Updates: %d\n• Other Updates: %d\n", *n.data.SecurityUpdates, otherUpdates)
	if time := n.n07AutomaticSecurityUpdatesTime(); time != nil {
		lines += fmt.Sprintf("• Automatic security updates are configured to install security updates every day at %s (server time). Other updates are not installed automatically.\n", *time)
	}

	return lines
}

// n07CriticalPackages are the updates that can restart Docker or core services,
// or need a reboot.
func (p PatchData) n07CriticalPackages() []map[string]any {
	critical := make([]map[string]any, 0, len(p.Updates))
	for _, update := range p.Updates {
		if n07Filled(update["risk"]) {
			critical = append(critical, update)
		}
	}

	return critical
}

func (p PatchData) n07OSID() string {
	if p.OSID == "" {
		return "unknown"
	}

	return p.OSID
}

func (p PatchData) n07PackageManager() string {
	if p.PackageManager == "" {
		return "unknown"
	}

	return p.PackageManager
}

func (p PatchData) n07Updates() []map[string]any {
	if p.Updates == nil {
		return []map[string]any{}
	}

	return p.Updates
}

// n07AutomaticSecurityUpdatesSupported reports whether Coolify can configure the
// automatic security updates of the package manager.
func n07AutomaticSecurityUpdatesSupported(packageManager string) bool {
	return packageManager == "apt" || packageManager == "dnf"
}

// n07UpdateLine is one sample update, optionally with the package in code ticks.
func n07UpdateLine(update map[string]any, quoted bool) string {
	pkg := n07MapString(update, "package", "")
	if quoted {
		pkg = "`" + pkg + "`"
	}

	return fmt.Sprintf("• %s: %s → %s\n", pkg, n07MapString(update, "current_version", ""), n07MapString(update, "new_version", ""))
}

// n07SampleUpdates lists the first limit updates and how many more there are.
func n07SampleUpdates(updates []map[string]any, limit int, quoted bool) string {
	var text string
	for i, update := range updates {
		if i == limit {
			break
		}
		text += n07UpdateLine(update, quoted)
	}
	if len(updates) > limit {
		text += fmt.Sprintf("• ... and %d more packages\n", len(updates)-limit)
	}

	return text
}

// n07CriticalUpdates lists the first limit critical updates and how many more
// there are.
func n07CriticalUpdates(updates []map[string]any, limit int, quoted bool) string {
	var text string
	for i, update := range updates {
		if i == limit {
			break
		}
		text += n07UpdateLine(update, quoted)
	}
	if len(updates) > limit {
		text += fmt.Sprintf("• ... and %d more critical packages\n", len(updates)-limit)
	}

	return text
}

// n07OptionalInt renders a nullable count as JSON does.
func n07OptionalInt(value *int) any {
	if value == nil {
		return nil
	}

	return *value
}

// n07OptionalBool renders a nullable flag as JSON does.
func n07OptionalBool(value *bool) any {
	if value == nil {
		return nil
	}

	return *value
}

// n07OptionalString renders a nullable string as JSON does.
func n07OptionalString(value *string) any {
	if value == nil {
		return nil
	}

	return *value
}
