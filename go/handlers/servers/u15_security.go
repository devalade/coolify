package servers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/queue"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/internal/imagescan"
	"app/internal/serveractions"
	"app/internal/serverchecks"
	"app/internal/ssh"
	"app/jobs"
	"app/models"
)

// U15's security screens: the host key and terminal access of
// App\Livewire\Server\Security\Index, the patching page of Patches, and the
// host vulnerabilities of HostVulnerabilities.

// U15SecurityProps is the security overview page.
type U15SecurityProps struct {
	Server    U13ServerSummary `json:"server"`
	HostKey   U15HostKeyView   `json:"hostKey"`
	Terminal  U15TerminalView  `json:"terminal"`
	CanManage bool             `json:"canManage"`
}

// U15HostKeyView is the SSH host key card.
type U15HostKeyView struct {
	Mode         string   `json:"mode"`
	InstanceMode string   `json:"instanceMode"`
	Fingerprints []string `json:"fingerprints"`
	Pending      []string `json:"pending"`
	PendingHash  string   `json:"pendingHash"`
	Disabled     bool     `json:"disabled"`
	Source       string   `json:"source"`
	TrustedAt    string   `json:"trustedAt"`
}

// U15TerminalView is the terminal access card.
type U15TerminalView struct {
	Enabled bool `json:"enabled"`
}

// U15SecurityIndex answers GET /server/{server_uuid}/security.
func U15SecurityIndex(r *web.Request) *web.Response {
	teamID, ok := u13TeamID(r)
	if !ok {
		return web.RedirectRoute("dashboard")
	}
	server, failure := u13RequireServer(r, teamID)
	if failure != nil {
		return failure
	}
	if failure := u15RequireSecurity(r, server); failure != nil {
		return failure
	}
	settings, err := u15Settings(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	// A page of the server's security is a settings page of the server.
	canManage, err := u15CanManage(r, server)
	if err != nil {
		return web.Fail(err)
	}

	return inertia.Render("Server/Security", inertia.Props{
		"server":    u13Summary(server),
		"hostKey":   u15HostKeyViewOf(r.Context(), server, settings),
		"terminal":  U15TerminalView{Enabled: settings.IsTerminalEnabled},
		"canManage": canManage,
	})
}

// u15HostKeyViewOf builds the host key card.
func u15HostKeyViewOf(ctx context.Context, server *models.Server, settings *models.ServerSetting) U15HostKeyView {
	view := U15HostKeyView{
		Mode:         u15HostKeyMode(ctx, server),
		InstanceMode: u15InstanceHostKeyMode(),
		Fingerprints: models.SSHHostKeyFingerprints(settings.SSHHostKey),
		Pending:      models.SSHHostKeyFingerprints(settings.SSHHostKeyPending),
		Disabled:     settings.IsSSHHostKeyCheckDisabled,
		Source:       u15String(settings.SSHHostKeySource),
	}
	if view.Fingerprints == nil {
		view.Fingerprints = []string{}
	}
	if view.Pending == nil {
		view.Pending = []string{}
	}
	if settings.SSHHostKeyPending != nil {
		view.PendingHash = u15Hash(*settings.SSHHostKeyPending)
	}
	if settings.SSHHostKeyTrustedAt != nil {
		view.TrustedAt = settings.SSHHostKeyTrustedAt.UTC().Format(time.RFC3339)
	}

	return view
}

// U15TrustKeyRequest is the "trust the new key" form.
type U15TrustKeyRequest struct {
	PendingKeyHash string  `json:"pendingKeyHash"`
	Password       *string `json:"password"`
}

func (f *U15TrustKeyRequest) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.PendingKeyHash, rule.Required))
}

// U15ResetKeyRequest is the "reset the host key" form.
type U15ResetKeyRequest struct {
	Password *string `json:"password"`
}

// U15HostKeyCheckRequest is the enable or disable form.
type U15HostKeyCheckRequest struct {
	Disabled bool    `json:"disabled"`
	Password *string `json:"password"`
}

// U15HostKeyModeRequest is the dropdown of the check mode.
type U15HostKeyModeRequest struct {
	Mode string `json:"mode"`
}

// U15HostKeyTrust answers POST /server/{server_uuid}/security/host-key/trust.
func U15HostKeyTrust(r *web.Request) *web.Response {
	form, err := r.Validate[U15TrustKeyRequest]()
	if err != nil {
		return web.Fail(err)
	}

	return u15ChangeHostKey(r, "trusted", u15String(form.Password), func(settings *models.ServerSetting) error {
		if u15String(settings.SSHHostKeyPending) == "" {
			return fmt.Errorf("There is no new host key to trust.")
		}
		if u15Hash(u15String(settings.SSHHostKeyPending)) != form.PendingKeyHash {
			return fmt.Errorf("The server sent another new host key. Reload the page and compare the key again.")
		}
		now := time.Now()
		settings.SSHHostKey = settings.SSHHostKeyPending
		source := "manual"
		settings.SSHHostKeySource = &source
		settings.SSHHostKeyTrustedAt = &now
		settings.SSHHostKeyPending = nil

		return nil
	}, true)
}

// U15HostKeyReset answers POST /server/{server_uuid}/security/host-key/reset.
func U15HostKeyReset(r *web.Request) *web.Response {
	form, err := r.Validate[U15ResetKeyRequest]()
	if err != nil {
		return web.Fail(err)
	}

	return u15ChangeHostKey(r, "reset", u15String(form.Password), func(settings *models.ServerSetting) error {
		settings.SSHHostKey = nil
		settings.SSHHostKeySource = nil
		settings.SSHHostKeyTrustedAt = nil
		settings.SSHHostKeyPending = nil

		return nil
	}, true)
}

// U15HostKeyCheck answers POST /server/{server_uuid}/security/host-key/check.
func U15HostKeyCheck(r *web.Request) *web.Response {
	form, err := r.Validate[U15HostKeyCheckRequest]()
	if err != nil {
		return web.Fail(err)
	}
	action := "check_enabled"
	if form.Disabled {
		action = "check_disabled"
	}

	return u15ChangeHostKey(r, action, u15String(form.Password), func(settings *models.ServerSetting) error {
		settings.IsSSHHostKeyCheckDisabled = form.Disabled
		if form.Disabled {
			settings.IsSSHHostKeyCheckEnforced = false
		}

		return nil
	}, true)
}

// U15HostKeyMode answers POST /server/{server_uuid}/security/host-key/mode.
// The dropdown saves at once, without a password: warn still reports a changed
// key.
func U15HostKeyMode(r *web.Request) *web.Response {
	form, err := r.Validate[U15HostKeyModeRequest]()
	if err != nil {
		return web.Fail(err)
	}
	if form.Mode != "warn" && form.Mode != "enforce" {
		return web.Invalid("mode", "Choose warn or enforce.")
	}
	enforced := form.Mode == "enforce"
	action := "check_not_enforced"
	if enforced {
		action = "check_enforced"
	}

	return u15ChangeHostKey(r, action, "", func(settings *models.ServerSetting) error {
		if settings.IsSSHHostKeyCheckDisabled {
			return fmt.Errorf("The host key check is disabled for this server. Reload the page and enable the check first.")
		}
		settings.IsSSHHostKeyCheckEnforced = enforced

		return nil
	}, false)
}

// u15ChangeHostKey applies one host key change, audits it, and queues the
// connection check that the page polls.
func u15ChangeHostKey(r *web.Request, action, password string, change func(*models.ServerSetting) error, confirmPassword bool) *web.Response {
	teamID, ok := u13TeamID(r)
	if !ok {
		return web.RedirectRoute("dashboard")
	}
	server, failure := u13RequireServer(r, teamID)
	if failure != nil {
		return failure
	}
	if failure := u15RequireUpdate(r, server); failure != nil {
		return failure
	}
	if server.IsTransferredAway() {
		return web.Invalid("server", "This server was transferred to another Coolify instance.")
	}
	if confirmPassword {
		confirmed, err := u15PasswordConfirmed(r, password)
		if err != nil {
			return web.Fail(err)
		}
		if !confirmed {
			return web.Invalid("password", "The provided password is incorrect.")
		}
	}

	settings, err := u15Settings(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	previous := models.SSHHostKeyFingerprints(settings.SSHHostKey)
	before := *settings
	if err := change(settings); err != nil {
		return web.Invalid("hostKey", err.Error())
	}
	if err := a04ApplySettings(r.Context(), &before, u15HostKeyValues(settings)); err != nil {
		return web.Fail(fmt.Errorf("save the host key of server %d: %w", server.ID, err))
	}

	u15Audit(r, server, "ui.server.ssh_host_key."+action, map[string]any{
		"previous_fingerprints": previous,
		"fingerprints":          models.SSHHostKeyFingerprints(settings.SSHHostKey),
	}, "")
	if _, err := queue.Dispatch(r, jobs.ServerConnectionCheck{Server: *server}); err != nil {
		return web.Fail(fmt.Errorf("queue the connection check of server %d: %w", server.ID, err))
	}

	u13FlashToast(r, "success", "The host key settings were saved. Coolify now checks the connection again.")

	return web.Back()
}

// u15HostKeyValues is the subset of the settings row that a host key change
// writes. The pending key is written as NULL, so it is always in the map.
func u15HostKeyValues(settings *models.ServerSetting) map[string]any {
	return map[string]any{
		"ssh_host_key":                   settings.SSHHostKey,
		"ssh_host_key_source":            settings.SSHHostKeySource,
		"ssh_host_key_trusted_at":        settings.SSHHostKeyTrustedAt,
		"ssh_host_key_pending":           settings.SSHHostKeyPending,
		"is_ssh_host_key_check_disabled": settings.IsSSHHostKeyCheckDisabled,
		"is_ssh_host_key_check_enforced": settings.IsSSHHostKeyCheckEnforced,
	}
}

// U15TerminalRequest is the terminal access form.
type U15TerminalRequest struct {
	Password *string `json:"password"`
}

// U15TerminalToggle answers POST /server/{server_uuid}/security/terminal.
func U15TerminalToggle(r *web.Request) *web.Response {
	form, err := r.Validate[U15TerminalRequest]()
	if err != nil {
		return web.Fail(err)
	}
	teamID, ok := u13TeamID(r)
	if !ok {
		return web.RedirectRoute("dashboard")
	}
	server, failure := u13RequireServer(r, teamID)
	if failure != nil {
		return failure
	}
	if failure := u15RequireUpdate(r, server); failure != nil {
		return failure
	}
	confirmed, err := u15PasswordConfirmed(r, u15String(form.Password))
	if err != nil {
		return web.Fail(err)
	}
	if !confirmed {
		return web.Invalid("password", "The provided password is incorrect.")
	}

	settings, err := u15Settings(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	before := *settings
	settings.IsTerminalEnabled = !settings.IsTerminalEnabled
	if err := a04ApplySettings(r.Context(), &before, map[string]any{"is_terminal_enabled": settings.IsTerminalEnabled}); err != nil {
		return web.Fail(fmt.Errorf("save the terminal access of server %d: %w", server.ID, err))
	}
	status := "disabled"
	if settings.IsTerminalEnabled {
		status = "enabled"
	}
	u13FlashToast(r, "success", "Terminal access has been "+status+".")

	return web.Back()
}

// U15PatchesProps is the patching page.
type U15PatchesProps struct {
	Server    U13ServerSummary `json:"server"`
	Result    map[string]any   `json:"result"`
	Error     string           `json:"error"`
	Checking  bool             `json:"checking"`
	Settings  U15PatchSettings `json:"settings"`
	CanManage bool             `json:"canManage"`
}

// U15PatchSettings is the schedule of the checks and of the automatic updates.
type U15PatchSettings struct {
	Frequency   string `json:"frequency"`
	AutoEnabled bool   `json:"autoEnabled"`
	AutoTime    string `json:"autoTime"`
}

// U15PatchesPage answers GET /server/{server_uuid}/security/patches.
func U15PatchesPage(r *web.Request) *web.Response {
	teamID, ok := u13TeamID(r)
	if !ok {
		return web.RedirectRoute("dashboard")
	}
	server, failure := u13RequireServer(r, teamID)
	if failure != nil {
		return failure
	}
	if failure := u15RequireSecurity(r, server); failure != nil {
		return failure
	}
	settings, err := u15Settings(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	canManage, err := u15CanManage(r, server)
	if err != nil {
		return web.Fail(err)
	}
	checking, err := cache.Has(r.Context(), jobs.E16ServerPatchCheckRunningKey(server.UUID))
	if err != nil {
		return web.Fail(err)
	}
	autoTime := settings.AutoSecurityUpdatesTime
	if autoTime == "" {
		autoTime = "03:00"
	}

	return inertia.Render("Server/SecurityPatches", inertia.Props{
		"server":   u13Summary(server),
		"result":   u15PatchResult(settings),
		"error":    u15String(settings.PatchCheckError),
		"checking": checking,
		"settings": U15PatchSettings{
			Frequency:   u15String(settings.PatchCheckFrequency),
			AutoEnabled: settings.IsAutoSecurityUpdatesEnabled,
			AutoTime:    autoTime,
		},
		"canManage": canManage,
	})
}

// U15PatchSettingsRequest is the settings form of the patching page.
type U15PatchSettingsRequest struct {
	Frequency string `json:"frequency"`
	AutoTime  string `json:"autoTime"`
}

// U15PatchCheckRequest asks for a check.
type U15PatchCheckRequest struct{}

// U15PatchAutoRequest turns automatic security updates on or off.
type U15PatchAutoRequest struct {
	Enabled  bool   `json:"enabled"`
	AutoTime string `json:"autoTime"`
}

// U15PatchUpdateRequest updates one package or all of them.
type U15PatchUpdateRequest struct {
	All      bool     `json:"all"`
	Packages []string `json:"packages"`
}

// U15PatchesSettings answers POST /server/{server_uuid}/security/patches/settings.
func U15PatchesSettings(r *web.Request) *web.Response {
	form, err := r.Validate[U15PatchSettingsRequest]()
	if err != nil {
		return web.Fail(err)
	}
	server, failure := u15PatchServer(r)
	if failure != nil {
		return failure
	}
	frequency := strings.TrimSpace(form.Frequency)
	if frequency != "" && !u15PatchFrequency(frequency) {
		return web.Invalid("frequency", "Invalid check frequency. Use a cron expression or a preset (daily, weekly, monthly) that runs at most once per hour.")
	}
	timeValue := strings.TrimSpace(form.AutoTime)
	if timeValue == "" {
		timeValue = "03:00"
	}
	if !serveractions.SecurityUpdateTimePattern.MatchString(timeValue) {
		return web.Invalid("autoTime", "Invalid time. Use the 24-hour format HH:MM, for example 03:00.")
	}

	settings, err := u15Settings(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	if settings.IsAutoSecurityUpdatesEnabled && timeValue != settings.AutoSecurityUpdatesTime {
		if failure := u15ApplyAutoSecurityUpdates(r, server, settings, true, timeValue); failure != nil {
			return failure
		}
	}
	values := map[string]any{"auto_security_updates_time": timeValue}
	if frequency == "" {
		values["patch_check_frequency"] = nil
	} else {
		values["patch_check_frequency"] = frequency
	}
	if failure := u15SaveSettings(r, server, "ui.server.patch_settings_updated", values); failure != nil {
		return failure
	}
	settings.PatchCheckFrequency = u15StringPointer(frequency)
	settings.AutoSecurityUpdatesTime = timeValue
	u13FlashToast(r, "success", "Patch settings saved.")

	return web.Back()
}

// U15PatchesCheck answers POST /server/{server_uuid}/security/patches/check.
func U15PatchesCheck(r *web.Request) *web.Response {
	server, failure := u15PatchServer(r)
	if failure != nil {
		return failure
	}
	if server.IsTransferredAway() {
		return web.Invalid("server", "This server is managed by another Coolify instance.")
	}
	if err := jobs.E16DispatchServerPatchCheck(r.Context(), *server); err != nil {
		return web.Fail(err)
	}

	return web.Back()
}

// U15PatchesAuto answers POST /server/{server_uuid}/security/patches/auto.
func U15PatchesAuto(r *web.Request) *web.Response {
	form, err := r.Validate[U15PatchAutoRequest]()
	if err != nil {
		return web.Fail(err)
	}
	server, failure := u15PatchServer(r)
	if failure != nil {
		return failure
	}
	timeValue := strings.TrimSpace(form.AutoTime)
	if timeValue == "" {
		timeValue = "03:00"
	}
	if !serveractions.SecurityUpdateTimePattern.MatchString(timeValue) {
		return web.Invalid("autoTime", "Invalid time. Use the 24-hour format HH:MM, for example 03:00.")
	}
	settings, err := u15Settings(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	if failure := u15ApplyAutoSecurityUpdates(r, server, settings, form.Enabled, timeValue); failure != nil {
		return failure
	}
	values := map[string]any{
		"is_auto_security_updates_enabled": form.Enabled,
		"auto_security_updates_time":       timeValue,
	}
	if failure := u15SaveSettings(r, server, "ui.server.patch_settings_updated", values); failure != nil {
		return failure
	}
	message := "Automatic security updates turned off."
	if form.Enabled {
		message = "Automatic security updates turned on."
	}
	u13FlashToast(r, "success", message)

	return web.Back()
}

// U15PatchesUpdate answers POST /server/{server_uuid}/security/patches/update.
func U15PatchesUpdate(r *web.Request) *web.Response {
	form, err := r.Validate[U15PatchUpdateRequest]()
	if err != nil {
		return web.Fail(err)
	}
	server, failure := u15PatchServer(r)
	if failure != nil {
		return failure
	}
	if failure := u15EnsureManagedHere(server); failure != nil {
		return failure
	}
	settings, err := u15Settings(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}

	return u15RunPackageUpdate(r, server, settings, form.All, form.Packages)
}

// u15RunPackageUpdate runs the update of the saved package manager, or one
// named package.
func u15RunPackageUpdate(r *web.Request, server *models.Server, settings *models.ServerSetting, all bool, packages []string) *web.Response {
	result := u15PatchResult(settings)
	manager := u15PatchString(result, "package_manager")
	if manager == "" {
		return web.Invalid("update", "Run \"Check for updates\" first.")
	}
	commands, err := serveractions.UpdatePackages(manager, packages, all)
	if err != nil {
		return web.Invalid("update", err.Error())
	}
	if err := u15RunCommandsWithTimeout(r.Context(), server, commands, 30*time.Minute); err != nil {
		u15Audit(r, server, "ui.server.packages_update_requested", map[string]any{
			"packages":        u15PackageLabel(all, packages),
			"package_manager": manager,
			"result":          "failed",
		}, "error")

		return web.Invalid("update", err.Error())
	}
	u15Audit(r, server, "ui.server.packages_update_requested", map[string]any{
		"packages":        u15PackageLabel(all, packages),
		"package_manager": manager,
	}, "")
	u13FlashToast(r, "success", "The package update finished. Run \"Check for updates\" again to see the result.")

	return web.Back()
}

// u15PackageLabel is what the audit row records for the packages.
func u15PackageLabel(all bool, packages []string) any {
	if all {
		return "all"
	}

	return packages
}

// u15ApplyAutoSecurityUpdates writes the configuration of the automatic
// updates on the server.
func u15ApplyAutoSecurityUpdates(r *web.Request, server *models.Server, settings *models.ServerSetting, enabled bool, timeValue string) *web.Response {
	if failure := u15EnsureManagedHere(server); failure != nil {
		return failure
	}
	manager := u15PatchString(u15PatchResult(settings), "package_manager")
	if !serveractions.SupportsSecurityUpdates(manager) {
		return web.Invalid("autoTime", "Automatic security updates are supported only on Debian, Ubuntu, and RHEL-family servers. Run \"Check for updates\" first, so Coolify knows the package manager.")
	}
	commands, err := serveractions.SecurityUpdateCommands(manager, enabled, timeValue)
	if err != nil {
		return web.Fail(err)
	}
	if err := u13RunCommands(r.Context(), server, commands); err != nil {
		u15Audit(r, server, "ui.server.auto_security_updates_updated", map[string]any{
			"enabled": enabled, "time": timeValue, "package_manager": manager, "result": "failed",
		}, "error")

		return web.Invalid("autoTime", err.Error())
	}
	u15Audit(r, server, "ui.server.auto_security_updates_updated", map[string]any{
		"enabled": enabled, "time": timeValue, "package_manager": manager, "result": "success",
	}, "")

	return nil
}

// u15PatchServer loads the server of a patching action and requires the update
// ability.
func u15PatchServer(r *web.Request) (*models.Server, *web.Response) {
	teamID, ok := u13TeamID(r)
	if !ok {
		return nil, web.RedirectRoute("dashboard")
	}
	server, failure := u13RequireServer(r, teamID)
	if failure != nil {
		return nil, failure
	}
	if failure := u15RequireUpdate(r, server); failure != nil {
		return nil, failure
	}

	return server, nil
}

// u15EnsureManagedHere refuses a server that another instance manages.
func u15EnsureManagedHere(server *models.Server) *web.Response {
	if server.IsTransferredAway() {
		return web.Invalid("server", "This server is managed by another Coolify instance.")
	}

	return nil
}

// u15PatchFrequency accepts a cron expression or a preset that runs at most
// once per hour, which every check needs because it runs the package manager.
func u15PatchFrequency(value string) bool {
	switch value {
	case "hourly", "daily", "weekly", "monthly", "yearly", "every_minute", "every_5_minutes", "every_10_minutes", "every_15_minutes", "every_30_minutes":
		return value != "every_minute"
	}

	return u15ValidSchedule(value) && !u15RunsMoreThanHourly(value)
}

// u15RunsMoreThanHourly reports a cron expression that fires more often than
// every hour.
func u15RunsMoreThanHourly(expression string) bool {
	fields := strings.Fields(expression)
	if len(fields) != 5 {
		return false
	}
	minutes := fields[0]
	if minutes == "*" {
		return true
	}
	if strings.HasPrefix(minutes, "*/") {
		step, err := strconv.Atoi(strings.TrimPrefix(minutes, "*/"))
		return err == nil && step < 60
	}

	return strings.Contains(minutes, ",") || strings.Contains(minutes, "-")
}

// u15RunCommandsWithTimeout runs one batch of commands on the server.
func u15RunCommandsWithTimeout(ctx context.Context, server *models.Server, commands []string, timeout time.Duration) error {
	target, runner, err := u13SSHTarget(ctx, server)
	if err != nil {
		return err
	}
	_, err = runner.Run(ctx, target, commands, ssh.RunOptions{MaxAttempts: 1, Timeout: timeout})

	return err
}

// U15VulnerabilitiesProps is the host vulnerabilities page.
type U15VulnerabilitiesProps struct {
	Server        U13ServerSummary `json:"server"`
	Rows          []U15FindingRow  `json:"rows"`
	Total         int              `json:"total"`
	Active        int              `json:"active"`
	OtherKernels  int              `json:"otherKernels"`
	Page          int              `json:"page"`
	LastPage      int              `json:"lastPage"`
	PerPage       int              `json:"perPage"`
	Search        string           `json:"search"`
	Sort          string           `json:"sort"`
	ShowOther     bool             `json:"showOther"`
	RunningKernel string           `json:"runningKernel"`
	BootKernel    string           `json:"bootKernel"`
	Scan          U15HostScanView  `json:"scan"`
	ScanAvailable bool             `json:"scanAvailable"`
	CanManage     bool             `json:"canManage"`
}

// U15FindingRow is one finding of the table.
type U15FindingRow struct {
	ID           string   `json:"id"`
	DisplayID    string   `json:"displayId"`
	Aliases      []string `json:"aliases"`
	Severity     string   `json:"severity"`
	Package      string   `json:"package"`
	Version      string   `json:"version"`
	FixedIn      string   `json:"fixedIn"`
	Title        string   `json:"title"`
	Risk         *float64 `json:"risk"`
	KEV          bool     `json:"kev"`
	KernelStatus string   `json:"kernelStatus"`
	OtherKernel  bool     `json:"otherKernel"`
}

// U15HostScanView is the state of the last host scan.
type U15HostScanView struct {
	ScannedAt string `json:"scannedAt"`
	Running   bool   `json:"running"`
	Error     string `json:"error"`
	Truncated bool   `json:"truncated"`
}

// U15VulnerabilitiesQuery is the query string of the page.
type U15VulnerabilitiesQuery struct {
	Search    string `query:"search"`
	Sort      string `query:"sort"`
	Page      int    `query:"page"`
	PerPage   int    `query:"perPage"`
	ShowOther string `query:"showOther"`
}

// U15VulnerabilitiesPage answers GET /server/{server_uuid}/security/vulnerabilities.
func U15VulnerabilitiesPage(r *web.Request) *web.Response {
	query, err := r.Query[U15VulnerabilitiesQuery]()
	if err != nil {
		return web.Fail(err)
	}
	teamID, ok := u13TeamID(r)
	if !ok {
		return web.RedirectRoute("dashboard")
	}
	server, failure := u13RequireServer(r, teamID)
	if failure != nil {
		return failure
	}
	if failure := u15RequireSecurity(r, server); failure != nil {
		return failure
	}
	props, err := u15VulnerabilitiesView(r, server, query)
	if err != nil {
		return web.Fail(err)
	}

	return inertia.Render("Server/HostVulnerabilities", inertia.Props{
		"server":        props.Server,
		"rows":          props.Rows,
		"total":         props.Total,
		"active":        props.Active,
		"otherKernels":  props.OtherKernels,
		"page":          props.Page,
		"lastPage":      props.LastPage,
		"perPage":       props.PerPage,
		"search":        props.Search,
		"sort":          props.Sort,
		"showOther":     props.ShowOther,
		"runningKernel": props.RunningKernel,
		"bootKernel":    props.BootKernel,
		"scan":          props.Scan,
		"scanAvailable": props.ScanAvailable,
		"canManage":     props.CanManage,
	})
}

// u15VulnerabilitiesView builds the page and the export rows.
func u15VulnerabilitiesView(r *web.Request, server *models.Server, query U15VulnerabilitiesQuery) (U15VulnerabilitiesProps, error) {
	settings, err := u15Settings(r.Context(), server)
	if err != nil {
		return U15VulnerabilitiesProps{}, err
	}
	scan, err := u15HostScan(r.Context(), server)
	if err != nil {
		return U15VulnerabilitiesProps{}, err
	}
	findings, err := u15HostFindings(r.Context(), server)
	if err != nil {
		return U15VulnerabilitiesProps{}, err
	}
	patchResult := u15PatchResult(settings)
	result := u15PatchResultOf(settings, scan)

	runningKernel := ""
	if scan != nil && scan.Summary != nil {
		runningKernel = u15AnyString(scan.Summary.V["running_kernel"])
	}
	if runningKernel == "" {
		runningKernel = u15KernelsRunning(patchResult)
	}

	showOther := query.ShowOther == "1" || query.ShowOther == "true"
	active := make([]U15FindingRow, 0, len(findings))
	other := make([]U15FindingRow, 0, len(findings))
	for _, finding := range findings {
		row := u15FindingRow(finding, result, runningKernel)
		if row.OtherKernel {
			other = append(other, row)
			continue
		}
		active = append(active, row)
	}

	rows := active
	if showOther {
		rows = append(append([]U15FindingRow{}, active...), other...)
	}
	search := strings.ToLower(strings.TrimSpace(query.Search))
	if search != "" {
		matches := make([]U15FindingRow, 0, len(rows))
		for _, row := range rows {
			haystack := strings.ToLower(strings.Join([]string{
				row.DisplayID, row.ID, strings.Join(row.Aliases, " "), row.Package, row.Title,
			}, " "))
			if strings.Contains(haystack, search) {
				matches = append(matches, row)
			}
		}
		rows = matches
	}
	u15SortFindings(rows, query.Sort)

	perPage := query.PerPage
	if perPage < 1 || perPage > 100 {
		perPage = 10
	}
	total := len(rows)
	lastPage := (total + perPage - 1) / perPage
	if lastPage < 1 {
		lastPage = 1
	}
	page := query.Page
	if page < 1 || page > lastPage {
		page = 1
	}
	start := (page - 1) * perPage
	end := start + perPage
	if start > total {
		start = total
	}
	if end > total {
		end = total
	}
	shown := rows[start:end]
	if shown == nil {
		shown = []U15FindingRow{}
	}

	canManage, err := u15CanManage(r, server)
	if err != nil {
		return U15VulnerabilitiesProps{}, err
	}
	running, err := cache.Has(r.Context(), jobs.E21cHostScanRunningKey(server.ID))
	if err != nil {
		return U15VulnerabilitiesProps{}, err
	}
	view := U15HostScanView{Running: running}
	if scan != nil {
		view.Truncated = scan.FindingsTruncated
		if scan.ScannedAt != nil {
			view.ScannedAt = scan.ScannedAt.UTC().Format(time.RFC3339)
		}
		if scan.ErrorCode != nil {
			view.Error = scan.ErrorCode.Message(u15ScanErrorContext(scan.ErrorContext))
		}
	}

	return U15VulnerabilitiesProps{
		Server:        u13Summary(server),
		Rows:          shown,
		Total:         total,
		Active:        len(active),
		OtherKernels:  len(other),
		Page:          page,
		LastPage:      lastPage,
		PerPage:       perPage,
		Search:        query.Search,
		Sort:          query.Sort,
		ShowOther:     showOther,
		RunningKernel: runningKernel,
		BootKernel:    u15BootKernel(result),
		Scan:          view,
		ScanAvailable: imagescan.CanRunScanOn(server),
		CanManage:     canManage,
	}, nil
}

// u15ScanErrorContext reads the stored error context of a host scan.
func u15ScanErrorContext(stored *db.JSON[map[string]any]) map[string]string {
	if stored == nil {
		return nil
	}
	context := make(map[string]string, len(stored.V))
	for key, value := range stored.V {
		context[key] = u15AnyString(value)
	}

	return context
}

// u15FindingRow turns a stored finding into a table row.
func u15FindingRow(finding imagescan.Finding, result *serverchecks.PatchResult, runningKernel string) U15FindingRow {
	display := finding.DisplayID
	if display == "" {
		display = finding.ID
	}
	id := finding.ID
	if finding.DisplayID != "" {
		id = finding.DisplayID
	}
	row := U15FindingRow{
		ID:          id,
		DisplayID:   display,
		Aliases:     finding.Aliases,
		Severity:    finding.Severity,
		Package:     finding.Package,
		Version:     finding.Version,
		FixedIn:     u15String(finding.FixedIn),
		Title:       finding.Title,
		Risk:        finding.Risk,
		KEV:         finding.KEV,
		OtherKernel: imagescan.IsOtherKernelPackage(finding.Package, finding.Version, runningKernel),
	}
	if status := serverchecks.KernelStatus(finding.Package, finding.Version, finding.FixedIn, result); status != nil {
		row.KernelStatus = *status
	}

	return row
}

// u15SortFindings sorts the rows the way the page does, keeping the stored
// order for equal values.
func u15SortFindings(rows []U15FindingRow, sortBy string) {
	column, direction, found := strings.Cut(sortBy, "_")
	if !found || (direction != "asc" && direction != "desc") {
		return
	}
	less := func(left, right U15FindingRow) bool { return false }
	switch column {
	case "vulnerability":
		less = func(left, right U15FindingRow) bool {
			return strings.ToLower(left.DisplayID) < strings.ToLower(right.DisplayID)
		}
	case "package":
		less = func(left, right U15FindingRow) bool {
			return strings.ToLower(left.Package) < strings.ToLower(right.Package)
		}
	case "fixed":
		less = func(left, right U15FindingRow) bool {
			if left.FixedIn == "" || right.FixedIn == "" {
				return right.FixedIn == "" && left.FixedIn != ""
			}

			return left.FixedIn < right.FixedIn
		}
	case "severity":
		order := map[string]int{"unknown": 0, "low": 1, "medium": 2, "high": 3, "critical": 4}
		less = func(left, right U15FindingRow) bool { return order[left.Severity] < order[right.Severity] }
	default:
		return
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if direction == "desc" {
			return less(rows[j], rows[i])
		}

		return less(rows[i], rows[j])
	})
}

// U15ScanHostRequest asks for a host scan.
type U15ScanHostRequest struct{}

// U15VulnerabilitiesScan answers POST
// /server/{server_uuid}/security/vulnerabilities/scan.
func U15VulnerabilitiesScan(r *web.Request) *web.Response {
	server, failure := u15PatchServer(r)
	if failure != nil {
		return failure
	}
	if server.IsTransferredAway() {
		return web.Invalid("server", "This server is managed by another Coolify instance.")
	}
	if !imagescan.CanRunScanOn(server) {
		return web.Invalid("scan", "Turn on image scanning for this server first.")
	}
	if err := jobs.DispatchHostScanManual(r.Context(), server); err != nil {
		return web.Fail(err)
	}

	return web.Back()
}

// U15VulnerabilitiesUpdateRequest updates the package of a finding.
type U15VulnerabilitiesUpdateRequest struct {
	Package string `json:"package"`
}

// U15VulnerabilitiesUpdate answers POST
// /server/{server_uuid}/security/vulnerabilities/update.
func U15VulnerabilitiesUpdate(r *web.Request) *web.Response {
	form, err := r.Validate[U15VulnerabilitiesUpdateRequest]()
	if err != nil {
		return web.Fail(err)
	}
	server, failure := u15PatchServer(r)
	if failure != nil {
		return failure
	}
	if failure := u15EnsureManagedHere(server); failure != nil {
		return failure
	}
	settings, err := u15Settings(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	findings, err := u15HostFindings(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	isFinding := false
	for _, finding := range findings {
		if finding.Package == form.Package {
			isFinding = true
			break
		}
	}
	packages := u15FixingUpdates(u15PatchResult(settings), form.Package)
	if !isFinding || len(packages) == 0 {
		return web.Invalid("package", "This package has no update in the last check. Run \"Check for updates\" on the Patching page.")
	}

	return u15RunPackageUpdate(r, server, settings, false, packages)
}

// U15VulnerabilitiesExport answers GET
// /server/{server_uuid}/security/vulnerabilities/export with format=csv|json.
// The export holds every shown finding, across all pages.
func U15VulnerabilitiesExport(r *web.Request) *web.Response {
	format := r.URL.Query().Get("format")
	if format != "csv" && format != "json" {
		return web.Abort(http.StatusNotFound)
	}
	query, err := r.Query[U15VulnerabilitiesQuery]()
	if err != nil {
		return web.Fail(err)
	}
	query.Page = 1
	query.PerPage = 1000000
	teamID, ok := u13TeamID(r)
	if !ok {
		return web.RedirectRoute("dashboard")
	}
	server, failure := u13RequireServer(r, teamID)
	if failure != nil {
		return failure
	}
	if failure := u15RequireSecurity(r, server); failure != nil {
		return failure
	}
	props, err := u15VulnerabilitiesView(r, server, query)
	if err != nil {
		return web.Fail(err)
	}
	rows := make([]imagescan.E21dExportRow, 0, len(props.Rows))
	for _, row := range props.Rows {
		id := row.ID
		state := "no_fix"
		if row.FixedIn != "" {
			state = "fixed"
		}
		rows = append(rows, imagescan.E21dExportRow{
			Finding: imagescan.Finding{
				ID: row.ID, DisplayID: row.DisplayID, Aliases: row.Aliases, Severity: row.Severity,
				Package: row.Package, Version: row.Version, FixedIn: u15StringPointer(row.FixedIn),
				Title: row.Title, Risk: row.Risk, KEV: row.KEV,
			},
			State: state,
			ID:    &id,
		})
	}
	name := u15Slug(server.Name)
	if name == "" {
		name = "server"
	}
	name += "-host-vulnerabilities-" + time.Now().UTC().Format("2006-01-02") + "." + format
	if format == "csv" {
		content := imagescan.FindingsExportCSV(rows, u15FixStates())
		return web.Attachment(name, strings.NewReader(content)).WithHeader("Content-Type", "text/csv; charset=UTF-8")
	}
	content, err := imagescan.FindingsExportJSON(map[string]any{
		"type": "server", "name": server.Name, "uuid": server.UUID,
	}, rows, u15FixStates(), time.Now())
	if err != nil {
		return web.Fail(err)
	}

	return web.Attachment(name, strings.NewReader(content)).WithHeader("Content-Type", "application/json")
}

// u15FixStates are the labels of the fix states of a finding, as
// ImageScan\Vulnerabilities::FIX_STATES.
func u15FixStates() map[string]string {
	return map[string]string{"fixed": "Fixed", "no_fix": "No fix", "ignored": "Ignored"}
}

// u15Slug is Str::slug() for the export file name.
func u15Slug(value string) string {
	var builder strings.Builder
	dash := false
	for _, char := range strings.ToLower(value) {
		if (char >= 'a' && char <= 'z') || (char >= '0' && char <= '9') {
			if dash && builder.Len() > 0 {
				builder.WriteByte('-')
			}
			dash = false
			builder.WriteRune(char)
			continue
		}
		dash = true
	}

	return builder.String()
}

// u15FixingUpdates reports the saved update names that fix a vulnerable
// package, as CheckUpdates::fixingUpdates does for the common case.
func u15FixingUpdates(result map[string]any, packageName string) []string {
	manager := u15PatchString(result, "package_manager")
	if manager == "pacman" {
		return nil
	}
	for _, update := range u15PatchUpdates(result) {
		if u15AnyString(update["package"]) == packageName {
			return []string{packageName}
		}
	}

	return nil
}

// u15PatchResultOf decodes the saved patch result for the kernel helpers.
func u15PatchResultOf(settings *models.ServerSetting, scan *models.ServerHostScan) *serverchecks.PatchResult {
	// The kernel helpers only need the running and installed kernels, which
	// the stored result keeps under "kernels".
	raw := u15PatchResult(settings)
	if raw == nil {
		return nil
	}
	result := &serverchecks.PatchResult{}
	if value, ok := raw["kernels"].(map[string]any); ok {
		kernels := &serverchecks.Kernels{}
		kernels.Running = u15AnyString(value["running"])
		if installed, ok := value["installed"].([]any); ok {
			for _, item := range installed {
				entry, ok := item.(map[string]any)
				if !ok {
					continue
				}
				kernels.Installed = append(kernels.Installed, serverchecks.Kernel{
					Release: u15AnyString(entry["release"]),
					Version: u15AnyString(entry["version"]),
					Package: u15AnyString(entry["package"]),
				})
			}
		}
		if boot, ok := value["boot"].(map[string]any); ok {
			release := u15AnyString(boot["release"])
			kernels.Boot = &release
		}
		result.Kernels = kernels
	}
	if manager, ok := raw["package_manager"].(string); ok {
		typed := serverchecks.PackageManager(manager)
		result.PackageManager = &typed
	}

	return result
}

// u15KernelsRunning reads the running kernel of the saved patch result.
func u15KernelsRunning(result map[string]any) string {
	kernels, ok := result["kernels"].(map[string]any)
	if !ok {
		return ""
	}

	return u15AnyString(kernels["running"])
}

// u15BootKernel reads the boot kernel of the saved patch result.
func u15BootKernel(result *serverchecks.PatchResult) string {
	if kernel := serverchecks.BootKernel(result); kernel != nil {
		return kernel.Release
	}

	return ""
}

// u15AnyString converts a decoded JSON value to a string.
func u15AnyString(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case fmt.Stringer:
		return typed.String()
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case nil:
		return ""
	default:
		return fmt.Sprint(typed)
	}
}

// u15Hash is hash('sha256', value).
func u15Hash(value string) string {
	sum := sha256.Sum256([]byte(value))

	return hex.EncodeToString(sum[:])
}
